package activities_test

import (
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/runseal"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// With AWS workload identity on, every Terraform command's sealed
// credentials carry a token minted for its install and phase, and the AWS
// variables that point the SDK at it.

const (
	planRole  = "arn:aws:iam::123456789012:role/plan"
	applyRole = "arn:aws:iam::123456789012:role/apply"
)

var mintClock = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func mintingIssuer(t *testing.T) *workloadidentity.Issuer {
	t.Helper()
	key, err := workloadidentity.GenerateSigningKey()
	require.NoError(t, err)
	issuer, err := workloadidentity.NewIssuer("https://openplan.example.com/oidc", []string{key}, func() time.Time { return mintClock })
	require.NoError(t, err)
	return issuer
}

// awsInstall is an install whose stack turns AWS workload identity on with a
// plan and an apply role.
func awsInstall(t *testing.T) *credentialsFixture {
	t.Helper()
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_PROVIDER_AUTH", "true", false)
	f.stack("OPENPLAN_AWS_PLAN_ROLE_ARN", planRole, false)
	f.stack("OPENPLAN_AWS_APPLY_ROLE_ARN", applyRole, false)
	return f
}

// tokenClaims verifies a sealed token against the issuer's published keys, as
// STS would, and returns it.
func tokenClaims(t *testing.T, issuer *workloadidentity.Issuer, raw string) jwt.Token {
	t.Helper()
	body, err := issuer.JWKS()
	require.NoError(t, err)
	keys, err := jwk.Parse(body)
	require.NoError(t, err)
	token, err := jwt.ParseString(raw, jwt.WithKeySet(keys), jwt.WithClock(jwt.ClockFunc(func() time.Time { return mintClock })))
	require.NoError(t, err)
	return token
}

func TestSealedCredentialsCarryATokenForThePlanRole(t *testing.T) {
	f := awsInstall(t)
	issuer := mintingIssuer(t)

	credentials, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(issuer),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	require.NoError(t, err)
	assert.Equal(t, planRole, credentials.Environment["AWS_ROLE_ARN"])
	assert.Equal(t, "run-1", credentials.Environment["AWS_ROLE_SESSION_NAME"])
	require.NotNil(t, credentials.IdentityToken)
	assert.Equal(t, "AWS_WEB_IDENTITY_TOKEN_FILE", credentials.IdentityToken.FileVariable)
	token := tokenClaims(t, issuer, credentials.IdentityToken.Value)
	sub, _ := token.Subject()
	aud, _ := token.Audience()
	exp, _ := token.Expiration()
	assert.Equal(t, "stack:stack-1:install:stack-template-1:phase:plan", sub)
	assert.Equal(t, []string{"sts.amazonaws.com"}, aud)
	// 10:00 plus the 45-minute command budget plus a minute of skew.
	assert.Equal(t, time.Date(2026, 12, 4, 10, 46, 0, 0, time.UTC), exp.UTC())
}

func TestTheApplyPhaseGetsTheApplyRoleAndSubject(t *testing.T) {
	f := awsInstall(t)
	issuer := mintingIssuer(t)

	credentials, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(issuer),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhaseApply, TokenLifetime: 45 * time.Minute})

	require.NoError(t, err)
	assert.Equal(t, applyRole, credentials.Environment["AWS_ROLE_ARN"])
	sub, _ := tokenClaims(t, issuer, credentials.IdentityToken.Value).Subject()
	assert.Equal(t, "stack:stack-1:install:stack-template-1:phase:apply", sub)
}

func TestSealedCredentialsCarryNoTokenWhenAWSAuthIsOff(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("AWS_REGION", "eu-west-1", false)

	credentials, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(mintingIssuer(t)),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	require.NoError(t, err)
	assert.Nil(t, credentials.IdentityToken)
	assert.NotContains(t, credentials.Environment, "AWS_ROLE_ARN")
}

// The role and the session name are not secrets, and an AWS error that names
// the role is no use to anyone with the role redacted out of it.
func TestTheRoleAndSessionNameReachTheLogUnredacted(t *testing.T) {
	f := awsInstall(t)

	credentials, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(mintingIssuer(t)),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	require.NoError(t, err)
	assert.Contains(t, credentials.Plain, "AWS_ROLE_ARN")
	assert.Contains(t, credentials.Plain, "AWS_ROLE_SESSION_NAME")
}

// Without CREDENTIAL_ENCRYPTION_KEY the run fails sooner, decrypting its
// Environment; with it the api has an issuer or refuses to start. So no
// issuer here is a wiring fault, and the message presumes no cause.
func TestAWSAuthWithoutAnIssuerFailsTheCommand(t *testing.T) {
	f := awsInstall(t)
	var none *workloadidentity.Issuer

	_, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(none),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	assert.ErrorContains(t, err, "OPENPLAN_AWS_PROVIDER_AUTH is true but this openplan has no workload identity issuer")
}

// The entry may be kept as a secret, so the reason a run failed names it and
// not what it holds.
// @openspec backend/environment/handling#a-switch-that-is-neither-true-nor-false
func TestASwitchThatIsNeitherTrueNorFalseIsNamedWithoutItsValue(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_PROVIDER_AUTH", "hunter2", true)

	_, err := f.sealPhase(domain.RunPhasePlan)

	require.ErrorContains(t, err, "OPENPLAN_AWS_PROVIDER_AUTH")
	assert.NotContains(t, err.Error(), "hunter2")
}

// A failed read must stop the mint: a token naming no stack or install,
// stack::install::phase:plan, matches a wildcard trust policy.
func TestAWSAuthFailsWhenTheInstallCannotBeRead(t *testing.T) {
	f := awsInstall(t)
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate(domain.RunKeyID(tenant, run))
	require.NoError(t, err)

	_, err = activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(mintingIssuer(t)).SealRunCredentials(t.Context(),
		domain.SealRunCredentialsActivityInput{TenantID: tenant, StackTemplateID: "stack-template-gone", RunID: run, PublicKey: publicKey, Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	assert.ErrorIs(t, err, app.ErrNotFound)
	assert.ErrorContains(t, err, "read the install a workload identity token names")
}

func TestAWSAuthWithNoRoleFailsTheCommand(t *testing.T) {
	f := newCredentialsFixture(t)
	f.stack("OPENPLAN_AWS_PROVIDER_AUTH", "true", false)

	_, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(mintingIssuer(t)),
		domain.SealRunCredentialsActivityInput{Phase: domain.RunPhasePlan, TokenLifetime: 45 * time.Minute})

	assert.ErrorContains(t, err, "no role is set for the plan phase")
}

// A seal from a workflow older than workload identity names no phase and no
// budget; any guess would mint a token no trust policy expects, or one that
// expires mid-command.
func TestAWSAuthRefusesASealFromBeforeWorkloadIdentity(t *testing.T) {
	for name, input := range map[string]domain.SealRunCredentialsActivityInput{
		"no phase":  {TokenLifetime: 45 * time.Minute},
		"no budget": {Phase: domain.RunPhasePlan},
	} {
		t.Run(name, func(t *testing.T) {
			f := awsInstall(t)

			_, err := f.sealWith(activities.NewControlActivities(f.db, nil, nil).WithWorkloadIdentity(mintingIssuer(t)), input)

			assert.ErrorContains(t, err, "workload identity needs the run's phase and command budget, and this seal is from before them: start the run again")
		})
	}
}
