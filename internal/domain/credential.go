package domain

// Encrypted credentials and the resources that own them.

import (
	"strings"
	"time"
)

// CredentialScope identifies the resource that owns one encrypted credential.
type CredentialScope string

const (
	CredentialScopeStack         CredentialScope = "stack"
	CredentialScopeStackTemplate CredentialScope = "stack_template"
)

// Credential is one environment entry: a variable name and its encrypted
// value, owned by a stack or overridden by one of its templates.
type Credential struct {
	ID              CredentialID    // Stable identifier used by API deletion and audit references.
	TenantID        TenantID        // Tenant that owns the encrypted credential.
	StackID         StackID         // Stack owner; empty when StackTemplateID is populated.
	StackTemplateID StackTemplateID // Optional template owner for template-specific overrides.
	Name            string          // Provider environment variable name.
	Ciphertext      string          // Encrypted value; plaintext must never be persisted here.
	Sensitive       bool            // A sensitive value is never shown back and is redacted from what a run shows.
	CreatedAt       time.Time       // Creation timestamp used for metadata display and auditing.
}

// RunCredentials is what the control plane seals to a run's key: the resolved
// environment and the names in it whose values are not sensitive. The
// executor redacts every value whose name is not in Plain, so a payload that
// lists no names redacts everything.
type RunCredentials struct {
	Environment map[string]string
	Plain       []string
	// IdentityToken is the command's workload identity token, when the
	// install turned one on. It is a secret, redacted like any.
	IdentityToken *IdentityToken `json:",omitempty"`
}

// RedactedValue is what the executor puts in place of a run's secret wherever
// the run shows it: its log, its error, its plan's change list.
const RedactedValue = "******"

// Redact replaces every one of secrets in text with RedactedValue, in the
// order given. Given longest first, as the executor lists them, a secret that
// contains another is replaced whole.
func Redact(text string, secrets []string) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, RedactedValue)
	}
	return text
}

// IdentityToken is a workload identity token and the environment variable
// that names the file the runner writes it to, which is where the cloud's
// SDK reads it.
type IdentityToken struct {
	Value        string
	FileVariable string
}
