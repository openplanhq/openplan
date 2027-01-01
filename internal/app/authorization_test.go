package app_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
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
			_, err := s.RegisterTemplate(ctx, app.RegisterTemplateCommand{TenantID: apptest.Tenant, RepoOwner: "acme", RepoName: "infra", SourceRef: "main", RootPath: "."})
			return err
		},
	},
	{
		name: "sync template takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationStartTemplateSync,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartTemplateSync(ctx, app.StartTemplateSyncCommand{TenantID: apptest.Tenant, TemplateID: apptest.TemplateID})
			return err
		},
	},
	{
		name: "change template ref takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationChangeTemplateRef,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ChangeTemplateRef(ctx, app.ChangeTemplateRefCommand{TenantID: apptest.Tenant, TemplateID: apptest.TemplateID, SourceRef: "v2"})
			return err
		},
	},
	{
		name: "delete template takes template management", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationDeleteTemplate,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteTemplate(ctx, app.DeleteTemplateCommand{TenantID: apptest.Tenant, TemplateID: apptest.TemplateID})
		},
	},
	{
		name: "create stack takes platform edit", stackRole: authorization.RelationOwner, platformRole: authorization.RelationViewer,
		operation: domain.AuditOperationCreateStack,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.CreateStack(ctx, app.CreateStackCommand{TenantID: apptest.Tenant, Name: "Billing"})
			return err
		},
	},
	{
		name: "update stack takes access management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationUpdateStack,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.UpdateStack(ctx, app.UpdateStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, Name: new("Billing")})
			return err
		},
	},
	{
		name: "delete stack takes access management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDeleteStack,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteStack(ctx, app.DeleteStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})
		},
	},
	{
		name: "assign platform role takes platform administration", stackRole: authorization.RelationOwner, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationAssignPlatformRole,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.AssignPlatformRole(ctx, app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "pat", Role: "admin"})
			return err
		},
	},
	{
		name: "revoke platform role takes platform administration", stackRole: authorization.RelationOwner, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationRevokePlatformRole,
		write: func(ctx context.Context, s *app.Service) error {
			return s.RevokePlatformRole(ctx, app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "pat"})
		},
	},
	{
		name: "add template to stack takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationAddTemplateToStack,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.AddTemplateToStack(ctx, app.AddTemplateToStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateRevisionID: apptest.RevisionID, ConfigJSON: json.RawMessage(`{}`)})
			return err
		},
	},
	{
		name: "start run takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationStartTemplateRun,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartTemplateRun(ctx, app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationPlan})
			return err
		},
	},
	{
		// Auto-approve is an approval given in advance, so operate is not enough.
		name: "start auto-approved apply takes approve", stackRole: authorization.RelationOperator, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationStartTemplateRun,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartTemplateRun(ctx, app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationApply, AutoApprove: true})
			return err
		},
	},
	{
		name: "update config takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationUpdateStackTemplateConfig,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.UpdateStackTemplateConfig(ctx, app.UpdateStackTemplateConfigCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`)})
			return err
		},
	},
	{
		name: "change revision takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationChangeStackTemplateRevision,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ChangeStackTemplateRevision(ctx, app.ChangeStackTemplateRevisionCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: apptest.RevisionID})
			return err
		},
	},
	{
		name: "approve run takes approve", stackRole: authorization.RelationOperator, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationApproveRun,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ApproveRun(ctx, app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})
			return err
		},
	},
	{
		name: "discard run takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDiscardRun,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DiscardRun(ctx, app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})
		},
	},
	{
		name: "end run takes operate", stackRole: authorization.RelationViewer, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationEndRun,
		write: func(ctx context.Context, s *app.Service) error {
			return s.EndRun(ctx, app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})
		},
	},
	{
		name: "create stack credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationCreateCredential,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.CreateCredential(ctx, app.CreateCredentialCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t"})
			return err
		},
	},
	{
		name: "create stack template credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationCreateCredential,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.CreateCredential(ctx, app.CreateCredentialCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID, Name: "TOKEN", Value: "s3cr3t"})
			return err
		},
	},
	{
		name: "delete credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDeleteCredential,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteCredential(ctx, app.DeleteCredentialCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, CredentialID: apptest.CredentialID})
		},
	},
	{
		name: "delete stack template credential takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDeleteCredential,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DeleteCredential(ctx, app.DeleteCredentialCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, CredentialID: "cred-template"})
		},
	},
	{
		name: "start aws connection takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationStartAWSConnection,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.StartAWSConnection(ctx, startStack("123456789012"))
			return err
		},
	},
	{
		name: "confirm aws connection takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationConfirmAWSConnection,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.ConfirmAWSConnection(ctx, stackScope)
			return err
		},
	},
	{
		name: "cancel aws connection takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDisconnectAWS,
		write: func(ctx context.Context, s *app.Service) error {
			return s.CancelAWSConnection(ctx, stackScope)
		},
	},
	{
		name: "disconnect aws takes credential management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationDisconnectAWS,
		write: func(ctx context.Context, s *app.Service) error {
			return s.DisconnectAWS(ctx, stackScope)
		},
	},
	{
		name: "assign stack role takes access management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationAssignStackRole,
		write: func(ctx context.Context, s *app.Service) error {
			_, err := s.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "pat", Role: "owner"})
			return err
		},
	},
	{
		name: "revoke stack role takes access management", stackRole: authorization.RelationApprover, platformRole: authorization.RelationEditor,
		operation: domain.AuditOperationRevokeStackRole,
		write: func(ctx context.Context, s *app.Service) error {
			return s.RevokeStackRole(ctx, app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "olive"})
		},
	},
}

