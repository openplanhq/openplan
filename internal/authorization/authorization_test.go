package authorization_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/openfga/openfga/pkg/tuple"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// These run the real embedded engine over OpenFGA's in-memory datastore, as
// NewWithDatastore intends: what a permission resolves to comes from the
// actual model, not from a stub of it.

func TestCanAllowsAPermissionTheSubjectsRoleCarries(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationViewer)

	allowed, err := auth.Can(ctx, "alice", authorization.RelationCanView, stackObject(t, "one"))

	require.NoError(t, err)
	assert.True(t, allowed)
}

func TestCanDeniesAPermissionTheSubjectsRoleLacks(t *testing.T) {
	// viewer is the bottom rung: it does not reach can_operate.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationViewer)

	allowed, err := auth.Can(ctx, "alice", authorization.RelationCanOperate, stackObject(t, "one"))

	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestCanDeniesAGrantOnAnotherStack(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)

	allowed, err := auth.Can(ctx, "alice", authorization.RelationCanView, stackObject(t, "two"))

	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestCanRefusesAnUnsafeSubjectAsInvalidInput(t *testing.T) {
	// "alice#member" would ask about a userset, not about alice.
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	_, err := auth.Can(ctx, "alice#member", authorization.RelationCanView, stackObject(t, "one"))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestCanRefusesAnOverlongSubjectAsInvalidInput(t *testing.T) {
	// "user:" and 600 characters is past OpenFGA's 512: a long sub from an
	// identity provider must read as invalid input, not as OpenFGA failing.
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	_, err := auth.Can(ctx, strings.Repeat("a", 600), authorization.RelationCanView, stackObject(t, "one"))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestCanRefusesAZeroObjectAsInvalidInput(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	_, err := auth.Can(ctx, "alice", authorization.RelationCanView, authorization.Object{})

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestCanRefusesAZeroRelationAsInvalidInput(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	_, err := auth.Can(ctx, "alice", authorization.Relation{}, stackObject(t, "one"))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

// OpenFGA failing to answer must surface as an error and never as a decision:
// a swallowed failure reads as "denied" at best and, for a mutation, as a
// change that happened when it did not.

func TestCanReturnsAnErrorWhenOpenFGARejectsTheQuestion(t *testing.T) {
	// "nonsense" is well-formed, so it passes NewRelation, but the stack type
	// does not declare it: OpenFGA answers with an error, not with false.
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	allowed, err := auth.Can(ctx, "alice", relation(t, "nonsense"), stackObject(t, "one"))

	require.ErrorContains(t, err, "stack#nonsense")
	assert.False(t, allowed)
}

func TestCanReturnsAnErrorWhenTheContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	cancel()

	allowed, err := auth.Can(ctx, "alice", authorization.RelationCanView, stackObject(t, "one"))

	require.Error(t, err)
	assert.False(t, allowed)
}

func TestCanAllReturnsAnErrorWhenOneCheckCannotBeAnswered(t *testing.T) {
	// BatchCheck reports the bad question as a per-item error while answering
	// the others; ignoring it would read as a denial.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	checks := []authorization.Check{
		{Relation: authorization.RelationCanView, Object: stackObject(t, "one")},
		{Relation: relation(t, "nonsense"), Object: stackObject(t, "one")},
	}

	answers, err := auth.CanAll(ctx, "alice", checks)

	require.ErrorContains(t, err, "stack#nonsense")
	assert.Nil(t, answers)
}

func TestCanAllReturnsAnErrorWhenOpenFGARejectsTheWholeBatch(t *testing.T) {
	// OpenFGA reads the model before it answers any check in a batch, so a
	// datastore that cannot read it fails the whole BatchCheck rather than
	// one item. Nothing is granted first: a write would read the model too.
	ctx := context.Background()
	auth := start(t, modelUnreadable{memory.New()}, "openplan")
	checks := []authorization.Check{
		{Relation: authorization.RelationCanView, Object: stackObject(t, "one")},
		{Relation: authorization.RelationCanOperate, Object: stackObject(t, "one")},
	}

	answers, err := auth.CanAll(ctx, "alice", checks)

	require.ErrorContains(t, err, "batch check:")
	assert.Nil(t, answers)
}

func TestCanAllReturnsAnErrorWhenTheContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	cancel()

	answers, err := auth.CanAll(ctx, "alice", []authorization.Check{{Relation: authorization.RelationCanView, Object: stackObject(t, "one")}})

	require.Error(t, err)
	assert.Nil(t, answers)
}

func TestGrantReturnsAnErrorWhenOpenFGARefusesTheWriteAndWritesNothing(t *testing.T) {
	// alice's grant is already stored, so OpenFGA refuses the whole write;
	// bob's grant beside it must not land on its own.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)

	err := auth.Grant(ctx,
		newGrant(t, "alice", "one", authorization.RelationOwner),
		newGrant(t, "bob", "one", authorization.RelationViewer))

	require.Error(t, err)
	assert.Equal(t, []string{"user:alice owner stack:one"}, listGrants(t, auth, "one"))
}

func TestRevokeReturnsAnErrorWhenOpenFGARefusesTheDeleteAndRemovesNothing(t *testing.T) {
	// bob holds nothing, so OpenFGA refuses the whole delete; alice's grant
	// beside it must survive.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)

	err := auth.Revoke(ctx,
		newGrant(t, "alice", "one", authorization.RelationOwner),
		newGrant(t, "bob", "one", authorization.RelationViewer))

	require.Error(t, err)
	assert.Equal(t, []string{"user:alice owner stack:one"}, listGrants(t, auth, "one"))
}

func TestCanAllWithNoChecksAnswersNothing(t *testing.T) {
	auth, _ := newAuthorization(t)

	answers, err := auth.CanAll(context.Background(), "alice", nil)

	require.NoError(t, err)
	assert.Nil(t, answers)
}

func TestCanAllAnswersEachCheckInInputOrderAcrossBatches(t *testing.T) {
	// 52 checks is two OpenFGA batches (50 + 2). Alternating an allowed and a
	// denied question means any answer landing at the wrong index -- within a
	// batch or across the boundary -- flips a value.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationViewer)
	checks, want := alternatingViewOperateChecks(t, stackObject(t, "one"), 52)

	answers, err := auth.CanAll(ctx, "alice", checks)

	require.NoError(t, err)
	assert.Equal(t, want, answers)
}

func TestCanAllRefusesAnUnsafeSubjectAsInvalidInput(t *testing.T) {
	auth, _ := newAuthorization(t)
	checks := []authorization.Check{{Relation: authorization.RelationCanView, Object: stackObject(t, "one")}}

	_, err := auth.CanAll(context.Background(), "*", checks)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestCanAllRefusesABatchHoldingOneInvalidCheck(t *testing.T) {
	// The bad check sits in the second batch, after a first batch that would
	// have answered fine: no partial answer may come back.
	auth, _ := newAuthorization(t)
	checks, _ := alternatingViewOperateChecks(t, stackObject(t, "one"), 51)
	checks = append(checks, authorization.Check{Relation: authorization.RelationCanView})

	answers, err := auth.CanAll(context.Background(), "alice", checks)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
	assert.Nil(t, answers)
}

func TestListGrantsReturnsGrantsSortedBySubjectThenRelation(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grant(t, auth, "carol", "one", authorization.RelationViewer)
	grant(t, auth, "alice", "one", authorization.RelationViewer)
	grant(t, auth, "alice", "one", authorization.RelationOwner)

	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))

	require.NoError(t, err)
	assert.Equal(t, []string{
		"user:alice owner stack:one",
		"user:alice viewer stack:one",
		"user:carol viewer stack:one",
	}, render(grants))
}

func TestListGrantsSkipsThePlatformParentEdge(t *testing.T) {
	// Every stack carries {platform:openplan, parent, stack:X}; it is stored
	// but it is not someone's access.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "one"), authorization.RelationParent)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(ctx, parent))
	grant(t, auth, "alice", "one", authorization.RelationOwner)

	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))

	require.NoError(t, err)
	assert.Equal(t, []string{"user:alice owner stack:one"}, render(grants))
}

