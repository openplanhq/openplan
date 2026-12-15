package app

// Connect AWS (#846): a stack's, or one template's, sign-in to AWS through two
// roles that a CloudFormation stack in the person's account creates. openplan
// never calls AWS, so a connection is started here (waiting), created in AWS
// by whoever holds the IAM rights, then confirmed here.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/connectaws"
	"github.com/vishu42/openplan/internal/domain"
)

// AWSConnectionIDGenerator creates AWS connection identifiers.
type AWSConnectionIDGenerator interface {
	NewAWSConnectionID() domain.AWSConnectionID
}

// AWSConnectionScope names a connection: a stack's (every template in it) or
// one template's alone. Exactly one of StackID and StackTemplateID is set,
// as Scope says.
type AWSConnectionScope struct {
	TenantID        domain.TenantID
	Scope           domain.CredentialScope
	StackID         domain.StackID
	StackTemplateID domain.StackTemplateID
}

// owner is the scope's own id, as the store keys connections.
func (scope AWSConnectionScope) owner() string {
	if scope.Scope == domain.CredentialScopeStackTemplate {
		return string(scope.StackTemplateID)
	}
	return string(scope.StackID)
}

// StartAWSConnectionCommand asks for a connection in an account, with the
// managed policies each role gets. CreateIdentityProvider nil means openplan
// decides: create it unless openplan knows the account already holds it.
type StartAWSConnectionCommand struct {
	AWSConnectionScope
	AccountID              string
	PlanPolicyARNs         []string
	ApplyPolicyARNs        []string
	CreateIdentityProvider *bool
}

// AWSConnectionView is a connection as people see it: who started and
// confirmed it, by name, and the stack whose id its link's subjects carry
// (a template connection's record names only the template).
type AWSConnectionView struct {
	Connection      domain.AWSConnection
	StackID         domain.StackID
	StartedByName   string
	ConnectedByName string
}

// maxPoliciesPerRole is IAM's default quota of managed policies on one role.
const maxPoliciesPerRole = 10

// StartAWSConnection starts a waiting connection, or replaces the scope's
// waiting one. The AWS names are taken from the stack's name now and kept,
// so a rename doesn't move them away from the stack being created in AWS.
func (service *Service) StartAWSConnection(ctx context.Context, command StartAWSConnectionCommand) (AWSConnectionView, error) {
	attempt := writeAttempt{Operation: domain.AuditOperationStartAWSConnection, TenantID: command.TenantID}
	principal, stack, err := service.guardAWSConnectionWrite(ctx, attempt, command.AWSConnectionScope)
	if err != nil {
		return AWSConnectionView{}, err
	}
	account, err := validateStartAWSConnection(command)
	if err != nil {
		return AWSConnectionView{}, err
	}
	createProvider := command.CreateIdentityProvider
	if createProvider == nil {
		has, err := service.AWSConnections.AWSAccountHasIdentityProvider(ctx, command.TenantID, account)
		if err != nil {
			return AWSConnectionView{}, err
		}
		create := !has
		createProvider = &create
	}
	cloudFormationStack, planRole, applyRole := connectaws.Names(stack.Name, domain.ID(command.owner()))
	connection := domain.AWSConnection{
		ID: service.AWSConnectionIDs.NewAWSConnectionID(), TenantID: command.TenantID,
		AccountID: account, CloudFormationStack: cloudFormationStack, PlanRoleName: planRole, ApplyRoleName: applyRole,
		PlanPolicyARNs: command.PlanPolicyARNs, ApplyPolicyARNs: command.ApplyPolicyARNs, CreateIdentityProvider: *createProvider,
		Status: domain.AWSConnectionWaiting, StartedBy: domain.UserID(principal.Subject), StartedAt: service.Clock.Now(),
	}
	// Exactly one owner, as the store requires.
	if command.Scope == domain.CredentialScopeStackTemplate {
		connection.StackTemplateID = command.StackTemplateID
	} else {
		connection.StackID = command.StackID
	}
	stored, err := service.AWSConnections.PutWaitingAWSConnection(ctx, connection)
	if err != nil {
		return AWSConnectionView{}, err
	}
	return service.awsConnectionView(ctx, stored, stack.ID)
}

// ConfirmAWSConnection records that the scope's roles were created in AWS,
// by the caller, now: from then on its runs sign in with them. openplan
// can't check this (#842 is that check).
func (service *Service) ConfirmAWSConnection(ctx context.Context, scope AWSConnectionScope) (AWSConnectionView, error) {
	attempt := writeAttempt{Operation: domain.AuditOperationConfirmAWSConnection, TenantID: scope.TenantID, TargetID: scope.owner()}
	principal, stack, err := service.guardAWSConnectionWrite(ctx, attempt, scope)
	if err != nil {
		return AWSConnectionView{}, err
	}
	confirmed, err := service.AWSConnections.ConfirmAWSConnection(ctx, scope.TenantID, scope.Scope, scope.owner(), domain.UserID(principal.Subject), service.Clock.Now())
	if err != nil {
		return AWSConnectionView{}, err
	}
	return service.awsConnectionView(ctx, confirmed, stack.ID)
}

