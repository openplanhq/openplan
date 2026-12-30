package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

// An internal test: writeAppError is the unit. Most sentinels can only be
// produced over HTTP by driving the service into a state the in-memory fakes
// don't model (a Temporal outage, a missing encryption key), and the mapping
// from an error to its problem document is the contract under test.

// renderAppError is what a client receives for err, with the request id a
// handler's response already carries.
func renderAppError(err error) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	response.Header().Set(RequestIDHeader, "req-1")
	writeAppError(response, err)
	return response
}

// problemOf is the status and type a client branches on, from docs/openapi.yaml
// ("type is the contract: branch on it").
type problemOf struct {
	status      int
	problemType string
}

// documentedProblems is every app sentinel's problem as docs/openapi.yaml
// documents it, written out by hand rather than read from problemTypes.
var documentedProblems = map[error]problemOf{
	app.ErrUnauthenticated:                    {http.StatusUnauthorized, "about:blank"},
	app.ErrForbidden:                          {http.StatusForbidden, "about:blank"},
	app.ErrNotFound:                           {http.StatusNotFound, "about:blank"},
	app.ErrInvalidCommand:                     {http.StatusBadRequest, "about:blank"},
	app.ErrInvalidQuery:                       {http.StatusBadRequest, "https://openplan.run/problems/invalid-query"},
	app.ErrTemplateRunInFlight:                {http.StatusConflict, "https://openplan.run/problems/run-in-flight"},
	app.ErrStackTemplatePlanStale:             {http.StatusConflict, "https://openplan.run/problems/plan-stale"},
	app.ErrRunNotApprovable:                   {http.StatusConflict, "https://openplan.run/problems/run-not-approvable"},
	app.ErrRunNotDiscardable:                  {http.StatusConflict, "https://openplan.run/problems/run-not-discardable"},
	app.ErrRunNotEndable:                      {http.StatusConflict, "https://openplan.run/problems/run-not-endable"},
	app.ErrRunWorkflowRunning:                 {http.StatusConflict, "https://openplan.run/problems/run-workflow-running"},
	app.ErrWorkflowsUnavailable:               {http.StatusServiceUnavailable, "https://openplan.run/problems/workflows-unavailable"},
	app.ErrStackTemplateNotRunnable:           {http.StatusConflict, "https://openplan.run/problems/stack-template-not-runnable"},
	app.ErrStackTemplateNotEditable:           {http.StatusConflict, "https://openplan.run/problems/stack-template-not-editable"},
	app.ErrStackTemplateRevisionNotChangeable: {http.StatusConflict, "https://openplan.run/problems/stack-template-revision-not-changeable"},
	app.ErrRevisionNotInstallable:             {http.StatusConflict, "https://openplan.run/problems/revision-not-installable"},
	app.ErrTemplateInUse:                      {http.StatusConflict, "https://openplan.run/problems/template-in-use"},
	app.ErrStackInUse:                         {http.StatusConflict, "https://openplan.run/problems/stack-in-use"},
	app.ErrDuplicateStackSlug:                 {http.StatusConflict, "https://openplan.run/problems/duplicate-slug"},
	app.ErrDuplicateStackTemplateKey:          {http.StatusConflict, "https://openplan.run/problems/duplicate-stack-template-key"},
	app.ErrDuplicateCredentialName:            {http.StatusConflict, "https://openplan.run/problems/duplicate-credential-name"},
	app.ErrLastOwner:                          {http.StatusConflict, "https://openplan.run/problems/last-owner"},
	app.ErrLastAdmin:                          {http.StatusConflict, "https://openplan.run/problems/last-admin"},
	app.ErrAWSConnectionExists:                {http.StatusConflict, "https://openplan.run/problems/aws-connection-exists"},
	app.ErrTemplateRunLogLive:                 {http.StatusConflict, "https://openplan.run/problems/log-live"},
	app.ErrTemplateRunLogLost:                 {http.StatusNotFound, "https://openplan.run/problems/log-lost"},
	app.ErrStackTemplateConfigInvalid:         {http.StatusUnprocessableEntity, "https://openplan.run/problems/validation-failed"},
	app.ErrCredentialNameInvalid:              {http.StatusUnprocessableEntity, "https://openplan.run/problems/validation-failed"},
	app.ErrUserNotProvisioned:                 {http.StatusUnprocessableEntity, "https://openplan.run/problems/validation-failed"},
	app.ErrCredentialEncryptionUnavailable:    {http.StatusServiceUnavailable, "https://openplan.run/problems/credential-encryption-unavailable"},
}

