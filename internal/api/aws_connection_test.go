package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

const (
	stackAWSConnection    = tenantRoot + "/stacks/stack-1/aws-connection"
	templateAWSConnection = tenantRoot + "/stack-templates/st-1/aws-connection"
	startBody             = `{"account_id":"1234-5678-9012","plan_policy_arns":["arn:aws:iam::aws:policy/ReadOnlyAccess"],"apply_policy_arns":["arn:aws:iam::aws:policy/AdministratorAccess"]}`
)

// connectHarness is the fixture stack, its owner olive, and an issuer.
func connectHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)))
	h.world.GivenStack()
	h.world.GrantStack("olive", authorization.RelationOwner)
	h.world.SignedIn("olive", "Olive Park")
	return h
}

func decoded(t *testing.T, response interface{ Bytes() []byte }) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Bytes(), &body))
	return body
}

// linkParams is what AWS's console reads from a quick-create link: the
// query inside its fragment.
func linkParams(t *testing.T, link string) url.Values {
	t.Helper()
	parsed, err := url.Parse(link)
	require.NoError(t, err)
	_, query, found := strings.Cut(parsed.EscapedFragment(), "?")
	require.True(t, found, link)
	values, err := url.ParseQuery(query)
	require.NoError(t, err)
	return values
}

func TestPutAWSConnection_StartsAWaitingConnectionWithItsLink(t *testing.T) {
	h := connectHarness(t)

	response := h.call("olive", http.MethodPut, stackAWSConnection, startBody)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	body := decoded(t, response.Body)
	// `printf %s stack-1 | sha256sum` starts 66de313f; the fixture stack is
	// "Payments".
	assert.Equal(t, "waiting", body["status"])
	assert.Equal(t, "stack", body["scope"])
	assert.Equal(t, "123456789012", body["account_id"])
	assert.Equal(t, "openplan-payments-66de313f", body["cloudformation_stack"])
	assert.Equal(t, "arn:aws:iam::123456789012:role/openplan-payments-66de313f-plan", body["plan_role_arn"])
	assert.Equal(t, "arn:aws:iam::123456789012:role/openplan-payments-66de313f-apply", body["apply_role_arn"])
	assert.Equal(t, true, body["create_identity_provider"])
	assert.Equal(t, "olive", body["started_by"])
	assert.Equal(t, "Olive Park", body["started_by_display_name"])
	assert.Nil(t, body["connected_by"])
	params := linkParams(t, body["quick_create_url"].(string))
	assert.Equal(t, "https://openplan.example.com/oidc", params.Get("param_IssuerURL"))
	assert.Equal(t, "stack:stack-1:install:*:phase:plan", params.Get("param_PlanSubject"))
	assert.Equal(t, "stack:stack-1:install:*:phase:apply", params.Get("param_ApplySubject"))
	assert.Equal(t, "123456789012", params.Get("param_ExpectedAccountId"))
}

func TestPutAWSConnection_ATemplatesLinkTrustsOnlyThatInstall(t *testing.T) {
	h := newHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)))
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodPut, templateAWSConnection, startBody)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	body := decoded(t, response.Body)
	assert.Equal(t, "stack_template", body["scope"])
	params := linkParams(t, body["quick_create_url"].(string))
	assert.Equal(t, "stack:stack-1:install:st-1:phase:plan", params.Get("param_PlanSubject"))
}

func TestPutAWSConnection_AnElevenDigitAccountIsAFieldError(t *testing.T) {
	h := connectHarness(t)

	response := h.call("olive", http.MethodPut, stackAWSConnection,
		`{"account_id":"12345678901","plan_policy_arns":["arn:aws:iam::aws:policy/ReadOnlyAccess"],"apply_policy_arns":["arn:aws:iam::aws:policy/AdministratorAccess"]}`)

	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.Contains(t, response.Body.String(), `"pointer":"#/account_id"`)
}

