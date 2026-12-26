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

// The stored model is compared with the repository's on every start, and a
// false "different" does not fail: it writes a new model version and moves the
// process off the one existing tuples were written against. Each test below
// plants a stored model that differs from the repository's only in form and
// asserts it is adopted, or differs in meaning and asserts it is not.

func TestNewAdoptsAStoredCopyOfTheRepositoryModelDespiteItsID(t *testing.T) {
	// The planted copy carries a server-minted id; the repository model has none.
	datastore := plantModel(t, repositoryModel(t))

	auth := start(t, datastore, "openplan")

	assert.Equal(t, existingModelID, auth.ModelID())
	assert.Equal(t, 1, countModels(t, datastore, existingStoreID))
}

func TestNewAdoptsAStoredModelWithItsTypesInAnotherOrder(t *testing.T) {
	model := repositoryModel(t)
	types := model.GetTypeDefinitions()
	types[0], types[len(types)-1] = types[len(types)-1], types[0]
	datastore := plantModel(t, model)

	auth := start(t, datastore, "openplan")

	assert.Equal(t, existingModelID, auth.ModelID())
	assert.Equal(t, 1, countModels(t, datastore, existingStoreID))
}

func TestNewAdoptsAStoredModelCarryingEmptyMetadata(t *testing.T) {
	// An encoder that materializes the field stores "metadata":{} on a type
	// with no relations, where the DSL transform leaves it unset.
	model := repositoryModel(t)
	typeDefinition(t, model, "user").Metadata = &openfgav1.Metadata{}
	datastore := plantModel(t, model)

	auth := start(t, datastore, "openplan")

	assert.Equal(t, existingModelID, auth.ModelID())
	assert.Equal(t, 1, countModels(t, datastore, existingStoreID))
}

func TestNewAdoptsAStoredModelWithoutEmptyMetadataEntries(t *testing.T) {
	// A derived relation's metadata entry names no assignable types, so a
	// stored model that omits it says the same thing.
	model := repositoryModel(t)
	delete(typeDefinition(t, model, "stack").GetMetadata().GetRelations(), "can_view")
	datastore := plantModel(t, model)

	auth := start(t, datastore, "openplan")

	assert.Equal(t, existingModelID, auth.ModelID())
	assert.Equal(t, 1, countModels(t, datastore, existingStoreID))
}

func TestNewWritesANewModelVersionWhenTheStoredRewriteDiffers(t *testing.T) {
	// can_view on stack reduced to direct assignment: a real change in who
	// may view, so the stored model must not be adopted.
	model := repositoryModel(t)
	typeDefinition(t, model, "stack").GetRelations()["can_view"] = &openfgav1.Userset{
		Userset: &openfgav1.Userset_This{This: &openfgav1.DirectUserset{}},
	}
	datastore := plantModel(t, model)

	auth := start(t, datastore, "openplan")

	assert.NotEqual(t, existingModelID, auth.ModelID())
	assert.Equal(t, 2, countModels(t, datastore, existingStoreID))
}

func TestNewWritesANewModelVersionWhenTheStoredAssignableTypesDiffer(t *testing.T) {
	// owner: [user:*] would let everyone own; [user] is what the repository says.
	model := repositoryModel(t)
	typeDefinition(t, model, "stack").GetMetadata().GetRelations()["owner"].DirectlyRelatedUserTypes = []*openfgav1.RelationReference{{
		Type:               "user",
		RelationOrWildcard: &openfgav1.RelationReference_Wildcard{Wildcard: &openfgav1.Wildcard{}},
	}}
	datastore := plantModel(t, model)

	auth := start(t, datastore, "openplan")

	assert.NotEqual(t, existingModelID, auth.ModelID())
	assert.Equal(t, 2, countModels(t, datastore, existingStoreID))
}

