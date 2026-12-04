package postgres_test

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// The install's workload identity signing keys: made once, on first use, kept
// encrypted with the credential cipher, and the same for every replica.

// credentialCipher is the cipher the store under test holds. Every call makes
// one from the same key, so an arranged row it encrypts is one the store can
// open.
func credentialCipher(t *testing.T) *encryption.Cipher {
	t.Helper()
	cipher, err := encryption.NewCipher(strings.Repeat("c", 32))
	require.NoError(t, err)
	return cipher
}

func workloadIdentityStore(t *testing.T) fixture {
	t.Helper()
	pool := postgrestest.MigratedPool(t)
	return fixture{t: t, pool: pool, store: postgres.NewStore(pool, postgres.WithCredentialCipher(credentialCipher(t)))}
}

// storeWorkloadIdentityKey arranges a stored key, encrypted as the store
// keeps it.
func (f fixture) storeWorkloadIdentityKey(pem string) {
	f.t.Helper()
	encrypted, err := credentialCipher(f.t).Encrypt(pem)
	require.NoError(f.t, err)
	f.exec(`insert into workload_identity_keys (private_key) values ($1)`, encrypted)
}

// generating returns a key generator that answers pem and counts its calls.
func generating(pem string, calls *int) func() (string, error) {
	return func() (string, error) {
		*calls++
		return pem, nil
	}
}

func TestEnsureWorkloadIdentityKeysMakesOneOnFirstUse(t *testing.T) {
	t.Parallel()
	f := workloadIdentityStore(t)
	calls := 0

	keys, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-1", &calls))

	require.NoError(t, err)
	assert.Equal(t, []string{"pem-1"}, keys)
	assert.Equal(t, 1, calls)
}

func TestEnsureWorkloadIdentityKeysKeepsTheStoredKey(t *testing.T) {
	t.Parallel()
	f := workloadIdentityStore(t)
	f.storeWorkloadIdentityKey("pem-1")
	calls := 0

	keys, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-2", &calls))

	require.NoError(t, err)
	assert.Equal(t, []string{"pem-1"}, keys)
	assert.Equal(t, 0, calls)
}

func TestEnsureWorkloadIdentityKeysReturnsEveryKeyOldestFirst(t *testing.T) {
	t.Parallel()
	// The issuer signs with the last key, so the newest must come last. The
	// newer key is written first, so a read in the order rows sit on disk
	// returns them the wrong way round.
	f := workloadIdentityStore(t)
	newer, err := credentialCipher(t).Encrypt("pem-new")
	require.NoError(t, err)
	older, err := credentialCipher(t).Encrypt("pem-old")
	require.NoError(t, err)
	f.exec(`insert into workload_identity_keys (id, private_key) overriding system value values (2, $1)`, newer)
	f.exec(`insert into workload_identity_keys (id, private_key) overriding system value values (1, $1)`, older)
	calls := 0

	keys, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-3", &calls))

	require.NoError(t, err)
	assert.Equal(t, []string{"pem-old", "pem-new"}, keys)
}

func TestEnsureWorkloadIdentityKeysStoresNoPlaintext(t *testing.T) {
	t.Parallel()
	f := workloadIdentityStore(t)
	calls := 0

	_, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-1", &calls))

	require.NoError(t, err)
	var stored string
	require.NoError(t, f.pool.QueryRow(t.Context(), `select private_key from workload_identity_keys`).Scan(&stored))
	assert.NotEmpty(t, stored)
	assert.NotContains(t, stored, "pem-1")
}

func TestConcurrentStartsAgreeOnOneWorkloadIdentityKey(t *testing.T) {
	t.Parallel()
	// Eight replicas starting together on an empty table, each with a key of
	// its own to offer. Each must come away with the same single key, or they
	// publish different key sets and STS refuses the tokens of whichever
	// replica didn't answer its JWKS fetch.
	f := workloadIdentityStore(t)
	const replicas = 8
	stores, name := replicaStores(t, f, replicas)
	var generating atomic.Int32
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce) // a failed wait must not leave a replica holding its connection
	results := make([][]string, replicas)
	errs := make([]error, replicas)
	var wg sync.WaitGroup
	for replica, store := range stores {
		wg.Go(func() {
			results[replica], errs[replica] = store.EnsureWorkloadIdentityKeys(t.Context(), func() (string, error) {
				generating.Add(1)
				<-release
				return fmt.Sprintf("pem-%d", replica), nil
			})
		})
	}
	f.waitUntilNoReplicaCanReadFirst(name, &generating, replicas)

	releaseOnce()
	wg.Wait()

	assert.Equal(t, make([]error, replicas), errs)
	assert.Len(t, results[0], 1)
	assert.Equal(t, slices.Repeat(results[:1], replicas), results)
	assert.Equal(t, 1, f.count(`select count(*) from workload_identity_keys`))
}

// replicaStores returns n stores on f's schema, each over a pool of its own as
// a replica has, with credentialCipher. Their connections share an
// application_name, returned, so pg_stat_activity can pick them out.
func replicaStores(t *testing.T, f fixture, n int) ([]*postgres.Store, string) {
	t.Helper()
	name := "workload-identity-replica-" + rand.Text()
	config := f.pool.Config().ConnConfig.Copy()
	config.RuntimeParams["application_name"] = name
	stores := make([]*postgres.Store, n)
	for i := range stores {
		stores[i] = postgres.NewStore(poolOnSchema(t, config), postgres.WithCredentialCipher(credentialCipher(t)))
	}
	return stores, name
}

// waitUntilNoReplicaCanReadFirst holds the test until every replica is
// either generating a key, which only one that found no key does, or waiting
// on a lock. Until then, the replica that generated first could store its key
// before the others had looked, and they would agree whether or not anything
// kept them from each making their own.
func (f fixture) waitUntilNoReplicaCanReadFirst(name string, generating *atomic.Int32, replicas int) {
	f.t.Helper()
	require.EventuallyWithT(f.t, func(c *assert.CollectT) {
		var waiting int
		require.NoError(c, f.pool.QueryRow(f.t.Context(), `
			select count(*) from pg_stat_activity where application_name = $1 and wait_event_type = 'Lock'
		`, name).Scan(&waiting))
		assert.Equal(c, replicas, int(generating.Load())+waiting)
	}, 10*time.Second, 10*time.Millisecond, "the replicas never all reached the keys")
}

func TestEnsureWorkloadIdentityKeysNeedsTheCredentialCipher(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	calls := 0

	_, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-1", &calls))

	assert.ErrorIs(t, err, app.ErrCredentialEncryptionUnavailable)
}