func TestListGrantsReadsEveryPage(t *testing.T) {
	// One page holds 100 tuples, so 101 grants forces a continuation token.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	grantViewers(t, auth, "one", 101)

	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))

	require.NoError(t, err)
	require.Len(t, grants, 101)
	assert.Equal(t, "user:user-000", grants[0].Subject().String())
	assert.Equal(t, "user:user-100", grants[100].Subject().String())
}

func TestListGrantsFailsWhenTheStoreHoldsATupleOpenFGAWouldNeverWrite(t *testing.T) {
	// A stored can_view means a corrupt store or the wrong one. Skipping it
	// would return a shorter list that looks ordinary, so the call fails. It
	// is planted straight into the datastore because the server refuses it.
	ctx := context.Background()
	auth, datastore := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	require.NoError(t, datastore.Write(ctx, auth.StoreID(), nil, storage.Writes{
		tuple.NewTupleKey("stack:one", "can_view", "user:mallory"),
	}))

	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))

	require.ErrorContains(t, err, "tuple is malformed")
	assert.Nil(t, grants)
}

func TestListGrantsFailsWhenTheStoreHoldsATupleTheModelCannotStore(t *testing.T) {
	// The stack's owner relation takes users only, so OpenFGA would never
	// have written the platform there. It is planted straight into the
	// datastore because the server refuses it.
	ctx := context.Background()
	auth, datastore := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	require.NoError(t, datastore.Write(ctx, auth.StoreID(), nil, storage.Writes{
		tuple.NewTupleKey("stack:one", "owner", "platform:openplan"),
	}))

	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))

	require.ErrorContains(t, err, "tuple is malformed")
	assert.Nil(t, grants)
}

