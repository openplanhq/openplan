package temporal

import (
	"context"
	"errors"
	"time"

	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	sdktemporal "go.temporal.io/sdk/temporal"

	"github.com/vishu42/openplan/internal/domain"
)

// ScheduleClient is the part of Temporal's schedule client the template
// poll's schedule needs.
type ScheduleClient interface {
	Create(ctx context.Context, options client.ScheduleOptions) (client.ScheduleHandle, error)
	GetHandle(ctx context.Context, scheduleID string) client.ScheduleHandle
}

// SyncTemplatePollSchedule makes the template poll's schedule start
// TemplatePollWorkflow every `every`, or deletes it when every is 0, so
// turning polling off stops a schedule an earlier start made. Every api
// replica runs it at startup, so an existing schedule is the usual case: it
// takes this interval and action, and keeps its state, so a schedule an
// operator paused in the Temporal UI stays paused. Overlap is Temporal's
// default, skip: a slow poll is never doubled. Temporal aligns an interval to
// the clock, so the jitter, up to a fifth of the interval, is what keeps every
// install from polling GitHub at the same instant.
func SyncTemplatePollSchedule(ctx context.Context, schedules ScheduleClient, every time.Duration) error {
	if every == 0 {
		err := schedules.GetHandle(ctx, domain.TemplatePollScheduleID).Delete(ctx)
		if _, notFound := errors.AsType[*serviceerror.NotFound](err); notFound {
			return nil
		}
		return err
	}
	spec := client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: every}}, Jitter: every / 5}
	action := &client.ScheduleWorkflowAction{ID: domain.TemplatePollScheduleID, Workflow: domain.TemplatePollWorkflowName, TaskQueue: domain.ControlTaskQueue}
	_, err := schedules.Create(ctx, client.ScheduleOptions{ID: domain.TemplatePollScheduleID, Spec: spec, Action: action})
	if !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return err
	}
	return schedules.GetHandle(ctx, domain.TemplatePollScheduleID).Update(ctx, client.ScheduleUpdateOptions{
		DoUpdate: func(input client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
			schedule := input.Description.Schedule
			schedule.Spec, schedule.Action = &spec, action
			return &client.ScheduleUpdate{Schedule: &schedule}, nil
		},
	})
}
