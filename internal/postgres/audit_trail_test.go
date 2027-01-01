package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/queue"
)

// The audit trail is rows that whoever runs the server reads with SQL, so what
// it says is what Postgres has once a change is made or refused. These run the
// app service over the real store and the real OpenFGA datastore: withAccess's
// stack, which olive owns and vera views, and ada, who is a platform admin.
// pat has signed in and has no role.

const waitingRun domain.TemplateRunID = "run-waiting"

type runNew struct{}

func (runNew) NewTemplateRunID() domain.TemplateRunID { return "run-new" }

// openplan is the app service with all it takes to start, approve and discard
// a run: over a store that can also queue the work a run is.
func (a access) openplan() *app.Service {
	a.t.Helper()
	specs, err := queue.NewSpecRegistry(app.QueueSpecs()...)
	require.NoError(a.t, err)
	store := postgres.NewStore(a.pool, postgres.WithQueueSpecs(specs))
	service := a.serviceOver(store)
	service.TemplateRevisionMetadata = store
	service.RunIDs = runNew{}
	return service
}

// planWaits is run #2 of st-web, an apply whose plan waits for approval and is
// still what st-web wants.
func (a access) planWaits() {
	a.t.Helper()
	a.run(run{tenant: tenantA, id: waitingRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunWaitingApproval, revision: desiredRevision, config: desiredConfig, number: 2})
	a.pendingPlan(webTemplate, waitingRun)
}

// A change on the service, made by sub.
type change func(a access, service *app.Service, sub string) error

func givesPat(role string) change {
	return func(a access, service *app.Service, sub string) error {
		_, err := service.AssignStackRole(as(a.t.Context(), sub), app.AssignStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "pat", Role: role})
		return err
	}
}

func takesPatsRole(a access, service *app.Service, sub string) error {
	return service.RevokeStackRole(as(a.t.Context(), sub), app.RevokeStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "pat"})
}

func givesPatOnThePlatform(role string) change {
	return func(a access, service *app.Service, sub string) error {
		_, err := service.AssignPlatformRole(as(a.t.Context(), sub), app.AssignPlatformRoleCommand{TenantID: tenantA, UserSub: "pat", Role: role})
		return err
	}
}

func takesPatsPlatformRole(a access, service *app.Service, sub string) error {
	return service.RevokePlatformRole(as(a.t.Context(), sub), app.RevokePlatformRoleCommand{TenantID: tenantA, UserSub: "pat"})
}

func createsStackTwo(a access, service *app.Service, sub string) error {
	service.StackIDs = nextStackID("stack-2")
	_, err := service.CreateStack(as(a.t.Context(), sub), app.CreateStackCommand{TenantID: tenantA, Name: "Billing"})
	return err
}

func deletesTheStack(a access, service *app.Service, sub string) error {
	return service.DeleteStack(as(a.t.Context(), sub), app.DeleteStackCommand{TenantID: tenantA, StackID: "stack-1"})
}

func approvesThePlan(a access, service *app.Service, sub string) error {
	_, err := service.ApproveRun(as(a.t.Context(), sub), app.ApproveRunCommand{TenantID: tenantA, RunID: waitingRun})
	return err
}

func discardsThePlan(a access, service *app.Service, sub string) error {
	return service.DiscardRun(as(a.t.Context(), sub), app.DiscardRunCommand{TenantID: tenantA, RunID: waitingRun})
}

func startsAnApplyThatSkipsApproval(a access, service *app.Service, sub string) error {
	_, err := service.StartTemplateRun(as(a.t.Context(), sub), app.StartTemplateRunCommand{
		TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationApply, AutoApprove: true,
	})
	return err
}

func startsAPlan(a access, service *app.Service, sub string) error {
	_, err := service.StartTemplateRun(as(a.t.Context(), sub), app.StartTemplateRunCommand{
		TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationPlan,
	})
	return err
}