func TestListGrantsLeavesRootOffThePlatformsGrants(t *testing.T) {
	// Root is seeded at boot, not granted, so the platform's access list
	// shows the roles the grant API manages and nothing else.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	root, err := authorization.NewStructuralRelationship(subject(t, "rooty"), authorization.Platform, authorization.RelationRoot)
	require.NoError(t, err)
	admin, err := authorization.NewGrant(subject(t, "ada"), authorization.Platform, authorization.RelationAdmin)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(ctx, root, admin))

	grants, err := auth.ListGrants(ctx, authorization.Platform)

	require.NoError(t, err)
	assert.Equal(t, []string{"user:ada admin platform:openplan"}, render(grants))
}

func TestListGrantsRefusesAZeroObjectAsInvalidInput(t *testing.T) {
	auth, _ := newAuthorization(t)

	_, err := auth.ListGrants(context.Background(), authorization.Object{})

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestStackRolesOfReturnsTheSubjectsRoleOnEachStack(t *testing.T) {
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	grant(t, auth, "alice", "two", authorization.RelationViewer)

	roles, err := auth.StackRolesOf(context.Background(), "alice")

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"user:alice owner stack:one", "user:alice viewer stack:two"}, render(roles))
}

func TestStackRolesOfLeavesOutEveryoneElsesRoles(t *testing.T) {
	// "ali" would match alice's tuples if a subject were ever read as a prefix.
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)

	roles, err := auth.StackRolesOf(context.Background(), "ali")

	require.NoError(t, err)
	assert.Empty(t, roles)
}

func TestStackRolesOfLeavesOutAPlatformRole(t *testing.T) {
	// ada reaches stack one through its parent edge, and holds no role on it.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "one"), authorization.RelationParent)
	require.NoError(t, err)
	admin, err := authorization.NewGrant(subject(t, "ada"), authorization.Platform, authorization.RelationAdmin)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(ctx, parent, admin))

	roles, err := auth.StackRolesOf(ctx, "ada")

	require.NoError(t, err)
	assert.Empty(t, roles)
}

