package authorization_test

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	grpc_ctxtags "github.com/grpc-ecosystem/go-grpc-middleware/tags"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/server"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// ListObjects decides what a list shows in one question instead of a Check per
// row (#1070). What holds it to that: its answer is the set a Check on every
// object gives, for every kind of subject; it is whole or it is an error; it
// runs the algorithm measured; and it runs over the pool the api has.

func TestListObjectsNamesTheObjectsTheSubjectHoldsThePermissionOn(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationViewer)
	grant(t, auth, "alice", "two", authorization.RelationOwner)
	grant(t, auth, "bob", "three", authorization.RelationOwner)

	stacks, err := auth.ListObjects(ctx, "alice", authorization.RelationCanView, authorization.TypeStack)

	require.NoError(t, err)
	assert.Equal(t, set("one", "two"), stacks)
}

func TestListObjectsNamesNothingForASubjectWithNoRole(t *testing.T) {
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationViewer)

	stacks, err := auth.ListObjects(context.Background(), "nobody", authorization.RelationCanView, authorization.TypeStack)

	require.NoError(t, err)
	assert.Equal(t, set(), stacks)
}

// The stacks a list may show are those a Check would allow, whatever kind of
// subject asks: the platform's roles reach every stack through its parent, a
// stack's roles reach their stack and, as its members, the catalog it is in.
// 120 stacks is more than two Check batches; one in twenty of them is six.
func TestListObjectsNamesEveryObjectACheckWouldAllow(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	auth := startOver(t, pool, newTestStoreName(t))
	stacks := seedTenant(t, auth, 120)
	catalogs := []authorization.Object{catalogObject(t, "default"), catalogObject(t, "other")}
	for sub, shape := range map[string]struct {
		grants  []authorization.Grant
		visible int // stacks can_view names, worked out from the grants
	}{
		"nobody": {nil, 0},
		"nia":    {everyTwentieth(t, "nia", stacks, authorization.RelationViewer), 6},
		"olive":  {onEvery(t, "olive", stacks, authorization.RelationOwner), 120},
		"pia":    {onThePlatform(t, "pia", authorization.RelationViewer), 120},
		"eddie":  {onThePlatform(t, "eddie", authorization.RelationEditor), 120},
		// ada reaches stack-000 twice, as admin and as owner: named once.
		"ada": {append(onThePlatform(t, "ada", authorization.RelationAdmin), newGrant(t, "ada", "stack-000", authorization.RelationOwner)), 120},
		"mo":  {[]authorization.Grant{newGrant(t, "mo", "stack-007", authorization.RelationOperator)}, 1},
	} {
		t.Run(sub, func(t *testing.T) {
			if len(shape.grants) > 0 {
				require.NoError(t, auth.Ensure(ctx, shape.grants...))
			}
			for _, relation := range []authorization.Relation{
				authorization.RelationCanView,
				authorization.RelationCanOperate,
				authorization.RelationCanApprove,
				authorization.RelationCanManageAccess,
			} {
				listed, err := auth.ListObjects(ctx, sub, relation, authorization.TypeStack)

				require.NoError(t, err, relation)
				assert.Equal(t, allowedBy(ctx, t, auth, sub, relation, stacks), listed, "%s on every stack", relation)
			}
			for _, relation := range []authorization.Relation{authorization.RelationCanView, authorization.RelationCanManage} {
				listed, err := auth.ListObjects(ctx, sub, relation, authorization.TypeCatalog)

				require.NoError(t, err, relation)
				assert.Equal(t, allowedBy(ctx, t, auth, sub, relation, catalogs), listed, "%s on every catalog", relation)
			}
			visible, err := auth.ListObjects(ctx, sub, authorization.RelationCanView, authorization.TypeStack)
			require.NoError(t, err)
			assert.Len(t, visible, shape.visible)
		})
	}
}

// Upstream answers 1,000 objects at most unless told otherwise, with no error
// past them. A platform viewer sees every stack, here 1,100 of them.
func TestListObjectsNamesMoreObjectsThanUpstreamsCap(t *testing.T) {
	ctx := t.Context()
	auth := startOver(t, testPool(t), newTestStoreName(t))
	seedTenant(t, auth, 1100)
	require.NoError(t, auth.Ensure(ctx, onThePlatform(t, "pia", authorization.RelationViewer)...))

	visible, err := auth.ListObjects(ctx, "pia", authorization.RelationCanView, authorization.TypeStack)

	require.NoError(t, err)
	assert.Len(t, visible, 1100)
}

