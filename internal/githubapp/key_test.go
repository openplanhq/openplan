package githubapp_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/githubapp"
)

// pkcs1PEM is the key as GitHub downloads it.
func pkcs1PEM(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func pkcs8PEM(t *testing.T, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestParsePrivateKeyReadsAPKCS1PEMAsGitHubIssuesIt(t *testing.T) {
	parsed, err := githubapp.ParsePrivateKey(pkcs1PEM(appKey()))

	require.NoError(t, err)
	assert.True(t, appKey().Equal(parsed))
}

func TestParsePrivateKeyReadsAPKCS8PEM(t *testing.T) {
	parsed, err := githubapp.ParsePrivateKey(pkcs8PEM(t, appKey()))

	require.NoError(t, err)
	assert.True(t, appKey().Equal(parsed))
}

func TestParsePrivateKeyReadsAPEMWithSurroundingBlankLines(t *testing.T) {
	// A value pasted into a .env file or a secret often gains a leading or
	// trailing newline; the key must not stop parsing over it.
	parsed, err := githubapp.ParsePrivateKey("\n  " + pkcs1PEM(appKey()) + "\n\n")

	require.NoError(t, err)
	assert.True(t, appKey().Equal(parsed))
}

func TestParsePrivateKeyReadsABase64EncodedPEM(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(pkcs1PEM(appKey())))

	parsed, err := githubapp.ParsePrivateKey(encoded)

	require.NoError(t, err)
	assert.True(t, appKey().Equal(parsed))
}

func TestParsePrivateKeyReadsABase64PEMBrokenWithSpacesAndTabs(t *testing.T) {
	// A YAML folded scalar (">") joins a wrapped base64 value with spaces, and
	// hand-indented manifests add tabs; the same key must parse either way.
	encoded := base64.StdEncoding.EncodeToString([]byte(pkcs1PEM(appKey())))
	folded := encoded[:40] + " " + encoded[40:80] + "\t" + encoded[80:120] + "\r\n" + encoded[120:]

	parsed, err := githubapp.ParsePrivateKey(folded)

	require.NoError(t, err)
	assert.True(t, appKey().Equal(parsed))
}

func TestParsePrivateKeyRefusesAnEmptyValue(t *testing.T) {
	_, err := githubapp.ParsePrivateKey(" \n\t ")

	assert.EqualError(t, err, "private key is empty")
}

func TestParsePrivateKeyRefusesANonRSAKey(t *testing.T) {
	// GitHub App JWTs are RS256; an EC key would parse as PKCS#8 and then
	// fail every signature GitHub checks.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	_, err = githubapp.ParsePrivateKey(pkcs8PEM(t, ecKey))

	assert.EqualError(t, err, "private key is *ecdsa.PrivateKey, want an RSA key")
}

func TestParsePrivateKeyRefusesInvalidInputWithoutEchoingIt(t *testing.T) {
	// These errors reach startup logs, so none may carry the value it was
	// given: a near-miss key is still mostly key material.
	garbageBlock := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("secret-key-material-not-der")}))
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{"neither PEM nor base64 is refused", "secret-key-material!", "private key is neither PEM nor base64-encoded PEM"},
		{"base64 of something other than PEM is refused", base64.StdEncoding.EncodeToString([]byte("secret-key-material")), "no PEM block found in private key"},
		{"a PEM header with no block is refused", "-----BEGIN RSA PRIVATE KEY-----\nsecret-key-material", "no PEM block found in private key"},
		{"a PEM block that is not a key is refused", garbageBlock, "private key is not a valid PKCS#1 or PKCS#8 RSA key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := githubapp.ParsePrivateKey(tc.value)

			assert.EqualError(t, err, tc.want)
		})
	}
}
