package authorization_test

import (
	"context"
	"fmt"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// Bootstrap's refusals exist because the alternative is silently choosing
// which store or model counts. Each test arranges the datastore the way a
// previous run or an operator might have left it, then starts a process on it.

// Store and model ids are ULIDs: the server validates them on the requests
// bootstrap makes with them.
const (
	existingStoreID = "01JAAAAAAAAAAAAAAAAAAAAAAA"
	otherStoreID    = "01JBBBBBBBBBBBBBBBBBBBBBBB"
	existingModelID = "01JCCCCCCCCCCCCCCCCCCCCCCC"
	copiedModelID   = "01JDDDDDDDDDDDDDDDDDDDDDDD"
)

func TestNewOnAnEmptyDatastoreCreatesTheStoreAndModel(t *testing.T) {
	ctx := context.Background()
	datastore := memory.New()

	auth := start(t, datastore, "openplan")

	store, err := datastore.GetStore(ctx, auth.StoreID())
	require.NoError(t, err)
	assert.Equal(t, "openplan", store.GetName())
	_, err = datastore.ReadAuthorizationModel(ctx, auth.StoreID(), auth.ModelID())
	require.NoError(t, err)
}

func TestNewWithNoStoreNameUsesTheOpenplanStore(t *testing.T) {
	ctx := context.Background()
	datastore := memory.New()

	auth := start(t, datastore, "")

	store, err := datastore.GetStore(ctx, auth.StoreID())
	require.NoError(t, err)
	assert.Equal(t, "openplan", store.GetName())
}

func TestNewOnARestartAdoptsTheSameStoreAndModel(t *testing.T) {
	// A new model id on restart would move the process off the model every
	// existing tuple was written against.
	datastore := memory.New()
	first := start(t, datastore, "openplan")

	second := start(t, datastore, "openplan")

	assert.Equal(t, first.StoreID(), second.StoreID())
	assert.Equal(t, first.ModelID(), second.ModelID())
	assert.Equal(t, 1, countModels(t, datastore, first.StoreID()))
}

func TestNewAdoptsAnExistingStoreAndWritesANewModelVersionWhenNoneMatches(t *testing.T) {
	ctx := context.Background()
	datastore := memory.New()
	createStore(t, datastore, existingStoreID, "openplan")
	require.NoError(t, datastore.WriteAuthorizationModel(ctx, existingStoreID, userOnlyModel(existingModelID)))

	auth := start(t, datastore, "openplan")

	assert.Equal(t, existingStoreID, auth.StoreID())
	assert.NotEqual(t, existingModelID, auth.ModelID())
	assert.Equal(t, 2, countModels(t, datastore, existingStoreID))
}

func TestNewFindsItsStorePastTheFirstPageOfStores(t *testing.T) {
	// Stores list 100 to a page, oldest id first; 100 older stores push
	// ours onto page two. Missing it would create a second "openplan" store
	// and split every tuple between them.
	datastore := memory.New()
	for index := range 100 {
		createStore(t, datastore, fmt.Sprintf("01J0%022d", index), fmt.Sprintf("decoy-%d", index))
	}
	createStore(t, datastore, "01JZZZZZZZZZZZZZZZZZZZZZZZ", "openplan")

	auth := start(t, datastore, "openplan")

	assert.Equal(t, "01JZZZZZZZZZZZZZZZZZZZZZZZ", auth.StoreID())
}

func TestNewRefusesTwoStoresWithTheConfiguredName(t *testing.T) {
	// Picking one would decide which tuples count.
	datastore := memory.New()
	createStore(t, datastore, existingStoreID, "openplan")
	createStore(t, datastore, otherStoreID, "openplan")

	_, err := authorization.NewWithDatastore(context.Background(), datastore, "openplan")

	require.ErrorContains(t, err, `found 2 stores named "openplan"`)
}

func TestNewRefusesTwoStoredModelsMatchingTheRepositorys(t *testing.T) {
	ctx := context.Background()
	datastore := memory.New()
	first := start(t, datastore, "openplan")
	copyModel(t, datastore, first.StoreID(), first.ModelID(), copiedModelID)

	_, err := authorization.NewWithDatastore(ctx, datastore, "openplan")

	require.ErrorContains(t, err, "found 2 models matching the repository model")
}

func TestNewRefusesAStoreWhoseIDIsUnsafe(t *testing.T) {
	// An id the process cannot trust is one it must not pin itself to.
	datastore := memory.New()
	createStore(t, datastore, "01JAAAA AAAAAAAAAAAAAAAAAA", "openplan")

	_, err := authorization.NewWithDatastore(context.Background(), datastore, "openplan")

	require.ErrorContains(t, err, "unsafe id")
}

func TestNewRefusesAMatchingModelWhoseIDIsUnsafe(t *testing.T) {
	ctx := context.Background()
	datastore := memory.New()
	first := start(t, datastore, "openplan")
	copyModel(t, datastore, first.StoreID(), first.ModelID(), "model\nid")

	_, err := authorization.NewWithDatastore(ctx, datastore, "openplan")

	require.ErrorContains(t, err, "unsafe id")
}

// start runs bootstrap over datastore. Closing the Authorization leaves the
// in-memory datastore usable, so a test can start a second process on it.
func start(t *testing.T, datastore storage.OpenFGADatastore, storeName string) *authorization.Authorization {
	t.Helper()
	auth, err := authorization.NewWithDatastore(context.Background(), datastore, storeName)
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	return auth
}

func createStore(t *testing.T, datastore storage.OpenFGADatastore, id, name string) {
	t.Helper()
	_, err := datastore.CreateStore(context.Background(), &openfgav1.Store{Id: id, Name: name})
	require.NoError(t, err)
}

// copyModel stores the model at modelID again, under newID, in the same store.
func copyModel(t *testing.T, datastore storage.OpenFGADatastore, storeID, modelID, newID string) {
	t.Helper()
	ctx := context.Background()
	model, err := datastore.ReadAuthorizationModel(ctx, storeID, modelID)
	require.NoError(t, err)
	model.Id = newID
	require.NoError(t, datastore.WriteAuthorizationModel(ctx, storeID, model))
}

func countModels(t *testing.T, datastore storage.OpenFGADatastore, storeID string) int {
	t.Helper()
	models, _, err := datastore.ReadAuthorizationModels(context.Background(), storeID, storage.ReadAuthorizationModelsOptions{})
	require.NoError(t, err)
	return len(models)
}

// userOnlyModel is a valid model that differs from the repository's.
func userOnlyModel(id string) *openfgav1.AuthorizationModel {
	return &openfgav1.AuthorizationModel{
		Id:              id,
		SchemaVersion:   "1.1",
		TypeDefinitions: []*openfgav1.TypeDefinition{{Type: "user"}},
	}
}
