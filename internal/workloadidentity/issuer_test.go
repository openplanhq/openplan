package workloadidentity_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

const issuerURL = "https://openplan.example.com/oidc"

var clock = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func fixedClock() time.Time { return clock }

func signingKey(t *testing.T) string {
	t.Helper()
	pem, err := workloadidentity.GenerateSigningKey()
	require.NoError(t, err)
	return pem
}

func newIssuer(t *testing.T, keys ...string) *workloadidentity.Issuer {
	t.Helper()
	if len(keys) == 0 {
		keys = []string{signingKey(t)}
	}
	issuer, err := workloadidentity.NewIssuer(issuerURL, keys, fixedClock)
	require.NoError(t, err)
	return issuer
}

func planToken() workloadidentity.Token {
	return workloadidentity.Token{
		Subject:  "stack:stack_aa:install:stack_template_bb:phase:plan",
		Audience: "sts.amazonaws.com",
		Lifetime: 46 * time.Minute,
		RunID:    "template_run_cc",
		Phase:    domain.RunPhasePlan,
	}
}

// publishedKeys parses what the issuer publishes, so every verification below
// goes through the same keys a cloud would fetch, never the issuer's own.
func publishedKeys(t *testing.T, issuer *workloadidentity.Issuer) jwk.Set {
	t.Helper()
	body, err := issuer.JWKS()
	require.NoError(t, err)
	set, err := jwk.Parse(body)
	require.NoError(t, err)
	return set
}

func verified(t *testing.T, issuer *workloadidentity.Issuer, raw string) jwt.Token {
	t.Helper()
	token, err := jwt.ParseString(raw, jwt.WithKeySet(publishedKeys(t, issuer)), jwt.WithClock(jwt.ClockFunc(fixedClock)))
	require.NoError(t, err)
	return token
}

func keyID(t *testing.T, raw string) string {
	t.Helper()
	message, err := jws.ParseString(raw)
	require.NoError(t, err)
	kid, ok := message.Signatures()[0].ProtectedHeaders().KeyID()
	require.True(t, ok, "the token names no kid")
	return kid
}

func TestSubjectNamesStackInstallAndPhase(t *testing.T) {
	subject := workloadidentity.Subject("stack_aa", "stack_template_bb", domain.RunPhasePlan)

	assert.Equal(t, "stack:stack_aa:install:stack_template_bb:phase:plan", subject)
}

func TestSubjectFitsGoogleCloudsLimitWithRealIDs(t *testing.T) {
	stack := domain.RandomID[domain.StackID]("stack")
	install := domain.RandomID[domain.StackTemplateID]("stack_template")

	subject := workloadidentity.Subject(stack, install, domain.RunPhaseApply)

	// "stack:" 6 + stack id 38 + ":install:" 9 + install id 47 + ":phase:" 7
	// + "apply" 5 = 112 bytes; Google Cloud refuses a subject over 127.
	assert.Len(t, subject, 112)
}

func TestASubjectPatternWithoutAnInstallMatchesEveryInstall(t *testing.T) {
	pattern := workloadidentity.SubjectPattern("stack_aa", "", domain.RunPhasePlan)

	assert.Equal(t, "stack:stack_aa:install:*:phase:plan", pattern)
}

func TestASubjectPatternWithAnInstallIsThatInstallsSubject(t *testing.T) {
	pattern := workloadidentity.SubjectPattern("stack_aa", "stack_template_bb", domain.RunPhaseApply)

	assert.Equal(t, "stack:stack_aa:install:stack_template_bb:phase:apply", pattern)
}

func TestMintedTokenVerifiesAgainstThePublishedKeys(t *testing.T) {
	issuer := newIssuer(t)

	raw, err := issuer.Mint(planToken())
	require.NoError(t, err)

	verified(t, issuer, raw)
	_, found := publishedKeys(t, issuer).LookupKeyID(keyID(t, raw))
	assert.True(t, found, "the token's kid is not in the published set")
}

