package activities

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// TokenMinter signs a workload identity token. *workloadidentity.Issuer
// satisfies it; the signing key behind it never leaves the api process.
type TokenMinter interface {
	Mint(workloadidentity.Token) (string, error)
}

// StackTemplateReader reads the install a run's token names.
type StackTemplateReader interface {
	GetStackTemplate(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error)
}

// tokenSkew is added to a token's lifetime so a clock a little behind the
// cloud's doesn't expire it before the command's budget runs out.
const tokenSkew = time.Minute

// WithWorkloadIdentity mints workload identity tokens with minter for the
// installs that turn it on. Without it, a run that asks for one fails saying
// why: an install with no credential key has no signing key.
func (activities *ControlActivities) WithWorkloadIdentity(minter TokenMinter) *ControlActivities {
	activities.identity = minter
	return activities
}

// attachWorkloadIdentity adds an AWS workload identity token, and the
// variables that point the AWS SDK at it, to credentials when the install's
// Environment turns it on.
//
// The token is minted here, per command, rather than once per run: it then
// names the phase the command runs in and lives exactly as long as the
// command may, which an apply approved a day after its plan needs. The role
// ARN and session name are not secrets, and an AWS error naming the role is
// useless with it redacted, so they are plain.
func (activities *ControlActivities) attachWorkloadIdentity(ctx context.Context, input domain.SealRunCredentialsActivityInput, credentials *domain.RunCredentials) error {
	role, on, err := workloadidentity.AWSRoleFor(credentials.Environment, input.Phase)
	if err != nil || !on {
		return err
	}
	// AWSRoleFor reads any phase but apply as plan, and a token naming no
	// phase matches no trust policy, so a seal without one is refused.
	if !input.Phase.Valid() {
		return fmt.Errorf("workload identity needs the run's phase, and this seal names %q: plan the run again", input.Phase)
	}
	if activities.identity == nil {
		return errors.New(workloadidentity.AWSProviderAuthVariable + " is true but this openplan has no workload identity issuer: it needs CREDENTIAL_ENCRYPTION_KEY")
	}
	install, err := activities.store.GetStackTemplate(ctx, input.TenantID, input.StackTemplateID)
	if err != nil {
		return fmt.Errorf("read the install a workload identity token names: %w", err)
	}
	lifetime := input.TokenLifetime
	if lifetime <= 0 {
		lifetime = domain.DefaultTerraformTimeout
	}
	token, err := activities.identity.Mint(workloadidentity.Token{
		Subject:  workloadidentity.Subject(install.StackID, install.ID, input.Phase),
		Audience: role.Audience,
		Lifetime: lifetime + tokenSkew,
		RunID:    input.RunID,
		Phase:    input.Phase,
	})
	if err != nil {
		return err
	}
	credentials.Environment["AWS_ROLE_ARN"] = role.ARN
	credentials.Environment["AWS_ROLE_SESSION_NAME"] = string(input.RunID)
	for _, name := range []string{"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME"} {
		if !slices.Contains(credentials.Plain, name) {
			credentials.Plain = append(credentials.Plain, name)
		}
	}
	slices.Sort(credentials.Plain)
	credentials.IdentityToken = &domain.IdentityToken{Value: token, FileVariable: workloadidentity.AWSTokenFileVariable}
	return nil
}