// givenEveryTarget is a world in which each guarded write would succeed for
// someone allowed to make it: a plan waiting approval, a credential, an AWS
// connection waiting to be confirmed, a signed-in person to grant to, and an
// owner whose role could be revoked.
// Its credentials are one in each scope.
func givenEveryTarget(w *apptest.World) {
	w.GivenPlanWaitingApproval()
	w.GivenStackCredential(apptest.CredentialID, "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)
	w.GivenStackTemplateCredential("cred-template", "TOKEN", "t0k3n", true)
	w.Store.AWSConnections = []domain.AWSConnection{{ID: "conn-1", TenantID: apptest.Tenant, StackID: apptest.StackID, Status: domain.AWSConnectionWaiting}}
	w.SignedIn("pat", "Pat")
	w.GrantStack("olive", authorization.RelationOwner)
	w.GrantStack("oscar", authorization.RelationOwner)
}

// @openspec backend/auth/changing-access#someone-who-doesnt-manage-a-stacks-access
// @openspec backend/auth/changing-access#someone-who-doesnt-manage-the-platforms-access
// @openspec backend/stacks/changing#someone-who-may-not
// @openspec ui/runs#someone-who-may-not-approve
func TestGuardedWrite_RefusesARoleOneRungShort(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryTarget(w)
			w.GrantStack(refused, tc.stackRole)
			w.GrantPlatform(refused, tc.platformRole)

			err := tc.write(apptest.As(refused), w.Service)

			require.ErrorIs(t, err, app.ErrForbidden)
		})
	}
}

// @openspec backend/auth/roles#what-a-higher-role-on-the-stack-adds
// @openspec backend/auth/roles#what-a-higher-role-on-the-platform-adds
// @openspec backend/stacks/changing#someone-who-may-not
// @openspec backend/auth/changing-access#someone-who-doesnt-manage-a-stacks-access
// @openspec backend/auth/changing-access#someone-who-doesnt-manage-the-platforms-access
func TestGuardedWrite_RefusalChangesNothing(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryTarget(w)
			w.GrantStack(refused, tc.stackRole)
			w.GrantPlatform(refused, tc.platformRole)
			before, stackGrants, platformGrants := w.Store.WithoutAudit(), w.StackGrants(), w.PlatformGrants()

			err := tc.write(apptest.As(refused), w.Service)

			require.Error(t, err)
			assert.Equal(t, before, w.Store.WithoutAudit())
			assert.Equal(t, stackGrants, w.StackGrants())
			assert.Equal(t, platformGrants, w.PlatformGrants())
		})
	}
}

// @openspec backend/audit/trail#a-role-that-doesnt-allow-it
func TestGuardedWrite_RefusalIsAuditedAsAFailedAccessAttempt(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryTarget(w)
			w.GrantStack(refused, tc.stackRole)
			w.GrantPlatform(refused, tc.platformRole)

			err := tc.write(apptest.As(refused), w.Service)

			require.Error(t, err)
			require.Len(t, w.Store.Audit, 1)
			event := w.Store.Audit[0]
			assert.Equal(t, refused, event.ActorSubject)
			assert.Equal(t, domain.AuditActionFailedAccessAttempt, event.Action)
			assert.Equal(t, domain.AuditOutcomeFailure, event.Outcome)
			assert.Equal(t, tc.operation, event.Operation)
			assert.Equal(t, domain.AuditReasonForbidden, event.Reason)
		})
	}
}

// @openspec backend/audit/trail#an-entry-from-a-request
func TestGuardedWrite_RefusalIsAuditedWithTheRequestsID(t *testing.T) {
	for _, tc := range guardedWrites {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryTarget(w)
			w.GrantStack(refused, tc.stackRole)
			w.GrantPlatform(refused, tc.platformRole)

			err := tc.write(app.WithRequestID(apptest.As(refused), "req-1"), w.Service)

			require.Error(t, err)
			require.Len(t, w.Store.Audit, 1)
			assert.Equal(t, "req-1", w.Store.Audit[0].CorrelationID)
		})
	}
}

// The rows above refuse for want of permission, not because the fixture is
// broken: the same write by someone holding the next rung goes through.
func TestGuardedWrite_NextRungUpIsAllowed(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack("olly", authorization.RelationOperator)

	_, err := w.Service.StartTemplateRun(apptest.As("olly"), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationPlan})

	require.NoError(t, err)
}

// @openspec backend/audit/trail#a-stack-they-cant-see
func TestStackWrite_CallerWhoCannotSeeTheStackIsToldItIsNotThere(t *testing.T) {
	// A refused write must not confirm that a stack the caller can't see
	// exists, so it answers as for a stack that doesn't.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()

	_, err := w.Service.StartTemplateRun(apptest.As("stranger"), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationPlan})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Empty(t, w.Store.Runs)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, domain.AuditReasonNotFound, w.Store.Audit[0].Reason)
}

func TestWrite_UnauthenticatedCallerIsRefusedWithoutARecord(t *testing.T) {
	// Nobody is asking, so there is nobody to record an attempt against.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	before := w.Store.Clone()

	_, err := w.Service.StartTemplateRun(context.Background(), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationPlan})

	require.ErrorIs(t, err, app.ErrUnauthenticated)
	assert.Equal(t, before, w.Store.Clone())
}
