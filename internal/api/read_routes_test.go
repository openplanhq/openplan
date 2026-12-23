package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Every read route as a client sees it (docs/openapi.yaml): no session is a
// 401; someone who can't see a stack gets the 404 a stack that doesn't exist
// gets, on every route under it; a template or platform read refuses with a
// 403 before it looks its target up; and the lowest role that may read gets a
// 200 with the documented body.

// readHarness is run #7's world with something behind every read route:
// a credential in each scope, run #7's stored plan-1 log and the one change
// its plan makes, and pat, who has signed in, to search for.
func readHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.world.GivenPlanWaitingApproval()
	h.world.GivenStackCredential(apptest.CredentialID, "AWS_REGION", "eu-west-1", false)
	h.world.GivenStackTemplateCredential("cred-template", "TOKEN", "t0k3n", true)
	h.world.Store.Logs = append(h.world.Store.Logs, domain.TemplateRunLog{
		TenantID: apptest.Tenant, RunID: apptest.RunID, Name: "plan-1", RunPhase: domain.RunPhasePlan, Seq: 1,
		Command: domain.TerraformCommandPlan, State: domain.TemplateRunLogComplete, ObjectKey: "logs/run-7/plan-1",
		ContentType: "text/plain; charset=utf-8", SizeBytes: 16, UploadedAt: apptest.Now,
	})
	h.world.Store.LogBodies["logs/run-7/plan-1"] = []byte("Plan: 1 to add.\n")
	h.world.Store.Changes[apptest.RunID] = []domain.PlanResourceChange{{
		Position: 0, Address: "aws_s3_bucket.logs", Mode: "managed", Type: "aws_s3_bucket", Name: "logs",
		ProviderName: "registry.opentofu.org/hashicorp/aws", Action: domain.PlanChangeCreate, After: json.RawMessage(`{"bucket":"payments-logs"}`),
	}}
	h.world.SignedIn("pat", "Pat")
	return h
}

// stackReadRoutes are the reads under a stack, each with the same route for
// a target that doesn't exist.
var stackReadRoutes = []struct{ path, missing string }{
	{"/stacks/stack-1", "/stacks/stack-missing"},
	{"/stacks/stack-1/credentials", "/stacks/stack-missing/credentials"},
	{"/stack-templates/st-1/credentials", "/stack-templates/st-missing/credentials"},
	{"/stacks/stack-1/template-credentials", "/stacks/stack-missing/template-credentials"},
	{"/stacks/stack-1/template-aws-connections", "/stacks/stack-missing/template-aws-connections"},
	{"/stacks/stack-1/grants", "/stacks/stack-missing/grants"},
	{"/users/search?q=pat&stack_id=stack-1", "/users/search?q=pat&stack_id=stack-missing"},
	{"/stack-templates/st-1/runs", "/stack-templates/st-missing/runs"},
	{"/stack-templates/st-1/runs/7", "/stack-templates/st-1/runs/8"},
	{"/template-runs/run-7", "/template-runs/run-missing"},
	{"/template-runs/run-7/changes", "/template-runs/run-missing/changes"},
	{"/template-runs/run-7/logs", "/template-runs/run-missing/logs"},
	{"/template-runs/run-7/logs/plan-1", "/template-runs/run-7/logs/plan-9"},
}

// templateReadRoutes are the reads of the template catalog, which any role
// opens.
var templateReadRoutes = []string{
	"/templates",
	"/templates/tpl-1",
	"/templates/tpl-1/revisions",
	"/template-revisions/rev-2/variables",
}

// platformReadRoutes are the reads that take a platform role.
var platformReadRoutes = []string{
	"/platform/grants",
	"/users/search?q=pat",
}

// everyReadRoute is every read route above, and the two lists that filter
// rather than refuse.
func everyReadRoute() []string {
	paths := []string{"/stacks", "/attention"}
	for _, route := range stackReadRoutes {
		paths = append(paths, route.path)
	}
	paths = append(paths, templateReadRoutes...)
	return append(paths, platformReadRoutes...)
}

func TestReadRoute_WithoutASessionIs401(t *testing.T) {
	for _, path := range everyReadRoute() {
		t.Run(path, func(t *testing.T) {
			server := authenticatedServer(t)

			response := serve(server, anonymous, newRequest(http.MethodGet, tenantRoot+path, ""))

			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.JSONEq(t, unauthorizedBody, response.Body.String())
		})
	}
}

