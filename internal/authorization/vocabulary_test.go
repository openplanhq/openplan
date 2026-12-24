package authorization_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// Identifiers become tuple fields verbatim, so a token that is accepted but
// changes meaning on the wire is an authorization bypass, not a formatting bug.
// Each row is a character that changes a tuple's meaning (':' forges a type,
// '#' a userset, '*' everyone) or one that cannot travel safely (whitespace,
// controls, invalid UTF-8, which OpenFGA answers with an error, not a decision).
var unsafeTokens = map[string]string{
	"empty":                      "",
	"colon forges a type prefix": "stack:abc",
	"hash makes a userset":       "alice#member",
	"bare star is everyone":      "*",
	"embedded star":              "al*ce",
	"space":                      "al ice",
	"newline":                    "alice\n",
	"NUL control character":      "ali\x00ce",
	"non-breaking space":         "al\u00a0ice",
	"invalid UTF-8":              "al\xffice",
	"invalid UTF-8 continuation": "\x80",
	"colon at the very end":      "alice:",
	"hash at the very start":     "#alice",
	"typed wildcard":             "user:*",
}

func TestObjectFromIDRefusesEveryUnsafeIdentifier(t *testing.T) {
	for name, id := range unsafeTokens {
		t.Run(name, func(t *testing.T) {
			object, err := authorization.ObjectFromID(authorization.TypeStack, id)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
			assert.Equal(t, authorization.Object{}, object)
		})
	}
}

func TestObjectFromIDRefusesEveryUnsafeObjectType(t *testing.T) {
	// ObjectType is exported, so a caller can pass any string as one; it must
	// not be able to forge the "type:id" split from the type side either.
	for name, objectType := range unsafeTokens {
		t.Run(name, func(t *testing.T) {
			_, err := authorization.ObjectFromID(authorization.ObjectType(objectType), "abc")

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
		})
	}
}

func TestSubjectFromOIDCSubRefusesEveryUnsafeSub(t *testing.T) {
	for name, sub := range unsafeTokens {
		t.Run(name, func(t *testing.T) {
			subject, err := authorization.SubjectFromOIDCSub(sub)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
			assert.Equal(t, authorization.Subject{}, subject)
		})
	}
}

func TestNewRelationRefusesEveryUnsafeName(t *testing.T) {
	for name, relation := range unsafeTokens {
		t.Run(name, func(t *testing.T) {
			_, err := authorization.NewRelation(relation)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
		})
	}
}

func TestObjectFromIDRendersTypeColonID(t *testing.T) {
	object, err := authorization.ObjectFromID(authorization.TypeStack, "abc123")

	require.NoError(t, err)
	assert.Equal(t, "stack:abc123", object.String())
	assert.Equal(t, "abc123", object.ID())
	assert.Equal(t, authorization.TypeStack, object.Type())
	assert.True(t, object.Valid())
}

func TestSubjectFromOIDCSubRendersUserColonSub(t *testing.T) {
	subject, err := authorization.SubjectFromOIDCSub("00u1b2c3")

	require.NoError(t, err)
	assert.Equal(t, "user:00u1b2c3", subject.String())
	assert.Equal(t, "00u1b2c3", subject.ID())
	assert.Equal(t, authorization.TypeUser, subject.Type())
	assert.True(t, subject.Valid())
}

func TestSubjectFromOIDCSubKeepsPunctuationRealProvidersUse(t *testing.T) {
	// Auth0 subs carry "|", email-style subs carry "@" and ".": none of them
	// changes a tuple's meaning, so refusing them would lock real users out.
	cases := map[string]struct{ sub, want string }{
		"auth0 connection prefix": {"auth0|5f7c8ec7c33c6c004bbafe82", "user:auth0|5f7c8ec7c33c6c004bbafe82"},
		"email address":           {"alice@example.com", "user:alice@example.com"},
		"keycloak uuid":           {"f81d4fae-7dec-11d0-a765-00a0c91e6bf6", "user:f81d4fae-7dec-11d0-a765-00a0c91e6bf6"},
		"non-ASCII letters":       {"ключ", "user:ключ"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			subject, err := authorization.SubjectFromOIDCSub(tc.sub)

			require.NoError(t, err)
			assert.Equal(t, tc.want, subject.String())
		})
	}
}

