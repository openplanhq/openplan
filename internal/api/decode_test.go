package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/authorization"
)

// docs/openapi.yaml, "Request bodies": a JSON body must be exactly one JSON
// object, unknown fields are 400 malformed-body, and a body over 1 MiB is
// 413 before any of it is acted on. None of these is ever a 500.

// The documented malformed-body problems, one per detail the API gives.
const (
	schemaMismatchBody = `{"type":"https://openplan.run/problems/malformed-body","title":"The request body can't be read","status":400,` +
		`"detail":"The request body doesn't match the expected schema: a field is unknown or has the wrong type.","request_id":"req-1"}`
	notOneObjectBody = `{"type":"https://openplan.run/problems/malformed-body","title":"The request body can't be read","status":400,` +
		`"detail":"The request body must be exactly one JSON object.","request_id":"req-1"}`
	tooLargeBody = `{"type":"about:blank","title":"Request Entity Too Large","status":413,` +
		`"detail":"The request body must not exceed 1 MiB.","request_id":"req-1"}`
)

const stackCredentials = tenantRoot + "/stacks/stack-1/credentials"

// ownerHarness is a stack whose owner, olive, may create its credentials.
func ownerHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("olive", authorization.RelationOwner)
	return h
}

func TestDecode_UnknownFieldIsMalformed(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"TOKEN","value":"t0k3n","colour":"red"}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestDecode_UnknownFieldStoresNothing(t *testing.T) {
	h := ownerHarness(t)

	h.call("olive", http.MethodPost, stackCredentials, `{"name":"TOKEN","value":"t0k3n","colour":"red"}`)

	assert.Empty(t, h.world.Store.Credentials)
}

func TestDecode_WrongTypeIsMalformed(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"TOKEN","value":"t0k3n","sensitive":"yes"}`)

	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestDecode_TruncatedJSONIsMalformed(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"TOKEN",`)

	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestDecode_MissingBodyIsMalformed(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, "")

	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestDecode_ArrayIsNotOneObject(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `[{"name":"TOKEN","value":"t0k3n"}]`)

	assert.JSONEq(t, notOneObjectBody, response.Body.String())
}

func TestDecode_NullIsNotOneObject(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `null`)

	assert.JSONEq(t, notOneObjectBody, response.Body.String())
}

// A second object after the first could be a smuggled request; neither is
// acted on.
func TestDecode_SecondObjectAfterTheFirstIsNotOneObject(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"TOKEN","value":"t0k3n"}{"name":"OTHER","value":"x"}`)

	assert.JSONEq(t, notOneObjectBody, response.Body.String())
	assert.Empty(t, h.world.Store.Credentials)
}

// paddedTo pads a valid credential body with trailing spaces, which JSON
// allows, to exactly size bytes.
func paddedTo(size int) string {
	body := `{"name":"TOKEN","value":"t0k3n"}`
	return body + strings.Repeat(" ", size-len(body))
}

// 1 MiB is 1<<20 = 1048576 bytes: a body of exactly that is read in full.
func TestDecode_BodyOfExactlyOneMiBIsAccepted(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, paddedTo(1<<20))

	assert.Equal(t, http.StatusCreated, response.Code)
}

// One byte over, and the over-long part is only trailing whitespace: the
// trailing read counts toward the cap too.
func TestDecode_BodyOneByteOverOneMiBIs413(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, paddedTo(1<<20+1))

	assert.Equal(t, http.StatusRequestEntityTooLarge, response.Code)
	assert.JSONEq(t, tooLargeBody, response.Body.String())
}

func TestDecode_OversizedValueIs413AndStoresNothing(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPost, stackCredentials, `{"name":"TOKEN","value":"`+strings.Repeat("a", 1<<20)+`"}`)

	assert.JSONEq(t, tooLargeBody, response.Body.String())
	assert.Empty(t, h.world.Store.Credentials)
}

// nulBody is the malformed-body problem for a string holding a NUL.
const nulBody = `{"type":"https://openplan.run/problems/malformed-body","title":"The request body can't be read","status":400,` +
	`"detail":"A string in the request body holds a NUL character, which openplan can't store.","request_id":"req-1"}`

// Postgres text can't hold a NUL, so a string sent with one, as the escape
// \u0000, failed in the store with its encoding error, a 500. A credential's
// value is sealed before it is stored, but no run could be handed it as an
// environment variable. Each body below is otherwise one its route accepts.
// A config's values are the exception, refused under their variable (#448).
func TestDecode_NULInAStringIsMalformed(t *testing.T) {
	requests := map[string]struct{ path, body string }{
		"in a stack's name":          {tenantRoot + "/stacks", `{"name":"we\u0000b"}`},
		"in a template's source ref": {tenantRoot + "/templates", `{"repo_owner":"acme","repo_name":"infra","source_ref":"ma\u0000in","root_path":"."}`},
		"in a credential's value":    {stackCredentials, `{"name":"TOKEN","value":"t0k\u0000en"}`},
		"in an optional body":        {tenantRoot + "/template-runs/run-7/discard", `{"reason":"no\u0000"}`},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			h := waitingPlanHarness(t)
			h.world.GrantPlatform("ada", authorization.RelationAdmin)

			response := h.call("ada", http.MethodPost, request.path, request.body)

			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.JSONEq(t, nulBody, response.Body.String())
		})
	}
}

// Approving, discarding and syncing need nothing from the body, so no body
// at all is accepted; a body that is sent is still held to the schema.

// waitingPlanHarness is run #7's plan waiting for approval, which ann may
// approve.
func waitingPlanHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.world.GivenPlanWaitingApproval()
	h.world.GrantStack("ann", authorization.RelationApprover)
	return h
}

const approveRun7 = tenantRoot + "/template-runs/run-7/approve"

func TestDecodeOptional_NoBodyIsAccepted(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodPost, approveRun7, "")

	assert.Equal(t, http.StatusAccepted, response.Code)
}

func TestDecodeOptional_EmptyObjectIsAccepted(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodPost, approveRun7, `{}`)

	assert.Equal(t, http.StatusAccepted, response.Code)
}

// Approve's body has no fields at all, so a reason sent to it is unknown.
func TestDecodeOptional_SentBodyIsStillHeldToTheSchema(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodPost, approveRun7, `{"reason":"looks good"}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestDecodeOptional_SentBodyMustBeOneObject(t *testing.T) {
	h := waitingPlanHarness(t)

	response := h.call("ann", http.MethodPost, approveRun7, `[]`)

	assert.JSONEq(t, notOneObjectBody, response.Body.String())
}