// Behind the session middleware, the service refuses an anonymous request
// itself, so a route left off the middleware would still not answer.
func TestReadRoute_WithoutAPrincipalIs401(t *testing.T) {
	for _, path := range everyReadRoute() {
		t.Run(path, func(t *testing.T) {
			h := readHarness(t)

			response := h.call(anonymous, http.MethodGet, tenantRoot+path, "")

			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.JSONEq(t, unauthorizedBody, response.Body.String())
		})
	}
}

func TestStackReadRoute_StrangerIs404(t *testing.T) {
	for _, route := range stackReadRoutes {
		t.Run(route.path, func(t *testing.T) {
			h := readHarness(t)

			response := h.call("sam", http.MethodGet, tenantRoot+route.path, "")

			assert.Equal(t, http.StatusNotFound, response.Code)
			assert.JSONEq(t, notFoundBody, response.Body.String())
		})
	}
}

// The stranger's 404 above, byte for byte, for a target that doesn't exist,
// asked by someone who could read anything that did.
func TestStackReadRoute_TargetThatDoesNotExistIsTheSame404(t *testing.T) {
	for _, route := range stackReadRoutes {
		t.Run(route.missing, func(t *testing.T) {
			h := readHarness(t)
			h.world.GrantPlatform("ada", authorization.RelationAdmin)

			response := h.call("ada", http.MethodGet, tenantRoot+route.missing, "")

			assert.Equal(t, http.StatusNotFound, response.Code)
			assert.JSONEq(t, notFoundBody, response.Body.String())
		})
	}
}

func TestTemplateReadRoute_StackViewerWithNoPlatformRoleIs200(t *testing.T) {
	for _, path := range templateReadRoutes {
		t.Run(path, func(t *testing.T) {
			h := readHarness(t)
			h.world.GrantStack("vic", authorization.RelationViewer)

			response := h.call("vic", http.MethodGet, tenantRoot+path, "")

			assert.Equal(t, http.StatusOK, response.Code)
		})
	}
}

// The 403 is the same whether the target exists or not.
func TestTemplateReadRoute_SomeoneWithNoRoleIs403(t *testing.T) {
	for _, path := range append([]string{"/templates/tpl-missing", "/template-revisions/rev-missing/variables"}, templateReadRoutes...) {
		t.Run(path, func(t *testing.T) {
			h := readHarness(t)
			h.world.GrantStack("olive", authorization.RelationOwner)

			response := h.call("sam", http.MethodGet, tenantRoot+path, "")

			assert.Equal(t, http.StatusForbidden, response.Code)
			assert.JSONEq(t, forbiddenBody, response.Body.String())
		})
	}
}

// Owning a stack is no platform role.
func TestPlatformReadRoute_StackOwnerWithNoPlatformRoleIs403(t *testing.T) {
	for _, path := range platformReadRoutes {
		t.Run(path, func(t *testing.T) {
			h := readHarness(t)
			h.world.GrantStack("olive", authorization.RelationOwner)

			response := h.call("olive", http.MethodGet, tenantRoot+path, "")

			assert.Equal(t, http.StatusForbidden, response.Code)
			assert.JSONEq(t, forbiddenBody, response.Body.String())
		})
	}
}

// The bodies below are the fixture's values (apptest) written out. tpl-1 was
// registered on 25 November and rev-2 recorded on the 26th, both at noon; run
// #7 was created at 10:00 on the 29th and its plan finished at 11:00.

const (
	// template1 is tpl-1, named by rev-2, its latest revision, on rev-2's commit.
	template1 = `{"id":"tpl-1","tenant_id":"tenant-1","repo_owner":"acme","repo_name":"infra","source_ref":"main","root_path":".",` +
		`"name":"network","description":"","tags":[],"latest_template_revision_id":"rev-2",` +
		`"latest_commit_sha":"abc123","latest_commit_subject":"Add the network","latest_sync":null,"created_at":"2026-11-25T12:00:00Z"}`
	// run7 is run #7 as a list shows it, without executions.
	run7 = `{"id":"run-7","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"apply",` +
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"waiting_approval","step":"","trigger_actor":"olly","trigger_actor_display_name":"olly",` +
		`"created_at":"2026-11-29T10:00:00Z","discarded_by":"","discarded_by_display_name":"","error_summary":"","command_error":"","failed_command":"","failed_command_line":"","run_number":7,"auto_approve":false,` +
		`"plan_summary":null,"plan_changes":null}`
	// stack1 is stack-1 as a viewer sees it: they may view and do nothing else.
	stack1 = `"id":"stack-1","tenant_id":"tenant-1","name":"Payments","slug":"payments","slug_is_derived":true,"status":"ready","tags":{},` +
		`"created_by":"","created_at":"2026-11-27T12:00:00Z",` +
		`"effective_capabilities":{"can_view":true,"can_operate":false,"can_approve":false,"can_manage_access":false}`
)

func TestListTemplates_PlatformViewerGetsTheTemplates(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("vera", authorization.RelationViewer)

	response := h.call("vera", http.MethodGet, tenantRoot+"/templates", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[`+template1+`],"next_cursor":null}`, response.Body.String())
}

