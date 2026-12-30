package activities_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/domain"
)

// A connected AWS connection signs its scope's runs in with its roles,
// beneath whatever the Environment of that scope sets by hand (#846).

// connection is a connection to account with the names Connect AWS gives
// the stack "web".
func connection(account string, status domain.AWSConnectionStatus) *domain.AWSConnection {
	return &domain.AWSConnection{
		AccountID: account, Status: status,
		PlanRoleName: "openplan-web-1a2b3c4d-plan", ApplyRoleName: "openplan-web-1a2b3c4d-apply",
	}
}

// sealPhase seals the install's credentials for one phase, with an issuer, as
// a run's command does.
func (f *credentialsFixture) sealPhase(phase domain.RunPhase) (domain.RunCredentials, error) {
	f.t.Helper()
	return f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(mintingIssuer(f.t)),
		domain.SealRunCredentialsActivityInput{Phase: phase, TokenLifetime: 45 * time.Minute})
}

// @openspec ui/cloud-credentials#saying-they-are-created
func TestAStackConnectionSignsAPlanInAsItsPlanRole(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::111111111111:role/openplan-web-1a2b3c4d-plan", credentials.Environment["AWS_ROLE_ARN"])
	assert.NotNil(t, credentials.IdentityToken)
}

// @openspec ui/cloud-credentials#saying-they-are-created
func TestAStackConnectionSignsAnApplyInAsItsApplyRole(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)

	credentials, err := f.sealPhase(domain.RunPhaseApply)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::111111111111:role/openplan-web-1a2b3c4d-apply", credentials.Environment["AWS_ROLE_ARN"])
}

// Role ARNs are no secret, and an AWS error naming the role is useless with
// it redacted.
func TestAConnectionsSettingsArePlain(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Subset(t, credentials.Plain, []string{"OPENPLAN_AWS_APPLY_ROLE_ARN", "OPENPLAN_AWS_PLAN_ROLE_ARN", "OPENPLAN_AWS_PROVIDER_AUTH"})
}

// @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
func TestTheTemplatesOwnPlanRoleBeatsTheStacksConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.template("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/set-by-hand", false)

	plan, err := f.sealPhase(domain.RunPhasePlan)
	require.NoError(t, err)
	apply, err := f.sealPhase(domain.RunPhaseApply)
	require.NoError(t, err)

	assert.Equal(t, "arn:aws:iam::111111111111:role/set-by-hand", plan.Environment["AWS_ROLE_ARN"])
	assert.Equal(t, "arn:aws:iam::111111111111:role/openplan-web-1a2b3c4d-apply", apply.Environment["AWS_ROLE_ARN"], "apply still comes from the connection")
}

// @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
func TestTheStacksOwnPlanRoleBeatsTheStacksConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.stack("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/set-by-hand", false)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::111111111111:role/set-by-hand", credentials.Environment["AWS_ROLE_ARN"])
}

// @openspec ui/cloud-credentials#a-template-with-its-own
func TestATemplateConnectionBeatsTheStacksEnvironmentAndConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.stack("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/set-by-hand", false)
	f.db.templateConnection = connection("222222222222", domain.AWSConnectionConnected)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::222222222222:role/openplan-web-1a2b3c4d-plan", credentials.Environment["AWS_ROLE_ARN"])
}

// The store reads connected connections only; this is the second line, for
// a waiting one that reaches the activity anyway.
// @openspec ui/cloud-credentials#runs-in-the-meantime
func TestAWaitingConnectionSignsNoRunIn(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionWaiting)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Empty(t, credentials.Environment)
	assert.Nil(t, credentials.IdentityToken)
}

// A static key wins over the role by the SDK's own order (owner,
// 2026-12-08); openplan still hands the run its role and token.
func TestAStaticKeyBesideAConnectionStillGetsAToken(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.stack("AWS_ACCESS_KEY_ID", "AKIAEXAMPLE", true)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "AKIAEXAMPLE", credentials.Environment["AWS_ACCESS_KEY_ID"])
	assert.NotNil(t, credentials.IdentityToken)
}

// A hand-set run role means one role for both phases; the phase roles a
// connection beneath it brings would otherwise win (AWSRoleFor prefers a
// phase's own role) and sign the run in to another account.
func TestTheTemplatesOwnRunRoleBeatsTheStacksConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.template("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::999999999999:role/set-by-hand", false)

	plan, err := f.sealPhase(domain.RunPhasePlan)
	require.NoError(t, err)
	apply, err := f.sealPhase(domain.RunPhaseApply)
	require.NoError(t, err)

	assert.Equal(t, "arn:aws:iam::999999999999:role/set-by-hand", plan.Environment["AWS_ROLE_ARN"])
	assert.Equal(t, "arn:aws:iam::999999999999:role/set-by-hand", apply.Environment["AWS_ROLE_ARN"])
}

// @openspec ui/cloud-credentials#roles-set-by-hand-on-a-stack
func TestTheStacksOwnRunRoleBeatsTheStacksConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.stack("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::999999999999:role/set-by-hand", false)

	credentials, err := f.sealPhase(domain.RunPhaseApply)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::999999999999:role/set-by-hand", credentials.Environment["AWS_ROLE_ARN"])
}

// A connection's roles trust the audience Connect AWS sets, so a stack's
// hand-set audience must not reach the tokens of a template connection
// above it.
func TestATemplateConnectionsTokenCarriesTheAudienceItsRolesTrust(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE", "custom-audience", false)
	f.db.templateConnection = connection("222222222222", domain.AWSConnectionConnected)
	issuer := mintingIssuer(t)

	credentials, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(issuer),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	require.NoError(t, err)
	audience, _ := tokenClaims(t, issuer, credentials.IdentityToken.Value).Audience()
	assert.Equal(t, []string{"sts.amazonaws.com"}, audience)
}

