package authorization

// Internal: the grantable and structural tables are unexported, and the claim
// here is about the tables themselves against the model, which no public call
// can enumerate.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNoRelationIsBothGrantableAndStructural(t *testing.T) {
	// A relation in both tables would let a grant endpoint write an edge the
	// who-has-access reader then hides.
	for name := range structuralRelations {
		assert.False(t, grantableRelations[name], "%q is structural and must never be grantable", name)
	}
}

func TestEveryAssignableRelationInTheModelIsGrantableOrStructural(t *testing.T) {
	// ListGrants fails closed on a stored tuple whose relation is neither. A
	// relation the model lets OpenFGA store but the Go tables do not know would
	// make every stack carrying one unreadable.
	model, err := desiredModel()
	require.NoError(t, err)

	for _, definition := range model.GetTypeDefinitions() {
		for relation, metadata := range definition.GetMetadata().GetRelations() {
			if len(metadata.GetDirectlyRelatedUserTypes()) == 0 {
				continue
			}
			known := grantableRelations[relation] || structuralRelations[relation]
			assert.True(t, known, "%s#%s is assignable in the model but neither grantable nor structural", definition.GetType(), relation)
		}
	}
}

func TestEveryGrantableAndStructuralRelationIsAssignableInTheModel(t *testing.T) {
	// The converse: a table entry the model cannot store is a relation the
	// grant API would offer and OpenFGA would then refuse.
	model, err := desiredModel()
	require.NoError(t, err)
	assignable := map[string]bool{}
	for _, definition := range model.GetTypeDefinitions() {
		for relation, metadata := range definition.GetMetadata().GetRelations() {
			if len(metadata.GetDirectlyRelatedUserTypes()) > 0 {
				assignable[relation] = true
			}
		}
	}

	for name := range grantableRelations {
		assert.True(t, assignable[name], "grantable %q is not directly assignable on any type", name)
	}
	for name := range structuralRelations {
		assert.True(t, assignable[name], "structural %q is not directly assignable on any type", name)
	}
}
