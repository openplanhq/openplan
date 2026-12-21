package bootstrap_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openfga/openfga/pkg/storage"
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

func TestSeedRootMakesEverySubjectRoot(t *testing.T) {
	// OPENPLAN_ROOT_SUBJECT can name several roots, such as an SSO account and
	// a break-glass password account; a fresh install needs every one of them.
	auth := newAuthorization(t)

	err := bootstrap.SeedRoot(context.Background(), auth, "first-root", "second-root")

	require.NoError(t, err)
	assert.True(t, canManagePlatformAccess(t, auth, "first-root"))
	assert.True(t, canManagePlatformAccess(t, auth, "second-root"))
}

func TestSeedRootStopsAtASubjectThatIsNotASingleUser(t *testing.T) {
	// A bad subject anywhere in the list stops the boot, rather than starting
	// with fewer roots than configured and saying nothing.
	auth := newAuthorization(t)

	err := bootstrap.SeedRoot(context.Background(), auth, "good-root", "*")

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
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
	// Asked again with a live context: the failed seed must have written
	// nothing, whatever the datastore does with a cancelled one.
	assert.False(t, canManagePlatformAccess(t, auth, "root-sub"))
}

func TestSeedRootFailsWhenTheRootWriteFails(t *testing.T) {
	// The other half of "every failure stops the boot": a write that does
	// not land must not let the boot carry on without an administrator.
	auth, err := authorization.NewWithDatastore(context.Background(), failingWrites{memory.New()}, "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	err = bootstrap.SeedRoot(context.Background(), auth, "root-sub")

	require.ErrorIs(t, err, errWriteRefused)
}

func TestSeedRootSucceedsWhenAnotherReplicaSeedsRootFirst(t *testing.T) {
	// Replicas starting together can each find no root and each write it,
	// and OpenFGA refuses the second write as a duplicate. Root is there,
	// which is all seeding is for, so the replica that lost must start too.
	auth, err := authorization.NewWithDatastore(context.Background(), writtenFirstElsewhere{memory.New()}, "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	err = bootstrap.SeedRoot(context.Background(), auth, "root-sub")

	require.NoError(t, err)
	assert.True(t, canManagePlatformAccess(t, auth, "root-sub"))
}

func TestSeededRootSurvivesRevokingEveryPlatformRole(t *testing.T) {
	// Root is what keeps an install administrable, so the grant API must not
	// be able to take it away: it has to be the structural root relation,
	// not a grantable admin role that happens to confer the same access.
	auth := newAuthorization(t)
	require.NoError(t, bootstrap.SeedRoot(context.Background(), auth, "root-sub"))

	revokePlatformRoles(t, auth, "root-sub")

	assert.True(t, canManagePlatformAccess(t, auth, "root-sub"))
}

func TestSeedRootMakesAnExistingAdminRoot(t *testing.T) {
	// An admin already has the access root confers, so seeding must ask
	// about root itself; otherwise the configured root stays a revocable
	// admin that any other admin can demote.
	auth := newAuthorization(t)
	admin, err := authorization.NewGrant(subject(t, "root-sub"), authorization.Platform, authorization.RelationAdmin)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(context.Background(), admin))
	require.NoError(t, bootstrap.SeedRoot(context.Background(), auth, "root-sub"))

	revokePlatformRoles(t, auth, "root-sub")

	assert.True(t, canManagePlatformAccess(t, auth, "root-sub"))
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

// revokePlatformRoles revokes every platform grant the subject holds, the way
// the platform role-revoke route does: from what ListGrants reports.
func revokePlatformRoles(t *testing.T, auth *authorization.Authorization, sub string) {
	t.Helper()
	grants, err := auth.ListGrants(context.Background(), authorization.Platform)
	require.NoError(t, err)
	var held []authorization.Grant
	for _, grant := range grants {
		if grant.Subject().ID() == sub {
			held = append(held, grant)
		}
	}
	if len(held) > 0 {
		require.NoError(t, auth.Revoke(context.Background(), held...))
	}
}

func subject(t *testing.T, sub string) authorization.Subject {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	return subject
}

var errWriteRefused = errors.New("tuple write refused")

// failingWrites is a working datastore whose tuple writes fail, so reads
// (and the model the engine bootstraps) behave normally.
type failingWrites struct {
	storage.OpenFGADatastore
}

func (failingWrites) Write(context.Context, string, storage.Deletes, storage.Writes, ...storage.TupleWriteOption) error {
	return errWriteRefused
}

// writtenFirstElsewhere is a datastore where the same write from another
// replica lands just before each of this one's, the way the replica that wins
// a race writes between the loser's check and its write.
type writtenFirstElsewhere struct {
	storage.OpenFGADatastore
}

func (store writtenFirstElsewhere) Write(ctx context.Context, storeID string, deletes storage.Deletes, writes storage.Writes, opts ...storage.TupleWriteOption) error {
	if err := store.OpenFGADatastore.Write(ctx, storeID, deletes, writes, opts...); err != nil {
		return err
	}
	return store.OpenFGADatastore.Write(ctx, storeID, deletes, writes, opts...)
}