func TestGetTemplate_PlatformViewerGetsTheTemplate(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("vera", authorization.RelationViewer)

	response := h.call("vera", http.MethodGet, tenantRoot+"/templates/tpl-1", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, template1, response.Body.String())
}

// A latest sync that was invalid for a common cause gives its code beside its
// reason: a client words the code, and shows the reason as the details
// (#455). It was requested an hour before the fixed clock's noon and ended
// a minute later.
func TestGetTemplate_AnInvalidLatestSyncGivesItsCodeAndItsReason(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("vera", authorization.RelationViewer)
	template := h.world.Store.Templates[apptest.TemplateID]
	template.LatestSync = &domain.LatestTemplateSync{
		Status: domain.TemplateSyncStateInvalid, SourceRef: "mian", ErrorCode: domain.TemplateSyncRefNotFound,
		ErrorSummary: "fatal: Remote branch mian not found in upstream origin",
		RequestedAt:  apptest.Now.Add(-time.Hour), CompletedAt: apptest.Now.Add(-59 * time.Minute),
	}
	h.world.Store.Templates[apptest.TemplateID] = template

	response := h.call("vera", http.MethodGet, tenantRoot+"/templates/tpl-1", "")

	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		LatestSync json.RawMessage `json:"latest_sync"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.JSONEq(t, `{"status":"invalid","source_ref":"mian","error_code":"ref_not_found",`+
		`"error_summary":"fatal: Remote branch mian not found in upstream origin","resolved_commit_sha":"",`+
		`"requested_at":"2026-11-29T11:00:00Z","completed_at":"2026-11-29T11:01:00Z"}`, string(body.LatestSync))
}

func TestListTemplateRevisions_PlatformViewerGetsTheRevisions(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("vera", authorization.RelationViewer)

	response := h.call("vera", http.MethodGet, tenantRoot+"/templates/tpl-1/revisions", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"id":"rev-2","tenant_id":"tenant-1","template_id":"tpl-1","repo_owner":"acme","repo_name":"infra",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","commit_subject":"Add the network","root_path":".","name":"network","description":"","tags":[],`+
		`"status":"active","created_at":"2026-11-26T12:00:00Z","in_latest_history":null}],"next_cursor":null}`, response.Body.String())
}

func TestListTemplateRevisions_SaysWhetherTheLatestHasARevision(t *testing.T) {
	for answer, want := range map[bool]string{true: "true", false: "false"} {
		t.Run(want, func(t *testing.T) {
			h := readHarness(t)
			h.world.GrantPlatform("vera", authorization.RelationViewer)
			revision := h.world.Store.Revisions["rev-2"]
			revision.InLatestHistory = &answer
			h.world.Store.Revisions["rev-2"] = revision

			response := h.call("vera", http.MethodGet, tenantRoot+"/templates/tpl-1/revisions", "")

			assert.Contains(t, response.Body.String(), `"in_latest_history":`+want)
		})
	}
}

