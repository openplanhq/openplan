package api_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Each route's status, Location and body against docs/openapi.yaml, for its
// main success and failure paths. Bodies are the fixture's values (apptest),
// written out: ids are minted "new-<kind>-<n>" in order, and every timestamp
// is the fixed clock's 2026-11-29T12:00:00Z.

// @openspec backend/auth/changing-access#a-new-stack
// @openspec ui/create-stack#what-you-may-do-there
// @openspec ui/create-stack#no-slug-of-your-own
func TestCreateStack_Is201AtItsLocationWithTheCreatorsCapabilities(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks", `{"name":"Billing Team"}`)

	// The slug is the name's, so slug_is_derived; the creator becomes its
	// owner, so every capability is true.
	assert.Equal(t, http.StatusCreated, response.Code)
	assert.Equal(t, "/v1/tenants/tenant-1/stacks/new-stack-1", response.Header().Get("Location"))
	assert.JSONEq(t, `{"id":"new-stack-1","tenant_id":"tenant-1","name":"Billing Team","slug":"billing-team","slug_is_derived":true,`+
		`"status":"ready","tags":{},"created_by":"ed","created_at":"2026-11-29T12:00:00Z",`+
		`"effective_capabilities":{"can_view":true,"can_operate":true,"can_approve":true,"can_manage_access":true}}`, response.Body.String())
}

func TestCreateStack_WithoutANameIsValidationFailedOnName(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks", `{"name":""}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"name is required","request_id":"req-1","errors":[{"pointer":"#/name","issue":"required","detail":"name is required"}]}`,
		response.Body.String())
}

// @openspec ui/create-stack#a-slug-of-your-own
// @openspec ui/create-stack#tags
// @openspec ui/create-stack#a-key-with-no-value
func TestCreateStack_KeepsTheSlugAndTagsItWasGiven(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks",
		`{"name":"Payments production","slug":"payments-prod","tags":{"env":"production","aws:team/a_b.c-d":"payments","trial":""}}`)

	assert.Equal(t, http.StatusCreated, response.Code)
	assert.JSONEq(t, `{"id":"new-stack-1","tenant_id":"tenant-1","name":"Payments production","slug":"payments-prod","slug_is_derived":false,`+
		`"status":"ready","tags":{"env":"production","aws:team/a_b.c-d":"payments","trial":""},"created_by":"ed","created_at":"2026-11-29T12:00:00Z",`+
		`"effective_capabilities":{"can_view":true,"can_operate":true,"can_approve":true,"can_manage_access":true}}`, response.Body.String())
}

// Spaces and line breaks around what was sent are no reason to refuse it. The
// slug is kept without them; a tag is kept as it was sent.
func TestCreateStack_TakesASlugAndTagsWithSpacesAround(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks",
		`{"name":"Payments","slug":" payments-prod\n","tags":{" env ":" prod\n"}}`)

	assert.Equal(t, http.StatusCreated, response.Code)
	assert.Equal(t, "payments-prod", h.world.Store.Stacks["new-stack-1"].Slug)
	assert.Equal(t, map[string]string{" env ": " prod\n"}, h.world.Store.Stacks["new-stack-1"].Tags)
}

// Everything wrong is said at once, a tag's key and value both, and a key is
// named as it was sent. 0x7f is the one control character that doesn't come
// before the space.
// @openspec ui/create-stack#several-things-wrong
// @openspec ui/create-stack#a-character-a-slug-cant-have
func TestCreateStack_SaysAllThatIsWrongWithASlugAndItsTags(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks",
		`{"name":"","slug":"payments_prod","tags":{" ":"x"," cost center ":"a\u007fb"}}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"5 fields need attention.","request_id":"req-1","errors":[`+
		`{"pointer":"#/name","issue":"required","detail":"name is required"},`+
		`{"pointer":"#/slug","issue":"invalid_format","detail":"slug may contain only lowercase letters, digits and hyphens"},`+
		`{"pointer":"#/tags/%20","issue":"required","detail":"a tag needs a key"},`+
		`{"pointer":"#/tags/%20cost%20center%20","issue":"invalid_format","detail":"a key may contain only letters, digits and - _ . / :"},`+
		`{"pointer":"#/tags/%20cost%20center%20","issue":"invalid_format","detail":"a value can't hold a tab or another control character"}]}`,
		response.Body.String())
}

