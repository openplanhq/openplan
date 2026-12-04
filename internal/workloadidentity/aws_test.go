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

func TestAWSAuthRefusesAValueOtherThanTrueOrFalse(t *testing.T) {
	_, _, err := workloadidentity.AWSRoleFor(map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "yes"}, domain.RunPhasePlan)

	assert.EqualError(t, err, `OPENPLAN_AWS_PROVIDER_AUTH is "yes"; set it to true or false`)
}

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

func TestAWSAuthRefusesAnAWSCredentialTheSDKWouldUseInstead(t *testing.T) {
	// The SDK's own fallbacks count: AWS_ACCESS_KEY and AWS_SECRET_KEY for the
	// key, AWS_DEFAULT_PROFILE for the profile.
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_DEFAULT_PROFILE"} {
		t.Run(name, func(t *testing.T) {
			environment := map[string]string{
				"OPENPLAN_AWS_PROVIDER_AUTH": "true",
				"OPENPLAN_AWS_RUN_ROLE_ARN":  runRole,
				name:                         "left over",
			}

			_, _, err := workloadidentity.AWSRoleFor(environment, domain.RunPhasePlan)

			assert.EqualError(t, err, "OPENPLAN_AWS_PROVIDER_AUTH is true but "+name+" is also set, and the AWS SDK would use it instead of the role: remove it from this install's Environment and its stack's")
		})
	}
}

func TestAWSAuthWithNoApplyRoleNamesTheApplyVariable(t *testing.T) {
	_, _, err := workloadidentity.AWSRoleFor(map[string]string{"OPENPLAN_AWS_PROVIDER_AUTH": "true"}, domain.RunPhaseApply)

	assert.EqualError(t, err, "OPENPLAN_AWS_PROVIDER_AUTH is true but no role is set for the apply phase: set OPENPLAN_AWS_APPLY_ROLE_ARN or OPENPLAN_AWS_RUN_ROLE_ARN")
}
