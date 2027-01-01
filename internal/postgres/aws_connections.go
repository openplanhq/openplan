package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

const awsConnectionColumns = `id, tenant_id, stack_id, stack_template_id, account_id, cloudformation_stack,
	plan_role_name, apply_role_name, plan_policy_arns, apply_policy_arns, create_identity_provider,
	status, started_by, started_at, connected_by, connected_at`

// PutWaitingAWSConnection starts a connection in its scope. A waiting one
// already there is replaced in place, keeping its id and its names in AWS; a
// connected one is left alone and the start refused, since a connection is
// never edited: disconnect, then connect again. It is ErrNotFound when the
// scope's stack is gone.
//
// The names stay because the first start's link may be open in AWS already, or
// its roles made, and the stack may have been given another name since.
func (store *Store) PutWaitingAWSConnection(ctx context.Context, connection domain.AWSConnection) (domain.AWSConnection, error) {
	// The conflict target must name the partial index the row falls under.
	conflict := "(tenant_id, stack_id) where stack_id is not null"
	if connection.StackTemplateID != "" {
		conflict = "(tenant_id, stack_template_id) where stack_template_id is not null"
	}
	var stored domain.AWSConnection
	err := store.withTx(ctx, "start aws connection", func(tx pgx.Tx) error {
		if err := holdOwnerStack(ctx, tx, connection.TenantID, connection.StackID, connection.StackTemplateID); err != nil {
			return err
		}
		var err error
		stored, err = scanAWSConnection(tx.QueryRow(ctx, fmt.Sprintf(`
			insert into aws_connections (id, tenant_id, stack_id, stack_template_id, account_id, cloudformation_stack,
				plan_role_name, apply_role_name, plan_policy_arns, apply_policy_arns, create_identity_provider,
				status, started_by, started_at)
			values ($1, $2, nullif($3, ''), nullif($4, ''), $5, $6, $7, $8, $9, $10, $11, 'waiting', $12, $13)
			on conflict %s do update set
				account_id = excluded.account_id,
				plan_policy_arns = excluded.plan_policy_arns, apply_policy_arns = excluded.apply_policy_arns,
				create_identity_provider = excluded.create_identity_provider,
				started_by = excluded.started_by, started_at = excluded.started_at
			where aws_connections.status = 'waiting'
			returning %s
		`, conflict, awsConnectionColumns),
			connection.ID, connection.TenantID, connection.StackID, connection.StackTemplateID, connection.AccountID,
			connection.CloudFormationStack, connection.PlanRoleName, connection.ApplyRoleName,
			connection.PlanPolicyARNs, connection.ApplyPolicyARNs, connection.CreateIdentityProvider,
			connection.StartedBy, connection.StartedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			// The conflict's update matched nothing: the scope's connection is
			// connected.
			return app.ErrAWSConnectionExists
		}
		if err != nil {
			return fmt.Errorf("start aws connection: %w", err)
		}
		return nil
	})
	return stored, err
}

// ConfirmAWSConnection marks the scope's connection connected, and records
// that its account now holds openplan's identity provider. Confirming again
// keeps the first confirmation: who said the roles exist, and when, is the
// record.
func (store *Store) ConfirmAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string, by domain.UserID, at time.Time) (domain.AWSConnection, error) {
	column, err := scopeColumn(scope)
	if err != nil {
		return domain.AWSConnection{}, err
	}
	connection, err := scanAWSConnection(store.pool.QueryRow(ctx, fmt.Sprintf(`
		with confirmed as (
			update aws_connections
			set status = 'connected', connected_by = coalesce(connected_by, $3), connected_at = coalesce(connected_at, $4)
			where tenant_id = $1 and %s = $2
			returning %s
		), provider as (
			insert into aws_identity_providers (tenant_id, account_id, recorded_at)
			select tenant_id, account_id, connected_at from confirmed
			on conflict do nothing
		)
		select %s from confirmed
	`, column, awsConnectionColumns, awsConnectionColumns), tenantID, ownerID, by, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AWSConnection{}, app.ErrNotFound
	}
	if err != nil {
		return domain.AWSConnection{}, fmt.Errorf("confirm aws connection: %w", err)
	}
	return connection, nil
}

// DeleteAWSConnection removes the scope's connection, waiting or connected.
// What it made in AWS stays there; that is the person's to delete.
func (store *Store) DeleteAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) error {
	column, err := scopeColumn(scope)
	if err != nil {
		return err
	}
	result, err := store.pool.Exec(ctx, fmt.Sprintf(`delete from aws_connections where tenant_id = $1 and %s = $2`, column), tenantID, ownerID)
	if err != nil {
		return fmt.Errorf("delete aws connection: %w", err)
	}
	if result.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

// DeleteWaitingAWSConnection cancels the scope's start: it deletes the
// connection only while it is waiting. A page that still shows it waiting
// after someone confirmed it must not take the roles from the scope's runs,
// so a connected one is left alone and refused with ErrAWSConnectionExists.
func (store *Store) DeleteWaitingAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) error {
	column, err := scopeColumn(scope)
	if err != nil {
		return err
	}
	var deleted, connected bool
	err = store.pool.QueryRow(ctx, fmt.Sprintf(`
		with gone as (
			delete from aws_connections where tenant_id = $1 and %[1]s = $2 and status = 'waiting' returning 1
		)
		select exists (select 1 from gone),
			exists (select 1 from aws_connections where tenant_id = $1 and %[1]s = $2 and status = 'connected')
	`, column), tenantID, ownerID).Scan(&deleted, &connected)
	switch {
	case err != nil:
		return fmt.Errorf("cancel aws connection: %w", err)
	case deleted:
		return nil
	case connected:
		return app.ErrAWSConnectionExists
	default:
		return app.ErrNotFound
	}
}