// A list's reads run over the same pool as everything else the api does, and
// mustn't hold a connection while they wait for another (#995). This shows a
// list of 300 stacks, and the catalog they are in, completes over a pool of
// one; what guarantees it is each read giving its connection back before its
// first row, TestAReadGivesItsConnectionBackBeforeItsFirstRow's claim, and a
// pipeline buffer holds 128 messages of up to 100 objects, so no list this size
// makes a stage wait on the next with a read still open.
func TestAListIsAnsweredOverOneConnectionHoweverManyStacksItNames(t *testing.T) {
	pool := sizedPool(t, 1)
	auth := startOver(t, pool, newTestStoreName(t))
	stacks := seedTenant(t, auth, 300)
	require.NoError(t, auth.Ensure(t.Context(), onEvery(t, "vera", stacks, authorization.RelationViewer)...))
	ctx := patient(t)
	for name, list := range map[string]struct {
		sub        string
		objectType authorization.ObjectType
		want       int
	}{
		"every stack, for a viewer of them all":       {"vera", authorization.TypeStack, 300},
		"the catalog, for a viewer of every stack":    {"vera", authorization.TypeCatalog, 1},
		"the catalog, for someone who is in no stack": {"nobody", authorization.TypeCatalog, 0},
	} {
		t.Run(name, func(t *testing.T) {
			listed, err := auth.ListObjects(ctx, list.sub, authorization.RelationCanView, list.objectType)

			require.NoError(t, err)
			assert.Len(t, listed, list.want)
		})
	}
}

// The same pool of one with the pipeline buffering nothing between its stages:
// a read that kept its connection while its stage waited to hand a row on
// would wait for the next stage's read, and that for the connection, so the
// list would come back short of the catalog at the end of the test's patience.
func TestAListIsAnsweredOverOneConnectionWhenThePipelineBuffersNothing(t *testing.T) {
	pool := sizedPool(t, 1)
	auth := startOver(t, pool, newTestStoreName(t))
	stacks := seedTenant(t, auth, 50)
	require.NoError(t, auth.Ensure(t.Context(), onEvery(t, "vera", stacks, authorization.RelationViewer)...))
	engine, err := server.NewServerWithOpts(append(authorization.ServerOptionsForTest(newTestDatastore(t, pool)),
		// One worker per stage too, so the in-flight capacity between the two
		// reading stages stays a handful whatever upstream's default, and 50
		// rows are always more than it.
		server.WithListObjectsBufferCapacity(1), server.WithListObjectsChunkSize(1), server.WithListObjectsNumProcs(1))...)
	require.NoError(t, err)
	t.Cleanup(engine.Close)

	response, err := engine.ListObjects(patient(t), &openfgav1.ListObjectsRequest{
		StoreId:              auth.StoreID(),
		AuthorizationModelId: auth.ModelID(),
		Type:                 string(authorization.TypeCatalog),
		Relation:             authorization.RelationCanView.String(),
		User:                 "user:vera",
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"catalog:default"}, response.GetObjects())
}

// A list asked with no time left is an error, never an empty list that reads
// as "sees nothing". It pins the contract: upstream refuses a context that
// has already ended before it starts listing, so the late-answer guard is
// proven by the stalled list below, not here.
func TestAListWithNoTimeLeftIsAnErrorNotAShortList(t *testing.T) {
	for name, ended := range map[string]func(context.Context) (context.Context, context.CancelFunc){
		"cancelled": func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			cancel()
			return ctx, cancel
		},
		"past its deadline": func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithDeadline(ctx, time.Now().Add(-time.Second))
		},
	} {
		t.Run(name, func(t *testing.T) {
			auth, _ := newAuthorization(t)
			grant(t, auth, "alice", "one", authorization.RelationViewer)
			ctx, cancel := ended(context.Background())
			defer cancel()

			stacks, err := auth.ListObjects(ctx, "alice", authorization.RelationCanView, authorization.TypeStack)

			require.Error(t, err)
			assert.Nil(t, stacks)
		})
	}
}