func TestObjectFromIDAcceptsAnObjectOfExactly256Characters(t *testing.T) {
	// "stack:" is 6 characters, so a 250-character id makes OpenFGA's limit of
	// 256 exactly.
	_, err := authorization.ObjectFromID(authorization.TypeStack, strings.Repeat("a", 250))

	require.NoError(t, err)
}

func TestObjectFromIDRefusesAnObjectOf257Characters(t *testing.T) {
	// One past the limit: OpenFGA would answer with an error rather than a
	// decision, so it is refused here as invalid input instead.
	_, err := authorization.ObjectFromID(authorization.TypeStack, strings.Repeat("a", 251))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestObjectFromIDCountsTheLimitInCharactersNotBytes(t *testing.T) {
	// 6 + 250 = 256 characters, but "é" is two bytes, so 506 bytes: a byte
	// count would refuse an id OpenFGA accepts.
	_, err := authorization.ObjectFromID(authorization.TypeStack, strings.Repeat("é", 250))

	require.NoError(t, err)
}

func TestSubjectFromOIDCSubAcceptsASubjectOfExactly512Bytes(t *testing.T) {
	// "user:" is 5 bytes, so a 507-byte sub makes OpenFGA's limit of 512
	// exactly.
	_, err := authorization.SubjectFromOIDCSub(strings.Repeat("a", 507))

	require.NoError(t, err)
}

func TestSubjectFromOIDCSubRefusesASubjectOf513Bytes(t *testing.T) {
	// One past the limit: OpenFGA would answer with an error rather than a
	// decision, so it is refused here as invalid input instead.
	_, err := authorization.SubjectFromOIDCSub(strings.Repeat("a", 508))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestSubjectFromOIDCSubCountsTheLimitInBytesNotCharacters(t *testing.T) {
	// 5 + 254 = 259 characters, which a check would take, but "é" is two
	// bytes, so 513 bytes, which a grant's write refuses: a character count
	// would admit a subject that can be checked and never granted.
	_, err := authorization.SubjectFromOIDCSub(strings.Repeat("é", 254))

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

// A struct literal must never pass for a validated identifier.
func TestZeroValueObjectIsInvalid(t *testing.T) {
	assert.False(t, authorization.Object{}.Valid())
}

func TestZeroValueSubjectIsInvalid(t *testing.T) {
	assert.False(t, authorization.Subject{}.Valid())
}

func TestZeroValueObjectRendersEmpty(t *testing.T) {
	// Not ":" -- an empty string is what OpenFGA refuses outright.
	assert.Empty(t, authorization.Object{}.String())
}

func TestZeroValueSubjectRendersEmpty(t *testing.T) {
	assert.Empty(t, authorization.Subject{}.String())
}

func TestPlatformSingletonIsPlatformOpenplanInBothSlots(t *testing.T) {
	// Every global grant is asked about this one object; a different spelling
	// would silently partition them.
	assert.Equal(t, "platform:openplan", authorization.Platform.String())
	assert.Equal(t, "platform:openplan", authorization.PlatformSubject.String())
	assert.True(t, authorization.PlatformSubject.Valid())
}

func TestNewGrantAcceptsARoleOnAStack(t *testing.T) {
	grant, err := authorization.NewGrant(subject(t, "alice"), stackObject(t, "abc"), authorization.RelationOwner)

	require.NoError(t, err)
	assert.True(t, grant.Valid())
}

func TestNewGrantKeepsTheTupleItWasGiven(t *testing.T) {
	grant, err := authorization.NewGrant(subject(t, "alice"), stackObject(t, "abc"), authorization.RelationOwner)
	require.NoError(t, err)

	assert.Equal(t, "user:alice owner stack:abc", render([]authorization.Grant{grant})[0])
}

func TestNewGrantIsNotStructural(t *testing.T) {
	// A reader skips structural grants, so a role marked structural would
	// vanish from the who-has-access list.
	grant, err := authorization.NewGrant(subject(t, "alice"), stackObject(t, "abc"), authorization.RelationOwner)
	require.NoError(t, err)

	assert.False(t, grant.Structural())
}

func TestNewGrantRefusesTheStructuralParentEdge(t *testing.T) {
	// The refusal the Grant type exists for: a grant endpoint must not be able
	// to write the edge that carries administrator inheritance.
	parent, err := authorization.NewRelation("parent")
	require.NoError(t, err)

	_, err = authorization.NewGrant(authorization.PlatformSubject, stackObject(t, "abc"), parent)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestNewGrantRefusesTheStructuralRootRelation(t *testing.T) {
	_, err := authorization.NewGrant(subject(t, "alice"), authorization.Platform, authorization.RelationRoot)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestNewGrantRefusesADerivedRelation(t *testing.T) {
	_, err := authorization.NewGrant(subject(t, "alice"), stackObject(t, "abc"), authorization.RelationCanView)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestNewGrantRefusesZeroValueParts(t *testing.T) {
	alice, stack := subject(t, "alice"), stackObject(t, "abc")
	cases := map[string]struct {
		subject  authorization.Subject
		object   authorization.Object
		relation authorization.Relation
	}{
		"zero subject":  {authorization.Subject{}, stack, authorization.RelationOwner},
		"zero object":   {alice, authorization.Object{}, authorization.RelationOwner},
		"zero relation": {alice, stack, authorization.Relation{}},
	}
	for name, parts := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := authorization.NewGrant(parts.subject, parts.object, parts.relation)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
		})
	}
}

func TestZeroValueGrantIsInvalid(t *testing.T) {
	assert.False(t, authorization.Grant{}.Valid())
}

func TestNewStructuralRelationshipAcceptsThePlatformParentEdge(t *testing.T) {
	grant, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "abc"), authorization.RelationParent)

	require.NoError(t, err)
	assert.True(t, grant.Valid())
}

func TestNewStructuralRelationshipKeepsTheTupleItWasGiven(t *testing.T) {
	grant, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "abc"), authorization.RelationParent)
	require.NoError(t, err)

	assert.Equal(t, "platform:openplan parent stack:abc", render([]authorization.Grant{grant})[0])
}

