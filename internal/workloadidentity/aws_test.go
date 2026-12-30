package workloadidentity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

const (
	runRole   = "arn:aws:iam::123456789012:role/run"
	planRole  = "arn:aws:iam::123456789012:role/plan"
	applyRole = "arn:aws:iam::123456789012:role/apply"
)

func TestAWSAuthIsOffWhenUnsetOrFalse(t *testing.T) {
	for name, environment := range map[string]map[string]string{
		"unset": {"OPENPLAN_AWS_RUN_ROLE_ARN": runRole},
		"false": {"OPENPLAN_AWS_PROVIDER_AUTH": "false", "OPENPLAN_AWS_RUN_ROLE_ARN": runRole},
	} {
		t.Run(name, func(t *testing.T) {
			_, on, err := workloadidentity.AWSRoleFor(environment, domain.RunPhasePlan)

			require.NoError(t, err)
			assert.False(t, on)
		})
	}
}

// @openspec ui/cloud-credentials#a-setting-that-breaks-signing-in
func TestAWSAuthRefusesAValueOtherThanTrueOrFalse(t *testing.T) {
	_, _, err := workloadidentity.AWSRoleFor(map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "yes"}, domain.RunPhasePlan)

	assert.EqualError(t, err, "OPENPLAN_AWS_PROVIDER_AUTH is neither true nor false: set it to one of them")
}

// @openspec ui/cloud-credentials#one-role-for-both-and-one-for-plans-or-applies-alone
func TestThePhaseRoleWinsOverTheRunRole(t *testing.T) {
	environment := map[string]string{
		"OPENPLAN_AWS_PROVIDER_AUTH":  "true",
		"OPENPLAN_AWS_RUN_ROLE_ARN":   runRole,
		"OPENPLAN_AWS_PLAN_ROLE_ARN":  planRole,
		"OPENPLAN_AWS_APPLY_ROLE_ARN": applyRole,
	}
	for phase, want := range map[domain.RunPhase]string{domain.RunPhasePlan: planRole, domain.RunPhaseApply: applyRole} {
		t.Run(string(phase), func(t *testing.T) {
			role, on, err := workloadidentity.AWSRoleFor(environment, phase)

			require.NoError(t, err)
			assert.True(t, on)
			assert.Equal(t, want, role.ARN)
		})
	}
}

func TestTheRunRoleCoversAPhaseWithNoRoleOfItsOwn(t *testing.T) {
	environment := map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "true", "OPENPLAN_AWS_RUN_ROLE_ARN": runRole}
	for _, phase := range []domain.RunPhase{domain.RunPhasePlan, domain.RunPhaseApply} {
		t.Run(string(phase), func(t *testing.T) {
			role, _, err := workloadidentity.AWSRoleFor(environment, phase)

			require.NoError(t, err)
			assert.Equal(t, runRole, role.ARN)
		})
	}
}

func TestAWSAuthWithNoRoleNamesTheVariablesToSet(t *testing.T) {
	_, _, err := workloadidentity.AWSRoleFor(map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "true"}, domain.RunPhasePlan)

	assert.EqualError(t, err, "OPENPLAN_AWS_PROVIDER_AUTH is true but no role is set for the plan phase: set OPENPLAN_AWS_PLAN_ROLE_ARN or OPENPLAN_AWS_RUN_ROLE_ARN")
}

func TestTheAudienceDefaultsToSTS(t *testing.T) {
	role, _, err := workloadidentity.AWSRoleFor(map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "true", "OPENPLAN_AWS_RUN_ROLE_ARN": runRole}, domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "sts.amazonaws.com", role.Audience)
}

func TestTheAudienceVariableOverridesIt(t *testing.T) {
	role, _, err := workloadidentity.AWSRoleFor(map[string]string{
		"OPENPLAN_AWS_PROVIDER_AUTH":              "true",
		"OPENPLAN_AWS_RUN_ROLE_ARN":               runRole,
		"OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE": "aws.workload.identity",
	}, domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "aws.workload.identity", role.Audience)
}

// The owner's call (2026-12-08): a key beside the role is the person's choice,
// so the run goes ahead and the AWS SDK, which reads keys first, uses the key.
func TestAStaticKeyBesideTheRoleDoesNotRefuseTheRun(t *testing.T) {
	environment := map[string]string{
		"OPENPLAN_AWS_PROVIDER_AUTH": "true",
		"OPENPLAN_AWS_PLAN_ROLE_ARN": planRole,
		"AWS_ACCESS_KEY_ID":          "AKIAEXAMPLE",
	}

	role, on, err := workloadidentity.AWSRoleFor(environment, domain.RunPhasePlan)

	require.NoError(t, err)
	assert.True(t, on)
	assert.Equal(t, workloadidentity.AWSRole{ARN: "arn:aws:iam::123456789012:role/plan", Audience: "sts.amazonaws.com"}, role)
}

func TestAWSAuthWithNoApplyRoleNamesTheApplyVariable(t *testing.T) {
	_, _, err := workloadidentity.AWSRoleFor(map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "true"}, domain.RunPhaseApply)

	assert.EqualError(t, err, "OPENPLAN_AWS_PROVIDER_AUTH is true but no role is set for the apply phase: set OPENPLAN_AWS_APPLY_ROLE_ARN or OPENPLAN_AWS_RUN_ROLE_ARN")
}

func TestAConnectedConnectionTurnsAWSAuthOnWithItsRoles(t *testing.T) {
	connection := domain.AWSConnection{
		AccountID: "111111111111", Status: domain.AWSConnectionConnected,
		PlanRoleName: "openplan-web-1a2b3c4d-plan", ApplyRoleName: "openplan-web-1a2b3c4d-apply",
	}

	assert.Equal(t, map[string]string{
		"OPENPLAN_AWS_PROVIDER_AUTH":              "true",
		"OPENPLAN_AWS_PLAN_ROLE_ARN":              "arn:aws:iam::111111111111:role/openplan-web-1a2b3c4d-plan",
		"OPENPLAN_AWS_APPLY_ROLE_ARN":             "arn:aws:iam::111111111111:role/openplan-web-1a2b3c4d-apply",
		"OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE": "sts.amazonaws.com",
	}, workloadidentity.ConnectionEnvironment(connection))
}

func TestAWaitingConnectionContributesNothing(t *testing.T) {
	connection := domain.AWSConnection{AccountID: "111111111111", Status: domain.AWSConnectionWaiting, PlanRoleName: "p", ApplyRoleName: "a"}

	assert.Empty(t, workloadidentity.ConnectionEnvironment(connection))
}