// DisconnectAWS removes the scope's connection, waiting or connected, so its
// runs stop signing in with its roles. What it made in AWS stays there.
func (service *Service) DisconnectAWS(ctx context.Context, scope AWSConnectionScope) error {
	attempt := writeAttempt{Operation: domain.AuditOperationDisconnectAWS, TenantID: scope.TenantID, TargetID: scope.owner()}
	if _, _, err := service.guardAWSConnectionWrite(ctx, attempt, scope); err != nil {
		return err
	}
	return service.AWSConnections.DeleteAWSConnection(ctx, scope.TenantID, scope.Scope, scope.owner())
}

// CancelAWSConnection drops the scope's start while it is still waiting, for
// a page that showed it waiting. Someone may have confirmed it since; then
// it is connected, runs sign in with it, and it is refused with
// ErrAWSConnectionExists rather than disconnected unasked.
func (service *Service) CancelAWSConnection(ctx context.Context, scope AWSConnectionScope) error {
	attempt := writeAttempt{Operation: domain.AuditOperationDisconnectAWS, TenantID: scope.TenantID, TargetID: scope.owner()}
	if _, _, err := service.guardAWSConnectionWrite(ctx, attempt, scope); err != nil {
		return err
	}
	return service.AWSConnections.DeleteWaitingAWSConnection(ctx, scope.TenantID, scope.Scope, scope.owner())
}

// GetAWSConnection reads the scope's connection for anyone who can see its
// stack: account ids and role names are no secret, and the page shows them.
func (service *Service) GetAWSConnection(ctx context.Context, scope AWSConnectionScope) (AWSConnectionView, error) {
	if _, err := requirePrincipal(ctx); err != nil {
		return AWSConnectionView{}, err
	}
	stackID := scope.StackID
	switch scope.Scope {
	case domain.CredentialScopeStack:
		if _, err := service.authorizeTenantStack(ctx, scope.TenantID, scope.StackID, authorization.RelationCanView); err != nil {
			return AWSConnectionView{}, err
		}
	case domain.CredentialScopeStackTemplate:
		stackTemplate, err := service.authorizeStackTemplate(ctx, scope.TenantID, scope.StackTemplateID, authorization.RelationCanView)
		if err != nil {
			return AWSConnectionView{}, err
		}
		stackID = stackTemplate.StackID
	default:
		return AWSConnectionView{}, fmt.Errorf("%w: connection scope is invalid", ErrInvalidCommand)
	}
	connection, err := service.AWSConnections.GetAWSConnection(ctx, scope.TenantID, scope.Scope, scope.owner())
	if err != nil {
		return AWSConnectionView{}, err
	}
	return service.awsConnectionView(ctx, connection, stackID)
}

// ListStackTemplateAWSConnections reads the connections of the stack's
// installs that connect on their own, waiting or connected, for anyone who
// can see the stack, as GetAWSConnection reads one install's: a stack's page
// shows them all at once, so it asks once rather than once an install (#854).
// An install with none is missing from the list.
func (service *Service) ListStackTemplateAWSConnections(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]AWSConnectionView, error) {
	if _, err := service.authorizeTenantStack(ctx, tenantID, stackID, authorization.RelationCanView); err != nil {
		return nil, err
	}
	connections, err := service.AWSConnections.ListStackTemplateAWSConnections(ctx, tenantID, stackID)
	if err != nil {
		return nil, err
	}
	return service.awsConnectionViews(ctx, connections, stackID)
}

// AWSIdentityProviderRegistered says whether openplan knows accountID holds
// its identity provider, so a Connect AWS form can show what a start there
// would create before it starts. It returns the account as AWS writes it.
// Only who may start a connection in the scope may ask: a start's link
// already says as much, as create_identity_provider.
func (service *Service) AWSIdentityProviderRegistered(ctx context.Context, scope AWSConnectionScope, accountID string) (string, bool, error) {
	switch scope.Scope {
	case domain.CredentialScopeStack:
		if _, err := service.authorizeTenantStack(ctx, scope.TenantID, scope.StackID, authorization.RelationCanManageCredentials); err != nil {
			return "", false, err
		}
	case domain.CredentialScopeStackTemplate:
		if _, err := service.authorizeStackTemplate(ctx, scope.TenantID, scope.StackTemplateID, authorization.RelationCanManageCredentials); err != nil {
			return "", false, err
		}
	default:
		return "", false, fmt.Errorf("%w: connection scope is invalid", ErrInvalidCommand)
	}
	account, err := domain.NormalizeAWSAccountID(accountID)
	switch {
	case strings.TrimSpace(accountID) == "":
		return "", false, parameterError(ErrInvalidQuery, IssueRequired, "account_id is required", "account_id")
	case err != nil:
		return "", false, parameterError(ErrInvalidQuery, IssueInvalidFormat, "account_id must be 12 digits", "account_id")
	}
	registered, err := service.AWSConnections.AWSAccountHasIdentityProvider(ctx, scope.TenantID, account)
	if err != nil {
		return "", false, err
	}
	return account, registered, nil
}

