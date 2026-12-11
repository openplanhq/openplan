package activities_test

import (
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

func TestAStackConnectionSignsAPlanInAsItsPlanRole(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::111111111111:role/openplan-web-1a2b3c4d-plan", credentials.Environment["AWS_ROLE_ARN"])
	assert.NotNil(t, credentials.IdentityToken)
}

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

func TestTheStacksOwnPlanRoleBeatsTheStacksConnection(t *testing.T) {
	f := newCredentialsFixture(t)
	f.db.stackConnection = connection("111111111111", domain.AWSConnectionConnected)
	f.stack("OPENPLAN_AWS_PLAN_ROLE_ARN", "arn:aws:iam::111111111111:role/set-by-hand", false)

	credentials, err := f.sealPhase(domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "arn:aws:iam::111111111111:role/set-by-hand", credentials.Environment["AWS_ROLE_ARN"])
}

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