// Without an issuer there are no tokens for the roles to trust; that
// happens exactly when the credential key is missing.
func TestPutAWSConnection_WithoutAnIssuerIsUnavailable(t *testing.T) {
	h := ownerHarness(t)

	response := h.call("olive", http.MethodPut, stackAWSConnection, startBody)

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Empty(t, h.world.Store.AWSConnections)
}

func TestPutAWSConnection_BesideAConnectedOneIsAConflict(t *testing.T) {
	h := connectHarness(t)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPut, stackAWSConnection, startBody).Code)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPost, stackAWSConnection+"/confirm", "").Code)

	response := h.call("olive", http.MethodPut, stackAWSConnection, startBody)

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), "https://openplan.run/problems/aws-connection-exists")
}

func TestPostConfirm_WithNothingStartedIsNotFound(t *testing.T) {
	h := connectHarness(t)

	response := h.call("olive", http.MethodPost, stackAWSConnection+"/confirm", "")

	assert.Equal(t, http.StatusNotFound, response.Code)
}

func TestGetAWSConnection_AViewerSeesItConnectedWithoutALink(t *testing.T) {
	h := connectHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)
	scope := app.AWSConnectionScope{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID}
	_, err := h.world.Service.StartAWSConnection(apptest.As("olive"), app.StartAWSConnectionCommand{AWSConnectionScope: scope,
		AccountID: "123456789012", PlanPolicyARNs: []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"}, ApplyPolicyARNs: []string{"arn:aws:iam::aws:policy/AdministratorAccess"}})
	require.NoError(t, err)
	_, err = h.world.Service.ConfirmAWSConnection(apptest.As("olive"), scope)
	require.NoError(t, err)

	response := h.call("vic", http.MethodGet, stackAWSConnection, "")

	require.Equal(t, http.StatusOK, response.Code)
	body := decoded(t, response.Body)
	assert.Equal(t, "connected", body["status"])
	assert.Equal(t, "Olive Park", body["connected_by_display_name"])
	assert.NotContains(t, body, "quick_create_url", "the roles exist: there is nothing left to open in AWS")
}

func TestDeleteAWSConnection_AnApproverIsForbidden(t *testing.T) {
	h := connectHarness(t)
	h.world.GrantStack("ada", authorization.RelationApprover)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPut, stackAWSConnection, startBody).Code)

	response := h.call("ada", http.MethodDelete, stackAWSConnection, "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

func TestDeleteAWSConnection_AnOwnerDisconnects(t *testing.T) {
	h := connectHarness(t)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPut, stackAWSConnection, startBody).Code)

	response := h.call("olive", http.MethodDelete, stackAWSConnection, "")

	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Equal(t, http.StatusNotFound, h.call("olive", http.MethodGet, stackAWSConnection, "").Code)
}

// DELETE ?status=waiting cancels a start: it never deletes a connection
// someone confirmed while the page still showed it waiting.
func TestDeleteAWSConnection_WaitingOnlyLeavesAConnectedOneAlone(t *testing.T) {
	h := connectHarness(t)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPut, stackAWSConnection, startBody).Code)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPost, stackAWSConnection+"/confirm", "").Code)

	response := h.call("olive", http.MethodDelete, stackAWSConnection+"?status=waiting", "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Equal(t, http.StatusOK, h.call("olive", http.MethodGet, stackAWSConnection, "").Code)
}

func TestDeleteAWSConnection_WaitingOnlyCancelsAWaitingOne(t *testing.T) {
	h := connectHarness(t)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPut, stackAWSConnection, startBody).Code)

	response := h.call("olive", http.MethodDelete, stackAWSConnection+"?status=waiting", "")

	assert.Equal(t, http.StatusNoContent, response.Code)
}

func TestDeleteAWSConnection_AnUnknownStatusIsABadQuery(t *testing.T) {
	h := connectHarness(t)
	require.Equal(t, http.StatusOK, h.call("olive", http.MethodPut, stackAWSConnection, startBody).Code)

	response := h.call("olive", http.MethodDelete, stackAWSConnection+"?status=connected", "")

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Len(t, h.world.Store.AWSConnections, 1)
}