// @openspec ui/create-stack#a-name-that-gives-no-slug
func TestCreateStack_AsksForASlugWhenTheNameGivesNone(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks", `{"name":"東京"}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"slug can't be derived from this name; give one","request_id":"req-1","errors":[`+
		`{"pointer":"#/slug","issue":"invalid_format","detail":"slug can't be derived from this name; give one"}]}`,
		response.Body.String())
}

// Only small letters: a slug is never changed to fit.
// @openspec ui/create-stack#a-character-a-slug-cant-have
func TestCreateStack_RefusesACapitalInASlug(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks", `{"name":"Payments","slug":"Prod"}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
}

// Each tag at fault is named, in the order of its key, so a form can put the
// reason on it.
// @openspec ui/create-stack#a-character-a-key-cant-have
// @openspec ui/create-stack#a-value-with-no-key
func TestCreateStack_NamesEachTagItRefuses(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodPost, tenantRoot+"/stacks",
		`{"name":"Billing","tags":{"team":"a\tb","env":"prod","cost center":"4410","":"x"}}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"3 fields need attention.","request_id":"req-1","errors":[`+
		`{"pointer":"#/tags/","issue":"required","detail":"a tag needs a key"},`+
		`{"pointer":"#/tags/cost%20center","issue":"invalid_format","detail":"a key may contain only letters, digits and - _ . / :"},`+
		`{"pointer":"#/tags/team","issue":"invalid_format","detail":"a value can't hold a tab or another control character"}]}`,
		response.Body.String())
}

// What a change leaves of stack-1, and what it makes of the rest. Each starts
// from the name, slug and tags it gives.
// @openspec backend/stacks/changing#only-the-tags
// @openspec backend/stacks/changing#a-slug-nobody-gave
// @openspec backend/stacks/changing#a-slug-someone-gave
// @openspec backend/stacks/changing#back-to-the-names
func TestUpdateStack_ChangesOnlyWhatWasSent(t *testing.T) {
	type stack struct {
		name, slug string
		tags       map[string]string
	}
	payments := stack{"Payments", "payments", map[string]string{"team": "core", "tier": "one"}}
	ownSlug := stack{"Payments", "pay", map[string]string{"team": "core"}}
	for _, tc := range []struct {
		name   string
		before stack
		body   string
		after  stack
	}{
		{"the tags, which replace all it had", payments, `{"tags":{"env":"prod"}}`, stack{"Payments", "payments", map[string]string{"env": "prod"}}},
		{"no tags", payments, `{"tags":{}}`, stack{"Payments", "payments", map[string]string{}}},
		{"a name, which a slug nobody gave follows", payments, `{"name":" Billing Team "}`, stack{"Billing Team", "billing-team", payments.tags}},
		{"a name, and a slug someone gave stays", ownSlug, `{"name":"Billing Team"}`, stack{"Billing Team", "pay", ownSlug.tags}},
		{"a slug", payments, `{"slug":" pay "}`, stack{"Payments", "pay", payments.tags}},
		{"an empty slug, for the one the name gives", ownSlug, `{"slug":""}`, stack{"Payments", "payments", ownSlug.tags}},
		{"a name and an empty slug", ownSlug, `{"name":"Billing","slug":""}`, stack{"Billing", "billing", ownSlug.tags}},
		{"nothing", ownSlug, `{}`, ownSlug},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.world.GivenStack()
			h.world.GrantStack("olive", authorization.RelationOwner)
			h.givenStackCalled(tc.before.name, tc.before.slug, tc.before.tags)

			response := h.call("olive", http.MethodPatch, tenantRoot+"/stacks/stack-1", tc.body)

			assert.Equal(t, http.StatusOK, response.Code)
			stored := h.world.Store.Stacks[apptest.StackID]
			assert.Equal(t, tc.after, stack{stored.Name, stored.Slug, stored.Tags})
		})
	}
}

func TestUpdateStack_Is200WithTheStack(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantPlatform("ada", authorization.RelationAdmin)

	response := h.call("ada", http.MethodPatch, tenantRoot+"/stacks/stack-1", `{"name":"Billing","slug":"bill","tags":{"env":"prod"}}`)

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":"stack-1","tenant_id":"tenant-1","name":"Billing","slug":"bill","slug_is_derived":false,"status":"ready",`+
		`"tags":{"env":"prod"},"created_by":"","created_at":"2026-11-27T12:00:00Z",`+
		`"effective_capabilities":{"can_view":true,"can_operate":true,"can_approve":true,"can_manage_access":true}}`, response.Body.String())
}