func TestStackRolesOfReadsEveryPage(t *testing.T) {
	// One page holds 100 tuples, so 101 stacks forces a continuation token.
	auth, _ := newAuthorization(t)
	for index := range 101 {
		grant(t, auth, "alice", fmt.Sprintf("stack-%03d", index), authorization.RelationViewer)
	}

	roles, err := auth.StackRolesOf(context.Background(), "alice")

	require.NoError(t, err)
	assert.Len(t, roles, 101)
}

func TestStackRolesOfOnPostgresReturnsOnlyTheSubjectsRoles(t *testing.T) {
	// The datastore does the filtering, and in production that is Postgres's
	// own query rather than the in-memory one the tests around this run on.
	auth, err := authorization.New(context.Background(), testPool(t), newTestStoreName(t))
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	grant(t, auth, "bob", "one", authorization.RelationViewer)
	grant(t, auth, "alice", "two", authorization.RelationViewer)

	roles, err := auth.StackRolesOf(context.Background(), "alice")

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"user:alice owner stack:one", "user:alice viewer stack:two"}, render(roles))
}

func TestStackRolesOfFailsWhenTheStoreHoldsATupleOpenFGAWouldNeverWrite(t *testing.T) {
	// A stored can_view means a corrupt store or the wrong one, so what it
	// says about alice can't be counted as a role.
	ctx := context.Background()
	auth, datastore := newAuthorization(t)
	require.NoError(t, datastore.Write(ctx, auth.StoreID(), nil, storage.Writes{
		tuple.NewTupleKey("stack:one", "can_view", "user:alice"),
	}))

	roles, err := auth.StackRolesOf(ctx, "alice")

	require.ErrorContains(t, err, "tuple is malformed")
	assert.Nil(t, roles)
}

func TestStackRolesOfFailsWhenTheStoreAnswersAboutSomeoneElse(t *testing.T) {
	// Taken as alice's, bob's role would let in someone who holds none.
	auth := start(t, subjectIgnored{memory.New()}, "openplan")
	grant(t, auth, "bob", "one", authorization.RelationOwner)

	roles, err := auth.StackRolesOf(context.Background(), "alice")

	require.ErrorContains(t, err, "tuple is malformed")
	assert.Nil(t, roles)
}

func TestStackRolesOfReturnsAnErrorWhenTheTuplesCannotBeRead(t *testing.T) {
	// An empty answer would read as holding no role.
	auth := start(t, tuplesUnreadable{memory.New()}, "openplan")

	roles, err := auth.StackRolesOf(context.Background(), "alice")

	require.ErrorContains(t, err, "read stack roles:")
	assert.Nil(t, roles)
}

func TestStackRolesOfRefusesAnUnsafeSubjectAsInvalidInput(t *testing.T) {
	// "user:*" would ask for everyone's roles, not for alice's.
	auth, _ := newAuthorization(t)

	_, err := auth.StackRolesOf(context.Background(), "*")

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestGrantWritesEveryGrantInOneCall(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	owner := newGrant(t, "alice", "one", authorization.RelationOwner)
	viewer := newGrant(t, "bob", "one", authorization.RelationViewer)

	require.NoError(t, auth.Grant(ctx, owner, viewer))

	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))
	require.NoError(t, err)
	assert.Equal(t, []string{"user:alice owner stack:one", "user:bob viewer stack:one"}, render(grants))
}

func TestGrantAcceptsOneRoleOnTwoStacksInOneCall(t *testing.T) {
	// Same subject and relation, different objects: not duplicates.
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	err := auth.Grant(ctx,
		newGrant(t, "alice", "one", authorization.RelationOwner),
		newGrant(t, "alice", "two", authorization.RelationOwner))

	require.NoError(t, err)
	assert.Equal(t, []string{"user:alice owner stack:two"}, listGrants(t, auth, "two"))
}

func TestGrantAcceptsTwoRolesOnOneStackInOneCall(t *testing.T) {
	// Same subject and object, different relations: not duplicates.
	ctx := context.Background()
	auth, _ := newAuthorization(t)

	err := auth.Grant(ctx,
		newGrant(t, "alice", "one", authorization.RelationOwner),
		newGrant(t, "alice", "one", authorization.RelationViewer))

	require.NoError(t, err)
	assert.Equal(t, []string{"user:alice owner stack:one", "user:alice viewer stack:one"}, listGrants(t, auth, "one"))
}

