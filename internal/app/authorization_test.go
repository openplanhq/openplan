package app_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Every write starts with a guard: may this principal do this? A refusal
// must change nothing and must leave a failed_access_attempt record, whatever
// the caller is told. These tests pin which permission each write takes by
// giving the caller the role one rung below it, so a guard loosened by one
// rung goes red.

// refused is the caller in every row. They can see the stack (platform
// viewers see every stack through its parent edge) and hold the row's roles.
const refused = "rae"

// guardedWrites is every write the service offers, with the roles that fall
// one rung short of it.
var guardedWrites = []struct {
	name         string
	stackRole    authorization.Relation
	platformRole authorization.Relation
	operation    domain.AuditOperation
	write        func(context.Context, *app.Service) error
}{
	{
		name: "register template takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationRegisterTemplate,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.RegisterTemplate(ctx, app.RegisterTemplateCommand{TenantID: tenant, RepoOwner: "acme", RepoName: "infra", SourceRef: "main", RootPath: "."})
			return err
		},
	},
	{
		name: "sync template takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationStartTemplateSync,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartTemplateSync(ctx, app.StartTemplateSyncCommand{TenantID: tenant, TemplateID: templateID})
			return err
		},
	},
	{
		name: "change template ref takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationChangeTemplateRef,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ChangeTemplateRef(ctx, app.ChangeTemplateRefCommand{TenantID: tenant, TemplateID: templateID, SourceRef: "v2"})
			return err
		},
	},
	{
		name: "delete template takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationDeleteTemplate,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteTemplate(ctx, app.DeleteTemplateCommand{TenantID: tenant, TemplateID: templateID})
		},
	},
	{
		name: "create stack takes platform edit", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationCreateStack,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.CreateStack(ctx, app.CreateStackCommand{TenantID: tenant, Name: "Billing"})
			return err
		},
	},
	{
		name: "assign platform role takes platform administration", stackRole: authorization.RelationOwner, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationAssignPlatformRole,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.AssignPlatformRole(ctx, app.AssignPlatformRoleCommand{TenantID: tenant, UserSub: "pat", Role: "admin"})
			return err
		},
	},
	{
		name: "revoke platform role takes platform administration", stackRole: authorization.RelationOwner, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationRevokePlatformRole,
		write: func(ctx context.Context, s *app.Service) error {
			return s.RevokePlatformRole(ctx, app.RevokePlatformRoleCommand{TenantID: tenant, UserSub: "pat"})
		},
	},
	{
		name: "add template to stack takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationAddTemplateToStack,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.AddTemplateToStack(ctx, app.AddTemplateToStackCommand{TenantID: tenant, StackID: stackID, TemplateRevisionID: revisionID, ConfigJSON: json.RawMessage(`{}`)})
			return err
		},
	},
	{
		name: "start run takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationStartTemplateRun,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartTemplateRun(ctx, app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})
			return err
		},
	},
	{
		// Auto-approve is an approval given in advance, so operate is not enough.
		name: "start auto-approved apply takes approve", stackRole: authorization.RelationOperator, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationStartTemplateRun,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartTemplateRun(ctx, app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationApply, AutoApprove: true})
			return err
		},
	},
	{
		name: "update config takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationUpdateStackTemplateConfig,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.UpdateStackTemplateConfig(ctx, app.UpdateStackTemplateConfigCommand{TenantID: tenant, StackTemplateID: stackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`)})
			return err
		},
	},
	{
		name: "change revision takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationChangeStackTemplateRevision,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ChangeStackTemplateRevision(ctx, app.ChangeStackTemplateRevisionCommand{TenantID: tenant, StackTemplateID: stackTemplateID, TargetTemplateRevisionID: revisionID})
			return err
		},
	},
	{
		name: "approve run takes approve", stackRole: authorization.RelationOperator, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationApproveRun,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ApproveRun(ctx, app.ApproveRunCommand{TenantID: tenant, RunID: runID})
			return err
		},
	},
	{
		name: "discard run takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDiscardRun,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DiscardRun(ctx, app.DiscardRunCommand{TenantID: tenant, RunID: runID})
		},
	},
	{
		name: "end run takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationEndRun,
		write: func(ctx context.Context, s *app.Service) error {
			return s.EndRun(ctx, app.EndRunCommand{TenantID: tenant, RunID: runID})
		},
	},
	{
		name: "create stack credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationCreateCredential,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.CreateCredential(ctx, app.CreateCredentialCommand{TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t"})
			return err
		},
	},
	{
		name: "create stack template credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationCreateCredential,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.CreateCredential(ctx, app.CreateCredentialCommand{TenantID: tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: stackTemplateID, Name: "TOKEN", Value: "s3cr3t"})
			return err
		},
	},
	{
		name: "delete credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDeleteCredential,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteCredential(ctx, app.DeleteCredentialCommand{TenantID: tenant, StackID: stackID, CredentialID: credentialID})
		},
	},
	{
		name: "delete stack template credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDeleteCredential,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteCredential(ctx, app.DeleteCredentialCommand{TenantID: tenant, StackTemplateID: stackTemplateID, CredentialID: "cred-template"})
		},
	},
	{
		name: "assign stack role takes access management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationAssignStackRole,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: "pat", Role: "owner"})
			return err
		},
	},
	{
		name: "revoke stack role takes access management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationRevokeStackRole,
		write: func(ctx context.Context, s *app.Service) error {
			return s.RevokeStackRole(ctx, app.RevokeStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: "olive"})
		},
	},
}

