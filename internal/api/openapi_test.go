package api_test

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// docs/openapi.yaml is the one place that lists the endpoints and the
// permission each needs. These tests hold it to what the server does, so a
// route or a permission that changes in one and not the other fails here.

// anySession is the way in of a route any signed-in person may call.
const anySession = ""

// specOperation is one operation of the spec.
type specOperation struct {
	method, path string
	// ways are the ways in its security names, any one of which is enough:
	// anySession, or a permission as <object type>#<relation>. None means the
	// route is open without a session.
	ways []string
}

func (operation specOperation) String() string {
	return operation.method + " " + strings.TrimPrefix(operation.path, "/v1/tenants/{tenant_id}")
}

func specOperations(t *testing.T) []specOperation {
	t.Helper()
	content, err := os.ReadFile("../../docs/openapi.yaml")
	require.NoError(t, err)
	type security []map[string][]string
	var spec struct {
		Security security                        `yaml:"security"`
		Paths    map[string]map[string]yaml.Node `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(content, &spec))

	var operations []specOperation
	for path, item := range spec.Paths {
		for method, node := range item {
			if method == "parameters" {
				continue
			}
			var own struct {
				Security *security `yaml:"security"`
			}
			require.NoError(t, node.Decode(&own))
			if own.Security == nil {
				own.Security = &spec.Security
			}
			operation := specOperation{method: strings.ToUpper(method), path: path}
			for _, way := range *own.Security {
				needs, isSession := way["sessionCookie"]
				require.True(t, isSession, "%s: a way in other than the session", operation)
				require.LessOrEqual(t, len(needs), 1, "%s: two permissions at once", operation)
				operation.ways = append(operation.ways, strings.Join(needs, ""))
			}
			operations = append(operations, operation)
		}
	}
	return operations
}

// The server's mux can't list its routes, so they are read where they are
// registered.
var (
	registeredRoute       = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) ([^"]*)"(?:\+(\w+))?,`)
	registeredTenantRoute = regexp.MustCompile(`server\.handleTenantRoute\("([A-Z]+)", "([^"]+)",`)
	registeredPaths       = map[string]string{
		"workloadIdentityDiscoveryPath": workloadidentity.DefaultIssuerPath + workloadidentity.DiscoveryPath,
		"workloadIdentityJWKSPath":      workloadidentity.DefaultIssuerPath + workloadidentity.JWKSPath,
	}
)

func TestSpec_ListsExactlyTheRoutesTheServerRegisters(t *testing.T) {
	source, err := os.ReadFile("server.go")
	require.NoError(t, err)
	var registered []string
	for _, match := range registeredRoute.FindAllStringSubmatch(string(source), -1) {
		registered = append(registered, match[1]+" "+match[2]+registeredPaths[match[3]])
	}
	for _, match := range registeredTenantRoute.FindAllStringSubmatch(string(source), -1) {
		registered = append(registered, match[1]+" /v1/tenants/{tenant_id}"+match[2])
	}

	var listed []string
	for _, operation := range specOperations(t) {
		listed = append(listed, operation.method+" "+operation.path)
	}

	assert.ElementsMatch(t, registered, listed)
}

// @openspec backend/auth/sign-in-and-sessions#what-needs-no-session
func TestSpec_OnlyTheRoutesItMarksAreOpenWithoutASession(t *testing.T) {
	for _, operation := range specOperations(t) {
		t.Run(operation.String(), func(t *testing.T) {
			h := newAuthHarness(t, nil)

			response := h.send(newRequest(operation.method, inFixture(operation, anySession), ""))

			if len(operation.ways) == 0 {
				// A sign-in that fails is a 401 too, but a page.
				refused := response.Code == http.StatusUnauthorized && response.Header().Get("Content-Type") == "application/problem+json"
				assert.False(t, refused, response.Body.String())
				return
			}
			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.JSONEq(t, unauthorizedBody, response.Body.String())
		})
	}
}

// specPeople is one person for each role, and nobody, who has none.
var specPeople = []struct {
	sub   string
	grant func(*apptest.World, string)
}{
	{"nobody", func(*apptest.World, string) {}},
	{"stack-viewer", onStack(authorization.RelationViewer)},
	{"stack-operator", onStack(authorization.RelationOperator)},
	{"stack-approver", onStack(authorization.RelationApprover)},
	{"stack-owner", onStack(authorization.RelationOwner)},
	{"platform-viewer", onPlatform(authorization.RelationViewer)},
	{"platform-editor", onPlatform(authorization.RelationEditor)},
	{"platform-admin", onPlatform(authorization.RelationAdmin)},
}

func onStack(role authorization.Relation) func(*apptest.World, string) {
	return func(world *apptest.World, sub string) { world.GrantStack(sub, role) }
}

func onPlatform(role authorization.Relation) func(*apptest.World, string) {
	return func(world *apptest.World, sub string) { world.GrantPlatform(sub, role) }
}