// Upstream answers a context that ends while it lists with the objects found
// so far and no error (openfga v1.23.0, pkg/server/commands/list_objects.go).
// alice views two stacks, the read that finds them yields one and then stalls,
// and after the 30 seconds a question gets the answer must be the error, not
// the one stack.
func TestAListThatRunsOutOfTimeIsAnErrorNotTheObjectsFoundSoFar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stalled := &afterRows{OpenFGADatastore: memory.New(), rows: 1, then: func(ctx context.Context) error {
			select {
			case <-time.After(time.Hour):
				return storage.ErrIteratorDone
			case <-ctx.Done():
				return ctx.Err()
			}
		}}
		auth, err := authorization.NewWithDatastore(t.Context(), stalled, "openplan")
		require.NoError(t, err)
		defer auth.Close()
		grant(t, auth, "alice", "one", authorization.RelationViewer)
		grant(t, auth, "alice", "two", authorization.RelationViewer)
		// Longer than a list may take, on the test's fake clock, so one with
		// no limit of its own fails here instead of hanging.
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		asked := time.Now()

		stacks, err := auth.ListObjects(ctx, "alice", authorization.RelationCanView, authorization.TypeStack)

		require.Error(t, err)
		assert.Nil(t, stacks)
		assert.Equal(t, 30*time.Second, time.Since(asked))
	})
}

// A read that fails with an error that unwraps to a context's while the list's
// own context is alive, as pgx's connect_timeout fails, must fail the list:
// upstream's pipeline takes such an error for the caller's cancellation and
// answers with the objects found so far, here one of alice's two stacks.
func TestAReadThatFailsLikeATimeoutFailsTheListRatherThanShortensIt(t *testing.T) {
	failing := &afterRows{OpenFGADatastore: memory.New(), rows: 1, then: func(context.Context) error {
		return fmt.Errorf("sql error: %w", context.DeadlineExceeded)
	}}
	auth := start(t, authorization.WholeReadsForTest(failing), "openplan")
	grant(t, auth, "alice", "one", authorization.RelationViewer)
	grant(t, auth, "alice", "two", authorization.RelationViewer)

	stacks, err := auth.ListObjects(context.Background(), "alice", authorization.RelationCanView, authorization.TypeStack)

	require.Error(t, err)
	assert.Nil(t, stacks)
}

// The weighted-graph pipeline is the algorithm measured, a tenant's visible
// stacks in 7 statements whatever its size; the library runs the reverse
// expansion unless told. Upstream says which one ran in a tag on the request.
func TestListObjectsRunsTheWeightedGraphPipeline(t *testing.T) {
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationViewer)
	tags := grpc_ctxtags.NewTags()
	ctx := grpc_ctxtags.SetInContext(context.Background(), tags)

	_, err := auth.ListObjects(ctx, "alice", authorization.RelationCanView, authorization.TypeStack)

	require.NoError(t, err)
	assert.Equal(t, true, tags.Values()["request.weighted_graph"])
}

func TestListObjectsReturnsAnErrorWhenOpenFGARejectsTheQuestion(t *testing.T) {
	// "nonsense" is well-formed, so it passes NewRelation, but the stack type
	// does not declare it: OpenFGA answers with an error, not with no stacks.
	auth, _ := newAuthorization(t)

	stacks, err := auth.ListObjects(context.Background(), "alice", relation(t, "nonsense"), authorization.TypeStack)

	require.ErrorContains(t, err, "nonsense")
	assert.Nil(t, stacks)
}