// GetAWSConnection reads the scope's connection, waiting or connected.
func (store *Store) GetAWSConnection(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) (domain.AWSConnection, error) {
	column, err := scopeColumn(scope)
	if err != nil {
		return domain.AWSConnection{}, err
	}
	connection, err := scanAWSConnection(store.pool.QueryRow(ctx, fmt.Sprintf(`
		select %s from aws_connections where tenant_id = $1 and %s = $2
	`, awsConnectionColumns, column), tenantID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AWSConnection{}, app.ErrNotFound
	}
	if err != nil {
		return domain.AWSConnection{}, fmt.Errorf("get aws connection: %w", err)
	}
	return connection, nil
}

// AWSAccountHasIdentityProvider says whether openplan knows accountID holds
// its identity provider: a connection there was confirmed, and disconnecting
// since doesn't change that. A waiting one doesn't count: its stack may never
// have been created.
func (store *Store) AWSAccountHasIdentityProvider(ctx context.Context, tenantID domain.TenantID, accountID string) (bool, error) {
	var has bool
	err := store.pool.QueryRow(ctx, `
		select exists (select 1 from aws_identity_providers where tenant_id = $1 and account_id = $2)
	`, tenantID, accountID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("read aws identity providers: %w", err)
	}
	return has, nil
}

// ConnectedAWSConnectionsForStackTemplate returns the connected connections
// a run of install signs in with: its stack's and its own, either nil.
func (store *Store) ConnectedAWSConnectionsForStackTemplate(ctx context.Context, tenantID domain.TenantID, install domain.StackTemplateID) (stack, template *domain.AWSConnection, err error) {
	connections, err := queryRows(ctx, store.pool, "list a run's aws connections", scanAWSConnection, fmt.Sprintf(`
		select %s
		from aws_connections
		where tenant_id = $1 and status = 'connected'
			and (stack_template_id = $2 or stack_id = (select stack_id from stack_templates where tenant_id = $1 and id = $2))
	`, awsConnectionColumns), tenantID, install)
	if err != nil {
		return nil, nil, err
	}
	for i := range connections {
		if connections[i].StackTemplateID != "" {
			template = &connections[i]
		} else {
			stack = &connections[i]
		}
	}
	return stack, template, nil
}

// ListStackTemplateAWSConnections returns the connections, waiting or
// connected, of the stack's installs that each connect on their own, one per
// install at most, by install. A destroyed install's connection is left out,
// as the stack's page no longer shows the install.
func (store *Store) ListStackTemplateAWSConnections(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]domain.AWSConnection, error) {
	return queryRows(ctx, store.pool, "list a stack's template aws connections", scanAWSConnection, fmt.Sprintf(`
		select %s
		from aws_connections
		where tenant_id = $1 and stack_template_id in (
			select id from stack_templates where tenant_id = $1 and stack_id = $2 and lifecycle != $3
		)
		order by stack_template_id
	`, awsConnectionColumns), tenantID, stackID, domain.StackTemplateDestroyed)
}

func scanAWSConnection(row pgx.Row) (domain.AWSConnection, error) {
	var connection domain.AWSConnection
	var stackID, stackTemplateID, connectedBy *string
	var connectedAt *time.Time
	if err := row.Scan(&connection.ID, &connection.TenantID, &stackID, &stackTemplateID, &connection.AccountID,
		&connection.CloudFormationStack, &connection.PlanRoleName, &connection.ApplyRoleName,
		&connection.PlanPolicyARNs, &connection.ApplyPolicyARNs, &connection.CreateIdentityProvider,
		&connection.Status, &connection.StartedBy, &connection.StartedAt, &connectedBy, &connectedAt); err != nil {
		return domain.AWSConnection{}, err
	}
	if stackID != nil {
		connection.StackID = domain.StackID(*stackID)
	}
	if stackTemplateID != nil {
		connection.StackTemplateID = domain.StackTemplateID(*stackTemplateID)
	}
	if connectedBy != nil {
		connection.ConnectedBy = domain.UserID(*connectedBy)
	}
	if connectedAt != nil {
		connection.ConnectedAt = *connectedAt
	}
	return connection, nil
}