// Everyone without the permission a route names is refused, and someone with
// it is let in. Who holds a permission is asked of the authorization model, so
// this says nothing about roles. Two permissions the same people hold, as
// can_manage_access and can_manage_credentials are today, look alike here.
// Whoever is let in succeeds, so serve checks a success of every route.
// @openspec backend/auth/visibility#a-stack-they-cant-see
// @openspec backend/auth/visibility#a-stack-they-can-see
// @openspec backend/auth/visibility#no-role
func TestSpec_ARouteLetsInExactlyWhoHoldsThePermissionItNames(t *testing.T) {
	for _, operation := range specOperations(t) {
		for _, way := range operation.ways {
			t.Run(operation.String()+" "+way, func(t *testing.T) {
				h := specHarness(t)
				if status, moved := specRunStatuses[operation.String()]; moved {
					h.world.GivenRunStatus(status)
				}
				call := func(sub string) (int, string) {
					response := h.call(sub, operation.method, inFixture(operation, way), specBodies[operation.String()])
					return response.Code, response.Body.String()
				}

				// A refusal changes nothing, so one world does for them all.
				// Only the first person let in calls: a second would find
				// what the first one did.
				var letIn string
				for _, person := range specPeople {
					if h.holds(t, person.sub, way) {
						if letIn == "" {
							letIn = person.sub
						}
						continue
					}
					code, body := call(person.sub)
					want, wantBody := http.StatusForbidden, forbiddenBody
					if strings.HasPrefix(way, "stack#") && !h.holds(t, person.sub, "stack#can_view") {
						want, wantBody = http.StatusNotFound, notFoundBody
					}
					assert.Equal(t, want, code, person.sub)
					assert.JSONEq(t, wantBody, body, person.sub)
				}
				require.NotEmpty(t, letIn, "nobody holds %s", way)
				code, body := call(letIn)
				assert.Less(t, code, http.StatusBadRequest, "%s: %s", letIn, body)
			})
		}
	}
}

// holds asks the authorization model whether sub has the permission way names.
func (h *harness) holds(t *testing.T, sub, way string) bool {
	t.Helper()
	if way == anySession {
		return true
	}
	objectType, name, named := strings.Cut(way, "#")
	require.True(t, named, "%s is not <object type>#<relation>", way)
	relation, err := authorization.NewRelation(name)
	require.NoError(t, err)
	catalog, err := authorization.CatalogOf(string(apptest.Tenant))
	require.NoError(t, err)
	object, known := map[string]authorization.Object{"stack": apptest.StackObject(t), "platform": authorization.Platform, "catalog": catalog}[objectType]
	require.True(t, known, "%s names no object openplan checks", way)
	held, err := h.world.Auth.Can(t.Context(), sub, relation, object)
	require.NoError(t, err)
	return held
}

// specHarness has something for every operation to find, and specPeople.
func specHarness(t *testing.T) *harness {
	t.Helper()
	h := readHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)), quinnsQueue())
	for _, person := range specPeople {
		h.world.SignedIn(person.sub, person.sub)
		person.grant(h.world, person.sub)
	}
	for _, connection := range []string{stackAWSConnection, templateAWSConnection} {
		require.Equal(t, http.StatusOK, h.call("stack-owner", http.MethodPut, connection, startBody).Code)
	}
	return h
}

// inFixture is operation's address in specHarness, on its way in.
func inFixture(operation specOperation, way string) string {
	path := fixtureIDs.Replace(operation.path)
	switch {
	case strings.HasSuffix(path, "/identity-provider"):
		return path + "?account_id=123456789012"
	case strings.HasSuffix(path, "/users/search") && strings.HasPrefix(way, "stack#"):
		return path + "?q=pat&stack_id=stack-1"
	case strings.HasSuffix(path, "/users/search"):
		return path + "?q=pat"
	}
	return path
}

var fixtureIDs = strings.NewReplacer(
	"/{stack_template_id}/credentials/{credential_id}", "/st-1/credentials/cred-template",
	"{credential_id}", string(apptest.CredentialID),
	"{tenant_id}", string(apptest.Tenant),
	"{stack_id}", string(apptest.StackID),
	"{stack_template_id}", "st-1",
	"{template_id}", "tpl-1",
	"{template_revision_id}", "rev-2",
	"{run_id}", string(apptest.RunID),
	"{run_number}", "7",
	"{name}", "plan-1",
	"{user_sub}", "pat",
)

// specRunStatuses are where run #7 has to be for the operations that a plan
// waiting for approval would stop.
var specRunStatuses = map[string]domain.TemplateRunStatus{
	"POST /template-runs/{run_id}/end":                          domain.TemplateRunRunning,
	"DELETE /stacks/{stack_id}":                                 domain.TemplateRunCanceled,
	"PUT /stack-templates/{stack_template_id}/config":           domain.TemplateRunCanceled,
	"POST /stack-templates/{stack_template_id}/change-revision": domain.TemplateRunCanceled,
	"POST /stack-templates/{stack_template_id}/runs":            domain.TemplateRunCanceled,
}

// specBodies are the bodies of the operations that take one.
var specBodies = map[string]string{
	"POST /templates":                                           `{"repo_owner":"acme","repo_name":"other","source_ref":"main","root_path":"."}`,
	"PATCH /templates/{template_id}":                            `{"source_ref":"v2"}`,
	"POST /stacks":                                              `{"name":"Billing"}`,
	"PATCH /stacks/{stack_id}":                                  `{"name":"Billing"}`,
	"POST /stacks/{stack_id}/templates":                         `{"template_revision_id":"rev-2","key":"second","config":{}}`,
	"POST /stacks/{stack_id}/credentials":                       `{"name":"NEW_ONE","value":"v"}`,
	"PUT /stacks/{stack_id}/aws-connection":                     startBody,
	"PUT /stacks/{stack_id}/grants/{user_sub}":                  `{"role":"viewer"}`,
	"PUT /platform/grants/{user_sub}":                           `{"role":"viewer"}`,
	"PUT /stack-templates/{stack_template_id}/config":           `{"config":{"size":"l"}}`,
	"POST /stack-templates/{stack_template_id}/change-revision": `{"target_template_revision_id":"rev-2","config":{}}`,
	"POST /stack-templates/{stack_template_id}/credentials":     `{"name":"NEW_ONE","value":"v"}`,
	"PUT /stack-templates/{stack_template_id}/aws-connection":   startBody,
	"POST /stack-templates/{stack_template_id}/runs":            startPlan,
}