// The reasons a new stack is refused for, at the same places, and the stack is
// as it was.
// @openspec backend/stacks/changing#a-rule-broken
func TestUpdateStack_RefusesWhatANewStackWouldBeRefused(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("olive", authorization.RelationOwner)
	before := h.world.Store.Stacks[apptest.StackID]

	response := h.call("olive", http.MethodPatch, tenantRoot+"/stacks/stack-1", `{"name":" ","slug":"a_b","tags":{"cost center":"1"}}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"3 fields need attention.","request_id":"req-1","errors":[`+
		`{"pointer":"#/name","issue":"required","detail":"name is required"},`+
		`{"pointer":"#/slug","issue":"invalid_format","detail":"slug may contain only lowercase letters, digits and hyphens"},`+
		`{"pointer":"#/tags/cost%20center","issue":"invalid_format","detail":"a key may contain only letters, digits and - _ . / :"}]}`,
		response.Body.String())
	assert.Equal(t, before, h.world.Store.Stacks[apptest.StackID])
}

// A new name that gives no slug asks for one only where the slug would follow.
func TestUpdateStack_AsksForASlugWhenTheNewNameGivesNone(t *testing.T) {
	for _, tc := range []struct {
		name, slug string
		status     int
	}{
		{"its slug is the name's", "payments", http.StatusUnprocessableEntity},
		{"it has a slug of its own", "pay", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.world.GivenStack()
			h.world.GrantStack("olive", authorization.RelationOwner)
			h.givenStackCalled("Payments", tc.slug, nil)

			response := h.call("olive", http.MethodPatch, tenantRoot+"/stacks/stack-1", `{"name":"東京"}`)

			assert.Equal(t, tc.status, response.Code)
		})
	}
}

// A stack is found by its ID, which no change touches.
// @openspec backend/stacks/changing#a-link-to-the-stack
func TestUpdateStack_LeavesTheStackAtItsAddress(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("olive", authorization.RelationOwner)
	h.call("olive", http.MethodPatch, tenantRoot+"/stacks/stack-1", `{"name":"Billing","slug":"bill"}`)

	response := h.call("olive", http.MethodGet, tenantRoot+"/stacks/stack-1", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"name":"Billing"`)
}

// @openspec backend/stacks/deleting#the-stack-and-its-runs
func TestDeleteStack_Is204AndTheStackIsGone(t *testing.T) {
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodDelete, tenantRoot+"/stacks/stack-1", "")

	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Empty(t, response.Body.String())
	assert.JSONEq(t, notFoundBody, h.call("olive", http.MethodGet, tenantRoot+"/stacks/stack-1", "").Body.String())
}

// @openspec backend/stacks/deleting#an-unfinished-run
func TestDeleteStack_WithSomethingInTheWayIsStackInUse(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodDelete, tenantRoot+"/stacks/stack-1", "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/stack-in-use","title":"The stack is in use","status":409,"request_id":"req-1",`+
		`"detail":"Still in the way: st-1 (run #7 is waiting for approval: approve or discard it).",`+
		`"blockers":[{"stack_template_id":"st-1","key":"","reason":"run_unfinished","run_number":7,"run_status":"waiting_approval"}]}`,
		response.Body.String())
}

// A credential has no read of its own, so its 201 carries no Location, and a
// value defaults to sensitive and never comes back.
// @openspec backend/environment/handling#nobody-says-which-it-is
func TestCreateCredential_SensitiveByDefaultAndItsValueIsNotReturned(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"AWS_SECRET_ACCESS_KEY","value":"s3cr3t"}`)

	assert.Equal(t, http.StatusCreated, response.Code)
	assert.Empty(t, response.Header().Get("Location"))
	assert.JSONEq(t, `{"id":"new-cred-1","name":"AWS_SECRET_ACCESS_KEY","scope":"stack","stack_id":"stack-1","sensitive":true,`+
		`"created_at":"2026-11-29T12:00:00Z"}`, response.Body.String())
}

// @openspec backend/environment/handling#a-variable
func TestCreateCredential_NotSensitiveReturnsItsValue(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"AWS_REGION","value":"eu-west-1","sensitive":false}`)

	assert.JSONEq(t, `{"id":"new-cred-1","name":"AWS_REGION","scope":"stack","stack_id":"stack-1","sensitive":false,`+
		`"value":"eu-west-1","created_at":"2026-11-29T12:00:00Z"}`, response.Body.String())
}

