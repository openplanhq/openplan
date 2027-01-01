package domain

// One installed template, and the state derived by comparing its
// desired, planned, and applied snapshots.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"time"
)

// StackTemplateLifecycle identifies whether an installed template can run.
type StackTemplateLifecycle string

const (
	StackTemplateActive     StackTemplateLifecycle = "active"
	StackTemplateDestroying StackTemplateLifecycle = "destroying"
	StackTemplateDestroyed  StackTemplateLifecycle = "destroyed"
	StackTemplateFailed     StackTemplateLifecycle = "failed"
	StackTemplateOrphaned   StackTemplateLifecycle = "orphaned"
)

// Valid reports whether the lifecycle is one of the supported states.
func (lifecycle StackTemplateLifecycle) Valid() bool {
	switch lifecycle {
	case StackTemplateActive, StackTemplateDestroying, StackTemplateDestroyed, StackTemplateFailed, StackTemplateOrphaned:
		return true
	default:
		return false
	}
}

// CanRun reports whether a run of operation may start on an install in this
// lifecycle. Failed is a destroy that stopped part way, with whatever it
// didn't reach still up: destroying again is how that comes down (#576), and
// nothing else may run until it has, since a plan or apply would build on a
// half-torn-down install. Every other lifecycle but active is being torn down
// or is gone.
func (lifecycle StackTemplateLifecycle) CanRun(operation OperationType) bool {
	switch lifecycle {
	case StackTemplateActive:
		return true
	case StackTemplateFailed:
		return operation == OperationDestroy
	case StackTemplateDestroying, StackTemplateDestroyed, StackTemplateOrphaned:
		return false
	default:
		return false
	}
}

// StackTemplate is one long-lived install of a template revision in a stack.
type StackTemplate struct {
	// ID uniquely identifies this install.
	ID StackTemplateID
	// TenantID scopes the install to one tenant.
	TenantID TenantID
	// StackID is the stack this template is installed into.
	StackID StackID
	// Key is the human/stable key unique among active installs in a stack.
	Key string
	// TemplateID is the stable source identity shared by all revisions.
	TemplateID TemplateID
	// DesiredTemplateRevisionID is the template revision to use for the next run.
	DesiredTemplateRevisionID TemplateRevisionID
	// LastAppliedTemplateRevisionID is the template revision from the last successful apply.
	LastAppliedTemplateRevisionID TemplateRevisionID
	// WorkspaceName is the Terraform workspace used for this installed template.
	WorkspaceName string
	// InstalledConfigJSON is the config captured when the installed template was
	// installed. It is history: desired state is DesiredConfigJSON, and nothing
	// derives desired state from this.
	InstalledConfigJSON json.RawMessage
	// DesiredConfigJSON is the config to snapshot into the next run.
	DesiredConfigJSON json.RawMessage
	// LastAppliedRunID is the run that last applied this installed template successfully.
	LastAppliedRunID TemplateRunID
	// LastAppliedConfigJSON is the config the last successful apply ran with.
	// Nil means no apply has been recorded with one; an empty object is a
	// legitimate value, so absence cannot be spelled '{}'.
	LastAppliedConfigJSON json.RawMessage
	// LastAppliedAt is when the last successful apply completed.
	LastAppliedAt time.Time
	// PendingPlanRunID is the latest plan run that completed for this installed template.
	PendingPlanRunID TemplateRunID
	// PendingPlanTemplateRevisionID is the revision that plan ran against.
	PendingPlanTemplateRevisionID TemplateRevisionID
	// PendingPlanConfigJSON is the config that plan ran with. Nil like
	// LastAppliedConfigJSON, and for the same reason.
	PendingPlanConfigJSON json.RawMessage
	// PendingPlanAt is when that plan completed.
	PendingPlanAt time.Time
	// CreatedBy is the user that installed this template.
	CreatedBy UserID
	// Lifecycle determines whether this installed template can run or is being removed.
	Lifecycle StackTemplateLifecycle
}

