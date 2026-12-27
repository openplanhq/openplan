package api_test

import (
	"bytes"
	"errors"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// docs/openapi.yaml is the one place that says what a body holds. serve holds
// every response these tests get to it, and every body the server accepted, so
// a field that changes in one and not the other fails here.

// bodySpec is the spec, ready to check bodies against.
type bodySpec struct {
	document map[string]any
	schemas  *jsonschema.Compiler
	// operations matches a request to its operation as the server does: each
	// pattern is a method and path of the spec.
	operations *http.ServeMux
}

var loadBodySpec = sync.OnceValues(func() (*bodySpec, error) {
	content, err := os.ReadFile("../../docs/openapi.yaml")
	if err != nil {
		return nil, err
	}
	var document map[string]any
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, err
	}
	components := document["components"].(map[string]any)
	closeBodies(document["paths"])
	closeBodies(components["responses"])
	for _, schema := range components["schemas"].(map[string]any) {
		closeParts(schema)
	}

	spec := &bodySpec{document: document, schemas: jsonschema.NewCompiler(), operations: http.NewServeMux()}
	spec.schemas.DefaultDraft(jsonschema.Draft2020) // OpenAPI 3.1's
	spec.schemas.AssertFormat()
	if err := spec.schemas.AddResource("openapi.json", document); err != nil {
		return nil, err
	}
	for path, item := range document["paths"].(map[string]any) {
		for method := range item.(map[string]any) {
			if method != "parameters" {
				spec.operations.Handle(strings.ToUpper(method)+" "+path, http.NotFoundHandler())
			}
		}
	}
	return spec, nil
})

// closeBodies closes the schema of every body under node, which holds no
// schemas but those.
func closeBodies(node any) {
	fields, _ := node.(map[string]any)
	for name, field := range fields {
		if name != "content" {
			closeBodies(field)
			continue
		}
		for _, media := range field.(map[string]any) {
			closeSchema(media.(map[string]any)["schema"])
		}
	}
}

// closeSchema makes a schema refuse a property it doesn't list. The spec leaves
// its responses open, since a client must accept a field a later release adds,
// but here such a field is one the spec is missing. A schema that lists none at
// all, as a template's config has, takes any value.
func closeSchema(node any) {
	schema, ok := node.(map[string]any)
	if !ok {
		return
	}
	closeParts(schema)
	for _, listing := range []string{"properties", "$ref", "allOf", "anyOf", "oneOf"} {
		if schema[listing] != nil {
			schema["unevaluatedProperties"] = false
		}
	}
}

// closeParts closes the schemas of the values inside a schema's own value. One
// it is composed of stays open, as it doesn't know the others' properties; so
// does a component, which another schema may be composed of, and which is closed
// where it is used.
func closeParts(node any) {
	schema, ok := node.(map[string]any)
	if !ok {
		return
	}
	properties, _ := schema["properties"].(map[string]any)
	for _, property := range properties {
		closeSchema(property)
	}
	closeSchema(schema["items"])
	closeSchema(schema["additionalProperties"])
	for _, composition := range []string{"allOf", "anyOf", "oneOf"} {
		members, _ := schema[composition].([]any)
		for _, member := range members {
			closeParts(member)
		}
	}
}

// assertBodiesMatchSpec holds response, and sent when the server accepted it,
// to the operation request reached.
func assertBodiesMatchSpec(t *testing.T, request *http.Request, sent []byte, response *httptest.ResponseRecorder) {
	t.Helper()
	spec, err := loadBodySpec()
	require.NoError(t, err)
	_, operation := spec.operations.Handler(request)
	if operation == "" {
		return // The spec lists every route there is: openapi_test.go.
	}
	method, path, _ := strings.Cut(operation, " ")
	at := []string{"paths", path, strings.ToLower(method)}

	if len(sent) > 0 && response.Code < http.StatusBadRequest {
		spec.assertBody(t, operation+" request", append(at, "requestBody"), request.Header, sent)
	}
	spec.assertBody(t, operation+" "+strconv.Itoa(response.Code), append(at, "responses", strconv.Itoa(response.Code)), response.Header(), response.Body.Bytes())
}

// assertBody holds body to what the spec says at a request body or a response.
func (spec *bodySpec) assertBody(t *testing.T, what string, at []string, header http.Header, body []byte) {
	t.Helper()
	documented, at := spec.find(at)
	if !assert.NotNil(t, documented, "%s isn't in docs/openapi.yaml", what) {
		return
	}
	content, _ := documented["content"].(map[string]any)
	if len(content) == 0 {
		// net/http gives a redirect a link to where it goes, for a client that
		// doesn't follow it.
		if header.Get("Location") == "" || mediaTypeOf(header) != "text/html" {
			assert.Empty(t, string(body), "%s has no body in docs/openapi.yaml", what)
		}
		return
	}
	mediaType := mediaTypeOf(header)
	if !assert.Contains(t, content, mediaType, "%s is of a type docs/openapi.yaml doesn't list", what) || !strings.HasSuffix(mediaType, "json") {
		return
	}

	schema, err := spec.schemas.Compile("openapi.json#" + pointer(append(at, "content", mediaType, "schema")))
	require.NoError(t, err)
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	require.NoError(t, err, what)
	if failure, failed := errors.AsType[*jsonschema.ValidationError](schema.Validate(value)); failed {
		assert.Fail(t, what+" isn't what docs/openapi.yaml says", "%s\n%.2000s", strings.Join(reasons(failure), "\n"), body)
	}
}

func mediaTypeOf(header http.Header) string {
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	return mediaType
}

// reasons says what is wrong with a body, a line each. One wrong value makes
// the validator call every property beside it undocumented, so those are said
// only when nothing else is wrong.
func reasons(failure *jsonschema.ValidationError) []string {
	var wrong, undocumented []string
	var collect func(*jsonschema.ValidationError)
	collect = func(failure *jsonschema.ValidationError) {
		for _, cause := range failure.Causes {
			collect(cause)
		}
		if len(failure.Causes) > 0 {
			return
		}
		at := "at /" + strings.Join(failure.InstanceLocation, "/") + ": "
		if _, refused := failure.ErrorKind.(*kind.FalseSchema); refused {
			undocumented = append(undocumented, at+"not documented")
			return
		}
		wrong = append(wrong, at+failure.BasicOutput().Error.String())
	}
	collect(failure)
	if len(wrong) > 0 {
		return wrong
	}
	return undocumented
}

// find is the object at a place in the spec, and the place it is written, which
// is elsewhere when it is a reference. It is nil when there is none.
func (spec *bodySpec) find(at []string) (map[string]any, []string) {
	object := spec.document
	for _, name := range at {
		object, _ = object[name].(map[string]any)
	}
	if reference, ok := object["$ref"].(string); ok {
		return spec.find(strings.Split(strings.TrimPrefix(reference, "#/"), "/"))
	}
	return object, at
}

// pointer is the JSON pointer to a place in the spec.
func pointer(at []string) string {
	escaped := strings.NewReplacer("~", "~0", "/", "~1")
	var path strings.Builder
	for _, name := range at {
		path.WriteString("/" + escaped.Replace(name))
	}
	return path.String()
}
