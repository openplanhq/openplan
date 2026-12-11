package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// AWSConnectionID identifies one AWS connection.
type AWSConnectionID ID

// AWSConnectionStatus is where a connection stands. openplan never calls AWS,
// so it can't see the roles: a connection is connected because someone said
// the roles are created, not because openplan checked (#842 is that check).
type AWSConnectionStatus string

const (
	// AWSConnectionWaiting is started in openplan and not yet confirmed: the
	// person may still be creating the CloudFormation stack, or never will.
	// It reaches no run.
	AWSConnectionWaiting AWSConnectionStatus = "waiting"
	// AWSConnectionConnected is confirmed: runs in its scope sign in with
	// its roles, beneath whatever the Environment sets by hand.
	AWSConnectionConnected AWSConnectionStatus = "connected"
)

// AWSConnection is a stack's, or one template's, sign-in to AWS through two
// roles that a CloudFormation stack in the person's account creates. Like a
// Credential, exactly one owner is set: StackID for every template in a
// stack, StackTemplateID for one install alone.
//
// The names are fixed when the connection starts, so renaming the stack
// doesn't move them away from the stack being created in AWS.
type AWSConnection struct {
	ID                     AWSConnectionID
	TenantID               TenantID
	StackID                StackID
	StackTemplateID        StackTemplateID
	AccountID              string
	CloudFormationStack    string
	PlanRoleName           string
	ApplyRoleName          string
	PlanPolicyARNs         []string
	ApplyPolicyARNs        []string
	CreateIdentityProvider bool
	Status                 AWSConnectionStatus
	StartedBy              UserID
	StartedAt              time.Time
	// ConnectedBy and ConnectedAt are empty while waiting.
	ConnectedBy UserID
	ConnectedAt time.Time
}

// PlanRoleARN is the role a plan in this connection's scope assumes.
func (connection AWSConnection) PlanRoleARN() string {
	return roleARN(connection.AccountID, connection.PlanRoleName)
}

// ApplyRoleARN is the role an apply in this connection's scope assumes.
func (connection AWSConnection) ApplyRoleARN() string {
	return roleARN(connection.AccountID, connection.ApplyRoleName)
}

func roleARN(account, role string) string {
	return "arn:aws:iam::" + account + ":role/" + role
}

var (
	awsAccountID = regexp.MustCompile(`^[0-9]{12}$`)
	// A customer-managed policy names its account; an AWS-managed one says
	// "aws". Paths are allowed, as IAM allows them. Commas, which IAM also
	// allows, are not: the template takes the policies as a CloudFormation
	// list, which splits on them.
	awsPolicyARN = regexp.MustCompile(`^arn:aws:iam::(aws|[0-9]{12}):policy/[\w+=.@/-]+$`)

	errAWSAccountID = errors.New("an AWS account ID is 12 digits")
	errAWSPolicyARN = errors.New("not an IAM policy ARN, such as arn:aws:iam::aws:policy/ReadOnlyAccess")
)

// NormalizeAWSAccountID accepts an account ID as people paste it: the AWS
// console shows 1234-5678-9012, and a copied value often carries spaces.
func NormalizeAWSAccountID(raw string) (string, error) {
	account := strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(raw))
	if !awsAccountID.MatchString(account) {
		return "", errAWSAccountID
	}
	return account, nil
}

// ValidateAWSPolicyARN refuses anything that isn't a managed policy's ARN,
// so a role ARN or a bare policy name fails here, in openplan's form, rather
// than in AWS halfway through creating the stack.
func ValidateAWSPolicyARN(arn string) error {
	if !awsPolicyARN.MatchString(arn) {
		return errAWSPolicyARN
	}
	return nil
}
