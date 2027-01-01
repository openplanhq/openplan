package api_test

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// What each role lets a person do, asked of the server. openapi_test.go holds
// each route to the permission the spec names, whichever that is, and the
// model's matrix says who holds each permission. Neither notices a route that
// changes its permission in the spec and the server at once, which gives a
// role more or less than it had. So the lists below are written by hand.

// roleAction is an operation of the spec, and its body where specBodies has
// another one.
type roleAction struct{ operation, body string }

// role is one of specPeople, and what their role lets them do that the role
// below it doesn't.
type role struct {
	person string
	adds   []roleAction
}

var (
	seeAStack = []roleAction{
		{operation: "GET /stacks/{stack_id}"},
		{operation: "GET /stack-templates/{stack_template_id}/runs"},
		{operation: "GET /stack-templates/{stack_template_id}/runs/{run_number}"},
		{operation: "GET /template-runs/{run_id}"},
		{operation: "GET /template-runs/{run_id}/changes"},
		{operation: "GET /template-runs/{run_id}/logs"},
		{operation: "GET /template-runs/{run_id}/logs/{name}"},
		{operation: "GET /template-runs/{run_id}/logs/{name}/events"},
		{operation: "GET /stacks/{stack_id}/aws-connection"},
		{operation: "GET /stacks/{stack_id}/template-aws-connections"},
		{operation: "GET /stack-templates/{stack_template_id}/aws-connection"},
	}
	operateAStack = []roleAction{
		{operation: "POST /stacks/{stack_id}/templates"},
		{operation: "PUT /stack-templates/{stack_template_id}/config"},
		{operation: "POST /stack-templates/{stack_template_id}/change-revision"},
		{operation: startARun},
		{operation: startARun, body: `{"operation":"apply"}`},
		{operation: startARun, body: `{"operation":"destroy"}`},
		{operation: "POST /template-runs/{run_id}/discard"},
		{operation: "POST /template-runs/{run_id}/end"},
	}
	approveOnAStack = []roleAction{
		{operation: "POST /template-runs/{run_id}/approve"},
		{operation: startARun, body: `{"operation":"apply","auto_approve":true}`},
	}
	ownAStack = []roleAction{
		{operation: "GET /stacks/{stack_id}/grants"},
		{operation: "PUT /stacks/{stack_id}/grants/{user_sub}"},
		{operation: "DELETE /stacks/{stack_id}/grants/{user_sub}"},
		{operation: "GET /stacks/{stack_id}/credentials"},
		{operation: "POST /stacks/{stack_id}/credentials"},
		{operation: "DELETE /stacks/{stack_id}/credentials/{credential_id}"},
		{operation: "GET /stacks/{stack_id}/template-credentials"},
		{operation: "GET /stack-templates/{stack_template_id}/credentials"},
		{operation: "POST /stack-templates/{stack_template_id}/credentials"},
		{operation: "DELETE /stack-templates/{stack_template_id}/credentials/{credential_id}"},
		{operation: "GET /stacks/{stack_id}/aws-connection/identity-provider"},
		{operation: "PUT /stacks/{stack_id}/aws-connection"},
		{operation: "POST /stacks/{stack_id}/aws-connection/confirm"},
		{operation: "DELETE /stacks/{stack_id}/aws-connection"},
		{operation: "GET /stack-templates/{stack_template_id}/aws-connection/identity-provider"},
		{operation: "PUT /stack-templates/{stack_template_id}/aws-connection"},
		{operation: "POST /stack-templates/{stack_template_id}/aws-connection/confirm"},
		{operation: "DELETE /stack-templates/{stack_template_id}/aws-connection"},
		{operation: "PATCH /stacks/{stack_id}"},
		{operation: "DELETE /stacks/{stack_id}"},
	}
	readTheTemplates = []roleAction{
		{operation: "GET /templates"},
		{operation: "GET /templates/{template_id}"},
		{operation: "GET /templates/{template_id}/revisions"},
		{operation: "GET /template-revisions/{template_revision_id}/variables"},
	}
	editThePlatform = []roleAction{
		{operation: "POST /stacks"},
		{operation: "POST /templates"},
		{operation: "PATCH /templates/{template_id}"},
		{operation: "POST /templates/{template_id}/syncs"},
		{operation: "DELETE /templates/{template_id}"},
	}
	administerThePlatform = []roleAction{
		{operation: "GET /platform/grants"},
		{operation: "PUT /platform/grants/{user_sub}"},
		{operation: "DELETE /platform/grants/{user_sub}"},
		{operation: "GET /users/search"},
	}
)

