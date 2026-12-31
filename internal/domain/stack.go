package domain

// Stacks and the multi-template runs that operate on them.

import (
	"time"
)

// StackStatus is a stack's lifecycle state. Ready is the only value: creation
// writes the stack row and its owner grant in one transaction, so a stack is
// usable the moment it exists, and a deleted one is never read. The field
// stays on the wire so a later state has somewhere to go.
type StackStatus string

const (
	StackStatusReady StackStatus = "ready"
)

// Stack is a logical infrastructure composition.
type Stack struct {
	ID        StackID           `json:"id"`
	TenantID  TenantID          `json:"tenant_id"`
	Name      string            `json:"name"`
	Slug      string            `json:"slug"`
	Status    StackStatus       `json:"status"`
	Tags      map[string]string `json:"tags"`
	CreatedBy UserID            `json:"created_by"`
	CreatedAt time.Time         `json:"created_at"`
}

// StackActivityKind is what last happened on a stack. The API sends it to
// clients, so a value is never renamed or reused.
type StackActivityKind string

const (
	// StackRunning is a run on it in progress (TemplateRunStatus.InProgress).
	StackRunning StackActivityKind = "running"
	// StackRan is a run on it that ended, or stopped to wait for approval.
	StackRan StackActivityKind = "ran"
	// StackChanged is a template added to it, or given other variables or
	// another revision.
	StackChanged StackActivityKind = "changed"
	// StackCreated is its creation, with nothing since.
	StackCreated StackActivityKind = "created"
)

// StackActivity is what last happened on a stack, and when. While one is
// running, that is still the last thing to happen on it, whatever it was: a run
// that started, was approved or began to apply, another that ended, a change.
type StackActivity struct {
	Kind StackActivityKind
	At   time.Time
}

// StackDelete deletes a stack: whose, and who asked for it when.
type StackDelete struct {
	TenantID  TenantID
	StackID   StackID
	DeletedBy UserID
	DeletedAt time.Time
}

// StackBlockReason is why an install keeps its stack from being deleted. The
// API sends it to clients, so a value is never renamed or reused.
type StackBlockReason string

const (
	// StackBlockedByRun is a run that hasn't finished.
	StackBlockedByRun StackBlockReason = "run_unfinished"
	// StackBlockedByFailedDestroy is a destroy that stopped part way.
	StackBlockedByFailedDestroy StackBlockReason = "destroy_failed"
	// StackBlockedByInfrastructure is an install that may have something
	// running, and has to be destroyed.
	StackBlockedByInfrastructure StackBlockReason = "not_destroyed"
)

// StackBlocker is one install that keeps its stack from being deleted.
type StackBlocker struct {
	StackTemplateID StackTemplateID
	Key             string
	Reason          StackBlockReason
	// RunNumber and RunStatus are the unfinished run's, for StackBlockedByRun.
	RunNumber int
	RunStatus TemplateRunStatus
}

// DeleteBlockReason is why an install keeps its stack from being deleted, or
// "" when it doesn't: it is destroyed, or no apply of it ever started.
// Destroyed is what its destroy reported, which may have found nothing to
// remove. mayHaveApplied has to be true whenever that isn't known.
// An unfinished run comes first, since nothing else can be done about the
// install until it ends.
func DeleteBlockReason(lifecycle StackTemplateLifecycle, mayHaveApplied, runUnfinished bool) StackBlockReason {
	switch {
	case runUnfinished:
		return StackBlockedByRun
	case lifecycle == StackTemplateDestroyed, lifecycle == StackTemplateActive && !mayHaveApplied:
		return ""
	case lifecycle == StackTemplateFailed:
		return StackBlockedByFailedDestroy
	default:
		return StackBlockedByInfrastructure
	}
}

// StackRun represents a coordinated multi-template operation.
type StackRun struct {
	ID        StackRunID
	TenantID  TenantID
	StackID   StackID
	Operation OperationType
	Status    TemplateRunStatus
}
