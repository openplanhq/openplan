package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

func TestAnAccountIDKeepsOnlyItsDigits(t *testing.T) {
	// The console shows 1234-5678-9012; people paste it that way, or with
	// the spaces around a copied value.
	for _, raw := range []string{"1234-5678-9012", " 123456789012 ", "1234 5678 9012"} {
		t.Run(raw, func(t *testing.T) {
			got, err := domain.NormalizeAWSAccountID(raw)

			require.NoError(t, err)
			assert.Equal(t, "123456789012", got)
		})
	}
}

func TestAnAccountIDThatIsNotTwelveDigitsIsRefused(t *testing.T) {
	for _, raw := range []string{"12345678901", "1234567890123", "12345678901a", ""} {
		t.Run(raw, func(t *testing.T) {
			_, err := domain.NormalizeAWSAccountID(raw)

			assert.Error(t, err)
		})
	}
}

// @openspec ui/cloud-credentials#a-line-that-isnt-a-policy
func TestAPolicyARNMustNameAPolicy(t *testing.T) {
	for _, arn := range []string{
		"arn:aws:iam::aws:policy/ReadOnlyAccess",
		"arn:aws:iam::123456789012:policy/deploy",
		"arn:aws:iam::123456789012:policy/team/deploy-v2",
	} {
		t.Run(arn, func(t *testing.T) {
			assert.NoError(t, domain.ValidateAWSPolicyARN(arn))
		})
	}
	for _, arn := range []string{
		"arn:aws:iam::123456789012:role/deploy",
		"ReadOnlyAccess",
		"arn:aws:iam::12345:policy/deploy",
		// CloudFormation's list parameter splits on commas, which IAM
		// allows in a policy name.
		"arn:aws:iam::123456789012:policy/deploy,staging",
		"",
	} {
		t.Run("refused "+arn, func(t *testing.T) {
			assert.Error(t, domain.ValidateAWSPolicyARN(arn))
		})
	}
}

func TestARoleARNIsBuiltFromTheAccountAndTheRoleName(t *testing.T) {
	connection := domain.AWSConnection{AccountID: "123456789012", PlanRoleName: "openplan-web-1a2b3c4d-plan", ApplyRoleName: "openplan-web-1a2b3c4d-apply"}

	assert.Equal(t, "arn:aws:iam::123456789012:role/openplan-web-1a2b3c4d-plan", connection.PlanRoleARN())
	assert.Equal(t, "arn:aws:iam::123456789012:role/openplan-web-1a2b3c4d-apply", connection.ApplyRoleARN())
}
