package workloadidentity

import (
	"fmt"

	"github.com/vishu42/openplan/internal/domain"
)

// The Environment variables that turn AWS workload identity on for an
// install. They copy HCP Terraform's TFC_AWS_* scheme under openplan's prefix,
// so a team moving from it recognises them.
const (
	AWSProviderAuthVariable = "OPENPLAN_AWS_PROVIDER_AUTH"
	AWSRunRoleVariable      = "OPENPLAN_AWS_RUN_ROLE_ARN"
	AWSPlanRoleVariable     = "OPENPLAN_AWS_PLAN_ROLE_ARN"
	AWSApplyRoleVariable    = "OPENPLAN_AWS_APPLY_ROLE_ARN"
	AWSAudienceVariable     = "OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE"

	// DefaultAWSAudience is what EKS uses; AWS accepts whatever audience the
	// platform team registers, so it only has to be the same on both sides.
	DefaultAWSAudience = "sts.amazonaws.com"

	// AWSTokenFileVariable is where the AWS SDKs look for a web identity
	// token, in every provider and in the S3 state backend alike.
	AWSTokenFileVariable = "AWS_WEB_IDENTITY_TOKEN_FILE" //nolint:gosec // a variable name, not a credential
	// AWSRoleVariable and AWSSessionNameVariable are the role the SDKs
	// assume with that token and the session they name, which openplan sets
	// beside it.
	AWSRoleVariable        = "AWS_ROLE_ARN"
	AWSSessionNameVariable = "AWS_ROLE_SESSION_NAME"
)

// AWSRole is the role a run's phase assumes, and the audience its token is
// addressed to.
type AWSRole struct {
	ARN      string
	Audience string
}

// AWSRoleFor reads an install's Environment and says whether AWS workload
// identity is on and, if so, which role phase assumes: its own role when
// set, else the run role. A phase with no role is an error rather than off,
// because the person asked for it and a run without credentials would fail
// later, deep in the provider, saying nothing about why. A static AWS key in
// the same Environment doesn't stop it: the AWS SDK reads keys before the
// token, so the key wins and the run has the key's rights (owner, 2026-12-08).
func AWSRoleFor(environment map[string]string, phase domain.RunPhase) (AWSRole, bool, error) {
	switch environment[AWSProviderAuthVariable] {
	case "", "false":
		return AWSRole{}, false, nil
	case "true":
	default:
		// Names the entry, never its value: it may be kept as a secret.
		return AWSRole{}, false, fmt.Errorf("%s is neither true nor false: set it to one of them", AWSProviderAuthVariable)
	}
	phaseVariable := AWSPlanRoleVariable
	if phase == domain.RunPhaseApply {
		phaseVariable = AWSApplyRoleVariable
	}
	arn := environment[phaseVariable]
	if arn == "" {
		arn = environment[AWSRunRoleVariable]
	}
	if arn == "" {
		return AWSRole{}, false, fmt.Errorf("%s is true but no role is set for the %s phase: set %s or %s", AWSProviderAuthVariable, phase, phaseVariable, AWSRunRoleVariable)
	}
	audience := environment[AWSAudienceVariable]
	if audience == "" {
		audience = DefaultAWSAudience
	}
	return AWSRole{ARN: arn, Audience: audience}, true, nil
}

// ConnectionEnvironment is what a connected AWS connection puts in its
// scope's runs: workload identity on, with its two roles and the audience
// they trust (Connect AWS always trusts the default). The run path reads
// them as it reads the same variables set by hand, so a connection is the
// manual setup, filled in. A waiting connection puts nothing: nobody has
// said its roles exist.
func ConnectionEnvironment(connection domain.AWSConnection) map[string]string {
	if connection.Status != domain.AWSConnectionConnected {
		return nil
	}
	return map[string]string{
		AWSProviderAuthVariable: "true",
		AWSPlanRoleVariable:     connection.PlanRoleARN(),
		AWSApplyRoleVariable:    connection.ApplyRoleARN(),
		AWSAudienceVariable:     DefaultAWSAudience,
	}
}