func TestMintedTokenIsSignedRS256(t *testing.T) {
	raw, err := newIssuer(t).Mint(planToken())
	require.NoError(t, err)

	message, err := jws.ParseString(raw)
	require.NoError(t, err)
	algorithm, _ := message.Signatures()[0].ProtectedHeaders().Algorithm()
	assert.Equal(t, "RS256", algorithm.String())
}

func TestMintedTokenCarriesTheClaims(t *testing.T) {
	issuer := newIssuer(t)

	raw, err := issuer.Mint(planToken())
	require.NoError(t, err)

	token := verified(t, issuer, raw)
	iss, _ := token.Issuer()
	sub, _ := token.Subject()
	aud, _ := token.Audience()
	iat, _ := token.IssuedAt()
	nbf, _ := token.NotBefore()
	exp, _ := token.Expiration()
	var runID, phase string
	require.NoError(t, token.Get("openplan_run_id", &runID))
	require.NoError(t, token.Get("openplan_run_phase", &phase))
	assert.Equal(t, "https://openplan.example.com/oidc", iss)
	assert.Equal(t, "stack:stack_aa:install:stack_template_bb:phase:plan", sub)
	assert.Equal(t, []string{"sts.amazonaws.com"}, aud)
	assert.Equal(t, clock, iat.UTC())
	assert.Equal(t, clock, nbf.UTC())
	// 10:00 plus the 46-minute lifetime.
	assert.Equal(t, time.Date(2026, 12, 4, 10, 46, 0, 0, time.UTC), exp.UTC())
	assert.Equal(t, "template_run_cc", runID)
	assert.Equal(t, "plan", phase)
}

func TestEachMintedTokenHasItsOwnID(t *testing.T) {
	issuer := newIssuer(t)

	first, err := issuer.Mint(planToken())
	require.NoError(t, err)
	second, err := issuer.Mint(planToken())
	require.NoError(t, err)

	firstID, _ := verified(t, issuer, first).JwtID()
	secondID, _ := verified(t, issuer, second).JwtID()
	assert.NotEmpty(t, firstID)
	assert.NotEqual(t, firstID, secondID)
}