// PlanState answers "will the thing that was reviewed be the thing that runs?".
// It is the safety gate on apply: only PlanMatches means the completed plan
// still describes desired state.
type PlanState string

const (
	// PlanNone means no plan has completed for this installed template.
	PlanNone PlanState = "none"
	// PlanStale means a plan completed but desired has moved since.
	PlanStale PlanState = "stale"
	// PlanMatches means the completed plan is exactly what would run now.
	PlanMatches PlanState = "matches"
)

// LiveState answers "is anything pending?" by comparing desired against what
// the last apply put live. It gates no action on its own; it is what lets the
// UI distinguish an unapplied edit from a steady state.
type LiveState string

const (
	// LiveNever means nothing has been applied yet.
	LiveNever LiveState = "never"
	// LiveDiffers means desired has moved away from what is live.
	LiveDiffers LiveState = "differs"
	// LiveMatches means the last apply's intent equals desired. It does not
	// claim reality matches desired — that is drift, and needs a refresh.
	LiveMatches LiveState = "matches"
)

// DesiredConfig is the config a run started now would snapshot. It is a method
// rather than a bare field read so every caller agrees on one answer; there used
// to be a fallback to the install-time config here, copied into each call site,
// and the copies were free to disagree.
//
// The fallback is gone: desired_config_json is `not null default '{}'`, so a
// persisted row always has a desired config, and an empty one means the config
// really is empty rather than absent.
func (stackTemplate StackTemplate) DesiredConfig() json.RawMessage {
	return ConfigOrEmpty(stackTemplate.DesiredConfigJSON)
}

// PlanState reports whether the latest completed plan still describes desired
// state. A recorded plan whose config is missing reports PlanStale: the point of
// the gate is to refuse an apply nobody can vouch for, so anything unverifiable
// fails closed.
func (stackTemplate StackTemplate) PlanState() PlanState {
	if stackTemplate.PendingPlanRunID == "" {
		return PlanNone
	}
	if stackTemplate.matchesDesired(stackTemplate.plannedSnapshot()) {
		return PlanMatches
	}
	return PlanStale
}

// LiveState reports whether desired state has been applied. It fails closed the
// same way PlanState does — an unverifiable apply reads as pending work rather
// than as a steady state.
func (stackTemplate StackTemplate) LiveState() LiveState {
	if stackTemplate.LastAppliedRunID == "" {
		return LiveNever
	}
	if stackTemplate.matchesDesired(stackTemplate.appliedSnapshot()) {
		return LiveMatches
	}
	return LiveDiffers
}

// Applied reports whether the install's own page says applied: it is set to
// what was last applied, and its latest run is over and isn't a plan or an
// apply that failed. While a run is going, the page says what that is doing,
// and while its plan waits, that. latest is nil when it never ran. The web app
// draws the status itself (StackTemplateStatusLabel.tsx), and
// testdata/applied_cases.json holds the two together.
func (stackTemplate StackTemplate) Applied(latest *TemplateRun) bool {
	switch stackTemplate.Lifecycle {
	case StackTemplateDestroying, StackTemplateDestroyed, StackTemplateFailed:
		return false
	case StackTemplateActive, StackTemplateOrphaned:
	}
	if stackTemplate.LiveState() != LiveMatches {
		return false
	}
	if latest == nil {
		return true
	}
	return latest.Status.Terminal() && (latest.Status != TemplateRunFailed || latest.Operation == OperationDestroy)
}

// snapshot is one recorded (revision, config) pair. A stack template carries
// three of them — desired, planned, and applied — and every state it can be in
// is the distance between two, so a snapshot travels as one value rather than
// as two fields that a caller could pair up wrongly.
type snapshot struct {
	revisionID TemplateRevisionID
	configJSON json.RawMessage
}