// A sentinel missing from the table above would reach a client as an
// unexplained 500, so a new one must be given its documented problem here.
func TestDocumentedProblems_CoverEveryAppSentinel(t *testing.T) {
	documented := slices.Collect(maps.Keys(documentedProblems))

	assert.ElementsMatch(t, app.Sentinels(), documented)
}

// answeredProblem is the status a response was sent with and the type its
// body names.
func answeredProblem(t *testing.T, err error) problemOf {
	t.Helper()
	response := renderAppError(err)
	var got problemDocument
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &got))
	return problemOf{response.Code, got.Type}
}

func TestWriteAppError_EachSentinelAnswersItsDocumentedStatusAndType(t *testing.T) {
	for sentinel, want := range documentedProblems {
		t.Run(sentinel.Error(), func(t *testing.T) {
			got := answeredProblem(t, sentinel)

			assert.Equal(t, want, got)
		})
	}
}

// The body repeats the status it was sent with (RFC 9457).
func TestWriteAppError_BodyStatusRepeatsTheResponseStatus(t *testing.T) {
	response := renderAppError(app.ErrLastOwner)

	var got problemDocument
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &got))
	assert.Equal(t, http.StatusConflict, got.Status)
}

func TestWriteAppError_IsServedAsProblemJSON(t *testing.T) {
	response := renderAppError(app.ErrLastOwner)

	assert.Equal(t, "application/problem+json", response.Header().Get("Content-Type"))
}

// The specific sentinels come before ErrInvalidCommand, which they may be
// joined with; a broad match first would turn every conflict into a 400.
func TestWriteAppError_SpecificSentinelWinsOverInvalidCommandItIsJoinedWith(t *testing.T) {
	response := renderAppError(errors.Join(app.ErrInvalidCommand, app.ErrStackTemplateNotRunnable))

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/stack-template-not-runnable","title":"The template can't run","status":409,`+
		`"detail":"The template is being torn down, or has no revision to run. One whose destroy failed can only be destroyed again.","request_id":"req-1"}`, response.Body.String())
}

// @openspec backend/stacks/deleting#what-is-in-the-way
func TestWriteAppError_StackInUseSaysWhatToDoAboutEachInstallInTheWay(t *testing.T) {
	response := renderAppError(&app.StackInUseError{Blockers: []domain.StackBlocker{
		{StackTemplateID: "st-1", Key: "vpc", Reason: domain.StackBlockedByInfrastructure},
		{StackTemplateID: "st-2", Key: "eks", Reason: domain.StackBlockedByFailedDestroy},
		{StackTemplateID: "st-3", Key: "db", Reason: domain.StackBlockedByRun, RunNumber: 4, RunStatus: domain.TemplateRunWaitingApproval},
		{StackTemplateID: "st-4", Key: "dns", Reason: domain.StackBlockedByRun, RunNumber: 2, RunStatus: domain.TemplateRunRunning},
	}})

	assert.JSONEq(t, `{"type":"https://openplan.run/problems/stack-in-use","title":"The stack is in use","status":409,"request_id":"req-1",`+
		`"detail":"Still in the way: vpc (destroy it), eks (its destroy failed: destroy it again), `+
		`db (run #4 is waiting for approval: approve or discard it), dns (run #2 hasn't finished: wait for it, or end it if its workflow is gone).",`+
		`"blockers":[{"stack_template_id":"st-1","key":"vpc","reason":"not_destroyed"},`+
		`{"stack_template_id":"st-2","key":"eks","reason":"destroy_failed"},`+
		`{"stack_template_id":"st-3","key":"db","reason":"run_unfinished","run_number":4,"run_status":"waiting_approval"},`+
		`{"stack_template_id":"st-4","key":"dns","reason":"run_unfinished","run_number":2,"run_status":"running"}]}`, response.Body.String())
}

// detail never comes from err.Error(): the chain names call sites and ids.
func TestWriteAppError_WrappedSentinelDoesNotLeakTheErrorChain(t *testing.T) {
	response := renderAppError(fmt.Errorf("postgres: get stack stk-hidden for tenant-9: %w", app.ErrNotFound))

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, `{"type":"about:blank","title":"Not Found","status":404,`+
		`"detail":"The resource doesn't exist, or you can't see it.","request_id":"req-1"}`, response.Body.String())
}

