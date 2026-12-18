package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// Dependency is a service the api needs, as /readyz reports it.
type Dependency struct {
	// Name is the dependency's key in /readyz's body.
	Name string
	// Check returns nil when the dependency answers.
	Check func(context.Context) error
	// Essential is a dependency without which the api can serve no request
	// at all. While one is down /readyz answers 503, so a load balancer stops
	// sending the api traffic. Any other dependency down only degrades it,
	// and is reported without failing readiness: taking every page out of
	// service because runs can't start would be the bigger outage.
	Essential bool
}

// WithReadiness has /readyz check each dependency, all at once, on every
// request. timeout bounds the whole probe: a check that hasn't answered by
// then is down, whether or not it honours its context.
func WithReadiness(timeout time.Duration, dependencies ...Dependency) ServerOption {
	return func(server *Server) {
		server.readinessTimeout = timeout
		server.dependencies = dependencies
	}
}

// handleHealth is liveness: the process is up and serving. It checks
// nothing, because a failed liveness probe restarts the process, and a
// restart brings back no database.
func (server *Server) handleHealth(response http.ResponseWriter, _ *http.Request) {
	writeJSON(response, http.StatusOK, map[string]string{"status": "ok"})
}

// readinessReport is /readyz's body, the same at either status. Each
// dependency is "up" or "down" and nothing more: the probe needs no session,
// so a check's error, which can name a host or carry a connection string, is
// logged here and never answered.
type readinessReport struct {
	// Status is "ok", "degraded" when only an inessential dependency is
	// down, or "unavailable" when an essential one is.
	Status       string            `json:"status"`
	Dependencies map[string]string `json:"dependencies"`
}

func (server *Server) handleReady(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), server.readinessTimeout)
	defer cancel()

	type answer struct {
		index int
		err   error
	}
	// Buffered, so a check that answers after the timeout still has
	// somewhere to put its answer and its goroutine ends.
	answers := make(chan answer, len(server.dependencies))
	for index, dependency := range server.dependencies {
		go func() { answers <- answer{index, dependency.Check(ctx)} }()
	}

	errs := make([]error, len(server.dependencies))
	for index := range errs {
		errs[index] = errNoAnswer
	}
	// Once ctx ends every remaining turn returns at once, leaving the checks
	// still running at errNoAnswer.
	for range server.dependencies {
		select {
		case got := <-answers:
			errs[got.index] = got.err
		case <-ctx.Done():
		}
	}

	report := readinessReport{Status: "ok", Dependencies: make(map[string]string, len(errs))}
	status := http.StatusOK
	for index, dependency := range server.dependencies {
		if errs[index] == nil {
			report.Dependencies[dependency.Name] = "up"
			continue
		}
		slog.WarnContext(request.Context(), "readiness: dependency is down", "dependency", dependency.Name, "error", errs[index])
		report.Dependencies[dependency.Name] = "down"
		if dependency.Essential {
			report.Status, status = "unavailable", http.StatusServiceUnavailable
		} else if status == http.StatusOK {
			report.Status = "degraded"
		}
	}
	writeJSON(response, status, report)
}

// errNoAnswer stands for a check still running when the probe's timeout
// passed.
var errNoAnswer = errors.New("no answer before the readiness timeout")
