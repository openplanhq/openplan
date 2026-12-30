package temporal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	sdktemporal "go.temporal.io/sdk/temporal"

	"github.com/vishu42/openplan/internal/temporal"
)

// fakeSchedules stands in for Temporal's schedule client: it records every
// create and answers it with createErr, and hands out handle.
type fakeSchedules struct {
	created   []client.ScheduleOptions
	createErr error
	handle    *fakeScheduleHandle
}

func (f *fakeSchedules) Create(_ context.Context, options client.ScheduleOptions) (client.ScheduleHandle, error) {
	f.created = append(f.created, options)
	return f.handle, f.createErr
}

func (f *fakeSchedules) GetHandle(context.Context, string) client.ScheduleHandle { return f.handle }

// fakeScheduleHandle is a schedule that exists, polling every five minutes
// and paused by an operator. The embedded interface is nil, so a method the
// code has no business calling panics.
type fakeScheduleHandle struct {
	client.ScheduleHandle
	updated   *client.Schedule
	deletes   int
	deleteErr error
}

func (h *fakeScheduleHandle) Update(_ context.Context, options client.ScheduleUpdateOptions) error {
	update, err := options.DoUpdate(client.ScheduleUpdateInput{Description: client.ScheduleDescription{Schedule: client.Schedule{
		Action: &client.ScheduleWorkflowAction{ID: "template-poll", Workflow: "TemplatePollWorkflow", TaskQueue: "control"},
		Spec:   &client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: 5 * time.Minute}}},
		State:  &client.ScheduleState{Paused: true},
	}}})
	if err != nil {
		return err
	}
	h.updated = update.Schedule
	return nil
}

func (h *fakeScheduleHandle) Delete(context.Context) error {
	h.deletes++
	return h.deleteErr
}

func TestSyncTemplatePollScheduleCreatesIt(t *testing.T) {
	schedules := &fakeSchedules{handle: &fakeScheduleHandle{}}

	err := temporal.SyncTemplatePollSchedule(context.Background(), schedules, 5*time.Minute)

	require.NoError(t, err)
	require.Len(t, schedules.created, 1)
	created := schedules.created[0]
	assert.Equal(t, "template-poll", created.ID)
	assert.Equal(t, []client.ScheduleIntervalSpec{{Every: 5 * time.Minute}}, created.Spec.Intervals)
	assert.Equal(t, &client.ScheduleWorkflowAction{ID: "template-poll", Workflow: "TemplatePollWorkflow", TaskQueue: "control"}, created.Action)
}

func TestSyncTemplatePollScheduleJittersEachPollByAFifthOfTheInterval(t *testing.T) {
	// Without it every install polls GitHub at :00, :05, :10, because Temporal
	// aligns an interval to the clock. A fifth of five minutes is one minute.
	schedules := &fakeSchedules{handle: &fakeScheduleHandle{}}

	err := temporal.SyncTemplatePollSchedule(context.Background(), schedules, 5*time.Minute)

	require.NoError(t, err)
	require.Len(t, schedules.created, 1)
	assert.Equal(t, time.Minute, schedules.created[0].Spec.Jitter)
}

// @openspec backend/templates/catalogue#set-otherwise
func TestSyncTemplatePollScheduleUpdatesTheIntervalOfOneThatExists(t *testing.T) {
	// Every replica runs this at startup, so an existing schedule is the
	// usual case: it takes the configured interval and stays paused if an
	// operator paused it.
	handle := &fakeScheduleHandle{}
	schedules := &fakeSchedules{createErr: sdktemporal.ErrScheduleAlreadyRunning, handle: handle}

	err := temporal.SyncTemplatePollSchedule(context.Background(), schedules, 10*time.Minute)

	require.NoError(t, err)
	require.NotNil(t, handle.updated)
	assert.Equal(t, []client.ScheduleIntervalSpec{{Every: 10 * time.Minute}}, handle.updated.Spec.Intervals)
	assert.True(t, handle.updated.State.Paused)
}

func TestTurningPollingOffDeletesTheSchedule(t *testing.T) {
	handle := &fakeScheduleHandle{}
	schedules := &fakeSchedules{handle: handle}

	err := temporal.SyncTemplatePollSchedule(context.Background(), schedules, 0)

	require.NoError(t, err)
	assert.Equal(t, 1, handle.deletes)
	assert.Empty(t, schedules.created)
}

func TestTurningPollingOffWhenItWasNeverOnIsFine(t *testing.T) {
	schedules := &fakeSchedules{handle: &fakeScheduleHandle{deleteErr: serviceerror.NewNotFound("schedule not found")}}

	err := temporal.SyncTemplatePollSchedule(context.Background(), schedules, 0)

	assert.NoError(t, err)
}

func TestSyncTemplatePollScheduleReportsAnyOtherFailure(t *testing.T) {
	schedules := &fakeSchedules{createErr: errors.New("unavailable"), handle: &fakeScheduleHandle{}}

	err := temporal.SyncTemplatePollSchedule(context.Background(), schedules, 5*time.Minute)

	assert.ErrorContains(t, err, "unavailable")
}
