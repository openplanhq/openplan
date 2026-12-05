package postgres_test

import (
	"crypto/rand"
	"errors"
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
)

// The install's workload identity signing keys: made once, on first use, kept
// encrypted with the credential cipher, and the same for every replica.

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
	f := newCipherFixture(t)
	calls := 0

	keys, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-1", &calls))

	require.NoError(t, err)
	assert.Equal(t, []string{"pem-1"}, keys)
	assert.Equal(t, 1, calls)
}

func TestEnsureWorkloadIdentityKeysKeepsTheStoredKey(t *testing.T) {
	t.Parallel()
	f := newCipherFixture(t)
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
	f := newCipherFixture(t)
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
	f := newCipherFixture(t)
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
	f := newCipherFixture(t)
	const replicas = 8
	stores, name := replicaStores(t, f, replicas)
	var started atomic.Int32
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce) // a failed wait must not leave a replica holding its connection
	results := make([][]string, replicas)
	errs := make([]error, replicas)
	var wg sync.WaitGroup
	for replica, store := range stores {
		wg.Go(func() {
			results[replica], errs[replica] = store.EnsureWorkloadIdentityKeys(t.Context(), func() (string, error) {
				started.Add(1)
				<-release
				return fmt.Sprintf("pem-%d", replica), nil
			})
		})
	}
	f.waitUntilNoReplicaCanReadFirst(name, &started, replicas)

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
func (f fixture) waitUntilNoReplicaCanReadFirst(name string, started *atomic.Int32, replicas int) {
	f.t.Helper()
	require.EventuallyWithT(f.t, func(c *assert.CollectT) {
		var waiting int
		require.NoError(c, f.pool.QueryRow(f.t.Context(), `
			select count(*) from pg_stat_activity where application_name = $1 and wait_event_type = 'Lock'
		`, name).Scan(&waiting))
		assert.Equal(c, replicas, int(started.Load())+waiting)
	}, 10*time.Second, 10*time.Millisecond, "the replicas never all reached the keys")
}

func TestEnsureWorkloadIdentityKeysNeedsTheCredentialCipher(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	calls := 0

	_, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-1", &calls))

	assert.ErrorIs(t, err, app.ErrCredentialEncryptionUnavailable)
}

func TestEnsureWorkloadIdentityKeysStoresNothingWhenGenerateFails(t *testing.T) {
	t.Parallel()
	// A failed first start must leave the table empty, so the next start
	// makes a key instead of finding one it can't use.
	f := newCipherFixture(t)
	failed := errors.New("no entropy")

	_, err := f.store.EnsureWorkloadIdentityKeys(t.Context(), func() (string, error) { return "", failed })

	assert.ErrorIs(t, err, failed)
	assert.Equal(t, 0, f.count(`select count(*) from workload_identity_keys`))
}

func TestAStoredKeyTheCipherCannotOpenFailsWithoutMakingAnother(t *testing.T) {
	t.Parallel()
	// The credential key changed since the signing key was stored. Making a
	// second key would publish one nobody's trust policy has seen and hide
	// the cause; failing names it.
	f := newCipherFixture(t)
	other, err := encryption.NewCipher(strings.Repeat("d", 32))
	require.NoError(t, err)
	encrypted, err := other.Encrypt("pem-under-another-key")
	require.NoError(t, err)
	f.exec(`insert into workload_identity_keys (private_key) values ($1)`, encrypted)
	calls := 0

	_, err = f.store.EnsureWorkloadIdentityKeys(t.Context(), generating("pem-1", &calls))

	assert.ErrorContains(t, err, "has CREDENTIAL_ENCRYPTION_KEY changed since it was stored?")
	assert.Zero(t, calls)
	assert.Equal(t, 1, f.count(`select count(*) from workload_identity_keys`))
}