// @openspec ui/environment#spaces-and-line-breaks-in-a-value
func TestCreateCredential_ValueIsListedExactlyAsSent(t *testing.T) {
	h := ownerHarness(t)
	h.call("olive", http.MethodPost, stackCredentials, `{"name":"TLS_CERT","value":"  line one\nline two \n","sensitive":false}`)

	response := h.call("olive", http.MethodGet, stackCredentials, "")

	assert.Contains(t, response.Body.String(), `"value":"  line one\nline two \n"`)
}

// @openspec backend/environment/handling#a-variable
// @openspec ui/environment#a-saved-secret
func TestListCredentials_ShowsOnlyValuesThatAreNotSensitive(t *testing.T) {
	h := ownerHarness(t)
	h.world.GivenStackCredential("cred-secret", "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)
	h.world.GivenStackCredential("cred-region", "AWS_REGION", "eu-west-1", false)

	response := h.call("olive", http.MethodGet, stackCredentials, "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[`+
		`{"id":"cred-secret","name":"AWS_SECRET_ACCESS_KEY","scope":"stack","stack_id":"stack-1","sensitive":true,"created_at":"2026-11-29T12:00:00Z"},`+
		`{"id":"cred-region","name":"AWS_REGION","scope":"stack","stack_id":"stack-1","sensitive":false,"value":"eu-west-1","created_at":"2026-11-29T12:00:00Z"}`+
		`],"next_cursor":null}`, response.Body.String())
}

func TestDeleteCredential_Is204WithNoBody(t *testing.T) {
	h := ownerHarness(t)
	h.world.GivenStackCredential(apptest.CredentialID, "AWS_REGION", "eu-west-1", false)

	response := h.call("olive", http.MethodDelete, stackCredentials+"/cred-1", "")

	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Empty(t, response.Body.String())
}

// @openspec ui/environment#deleting-an-entry
func TestDeleteCredential_CredentialIsGoneFromTheList(t *testing.T) {
	h := ownerHarness(t)
	h.world.GivenStackCredential(apptest.CredentialID, "AWS_REGION", "eu-west-1", false)
	h.call("olive", http.MethodDelete, stackCredentials+"/cred-1", "")

	response := h.call("olive", http.MethodGet, stackCredentials, "")

	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, response.Body.String())
}

const startRunOnST1 = tenantRoot + "/stack-templates/st-1/runs"

// The run is queued, not done, so the 202 points at where to follow it. It
// runs the desired revision, rev-2 at main/abc123, and is the template's
// first run.
func TestStartRun_Is202WithTheQueuedRunAtItsLocation(t *testing.T) {
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("otis", authorization.RelationOperator)

	response := h.call("otis", http.MethodPost, startRunOnST1, startPlan)

	assert.Equal(t, http.StatusAccepted, response.Code)
	assert.Equal(t, "/v1/tenants/tenant-1/template-runs/new-run-1", response.Header().Get("Location"))
	assert.JSONEq(t, `{"id":"new-run-1","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"plan",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"queued","step":"","trigger_actor":"otis","trigger_actor_display_name":"otis",`+
		`"created_at":"2026-11-29T12:00:00Z","discarded_by":"","discarded_by_display_name":"","error_summary":"","command_error":"","failed_command":"","failed_command_line":"","run_number":1,"auto_approve":false,`+
		`"plan_summary":null,"plan_changes":null}`, response.Body.String())
}

func TestStartRun_UnknownOperationIsValidationFailed(t *testing.T) {
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("otis", authorization.RelationOperator)

	response := h.call("otis", http.MethodPost, startRunOnST1, `{"operation":"nuke"}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"operation must be plan, apply or destroy","request_id":"req-1",`+
		`"errors":[{"pointer":"#/operation","issue":"unsupported","detail":"operation must be plan, apply or destroy"}]}`, response.Body.String())
}

// Run #7's plan is waiting, so it is the run in the way, named in the detail.
// @openspec backend/runs/approving#a-second-run
func TestStartRun_WhileAPlanWaitsIsRunInFlightNamingIt(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.GrantStack("otis", authorization.RelationOperator)

	response := h.call("otis", http.MethodPost, startRunOnST1, startPlan)

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/run-in-flight","title":"Another run is in progress","status":409,`+
		`"detail":"Run #7 has a plan waiting for approval. Approve or discard it first.","request_id":"req-1"}`, response.Body.String())
}

