package authorization

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// grantableRelations is the port's one genuine refusal — the only hazard
// OpenFGA does not reject on the write path.
//
// A structural edge such as {platform:openplan, parent, stack:X} is a perfectly
// legal tuple: `parent` declares [platform] as a direct type because
// platform-admin inheritance requires it. So the server cannot tell stack
// provisioning writing that edge from a grant endpoint writing it, and nothing
// but this list stops the latter.
//
// Derived relations such as can_view are absent too, but the server already
// refuses those: they declare no directly_related_user_types at all. They are
// excluded here for readability, not for safety.
//
// "admin" and "editor" are the platform tiers. "viewer" is shared: it is a
// stack role and a platform tier, and OpenFGA validates the relation against
// the object's type, so one entry covers both. "parent" and "root" must NEVER
// join this list.
var grantableRelations = map[string]bool{
	"owner":    true,
	"operator": true,
	"approver": true,
	"viewer":   true,
	"admin":    true,
	"editor":   true,
}

// structuralRelations are the relations OpenFGA will actually store that the
// grant API neither writes nor lists, so a reader listing grants skips them.
// `parent` is not access at all: it links a stack to the platform singleton so
// platform admins inherit stack permissions. `root` is access -- the model
// folds it into can_administer -- but it is not granted: it comes from
// OPENPLAN_ROOT_SUBJECT at boot (#215), so it is not granted, revoked or
// listed through this API.
//
// The distinction that matters here is storability, not grantability. A
// derived relation such as can_view is also not grantable, but OpenFGA refuses
// to store one at all: derived relations declare no directly_related_user_types
// and the server rejects the write. So a stored can_view tuple cannot exist,
// and a reader that is handed one is looking at a corrupt store or a response
// from somewhere else -- it must fail rather than quietly skip.
//
// Neither may ever join grantableRelations.
var structuralRelations = map[string]bool{
	"parent": true,
	"root":   true,
}

// Relation is a validated relation name. Its value is intentionally opaque so
// callers cannot construct unchecked relations.
type Relation struct {
	value string
}

// NewRelation admits any well-formed relation name. Checking is always safe:
// OpenFGA evaluates whatever relation it is asked about and rejects one that
// does not exist on the object's type. Use this for CheckRequest.
//
// Well-formed is OpenFGA's own rule for a relation name, which is stricter
// than an identifier's: no "@" and at most 50 characters. A name it would
// refuse fails the whole request rather than one answer, so it is refused here.
//
//	NewRelation("can_view")  → Relation{"can_view"}, nil
//	NewRelation("owner")     → Relation{"owner"}, nil
//	NewRelation("parent")    → Relation{"parent"}, nil   (checkable, not grantable)
//	NewRelation("can view")  → Relation{}, ErrInvalidInput
//	NewRelation("own@er")    → Relation{}, ErrInvalidInput
//	NewRelation("")          → Relation{}, ErrInvalidInput
func NewRelation(name string) (Relation, error) {
	relation := Relation{value: name}
	if !relation.Valid() {
		return Relation{}, fmt.Errorf("%w: invalid relation name", ErrInvalidInput)
	}
	return relation, nil
}

// GrantRelation admits only relations the grant API may write. It is the write
// path's counterpart to NewRelation: not a stricter version of the same rule,
// but the other endpoint's genuinely different rule.
//
//	GrantRelation("viewer")    → Relation{"viewer"}, nil
//	GrantRelation("owner")     → Relation{"owner"}, nil
//	GrantRelation("parent")    → Relation{}, ErrInvalidInput  (structural edge)
//	GrantRelation("can_view")  → Relation{}, ErrInvalidInput  (derived)
//	GrantRelation("nonsense")  → Relation{}, ErrInvalidInput
func GrantRelation(name string) (Relation, error) {
	relation, err := NewRelation(name)
	if err != nil {
		return Relation{}, err
	}
	if !relation.Grantable() {
		return Relation{}, fmt.Errorf("%w: relation %q may not be granted", ErrInvalidInput, name)
	}
	return relation, nil
}