func TestListObjectsRefusesAnUnsafeSubjectAsInvalidInput(t *testing.T) {
	// "alice#member" would ask about a userset, not about alice.
	auth, _ := newAuthorization(t)

	_, err := auth.ListObjects(context.Background(), "alice#member", authorization.RelationCanView, authorization.TypeStack)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestListObjectsRefusesAZeroRelationAsInvalidInput(t *testing.T) {
	auth, _ := newAuthorization(t)

	_, err := auth.ListObjects(context.Background(), "alice", authorization.Relation{}, authorization.TypeStack)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestListObjectsRefusesATypeThatForgesAPrefixAsInvalidInput(t *testing.T) {
	// "stack:evil" would put a second type in the question.
	auth, _ := newAuthorization(t)

	_, err := auth.ListObjects(context.Background(), "alice", authorization.RelationCanView, authorization.ObjectType("stack:evil"))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

// afterRows is a datastore whose reads from a user yield rows rows and then
// end the way then says.
type afterRows struct {
	storage.OpenFGADatastore
	rows int
	then func(context.Context) error
}

func (store *afterRows) ReadStartingWithUser(ctx context.Context, storeID string, filter storage.ReadStartingWithUserFilter, options storage.ReadStartingWithUserOptions) (storage.TupleIterator, error) {
	rows, err := store.OpenFGADatastore.ReadStartingWithUser(ctx, storeID, filter, options)
	return &rowsThen{TupleIterator: rows, left: store.rows, then: store.then}, err
}

type rowsThen struct {
	storage.TupleIterator
	left int
	then func(context.Context) error
}

func (rows *rowsThen) Next(ctx context.Context) (*openfgav1.Tuple, error) {
	if rows.left > 0 {
		rows.left--
		return rows.TupleIterator.Next(ctx)
	}
	return nil, rows.then(ctx)
}

// seedTenant is a tenant as the api makes one: count stacks, "stack-000"
// upward, each linked to the platform and in catalog "default"; and a catalog
// "other", linked to the platform, that no stack is in. It returns the stacks.
func seedTenant(t *testing.T, auth *authorization.Authorization, count int) []authorization.Object {
	t.Helper()
	stacks := make([]authorization.Object, count)
	ids := make([]string, count)
	grants := make([]authorization.Grant, 0, count+2)
	for index := range count {
		ids[index] = fmt.Sprintf("stack-%03d", index)
		stacks[index] = stackObject(t, ids[index])
		grants = append(grants, parentOf(t, stacks[index]))
	}
	grants = append(grants, parentOf(t, catalogObject(t, "default")), parentOf(t, catalogObject(t, "other")))
	grants = append(grants, catalogGrants(t, ids...)...)
	require.NoError(t, auth.Ensure(t.Context(), grants...))
	return stacks
}

// parentOf links object to the platform, the edge that lets platform roles
// reach it.
func parentOf(t *testing.T, object authorization.Object) authorization.Grant {
	t.Helper()
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, object, authorization.RelationParent)
	require.NoError(t, err)
	return parent
}

// onThePlatform gives sub relation on the platform.
func onThePlatform(t *testing.T, sub string, relation authorization.Relation) []authorization.Grant {
	t.Helper()
	grant, err := authorization.NewGrant(subject(t, sub), authorization.Platform, relation)
	require.NoError(t, err)
	return []authorization.Grant{grant}
}

// onEvery gives sub relation on each of stacks.
func onEvery(t *testing.T, sub string, stacks []authorization.Object, relation authorization.Relation) []authorization.Grant {
	t.Helper()
	grants := make([]authorization.Grant, len(stacks))
	for index, stack := range stacks {
		grants[index] = newGrant(t, sub, stack.ID(), relation)
	}
	return grants
}

// everyTwentieth gives sub relation on stacks 0, 20, 40 and so on.
func everyTwentieth(t *testing.T, sub string, stacks []authorization.Object, relation authorization.Relation) []authorization.Grant {
	t.Helper()
	var grants []authorization.Grant
	for index := 0; index < len(stacks); index += 20 {
		grants = append(grants, newGrant(t, sub, stacks[index].ID(), relation))
	}
	return grants
}

// allowedBy is the ids among objects that a Check allows sub relation on.
func allowedBy(ctx context.Context, t *testing.T, auth *authorization.Authorization, sub string, relation authorization.Relation, objects []authorization.Object) map[string]struct{} {
	t.Helper()
	checks := make([]authorization.Check, len(objects))
	for index, object := range objects {
		checks[index] = authorization.Check{Relation: relation, Object: object}
	}
	answers, err := auth.CanAll(ctx, sub, checks)
	require.NoError(t, err)
	allowed := set()
	for index, yes := range answers {
		if yes {
			allowed[objects[index].ID()] = struct{}{}
		}
	}
	return allowed
}

func set(ids ...string) map[string]struct{} {
	members := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		members[id] = struct{}{}
	}
	return members
}
