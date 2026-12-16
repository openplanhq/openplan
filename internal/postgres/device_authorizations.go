package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vishu42/openplan/internal/authentication"
)

const deviceAuthorizationColumns = `
	device_code_hash, user_code, client_name, status, created_at, expires_at, last_polled_at,
	subject, name, preferred_username, email`

// CreateDeviceAuthorization stores a pending request. Requests nobody
// answered in time are dropped here rather than by a sweeper: this is the
// only thing that adds a row, so the table is bounded by what is waiting now.
func (store *Store) CreateDeviceAuthorization(ctx context.Context, authorization authentication.DeviceAuthorization) error {
	err := pgx.BeginFunc(ctx, store.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from device_authorizations where expires_at <= $1`, authorization.CreatedAt); err != nil {
			return err
		}
		var waiting int
		if err := tx.QueryRow(ctx, `select count(*) from device_authorizations`).Scan(&waiting); err != nil {
			return err
		}
		// Two requests racing here can both pass the count, so the bound is
		// approximate by however many arrive at once. It bounds a table, not
		// a secret.
		if waiting >= authentication.MaxPendingDeviceAuthorizations {
			return authentication.ErrTooManyDeviceAuthorizations
		}
		_, err := tx.Exec(ctx, `
			insert into device_authorizations (device_code_hash, user_code, client_name, status, created_at, expires_at)
			values ($1, $2, $3, 'pending', $4, $5)
		`, authorization.DeviceCodeHash, authorization.UserCode, authorization.ClientName, authorization.CreatedAt, authorization.ExpiresAt)
		return err
	})
	if duplicateConstraint(err, "device_authorizations_user_code_idx") {
		return authentication.ErrDeviceUserCodeTaken
	}
	if errors.Is(err, authentication.ErrTooManyDeviceAuthorizations) {
		return err
	}
	if err != nil {
		return fmt.Errorf("create device authorization: %w", err)
	}
	return nil
}

func (store *Store) PendingDeviceAuthorization(ctx context.Context, userCode string, now time.Time) (authentication.DeviceAuthorization, error) {
	authorization, err := scanDeviceAuthorization(store.pool.QueryRow(ctx, `
		select `+deviceAuthorizationColumns+`
		from device_authorizations
		where user_code = $1 and status = 'pending' and expires_at > $2
	`, userCode, now))
	if err != nil && !errors.Is(err, authentication.ErrDeviceAuthorizationNotFound) {
		return authentication.DeviceAuthorization{}, fmt.Errorf("pending device authorization: %w", err)
	}
	return authorization, err
}

// DecideDeviceAuthorization is one conditional update, so two browsers
// deciding the same request cannot both succeed: the second finds it no
// longer pending.
func (store *Store) DecideDeviceAuthorization(ctx context.Context, userCode string, decision authentication.DeviceAuthorization, now time.Time) error {
	tag, err := store.pool.Exec(ctx, `
		update device_authorizations
		set status = $3, subject = $4, name = $5, preferred_username = $6, email = $7
		where user_code = $1 and status = 'pending' and expires_at > $2
	`, userCode, now, decision.Status, decision.Subject, decision.Name, decision.PreferredUsername, decision.Email)
	if err != nil {
		return fmt.Errorf("decide device authorization: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return authentication.ErrDeviceAuthorizationNotFound
	}
	return nil
}

// PollDeviceAuthorization locks the row for the length of the poll, so two
// polls with one device code cannot both read it approved: the first removes
// it and the second finds nothing.
func (store *Store) PollDeviceAuthorization(ctx context.Context, deviceCodeHash string, now time.Time) (authentication.DeviceAuthorization, error) {
	var authorization authentication.DeviceAuthorization
	err := pgx.BeginFunc(ctx, store.pool, func(tx pgx.Tx) error {
		var err error
		authorization, err = scanDeviceAuthorization(tx.QueryRow(ctx, `
			select `+deviceAuthorizationColumns+`
			from device_authorizations
			where device_code_hash = $1 and expires_at > $2
			for update
		`, deviceCodeHash, now))
		if err != nil {
			return err
		}
		if authorization.Status == authentication.DeviceAuthorizationPending {
			_, err = tx.Exec(ctx, `update device_authorizations set last_polled_at = $2 where device_code_hash = $1`, deviceCodeHash, now)
			return err
		}
		_, err = tx.Exec(ctx, `delete from device_authorizations where device_code_hash = $1`, deviceCodeHash)
		return err
	})
	if errors.Is(err, authentication.ErrDeviceAuthorizationNotFound) {
		return authentication.DeviceAuthorization{}, err
	}
	if err != nil {
		return authentication.DeviceAuthorization{}, fmt.Errorf("poll device authorization: %w", err)
	}
	return authorization, nil
}

func scanDeviceAuthorization(row pgx.Row) (authentication.DeviceAuthorization, error) {
	var (
		authorization authentication.DeviceAuthorization
		lastPolledAt  *time.Time
	)
	err := row.Scan(
		&authorization.DeviceCodeHash,
		&authorization.UserCode,
		&authorization.ClientName,
		&authorization.Status,
		&authorization.CreatedAt,
		&authorization.ExpiresAt,
		&lastPolledAt,
		&authorization.Subject,
		&authorization.Name,
		&authorization.PreferredUsername,
		&authorization.Email,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return authentication.DeviceAuthorization{}, authentication.ErrDeviceAuthorizationNotFound
	}
	if err != nil {
		return authentication.DeviceAuthorization{}, err
	}
	if lastPolledAt != nil {
		authorization.LastPolledAt = *lastPolledAt
	}
	return authorization, nil
}