func TestNewStructuralRelationshipIsStructural(t *testing.T) {
	grant, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "abc"), authorization.RelationParent)
	require.NoError(t, err)

	assert.True(t, grant.Structural())
}

func TestNewStructuralRelationshipRefusesAGrantableRelation(t *testing.T) {
	// The provisioning door must not become a second way to grant access.
	_, err := authorization.NewStructuralRelationship(subject(t, "alice"), stackObject(t, "abc"), authorization.RelationOwner)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestNewStructuralRelationshipRefusesAZeroObject(t *testing.T) {
	_, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, authorization.Object{}, authorization.RelationParent)

	require.ErrorIs(t, err, authorization.ErrInvalidInput)
}

func TestCatalogOfNamesTheTenantsCatalog(t *testing.T) {
	catalog, err := authorization.CatalogOf("default")

	require.NoError(t, err)
	assert.Equal(t, "catalog:default", catalog.String())
}

func TestStackMembersNamesTheGroup(t *testing.T) {
	members, err := authorization.StackMembers(stackObject(t, "abc"))

	require.NoError(t, err)
	assert.Equal(t, "stack:abc#member", members.String())
	assert.True(t, members.Valid())
}

func TestStackMembersRefusesAnythingButAStack(t *testing.T) {
	for name, object := range map[string]authorization.Object{
		"the platform": authorization.Platform,
		"a catalog":    catalogObject(t, "default"),
		"a zero value": {},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := authorization.StackMembers(object)

			require.ErrorIs(t, err, authorization.ErrInvalidInput)
		})
	}
}

func TestNewCatalogGrantMakesAStacksMembersViewers(t *testing.T) {
	grant, err := authorization.NewCatalogGrant(stackObject(t, "abc"), catalogObject(t, "default"))

	require.NoError(t, err)
	assert.Equal(t, []string{"stack:abc#member viewer catalog:default"}, render([]authorization.Grant{grant}))
}

func catalogObject(t *testing.T, tenantID string) authorization.Object {
	t.Helper()
	catalog, err := authorization.CatalogOf(tenantID)
	require.NoError(t, err)
	return catalog
}

func subject(t *testing.T, sub string) authorization.Subject {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	return subject
}

func stackObject(t *testing.T, id string) authorization.Object {
	t.Helper()
	object, err := authorization.ObjectFromID(authorization.TypeStack, id)
	require.NoError(t, err)
	return object
}