// @openspec backend/audit/trail#on-a-stack
func TestTheTrailSaysWhoChangedAPersonsRoleOnAStackAndFromWhichToWhich(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.openplan()

	require.NoError(t, givesPat("viewer")(a, service, "olive"))
	require.NoError(t, givesPat("approver")(a, service, "ada"))
	require.NoError(t, takesPatsRole(a, service, "olive"))

	assert.Equal(t, []domain.SecurityAuditEvent{
		{ActorSubject: "olive", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, StackID: "stack-1", NewRole: "viewer", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, StackID: "stack-1", OldRole: "viewer", NewRole: "approver", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "olive", Action: domain.AuditActionRevoke, TargetUser: "pat", TenantID: tenantA, StackID: "stack-1", OldRole: "approver", Outcome: domain.AuditOutcomeSuccess},
	}, a.recorded())
}

// @openspec backend/audit/trail#on-the-platform
func TestTheTrailSaysWhoChangedAPersonsRoleOnThePlatformAndFromWhichToWhich(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.openplan()

	require.NoError(t, givesPatOnThePlatform("viewer")(a, service, "ada"))
	require.NoError(t, givesPatOnThePlatform("editor")(a, service, "ada"))
	require.NoError(t, takesPatsPlatformRole(a, service, "ada"))

	assert.Equal(t, []domain.SecurityAuditEvent{
		{ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, NewRole: "viewer", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, OldRole: "viewer", NewRole: "editor", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "ada", Action: domain.AuditActionRevoke, TargetUser: "pat", TenantID: tenantA, OldRole: "editor", Outcome: domain.AuditOutcomeSuccess},
	}, a.recorded())
}

// pat has no role at first, so taking hers away and giving her the same one
// twice both ask for what is already so.
// @openspec backend/auth/changing-access#the-role-they-already-have
// @openspec backend/auth/changing-access#no-role-to-take-away
func TestTheTrailSaysWhoAskedForARoleThatWasAlreadySo(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.openplan()

	require.NoError(t, takesPatsRole(a, service, "olive"))
	require.NoError(t, givesPat("viewer")(a, service, "olive"))
	require.NoError(t, givesPat("viewer")(a, service, "olive"))
	require.NoError(t, takesPatsPlatformRole(a, service, "ada"))
	require.NoError(t, givesPatOnThePlatform("editor")(a, service, "ada"))
	require.NoError(t, givesPatOnThePlatform("editor")(a, service, "ada"))

	assert.Equal(t, []domain.SecurityAuditEvent{
		{ActorSubject: "olive", Action: domain.AuditActionRevoke, TargetUser: "pat", TenantID: tenantA, StackID: "stack-1", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "olive", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, StackID: "stack-1", NewRole: "viewer", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "olive", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, StackID: "stack-1", OldRole: "viewer", NewRole: "viewer", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "ada", Action: domain.AuditActionRevoke, TargetUser: "pat", TenantID: tenantA, Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, NewRole: "editor", Outcome: domain.AuditOutcomeSuccess},
		{ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenantA, OldRole: "editor", NewRole: "editor", Outcome: domain.AuditOutcomeSuccess},
	}, a.recorded())
	assert.Equal(t, []string{"olive=owner", "pat=viewer", "vera=viewer"}, a.roles())
	assert.Equal(t, []string{"editor"}, a.platformRolesOf("pat"))
}

// @openspec backend/audit/trail#a-new-stack
func TestTheTrailSaysWhoCreatedAStackAndOwnsIt(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	require.NoError(t, createsStackTwo(a, a.openplan(), "ada"))

	assert.Equal(t, []domain.SecurityAuditEvent{
		{ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "ada", TenantID: tenantA, StackID: "stack-2", NewRole: "owner", Outcome: domain.AuditOutcomeSuccess},
	}, a.recorded())
}

// olive's and vera's roles go with the stack, and have no entry of their own.
// @openspec backend/audit/trail#a-deleted-stack
func TestTheTrailSaysWhoDeletedAStackInOneEntry(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	require.NoError(t, deletesTheStack(a, a.openplan(), "olive"))

	assert.Equal(t, []domain.SecurityAuditEvent{
		{ActorSubject: "olive", Action: domain.AuditActionStackDeleted, TenantID: tenantA, StackID: "stack-1", Outcome: domain.AuditOutcomeSuccess},
	}, a.recorded())
}

