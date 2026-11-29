package postgres_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// A run's plan key is what opens its saved plan in the artifact store. It is
// made once, kept encrypted with the credential cipher, and never made for a
// run that is over: a terminal run's key was dropped so its plan can't be
// opened again.
//
// Not tested here: two CreatePlanKey calls racing, where the update's
// "plan_artifact_dek is null" guard keeps the loser from overwriting the
// winner's key. Sequential calls never reach it (the second finds the key
// first), and it needs a concurrency test of its own.

// planKeyStore arranges st-web with a run in status, and a store holding a
// credential cipher.
func planKeyStore(t *testing.T, status domain.TemplateRunStatus) fixture {
	t.Helper()
	cipher, err := encryption.NewCipher(strings.Repeat("c", 32))
	require.NoError(t, err)
	pool := postgrestest.MigratedPool(t)
	f := fixture{t: t, pool: pool, store: postgres.NewStore(pool, postgres.WithCredentialCipher(cipher))}
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: status, revision: desiredRevision, config: desiredConfig, number: 1})
	return f
}

func storedPlanKey(f fixture) string {
	f.t.Helper()
	var stored string
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(),
		`select coalesce(plan_artifact_dek, '') from template_runs where id = $1`, webRun).Scan(&stored))
	return stored
}

func TestACreatedPlanKeyIsTheKeyPlanKeyReadsBack(t *testing.T) {
	t.Parallel()
	f := planKeyStore(t, domain.TemplateRunRunning)

	created, err := f.store.CreatePlanKey(t.Context(), tenantA, webRun)
	require.NoError(t, err)

	read, err := f.store.PlanKey(t.Context(), tenantA, webRun)
	require.NoError(t, err)
	assert.NotEmpty(t, created)
	assert.Equal(t, created, read)
}

func TestAPlanKeyIsStoredEncrypted(t *testing.T) {
	t.Parallel()
	f := planKeyStore(t, domain.TemplateRunRunning)

	key, err := f.store.CreatePlanKey(t.Context(), tenantA, webRun)
	require.NoError(t, err)

	// The store encodes the key as base64 before encrypting it, so neither
	// the raw bytes nor that encoding may be what the column holds.
	stored := storedPlanKey(f)
	assert.NotEmpty(t, stored)
	assert.NotContains(t, stored, base64.StdEncoding.EncodeToString(key))
	assert.NotContains(t, stored, string(key))
}

func TestCreatingAPlanKeyAgainReturnsTheFirstKey(t *testing.T) {
	t.Parallel()
	f := planKeyStore(t, domain.TemplateRunRunning)
	first, err := f.store.CreatePlanKey(t.Context(), tenantA, webRun)
	require.NoError(t, err)

	second, err := f.store.CreatePlanKey(t.Context(), tenantA, webRun)
	require.NoError(t, err)

	assert.Equal(t, first, second)
}

func TestARunThatIsOverGetsNoPlanKey(t *testing.T) {
	t.Parallel()
	// Its key was dropped when it ended; a new one would reopen its plan.
	f := planKeyStore(t, domain.TemplateRunCompleted)

	_, err := f.store.CreatePlanKey(t.Context(), tenantA, webRun)

	require.Error(t, err)
	assert.Empty(t, storedPlanKey(f))
}