// plannedSnapshot is what the latest completed plan ran against.
func (stackTemplate StackTemplate) plannedSnapshot() snapshot {
	return snapshot{
		revisionID: stackTemplate.PendingPlanTemplateRevisionID,
		configJSON: stackTemplate.PendingPlanConfigJSON,
	}
}

// appliedSnapshot is what the last successful apply put live.
func (stackTemplate StackTemplate) appliedSnapshot() snapshot {
	return snapshot{
		revisionID: stackTemplate.LastAppliedTemplateRevisionID,
		configJSON: stackTemplate.LastAppliedConfigJSON,
	}
}

// matchesDesired compares a recorded snapshot against desired. Both halves
// matter: a revision-only change leaves the config identical on both sides, and
// on an all-optional template both sides are '{}', so a config-only check would
// pass while the module version changed underneath.
func (stackTemplate StackTemplate) matchesDesired(recorded snapshot) bool {
	if recorded.revisionID != stackTemplate.DesiredTemplateRevisionID {
		return false
	}
	// Nil is "no config was ever recorded", which is not the same as "recorded
	// as empty". A template whose variables are all optional stores '{}' and
	// compares equal here like any other config. The store reads a recorded
	// config from its run, which always has one, so only a StackTemplate built
	// some other way can name a run with no config here; nothing vouches for
	// it, so it reads as pending work.
	if recorded.configJSON == nil {
		return false
	}
	return sameJSONConfig(recorded.configJSON, stackTemplate.DesiredConfig())
}

// sameJSONConfig compares two configs the way jsonb compares them. Comparing
// the bytes would be wrong: Postgres orders object keys by length then
// bytewise where Go sorts them alphabetically, and drops the original spacing,
// so two identical configs can differ byte-for-byte and the user would be told
// to re-plan forever. Unparseable input reports false so callers fail closed.
func sameJSONConfig(left json.RawMessage, right json.RawMessage) bool {
	leftValue, ok := DecodeConfig(left)
	if !ok {
		return false
	}
	rightValue, ok := DecodeConfig(right)
	if !ok {
		return false
	}
	return sameJSONValue(leftValue, rightValue)
}

// DecodeConfig parses a config, one JSON object, keeping each number as
// written. Decoding to float64 would make 9007199254740993 and
// 9007199254740992 one value, and a plan for one would pass the apply gate for
// the other (#693).
func DecodeConfig(config json.RawMessage) (map[string]any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(ConfigOrEmpty(config)))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, false
	}
	// A second value after the first is not one config.
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return object, true
}

// sameJSONValue compares decoded JSON structurally: objects by key whatever
// their order, arrays in order, numbers by exact value.
func sameJSONValue(left any, right any) bool {
	switch left := left.(type) {
	case map[string]any:
		right, ok := right.(map[string]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for key, value := range left {
			other, ok := right[key]
			if !ok || !sameJSONValue(value, other) {
				return false
			}
		}
		return true
	case []any:
		right, ok := right.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !sameJSONValue(left[i], right[i]) {
				return false
			}
		}
		return true
	case json.Number:
		right, ok := right.(json.Number)
		return ok && sameNumber(left, right)
	default: // string, bool or nil
		return left == right
	}
}

// sameNumber compares two JSON numbers by exact value, as jsonb's numeric
// does: 1.0 equals 1 and 1e2 equals 100, but no two distinct values are
// rounded together.
func sameNumber(left json.Number, right json.Number) bool {
	leftValue, ok := new(big.Rat).SetString(left.String())
	if !ok {
		return false
	}
	rightValue, ok := new(big.Rat).SetString(right.String())
	return ok && leftValue.Cmp(rightValue) == 0
}

// ConfigOrEmpty treats an empty config as the empty object it is persisted
// as, so a template installed with no config compares equal to a run that
// snapshotted '{}', and is stored and validated as one.
func ConfigOrEmpty(configJSON json.RawMessage) json.RawMessage {
	if len(configJSON) == 0 {
		return json.RawMessage(`{}`)
	}
	return configJSON
}