func TestRevisionVariables_PlatformViewerGetsTheVariables(t *testing.T) {
	// rev-2 declares one optional string, size.
	h := readHarness(t)
	h.world.GrantPlatform("vera", authorization.RelationViewer)

	response := h.call("vera", http.MethodGet, tenantRoot+"/template-revisions/rev-2/variables", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"template_revision_id":"rev-2","name":"size","type_expression":"string","description":"",`+
		`"required":false,"has_default":false,"sensitive":false,"has_validation":false}],"next_cursor":null}`, response.Body.String())
}

// stack-2 is in the tenant too, but vic can't see it, so it isn't listed;
// stack-1 has st-1 installed, and stack-2's st-2 is not counted with it.
func TestListStacks_ViewerGetsOnlyTheStacksTheyCanView(t *testing.T) {
	h := readHarness(t)
	h.world.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	h.world.Store.StackTemplates["st-2"] = domain.StackTemplate{ID: "st-2", TenantID: apptest.Tenant, StackID: "stack-2", TemplateID: apptest.TemplateID, Lifecycle: domain.StackTemplateActive}
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{`+stack1+`,"template_count":1}],"next_cursor":null}`, response.Body.String())
}

func TestListStacks_StrangerGetsAnEmptyList(t *testing.T) {
	h := readHarness(t)

	response := h.call("sam", http.MethodGet, tenantRoot+"/stacks", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, response.Body.String())
}

// st-1 is labelled from its desired revision, rev-2 "network" on main, in
// acme/infra at the repository root. Its
// plan ran against exactly what is desired, so it matches; nothing has been
// applied.
func TestGetStack_ViewerGetsTheStackWithItsTemplates(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks/stack-1", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"stack":{`+stack1+`},"templates":[{"id":"st-1","stack_id":"stack-1","key":"","template_id":"tpl-1",`+
		`"desired_template_revision_id":"rev-2","last_applied_template_revision_id":"","source_ref":"main",`+
		`"repo_owner":"acme","repo_name":"infra","root_path":".","workspace_name":"payments_st1",`+
		`"display_name":"network","config":{"size":"m"},"last_applied_run_id":"","pending_plan_run_id":"run-7",`+
		`"pending_plan_at":"2026-11-29T11:00:00Z","plan_state":"matches","live_state":"never","created_by":"","lifecycle":"active"}]}`,
		response.Body.String())
}

func TestListStackTemplateCredentials_OwnerGetsThemWithoutSensitiveValues(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodGet, tenantRoot+"/stack-templates/st-1/credentials", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"id":"cred-template","name":"TOKEN","scope":"stack_template","stack_template_id":"st-1","sensitive":true,`+
		`"created_at":"2026-11-29T12:00:00Z"}],"next_cursor":null}`, response.Body.String())
}

func TestListStackTemplateCredentials_ApproverIsForbidden(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("ann", authorization.RelationApprover)

	response := h.call("ann", http.MethodGet, tenantRoot+"/stack-templates/st-1/credentials", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

// A stack's list of every install's Environment is the per-install list's
// answer, each carrying its install: the fixture's st-1 has one sensitive
// credential, TOKEN, and the stack's own AWS_REGION is not listed.
func TestGetTemplateCredentials_OwnerGetsEveryInstallsWithoutSensitiveValues(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodGet, tenantRoot+"/stacks/stack-1/template-credentials", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"id":"cred-template","name":"TOKEN","scope":"stack_template","stack_template_id":"st-1","sensitive":true,`+
		`"created_at":"2026-11-29T12:00:00Z"}],"next_cursor":null}`, response.Body.String())
}