// internalErrorBody is the documented 500: it says nothing about the cause.
const internalErrorBody = `{"type":"about:blank","title":"Internal Server Error","status":500,` +
	`"detail":"Something went wrong on the server. Quote the request ID when you report it.","request_id":"req-1"}`

func TestWriteAppError_UnmappedErrorIsAGeneric500(t *testing.T) {
	response := renderAppError(errors.New("pq: password authentication failed for user openplan"))

	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.JSONEq(t, internalErrorBody, response.Body.String())
}

// nameRequired is a field error the app returns for a create without a name.
func nameRequired() error {
	return &app.FieldError{Path: []string{"name"}, Issue: app.IssueRequired, Message: "name is required", Err: app.ErrInvalidCommand}
}

// A field error beside a cause that is neither a field error nor a sentinel,
// such as a database failure, is the server's failure: a 422 would blame the
// request, and its body must not carry the unknown cause's text.
func TestWriteAppError_FieldErrorBesideAnUnknownCauseIs500WithoutItsText(t *testing.T) {
	response := renderAppError(errors.Join(nameRequired(), errors.New("pq: password authentication failed for user openplan")))

	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.JSONEq(t, internalErrorBody, response.Body.String())
}

func TestWriteAppError_FieldErrorBesideAWrappedUnknownCauseIs500WithoutItsText(t *testing.T) {
	cause := fmt.Errorf("insert stack: %w", errors.New("pq: duplicate key value violates unique constraint stacks_secret_idx"))

	response := renderAppError(errors.Join(nameRequired(), cause))

	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.JSONEq(t, internalErrorBody, response.Body.String())
}

// Wrapping with %w and joining with known sentinels are looked through, so a
// request that only breaks rules still gets its 422.
func TestWriteAppError_WrappedFieldErrorBesideAKnownSentinelIsA422(t *testing.T) {
	err := errors.Join(fmt.Errorf("create stack: %w", nameRequired()), fmt.Errorf("validate: %w", app.ErrInvalidCommand))

	response := renderAppError(err)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"name is required","request_id":"req-1",`+
		`"errors":[{"pointer":"#/name","issue":"required","detail":"name is required"}]}`, response.Body.String())
}

func TestWriteAppError_ValidationFailureCarriesEveryFieldError(t *testing.T) {
	err := errors.Join(
		&app.FieldError{Path: []string{"config", "region"}, Issue: app.IssueRequired, Message: "region is required", Err: app.ErrStackTemplateConfigInvalid},
		&app.FieldError{Path: []string{"config", "size"}, Issue: app.IssueUnknown, Message: "size is not a variable of this template", Err: app.ErrStackTemplateConfigInvalid},
	)

	response := renderAppError(err)

	// The documented ValidationFailed example, with this request's id.
	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"2 fields need attention.","request_id":"req-1","errors":[`+
		`{"pointer":"#/config/region","issue":"required","detail":"region is required"},`+
		`{"pointer":"#/config/size","issue":"unknown","detail":"size is not a variable of this template"}]}`, response.Body.String())
}

// A variable name is the caller's and can hold "/" or "~"; the pointer must
// still name that one variable (RFC 6901 escapes, then fragment encoding).
func TestWriteAppError_PointerEscapesTheFieldName(t *testing.T) {
	err := &app.FieldError{Path: []string{"config", "a/b~c d"}, Issue: app.IssueUnknown, Message: "a/b~c d is not a variable of this template", Err: app.ErrStackTemplateConfigInvalid}

	response := renderAppError(err)

	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"a/b~c d is not a variable of this template","request_id":"req-1",`+
		`"errors":[{"pointer":"#/config/a~1b~0c%20d","issue":"unknown","detail":"a/b~c d is not a variable of this template"}]}`, response.Body.String())
}

// A clash with existing data stays its 409, pointing at the field the app
// blames: a slug derived from the name points at the name.
func TestWriteAppError_DuplicateFieldErrorIsA409OnTheBlamedField(t *testing.T) {
	err := &app.FieldError{Path: []string{"name"}, Issue: app.IssueDuplicate, Message: "name gives the slug payments, which another stack uses", Err: app.ErrDuplicateStackSlug}

	response := renderAppError(err)

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/duplicate-slug","title":"The slug is taken","status":409,`+
		`"detail":"name gives the slug payments, which another stack uses","request_id":"req-1",`+
		`"errors":[{"pointer":"#/name","issue":"duplicate","detail":"name gives the slug payments, which another stack uses"}]}`, response.Body.String())
}

