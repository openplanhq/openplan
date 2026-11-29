package bootstrap_test

import (
	"context"
	"testing"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/bootstrap"
)

// These run the real authorization engine over OpenFGA's in-memory datastore,
// so "can administer" is answered by the shipped model rather than by a
// stub's idea of what a root tuple implies.

func TestSeedRootLetsTheRootSubjectManagePlatformAccess(t *testing.T) {
	// can_manage_platform_access is the capability the role-granting routes
	// check, so it is what "administrable" means to a fresh install.
	auth := newAuthorization(t)
	require.False(t, canManagePlatformAccess(t, auth, "root-sub"), "a fresh store has no administrator")

	err := bootstrap.SeedRoot(context.Background(), auth, "root-sub")

	require.NoError(t, err)
	assert.True(t, canManagePlatformAccess(t, auth, "root-sub"))
}

func TestSeedRootTwiceWithTheSameSubjectSucceeds(t *testing.T) {
	// Every boot seeds, and OpenFGA rejects writing a tuple that already
	// exists, so a restart must find the root and skip the write.
	auth := newAuthorization(t)
	require.NoError(t, bootstrap.SeedRoot(context.Background(), auth, "root-sub"))

	err := bootstrap.SeedRoot(context.Background(), auth, "root-sub")

	require.NoError(t, err)
	assert.True(t, canManagePlatformAccess(t, auth, "root-sub"))
}

func TestSeedRootWithANewSubjectKeepsThePreviousRoot(t *testing.T) {
	// Add-only: changing OPENPLAN_ROOT_SUBJECT and restarting must not demote
	// the old root as a side effect.
	auth := newAuthorization(t)
	require.NoError(t, bootstrap.SeedRoot(context.Background(), auth, "old-root"))

	err := bootstrap.SeedRoot(context.Background(), auth, "new-root")

	require.NoError(t, err)
	assert.True(t, canManagePlatformAccess(t, auth, "new-root"))
	assert.True(t, canManagePlatformAccess(t, auth, "old-root"))
}

func TestSeedRootRefusesASubjectThatIsNotASingleUser(t *testing.T) {
	// Each of these would either name nobody or, written as a tuple, name
	// more than one user: a userset, the public wildcard, or a forged type
	// prefix.
	cases := map[string]string{
		"empty subject":         "",
		"wildcard subject":      "*",
		"userset subject":       "team#member",
		"type-prefixed subject": "user:alice",
	}
	for name, subject := range cases {
		t.Run(name, func(t *testing.T) {
			auth := newAuthorization(t)

			err := bootstrap.SeedRoot(context.Background(), auth, subject)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
		})
	}
}

func TestSeedRootFailsWhenTheEngineCannotAnswer(t *testing.T) {
	// A check that errors is not "no root yet": the boot must stop rather
	// than run with an administrator it could not confirm.
	auth := newAuthorization(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := bootstrap.SeedRoot(ctx, auth, "root-sub")

	require.Error(t, err)
}

func newAuthorization(t *testing.T) *authorization.Authorization {
	t.Helper()
	auth, err := authorization.NewWithDatastore(context.Background(), memory.New(), "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	return auth
}

func canManagePlatformAccess(t *testing.T, auth *authorization.Authorization, subject string) bool {
	t.Helper()
	allowed, err := auth.Can(context.Background(), subject, authorization.RelationCanManagePlatformAccess, authorization.Platform)
	require.NoError(t, err)
	return allowed
}