// The answer is the run read back, so it carries its executions as a read
// of one run does. The fixture's run #7 was created at 10:00.
func TestApproveRun_Is202WithTheApprovedRunAtItsLocation(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodPost, approveRun7, "")

	assert.Equal(t, http.StatusAccepted, response.Code)
	assert.Equal(t, "/v1/tenants/tenant-1/template-runs/run-7", response.Header().Get("Location"))
	assert.JSONEq(t, `{"id":"run-7","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"apply",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"approved","step":"","trigger_actor":"olly","trigger_actor_display_name":"olly",`+
		`"created_at":"2026-11-29T10:00:00Z","discarded_by":"","discarded_by_display_name":"","error_summary":"","command_error":"","failed_command":"","failed_command_line":"","run_number":7,"auto_approve":false,`+
		`"plan_summary":null,"plan_changes":null,"executions":[]}`, response.Body.String())
}

func TestApproveRun_RunNoLongerWaitingIsRunNotApprovable(t *testing.T) {
	h := waitingPlanHarness(t)
	h.call("ann", http.MethodPost, approveRun7, "")

	response := h.call("ann", http.MethodPost, approveRun7, "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/run-not-approvable","title":"The run can't be approved","status":409,`+
		`"detail":"The run isn't waiting for approval any more. Someone may have acted on it first.","request_id":"req-1"}`, response.Body.String())
}

// The trail is down, and the answer is still no; the log keeps what the trail
// couldn't.
// @openspec backend/audit/trail#a-refusal-that-cant-be-recorded
func TestApproveRun_RefusalTheTrailCannotRecordStandsAndIsLogged(t *testing.T) {
	logs := captureLogs(t)
	h := waitingPlanHarness(t)
	h.world.GrantStack("otis", authorization.RelationOperator)
	h.world.Store.RefuseAudit = errors.New("audit insert failed")

	response := h.call("otis", http.MethodPost, approveRun7, "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Equal(t, domain.TemplateRunWaitingApproval, h.world.Store.Runs[apptest.RunID].Status)
	line := logLine(t, logs, "security audit write failed")
	assert.Equal(t, "otis", line["actor"])
	assert.Equal(t, "failed_access_attempt", line["action"])
}

const discardRun7 = tenantRoot + "/template-runs/run-7/discard"

func TestDiscardRun_Is204WithAReason(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodPost, discardRun7, `{"reason":"superseded"}`)

	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Empty(t, response.Body.String())
}

// The fixture's run #7 was created at 10:00, and discarded at the clock's 12:00.
// @openspec backend/runs/approving#a-plan-someone-else-started
func TestGetRun_DiscardedRunNamesWhoDiscardedIt(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.SignedIn("ann", "Ann Lee")
	h.call("ann", http.MethodPost, discardRun7, "")

	response := h.call("ann", http.MethodGet, tenantRoot+"/template-runs/run-7", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":"run-7","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"apply",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"canceled","step":"","trigger_actor":"olly","trigger_actor_display_name":"olly",`+
		`"created_at":"2026-11-29T10:00:00Z","completed_at":"2026-11-29T12:00:00Z","discarded_by":"ann","discarded_by_display_name":"Ann Lee",`+
		`"error_summary":"","command_error":"","failed_command":"","failed_command_line":"","run_number":7,"auto_approve":false,`+
		`"plan_summary":null,"plan_changes":null,"executions":[]}`, response.Body.String())
}

func TestDiscardRun_FinishedRunIsRunNotDiscardable(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.GivenRunStatus(domain.TemplateRunCompleted)

	response := h.call("ann", http.MethodPost, discardRun7, "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/run-not-discardable","title":"The run can't be discarded","status":409,`+
		`"detail":"The run has no plan waiting to discard.","request_id":"req-1"}`, response.Body.String())
}

// @openspec backend/runs/approving#ending-a-plan-that-waits
func TestEndRun_PlanWaitingForApprovalIsRunNotEndable(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.GrantStack("otis", authorization.RelationOperator)

	response := h.call("otis", http.MethodPost, tenantRoot+"/template-runs/run-7/end", "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/run-not-endable","title":"The run can't be ended","status":409,`+
		`"detail":"Only a run that is queued or running can be ended. A plan waiting for approval is discarded instead, and a finished run needs nothing.",`+
		`"request_id":"req-1"}`, response.Body.String())
}

