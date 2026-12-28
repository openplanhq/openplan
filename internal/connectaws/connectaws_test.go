package connectaws_test

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vishu42/openplan/internal/connectaws"
)

// stackLink is a stack connection's link: its subjects trust every install.
var stackLink = connectaws.LinkInput{
	IssuerURL:              "https://openplan.example.com/oidc",
	Audience:               "sts.amazonaws.com",
	PlanSubject:            "stack:stack_aa:install:*:phase:plan",
	ApplySubject:           "stack:stack_aa:install:*:phase:apply",
	AccountID:              "123456789012",
	CloudFormationStack:    "openplan-payments-9526eddd",
	PlanRoleName:           "openplan-payments-9526eddd-plan",
	ApplyRoleName:          "openplan-payments-9526eddd-apply",
	PlanPolicyARNs:         []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"},
	ApplyPolicyARNs:        []string{"arn:aws:iam::aws:policy/PowerUserAccess", "arn:aws:iam::123456789012:policy/deploy+tag"},
	CreateIdentityProvider: true,
}

// linkQuery is the query AWS's console reads: the one inside the link's
// fragment, because the console routes on the fragment.
func linkQuery(t *testing.T, link string) url.Values {
	t.Helper()
	parsed, err := url.Parse(link)
	require.NoError(t, err)
	_, query, found := strings.Cut(parsed.EscapedFragment(), "?")
	require.True(t, found, "the link's fragment has no query: %s", link)
	values, err := url.ParseQuery(query)
	require.NoError(t, err)
	return values
}

func sentParameters(t *testing.T, link string) []string {
	t.Helper()
	var names []string
	for name := range linkQuery(t, link) {
		if parameter, ok := strings.CutPrefix(name, "param_"); ok {
			names = append(names, parameter)
		}
	}
	return names
}

func templateParameters(t *testing.T) []string {
	t.Helper()
	var template struct {
		Parameters map[string]any `yaml:"Parameters"`
	}
	require.NoError(t, yaml.Unmarshal(connectaws.Template, &template))
	return slices.Collect(maps.Keys(template.Parameters))
}

// templateYAML is the parts of the template the tests read.
type templateYAML struct {
	Parameters map[string]struct {
		AllowedPattern string `yaml:"AllowedPattern"`
	} `yaml:"Parameters"`
	Resources map[string]struct {
		DeletionPolicy      string `yaml:"DeletionPolicy"`
		UpdateReplacePolicy string `yaml:"UpdateReplacePolicy"`
	} `yaml:"Resources"`
}

func decodedTemplate(t *testing.T) templateYAML {
	t.Helper()
	var template templateYAML
	require.NoError(t, yaml.Unmarshal(connectaws.Template, &template))
	return template
}

// allowedPattern is the parameter's AllowedPattern, which CloudFormation
// checks before it creates anything. The patterns use only syntax Go's
// regexp and CloudFormation's Java regex read alike.
func allowedPattern(t *testing.T, parameter string) *regexp.Regexp {
	t.Helper()
	pattern := decodedTemplate(t).Parameters[parameter].AllowedPattern
	require.NotEmpty(t, pattern, "%s has no AllowedPattern", parameter)
	return regexp.MustCompile(pattern)
}

// injected closes the trust policy's JSON string and adds a statement that
// lets another account assume the role: what an unchecked parameter in the
// Fn::Sub'd policy would allow, from a link anyone can build.
const injected = `"}}},{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::444455556666:root"},"Action":"sts:AssumeRole","Condition":{"StringLike":{"aws:PrincipalArn":"*`

func TestASubjectCanNameOnlyItsOwnPhase(t *testing.T) {
	plan, apply := allowedPattern(t, "PlanSubject"), allowedPattern(t, "ApplySubject")

	assert.True(t, plan.MatchString("stack:stack_aa:install:*:phase:plan"))
	assert.True(t, plan.MatchString("stack:stack_aa:install:st_bb:phase:plan"))
	assert.False(t, plan.MatchString("stack:stack_aa:install:*:phase:apply"), "the plan role would trust apply tokens")
	assert.True(t, apply.MatchString("stack:stack_aa:install:*:phase:apply"))
	assert.False(t, apply.MatchString("stack:stack_aa:install:*:phase:plan"), "the apply role would trust plan tokens")
}

func TestNoParameterInTheTrustPolicyCanCarryJSON(t *testing.T) {
	for parameter, value := range map[string]string{
		"PlanSubject":  "stack:stack_aa:install:*:phase:plan" + injected,
		"ApplySubject": "stack:stack_aa:install:*:phase:apply" + injected,
		"Audience":     "sts.amazonaws.com" + injected,
		"IssuerURL":    "https://openplan.example.com/oidc" + injected,
	} {
		t.Run(parameter, func(t *testing.T) {
			assert.False(t, allowedPattern(t, parameter).MatchString(value))
		})
	}
}

func TestTheIssuerIsAnHTTPSURLWithoutATrailingSlash(t *testing.T) {
	issuer := allowedPattern(t, "IssuerURL")

	assert.True(t, issuer.MatchString("https://openplan.example.com/oidc"))
	assert.True(t, issuer.MatchString("https://openplan.example.com:8443/oidc"))
	assert.False(t, issuer.MatchString("https://openplan.example.com/oidc/"), "a token's iss never ends in /")
	assert.False(t, issuer.MatchString("http://openplan.example.com/oidc"))
}