func TestDiscoveryNamesTheIssuerAndKeys(t *testing.T) {
	body, err := newIssuer(t).Discovery()
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"issuer": "https://openplan.example.com/oidc",
		"jwks_uri": "https://openplan.example.com/oidc/.well-known/jwks.json",
		"response_types_supported": ["id_token"],
		"subject_types_supported": ["public"],
		"id_token_signing_alg_values_supported": ["RS256"]
	}`, string(body))
}

func TestJWKSHoldsOnlyPublicKeys(t *testing.T) {
	body, err := newIssuer(t, signingKey(t), signingKey(t)).JWKS()
	require.NoError(t, err)

	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(body, &set))
	require.Len(t, set.Keys, 2)
	for _, key := range set.Keys {
		assert.Equal(t, "RSA", key["kty"])
		assert.Equal(t, "sig", key["use"])
		assert.Equal(t, "RS256", key["alg"])
		assert.NotEmpty(t, key["kid"])
		for _, private := range []string{"d", "p", "q", "dp", "dq", "qi"} {
			assert.NotContains(t, key, private)
		}
	}
}

func TestTheNewestKeySigns(t *testing.T) {
	older, newer := signingKey(t), signingKey(t)
	issuer := newIssuer(t, older, newer)
	onlyNewer := newIssuer(t, newer)

	raw, err := issuer.Mint(planToken())
	require.NoError(t, err)
	fromNewer, err := onlyNewer.Mint(planToken())
	require.NoError(t, err)

	assert.Equal(t, keyID(t, fromNewer), keyID(t, raw))
}

func TestNewIssuerRefusesATrailingSlash(t *testing.T) {
	_, err := workloadidentity.NewIssuer("https://openplan.example.com/oidc/", []string{signingKey(t)}, fixedClock)

	assert.ErrorContains(t, err, "must not end in /")
}

func TestNewIssuerRefusesNoKeys(t *testing.T) {
	_, err := workloadidentity.NewIssuer(issuerURL, nil, fixedClock)

	assert.ErrorContains(t, err, "no signing key")
}

func TestNewIssuerRefusesAKeyItCannotRead(t *testing.T) {
	_, err := workloadidentity.NewIssuer(issuerURL, []string{"not a pem"}, fixedClock)

	assert.ErrorContains(t, err, "signing key 1")
}

func TestMintRefusesAZeroLifetime(t *testing.T) {
	token := planToken()
	token.Lifetime = 0

	_, err := newIssuer(t).Mint(token)

	assert.ErrorContains(t, err, "lifetime")
}

func TestMintRefusesATokenWithNoAudience(t *testing.T) {
	token := planToken()
	token.Audience = ""

	_, err := newIssuer(t).Mint(token)

	assert.ErrorContains(t, err, "audience")
}

func TestMintedTokenIsTypedJWT(t *testing.T) {
	raw, err := newIssuer(t).Mint(planToken())
	require.NoError(t, err)

	message, err := jws.ParseString(raw)
	require.NoError(t, err)
	typ, _ := message.Signatures()[0].ProtectedHeaders().Type()
	assert.Equal(t, "JWT", typ)
}

func TestFormattingAnIssuerShowsOnlyItsURL(t *testing.T) {
	issuer := newIssuer(t)

	// Every verb a log line might use; none may reach the private key.
	for _, verb := range []string{"%s", "%v", "%+v", "%#v", "%q"} {
		assert.Equal(t, `workload identity issuer "https://openplan.example.com/oidc"`, fmt.Sprintf(verb, issuer), verb)
	}
}

func TestMintRefusesATokenWithNoSubject(t *testing.T) {
	token := planToken()
	token.Subject = ""

	_, err := newIssuer(t).Mint(token)

	assert.ErrorContains(t, err, "subject")
}

func TestNewIssuerRefusesAKeyThatIsNotRSA(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(ecKey)
	require.NoError(t, err)
	encoded := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	_, err = workloadidentity.NewIssuer(issuerURL, []string{encoded}, fixedClock)

	assert.ErrorContains(t, err, "want RSA")
}

// Load can't tell why the store failed, and its error stops the api's start,
// so it names what it was doing and passes the store's own cause on: a
// dropped connection must not read as a changed credential key.
func TestLoadPassesOnWhyTheKeysCannotBeRead(t *testing.T) {
	dropped := func(context.Context, func() (string, error)) ([]string, error) {
		return nil, errors.New("read workload identity keys: connection reset by peer")
	}

	_, err := workloadidentity.Load(t.Context(), dropped, issuerURL, fixedClock)

	assert.EqualError(t, err, "read workload identity signing keys: read workload identity keys: connection reset by peer")
}

func TestLoadSignsWithTheNewestStoredKey(t *testing.T) {
	older, newer := signingKey(t), signingKey(t)
	stored := func(context.Context, func() (string, error)) ([]string, error) { return []string{older, newer}, nil }

	issuer, err := workloadidentity.Load(t.Context(), stored, issuerURL, fixedClock)
	require.NoError(t, err)

	raw, err := issuer.Mint(planToken())
	require.NoError(t, err)
	fromNewer, err := newIssuer(t, newer).Mint(planToken())
	require.NoError(t, err)
	assert.Equal(t, keyID(t, fromNewer), keyID(t, raw))
}

// On first start the store has nothing, so Load hands it a generator; the key
// that comes back is the one the issuer publishes.
func TestLoadMakesAKeyWhenNoneIsStored(t *testing.T) {
	empty := func(_ context.Context, generate func() (string, error)) ([]string, error) {
		key, err := generate()
		return []string{key}, err
	}

	issuer, err := workloadidentity.Load(t.Context(), empty, issuerURL, fixedClock)
	require.NoError(t, err)

	assert.Equal(t, 1, publishedKeys(t, issuer).Len())
}