func TestGetTemplateCredentials_ApproverIsForbidden(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("ann", authorization.RelationApprover)

	response := h.call("ann", http.MethodGet, tenantRoot+"/stacks/stack-1/template-credentials", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

func TestListStackGrants_ApproverIsForbidden(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("ann", authorization.RelationApprover)

	response := h.call("ann", http.MethodGet, tenantRoot+"/stacks/stack-1/grants", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

func TestListPlatformGrants_AdminGetsThePlatformsGrants(t *testing.T) {
	// ada never signed in, so her sub labels her.
	h := readHarness(t)
	h.world.GrantPlatform("ada", authorization.RelationAdmin)

	response := h.call("ada", http.MethodGet, tenantRoot+"/platform/grants", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"user_sub":"ada","role":"admin","display_name":"ada","email":""}],"next_cursor":null}`, response.Body.String())
}

func TestListPlatformGrants_EditorIsForbidden(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodGet, tenantRoot+"/platform/grants", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

const patFound = `{"items":[{"sub":"pat","display_name":"Pat","email":""}],"next_cursor":null}`

func TestSearchUsers_StackOperatorFindsPeople(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("otis", authorization.RelationOperator)

	response := h.call("otis", http.MethodGet, tenantRoot+"/users/search?q=pat&stack_id=stack-1", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, patFound, response.Body.String())
}

func TestSearchUsers_StackViewerIsForbidden(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/users/search?q=pat&stack_id=stack-1", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

func TestSearchUsers_PlatformAdminFindsPeopleWithoutAStack(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("ada", authorization.RelationAdmin)

	response := h.call("ada", http.MethodGet, tenantRoot+"/users/search?q=pat", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, patFound, response.Body.String())
}

func TestSearchUsers_PlatformEditorIsForbiddenWithoutAStack(t *testing.T) {
	h := readHarness(t)
	h.world.GrantPlatform("ed", authorization.RelationEditor)

	response := h.call("ed", http.MethodGet, tenantRoot+"/users/search?q=pat", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

func TestListRuns_ViewerGetsTheTemplatesRuns(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stack-templates/st-1/runs", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[`+run7+`],"next_cursor":null}`, response.Body.String())
}

func TestGetRunByNumber_ViewerGetsTheRunWithItsExecutions(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stack-templates/st-1/runs/7", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"id":"run-7","tenant_id":"tenant-1","stack_template_id":"st-1","template_revision_id":"rev-2","operation":"apply",`+
		`"source_ref":"main","resolved_commit_sha":"abc123","status":"waiting_approval","step":"","trigger_actor":"olly","trigger_actor_display_name":"olly",`+
		`"created_at":"2026-11-29T10:00:00Z","discarded_by":"","discarded_by_display_name":"","error_summary":"","command_error":"","failed_command":"","failed_command_line":"","run_number":7,"auto_approve":false,`+
		`"plan_summary":null,"plan_changes":null,"executions":[]}`, response.Body.String())
}

// Values a change doesn't carry are null, not left out, so every change has
// the same fields.
func TestListRunChanges_ViewerGetsThePlansChanges(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/template-runs/run-7/changes", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"address":"aws_s3_bucket.logs","previous_address":"","module_address":"","mode":"managed","type":"aws_s3_bucket",`+
		`"name":"logs","provider_name":"registry.opentofu.org/hashicorp/aws","deposed":"","action":"create","create_before_destroy":false,`+
		`"action_reason":"","importing_id":"","replace_paths":null,"before":null,"after":{"bucket":"payments-logs"}}],"next_cursor":null}`,
		response.Body.String())
}

func TestListAttention_StrangerGetsAnEmptyList(t *testing.T) {
	h := readHarness(t)

	response := h.call("sam", http.MethodGet, tenantRoot+"/attention", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, response.Body.String())
}

// st-1 and st-1b install one template, whose revision is named network, on
// one stack, so each item names its install's key and says the name is shared.
func TestListAttention_ViewerGetsEachTemplatesKeyAndWhetherItsNameIsShared(t *testing.T) {
	h := readHarness(t)
	stackTemplate := h.world.Store.StackTemplates[apptest.StackTemplateID]
	stackTemplate.Key = "eu-west"
	h.world.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate
	h.world.Store.StackTemplates["st-1b"] = domain.StackTemplate{
		ID: "st-1b", TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateID: apptest.TemplateID, Key: "us-east",
		DesiredTemplateRevisionID: apptest.RevisionID, WorkspaceName: "payments_st1b", Lifecycle: domain.StackTemplateActive,
	}
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/attention", "")

	assert.Equal(t, http.StatusOK, response.Code)
	var item struct {
		StackTemplate json.RawMessage `json:"stack_template"`
	}
	page := decodePage(t, response.Body.Bytes())
	require.Len(t, page.Items, 1)
	require.NoError(t, json.Unmarshal(page.Items[0], &item))
	assert.JSONEq(t, `{"id":"st-1","key":"eu-west","workspace_name":"payments_st1","display_name":"network","shares_name":true}`, string(item.StackTemplate))
}

// The log's object-store key stays on the server; "Plan: 1 to add.\n" is
// 16 bytes.
func TestListRunLogs_ViewerGetsTheLogsWithoutWhereTheyAreKept(t *testing.T) {
	h := readHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/template-runs/run-7/logs", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[{"tenant_id":"tenant-1","run_id":"run-7","name":"plan-1","run_phase":"plan","seq":1,"command":"plan",`+
		`"command_line":"tofu plan","state":"complete","content_type":"text/plain; charset=utf-8","size_bytes":16,`+
		`"uploaded_at":"2026-11-29T12:00:00Z"}],"next_cursor":null}`, response.Body.String())
}
