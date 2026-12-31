package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
)

func TestTerraformCommandType_CommandLineIsWhatPeopleReadInTheLog(t *testing.T) {
	// Both applies of a saved plan, a destroy's included, run "tofu apply";
	// only the destroy's plan carries -destroy.
	cases := map[domain.TerraformCommandType]string{
		domain.TerraformCommandInit:             "tofu init",
		domain.TerraformCommandSelectWorkspace:  "tofu workspace select",
		domain.TerraformCommandPlan:             "tofu plan",
		domain.TerraformCommandPlanDestroy:      "tofu plan -destroy",
		domain.TerraformCommandApply:            "tofu apply",
		domain.TerraformCommandDestroy:          "tofu apply",
		domain.TerraformCommandApplyAutoApprove: "tofu apply",
	}
	for command, want := range cases {
		t.Run(string(command), func(t *testing.T) {
			assert.Equal(t, want, command.CommandLine())
		})
	}
}

func TestTerraformCommandType_EveryCommandWithALineIsValid(t *testing.T) {
	cases := []domain.TerraformCommandType{
		domain.TerraformCommandInit,
		domain.TerraformCommandSelectWorkspace,
		domain.TerraformCommandPlan,
		domain.TerraformCommandPlanDestroy,
		domain.TerraformCommandApply,
		domain.TerraformCommandDestroy,
		domain.TerraformCommandApplyAutoApprove,
	}
	for _, command := range cases {
		t.Run(string(command), func(t *testing.T) {
			assert.True(t, command.Valid())
		})
	}
}

func TestTerraformCommandType_UnknownCommandIsInvalid(t *testing.T) {
	cases := []domain.TerraformCommandType{"", "import", "workspace select"}
	for _, command := range cases {
		t.Run(string(command), func(t *testing.T) {
			assert.False(t, command.Valid())
		})
	}
}

func TestTerraformCommandType_UnknownCommandHasNoLine(t *testing.T) {
	// Empty rather than "tofu " plus nothing, so a log never shows a command
	// that did not run.
	cases := []domain.TerraformCommandType{"", "import"}
	for _, command := range cases {
		t.Run(string(command), func(t *testing.T) {
			assert.Empty(t, command.CommandLine())
		})
	}
}

func TestOperationType_Valid(t *testing.T) {
	cases := map[domain.OperationType]bool{
		domain.OperationPlan:    true,
		domain.OperationApply:   true,
		domain.OperationDestroy: true,
		"":                      false,
		"refresh":               false,
	}
	for operation, want := range cases {
		t.Run(string(operation), func(t *testing.T) {
			assert.Equal(t, want, operation.Valid())
		})
	}
}

func TestTemplateRunStatus_AllStatusesListsEveryConstant(t *testing.T) {
	// Valid checks against the list, so a constant missing from it would be
	// refused everywhere.
	assert.ElementsMatch(t, []domain.TemplateRunStatus{
		domain.TemplateRunQueued,
		domain.TemplateRunRunning,
		domain.TemplateRunWaitingApproval,
		domain.TemplateRunApproved,
		domain.TemplateRunCompleted,
		domain.TemplateRunFailed,
		domain.TemplateRunCanceled,
	}, domain.AllTemplateRunStatuses)
}

func TestTemplateRunStatus_UnknownStatusIsInvalid(t *testing.T) {
	cases := []domain.TemplateRunStatus{"", "planning", "succeeded"}
	for _, status := range cases {
		t.Run(string(status), func(t *testing.T) {
			assert.False(t, status.Valid())
		})
	}
}

func TestTemplateRunStatus_Terminal(t *testing.T) {
	// A terminal run has no workflow work left; an approved run still has its
	// apply to come, so it is not terminal.
	cases := map[domain.TemplateRunStatus]bool{
		domain.TemplateRunQueued:          false,
		domain.TemplateRunRunning:         false,
		domain.TemplateRunWaitingApproval: false,
		domain.TemplateRunApproved:        false,
		domain.TemplateRunCompleted:       true,
		domain.TemplateRunFailed:          true,
		domain.TemplateRunCanceled:        true,
		"unknown":                         false,
	}
	for status, want := range cases {
		t.Run(string(status), func(t *testing.T) {
			assert.Equal(t, want, status.Terminal())
		})
	}
}

func TestTemplateRunStatus_InProgress(t *testing.T) {
	// openplan is at work on a run in progress, or about to be. One that waits
	// for approval waits for a person.
	cases := map[domain.TemplateRunStatus]bool{
		domain.TemplateRunQueued:          true,
		domain.TemplateRunRunning:         true,
		domain.TemplateRunWaitingApproval: false,
		domain.TemplateRunApproved:        true,
		domain.TemplateRunCompleted:       false,
		domain.TemplateRunFailed:          false,
		domain.TemplateRunCanceled:        false,
	}
	for status, want := range cases {
		t.Run(string(status), func(t *testing.T) {
			assert.Equal(t, want, status.InProgress())
		})
	}
}

func TestTemplateRunStep_AllStepsListsEveryConstantInRunOrder(t *testing.T) {
	// Valid checks against the list, so a constant missing from it would be
	// refused everywhere; the list is documented to be in the order a run
	// takes the steps.
	assert.Equal(t, []domain.TemplateRunStep{
		domain.TemplateRunStepWaitingForExecutor,
		domain.TemplateRunStepPreparingWorkspace,
		domain.TemplateRunStepFetchingSource,
		domain.TemplateRunStepRestoringPlan,
		domain.TemplateRunStepInitializing,
		domain.TemplateRunStepSelectingWorkspace,
		domain.TemplateRunStepPlanning,
		domain.TemplateRunStepSavingPlan,
		domain.TemplateRunStepApplying,
	}, domain.AllTemplateRunSteps)
}

func TestTemplateRunStep_ZeroAndUnknownStepsAreInvalid(t *testing.T) {
	// The zero value is a run that has not started a step: not recordable.
	cases := []domain.TemplateRunStep{"", "destroying"}
	for _, step := range cases {
		t.Run(string(step), func(t *testing.T) {
			assert.False(t, step.Valid())
		})
	}
}

func TestTemplateRunLogState_Valid(t *testing.T) {
	cases := map[domain.TemplateRunLogState]bool{
		domain.TemplateRunLogLive:     true,
		domain.TemplateRunLogComplete: true,
		domain.TemplateRunLogLost:     true,
		"":                            false,
		"uploaded":                    false,
	}
	for state, want := range cases {
		t.Run(string(state), func(t *testing.T) {
			assert.Equal(t, want, state.Valid())
		})
	}
}
