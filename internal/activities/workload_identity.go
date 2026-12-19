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

// StackTemplateReader reads the install a run's token names.
type StackTemplateReader interface {
	GetStackTemplate(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error)
}

// tokenSkew is added to a token's lifetime so a clock a little behind the
// cloud's doesn't expire it before the command's budget runs out.
const tokenSkew = time.Minute

// WithWorkloadIdentity mints workload identity tokens with issuer, whose
// signing key never leaves the api process, for the installs that turn it on.
// A nil issuer is no issuer: the api has none without a credential key.
func (activities *ControlActivities) WithWorkloadIdentity(issuer *workloadidentity.Issuer) *ControlActivities {
	if issuer != nil {
		activities.identity = issuer
	}
	return activities
}

// attachWorkloadIdentity adds an AWS workload identity token, and the
// variables that point the AWS SDK at it, to credentials when the install's
// Environment turns it on.
//
// The token is minted here, per command, rather than once per run: it then
// names the phase the command runs in and lives exactly as long as the
// command may, which an apply approved a day after its plan needs (and
// which holds only while a Terraform command is never retried: see
// terraformRetryPolicy). The role
// ARN and session name are not secrets, and an AWS error naming the role is
// useless with it redacted, so they are plain.
func (activities *ControlActivities) attachWorkloadIdentity(ctx context.Context, input domain.SealRunCredentialsActivityInput, credentials *domain.RunCredentials) error {
	role, on, err := workloadidentity.AWSRoleFor(credentials.Environment, input.Phase)
	if err != nil || !on {
		return err
	}
	// A seal recorded before workload identity names neither. AWSRoleFor reads
	// any phase but apply as plan, a token naming no phase matches no trust
	// policy, and one with no budget would expire mid-command: refused.
	if !input.Phase.Valid() || input.TokenLifetime <= 0 {
		return errors.New("workload identity needs the run's phase and command budget, and this seal is from before them: start the run again")
	}
	// Unreachable when wired as cmd/api wires it: without a credential key the
	// Environment fails to decrypt first, and with one the api has an issuer
	// or doesn't start. So this names no cause.
	if activities.identity == nil {
		return errors.New(workloadidentity.AWSProviderAuthVariable + " is true but this openplan has no workload identity issuer")
	}
	install, err := activities.store.GetStackTemplate(ctx, input.TenantID, input.StackTemplateID)
	if err != nil {
		return fmt.Errorf("read the install a workload identity token names: %w", err)
	}
	token, err := activities.identity.Mint(workloadidentity.Token{
		Subject:  workloadidentity.Subject(install.StackID, install.ID, input.Phase),
		Audience: role.Audience,
		Lifetime: input.TokenLifetime + tokenSkew,
		RunID:    input.RunID,
		Phase:    input.Phase,
	})
	if err != nil {
		return err
	}
	credentials.Environment[workloadidentity.AWSRoleVariable] = role.ARN
	credentials.Environment[workloadidentity.AWSSessionNameVariable] = string(input.RunID)
	for _, name := range []string{workloadidentity.AWSRoleVariable, workloadidentity.AWSSessionNameVariable} {
		if !slices.Contains(credentials.Plain, name) {
			credentials.Plain = append(credentials.Plain, name)
		}
	}
	slices.Sort(credentials.Plain)
	credentials.IdentityToken = &domain.IdentityToken{Value: token, FileVariable: workloadidentity.AWSTokenFileVariable}
	return nil
}
