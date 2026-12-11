package workloadidentity

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/vishu42/openplan/internal/domain"
)

const (
	// DefaultIssuerPath is where, under openplan's public URL, the issuer
	// lives unless the operator names another one.
	DefaultIssuerPath = "/oidc"
	// DiscoveryPath and JWKSPath are the issuer's documents, relative to it.
	DiscoveryPath = "/.well-known/openid-configuration"
	JWKSPath      = "/.well-known/jwks.json"

	// signingKeyBits is 2048 because it is what AWS, Google Cloud and Azure
	// all accept for RS256, the one algorithm all three document.
	signingKeyBits = 2048
	pemBlockType   = "PRIVATE KEY"
)

// Token is what a minted token speaks for.
type Token struct {
	Subject  string
	Audience string
	// Lifetime is how long the token is valid from the moment it is minted.
	Lifetime time.Duration
	RunID    domain.TemplateRunID
	Phase    domain.RunPhase
}

// Issuer signs tokens with the newest of its keys and publishes all of them,
// so a token signed by an older key still verifies while it lives.
type Issuer struct {
	url  string
	keys []jwk.Key
	now  func() time.Time
}

// GenerateSigningKey returns a new private signing key as PKCS#8 PEM, the
// form the key store keeps.
func GenerateSigningKey() (string, error) {
	key, err := rsa.GenerateKey(rand.Reader, signingKeyBits)
	if err != nil {
		return "", fmt.Errorf("generate signing key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("encode signing key: %w", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: pemBlockType, Bytes: der})), nil
}

// Subject is the sub claim a run's token carries. Trust policies match on it,
// and AWS reads no other claim from an issuer it doesn't know by name, so its
// format is a contract: ids, never names, because a name can be reused by a
// new stack or install that must not inherit an old one's cloud access.
func Subject(stack domain.StackID, install domain.StackTemplateID, phase domain.RunPhase) string {
	return "stack:" + string(stack) + ":install:" + string(install) + ":phase:" + string(phase)
}

// SubjectPattern is what a trust policy's StringLike on sub names: the one
// install's Subject, or, without an install, every install of the stack, so a
// stack's roles also serve templates added after it was connected. Ids hold
// no colon, so the * cannot reach past the stack it belongs to.
func SubjectPattern(stack domain.StackID, install domain.StackTemplateID, phase domain.RunPhase) string {
	if install == "" {
		install = "*"
	}
	return Subject(stack, install, phase)
}

// NewIssuer returns the issuer at issuerURL, signing with the last of
// signingKeysPEM. The URL is compared byte for byte with a token's iss by
// every cloud, so a trailing slash, which would make the two differ, is
// refused rather than trimmed here.
func NewIssuer(issuerURL string, signingKeysPEM []string, now func() time.Time) (*Issuer, error) {
	if strings.HasSuffix(issuerURL, "/") {
		return nil, fmt.Errorf("issuer URL %q must not end in /", issuerURL)
	}
	if len(signingKeysPEM) == 0 {
		return nil, errors.New("workload identity issuer has no signing key")
	}
	keys := make([]jwk.Key, 0, len(signingKeysPEM))
	for i, encoded := range signingKeysPEM {
		key, err := parseSigningKey(encoded)
		if err != nil {
			return nil, fmt.Errorf("signing key %d: %w", i+1, err)
		}
		keys = append(keys, key)
	}
	return &Issuer{url: issuerURL, keys: keys, now: now}, nil
}

func parseSigningKey(encoded string) (jwk.Key, error) {
	block, _ := pem.Decode([]byte(encoded))
	if block == nil || block.Type != pemBlockType {
		return nil, errors.New("not a PEM private key")
	}
	raw, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	if _, ok := raw.(*rsa.PrivateKey); !ok {
		return nil, fmt.Errorf("private key is %T, want RSA", raw)
	}
	key, err := jwk.Import(raw)
	if err != nil {
		return nil, fmt.Errorf("import private key: %w", err)
	}
	// The kid is the key's RFC 7638 thumbprint, so it is derived, never
	// stored, and the same on every replica holding the key.
	thumbprint, err := key.Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, fmt.Errorf("thumbprint: %w", err)
	}
	for name, value := range map[string]any{
		jwk.KeyIDKey:     base64.RawURLEncoding.EncodeToString(thumbprint),
		jwk.AlgorithmKey: jwa.RS256(),
		jwk.KeyUsageKey:  jwk.ForSignature,
	} {
		if err := key.Set(name, value); err != nil {
			return nil, fmt.Errorf("set %s: %w", name, err)
		}
	}
	return key, nil
}

// Format prints only the issuer's URL, whatever the verb: the default
// formatting of its fields would print the private key into a log line.
func (issuer *Issuer) Format(state fmt.State, _ rune) {
	_, _ = fmt.Fprintf(state, "workload identity issuer %q", issuer.url)
}

// URL is the issuer, as every token's iss carries it.
func (issuer *Issuer) URL() string { return issuer.url }

// Mint signs a token for token.Subject, valid from now for token.Lifetime.
func (issuer *Issuer) Mint(token Token) (string, error) {
	switch {
	case token.Subject == "":
		return "", errors.New("mint workload identity token: no subject")
	case token.Audience == "":
		return "", errors.New("mint workload identity token: no audience")
	case token.Lifetime <= 0:
		return "", fmt.Errorf("mint workload identity token: lifetime %s is not positive", token.Lifetime)
	}
	id, err := tokenID()
	if err != nil {
		return "", err
	}
	now := issuer.now().UTC()
	built, err := jwt.NewBuilder().
		Issuer(issuer.url).
		Subject(token.Subject).
		Audience([]string{token.Audience}).
		IssuedAt(now).
		NotBefore(now).
		Expiration(now.Add(token.Lifetime)).
		JwtID(id).
		Claim("openplan_run_id", string(token.RunID)).
		Claim("openplan_run_phase", string(token.Phase)).
		Build()
	if err != nil {
		return "", fmt.Errorf("build workload identity token: %w", err)
	}
	signed, err := jwt.Sign(built, jwt.WithKey(jwa.RS256(), issuer.keys[len(issuer.keys)-1]))
	if err != nil {
		return "", fmt.Errorf("sign workload identity token: %w", err)
	}
	return string(signed), nil
}

func tokenID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", fmt.Errorf("token id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes[:]), nil
}