const startARun = "POST /stack-templates/{stack_template_id}/runs"

// ladders are the roles on a stack and those on the platform, lowest first.
var ladders = [][]role{
	{
		{"stack-viewer", all(seeAStack, readTheTemplates)},
		{"stack-operator", operateAStack},
		{"stack-approver", approveOnAStack},
		{"stack-owner", ownAStack},
	},
	{
		{"platform-viewer", all(seeAStack, readTheTemplates)},
		{"platform-editor", editThePlatform},
		{"platform-admin", all(operateAStack, approveOnAStack, ownAStack, administerThePlatform)},
	},
}

func all(lists ...[]roleAction) []roleAction {
	var actions []roleAction
	for _, list := range lists {
		actions = append(actions, list...)
	}
	return actions
}

func added(roles []role) []roleAction {
	var actions []roleAction
	for _, role := range roles {
		actions = append(actions, role.adds...)
	}
	return actions
}

// ready puts run #7 where action needs it, so that whoever may do it succeeds.
func ready(h *harness, action roleAction) {
	status, moved := specRunStatuses[action.operation]
	if !moved {
		status = domain.TemplateRunWaitingApproval
	}
	h.world.GivenRunStatus(status)
}

// does asks for action as person in a specHarness that is ready for it.
func does(h *harness, person string, action roleAction) (int, string) {
	ready(h, action)
	return asks(h, person, action)
}

// asks answers the status and the body of person asking for action.
func asks(h *harness, person string, action roleAction) (int, string) {
	method, path, _ := strings.Cut(action.operation, " ")
	body := cmp.Or(action.body, specBodies[action.operation])
	response := h.call(person, method, inFixture(specOperation{method: method, path: tenantRoot + path}, anySession), body)
	return response.Code, response.Body.String()
}

// harnessFor is shared for a read, and a new one for anything else, which can
// end what the next action needs.
func harnessFor(t *testing.T, action roleAction, shared *harness) *harness {
	t.Helper()
	if strings.HasPrefix(action.operation, http.MethodGet) {
		return shared
	}
	return specHarness(t)
}

// @openspec backend/auth/roles#a-viewer
// @openspec backend/auth/roles#an-operator
// @openspec backend/auth/roles#an-approver
// @openspec backend/auth/roles#an-owner
// @openspec backend/auth/roles#a-platform-viewer
// @openspec backend/auth/roles#a-platform-editor
// @openspec backend/auth/roles#a-platform-editor-on-someone-elses-stack
// @openspec backend/auth/roles#a-platform-admin
func TestRole_DoesWhatItAddsAndWhatTheRolesBelowItDo(t *testing.T) {
	shared := specHarness(t)
	for _, ladder := range ladders {
		for rung, role := range ladder {
			for _, action := range added(ladder[:rung+1]) {
				t.Run(role.person+" "+action.operation+" "+action.body, func(t *testing.T) {
					code, body := does(harnessFor(t, action, shared), role.person, action)

					assert.Less(t, code, http.StatusBadRequest, body)
				})
			}
		}
	}
}

// @openspec backend/auth/roles#a-viewer
// @openspec backend/auth/roles#what-a-higher-role-on-the-stack-adds
// @openspec backend/auth/roles#a-platform-viewer
// @openspec backend/auth/roles#a-platform-editor-on-someone-elses-stack
// @openspec backend/auth/roles#what-a-higher-role-on-the-platform-adds
// @openspec backend/auth/visibility#a-stack-they-can-see
func TestRole_IsRefusedWhatOnlyARoleAboveItAddsAndChangesNothing(t *testing.T) {
	h := specHarness(t)
	for _, ladder := range ladders {
		for rung, role := range ladder {
			for _, action := range added(ladder[rung+1:]) {
				t.Run(role.person+" "+action.operation+" "+action.body, func(t *testing.T) {
					ready(h, action)
					before := h.world.Store.WithoutAudit()

					code, body := asks(h, role.person, action)

					assert.Equal(t, http.StatusForbidden, code)
					assert.JSONEq(t, forbiddenBody, body)
					assert.Equal(t, before, h.world.Store.WithoutAudit())
				})
			}
		}
	}
}

