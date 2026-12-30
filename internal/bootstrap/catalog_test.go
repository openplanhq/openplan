package bootstrap_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/bootstrap"
	"github.com/vishu42/openplan/internal/domain"
)

// @openspec backend/auth/visibility#a-stack-from-an-older-version
func TestSeedCatalogOpensTheTemplatesToAStackFromBeforeTheUpgrade(t *testing.T) {
	auth := newAuthorization(t)
	viewStack(t, auth, "vera", "stack-1")
	require.False(t, canViewCatalog(t, auth, "vera"))

	err := bootstrap.SeedCatalog(context.Background(), auth, "default", stacks("stack-1"))

	require.NoError(t, err)
	assert.True(t, canViewCatalog(t, auth, "vera"))
}

func TestSeedCatalogLeavesOutSomeoneWithNoRole(t *testing.T) {
	auth := newAuthorization(t)

	require.NoError(t, bootstrap.SeedCatalog(context.Background(), auth, "default", stacks("stack-1")))

	assert.False(t, canViewCatalog(t, auth, "nobody"))
}

func TestSeedCatalogLetsAPlatformViewerInBeforeThereIsAnyStack(t *testing.T) {
	auth := newAuthorization(t)
	grant, err := authorization.NewGrant(subject(t, "pat"), authorization.Platform, authorization.RelationViewer)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(context.Background(), grant))

	require.NoError(t, bootstrap.SeedCatalog(context.Background(), auth, "default", nil))

	assert.True(t, canViewCatalog(t, auth, "pat"))
}

func TestSeedCatalogReachesEveryStackPastTheFirstWrite(t *testing.T) {
	// OpenFGA refuses more than 100 tuples in one write.
	auth := newAuthorization(t)
	ids := make([]string, 250)
	for index := range ids {
		ids[index] = fmt.Sprintf("stack-%03d", index)
	}
	viewStack(t, auth, "vera", "stack-249")

	require.NoError(t, bootstrap.SeedCatalog(context.Background(), auth, "default", stacks(ids...)))

	assert.True(t, canViewCatalog(t, auth, "vera"))
}

func TestSeedCatalogOnARestartSucceeds(t *testing.T) {
	auth := newAuthorization(t)
	require.NoError(t, bootstrap.SeedCatalog(context.Background(), auth, "default", stacks("stack-1")))

	err := bootstrap.SeedCatalog(context.Background(), auth, "default", stacks("stack-1", "stack-2"))

	require.NoError(t, err)
}

func TestSeedCatalogFailsWhenTheWriteFails(t *testing.T) {
	auth, err := authorization.NewWithDatastore(context.Background(), failingWrites{memory.New()}, "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	err = bootstrap.SeedCatalog(context.Background(), auth, "default", stacks("stack-1"))

	require.ErrorIs(t, err, errWriteRefused)
}

func stacks(ids ...string) []domain.Stack {
	stacks := make([]domain.Stack, len(ids))
	for index, id := range ids {
		stacks[index] = domain.Stack{ID: domain.StackID(id)}
	}
	return stacks
}

// viewStack gives sub the viewer role on a stack.
func viewStack(t *testing.T, auth *authorization.Authorization, sub, stackID string) {
	t.Helper()
	stack, err := authorization.ObjectFromID(authorization.TypeStack, stackID)
	require.NoError(t, err)
	grant, err := authorization.NewGrant(subject(t, sub), stack, authorization.RelationViewer)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(context.Background(), grant))
}

func canViewCatalog(t *testing.T, auth *authorization.Authorization, sub string) bool {
	t.Helper()
	catalog, err := authorization.CatalogOf("default")
	require.NoError(t, err)
	allowed, err := auth.Can(context.Background(), sub, authorization.RelationCanView, catalog)
	require.NoError(t, err)
	return allowed
}

func newAuthorization(t *testing.T) *authorization.Authorization {
	t.Helper()
	auth, err := authorization.NewWithDatastore(context.Background(), memory.New(), "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	return auth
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