func TestAHandSetRoleMarkedSensitiveStaysSensitiveOverAConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.template("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/set-by-hand", true)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.NotContains(t, credentials.Plain, "OPENPLAN_AWS_PLAN_ROLE_ARN")
}

// Failing closed: a run that couldn't read its connections must not go on
// without them, where the provider would fall back to whatever credentials
// the sandbox can find.
func TestARunWhoseConnectionsCannotBeReadIsNotSealed(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.connectionsErr = errors.New("connection refused")

	_, err := f.sealPhase(domain.RunPhasePlan)

	assert.ErrorContains(t, err, "connection refused")
}

// The run role clears only what lies beneath it: a phase role set by hand
// beside it keeps its phase.
// @openspec ui/cloud-credentials#two-roles-in-one-environment
func TestAHandSetPlanRoleKeepsItsPhaseBesideAHandSetRunRole(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.template("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::999999999999:role/hand-plan", false)
	f.template("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::999999999999:role/hand-run", false)

	plan, err := f.sealPhase(domain.RunPhasePlan)
	require.NoError(t, err)
	apply, err := f.sealPhase(domain.RunPhaseApply)
	require.NoError(t, err)

	assert.Equal(t, "arn:aws:iam::999999999999:role/hand-plan", plan.Environment["AWS_ROLE_ARN"])
	assert.Equal(t, "arn:aws:iam::999999999999:role/hand-run", apply.Environment["AWS_ROLE_ARN"])
}

// A stack's hand-set run role lies beneath a template connection, so the
// template's own connection wins there.
// @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
func TestATemplateConnectionBeatsTheStacksHandSetRunRole(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::999999999999:role/hand-run", false)
	f.db.templateConnection = connection("222222222222", domain.AWSConnectionConnected)

	credentials, err := f.sealPhase(domain.RunPhaseApply)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::222222222222:role/openplan-web-1a2b3c4d-apply", credentials.Environment["AWS_ROLE_ARN"])
}

// @openspec ui/cloud-credentials#one-role-for-both-set-on-the-template
func TestTheTemplatesOwnRunRoleBeatsTheStacksPhaseRoles(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_PROVIDER_AUTH", "true", false)
	f.stack("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/stack-plan", false)
	f.stack("OPENPLAN_AWS_APPLY_ROLE_ARN", "arn:aws:iam::111111111111:role/stack-apply", false)
	f.template("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::222222222222:role/template-both", false)

	plan, err := f.sealPhase(domain.RunPhasePlan)
	require.NoError(t, err)
	apply, err := f.sealPhase(domain.RunPhaseApply)
	require.NoError(t, err)

	assert.Equal(t, "arn:aws:iam::222222222222:role/template-both", plan.Environment["AWS_ROLE_ARN"])
	assert.Equal(t, "arn:aws:iam::222222222222:role/template-both", apply.Environment["AWS_ROLE_ARN"])
}

// The other way round nothing is cleared: a template that names a role for
// one phase says nothing about the other, which keeps the stack's.
// @openspec ui/cloud-credentials#a-role-for-plans-or-applies-alone
func TestTheTemplatesRoleForOnePhaseLeavesTheOtherToTheStacksRunRole(t *testing.T) {
	for variable, phase := range map[string]struct{ own, other domain.RunPhase }{
		"OPENPLAN_AWS_PLAN_ROLE_ARN":  {own: domain.RunPhasePlan, other: domain.RunPhaseApply},
		"OPENPLAN_AWS_APPLY_ROLE_ARN": {own: domain.RunPhaseApply, other: domain.RunPhasePlan},
	} {
		t.Run(variable, func(t *testing.T) {
			f := newCredentialsFixture(t)
			f.stack("OPENPLAN_AWS_PROVIDER_AUTH", "true", false)
			f.stack("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::111111111111:role/stack-both", false)
			f.template(variable, "arn:aws:iam::222222222222:role/template-one", false)

			own, err := f.sealPhase(phase.own)
			require.NoError(t, err)
			other, err := f.sealPhase(phase.other)
			require.NoError(t, err)

			assert.Equal(t, "arn:aws:iam::222222222222:role/template-one", own.Environment["AWS_ROLE_ARN"])
			assert.Equal(t, "arn:aws:iam::111111111111:role/stack-both", other.Environment["AWS_ROLE_ARN"])
		})
	}
}

// @openspec backend/environment/handling#an-aws-role-of-the-templates-own
func TestARunIsNotGivenTheStacksPhaseRolesThatItsTemplatesRunRoleReplaces(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/stack-plan", false)
	f.stack("OPENPLAN_AWS_APPLY_ROLE_ARN", "arn:aws:iam::111111111111:role/stack-apply", false)
	f.template("OPENPLAN_AWS_RUN_ROLE_ARN", "arn:aws:iam::222222222222:role/template-both", false)

	credentials, err := f.seal()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"OPENPLAN_AWS_RUN_ROLE_ARN": "arn:aws:iam::222222222222:role/template-both"}, credentials.Environment)
}

// @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
func TestTheTemplatesOwnRoleBeatsItsOwnConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.templateConnection = connection("222222222222", domain.AWSConnectionConnected)
	f.template("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::222222222222:role/set-by-hand", false)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::222222222222:role/set-by-hand", credentials.Environment["AWS_ROLE_ARN"])
}
