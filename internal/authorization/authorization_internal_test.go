package authorization

// Internal: grantFromTuple is the classifier ListGrants trusts, and two of its
// refusals (a missing key, a tuple for another object) cannot be produced by a
// working store filtered by object, so they are only reachable here. The
// stored-tuple paths a store can produce are covered end to end in
// authorization_test.go.

import (
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGrantFromTupleTurnsAStoredRoleIntoAGrant(t *testing.T) {
	stack := mustObject(TypeStack, "abc")

	grant, err := grantFromTuple(&openfgav1.TupleKey{User: "user:alice", Relation: "owner", Object: "stack:abc"}, stack)

	require.NoError(t, err)
	assert.Equal(t, "user:alice", grant.Subject().String())
	assert.Equal(t, RelationOwner, grant.Relation())
	assert.Equal(t, "stack:abc", grant.Object().String())
}

func TestGrantFromTupleSkipsThePlatformParentEdge(t *testing.T) {
	// Stored and real, but not access: "who has access" stays complete
	// without it, so it is skipped rather than failed.
	stack := mustObject(TypeStack, "abc")

	_, err := grantFromTuple(&openfgav1.TupleKey{User: "platform:openplan", Relation: "parent", Object: "stack:abc"}, stack)

	require.ErrorIs(t, err, errNotAGrant)
}

func TestGrantFromTupleSkipsTheRootTupleOnThePlatform(t *testing.T) {
	// Root is access, but it comes from OPENPLAN_ROOT_SUBJECT at boot rather
	// than through the grant API, so the platform's grants leave it out.
	_, err := grantFromTuple(&openfgav1.TupleKey{User: "user:alice", Relation: "root", Object: "platform:openplan"}, Platform)

	require.ErrorIs(t, err, errNotAGrant)
}

func TestGrantFromTupleFailsOnTuplesThatCannotBeTrusted(t *testing.T) {
	// Each is something OpenFGA would never have stored against this model,
	// or returned for this read; skipping it would hand back a shortened list
	// that looks ordinary.
	stack := mustObject(TypeStack, "abc")
	cases := map[string]*openfgav1.TupleKey{
		"missing key":                  nil,
		"another object":               {User: "user:alice", Relation: "owner", Object: "stack:other"},
		"another object, non-user":     {User: "platform:openplan", Relation: "parent", Object: "stack:other"},
		"object of another type":       {User: "user:alice", Relation: "owner", Object: "platform:abc"},
		"derived relation":             {User: "user:alice", Relation: "can_view", Object: "stack:abc"},
		"unknown relation":             {User: "user:alice", Relation: "nonsense", Object: "stack:abc"},
		"malformed relation":           {User: "user:alice", Relation: "own er", Object: "stack:abc"},
		"platform subject on a role":   {User: "platform:openplan", Relation: "owner", Object: "stack:abc"},
		"user subject on the parent":   {User: "user:alice", Relation: "parent", Object: "stack:abc"},
		"root on a stack":              {User: "user:alice", Relation: "root", Object: "stack:abc"},
		"platform tier on a stack":     {User: "user:alice", Relation: "admin", Object: "stack:abc"},
		"stack subject":                {User: "stack:other", Relation: "parent", Object: "stack:abc"},
		"platform userset subject":     {User: "platform:openplan#admin", Relation: "parent", Object: "stack:abc"},
		"subject with no type":         {User: "alice", Relation: "owner", Object: "stack:abc"},
		"userset subject":              {User: "user:al#ce", Relation: "owner", Object: "stack:abc"},
		"typed wildcard subject":       {User: "user:*", Relation: "owner", Object: "stack:abc"},
		"subject with a second prefix": {User: "user:user:alice", Relation: "owner", Object: "stack:abc"},
		"empty user id":                {User: "user:", Relation: "owner", Object: "stack:abc"},
		"conditioned tuple": {
			User: "user:alice", Relation: "owner", Object: "stack:abc",
			Condition: &openfgav1.RelationshipCondition{Name: "after_hours"},
		},
	}
	for name, key := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := grantFromTuple(key, stack)

			require.ErrorIs(t, err, errMalformedTuple)
		})
	}
}