// @openspec backend/auth/roles#someone-with-no-role
func TestRole_WithoutOneNothingARoleAddsIsAllowed(t *testing.T) {
	h := specHarness(t)
	for _, ladder := range ladders {
		for _, action := range added(ladder) {
			t.Run(action.operation+" "+action.body, func(t *testing.T) {
				code, body := does(h, "nobody", action)

				// Not found for a stack, which they can't see; not permitted
				// for a template and the platform.
				assert.Contains(t, []int{http.StatusNotFound, http.StatusForbidden}, code, body)
			})
		}
	}
}

// olga owns stack-2, and knows the ID of everything on stack-1.
// @openspec backend/auth/roles#another-stack
// @openspec backend/auth/visibility#a-stack-they-cant-see
// @openspec backend/auth/visibility#the-id-of-something-on-another-stack
func TestRole_OnAnotherStackOpensNothingOnThisOne(t *testing.T) {
	h := specHarness(t)
	h.world.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now)
	h.world.GrantOn("olga", "stack-2", authorization.RelationOwner)
	for _, action := range all(seeAStack, operateAStack, approveOnAStack, ownAStack) {
		t.Run(action.operation+" "+action.body, func(t *testing.T) {
			code, body := does(h, "olga", action)

			assert.Equal(t, http.StatusNotFound, code)
			assert.JSONEq(t, notFoundBody, body)
		})
	}
}

// @openspec backend/auth/roles#the-platform
func TestRole_OnAStackIsNoneOnThePlatform(t *testing.T) {
	h := specHarness(t)
	for _, action := range all(editThePlatform, administerThePlatform) {
		t.Run(action.operation+" "+action.body, func(t *testing.T) {
			code, body := does(h, "stack-owner", action)

			assert.Equal(t, http.StatusForbidden, code)
			assert.JSONEq(t, forbiddenBody, body)
		})
	}
}

// Besides the other place's roles, these are names that the authorization model
// uses for something else, and one that it doesn't have.
// @openspec backend/auth/roles#a-platform-role-on-a-stack
// @openspec backend/auth/roles#a-stacks-role-on-the-platform
// @openspec backend/auth/roles#a-made-up-role
func TestRole_ThePlaceDoesNotHaveCannotBeGiven(t *testing.T) {
	places := map[string]struct {
		giver, grants string
		not           []string
	}{
		"a stack":      {"stack-owner", "/stacks/stack-1/grants/pat", []string{"admin", "editor", "boss", "can_manage_access", "member", "parent", ""}},
		"the platform": {"platform-admin", "/platform/grants/pat", []string{"owner", "approver", "operator", "boss", "can_manage_platform_access", ""}},
	}
	for name, place := range places {
		for _, role := range place.not {
			t.Run(name+" "+role, func(t *testing.T) {
				h := specHarness(t)
				h.world.GrantStack("pat", authorization.RelationViewer)
				h.world.GrantPlatform("pat", authorization.RelationViewer)
				onStack, onPlatform := h.world.StackGrants(), h.world.PlatformGrants()

				response := h.call(place.giver, http.MethodPut, tenantRoot+place.grants, `{"role":"`+role+`"}`)

				assert.Equal(t, http.StatusUnprocessableEntity, response.Code, response.Body.String())
				assert.Equal(t, onStack, h.world.StackGrants())
				assert.Equal(t, onPlatform, h.world.PlatformGrants())
			})
		}
	}
}