func TestGrantRefusesAnEmptyMutation(t *testing.T) {
	auth, _ := newAuthorization(t)

	err := auth.Grant(context.Background())

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestGrantRefusesTheSameGrantTwiceInOneCall(t *testing.T) {
	// OpenFGA rejects a request carrying a tuple twice; it is caught as
	// invalid input before the round trip.
	auth, _ := newAuthorization(t)
	owner := newGrant(t, "alice", "one", authorization.RelationOwner)

	err := auth.Grant(context.Background(), owner, owner)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestGrantRefusesAZeroValueGrantAndWritesNothing(t *testing.T) {
	// A literal Grant{} must not reach the store, and the valid grant beside it
	// must not land on its own either.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	owner := newGrant(t, "alice", "one", authorization.RelationOwner)

	err := auth.Grant(ctx, owner, authorization.Grant{})

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
	grants, err := auth.ListGrants(ctx, stackObject(t, "one"))
	require.NoError(t, err)
	assert.Empty(t, grants)
}

func TestRevokeRemovesTheGrantAndItsAccess(t *testing.T) {
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	owner := newGrant(t, "alice", "one", authorization.RelationOwner)
	require.NoError(t, auth.Grant(ctx, owner))

	require.NoError(t, auth.Revoke(ctx, owner))

	allowed, err := auth.Can(ctx, "alice", authorization.RelationCanView, stackObject(t, "one"))
	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestEnsureAddsWhatIsMissingBesideWhatIsThere(t *testing.T) {
	auth, datastore := newAuthorization(t)
	require.NoError(t, auth.Ensure(context.Background(), catalogGrants(t, "one")...))

	require.NoError(t, auth.Ensure(context.Background(), catalogGrants(t, "one", "two")...))

	assert.Equal(t, []string{"stack:one#member", "stack:two#member"}, catalogViewers(t, auth, datastore))
}

func TestEnsureWritesMoreGrantsThanOneWriteTakes(t *testing.T) {
	// OpenFGA refuses more than 100 tuples in one write.
	auth, datastore := newAuthorization(t)
	stacks := make([]string, 201)
	for index := range stacks {
		stacks[index] = fmt.Sprintf("stack-%03d", index)
	}

	require.NoError(t, auth.Ensure(context.Background(), catalogGrants(t, stacks...)...))

	assert.Len(t, catalogViewers(t, auth, datastore), 201)
}

func TestEnsureSucceedsWhenAnotherReplicaWritesFirst(t *testing.T) {
	// Two replicas starting together both find the grant missing. The one that
	// writes second is refused, though what it wanted is now there.
	datastore := &beatenOnce{OpenFGADatastore: memory.New()}
	auth := start(t, datastore, "openplan")

	require.NoError(t, auth.Ensure(context.Background(), catalogGrants(t, "one")...))

	assert.Equal(t, []string{"stack:one#member"}, catalogViewers(t, auth, datastore))
}

func TestEnsureReturnsAnErrorWhenTheWriteKeepsFailing(t *testing.T) {
	auth := start(t, tuplesUnwritable{memory.New()}, "openplan")

	err := auth.Ensure(context.Background(), catalogGrants(t, "one")...)

	require.ErrorContains(t, err, "ensure: ")
}

func TestRevokeRefusesAnEmptyMutation(t *testing.T) {
	auth, _ := newAuthorization(t)

	err := auth.Revoke(context.Background())

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestRevokeAllRemovesEveryGrantOnTheObject(t *testing.T) {
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	grant(t, auth, "bob", "one", authorization.RelationViewer)

	require.NoError(t, auth.RevokeAll(context.Background(), stackObject(t, "one")))

	assert.Empty(t, listGrants(t, auth, "one"))
}

func TestRevokeAllCutsThePlatformsReachToTheObject(t *testing.T) {
	// A platform admin reaches a stack through its parent edge, which
	// ListGrants leaves out and Revoke can't name.
	ctx := context.Background()
	auth, _ := newAuthorization(t)
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "one"), authorization.RelationParent)
	require.NoError(t, err)
	admin, err := authorization.NewGrant(subject(t, "ada"), authorization.Platform, authorization.RelationAdmin)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(ctx, parent, admin))

	require.NoError(t, auth.RevokeAll(ctx, stackObject(t, "one")))

	allowed, err := auth.Can(ctx, "ada", authorization.RelationCanView, stackObject(t, "one"))
	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestRevokeAllLeavesOtherObjectsAlone(t *testing.T) {
	auth, _ := newAuthorization(t)
	grant(t, auth, "alice", "one", authorization.RelationOwner)
	grant(t, auth, "alice", "two", authorization.RelationOwner)

	require.NoError(t, auth.RevokeAll(context.Background(), stackObject(t, "one")))

	assert.Equal(t, []string{"user:alice owner stack:two"}, listGrants(t, auth, "two"))
}

func TestRevokeAllRemovesMoreGrantsThanOneWriteTakes(t *testing.T) {
	// OpenFGA refuses more than 100 tuples in one write.
	auth, _ := newAuthorization(t)
	grantViewers(t, auth, "one", 201)

	require.NoError(t, auth.RevokeAll(context.Background(), stackObject(t, "one")))

	assert.Empty(t, listGrants(t, auth, "one"))
}

func TestRevokeAllTakesTheStackOutOfTheCatalog(t *testing.T) {
	auth, datastore := newAuthorization(t)
	require.NoError(t, auth.Ensure(context.Background(), catalogGrants(t, "one", "two")...))

	require.NoError(t, auth.RevokeAll(context.Background(), stackObject(t, "one")))

	assert.Equal(t, []string{"stack:two#member"}, catalogViewers(t, auth, datastore))
}

func TestRevokeAllOnAnObjectNobodyHoldsAnythingOnDoesNothing(t *testing.T) {
	auth, _ := newAuthorization(t)

	assert.NoError(t, auth.RevokeAll(context.Background(), stackObject(t, "one")))
}

func TestRevokeAllRefusesAZeroObjectAsInvalidInput(t *testing.T) {
	auth, _ := newAuthorization(t)

	assert.ErrorIs(t, auth.RevokeAll(context.Background(), authorization.Object{}), authorization.ErrInvalidInput)
}

// newAuthorization returns an engine over a fresh in-memory datastore, and
// that datastore, so a test can plant what the server itself would refuse.
func newAuthorization(t *testing.T) (*authorization.Authorization, storage.OpenFGADatastore) {
	t.Helper()
	datastore := memory.New()
	return start(t, datastore, "openplan"), datastore
}

// modelUnreadable is a datastore that cannot read an authorization model back,
// the read OpenFGA makes before it answers a question.
type modelUnreadable struct {
	storage.OpenFGADatastore
}

func (modelUnreadable) ReadAuthorizationModel(context.Context, string, string) (*openfgav1.AuthorizationModel, error) {
	return nil, errors.New("the model cannot be read")
}

// tuplesUnreadable is a datastore that cannot read its tuples back.
type tuplesUnreadable struct {
	storage.OpenFGADatastore
}

func (tuplesUnreadable) ReadPage(context.Context, string, storage.ReadFilter, storage.ReadPageOptions) ([]*openfgav1.Tuple, string, error) {
	return nil, "", errors.New("the tuples cannot be read")
}

// tuplesUnwritable is a datastore that refuses every tuple write.
type tuplesUnwritable struct {
	storage.OpenFGADatastore
}

func (tuplesUnwritable) Write(context.Context, string, storage.Deletes, storage.Writes, ...storage.TupleWriteOption) error {
	return errors.New("the tuples cannot be written")
}

// beatenOnce is a datastore where another replica's identical write lands just
// before this one's first, which then conflicts with it.
type beatenOnce struct {
	storage.OpenFGADatastore
	beaten bool
}

func (store *beatenOnce) Write(ctx context.Context, storeID string, deletes storage.Deletes, writes storage.Writes, opts ...storage.TupleWriteOption) error {
	if err := store.OpenFGADatastore.Write(ctx, storeID, deletes, writes, opts...); err != nil || store.beaten {
		return err
	}
	store.beaten = true
	return storage.ErrWriteConflictOnInsert
}

// catalogGrants puts each stack's members among the viewers of the catalog.
func catalogGrants(t *testing.T, stackIDs ...string) []authorization.Grant {
	t.Helper()
	grants := make([]authorization.Grant, len(stackIDs))
	for index, stackID := range stackIDs {
		grant, err := authorization.NewCatalogGrant(stackObject(t, stackID), catalogObject(t, "default"))
		require.NoError(t, err)
		grants[index] = grant
	}
	return grants
}

// catalogViewers is who the catalog names as a viewer, as stored, in order.
func catalogViewers(t *testing.T, auth *authorization.Authorization, datastore storage.OpenFGADatastore) []string {
	t.Helper()
	tuples, err := datastore.Read(context.Background(), auth.StoreID(), storage.ReadFilter{Object: "catalog:default", Relation: "viewer"}, storage.ReadOptions{})
	require.NoError(t, err)
	defer tuples.Stop()
	viewers := []string{}
	for {
		stored, err := tuples.Next(context.Background())
		if errors.Is(err, storage.ErrIteratorDone) {
			slices.Sort(viewers)
			return viewers
		}
		require.NoError(t, err)
		viewers = append(viewers, stored.GetKey().GetUser())
	}
}

// subjectIgnored is a datastore that reads every subject's tuples, whoever it
// was asked about.
type subjectIgnored struct {
	storage.OpenFGADatastore
}

func (store subjectIgnored) ReadPage(ctx context.Context, storeID string, filter storage.ReadFilter, options storage.ReadPageOptions) ([]*openfgav1.Tuple, string, error) {
	filter.User = ""
	return store.OpenFGADatastore.ReadPage(ctx, storeID, filter, options)
}

func newGrant(t *testing.T, sub, stackID string, relation authorization.Relation) authorization.Grant {
	t.Helper()
	grant, err := authorization.NewGrant(subject(t, sub), stackObject(t, stackID), relation)
	require.NoError(t, err)
	return grant
}

func grant(t *testing.T, auth *authorization.Authorization, sub, stackID string, relation authorization.Relation) {
	t.Helper()
	require.NoError(t, auth.Grant(context.Background(), newGrant(t, sub, stackID, relation)))
}

// grantViewers makes count users, user-000 upward, viewers of stackID.
func grantViewers(t *testing.T, auth *authorization.Authorization, stackID string, count int) {
	t.Helper()
	for index := range count {
		grant(t, auth, fmt.Sprintf("user-%03d", index), stackID, authorization.RelationViewer)
	}
}

func listGrants(t *testing.T, auth *authorization.Authorization, stackID string) []string {
	t.Helper()
	grants, err := auth.ListGrants(context.Background(), stackObject(t, stackID))
	require.NoError(t, err)
	return render(grants)
}

func relation(t *testing.T, name string) authorization.Relation {
	t.Helper()
	relation, err := authorization.NewRelation(name)
	require.NoError(t, err)
	return relation
}

// alternatingViewOperateChecks builds count checks on object alternating
// can_view and can_operate, with the answers a viewer gets: true, false, ...
func alternatingViewOperateChecks(t *testing.T, object authorization.Object, count int) ([]authorization.Check, []bool) {
	t.Helper()
	checks := make([]authorization.Check, count)
	want := make([]bool, count)
	for index := range count {
		checks[index] = authorization.Check{Relation: authorization.RelationCanOperate, Object: object}
		if index%2 == 0 {
			checks[index].Relation = authorization.RelationCanView
			want[index] = true
		}
	}
	return checks, want
}

func render(grants []authorization.Grant) []string {
	rendered := make([]string, len(grants))
	for index, grant := range grants {
		rendered[index] = grant.Subject().String() + " " + grant.Relation().String() + " " + grant.Object().String()
	}
	return rendered
}