// A read of one run fills executions, empty for a run no workflow has
// carried yet; the trigger actor hasn't signed in, so their sub labels them.
// A viewer is the lowest role that may read it.
func TestGetRun_ViewerGetsTheRunWithItsExecutions(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/template-runs/run-7", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":"run-7","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"apply",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"waiting_approval","step":"","trigger_actor":"olly","trigger_actor_display_name":"olly",`+
		`"created_at":"2026-11-29T10:00:00Z","discarded_by":"","discarded_by_display_name":"","error_summary":"","command_error":"","failed_command":"","failed_command_line":"","run_number":7,"auto_approve":false,`+
		`"plan_summary":null,"plan_changes":null,"executions":[]}`, response.Body.String())
}

// A run that failed in a command names it beside what it said, as the
// command and as people read it (#536); the run ended at the fixed clock's
// now.
func TestGetRun_FailedRunNamesTheCommandItFailedIn(t *testing.T) {
	h := waitingPlanHarness(t)
	h.world.GivenRunStatus(domain.TemplateRunFailed)
	failed := h.world.Store.Runs[apptest.RunID]
	failed.ErrorSummary = "template run activity failed: run terraform: plan: exit status 1"
	failed.CommandError = "Error: Unsupported argument"
	failed.FailedCommand = domain.TerraformCommandPlan
	h.world.Store.Runs[apptest.RunID] = failed
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/template-runs/run-7", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":"run-7","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"apply",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"failed","step":"","trigger_actor":"olly","trigger_actor_display_name":"olly",`+
		`"created_at":"2026-11-29T10:00:00Z","completed_at":"2026-11-29T12:00:00Z","discarded_by":"","discarded_by_display_name":"",`+
		`"error_summary":"template run activity failed: run terraform: plan: exit status 1","command_error":"Error: Unsupported argument",`+
		`"failed_command":"plan","failed_command_line":"tofu plan","run_number":7,"auto_approve":false,`+
		`"plan_summary":null,"plan_changes":null,"executions":[]}`, response.Body.String())
}

// A run's page is addressed by its number, so one that isn't a number names
// no run.
func TestGetRunByNumber_NumberThatIsNotOneIsNotFound(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodGet, tenantRoot+"/stack-templates/st-1/runs/seven", "")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, notFoundBody, response.Body.String())
}

const patsStackGrant = tenantRoot + "/stacks/stack-1/grants/pat"

// grantHarness is the fixture's stack owned by olive, with pat signed in.
func grantHarness(t *testing.T) *harness {
	t.Helper()
	h := ownerHarness(t)
	h.world.SignedIn("pat", "Pat")
	return h
}

func TestAssignStackRole_NewGrantIs201(t *testing.T) {
	h := grantHarness(t)

	response := h.call("olive", http.MethodPut, patsStackGrant, `{"role":"viewer"}`)

	assert.Equal(t, http.StatusCreated, response.Code)
	assert.JSONEq(t, `{"user_sub":"pat","role":"viewer","display_name":"Pat","email":""}`, response.Body.String())
}

