package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/connectaws"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// awsConnectionRoutes serves a stack's or a template's AWS connection
// (#846): read, start (PUT, which replaces a waiting one), confirm and
// disconnect.
type awsConnectionRoutes struct{ scopedRoutes }

type startAWSConnectionRequest struct {
	AccountID              string   `json:"account_id"`
	PlanPolicyARNs         []string `json:"plan_policy_arns"`
	ApplyPolicyARNs        []string `json:"apply_policy_arns"`
	CreateIdentityProvider *bool    `json:"create_identity_provider"`
}

type awsConnectionResponse struct {
	Scope domain.CredentialScope `json:"scope"`
	// StackTemplateID is the install a template's connection is its own, and
	// absent from a stack's: a stack's list of them says which is whose.
	StackTemplateID        domain.StackTemplateID     `json:"stack_template_id,omitempty"`
	Status                 domain.AWSConnectionStatus `json:"status"`
	AccountID              string                     `json:"account_id"`
	CloudFormationStack    string                     `json:"cloudformation_stack"`
	PlanRoleName           string                     `json:"plan_role_name"`
	ApplyRoleName          string                     `json:"apply_role_name"`
	PlanRoleARN            string                     `json:"plan_role_arn"`
	ApplyRoleARN           string                     `json:"apply_role_arn"`
	PlanPolicyARNs         []string                   `json:"plan_policy_arns"`
	ApplyPolicyARNs        []string                   `json:"apply_policy_arns"`
	CreateIdentityProvider bool                       `json:"create_identity_provider"`
	StartedBy              domain.UserID              `json:"started_by"`
	StartedByDisplayName   string                     `json:"started_by_display_name"`
	StartedAt              time.Time                  `json:"started_at"`
	ConnectedBy            *domain.UserID             `json:"connected_by"`
	ConnectedByDisplayName *string                    `json:"connected_by_display_name"`
	ConnectedAt            *time.Time                 `json:"connected_at"`
	// QuickCreateURL opens AWS's quick-create page with every value filled
	// in. Only while waiting: once connected there is nothing left to open.
	QuickCreateURL string `json:"quick_create_url,omitempty"`
}

// awsIdentityProviderResponse is whether openplan knows an account holds its
// identity provider: then a start there doesn't create one.
type awsIdentityProviderResponse struct {
	AccountID  string `json:"account_id"`
	Registered bool   `json:"registered"`
}

func (routes awsConnectionRoutes) connectionScope(request *http.Request) app.AWSConnectionScope {
	stackID, stackTemplateID := routes.owner(request)
	return app.AWSConnectionScope{
		TenantID: domain.TenantID(request.PathValue("tenant_id")), Scope: routes.scope,
		StackID: stackID, StackTemplateID: stackTemplateID,
	}
}

func (routes awsConnectionRoutes) get(response http.ResponseWriter, request *http.Request) {
	view, err := routes.server.service.GetAWSConnection(request.Context(), routes.connectionScope(request))
	routes.answer(response, view, err)
}

func (routes awsConnectionRoutes) start(response http.ResponseWriter, request *http.Request) {
	var body startAWSConnectionRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}
	// The roles would trust tokens nobody can mint: without an issuer there
	// are none, which happens exactly when the credential key is missing.
	if routes.server.identity == nil {
		writeAppError(response, app.ErrCredentialEncryptionUnavailable)
		return
	}
	view, err := routes.server.service.StartAWSConnection(request.Context(), app.StartAWSConnectionCommand{
		AWSConnectionScope: routes.connectionScope(request), AccountID: body.AccountID,
		PlanPolicyARNs: body.PlanPolicyARNs, ApplyPolicyARNs: body.ApplyPolicyARNs, CreateIdentityProvider: body.CreateIdentityProvider,
	})
	routes.answer(response, view, err)
}

func (routes awsConnectionRoutes) confirm(response http.ResponseWriter, request *http.Request) {
	view, err := routes.server.service.ConfirmAWSConnection(request.Context(), routes.connectionScope(request))
	routes.answer(response, view, err)
}

