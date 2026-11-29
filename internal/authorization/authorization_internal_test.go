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

func TestGrantFromTupleSkipsLegitimateNonGrants(t *testing.T) {
	// Stored and real, but not access: "who has access" stays complete
	// without them, so they are skipped rather than failed.
	stack := mustObject(TypeStack, "abc")
	cases := map[string]*openfgav1.TupleKey{
		"platform parent edge":  {User: "platform:openplan", Relation: "parent", Object: "stack:abc"},
		"structural on a user":  {User: "user:alice", Relation: "root", Object: "stack:abc"},
		"non-user subject role": {User: "platform:openplan", Relation: "owner", Object: "stack:abc"},
	}
	for name, key := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := grantFromTuple(key, stack)

			require.ErrorIs(t, err, errNotAGrant)
		})
	}
}

func TestGrantFromTupleFailsOnTuplesThatCannotBeTrusted(t *testing.T) {
	// Each is something OpenFGA would never have returned for this read;
	// skipping it would hand back a shortened list that looks ordinary.
	stack := mustObject(TypeStack, "abc")
	cases := map[string]*openfgav1.TupleKey{
		"missing key":                  nil,
		"another object":               {User: "user:alice", Relation: "owner", Object: "stack:other"},
		"object of another type":       {User: "user:alice", Relation: "owner", Object: "platform:abc"},
		"derived relation":             {User: "user:alice", Relation: "can_view", Object: "stack:abc"},
		"unknown relation":             {User: "user:alice", Relation: "nonsense", Object: "stack:abc"},
		"malformed relation":           {User: "user:alice", Relation: "own er", Object: "stack:abc"},
		"userset subject":              {User: "user:al#ce", Relation: "owner", Object: "stack:abc"},
		"typed wildcard subject":       {User: "user:*", Relation: "owner", Object: "stack:abc"},
		"subject with a second prefix": {User: "user:user:alice", Relation: "owner", Object: "stack:abc"},
		"empty user id":                {User: "user:", Relation: "owner", Object: "stack:abc"},
	}
	for name, key := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := grantFromTuple(key, stack)

			require.ErrorIs(t, err, errMalformedTuple)
		})
	}
}
