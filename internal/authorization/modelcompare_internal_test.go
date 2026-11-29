package authorization

// Internal: modelsEqual and desiredModel are unexported, and they are the unit.
// A false "unequal" here does not fail anything loudly -- bootstrap writes a new
// model version on every restart instead -- so the claims are pinned directly.

import (
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelsEqualIgnoresAServerMintedID(t *testing.T) {
	left, right := repositoryModel(t), repositoryModel(t)
	right.Id = "01HZZZZZZZZZZZZZZZZZZZZZZZ"

	assert.True(t, modelsEqual(left, right))
}

func TestModelsEqualIgnoresTypeDefinitionOrder(t *testing.T) {
	left, right := repositoryModel(t), repositoryModel(t)
	definitions := right.GetTypeDefinitions()
	definitions[0], definitions[len(definitions)-1] = definitions[len(definitions)-1], definitions[0]

	assert.True(t, modelsEqual(left, right))
}

func TestModelsEqualTreatsEmptyMetadataAsAbsent(t *testing.T) {
	// A stored model can come back with "metadata":{} on a type with no
	// relations ("user"), where the DSL transform leaves it unset.
	left, right := repositoryModel(t), repositoryModel(t)
	typeDefinition(t, left, "user").Metadata = nil
	typeDefinition(t, right, "user").Metadata = &openfgav1.Metadata{}

	assert.True(t, modelsEqual(left, right))
}

func TestModelsEqualIgnoresMetadataEntriesWithNoAssignableTypes(t *testing.T) {
	// A derived relation's metadata entry says nothing about who may be
	// assigned; one side carrying it and the other omitting it is no change.
	left, right := repositoryModel(t), repositoryModel(t)
	delete(typeDefinition(t, left, "stack").GetMetadata().GetRelations(), "can_view")
	typeDefinition(t, right, "stack").GetMetadata().GetRelations()["can_view"] = &openfgav1.RelationMetadata{}

	assert.True(t, modelsEqual(left, right))
}

func TestModelsEqualIgnoresAssignableTypeOrder(t *testing.T) {
	// "user" and "user:*" share a type and differ only by the wildcard, so the
	// sort key must include the wildcard to order them the same on both sides.
	left, right := repositoryModel(t), repositoryModel(t)
	setOwnerAssignableTypes(t, left, userReference(), userWildcardReference())
	setOwnerAssignableTypes(t, right, userWildcardReference(), userReference())

	assert.True(t, modelsEqual(left, right))
}

func TestModelsEqualSeesAChangedPermissionRewrite(t *testing.T) {
	// can_view on stack reduced to "this": a real change in who may view.
	left, right := repositoryModel(t), repositoryModel(t)
	typeDefinition(t, right, "stack").GetRelations()["can_view"] = &openfgav1.Userset{
		Userset: &openfgav1.Userset_This{This: &openfgav1.DirectUserset{}},
	}

	assert.False(t, modelsEqual(left, right))
}

func TestModelsEqualSeesAChangedAssignableType(t *testing.T) {
	// owner: [user] versus owner: [user:*] -- the second lets everyone own.
	left, right := repositoryModel(t), repositoryModel(t)
	setOwnerAssignableTypes(t, right, userWildcardReference())

	assert.False(t, modelsEqual(left, right))
}

func TestModelsEqualSeesAMissingType(t *testing.T) {
	left, right := repositoryModel(t), repositoryModel(t)
	right.TypeDefinitions = right.GetTypeDefinitions()[1:]

	assert.False(t, modelsEqual(left, right))
}

func TestModelsEqualLeavesItsArgumentsUntouched(t *testing.T) {
	// bootstrap compares the same desired model against every stored one and
	// then writes it, so canonicalizing in place would corrupt what it writes.
	left, right := repositoryModel(t), repositoryModel(t)
	left.Id = "01HAAAAAAAAAAAAAAAAAAAAAAA"
	firstType := left.GetTypeDefinitions()[0].GetType()

	modelsEqual(left, right)

	assert.Equal(t, "01HAAAAAAAAAAAAAAAAAAAAAAA", left.GetId())
	assert.Equal(t, firstType, left.GetTypeDefinitions()[0].GetType())
}

func TestDesiredModelHandsOutACopyEachTime(t *testing.T) {
	// Request builders clear fields on what they are given; the cached model
	// must survive that for the next caller.
	first := repositoryModel(t)
	first.TypeDefinitions = nil

	second := repositoryModel(t)

	assert.Len(t, second.GetTypeDefinitions(), 3, "user, platform and stack")
}

func repositoryModel(t *testing.T) *openfgav1.AuthorizationModel {
	t.Helper()
	model, err := desiredModel()
	require.NoError(t, err)
	return model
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

func setOwnerAssignableTypes(t *testing.T, model *openfgav1.AuthorizationModel, references ...*openfgav1.RelationReference) {
	t.Helper()
	typeDefinition(t, model, "stack").GetMetadata().GetRelations()["owner"].DirectlyRelatedUserTypes = references
}

func userReference() *openfgav1.RelationReference {
	return &openfgav1.RelationReference{Type: "user"}
}

func userWildcardReference() *openfgav1.RelationReference {
	return &openfgav1.RelationReference{
		Type:               "user",
		RelationOrWildcard: &openfgav1.RelationReference_Wildcard{Wildcard: &openfgav1.Wildcard{}},
	}
}