// guardAWSConnectionWrite lets through whoever manages the scope's stack's
// credentials, and returns the stack whose name the AWS names carry. A
// template scope is authorized on its stack, as its credentials are.
func (service *Service) guardAWSConnectionWrite(ctx context.Context, attempt writeAttempt, scope AWSConnectionScope) (authentication.Principal, domain.Stack, error) {
	switch scope.Scope {
	case domain.CredentialScopeStack:
		return service.guardStackWrite(ctx, attempt, scope.StackID, authorization.RelationCanManageCredentials)
	case domain.CredentialScopeStackTemplate:
		attempt.TargetID = string(scope.StackTemplateID)
		principal, stackTemplate, err := service.guardStackTemplateWrite(ctx, attempt, scope.StackTemplateID, authorization.RelationCanManageCredentials)
		if err != nil {
			return authentication.Principal{}, domain.Stack{}, err
		}
		stack, err := service.Stacks.GetStack(ctx, scope.TenantID, stackTemplate.StackID)
		if err != nil {
			return authentication.Principal{}, domain.Stack{}, err
		}
		return principal, stack, nil
	default:
		return authentication.Principal{}, domain.Stack{}, fmt.Errorf("%w: connection scope is invalid", ErrInvalidCommand)
	}
}

// validateStartAWSConnection returns the account as AWS writes it, or every
// field the form must fix.
func validateStartAWSConnection(command StartAWSConnectionCommand) (string, error) {
	var problems []error
	account, err := domain.NormalizeAWSAccountID(command.AccountID)
	switch {
	case strings.TrimSpace(command.AccountID) == "":
		problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "account_id is required", "account_id"))
	case err != nil:
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat, "account_id must be 12 digits", "account_id"))
	}
	problems = append(problems, validatePolicyARNs("plan_policy_arns", command.PlanPolicyARNs)...)
	problems = append(problems, validatePolicyARNs("apply_policy_arns", command.ApplyPolicyARNs)...)
	return account, errors.Join(problems...)
}

func validatePolicyARNs(field string, arns []string) []error {
	if len(arns) == 0 {
		return []error{fieldError(ErrInvalidCommand, IssueRequired, field+" needs at least one managed policy", field)}
	}
	if len(arns) > maxPoliciesPerRole {
		return []error{fieldError(ErrInvalidCommand, IssueInvalid, fmt.Sprintf("%s takes at most %d policies, IAM's limit per role", field, maxPoliciesPerRole), field)}
	}
	var problems []error
	for i, arn := range arns {
		if err := domain.ValidateAWSPolicyARN(arn); err != nil {
			problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat, err.Error(), field, strconv.Itoa(i)))
		}
	}
	return problems
}

// awsConnectionView names who started and confirmed the connection, in one
// lookup.
func (service *Service) awsConnectionView(ctx context.Context, connection domain.AWSConnection, stackID domain.StackID) (AWSConnectionView, error) {
	views, err := service.awsConnectionViews(ctx, []domain.AWSConnection{connection}, stackID)
	if err != nil {
		return AWSConnectionView{}, err
	}
	return views[0], nil
}

// awsConnectionViews names who started and confirmed each of a stack's
// connections, in one lookup for them all.
func (service *Service) awsConnectionViews(ctx context.Context, connections []domain.AWSConnection, stackID domain.StackID) ([]AWSConnectionView, error) {
	views := make([]AWSConnectionView, 0, len(connections))
	if len(connections) == 0 {
		return views, nil
	}
	var subs []string
	for _, connection := range connections {
		subs = append(subs, string(connection.StartedBy))
		if connection.ConnectedBy != "" {
			subs = append(subs, string(connection.ConnectedBy))
		}
	}
	slices.Sort(subs)
	profiles, err := service.Users.UsersBySubs(ctx, slices.Compact(subs))
	if err != nil {
		return nil, fmt.Errorf("look up who connected aws: %w", err)
	}
	for _, connection := range connections {
		view := AWSConnectionView{Connection: connection, StackID: stackID, StartedByName: profiles[string(connection.StartedBy)].nameOr(string(connection.StartedBy))}
		if connection.ConnectedBy != "" {
			view.ConnectedByName = profiles[string(connection.ConnectedBy)].nameOr(string(connection.ConnectedBy))
		}
		views = append(views, view)
	}
	return views, nil
}
