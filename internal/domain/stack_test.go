package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
)

// DeleteBlockReason keeps a stack while an install in it isn't destroyed, and
// takes what it doesn't know for one that isn't.

func TestDeleteBlockReason_DestroyedOrNeverAppliedInstallIsNotInTheWay(t *testing.T) {
	cases := map[string]domain.StackTemplateLifecycle{
		"destroyed":     domain.StackTemplateDestroyed,
		"never applied": domain.StackTemplateActive,
	}
	for name, lifecycle := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, domain.DeleteBlockReason(lifecycle, false, false))
		})
	}
}

func TestDeleteBlockReason_DestroyedInstallThatWasAppliedIsNotInTheWay(t *testing.T) {
	assert.Empty(t, domain.DeleteBlockReason(domain.StackTemplateDestroyed, true, false))
}

func TestDeleteBlockReason_InstallThatMayHaveSomethingRunningHasToBeDestroyed(t *testing.T) {
	cases := map[string]domain.StackTemplateLifecycle{
		"active":                        domain.StackTemplateActive,
		"destroying":                    domain.StackTemplateDestroying,
		"orphaned":                      domain.StackTemplateOrphaned,
		"a lifecycle this doesn't know": "paused",
	}
	for name, lifecycle := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, domain.StackBlockedByInfrastructure, domain.DeleteBlockReason(lifecycle, true, false))
		})
	}
}

func TestDeleteBlockReason_LifecycleOtherThanActiveIsNeverTakenForNeverApplied(t *testing.T) {
	// A destroy began on it, whatever its runs recorded.
	assert.Equal(t, domain.StackBlockedByInfrastructure, domain.DeleteBlockReason(domain.StackTemplateDestroying, false, false))
}

func TestDeleteBlockReason_FailedDestroyIsItsOwnReason(t *testing.T) {
	assert.Equal(t, domain.StackBlockedByFailedDestroy, domain.DeleteBlockReason(domain.StackTemplateFailed, true, false))
}

func TestDeleteBlockReason_UnfinishedRunComesFirst(t *testing.T) {
	// Nothing else can start on the install until that run is out of the way.
	cases := map[string]domain.StackTemplateLifecycle{
		"never applied":  domain.StackTemplateActive,
		"failed destroy": domain.StackTemplateFailed,
	}
	for name, lifecycle := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, domain.StackBlockedByRun, domain.DeleteBlockReason(lifecycle, false, true))
		})
	}
}