// decided is the entry for what sub did about the plan of a run on stack-1.
func decided(sub string, action domain.AuditAction, runID domain.TemplateRunID) domain.SecurityAuditEvent {
	return domain.SecurityAuditEvent{
		ActorSubject: sub, Action: action, TenantID: tenantA, StackID: "stack-1", Outcome: domain.AuditOutcomeSuccess, TargetID: string(runID),
	}
}

// @openspec backend/audit/trail#an-approval
func TestTheTrailSaysWhoApprovedAPlan(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.planWaits()

	require.NoError(t, approvesThePlan(a, a.openplan(), "olive"))

	assert.Equal(t, []domain.SecurityAuditEvent{decided("olive", domain.AuditActionApprovalGranted, waitingRun)}, a.recorded())
}

// @openspec backend/audit/trail#an-apply-that-skips-the-approval
func TestTheTrailSaysWhoStartedAnApplyThatSkipsTheApproval(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	require.NoError(t, startsAnApplyThatSkipsApproval(a, a.openplan(), "olive"))

	assert.Equal(t, []domain.SecurityAuditEvent{decided("olive", domain.AuditActionApprovalGranted, "run-new")}, a.recorded())
}

// @openspec backend/audit/trail#a-discarded-plan
func TestTheTrailSaysWhoDiscardedAPlan(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.planWaits()

	require.NoError(t, discardsThePlan(a, a.openplan(), "olive"))

	assert.Equal(t, []domain.SecurityAuditEvent{decided("olive", domain.AuditActionRunDiscarded, waitingRun)}, a.recorded())
}

// @openspec backend/runs/approving#a-plan-that-was-approved
// @openspec backend/audit/trail#a-plan-approved-and-then-discarded
func TestTheTrailSaysWhoApprovedAPlanThatWasThenDiscarded(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.planWaits()
	service := a.openplan()

	require.NoError(t, approvesThePlan(a, service, "olive"))
	require.NoError(t, discardsThePlan(a, service, "ada"))

	assert.Equal(t, []domain.SecurityAuditEvent{
		decided("olive", domain.AuditActionApprovalGranted, waitingRun),
		decided("ada", domain.AuditActionRunDiscarded, waitingRun),
	}, a.recorded())
}

// @openspec backend/audit/trail#an-entry-from-a-request
func TestTheTrailSaysWhenAChangeWasMade(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	var before time.Time
	require.NoError(t, a.pool.QueryRow(t.Context(), `select clock_timestamp()`).Scan(&before))

	require.NoError(t, givesPat("viewer")(a, a.openplan(), "olive"))

	assert.Equal(t, 1, a.count(`select count(*) from security_audit_log where recorded_at between $1 and clock_timestamp()`, before))
}

// vera's role is taken away in one request, and pat, who has no role, is refused
// in another.
// @openspec backend/audit/trail#an-entry-from-a-request
func TestTheTrailSaysWhichRequestMadeAChangeOrWasRefusedOne(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.openplan()
	takeVerasRole := app.RevokeStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "vera"}

	require.ErrorIs(t, service.RevokeStackRole(app.WithRequestID(as(t.Context(), "pat"), "req-refused"), takeVerasRole), app.ErrNotFound)
	require.NoError(t, service.RevokeStackRole(app.WithRequestID(as(t.Context(), "olive"), "req-made"), takeVerasRole))

	recorded := a.recorded()
	require.Len(t, recorded, 2)
	assert.Equal(t, "req-refused", recorded[0].CorrelationID)
	assert.Equal(t, "req-made", recorded[1].CorrelationID)
}