// identityProvider answers a Connect AWS form that has an account typed in:
// whether a start there would register openplan's identity provider.
// handleListStackTemplateAWSConnections answers a stack's Cloud credentials
// page with every install's own connection in one list, so the page asks
// once rather than once an install (#854). Each is the answer the install's
// own read gives, carrying its install's id. It is one page: a stack has
// only so many installs.
func (server *Server) handleListStackTemplateAWSConnections(response http.ResponseWriter, request *http.Request) {
	views, err := server.service.ListStackTemplateAWSConnections(request.Context(),
		domain.TenantID(request.PathValue("tenant_id")), domain.StackID(request.PathValue("stack_id")))
	if err != nil {
		writeAppError(response, err)
		return
	}
	items := mapItems(views, func(view app.AWSConnectionView) awsConnectionResponse {
		return newAWSConnectionResponse(server.identity, domain.CredentialScopeStackTemplate, view)
	})
	writeJSON(response, http.StatusOK, newListResponse(items, ""))
}

func (routes awsConnectionRoutes) identityProvider(response http.ResponseWriter, request *http.Request) {
	account, registered, err := routes.server.service.AWSIdentityProviderRegistered(request.Context(), routes.connectionScope(request), request.URL.Query().Get("account_id"))
	if err != nil {
		writeAppError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, awsIdentityProviderResponse{AccountID: account, Registered: registered})
}

// disconnect removes the connection. With status=waiting it only cancels a
// start, which is what a page showing "waiting" means by Cancel: someone
// may have confirmed it since, and that one is refused, not removed.
func (routes awsConnectionRoutes) disconnect(response http.ResponseWriter, request *http.Request) {
	scope := routes.connectionScope(request)
	var err error
	switch status := request.URL.Query().Get("status"); status {
	case "":
		err = routes.server.service.DisconnectAWS(request.Context(), scope)
	case string(domain.AWSConnectionWaiting):
		err = routes.server.service.CancelAWSConnection(request.Context(), scope)
	default:
		err = fmt.Errorf("%w: status may only be waiting", app.ErrInvalidQuery)
	}
	if err != nil {
		writeAppError(response, err)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

func (routes awsConnectionRoutes) answer(response http.ResponseWriter, view app.AWSConnectionView, err error) {
	if err != nil {
		writeAppError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, newAWSConnectionResponse(routes.server.identity, routes.scope, view))
}

func newAWSConnectionResponse(identity *workloadidentity.Issuer, scope domain.CredentialScope, view app.AWSConnectionView) awsConnectionResponse {
	connection := view.Connection
	answer := awsConnectionResponse{
		Scope: scope, StackTemplateID: connection.StackTemplateID,
		Status: connection.Status, AccountID: connection.AccountID, CloudFormationStack: connection.CloudFormationStack,
		PlanRoleName: connection.PlanRoleName, ApplyRoleName: connection.ApplyRoleName,
		PlanRoleARN: connection.PlanRoleARN(), ApplyRoleARN: connection.ApplyRoleARN(),
		PlanPolicyARNs: connection.PlanPolicyARNs, ApplyPolicyARNs: connection.ApplyPolicyARNs,
		CreateIdentityProvider: connection.CreateIdentityProvider,
		StartedBy:              connection.StartedBy, StartedByDisplayName: view.StartedByName, StartedAt: connection.StartedAt,
	}
	if connection.Status == domain.AWSConnectionConnected {
		answer.ConnectedBy, answer.ConnectedByDisplayName, answer.ConnectedAt = &connection.ConnectedBy, &view.ConnectedByName, &connection.ConnectedAt
	}
	if connection.Status == domain.AWSConnectionWaiting && identity != nil {
		answer.QuickCreateURL = connectaws.QuickCreateURL(connectaws.LinkInput{
			IssuerURL: identity.URL(), Audience: workloadidentity.DefaultAWSAudience,
			// A stack connection's install is "*": every template in it.
			PlanSubject:  workloadidentity.SubjectPattern(view.StackID, connection.StackTemplateID, domain.RunPhasePlan),
			ApplySubject: workloadidentity.SubjectPattern(view.StackID, connection.StackTemplateID, domain.RunPhaseApply),
			AccountID:    connection.AccountID, CloudFormationStack: connection.CloudFormationStack,
			PlanRoleName: connection.PlanRoleName, ApplyRoleName: connection.ApplyRoleName,
			PlanPolicyARNs: connection.PlanPolicyARNs, ApplyPolicyARNs: connection.ApplyPolicyARNs,
			CreateIdentityProvider: connection.CreateIdentityProvider,
		})
	}
	return answer
}
