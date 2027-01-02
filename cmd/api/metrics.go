package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/IBM/pgxpoolprometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// startMetrics serves the api's metrics at address until ctx is done: GET
// /metrics, in Prometheus' text format, on a listener of its own, so they are
// never a route on the public one and nothing in front of the api proxies
// them (docs/operations.md, "Metrics"). An empty address, the default, serves
// none. What is there comes from the default registry: the api's Postgres
// pool, registered here, and what the embedded OpenFGA registers on it as it
// checks and writes. No label names a tenant, a user or a stack, so the
// series stay few whatever the install holds.
//
// The pool is registered once, here, and never through OpenFGA's own
// ExportMetrics: the datastore runs on this same pool, and upstream's
// collector would be refused by the registry, since it names the same
// families with another label; and one pool needs one collector.
//
// The returned function stops the listener, once the scrape it may be
// answering is done, and unregisters the pool, so a start that ends can be
// followed by another in the same process.
func startMetrics(ctx context.Context, address string, listen func(context.Context, string) (net.Listener, error), pool postgresPool) (stop func(), err error) {
	if address == "" {
		return func() {}, nil
	}
	// Bound first: a port that is taken is the likeliest thing to go wrong
	// here, and it should stop the start by name.
	listener, err := listen(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("listen metrics: %w", err)
	}
	concrete, err := concretePool(pool)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	collector := pgxpoolprometheus.NewCollector(concrete, map[string]string{"pool": "api"})
	if err := prometheus.Register(collector); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("register pool metrics: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// The public server's error ends the start; this one's is only
		// logged, because metrics going away is not a reason to stop serving.
		if err := serve(serveCtx, "metrics", listener, mux); err != nil {
			slog.ErrorContext(ctx, "metrics server stopped", "error", err)
		}
	}()
	return func() {
		cancel()
		<-done
		prometheus.Unregister(collector)
	}, nil
}
