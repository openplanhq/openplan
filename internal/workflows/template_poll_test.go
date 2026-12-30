package workflows_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

// @openspec backend/templates/catalogue#the-branch-has-moved
func TestTemplatePollWorkflowSyncsMovedTemplatesOnce(t *testing.T) {
	h := newHarness(t)

	h.env.ExecuteWorkflow(domain.TemplatePollWorkflowName)

	require.True(t, h.env.IsWorkflowCompleted())
	require.NoError(t, h.env.GetWorkflowError())
	assert.Equal(t, 1, h.attempts(domain.SyncMovedTemplatesActivityName))
}

func TestTemplatePollWorkflowNoticesALostPollWithinTwoMinutes(t *testing.T) {
	// The schedule starts no poll while one is running, so one whose api died
	// would otherwise hold up every later poll for its whole 30-minute budget.
	h := newHarness(t)

	h.env.ExecuteWorkflow(domain.TemplatePollWorkflowName)

	require.NoError(t, h.env.GetWorkflowError())
	polls := h.callsOf(domain.SyncMovedTemplatesActivityName)
	require.Len(t, polls, 1)
	assert.Equal(t, 2*time.Minute, polls[0].info.HeartbeatTimeout)
}

func TestTemplatePollWorkflowLeavesAFailedPollToTheNextInterval(t *testing.T) {
	// The schedule starts the next poll anyway: retrying this one would only
	// overlap it.
	h := newHarness(t)
	h.env.OnActivity(domain.SyncMovedTemplatesActivityName, mock.Anything).Return(errors.New("database unavailable"))

	h.env.ExecuteWorkflow(domain.TemplatePollWorkflowName)

	require.True(t, h.env.IsWorkflowCompleted())
	assert.Error(t, h.env.GetWorkflowError())
	assert.Equal(t, 1, h.attempts(domain.SyncMovedTemplatesActivityName))
}
