package workflows_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workflows"
)

func TestRegisteredCoversEveryWorkflowTheDispatcherOrTheScheduleStarts(t *testing.T) {
	// The dispatcher and the template poll schedule start workflows by these
	// names; one missing from the worker would leave its runs queued forever.
	// That each name runs its own workflow is what every other test here
	// relies on: they start workflows by name, through Registered.
	names := registeredNames()

	assert.ElementsMatch(t, []string{
		domain.TemplatePlanWorkflowName,
		domain.TemplateApplyWorkflowName,
		domain.TemplateSyncWorkflowName,
		domain.TemplatePollWorkflowName,
	}, names)
}

func registeredNames() []string {
	var names []string
	for _, registration := range workflows.Registered() {
		names = append(names, registration.Name)
	}
	return names
}