// Discovery is the issuer's OpenID discovery document: the fields AWS STS
// requires of an OIDC provider, and no more.
func (issuer *Issuer) Discovery() ([]byte, error) {
	return json.Marshal(map[string]any{
		"issuer":                                issuer.url,
		"jwks_uri":                              issuer.url + JWKSPath,
		"response_types_supported":              []string{"id_token"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

// JWKS is the public half of every signing key.
func (issuer *Issuer) JWKS() ([]byte, error) {
	set := jwk.NewSet()
	for _, key := range issuer.keys {
		public, err := jwk.PublicKeyOf(key)
		if err != nil {
			return nil, fmt.Errorf("public signing key: %w", err)
		}
		if err := set.AddKey(public); err != nil {
			return nil, fmt.Errorf("publish signing key: %w", err)
		}
	}
	return json.Marshal(set)
}

// Load builds the install's issuer from the keys ensure returns, handing it
// GenerateSigningKey for the first start, when there are none. ensure is the
// key store's EnsureWorkloadIdentityKeys.
//
// Its error stops the api's start (owner, 2026-12-04), so it names what it
// was doing and keeps the store's cause, which says when the credential key
// has changed.
func Load(ctx context.Context, ensure func(context.Context, func() (string, error)) ([]string, error), issuerURL string, now func() time.Time) (*Issuer, error) {
	keys, err := ensure(ctx, GenerateSigningKey)
	if err != nil {
		return nil, fmt.Errorf("read workload identity signing keys: %w", err)
	}
	return NewIssuer(issuerURL, keys, now)
}
