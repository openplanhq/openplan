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
)

// awsCredentialsBeforeWebIdentity are what the AWS SDKs' default credential
// chain reads before the web identity token file. Left in an Environment that
// turns workload identity on, any of them would win silently, and plan would
// run with whatever that key may do instead of its read-only role.
// AWS_ACCESS_KEY, AWS_SECRET_KEY and AWS_DEFAULT_PROFILE are the SDK's older
// spellings, which it still reads.
var awsCredentialsBeforeWebIdentity = []string{
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE",
	"AWS_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_DEFAULT_PROFILE",
}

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
// later, deep in the provider, saying nothing about why.
func AWSRoleFor(environment map[string]string, phase domain.RunPhase) (AWSRole, bool, error) {
	switch auth := environment[AWSProviderAuthVariable]; auth {
	case "", "false":
		return AWSRole{}, false, nil
	case "true":
	default:
		return AWSRole{}, false, fmt.Errorf("%s is %q; set it to true or false", AWSProviderAuthVariable, auth)
	}
	for _, name := range awsCredentialsBeforeWebIdentity {
		if environment[name] != "" {
			return AWSRole{}, false, fmt.Errorf("%s is true but %s is also set, and the AWS SDK would use it instead of the role: remove it from this install's Environment and its stack's", AWSProviderAuthVariable, name)
		}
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
