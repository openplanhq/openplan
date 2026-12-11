// Package connectaws builds what Connect AWS hands to AWS: the CloudFormation
// template that creates a connection's roles, and the console link that opens
// it with every value filled in. openplan never calls AWS; the person's
// console does, with their rights.
package connectaws

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/vishu42/openplan/internal/domain"
)

// The published template. AWS loads it from the project's bucket, where a
// published key is never replaced, so a change to connect-aws.yaml is
// published as the next version and these four move together;
// TestThePublishedTemplateIsTheEmbeddedOne says when.
//
// TemplateVersionID is the VersionId S3 answered v1's publication with
// (2026-12-11), which the link pins; TemplateSHA256 is the published file's.
const (
	TemplateVersion   = 1
	TemplateObjectURL = "https://openplan-oidc-aws-policies.s3.us-east-1.amazonaws.com/templates/connect-aws/v1.yaml"
	TemplateVersionID = "Tln.liX7noDziky72iyMehkW3cmPV6HM"
	TemplateSHA256    = "e1a705c31939898c018e1b30bd97f13d5a5928a47ae77eceade4d82ddf4ab408"
)

//go:embed connect-aws.yaml
var Template []byte

// quickCreatePage is CloudFormation's quick-create page in the bucket's
// Region. The page reads its values from the query inside the fragment.
const quickCreatePage = "https://console.aws.amazon.com/cloudformation/home?region=us-east-1#/stacks/quickcreate"

// slugLimit keeps the longest name, the apply role, within IAM's 64 bytes:
// "openplan-" 9 + slug 24 + "-" 1 + hash 8 + "-apply" 6 = 48.
const slugLimit = 24

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Names are the CloudFormation stack and the two roles a connection creates.
// The stack's name makes them recognisable in AWS's console; the hash of the
// scope's id (a stack's or an install's) keeps two stacks of one name, or a
// stack and one of its templates, from colliding in an account.
func Names(stackName string, scopeID domain.ID) (cloudFormationStack, planRole, applyRole string) {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(stackName), "-"), "-")
	// A cut just after a dash would double the one before the hash.
	slug = strings.TrimSuffix(slug[:min(len(slug), slugLimit)], "-")
	// A name of only symbols, or of another script, leaves no slug.
	if slug == "" {
		slug = "stack"
	}
	sum := sha256.Sum256([]byte(scopeID))
	cloudFormationStack = "openplan-" + slug + "-" + hex.EncodeToString(sum[:4])
	return cloudFormationStack, cloudFormationStack + "-plan", cloudFormationStack + "-apply"
}

// LinkInput is what a connection's link fills in. The field names match
// domain.AWSConnection's, which the api copies in.
type LinkInput struct {
	IssuerURL, Audience, PlanSubject, ApplySubject, AccountID, CloudFormationStack, PlanRoleName, ApplyRoleName string
	PlanPolicyARNs, ApplyPolicyARNs                                                                             []string
	CreateIdentityProvider                                                                                      bool
}

// QuickCreateURL opens the pinned template with every parameter filled in, so
// the person in AWS only acknowledges the IAM resources and creates the stack.
func QuickCreateURL(in LinkInput) string {
	query := url.Values{
		"templateURL":                  {TemplateObjectURL + "?versionId=" + TemplateVersionID},
		"stackName":                    {in.CloudFormationStack},
		"param_IssuerURL":              {in.IssuerURL},
		"param_Audience":               {in.Audience},
		"param_PlanSubject":            {in.PlanSubject},
		"param_ApplySubject":           {in.ApplySubject},
		"param_CreateIdentityProvider": {strconv.FormatBool(in.CreateIdentityProvider)},
		"param_PlanRoleName":           {in.PlanRoleName},
		"param_ApplyRoleName":          {in.ApplyRoleName},
		// The template reads them as CommaDelimitedList.
		"param_PlanPolicyArns":    {strings.Join(in.PlanPolicyARNs, ",")},
		"param_ApplyPolicyArns":   {strings.Join(in.ApplyPolicyARNs, ",")},
		"param_ExpectedAccountId": {in.AccountID},
	}
	return quickCreatePage + "?" + query.Encode()
}
