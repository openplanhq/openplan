package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// EnsureWorkloadIdentityKeys returns every workload identity signing key the
// install holds, decrypted, oldest first. On first use there are none, so it
// stores one from generate first.
//
// The keys are kept encrypted with the credential cipher; without one it fails
// with app.ErrCredentialEncryptionUnavailable.
func (store *Store) EnsureWorkloadIdentityKeys(ctx context.Context, generate func() (string, error)) ([]string, error) {
	var keys []string
	err := store.withTx(ctx, "workload identity keys", func(tx pgx.Tx) error {
		// Replicas starting together would each find no key and store their
		// own, then sign with and publish different key sets: STS fetches the
		// JWKS from whichever replica answers and refuses the others' tokens.
		// The mode conflicts with itself, so one replica reads and stores at
		// a time and the rest find its key.
		if _, err := tx.Exec(ctx, `lock table workload_identity_keys in share row exclusive mode`); err != nil {
			return fmt.Errorf("lock workload identity keys: %w", err)
		}
		stored, err := queryRows(ctx, tx, "read workload identity keys", func(row pgx.Row) (encrypted string, err error) {
			err = row.Scan(&encrypted)
			return encrypted, err
		}, `select private_key from workload_identity_keys order by id`)
		if err != nil {
			return err
		}
		if len(stored) == 0 {
			key, err := generate()
			if err != nil {
				return fmt.Errorf("generate workload identity key: %w", err)
			}
			encrypted, err := store.Encrypt(key)
			if err != nil {
				return fmt.Errorf("encrypt workload identity key: %w", err)
			}
			if _, err := tx.Exec(ctx, `insert into workload_identity_keys (private_key) values ($1)`, encrypted); err != nil {
				return fmt.Errorf("store workload identity key: %w", err)
			}
			stored = []string{encrypted}
		}
		for _, encrypted := range stored {
			key, err := store.Decrypt(encrypted)
			if err != nil {
				// Only a changed credential key makes a key this store wrote
				// unreadable, and the api refuses to start on it, so the
				// operator is told where to look.
				return fmt.Errorf("decrypt workload identity key (has CREDENTIAL_ENCRYPTION_KEY changed since it was stored?): %w", err)
			}
			keys = append(keys, key)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return keys, nil
}