// The provider serves every connection in the account, so deleting one
// connection's stack keeps it; but a first stack that fails to create takes
// it with the rollback, or the retry would find it already there.
// @openspec ui/cloud-credentials#disconnecting-a-stack
func TestTheProviderOutlivesItsStackButNotAFailedCreate(t *testing.T) {
	provider := decodedTemplate(t).Resources["IdentityProvider"]

	assert.Equal(t, "RetainExceptOnCreate", provider.DeletionPolicy)
	assert.Equal(t, "Retain", provider.UpdateReplacePolicy)
}

func TestTheTemplateTakesTheseParameters(t *testing.T) {
	assert.ElementsMatch(t, []string{
		"IssuerURL", "Audience", "PlanSubject", "ApplySubject", "CreateIdentityProvider",
		"PlanRoleName", "ApplyRoleName", "PlanPolicyArns", "ApplyPolicyArns", "ExpectedAccountId",
		"PermissionsBoundaryArn",
	}, templateParameters(t))
}

func TestAStackNameWithNoLettersOrDigitsStillNamesTheStack(t *testing.T) {
	stack, _, _ := connectaws.Names("— · —", "stk_01")

	assert.Equal(t, "openplan-stack-9526eddd", stack)
}

func TestNamesStayWithinIAMLimits(t *testing.T) {
	stack, plan, apply := connectaws.Names("Payments — EU (prod) staging environment", "stk_01")

	// The slug lowercases the name, turns " — ", " (", ") " and " " into one
	// "-" each, and is cut to 24 bytes: "payments-eu-prod-staging". The hash is
	// the first 8 hex of `printf %s stk_01 | sha256sum`. The apply role, the
	// longest name, is 9+24+1+8+6 = 48 bytes, within IAM's 64.
	assert.Equal(t,
		[]string{"openplan-payments-eu-prod-staging-9526eddd", "openplan-payments-eu-prod-staging-9526eddd-plan", "openplan-payments-eu-prod-staging-9526eddd-apply"},
		[]string{stack, plan, apply})
}

func TestANameCutAfterADashKeepsOneDashBeforeTheHash(t *testing.T) {
	stack, _, _ := connectaws.Names("Payments ledger archive — EU", "stk_01")

	// "payments-ledger-archive-eu" cut to 24 bytes ends in "-", which goes.
	assert.Equal(t, "openplan-payments-ledger-archive-9526eddd", stack)
}

func TestTheLinkOpensCloudFormationsQuickCreatePage(t *testing.T) {
	link := connectaws.QuickCreateURL(stackLink)

	assert.True(t, strings.HasPrefix(link, "https://console.aws.amazon.com/cloudformation/home?region=us-east-1#/stacks/quickcreate?"), link)
}

// Every parameter but the permissions boundary, which an organisation that
// requires one sets on AWS's page: openplan doesn't know it.
func TestTheLinkSendsEveryParameterButTheBoundary(t *testing.T) {
	sent := sentParameters(t, connectaws.QuickCreateURL(stackLink))

	assert.ElementsMatch(t, []string{
		"IssuerURL", "Audience", "PlanSubject", "ApplySubject", "CreateIdentityProvider",
		"PlanRoleName", "ApplyRoleName", "PlanPolicyArns", "ApplyPolicyArns", "ExpectedAccountId",
	}, sent)
}

// @openspec ui/cloud-credentials#opening-aws
func TestTheLinkCarriesTheConnectionsValues(t *testing.T) {
	query := linkQuery(t, connectaws.QuickCreateURL(stackLink))
	query.Del("templateURL")

	assert.Equal(t, url.Values{
		"stackName":                    {"openplan-payments-9526eddd"},
		"param_IssuerURL":              {"https://openplan.example.com/oidc"},
		"param_Audience":               {"sts.amazonaws.com"},
		"param_PlanSubject":            {"stack:stack_aa:install:*:phase:plan"},
		"param_ApplySubject":           {"stack:stack_aa:install:*:phase:apply"},
		"param_CreateIdentityProvider": {"true"},
		"param_PlanRoleName":           {"openplan-payments-9526eddd-plan"},
		"param_ApplyRoleName":          {"openplan-payments-9526eddd-apply"},
		"param_PlanPolicyArns":         {"arn:aws:iam::aws:policy/ReadOnlyAccess"},
		"param_ApplyPolicyArns":        {"arn:aws:iam::aws:policy/PowerUserAccess,arn:aws:iam::123456789012:policy/deploy+tag"},
		"param_ExpectedAccountId":      {"123456789012"},
	}, query)
}

func TestTheLinkPinsTheTemplateVersion(t *testing.T) {
	templateURL := linkQuery(t, connectaws.QuickCreateURL(stackLink)).Get("templateURL")

	// A link without a version would load whatever the key holds when it is
	// opened, not the file openplan names.
	require.NotEmpty(t, connectaws.TemplateVersionID, "connect-aws.yaml has no published version: publish it (examples/s3 README) and set TemplateVersionID and TemplateSHA256")
	assert.Equal(t, connectaws.TemplateObjectURL+"?versionId="+connectaws.TemplateVersionID, templateURL)
}

func TestThePublishedTemplateIsTheEmbeddedOne(t *testing.T) {
	sum := sha256.Sum256(connectaws.Template)

	assert.Equal(t, connectaws.TemplateSHA256, hex.EncodeToString(sum[:]),
		"connect-aws.yaml changed: publish it as v<n+1> (examples/s3 README) and update TemplateVersion, TemplateObjectURL, TemplateVersionID and TemplateSHA256")
}
