package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/api"
)

// The probes as docs/openapi.yaml describes them: /healthz says the process
// is up and checks nothing, /readyz checks each dependency it was given. The
// dependencies are fakes: a check is the boundary to a service we don't own.

// up answers every check.
func up(context.Context) error { return nil }

// down fails every check.
func down(context.Context) error { return errors.New("connection refused") }

// minute is a timeout no check here comes near, for the tests where every
// check answers at once.
const minute = time.Minute

// withDependencies has /readyz check what the api checks in production, each
// answering as given.
func withDependencies(timeout time.Duration, postgres, temporal, valkey func(context.Context) error) api.ServerOption {
	return api.WithReadiness(timeout,
		api.Dependency{Name: "postgres", Check: postgres, Essential: true},
		api.Dependency{Name: "temporal", Check: temporal},
		api.Dependency{Name: "valkey", Check: valkey},
	)
}

func TestReady_EveryDependencyUpIs200OK(t *testing.T) {
	h := newHarness(t, withDependencies(minute, up, up, up))

	response := h.call(anonymous, http.MethodGet, "/readyz", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"status":"ok","dependencies":{"postgres":"up","temporal":"up","valkey":"up"}}`, response.Body.String())
}

// Without its essential dependency the api can serve nothing, so a load
// balancer should stop sending it requests.
func TestReady_EssentialDependencyDownIs503Unavailable(t *testing.T) {
	h := newHarness(t, withDependencies(minute, down, up, up))

	response := h.call(anonymous, http.MethodGet, "/readyz", "")

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.JSONEq(t, `{"status":"unavailable","dependencies":{"postgres":"down","temporal":"up","valkey":"up"}}`, response.Body.String())
}

// Runs stop without Temporal, but every page still loads: the api stays in
// the load balancer and says what is down.
func TestReady_OtherDependencyDownIs200Degraded(t *testing.T) {
	h := newHarness(t, withDependencies(minute, up, down, up))

	response := h.call(anonymous, http.MethodGet, "/readyz", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"status":"degraded","dependencies":{"postgres":"up","temporal":"down","valkey":"up"}}`, response.Body.String())
}

// A check that ignores its context and never returns must not hold the
// probe: it is down once the timeout passes. The timeout is a millisecond,
// and nothing here depends on how long that takes, only that it ends.
func TestReady_CheckThatNeverAnswersIsDownOnceTheTimeoutPasses(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	hung := func(context.Context) error { <-release; return nil }
	h := newHarness(t, withDependencies(time.Millisecond, hung, up, up))

	response := h.call(anonymous, http.MethodGet, "/readyz", "")

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.JSONEq(t, `{"status":"unavailable","dependencies":{"postgres":"down","temporal":"up","valkey":"up"}}`, response.Body.String())
}

// The probe needs no session, so its body is for anyone who can reach it:
// a check's error, which can name a host or carry a connection string, is
// logged, never answered.
func TestReady_CheckErrorStaysOutOfTheBody(t *testing.T) {
	leaky := func(context.Context) error {
		return errors.New("dial postgres://openplan:hunter2@db.internal:5432: refused")
	}
	h := newHarness(t, withDependencies(minute, leaky, up, up))

	response := h.call(anonymous, http.MethodGet, "/readyz", "")

	assert.NotContains(t, response.Body.String(), "hunter2")
	assert.NotContains(t, response.Body.String(), "db.internal")
}

// Liveness restarts the pod when it fails, and a restart can't bring a
// database back: /healthz must not depend on one.
func TestHealth_Is200WhileAnEssentialDependencyIsDown(t *testing.T) {
	h := newHarness(t, withDependencies(minute, down, up, up))

	response := h.call(anonymous, http.MethodGet, "/healthz", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"status":"ok"}`, response.Body.String())
}
