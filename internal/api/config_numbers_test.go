package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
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

// replicasVariable is a number variable, so a large integer is a valid value;
// tagsVariable takes nested strings and keys.
var (
	replicasVariable = domain.TemplateVariable{Name: "replicas", TypeExpression: "number"}
	tagsVariable     = domain.TemplateVariable{Name: "tags", TypeExpression: "map(string)"}
	portsVariable    = domain.TemplateVariable{Name: "ports", TypeExpression: "list(number)"}
	limitsVariable   = domain.TemplateVariable{Name: "limits", TypeExpression: "map(number)"}
)

// configHarness is the fixture's idle template, its revision declaring
// replicas, edited by the stack's owner.
func configHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GivenRevision(apptest.RevisionID, replicasVariable, tagsVariable, portsVariable, limitsVariable)
	h.world.GrantStack("olive", authorization.RelationOwner)
	return h
}

func desiredConfig(h *harness) string {
	return string(h.world.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON)
}

// @openspec ui/variables#a-long-number
func TestUpdateConfig_StoresANumberPast2To53AsWritten(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":9007199254740993}}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `{"replicas":9007199254740993}`, desiredConfig(h))
}

// @openspec ui/variables#a-long-number
func TestUpdateConfig_ReturnsANumberPast2To53AsWritten(t *testing.T) {
	h := configHarness(t)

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

// The config is still cleaned the way decoding it always cleaned it, so what
// reaches Postgres is text it accepts: a byte that isn't UTF-8, or a lone
// surrogate, becomes U+FFFD rather than a server error from the database.
func TestUpdateConfig_StoresInvalidUTF8AsTheReplacementCharacter(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, "{\"config\":{\"tags\":{\"env\":\"pro\xffd\"}}}")

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, "{\"tags\":{\"env\":\"pro\ufffdd\"}}", desiredConfig(h))
}

func TestUpdateConfig_StoresALoneSurrogateAsTheReplacementCharacter(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"tags":{"env":"\ud800"}}}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, "{\"tags\":{\"env\":\"\ufffd\"}}", desiredConfig(h))
}

// A NUL is the one character cleaning can't make storable, since jsonb
// refuses \u0000. It is a field error on the variable that holds it, where a
// form shows it, never a server error from the database (#448).
func TestUpdateConfig_NULIsAFieldErrorOnTheVariableHoldingIt(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"tags":{"env":"pro\u0000d"}}}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"tags can't hold a NUL character","request_id":"req-1",`+
		`"errors":[{"pointer":"#/config/tags","issue":"invalid","detail":"tags can't hold a NUL character"}]}`, response.Body.String())
	assert.Equal(t, `{"size":"m"}`, desiredConfig(h))
}

// A key written twice keeps its last value at every depth, as jsonb does.
func TestUpdateConfig_StoresANestedKeyWrittenTwiceOnce(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"tags":{"env":"dev","env":"prod"}}}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `{"tags":{"env":"prod"}}`, desiredConfig(h))
}

// Numbers keep their digits but not any magnitude: past float64's range is
// refused, as it was when config decoded to float64, rather than stored or
// overflowing Postgres's numeric into a server error.
func TestUpdateConfig_NumberPastFloat64RangeIsMalformed(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":1e400}}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
	assert.Equal(t, `{"size":"m"}`, desiredConfig(h))
}

func TestUpdateConfig_NumberPastFloat64RangeInAListIsMalformed(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"ports":[443,1e400]}}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestUpdateConfig_NumberPastFloat64RangeInANestedObjectIsMalformed(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"limits":{"cpu":2,"memory":1e400}}}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

// A number too small for float64 is refused too, the mirror of too large:
// Postgres stores 1e-16383 compactly but writes it out as 16,385 characters,
// so a list of them made every read of the stack run Postgres out of memory,
// and past 1e-16383 its numeric overflows into a server error.
func TestUpdateConfig_NumberTooSmallForFloat64IsMalformed(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"ports":[1e-400]}}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
	assert.Equal(t, `{"size":"m"}`, desiredConfig(h))
}

// Zero written any way is zero, not a number too small.
func TestUpdateConfig_ZeroIsStoredAsWritten(t *testing.T) {
	for _, zero := range []string{"0", "-0.000", "-0.000e-5", "0E+308"} {
		t.Run(zero, func(t *testing.T) {
			h := configHarness(t)

			response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":`+zero+`}}`)

			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			assert.Equal(t, `{"replicas":`+zero+`}`, desiredConfig(h))
		})
	}
}

// Postgres writes 0e-16383 out as 16,385 characters too, and can't store
// 0e-16384.
func TestUpdateConfig_ZeroWithAnExponentPastFloat64RangeIsMalformed(t *testing.T) {
	for _, zero := range []string{"0e-16383", "0e-16384", "-0.0E+999999999999"} {
		t.Run(zero, func(t *testing.T) {
			h := configHarness(t)

			response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"ports":[`+zero+`]}}`)

			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.JSONEq(t, schemaMismatchBody, response.Body.String())
			assert.Equal(t, `{"size":"m"}`, desiredConfig(h))
		})
	}
}

// Decoded, a body of 1 MiB can take a hundred times its size, so a config of
// too many values is refused before that. The body here is 800 KB, and the
// server holds a few copies of it.
func TestUpdateConfig_TooManyValuesAreRefusedWithoutDecodingThem(t *testing.T) {
	h := configHarness(t)
	request := newRequest(http.MethodPut, stackTemplateConfig, `{"config":{"ports":[`+strings.Repeat("0,", 400_000)+`0]}}`)
	response := httptest.NewRecorder()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	h.server.ServeHTTP(response, request.WithContext(apptest.As("olive")))

	runtime.ReadMemStats(&after)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/validation-failed","title":"The request has invalid fields","status":422,`+
		`"detail":"config can hold at most 10000 values, counting every element of its lists and maps","request_id":"req-1",`+
		`"errors":[{"pointer":"#/config","issue":"too_long",`+
		`"detail":"config can hold at most 10000 values, counting every element of its lists and maps"}]}`, response.Body.String())
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20))
}

// The smallest float64 is still a number float64 holds.
func TestUpdateConfig_SmallestFloat64IsStoredAsWritten(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":5e-324}}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `{"replicas":5e-324}`, desiredConfig(h))
}

// A number's text is bounded: checking and comparing it costs time that
// grows with its digits, and tofu keeps about 154 of them anyway. 1000
// characters is far past any real value.
func TestUpdateConfig_NumberWrittenWithMoreThan1000CharactersIsMalformed(t *testing.T) {
	h := configHarness(t)
	long := "0." + strings.Repeat("7", 999) // 1001 characters

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":`+long+`}}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
}

func TestUpdateConfig_NumberWrittenWith1000CharactersIsStoredAsWritten(t *testing.T) {
	h := configHarness(t)
	long := "0." + strings.Repeat("7", 998) // 1000 characters

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":{"replicas":`+long+`}}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `{"replicas":`+long+`}`, desiredConfig(h))
}

// A config of a string or a number is refused at the edge like an array.
func TestUpdateConfig_ConfigThatIsAStringIsMalformed(t *testing.T) {
	h := configHarness(t)

	response := h.call("olive", http.MethodPut, stackTemplateConfig, `{"config":"replicas"}`)

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.JSONEq(t, schemaMismatchBody, response.Body.String())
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