// givenEveryTarget is a world in which each guarded write would succeed for
// someone allowed to make it: a plan waiting approval, a credential, a
// signed-in person to grant to, and an owner whose role could be revoked.
// Its credentials are one in each scope.
func (w *world) givenEveryTarget() {
	w.givenPlanWaitingApproval()
	w.givenStackCredential(credentialID, "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)
	w.givenStackTemplateCredential("cred-template", "TOKEN", "t0k3n", true)
	w.signedIn("pat", "Pat")
	w.grantStack("olive", authorization.RelationOwner)
	w.grantStack("oscar", authorization.RelationOwner)
}

func TestGuardedWrite_RefusesARoleOneRungShort(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.givenEveryTarget()
			w.grantStack(refused, tc.stackRole)
			w.grantPlatform(refused, tc.platformRole)

			err := tc.write(as(refused), w.service)

			require.ErrorIs(t, err, app.ErrForbidden)
		})
	}
}

func TestGuardedWrite_RefusalChangesNothing(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.givenEveryTarget()
			w.grantStack(refused, tc.stackRole)
			w.grantPlatform(refused, tc.platformRole)
			before, stackGrants, platformGrants := w.store.withoutAudit(), w.stackGrants(), w.platformGrants()

			err := tc.write(as(refused), w.service)

			require.Error(t, err)
			assert.Equal(t, before, w.store.withoutAudit())
			assert.Equal(t, stackGrants, w.stackGrants())
			assert.Equal(t, platformGrants, w.platformGrants())
		})
	}
}

func TestGuardedWrite_RefusalIsAuditedAsAFailedAccessAttempt(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.givenEveryTarget()
			w.grantStack(refused, tc.stackRole)
			w.grantPlatform(refused, tc.platformRole)

			err := tc.write(as(refused), w.service)

			require.Error(t, err)
			require.Len(t, w.store.Audit, 1)
			event := w.store.Audit[0]
			assert.Equal(t, refused, event.ActorSubject)
			assert.Equal(t, domain.AuditActionFailedAccessAttempt, event.Action)
			assert.Equal(t, domain.AuditOutcomeFailure, event.Outcome)
			assert.Equal(t, tc.operation, event.Operation)
			assert.Equal(t, domain.AuditReasonForbidden, event.Reason)
		})
	}
}

// The rows above refuse for want of permission, not because the fixture is
// broken: the same write by someone holding the next rung goes through.
func TestGuardedWrite_NextRungUpIsAllowed(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.grantStack("olly", authorization.RelationOperator)

	_, err := w.service.StartTemplateRun(as("olly"), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})

	require.NoError(t, err)
}

func TestStackWrite_CallerWhoCannotSeeTheStackIsToldItIsNotThere(t *testing.T) {
	// A refused write must not confirm that a stack the caller can't see
	// exists, so it answers as for a stack that doesn't.
	w := newWorld(t)
	w.givenIdleStackTemplate()

	_, err := w.service.StartTemplateRun(as("stranger"), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Empty(t, w.store.Runs)
	require.Len(t, w.store.Audit, 1)
	assert.Equal(t, domain.AuditReasonNotFound, w.store.Audit[0].Reason)
}

func TestWrite_UnauthenticatedCallerIsRefusedWithoutARecord(t *testing.T) {
	// Nobody is asking, so there is nobody to record an attempt against.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	before := w.store.clone()

	_, err := w.service.StartTemplateRun(context.Background(), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})

	require.ErrorIs(t, err, app.ErrUnauthenticated)
	assert.Equal(t, before, w.store.clone())
}

func TestListCredentials_RefusesAnApproverWhoCannotManageCredentials(t *testing.T) {
	// A read, but one that returns the values of credentials that are not
	// sensitive, so it takes the same permission as changing them.
	w := newWorld(t)
	w.givenStack()
	w.givenStackCredential(credentialID, "REGION", "eu-west-1", false)
	w.grantStack(approver, authorization.RelationApprover)

	_, err := w.service.ListCredentials(as(approver), app.ListCredentialsCommand{TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID})

	require.ErrorIs(t, err, app.ErrForbidden)
}