// @openspec backend/audit/trail#a-role-that-doesnt-allow-it
// @openspec backend/audit/trail#a-stack-they-cant-see
func TestTheTrailSaysWhoWasRefusedWhichChange(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		sub    string
		reason domain.AuditReason
	}{
		"a viewer, for their role":                      {"vera", domain.AuditReasonForbidden},
		"someone who is told there is no such template": {"pat", domain.AuditReasonNotFound},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)

			require.Error(t, startsAPlan(a, a.openplan(), tc.sub))

			assert.Equal(t, []domain.SecurityAuditEvent{{
				ActorSubject: tc.sub, Action: domain.AuditActionFailedAccessAttempt, TenantID: tenantA, StackID: "stack-1", Outcome: domain.AuditOutcomeFailure,
				Operation: domain.AuditOperationStartTemplateRun, Reason: tc.reason, TargetID: string(webTemplate),
			}}, a.recorded())
		})
	}
}

// olive is the stack's only owner, and ada the platform's only admin.
// @openspec backend/audit/trail#the-only-owner-or-the-only-admin
// @openspec backend/audit/trail#an-approval-that-comes-too-late
func TestTheTrailSaysWhoWasStoppedByWhatAndWhy(t *testing.T) {
	t.Parallel()
	planWas := func(status domain.TemplateRunStatus) func(access) {
		return func(a access) {
			a.planWaits()
			a.exec(`update template_runs set status = $2, completed_at = case when $2 = 'canceled' then now() end where id = $1`, waitingRun, status)
		}
	}
	cases := map[string]struct {
		arrange func(access)
		change  change
		want    domain.SecurityAuditEvent
	}{
		"lowering the only owner's role": {
			func(a access) {
				a.exec(`insert into users (sub, display_name, email, first_seen_at, last_seen_at) values ('olive', 'Olive', 'olive@example.com', now(), now())`)
			}, func(a access, service *app.Service, sub string) error {
				_, err := service.AssignStackRole(as(a.t.Context(), sub), app.AssignStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "olive", Role: "viewer"})
				return err
			},
			domain.SecurityAuditEvent{Action: domain.AuditActionGrant, TargetUser: "olive", StackID: "stack-1", OldRole: "owner", NewRole: "viewer",
				Operation: domain.AuditOperationAssignStackRole, Reason: domain.AuditReasonLastOwner, TargetID: "olive"},
		},
		"taking the only owner's role away": {
			func(access) {}, func(a access, service *app.Service, sub string) error {
				return service.RevokeStackRole(as(a.t.Context(), sub), app.RevokeStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "olive"})
			},
			domain.SecurityAuditEvent{Action: domain.AuditActionRevoke, TargetUser: "olive", StackID: "stack-1", OldRole: "owner",
				Operation: domain.AuditOperationRevokeStackRole, Reason: domain.AuditReasonLastOwner, TargetID: "olive"},
		},
		"taking the only admin's role away": {
			func(access) {}, func(a access, service *app.Service, sub string) error {
				return service.RevokePlatformRole(as(a.t.Context(), sub), app.RevokePlatformRoleCommand{TenantID: tenantA, UserSub: "ada"})
			},
			domain.SecurityAuditEvent{Action: domain.AuditActionRevoke, TargetUser: "ada", OldRole: "admin",
				Operation: domain.AuditOperationRevokePlatformRole, Reason: domain.AuditReasonLastAdmin, TargetID: "ada"},
		},
		"approving a plan that was discarded": {
			planWas(domain.TemplateRunCanceled), approvesThePlan,
			domain.SecurityAuditEvent{Action: domain.AuditActionApprovalRejected, StackID: "stack-1",
				Operation: domain.AuditOperationApproveRun, Reason: domain.AuditReasonRunNotApprovable, TargetID: string(waitingRun)},
		},
		"approving a plan made for another revision": {
			func(a access) {
				a.planWaits()
				a.exec(`update stack_templates set desired_template_revision_id = $2 where id = $1`, webTemplate, olderRevision)
			}, approvesThePlan,
			domain.SecurityAuditEvent{Action: domain.AuditActionApprovalRejected, StackID: "stack-1",
				Operation: domain.AuditOperationApproveRun, Reason: domain.AuditReasonPlanStale, TargetID: string(waitingRun)},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			tc.arrange(a)

			require.Error(t, tc.change(a, a.openplan(), "ada"))

			tc.want.ActorSubject, tc.want.TenantID, tc.want.Outcome = "ada", tenantA, domain.AuditOutcomeFailure
			assert.Equal(t, []domain.SecurityAuditEvent{tc.want}, a.recorded())
		})
	}
}

