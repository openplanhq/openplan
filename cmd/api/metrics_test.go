package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"

	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
	"github.com/vishu42/openplan/internal/temporal"
)

// docs/operations.md, "Metrics": the pool's numbers are at the address the
// setting names, as Prometheus reads them.
// @openspec backend/operations/metrics#an-address-is-set
func TestRun_ServesThePoolsMetricsWhereTheSettingSays(t *testing.T) {
	pool := postgrestest.Pool(t)
	var status int
	var contentType, body string

	asked := startWithMetrics(t, "127.0.0.1:9464", pool, func(_ context.Context, _ *authorization.Authorization, metrics net.Listener) {
		status, contentType, body = scrape(t, metrics)
	})

	assert.Equal(t, "127.0.0.1:9464", asked)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, contentType, "text/plain")
	assert.Contains(t, body, `pgxpool_max_conns{pool="api"}`)
}

// OpenFGA counts its checks on the same registry, so what a check costs shows
// beside the pool it runs on.
// @openspec backend/operations/metrics#after-a-permission-check
func TestRun_ServesOpenFGAsMetricsToo(t *testing.T) {
	pool := postgrestest.Pool(t)
	var body string

	startWithMetrics(t, ":9464", pool, func(ctx context.Context, auth *authorization.Authorization, metrics net.Listener) {
		_, err := auth.Can(ctx, "vera", authorization.RelationCanView, authorization.Platform)
		require.NoError(t, err)
		_, _, body = scrape(t, metrics)
	})

	assert.Contains(t, body, `openfga_check_result_count{allowed="false"}`)
}

// Off unless asked for: an install that sets no address opens no second port.
// @openspec backend/operations/metrics#no-address-is-set
func TestRun_ServesNoMetricsUnlessAsked(t *testing.T) {
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	deps := startOver(auth, oldInstall{Store: apptest.NewStore()})
	listened := false
	deps.listen = func(context.Context, string) (net.Listener, error) {
		listened = true
		return nil, errors.New("nothing should listen before Temporal is dialled")
	}
	deps.dialTemporal = func(context.Context, temporal.Config) (client.Client, error) { return nil, errFarEnough }

	err = runWithDependencies(t.Context(), developmentEnv.get, "v9.8.7", deps)

	require.ErrorIs(t, err, errFarEnough)
	assert.False(t, listened)
}

// A metrics port that is taken stops the start and says which listener, rather
// than leaving an api up that nothing can scrape.
// @openspec backend/operations/metrics#the-port-is-taken
func TestRun_StopsWhenTheMetricsAddressCannotBeBound(t *testing.T) {
	errTaken := errors.New("bind: address already in use")
	deps := startOver(nil, oldInstall{Store: apptest.NewStore()})
	deps.listen = func(context.Context, string) (net.Listener, error) { return nil, errTaken }

	err := runWithDependencies(t.Context(), developmentEnv.with("OPENPLAN_METRICS_ADDRESS", ":9464"), "v9.8.7", deps)

	require.ErrorIs(t, err, errTaken)
	assert.ErrorContains(t, err, "listen metrics")
}

// The metrics listener's stop waits for the scrape it is answering: the pool's
// numbers stay registered until the scrape has them, and are gone once stop
// returns.
// @openspec backend/operations/stopping#a-scrape-is-in-flight
func TestStartMetrics_StopUnregistersThePoolOnlyOnceTheScrapeInFlightIsAnswered(t *testing.T) {
	pool := undialledPool(t)
	synctest.Test(t, func(t *testing.T) {
		listener := newPipeListener()
		stop, err := startMetrics(t.Context(), ":9464", func(context.Context, string) (net.Listener, error) { return listener, nil }, pool)
		require.NoError(t, err)
		client := listener.dial(t)
		send(t, client, "/metrics")
		// Until the scrape is in its handler, writing an answer nobody reads
		// yet, a stop would refuse it instead of waiting for it.
		synctest.Wait()
		stopped := make(chan struct{})

		go func() { defer close(stopped); stop() }()
		synctest.Wait()

		select {
		case <-stopped:
			t.Fatal("stop returned with a scrape in flight")
		default:
		}
		assert.True(t, poolMetricsRegistered(t))
		status, body := receive(t, client)
		assert.Equal(t, http.StatusOK, status)
		assert.Contains(t, body, `pgxpool_max_conns{pool="api"}`)
		<-stopped
		assert.False(t, poolMetricsRegistered(t))
	})
}

// undialledPool is a pool that never connects: the collector reads its
// counters from memory, so nothing here asks Postgres anything.
func undialledPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), "postgres://openplan@localhost/openplan")
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// poolMetricsRegistered says whether the default registry still has the
// pool's numbers.
func poolMetricsRegistered(t *testing.T) bool {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() == "pgxpool_max_conns" {
			return true
		}
	}
	return false
}

// startWithMetrics starts the api with its metrics at address, on a real pool
// and an in-memory authorization, and has it bind a port of the test's own
// instead. Once the api has its pool and authorization it runs probe with
// them and the metrics listener, then ends the start there, as the start
// tests do. It returns the address the api asked to listen on.
func startWithMetrics(t *testing.T, address string, pool postgresPool, probe func(context.Context, *authorization.Authorization, net.Listener)) (asked string) {
	t.Helper()
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	deps := startOver(auth, oldInstall{Store: apptest.NewStore()})
	deps.newPostgresPool = func(context.Context, string) (postgresPool, error) { return pool, nil }
	var metrics net.Listener
	deps.listen = func(ctx context.Context, wanted string) (net.Listener, error) {
		asked = wanted
		metrics, err = listen(ctx, "127.0.0.1:0")
		return metrics, err
	}
	deps.dialTemporal = func(ctx context.Context, _ temporal.Config) (client.Client, error) {
		probe(ctx, auth, metrics)
		return nil, errFarEnough
	}

	err = runWithDependencies(t.Context(), developmentEnv.with("OPENPLAN_METRICS_ADDRESS", address), "v9.8.7", deps)

	require.ErrorIs(t, err, errFarEnough)
	return asked
}

// scrape is GET /metrics on the listener, as Prometheus does it.
// scrape reads the metrics once and returns the status, the content type and
// the body, the response closed here so no caller holds it.
func scrape(t *testing.T, metrics net.Listener) (status int, contentType, body string) {
	t.Helper()
	response, err := http.Get("http://" + metrics.Addr().String() + "/metrics")
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	read, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response.StatusCode, response.Header.Get("Content-Type"), string(read)
}
