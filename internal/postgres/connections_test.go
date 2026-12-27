package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/postgres"
)

// The api answers every request over one small pool, permission checks and
// tuple writes included. A request that held one of its connections while it
// waited for another would stop for good once enough of them did (#995).

// patience is how long a request below may take, so one that stops fails its
// test.
const patience = 10 * time.Second

// overConnections is the app service on a's data over a pool of at most size
// connections, OpenFGA in it.
func (a access) overConnections(size int32) *app.Service {
	a.t.Helper()
	config := a.pool.Config()
	config.MaxConns = size
	pool, err := pgxpool.NewWithConfig(a.t.Context(), config)
	require.NoError(a.t, err)
	a.t.Cleanup(pool.Close)
	auth, err := authorization.New(a.t.Context(), pool, a.storeName)
	require.NoError(a.t, err)
	a.t.Cleanup(auth.Close)
	// OpenFGA reads tuples under a context that never ends, so a request
	// stopped in one would wait past its own limit.
	stuck := time.AfterFunc(2*patience, func() { panic("a request still waits for a connection") })
	a.t.Cleanup(func() { stuck.Stop() })
	a.auth = auth
	return a.serviceOver(postgres.NewStore(pool))
}

// On a pool of one connection, the fewest it can have, the first request that
// needs a second stops at once. Ada is a platform admin with no role on the
// stack itself, the person whose checks read the most.
func TestAStacksWholeLifeNeedsOneConnection(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.overConnections(1)
	ctx, cancel := context.WithTimeout(as(t.Context(), "ada"), patience)
	defer cancel()

	_, err := service.CreateStack(ctx, app.CreateStackCommand{TenantID: tenantA, Name: "Payments"})
	require.NoError(t, err, "create one")
	// On an api that has just started, too: OpenFGA picks how to resolve a
	// check partly at random, and then by which way has been quicker.
	for range 5 {
		started := a.overConnections(1)
		_, err = app.ResolveStackCapabilities(ctx, started.Authorization, "stack-1")
		require.NoError(t, err, "see what may be done with it")
		_, err = started.GetStack(ctx, app.GetStackCommand{TenantID: tenantA, StackID: "stack-1"})
		require.NoError(t, err, "open it")
	}
	_, err = service.ListStacks(ctx, app.ListStacksCommand{TenantID: tenantA, Page: app.PageRequest{Limit: 10}})
	require.NoError(t, err, "list it")
	_, err = service.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "pat", Role: "viewer"})
	require.NoError(t, err, "grant a role on it")
	_, err = service.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "pat", Role: "operator"})
	require.NoError(t, err, "change the role")
	_, err = service.ListStackGrants(ctx, app.ListStackGrantsCommand{TenantID: tenantA, StackID: "stack-1"})
	require.NoError(t, err, "list its roles")
	require.NoError(t, service.RevokeStackRole(ctx, app.RevokeStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "pat"}), "revoke the role")
	require.NoError(t, service.DeleteStack(ctx, app.DeleteStackCommand{TenantID: tenantA, StackID: "stack-1"}), "delete it")
}

func TestAPlatformRolesWholeLifeNeedsOneConnection(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.overConnections(1)
	ctx, cancel := context.WithTimeout(as(t.Context(), "ada"), patience)
	defer cancel()

	_, err := service.AssignPlatformRole(ctx, app.AssignPlatformRoleCommand{TenantID: tenantA, UserSub: "pat", Role: "viewer"})
	require.NoError(t, err, "grant one")
	_, err = service.AssignPlatformRole(ctx, app.AssignPlatformRoleCommand{TenantID: tenantA, UserSub: "pat", Role: "editor"})
	require.NoError(t, err, "change it")
	_, err = service.ListPlatformGrants(ctx, app.ListPlatformGrantsCommand{TenantID: tenantA})
	require.NoError(t, err, "list them")
	require.NoError(t, service.RevokePlatformRole(ctx, app.RevokePlatformRoleCommand{TenantID: tenantA, UserSub: "pat"}), "revoke it")
}

// A platform role change that waits for its turn holds a connection while it
// does. Ten of them share two here, with the checks in between.
func TestPlatformRoleChangesThatWaitForTheirTurnAllFinish(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.overConnections(2)
	ctx, cancel := context.WithTimeout(as(t.Context(), "ada"), patience)
	defer cancel()

	outcomes := make([]error, 10)
	var inFlight sync.WaitGroup
	for person := range outcomes {
		sub := fmt.Sprintf("pat-%d", person)
		a.exec(`insert into users (sub, display_name, email, first_seen_at, last_seen_at) values ($1, $1, $1, now(), now())`, sub)
		inFlight.Go(func() {
			_, outcomes[person] = service.AssignPlatformRole(ctx, app.AssignPlatformRoleCommand{TenantID: tenantA, UserSub: sub, Role: "viewer"})
		})
	}
	inFlight.Wait()

	for _, outcome := range outcomes {
		assert.NoError(t, outcome)
	}
}

// A delete waits for the stack's row while it holds a connection, and so does
// every write to the stack while a delete is in flight. All of them, and the
// checks in between, share two connections here.
func TestReadersAndWritersOfAStackBeingDeletedAllFinish(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.overConnections(2)
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	requests := []func() error{func() error { return deleteAsOlive(ctx, service) }}
	for person := range 10 {
		sub := fmt.Sprintf("pat-%d", person)
		a.exec(`insert into users (sub, display_name, email, first_seen_at, last_seen_at) values ($1, $1, $1, now(), now())`, sub)
		requests = append(requests,
			func() error {
				_, err := service.GetStack(as(ctx, "ada"), app.GetStackCommand{TenantID: tenantA, StackID: "stack-1"})
				return err
			},
			func() error {
				_, err := service.AssignStackRole(as(ctx, "ada"), app.AssignStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: sub, Role: "viewer"})
				return err
			},
		)
	}

	outcomes := make([]error, len(requests))
	var inFlight sync.WaitGroup
	for index, request := range requests {
		inFlight.Go(func() { outcomes[index] = request() })
	}
	inFlight.Wait()

	require.NoError(t, outcomes[0], "the delete")
	for _, outcome := range outcomes[1:] {
		if !errors.Is(outcome, app.ErrNotFound) { // it came after the delete
			assert.NoError(t, outcome)
		}
	}
	assert.Empty(t, a.roles())
}