func TestNewFindsItsStorePastTheFirstPageOfStores(t *testing.T) {
	// Stores list 100 to a page, oldest id first; 100 older stores push
	// ours onto page two. Missing it would create a second "openplan" store
	// and split every tuple between them.
	datastore := memory.New()
	createDecoyStores(t, datastore, 100)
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

// Open is for a command beside a running api: it takes the store and model the
// api made, and makes neither. Another store would hold a role the api never
// sees, and another model would be one the api didn't choose.

func TestOpenAdoptsTheStoreAndModelTheAPIMade(t *testing.T) {
	datastore := memory.New()
	api := start(t, datastore, "openplan")

	opened, err := authorization.OpenOverDatastoreForTest(t.Context(), datastore, "openplan")

	require.NoError(t, err)
	t.Cleanup(opened.Close)
	assert.Equal(t, api.StoreID(), opened.StoreID())
	assert.Equal(t, api.ModelID(), opened.ModelID())
}

func TestOpenWithNoStoreOfThatNameMakesNone(t *testing.T) {
	datastore := memory.New()
	start(t, datastore, "openplan")

	_, err := authorization.OpenOverDatastoreForTest(t.Context(), datastore, "opneplan")

	require.ErrorIs(t, err, authorization.ErrNoStore)
	stores, _, listErr := datastore.ListStores(t.Context(), storage.ListStoresOptions{Pagination: storage.NewPaginationOptions(100, "")})
	require.NoError(t, listErr)
	assert.Len(t, stores, 1)
}

func TestOpenOnAnotherVersionsStoreWritesNoModel(t *testing.T) {
	datastore := memory.New()
	createStore(t, datastore, existingStoreID, "openplan")
	require.NoError(t, datastore.WriteAuthorizationModel(t.Context(), existingStoreID, userOnlyModel(existingModelID)))

	_, err := authorization.OpenOverDatastoreForTest(t.Context(), datastore, "openplan")

	require.ErrorIs(t, err, authorization.ErrOtherVersion)
	assert.Equal(t, 1, countModels(t, datastore, existingStoreID))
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

// repositoryModel is the model bootstrap writes, read back from a scratch
// datastore: the public way to get the repository's model as OpenFGA stores it.
func repositoryModel(t *testing.T) *openfgav1.AuthorizationModel {
	t.Helper()
	scratch := memory.New()
	auth := start(t, scratch, "openplan")
	model, err := scratch.ReadAuthorizationModel(context.Background(), auth.StoreID(), auth.ModelID())
	require.NoError(t, err)
	return model
}

// plantModel returns a datastore holding an "openplan" store whose only model
// is model, stored as existingModelID -- what a previous run left behind.
func plantModel(t *testing.T, model *openfgav1.AuthorizationModel) storage.OpenFGADatastore {
	t.Helper()
	datastore := memory.New()
	createStore(t, datastore, existingStoreID, "openplan")
	model.Id = existingModelID
	require.NoError(t, datastore.WriteAuthorizationModel(context.Background(), existingStoreID, model))
	return datastore
}

func typeDefinition(t *testing.T, model *openfgav1.AuthorizationModel, name string) *openfgav1.TypeDefinition {
	t.Helper()
	for _, definition := range model.GetTypeDefinitions() {
		if definition.GetType() == name {
			return definition
		}
	}
	t.Fatalf("model has no type %q", name)
	return nil
}

// createDecoyStores creates count stores with other names, all with ids that
// sort before any "01JA…" id.
func createDecoyStores(t *testing.T, datastore storage.OpenFGADatastore, count int) {
	t.Helper()
	for index := range count {
		createStore(t, datastore, fmt.Sprintf("01J0%022d", index), fmt.Sprintf("decoy-%d", index))
	}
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

// countModels reads one page, larger than any test fills. The page size is
// not optional: Postgres's datastore reads no models for a zero one.
func countModels(t *testing.T, datastore storage.OpenFGADatastore, storeID string) int {
	t.Helper()
	models, _, err := datastore.ReadAuthorizationModels(context.Background(), storeID, storage.ReadAuthorizationModelsOptions{
		Pagination: storage.NewPaginationOptions(100, ""),
	})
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
