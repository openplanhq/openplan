package main

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	temporalworker "go.temporal.io/sdk/worker"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/githubrepo"
	"github.com/vishu42/openplan/internal/logsink"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/temporal"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// schedules is what a starting api asks Temporal to run every so often, or to
// stop running.
type schedules struct {
	client.ScheduleClient
	every   []time.Duration
	stopped bool
}

func (s *schedules) Create(_ context.Context, options client.ScheduleOptions) (client.ScheduleHandle, error) {
	for _, interval := range options.Spec.Intervals {
		s.every = append(s.every, interval.Every)
	}
	return nil, nil
}

func (s *schedules) GetHandle(context.Context, string) client.ScheduleHandle {
	return scheduleHandle{schedules: s}
}

type scheduleHandle struct {
	client.ScheduleHandle
	schedules *schedules
}

func (h scheduleHandle) Delete(context.Context) error { h.schedules.stopped = true; return nil }

// scheduling is a Temporal client that only schedules.
type scheduling struct {
	client.Client
	schedules *schedules
}

func (s scheduling) ScheduleClient() client.ScheduleClient { return s.schedules }

// idle is a worker, and a queue loop, with nothing to do.
type idle struct{ temporalWorker }

func (idle) Start() error            { return nil }
func (idle) Stop()                   {}
func (idle) Run(ctx context.Context) { <-ctx.Done() }

// @openspec backend/templates/catalogue#set-otherwise
func TestControlPlane_LooksForMovedBranchesAsOftenAsTheSettingSays(t *testing.T) {
	cases := map[string]struct {
		setting string
		every   []time.Duration
		stopped bool
	}{
		"no setting":   {setting: "", every: []time.Duration{5 * time.Minute}},
		"12 minutes":   {setting: "12m", every: []time.Duration{12 * time.Minute}},
		"0, for never": {setting: "0", stopped: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, err := config.LoadAPIConfig(developmentEnv.with("OPENPLAN_TEMPLATE_POLL_INTERVAL", tc.setting))
			require.NoError(t, err)
			deps := defaultAPIDependencies()
			deps.newWorker = func(client.Client, string, temporalworker.Options) temporalWorker { return idle{} }
			deps.newDispatcher = func(client.Client, temporal.DispatcherOptions) app.WorkflowDispatcher { return nil }
			deps.newQueueController = func(controlStore, app.WorkflowDispatcher) (queueController, error) { return idle{}, nil }
			deps.registerControl = func(temporalWorker, controlStore, githubrepo.TokenSource, logsink.Stream, activities.PlanChangesReader, *workloadidentity.Issuer, templatePoller) {
			}
			asked := &schedules{}

			stop, err := startControlPlane(t.Context(), cfg, deps, scheduling{schedules: asked}, postgres.NewStore(nil), nil, nil, nil, nil)
			require.NoError(t, err)
			stop()

			assert.Equal(t, tc.every, asked.every)
			assert.Equal(t, tc.stopped, asked.stopped)
		})
	}
}