// saved is all that a change the trail records can change.
type saved struct {
	Stacks, Runs, Waiting, Approvals, Secrets, Queued int
	Roles, PlatformRoles                              []string
}

func (a access) saved() saved {
	a.t.Helper()
	return saved{
		Stacks:        a.count(`select count(*) from stacks where deleted_at is null`),
		Runs:          a.count(`select count(*) from template_runs`),
		Waiting:       a.count(`select count(*) from template_runs where status = 'waiting_approval'`),
		Approvals:     a.count(`select count(*) from template_run_approvals`),
		Secrets:       a.count(`select count(*) from scoped_credentials`),
		Queued:        a.count(`select count(*) from work_queue`),
		Roles:         a.roles(),
		PlatformRoles: a.platformRolesOf("pat"),
	}
}

// @openspec backend/audit/trail#the-entry-cant-be-saved
func TestAChangeTheTrailCannotRecordIsNotMade(t *testing.T) {
	t.Parallel()
	planWaits := access.planWaits
	nothingMore := func(access) {}
	patHasRoles := func(a access) {
		require.NoError(a.t, givesPat("viewer")(a, a.openplan(), "olive"))
		require.NoError(a.t, givesPatOnThePlatform("viewer")(a, a.openplan(), "ada"))
	}
	cases := map[string]struct {
		arrange func(access)
		change  change
	}{
		"a role given on a stack":                  {nothingMore, givesPat("viewer")},
		"a role changed on a stack":                {patHasRoles, givesPat("operator")},
		"a role taken away on a stack":             {patHasRoles, takesPatsRole},
		"a role given on the platform":             {nothingMore, givesPatOnThePlatform("viewer")},
		"a role changed on the platform":           {patHasRoles, givesPatOnThePlatform("editor")},
		"a role taken away on the platform":        {patHasRoles, takesPatsPlatformRole},
		"a stack created":                          {nothingMore, createsStackTwo},
		"a stack deleted":                          {nothingMore, deletesTheStack},
		"a plan approved":                          {planWaits, approvesThePlan},
		"a plan discarded":                         {planWaits, discardsThePlan},
		"an apply started that skips the approval": {nothingMore, startsAnApplyThatSkipsApproval},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			tc.arrange(a)
			a.exec(`alter table security_audit_log rename to security_audit_log_gone`)
			before := a.saved()

			err := tc.change(a, a.openplan(), "ada")

			require.ErrorContains(t, err, "security_audit_log")
			assert.Equal(t, before, a.saved())
		})
	}
}

// @openspec backend/audit/trail#the-change-cant-be-made
func TestAChangeThatFailsLeavesNothingInTheTrail(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		arrange func(access)
		change  change
	}{
		// OpenFGA refuses to write the creator's role: it is there already.
		"a stack whose owner can't be saved": {
			func(a access) {
				require.NoError(a.t, a.auth.Grant(a.t.Context(), a.grant("ada", stackTwoObject(a.t), authorization.RelationOwner)))
			}, createsStackTwo,
		},
		"a discard that comes after the apply began": {
			func(a access) {
				a.planWaits()
				a.exec(`update template_runs set status = 'running' where id = $1`, waitingRun)
			}, discardsThePlan,
		},
		// Without its queue's specs, the store refuses the apply's work.
		"an approval whose apply can't be queued": {
			access.planWaits, func(a access, service *app.Service, sub string) error {
				service.Work = a.store
				return approvesThePlan(a, service, sub)
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			tc.arrange(a)

			require.Error(t, tc.change(a, a.openplan(), "ada"))

			assert.Empty(t, a.recorded())
		})
	}
}