func TestGetIdentityProvider_SaysAnAccountWithAConfirmedConnectionIsRegistered(t *testing.T) {
	h := connectHarness(t)
	h.world.Store.IdentityProviders = []string{"tenant-1/123456789012"}

	response := h.call("olive", http.MethodGet, stackAWSConnection+"/identity-provider?account_id=1234-5678-9012", "")

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.JSONEq(t, `{"account_id":"123456789012","registered":true}`, response.Body.String())
}

func TestGetIdentityProvider_AnswersATemplatesForm(t *testing.T) {
	h := newHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)))
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodGet, templateAWSConnection+"/identity-provider?account_id=123456789012", "")

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.JSONEq(t, `{"account_id":"123456789012","registered":false}`, response.Body.String())
}

func TestGetIdentityProvider_WithoutAnAccountIsABadQuery(t *testing.T) {
	h := connectHarness(t)

	response := h.call("olive", http.MethodGet, stackAWSConnection+"/identity-provider", "")

	assert.Equal(t, http.StatusBadRequest, response.Code)
}

func TestGetIdentityProvider_AViewerIsForbidden(t *testing.T) {
	h := connectHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, stackAWSConnection+"/identity-provider?account_id=123456789012", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
}

// startTemplateConnection has olive start st-1's own connection in
// 111111111111, as the service does for the form.
func startTemplateConnection(t *testing.T, h *harness) app.AWSConnectionScope {
	t.Helper()
	scope := app.AWSConnectionScope{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID}
	_, err := h.world.Service.StartAWSConnection(apptest.As("olive"), app.StartAWSConnectionCommand{AWSConnectionScope: scope,
		AccountID: "111111111111", PlanPolicyARNs: []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"}, ApplyPolicyARNs: []string{"arn:aws:iam::aws:policy/AdministratorAccess"}})
	require.NoError(t, err)
	return scope
}

// templateConnectHarness is the fixture stack with st-1 installed, olive its
// owner, and an issuer.
func templateConnectHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)))
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("olive", authorization.RelationOwner)
	h.world.SignedIn("olive", "Olive Park")
	return h
}

const templateAWSConnections = tenantRoot + "/stacks/stack-1/template-aws-connections"

// Each item is what st-1's own read answers, so the page can show it in
// st-1's row; it says whose it is.
func TestGetTemplateAWSConnections_AViewerGetsEachInstallsAsItsOwnReadAnswersIt(t *testing.T) {
	h := templateConnectHarness(t)
	h.world.GrantStack("vic", authorization.RelationViewer)
	startTemplateConnection(t, h)
	own := decoded(t, h.call("vic", http.MethodGet, templateAWSConnection, "").Body)

	response := h.call("vic", http.MethodGet, templateAWSConnections, "")

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var list struct {
		Items      []map[string]any `json:"items"`
		NextCursor *string          `json:"next_cursor"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
	require.Len(t, list.Items, 1)
	assert.Equal(t, own, list.Items[0])
	assert.Equal(t, "st-1", list.Items[0]["stack_template_id"])
	assert.Nil(t, list.NextCursor, "a stack's installs fit one page")
}

// A waiting connection's link trusts only its install, as the one the form
// got when it started.
func TestGetTemplateAWSConnections_AWaitingOnesLinkTrustsOnlyItsInstall(t *testing.T) {
	h := templateConnectHarness(t)
	startTemplateConnection(t, h)

	response := h.call("olive", http.MethodGet, templateAWSConnections, "")

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var list struct {
		Items []struct {
			QuickCreateURL string `json:"quick_create_url"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
	require.Len(t, list.Items, 1)
	assert.Equal(t, "stack:stack-1:install:st-1:phase:plan", linkParams(t, list.Items[0].QuickCreateURL).Get("param_PlanSubject"))
}

func TestGetTemplateAWSConnections_NoneIsAnEmptyList(t *testing.T) {
	h := templateConnectHarness(t)

	response := h.call("olive", http.MethodGet, templateAWSConnections, "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, response.Body.String())
}
