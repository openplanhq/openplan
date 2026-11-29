package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Config numbers pass through the API as written (#694). 9007199254740993 is
// 2^53+1: a float64 can't hold it and rounds it to 9007199254740992, so the
// assertions compare text. assert.JSONEq would decode both sides to float64
// and miss exactly this.

const stackTemplateConfig = tenantRoot + "/stack-templates/st-1/config"

// replicasVariable is a number variable, so a large integer is a valid value.
var replicasVariable = domain.TemplateVariable{Name: "replicas", TypeExpression: "number"}

// configHarness is the fixture's idle template, its revision declaring
// replicas, edited by the stack's owner.
func configHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GivenRevision(apptest.RevisionID, replicasVariable)
	h.world.GrantStack("olive", authorization.RelationOwner)
	return h
}

func desiredConfig(h *harness) string {
	return string(h.world.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON)
}

func TestUpdateConfig_StoresANumberPast2To53AsWritten(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":9007199254740993}}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `{"replicas":9007199254740993}`, desiredConfig(h))
}

func TestUpdateConfig_ReturnsANumberPast2To53AsWritten(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":9007199254740993}}`)

	assert.Equal(t, `{"replicas":9007199254740993}`, configOf(t, response))
}

func TestStackTemplateResponse_ReturnsAStoredNumberPast2To53AsWritten(t *testing.T) {
	h := configHarness(t)
	stackTemplate := h.world.Store.StackTemplates[apptest.StackTemplateID]
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"replicas":9007199254740993}`)
	h.world.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate

	// An edit to the same value answers with the stack template as stored.
	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":9007199254740993}}`)

	assert.Equal(t, `{"replicas":9007199254740993}`, configOf(t, response))
}

// A config of null was read as no config before #694, and still is.
func TestUpdateConfig_NullConfigIsAnsweredAsAnOmittedOne(t *testing.T) {
	omitted := configHarness(t).call("olive", http.MethodPut, stackTemplateConfig, `{}`)
	null := configHarness(t).call("olive", http.MethodPut, stackTemplateConfig, `{"config":null}`)

	assert.Equal(t, omitted.Code, null.Code)
	assert.JSONEq(t, omitted.Body.String(), null.Body.String())
}

// A config that isn't an object was a body the schema refuses before #694,
// and still is.
func TestUpdateConfig_ConfigThatIsNotAnObjectIsMalformed(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":[9007199254740993]}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
	assert.Equal(t, `{"size":"m"}`, desiredConfig(h))
}

// configOf is the raw text of the response's config member, compacted.
func configOf(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Config json.RawMessage `json:"config"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body), response.Body.String())
	return string(body.Config)
}
