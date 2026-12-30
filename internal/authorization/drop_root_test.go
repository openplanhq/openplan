package authorization_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/openfga/language/pkg/go/transformer"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/openfga/openfga/pkg/tuple"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// openplan had a root role up to v0.5.0, written at each start. Its records
// have to be gone before the model without it is used: ListGrants refuses one
// it doesn't know, and with it Access and every platform role change.

// modelWithRoot is the model as v0.5.0 stored it, cut to the platform.
const modelWithRoot = `model
  schema 1.1

type user

type platform
  relations
    define root: [user]
    define admin: [user]
    define editor: [user]
    define viewer: [user]
    define can_administer: admin or root
    define can_edit: can_administer or editor
    define can_view: can_edit or viewer
    define can_create_stack: can_edit
    define can_manage_platform_access: can_administer
`

const ritaWasRoot = `rita was root. openplan has no root role any more, so that role is removed. If they should be an admin and aren't, run "openplan-api make-admin rita" inside the api container.`

// rootStore is a store named name, with modelWithRoot as its only model, where
// rita is root and an admin, and 100 others are root: more than OpenFGA deletes
// in one write.
func rootStore(t *testing.T, datastore storage.OpenFGADatastore, name string) (storeID string) {
	t.Helper()
	storeID = "01" + strings.ToUpper(randomHex(t, 12)) // a ULID: 26 characters
	createStore(t, datastore, storeID, name)
	model, err := transformer.TransformDSLToProto(modelWithRoot)
	require.NoError(t, err)
	model.Id = existingModelID
	require.NoError(t, datastore.WriteAuthorizationModel(t.Context(), storeID, model))
	makeRoot(t, datastore, storeID)
	return storeID
}

func makeRoot(t *testing.T, datastore storage.OpenFGADatastore, storeID string) {
	t.Helper()
	write := func(sub, relation string) {
		require.NoError(t, datastore.Write(t.Context(), storeID, nil, storage.Writes{tuple.NewTupleKey("platform:openplan", relation, "user:"+sub)}))
	}
	write("rita", "root")
	write("rita", "admin")
	for person := range 100 {
		write(fmt.Sprintf("root-%03d", person), "root")
	}
}

// rootsIn is how many root records a store holds.
func rootsIn(t *testing.T, datastore storage.OpenFGADatastore, storeID string) int {
	t.Helper()
	tuples, err := datastore.Read(t.Context(), storeID, storage.ReadFilter{Object: "platform:openplan", Relation: "root"}, storage.ReadOptions{})
	require.NoError(t, err)
	defer tuples.Stop()
	count := 0
	for {
		if _, err := tuples.Next(t.Context()); err != nil {
			require.ErrorIs(t, err, storage.ErrIteratorDone)
			return count
		}
		count++
	}
}

// warnings collects what is logged as a warning until the test ends.
func warnings(t *testing.T) (lines func() []string) {
	t.Helper()
	var buffer bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelWarn})))
	return func() []string {
		var lines []string
		for entry := range strings.Lines(buffer.String()) {
			var line struct{ Msg string }
			require.NoError(t, json.Unmarshal([]byte(entry), &line))
			lines = append(lines, line.Msg)
		}
		return lines
	}
}

// onEachDatastore runs claim in memory and, where there is one, on Postgres.
func onEachDatastore(t *testing.T, claim func(*testing.T, storage.OpenFGADatastore)) {
	t.Helper()
	t.Run("in memory", func(t *testing.T) { claim(t, memory.New()) })
	t.Run("on Postgres", func(t *testing.T) { claim(t, newTestDatastore(t, sizedPool(t, 4))) })
}

// @openspec backend/auth/first-admin#people-who-were-root
func TestNewRemovesRootRecordsAndNamesEachPerson(t *testing.T) {
	onEachDatastore(t, func(t *testing.T, datastore storage.OpenFGADatastore) {
		name := newTestStoreName(t)
		storeID := rootStore(t, datastore, name)
		logged := warnings(t)

		auth := start(t, datastore, name)

		assert.Zero(t, rootsIn(t, datastore, storeID))
		assert.Len(t, logged(), 101) // rita and the 100
		assert.Contains(t, logged(), ritaWasRoot)
		grants, err := auth.ListGrants(t.Context(), authorization.Platform)
		require.NoError(t, err)
		assert.Equal(t, []string{"user:rita admin platform:openplan"}, render(grants))
	})
}

func TestNewRemovesRootRecordsWrittenAfterTheUpgrade(t *testing.T) {
	// Going back to the older release writes them again, under a model that is
	// no longer the newest.
	onEachDatastore(t, func(t *testing.T, datastore storage.OpenFGADatastore) {
		name := newTestStoreName(t)
		storeID := start(t, datastore, name).StoreID()
		makeRoot(t, datastore, storeID)

		start(t, datastore, name)

		assert.Zero(t, rootsIn(t, datastore, storeID))
	})
}

func TestNewWithoutRootRecordsWritesAndLogsNothing(t *testing.T) {
	name := newTestStoreName(t)
	datastore := memory.New()
	start(t, datastore, name)
	logged := warnings(t)

	start(t, tuplesUnwritable{datastore}, name)

	assert.Empty(t, logged())
}

func TestNewStopsWhenRootRecordsCannotBeRemoved(t *testing.T) {
	name := newTestStoreName(t)
	datastore := memory.New()
	storeID := rootStore(t, datastore, name)

	_, err := authorization.NewWithDatastore(t.Context(), tuplesUnwritable{datastore}, name)

	require.ErrorIs(t, err, errTuplesUnwritable)
	assert.Equal(t, 1, countModels(t, datastore, storeID), "the model without root was stored first")
}

func TestNewNamesEachRootBeforeItRemovesThem(t *testing.T) {
	// Nothing else says who they were, so a removal cut short must not come
	// first.
	name := newTestStoreName(t)
	datastore := memory.New()
	rootStore(t, datastore, name)
	logged := warnings(t)

	_, err := authorization.NewWithDatastore(t.Context(), tuplesUnwritable{datastore}, name)

	require.Error(t, err)
	assert.Len(t, logged(), 101) // rita and the 100
}

func TestOpenRemovesRootRecordsToo(t *testing.T) {
	// So that make-admin works after the api of an older release has run.
	name := newTestStoreName(t)
	datastore := memory.New()
	storeID := start(t, datastore, name).StoreID()
	makeRoot(t, datastore, storeID)

	auth, err := authorization.OpenOverDatastoreForTest(t.Context(), datastore, name)

	require.NoError(t, err)
	t.Cleanup(auth.Close)
	assert.Zero(t, rootsIn(t, datastore, storeID))
}

func TestOpenLeavesRootRecordsToAnOlderAPI(t *testing.T) {
	// The api that runs there still answers from them.
	name := newTestStoreName(t)
	datastore := memory.New()
	storeID := rootStore(t, datastore, name)

	_, err := authorization.OpenOverDatastoreForTest(context.Background(), datastore, name)

	require.ErrorIs(t, err, authorization.ErrOtherVersion)
	assert.Equal(t, 101, rootsIn(t, datastore, storeID))
}
