package workflows_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

func TestTemplatePollWorkflowSyncsMovedTemplatesOnce(t *testing.T) {
	h := newHarness(t)

	h.env.ExecuteWorkflow(domain.TemplatePollWorkflowName)

	require.True(t, h.env.IsWorkflowCompleted())
	require.NoError(t, h.env.GetWorkflowError())
	assert.Equal(t, 1, h.attempts(domain.SyncMovedTemplatesActivityName))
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
