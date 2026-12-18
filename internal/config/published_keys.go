package config

import (
	"bytes"
	"errors"
	neturl "net/url"
	"slices"

	"github.com/vishu42/openplan/internal/encryption"
)

// publishedEncryptionKeys are the encryption keys this repository ships, in
// .env.example and both compose files, so that a checkout or the evaluation
// stack runs without setup. Anyone can read them, so in production they seal
// nothing.
var publishedEncryptionKeys = []string{
	"717cb4d0fd1db07a30442806c2987599580f6d7c6e63b9bddf509bc183a086d3", // CREDENTIAL_ENCRYPTION_KEY
	"b6f1d2c4a8e0937516243b8c5d7e9f0a1b2c3d4e5f60718293a4b5c6d7e8f9a0", // SESSION_ENCRYPTION_KEY
}

// refusePublishedKey fails when key, read from the variable name, is one of
// publishedEncryptionKeys. Keys compare as bytes, so re-encoding a published
// key does not get it past.
func refusePublishedKey(name string, key Secret) error {
	raw, err := encryption.DecodeKey(key.Value())
	// A key that does not decode is not a published one; the variable's own
	// validation reports it.
	if err == nil && isPublishedKey(raw) {
		return configError("%s is an example key published in the openplan repository and cannot be used in production; generate one with `openssl rand -hex 32`", name)
	}
	return nil
}

func isPublishedKey(raw []byte) bool {
	for _, published := range publishedEncryptionKeys {
		if publishedRaw, err := encryption.DecodeKey(published); err == nil && bytes.Equal(raw, publishedRaw) {
			return true
		}
	}
	return false
}

// publishedPasswords are the passwords the examples ship: in .env.example, both
// compose files and deploy/release/init-databases.sh. Each is refused in any
// setting that holds a password, not only the one it was published for: Dex's
// database password is as public in openplan's database URL, and the
// executor's Valkey password as public on the api.
//
// Identifiers are not here. The user names and MinIO's root user, openplan's
// S3 access key ID, are public but protect nothing, and deploy/docker-desktop
// and examples/openplan-proxmox, which run in production, keep them with fresh
// passwords.
var publishedPasswords = []string{
	"openplan",                // the application database's
	"dex-local-only",          // Dex's database
	"temporal",                // Temporal's database
	"api-local-only",          // Valkey's api user
	"executor-local-only",     // Valkey's executor user
	"openplan-api-local-only", // the OIDC client secret Dex registers
	"openplan-secret",         // MinIO's root password, the example S3 secret key
}

// refusePublished fails a production config holding any key or password
// published in this repository, and names every one it holds, so an install
// copied from the examples learns all of them in one start. No error quotes a
// value.
func refusePublished(cfg APIConfig) error {
	return errors.Join(
		refusePublishedKey("SESSION_ENCRYPTION_KEY", cfg.Security.SessionEncryptionKey),
		refusePublishedKey("CREDENTIAL_ENCRYPTION_KEY", cfg.CredentialEncryptionKey),
		refusePublishedPassword("OIDC_CLIENT_SECRET", cfg.Security.OIDC.ClientSecret),
		refusePublishedURLPassword("POSTGRES_URL", cfg.PostgresURL),
		refusePublishedURLPassword("VALKEY_URL", cfg.ValkeyURL),
		refusePublishedS3Key(cfg.ArtifactStore),
	)
}

// refusePublishedExecutor is refusePublished for the executor, which holds
// no key and two of the passwords: its own Valkey user's, which the api never
// sees, and the S3 secret key.
func refusePublishedExecutor(cfg ExecutorConfig) error {
	return errors.Join(
		refusePublishedURLPassword("VALKEY_URL", cfg.ValkeyURL),
		refusePublishedS3Key(cfg.ArtifactStore),
	)
}

// refusePublishedS3Key refuses a published S3 secret key on the S3 store
// only: the filesystem store never signs in to S3, so a leftover S3 key
// protects nothing and is no reason to stop the install.
func refusePublishedS3Key(store ArtifactStoreConfig) error {
	if store.Kind != ArtifactStoreS3 {
		return nil
	}
	return refusePublishedPassword("S3_SECRET_ACCESS_KEY", store.S3.SecretAccessKey)
}

func refusePublishedPassword(name string, secret Secret) error {
	if slices.Contains(publishedPasswords, secret.Value()) {
		return configError("%s is an example password published in the openplan repository and cannot be used in production; replace it with a fresh one, such as `openssl rand -hex 32`", name)
	}
	return nil
}

// refusePublishedURLPassword fails when the URL in the variable name signs in
// with one of publishedPasswords. The error never quotes the URL, which
// carries the password.
func refusePublishedURLPassword(name, rawURL string) error {
	// A URL that does not parse has no password to judge; dialing it
	// reports the problem. No example ships a keyword/value connection
	// string, so only the URL form is read.
	if parsed, err := neturl.Parse(rawURL); err == nil && parsed.User != nil {
		if password, _ := parsed.User.Password(); slices.Contains(publishedPasswords, password) {
			return configError("%s signs in with an example password published in the openplan repository and cannot be used in production; change that user's password to a fresh one, such as `openssl rand -hex 32`", name)
		}
	}
	return nil
}
