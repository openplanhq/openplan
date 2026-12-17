package authorization_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

func TestNewRelationAdmitsAnyWellFormedNameForChecking(t *testing.T) {
	// Checking is always safe, so even structural and unknown names pass here;
	// OpenFGA rejects one the type does not declare.
	cases := []string{"can_view", "owner", "parent", "nonsense"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			relation, err := authorization.NewRelation(name)

			require.NoError(t, err)
			assert.Equal(t, name, relation.String())
			assert.True(t, relation.Valid())
		})
	}
}

func TestNewRelationAcceptsANameOfExactly50Characters(t *testing.T) {
	// OpenFGA's limit on a relation name.
	_, err := authorization.NewRelation(strings.Repeat("r", 50))

	require.NoError(t, err)
}

func TestNewRelationRefusesANameOf51Characters(t *testing.T) {
	// One past the limit: OpenFGA would refuse the request rather than answer
	// it, so it is refused here as invalid input instead.
	_, err := authorization.NewRelation(strings.Repeat("r", 51))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestNewRelationRefusesAnAtSign(t *testing.T) {
	// OpenFGA's relation names may not carry "@", though identifiers may.
	_, err := authorization.NewRelation("own@er")

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestGrantRelationAdmitsEveryRoleAndPlatformTier(t *testing.T) {
	// The four stack roles and the platform tiers; "viewer" is both.
	cases := []string{"owner", "operator", "approver", "viewer", "admin", "editor"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			relation, err := authorization.GrantRelation(name)

			require.NoError(t, err)
			assert.Equal(t, name, relation.String())
			assert.True(t, relation.Grantable())
		})
	}
}

func TestGrantRelationRefusesEveryNonGrantableName(t *testing.T) {
	cases := map[string]string{
		"structural parent edge": "parent",
		"structural root marker": "root",
		"derived permission":     "can_view",
		"derived capability":     "can_manage_platform_access",
		"unknown name":           "nonsense",
		"malformed name":         "can view",
	}
	for name, relation := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := authorization.GrantRelation(relation)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
		})
	}
}

func TestStructuralRelationsAreStoredButNeverGrantable(t *testing.T) {
	// "parent" and "root" are the edges a who-has-access reader skips; if
	// either became grantable, a grant endpoint could write it.
	cases := map[string]authorization.Relation{
		"parent": authorization.RelationParent,
		"root":   authorization.RelationRoot,
	}
	for name, relation := range cases {
		t.Run(name, func(t *testing.T) {
			assert.True(t, relation.Structural())
			assert.False(t, relation.Grantable())
		})
	}
}

func TestRolesAreGrantableAndNotStructural(t *testing.T) {
	// A reader skips structural relations, so a role that reported structural
	// would vanish from the who-has-access list.
	assert.True(t, authorization.RelationOwner.Grantable())
	assert.False(t, authorization.RelationOwner.Structural())
}

func TestDerivedRelationsAreNeitherGrantableNorStructural(t *testing.T) {
	// Neither: OpenFGA never stores one, so a reader handed one must fail
	// rather than skip it as structural.
	assert.False(t, authorization.RelationCanView.Grantable())
	assert.False(t, authorization.RelationCanView.Structural())
}

// A struct literal must never pass for a checked relation.
func TestZeroValueRelationIsInvalid(t *testing.T) {
	assert.False(t, authorization.Relation{}.Valid())
}

func TestZeroValueRelationIsNotGrantable(t *testing.T) {
	assert.False(t, authorization.Relation{}.Grantable())
}

func TestZeroValueRelationIsNotStructural(t *testing.T) {
	assert.False(t, authorization.Relation{}.Structural())
}

func TestZeroValueRelationRendersEmpty(t *testing.T) {
	assert.Empty(t, authorization.Relation{}.String())
}