func TestAssignStackRole_ChangedGrantIs200(t *testing.T) {
	h := grantHarness(t)
	h.world.GrantStack("pat", authorization.RelationViewer)

	response := h.call("olive", http.MethodPut, patsStackGrant, `{"role":"operator"}`)

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"user_sub":"pat","role":"operator","display_name":"Pat","email":""}`, response.Body.String())
}

// The person is named by the path alone, so a body naming one is refused.
func TestAssignStackRole_UserSubInTheBodyIsMalformed(t *testing.T) {
	h := grantHarness(t)

	response := h.call("olive", http.MethodPut, patsStackGrant, `{"role":"viewer","user_sub":"mallory"}`)

	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

// @openspec backend/auth/changing-access#someone-who-has-never-signed-in
func TestAssignRole_PersonWhoNeverSignedInIsValidationFailed(t *testing.T) {
	grants := map[string]string{
		"on a stack":      patsStackGrant,
		"on the platform": tenantRoot + "/platform/grants/pat",
	}
	for name, grant := range grants {
		t.Run(name, func(t *testing.T) {
			h := ownerHarness(t)
			h.world.GrantPlatform("ada", authorization.RelationAdmin)

			response := h.call("ada", http.MethodPut, grant, `{"role":"viewer"}`)

			assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
			assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
				`"detail":"that person hasn't signed in to openplan yet; they need to sign in once before a role can be granted","request_id":"req-1",`+
				`"errors":[{"pointer":"#/user_sub","issue":"not_signed_in","detail":"that person hasn't signed in to openplan yet; they need to sign in once before a role can be granted"}]}`,
				response.Body.String())
		})
	}
}

// admin is a role the platform grants, not a stack; OpenFGA would refuse
// the write, which used to surface as a 500.
func TestAssignStackRole_PlatformRoleIsValidationFailed(t *testing.T) {
	h := grantHarness(t)

	response := h.call("olive", http.MethodPut, patsStackGrant, `{"role":"admin"}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"role must be one a stack can grant","request_id":"req-1",`+
		`"errors":[{"pointer":"#/role","issue":"unsupported","detail":"role must be one a stack can grant"}]}`,
		response.Body.String())
}

func TestListStackGrants_IsEveryGrantInOnePage(t *testing.T) {
	h := grantHarness(t)
	h.world.GrantStack("pat", authorization.RelationViewer)

	response := h.call("olive", http.MethodGet, tenantRoot+"/stacks/stack-1/grants", "")

	// olive never signed in, so her sub labels her.
	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"user_sub":"olive","role":"owner","display_name":"olive","email":""},`+
		`{"user_sub":"pat","role":"viewer","display_name":"Pat","email":""}],"next_cursor":null}`, response.Body.String())
}

func TestRevokeStackRole_Is204(t *testing.T) {
	h := grantHarness(t)
	h.world.GrantStack("pat", authorization.RelationViewer)

	response := h.call("olive", http.MethodDelete, patsStackGrant, "")

	assert.Equal(t, http.StatusNoContent, response.Code)
}

func TestRevokeStackRole_LastOwnerIsRefused(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodDelete, tenantRoot+"/stacks/stack-1/grants/olive", "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/last-owner","title":"The stack needs an owner","status":409,`+
		`"detail":"This is the stack's last owner. Make someone else owner first.","request_id":"req-1"}`, response.Body.String())
}

// @openspec backend/auth/changing-access#the-only-admin
func TestPlatformRoles_TakingTheLastAdminsRoleIsAConflict(t *testing.T) {
	requests := map[string]struct{ method, body string }{
		"demoting": {http.MethodPut, `{"role":"viewer"}`},
		"removing": {http.MethodDelete, ""},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.world.SignedIn("ada", "Ada")
			h.world.GrantPlatform("ada", authorization.RelationAdmin)

			response := h.call("ada", request.method, tenantRoot+"/platform/grants/ada", request.body)

			assert.Equal(t, http.StatusConflict, response.Code)
			assert.JSONEq(t, `{"type":"https://openplan.run/problems/last-admin","title":"openplan needs an admin","status":409,`+
				`"detail":"This is the last admin. Make someone else an admin first.","request_id":"req-1"}`, response.Body.String())
		})
	}
}

// @openspec ui/every-page#a-platform-admin
func TestMe_PlatformAdminHoldsEveryGlobalCapability(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ada", authorization.RelationAdmin)

	response := h.call("ada", http.MethodGet, "/v1/me", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"sub":"ada","display_name":"ada",`+
		`"global_capabilities":{"can_create_stack":true,"can_manage_templates":true,"can_read_templates":true,"can_manage_platform_access":true},`+
		`"tenant_id":"tenant-1"}`, response.Body.String())
}

// A stack role opens the template catalog, so the client can show it, and
// nothing else platform-wide.
// @openspec ui/every-page#someone-with-a-role
func TestMe_StackOwnerWithNoPlatformRoleMayOnlyReadTemplates(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodGet, "/v1/me", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"sub":"olive","display_name":"olive",`+
		`"global_capabilities":{"can_create_stack":false,"can_manage_templates":false,"can_read_templates":true,"can_manage_platform_access":false},`+
		`"tenant_id":"tenant-1"}`, response.Body.String())
}

// A revision that declares no variables still answers a list, not null:
// the repository's nil means none.
func TestRevisionVariables_NoneIsAnEmptyList(t *testing.T) {
	h := newHarness(t)
	h.world.GivenRevision("rev-bare")
	h.world.GrantPlatform("vera", authorization.RelationViewer)

	response := h.call("vera", http.MethodGet, tenantRoot+"/template-revisions/rev-bare/variables", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, response.Body.String())
}