func TestWriteAppError_BareDuplicateSentinelPointsAtItsOwnField(t *testing.T) {
	response := renderAppError(app.ErrDuplicateStackSlug)

	assert.JSONEq(t, `{"type":"https://openplan.run/problems/duplicate-slug","title":"The slug is taken","status":409,`+
		`"detail":"Another stack already uses this slug.","request_id":"req-1",`+
		`"errors":[{"pointer":"#/slug","issue":"duplicate","detail":"Another stack already uses this slug."}]}`, response.Body.String())
}

// A query that can't be read must be rewritten before its rules mean
// anything, so it is the 400 even beside a rule it breaks.
func TestWriteAppError_UnreadableParameterBesideABrokenRuleIsA400(t *testing.T) {
	err := errors.Join(
		&app.FieldError{Parameter: "cursor", Issue: app.IssueInvalidFormat, Message: "cursor isn't one this list gave out; start again from the first page", Err: app.ErrInvalidQuery},
		&app.FieldError{Parameter: "limit", Issue: app.IssueOutOfRange, Message: "limit must be between 1 and 100", Err: app.ErrInvalidCommand},
	)

	response := renderAppError(err)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/invalid-query","title":"The query string can't be read","status":400,`+
		`"detail":"A query parameter can't be read.","request_id":"req-1","errors":[`+
		`{"parameter":"cursor","issue":"invalid_format","detail":"cursor isn't one this list gave out; start again from the first page"},`+
		`{"parameter":"limit","issue":"out_of_range","detail":"limit must be between 1 and 100"}]}`, response.Body.String())
}

// The detail names the run in the way, worded from its status; the spec's
// own example is "Run #4 is still planning. Wait for it to finish or discard it."
// runInFlightDetails is the detail for run #4 in the way, by its status.
var runInFlightDetails = []struct {
	status domain.TemplateRunStatus
	detail string
}{
	{domain.TemplateRunQueued, "Run #4 is queued. Wait for it to finish or discard it."},
	{domain.TemplateRunRunning, "Run #4 is still running. Wait for it to finish or discard it."},
	{domain.TemplateRunWaitingApproval, "Run #4 has a plan waiting for approval. Approve or discard it first."},
	{domain.TemplateRunApproved, "Run #4 is applying. Wait for it to finish."},
	// A finished run is in nobody's way; the type's own sentence stands.
	{domain.TemplateRunCompleted, "Another run on this template is still in progress. Wait for it to finish or discard it."},
}

// @openspec backend/runs/approving#a-change-during-a-run
// @openspec ui/change-revision#a-run-in-the-way
func TestWriteAppError_RunInFlightDetailNamesTheRunAndWhatToDo(t *testing.T) {
	for _, tc := range runInFlightDetails {
		t.Run(string(tc.status), func(t *testing.T) {
			response := renderAppError(fmt.Errorf("start run: %w", &app.RunInFlightError{RunNumber: 4, Status: tc.status}))

			assert.JSONEq(t, `{"type":"https://openplan.run/problems/run-in-flight","title":"Another run is in progress","status":409,`+
				`"detail":"`+tc.detail+`","request_id":"req-1"}`, response.Body.String())
		})
	}
}

func TestWriteAppError_PlanStaleDetailNamesTheRun(t *testing.T) {
	response := renderAppError(&app.PlanStaleError{RunNumber: 7, PlanState: domain.PlanState("stale")})

	assert.JSONEq(t, `{"type":"https://openplan.run/problems/plan-stale","title":"The plan is out of date","status":409,`+
		`"detail":"Run #7's plan no longer matches the template's configuration or revision. Plan again, then apply.","request_id":"req-1"}`,
		response.Body.String())
}

func TestWriteAppError_WorkflowRunningDetailNamesTheRun(t *testing.T) {
	response := renderAppError(&app.RunWorkflowRunningError{RunNumber: 7})

	assert.JSONEq(t, `{"type":"https://openplan.run/problems/run-workflow-running","title":"The run's workflow is still running","status":409,`+
		`"detail":"Run #7's workflow is still running in Temporal, so it will finish the run itself. Wait for it, or terminate the workflow in Temporal first.","request_id":"req-1"}`,
		response.Body.String())
}
