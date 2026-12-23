package workflows

import (
	"time"

	"github.com/vishu42/openplan/internal/domain"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// TemplatePollWorkflow is one tick of the template poll: it syncs every
// template whose branch moved. The schedule that starts it skips a tick
// while one is still running, and the next tick is the retry, so the
// activity is tried once. Its timeout outlasts a poll of many repositories,
// each of which gives up after 30 seconds; its heartbeat is what keeps a poll
// lost with its api from holding up the later ones that long.
func TemplatePollWorkflow(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue:           domain.ControlTaskQueue,
		StartToCloseTimeout: 30 * time.Minute,
		HeartbeatTimeout:    domain.HeartbeatTimeout,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	return workflow.ExecuteActivity(ctx, domain.SyncMovedTemplatesActivityName).Get(ctx, nil)
}