// @openspec backend/auth/roles#someone-with-no-role
func TestMe_SomeoneWithNoRoleIsNamedAndMayDoNothing(t *testing.T) {
	h := newHarness(t)

	response := h.call("sam", http.MethodGet, "/v1/me", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"sub":"sam","display_name":"sam",`+
		`"global_capabilities":{"can_create_stack":false,"can_manage_templates":false,"can_read_templates":false,"can_manage_platform_access":false},`+
		`"tenant_id":"tenant-1"}`, response.Body.String())
}

// @openspec backend/auth/roles#a-lower-role-beside-a-higher-one
func TestRoles_ALowerRoleBesideAHigherOneTakesNothingAway(t *testing.T) {
	for _, action := range all(operateAStack, approveOnAStack, ownAStack) {
		t.Run(action.operation+" "+action.body, func(t *testing.T) {
			h := specHarness(t)
			h.world.GrantStack("platform-admin", authorization.RelationViewer)

			code, body := does(h, "platform-admin", action)

			assert.Less(t, code, http.StatusBadRequest, body)
		})
	}
}

// Only the role on the platform lets them see stack-2, and only the one on
// stack-1 lets them start a run there.
// @openspec backend/auth/roles#two-roles-that-differ
func TestRoles_TwoThatDifferGiveWhatEitherDoes(t *testing.T) {
	h := specHarness(t)
	h.world.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now)
	h.world.GrantStack("platform-viewer", authorization.RelationOperator)

	sees := h.call("platform-viewer", http.MethodGet, tenantRoot+"/stacks/stack-2", "")
	starts, body := does(h, "platform-viewer", roleAction{operation: startARun})

	assert.Equal(t, http.StatusOK, sees.Code)
	assert.Equal(t, http.StatusAccepted, starts, body)
}

// A session holds no roles, so one from before the role was given is enough.
// @openspec backend/auth/roles#a-role-is-given
func TestRole_CountsInASessionFromBeforeItWasGiven(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.world.GivenStack()
	h.givenSession("cookie-1", "uma", "sid-1")
	getsTheStack := func() int {
		return h.send(newRequest(http.MethodGet, tenantRoot+"/stacks/stack-1", ""), sessionCookie("cookie-1")).Code
	}
	require.Equal(t, http.StatusNotFound, getsTheStack())

	h.world.GrantStack("uma", authorization.RelationViewer)

	assert.Equal(t, http.StatusOK, getsTheStack())
}

// Who can't see stack-1 is answered the same (openapi_test.go), so an answer
// never says which of the two it is.
// @openspec backend/auth/roles#another-stack
// @openspec backend/auth/visibility#a-stack-they-cant-see
// @openspec backend/auth/visibility#the-id-of-something-on-another-stack
func TestStackAction_OnSomethingThatIsNotThereIsTheSame404(t *testing.T) {
	h := specHarness(t)
	gone := strings.NewReplacer("{stack_id}", "stack-missing", "{stack_template_id}", "st-missing", "{run_id}", "run-missing")
	for _, action := range all(seeAStack, operateAStack, approveOnAStack, ownAStack) {
		t.Run(action.operation+" "+action.body, func(t *testing.T) {
			code, body := does(h, "platform-admin", roleAction{gone.Replace(action.operation), cmp.Or(action.body, specBodies[action.operation])})

			assert.Equal(t, http.StatusNotFound, code)
			assert.JSONEq(t, notFoundBody, body)
		})
	}
}

// An admin, who may do everything, asks while no permission can be looked up.
// @openspec backend/auth/roles#a-check-that-fails
func TestPermission_ThatCannotBeCheckedIsAFaultAndChangesNothing(t *testing.T) {
	h := specHarness(t)
	h.world.GivenRunStatus(domain.TemplateRunCanceled)
	unanswered, err := authorization.NewWithDatastore(t.Context(), unreadableRoles{memory.New()}, "openplan")
	require.NoError(t, err)
	t.Cleanup(unanswered.Close)
	h.world.Service.Authorization = unanswered
	before := h.world.Store.Clone()
	actions := append(added(ladders[1]), roleAction{operation: "GET /stacks"}, roleAction{operation: "GET /attention"})
	for _, action := range actions {
		t.Run(action.operation+" "+action.body, func(t *testing.T) {
			code, body := asks(h, "platform-admin", action)

			assert.Equal(t, http.StatusInternalServerError, code, body)
			assert.Equal(t, before, h.world.Store.Clone())
		})
	}
}

// unreadableRoles is a store that can't look up who holds what.
type unreadableRoles struct{ storage.OpenFGADatastore }

var errRolesUnreadable = errors.New("connection reset")

func (unreadableRoles) Read(context.Context, string, storage.ReadFilter, storage.ReadOptions) (storage.TupleIterator, error) {
	return nil, errRolesUnreadable
}

func (unreadableRoles) ReadUserTuple(context.Context, string, storage.ReadUserTupleFilter, storage.ReadUserTupleOptions) (*openfgav1.Tuple, error) {
	return nil, errRolesUnreadable
}

func (unreadableRoles) ReadUsersetTuples(context.Context, string, storage.ReadUsersetTuplesFilter, storage.ReadUsersetTuplesOptions) (storage.TupleIterator, error) {
	return nil, errRolesUnreadable
}