// String renders the relation name for a provider adapter.
//
//	RelationOwner.String()    → "owner"
//	RelationCanView.String()  → "can_view"
//	Relation{}.String()       → ""
func (relation Relation) String() string {
	return relation.value
}

// Valid reports whether the relation is a well-formed name. It says nothing
// about whether the relation may be written — see Grantable.
//
//	RelationCanView.Valid()  → true
//	Relation{}.Valid()       → false
func (relation Relation) Valid() bool {
	name := relation.value
	return safeTupleToken(name) && !strings.Contains(name, "@") && utf8.RuneCountInString(name) <= maxRelationLength
}

// Grantable reports whether the grant API may write this relation.
//
//	RelationOwner.Grantable()    → true
//	RelationCanView.Grantable()  → false  (derived; OpenFGA refuses it too)
//	Relation{}.Grantable()       → false
//
// A "parent" relation built through NewRelation also reports false, which is
// the refusal this whole type exists for.
func (relation Relation) Grantable() bool {
	return grantableRelations[relation.value]
}

// Structural reports whether this is a stored relation the grant API neither
// writes nor lists. A reader listing grants skips these; it must not skip a
// relation that is merely non-grantable, because that one cannot legitimately
// be stored.
//
//	NewRelation("parent") then .Structural()   → true   (stored, not access)
//	NewRelation("root") then .Structural()     → true   (access, seeded at boot)
//	RelationOwner.Structural()                 → false  (stored, and granted)
//	RelationCanView.Structural()               → false  (never stored at all)
//	Relation{}.Structural()                    → false
func (relation Relation) Structural() bool {
	return structuralRelations[relation.value]
}

// Named relations. must* panics at package init, which can only be a
// programming error in the literal table below.
var (
	RelationOwner    = mustGrantRelation("owner")
	RelationOperator = mustGrantRelation("operator")
	RelationApprover = mustGrantRelation("approver")
	RelationViewer   = mustGrantRelation("viewer")

	// Platform tiers. RelationViewer above is the third of them.
	RelationAdmin  = mustGrantRelation("admin")
	RelationEditor = mustGrantRelation("editor")

	// Structural: stored, but never granted or listed by the grant API.
	RelationParent = mustRelation("parent")
	RelationRoot   = mustRelation("root")

	RelationCanView              = mustRelation("can_view")
	RelationCanOperate           = mustRelation("can_operate")
	RelationCanApprove           = mustRelation("can_approve")
	RelationCanManageAccess      = mustRelation("can_manage_access")
	RelationCanManageCredentials = mustRelation("can_manage_credentials")

	// Platform capabilities. Each gates a route; the tiers they derive from
	// live in the model, not here, so re-tiering one never touches Go.
	RelationCanManage = mustRelation("can_manage")

	RelationCanAdminister           = mustRelation("can_administer")
	RelationCanCreateStack          = mustRelation("can_create_stack")
	RelationCanReadTemplate         = mustRelation("can_read_template")
	RelationCanManageTemplates      = mustRelation("can_manage_templates")
	RelationCanManagePlatformAccess = mustRelation("can_manage_platform_access")
)

// mustRelation is NewRelation for the package-level table above. It panics on
// error, which at init time can only be a typo in one of that table's calls.
//
//	mustRelation("can_view")  → Relation{"can_view"}
//	mustRelation("can view")  → panics
func mustRelation(name string) Relation {
	relation, err := NewRelation(name)
	if err != nil {
		panic(err)
	}
	return relation
}

// mustGrantRelation is GrantRelation for the package-level table above.
//
//	mustGrantRelation("owner")   → Relation{"owner"}
//	mustGrantRelation("parent")  → panics (not in grantableRelations)
func mustGrantRelation(name string) Relation {
	relation, err := GrantRelation(name)
	if err != nil {
		panic(err)
	}
	return relation
}
