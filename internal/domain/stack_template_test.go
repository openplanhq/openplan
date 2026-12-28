package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
)

// PlanState is the gate on apply (app.Service refuses an approval unless it
// reads PlanMatches), so these tests are the guard on "the plan someone
// reviewed is the plan that runs". Every case starts from a stack template in
// one known state and changes one fact.

// planReviewedForDesired is a stack template whose latest completed plan ran
// against exactly what is desired now: revision rev-2 with config {"size":"m"}.
// Nothing has been applied yet.
func planReviewedForDesired() domain.StackTemplate {
	return domain.StackTemplate{
		DesiredTemplateRevisionID:     "rev-2",
		DesiredConfigJSON:             json.RawMessage(`{"size":"m"}`),
		PendingPlanRunID:              "run-plan",
		PendingPlanTemplateRevisionID: "rev-2",
		PendingPlanConfigJSON:         json.RawMessage(`{"size":"m"}`),
	}
}

// appliedAsDesired is a stack template whose last successful apply ran with
// exactly what is desired now: revision rev-2 with config {"size":"m"}. No plan
// is pending.
func appliedAsDesired() domain.StackTemplate {
	return domain.StackTemplate{
		DesiredTemplateRevisionID:     "rev-2",
		DesiredConfigJSON:             json.RawMessage(`{"size":"m"}`),
		LastAppliedRunID:              "run-apply",
		LastAppliedTemplateRevisionID: "rev-2",
		LastAppliedConfigJSON:         json.RawMessage(`{"size":"m"}`),
	}
}

func TestPlanState_NoCompletedPlanIsNone(t *testing.T) {
	stackTemplate := domain.StackTemplate{
		DesiredTemplateRevisionID: "rev-2",
		DesiredConfigJSON:         json.RawMessage(`{"size":"m"}`),
	}

	assert.Equal(t, domain.PlanNone, stackTemplate.PlanState())
}

func TestPlanState_SnapshotWithoutPlanRunIDIsNone(t *testing.T) {
	// The run ID is what says a plan completed; a snapshot left behind without
	// one (the pending-plan clear) vouches for nothing.
	stackTemplate := planReviewedForDesired()
	stackTemplate.PendingPlanRunID = ""

	assert.Equal(t, domain.PlanNone, stackTemplate.PlanState())
}

func TestPlanState_PlanOfExactlyDesiredMatches(t *testing.T) {
	stackTemplate := planReviewedForDesired()

	assert.Equal(t, domain.PlanMatches, stackTemplate.PlanState())
}

func TestPlanState_DesiredConfigEditedAfterPlanIsStale(t *testing.T) {
	stackTemplate := planReviewedForDesired()
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"size":"l"}`)

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_DesiredRevisionChangedAfterPlanIsStale(t *testing.T) {
	// The config is identical on both sides; only the module version moved, so
	// a config-only comparison would wrongly pass.
	stackTemplate := planReviewedForDesired()
	stackTemplate.DesiredTemplateRevisionID = "rev-3"

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_RevisionChangeOnEmptyConfigIsStale(t *testing.T) {
	// An all-optional template stores '{}' on both sides: the revision is the
	// only thing that can tell the plans apart.
	stackTemplate := planReviewedForDesired()
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{}`)
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{}`)
	stackTemplate.DesiredTemplateRevisionID = "rev-3"

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_RecordedPlanWithEmptyRevisionIsStale(t *testing.T) {
	// The revision columns are text not null default '', so a plan row can
	// carry a run ID and no revision. Nothing says which module it planned,
	// so it must not open the gate.
	stackTemplate := planReviewedForDesired()
	stackTemplate.PendingPlanTemplateRevisionID = ""

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_RecordedPlanWithNilConfigIsStale(t *testing.T) {
	// A plan run whose config snapshot is null cannot be vouched for, so it
	// fails closed even when desired is empty and would otherwise compare equal.
	stackTemplate := planReviewedForDesired()
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{}`)
	stackTemplate.PendingPlanConfigJSON = nil

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_PlanWithEmptyObjectMatchesDesiredWithNoConfig(t *testing.T) {
	// A desired config that was never set is the '{}' it is persisted as.
	stackTemplate := planReviewedForDesired()
	stackTemplate.DesiredConfigJSON = nil
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{}`)

	assert.Equal(t, domain.PlanMatches, stackTemplate.PlanState())
}

func TestPlanState_InstalledConfigIsNotDesired(t *testing.T) {
	// Install-time config is history; it used to be a fallback for desired.
	// Desired is unset (so '{}'), the plan ran with '{}', and an install-time
	// config of {"size":"s"} must not make the plan read as stale.
	stackTemplate := planReviewedForDesired()
	stackTemplate.InstalledConfigJSON = json.RawMessage(`{"size":"s"}`)
	stackTemplate.DesiredConfigJSON = nil
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{}`)

	assert.Equal(t, domain.PlanMatches, stackTemplate.PlanState())
}

func TestPlanState_ConfigsEqualAsJSONButNotAsBytesMatch(t *testing.T) {
	// jsonb hands keys back in its own order (length, then bytes) and without
	// the original spacing, so a byte comparison would demand a re-plan forever.
	cases := map[string]struct {
		planned string
		desired string
	}{
		"keys in jsonb order":     {planned: `{"zone":"a","region":"eu"}`, desired: `{"region":"eu","zone":"a"}`},
		"whitespace differs":      {planned: `{ "size" : "m" }`, desired: `{"size":"m"}`},
		"nested keys reordered":   {planned: `{"tags":{"b":"2","a":"1"}}`, desired: `{"tags":{"a":"1","b":"2"}}`},
		"number spelled two ways": {planned: `{"count":1.0}`, desired: `{"count":1}`},
		// jsonb compares numbers by value (checked against postgres:16).
		"number with an exponent":   {planned: `{"count":1e2}`, desired: `{"count":100}`},
		"number with trailing zero": {planned: `{"ratio":0.50}`, desired: `{"ratio":0.5}`},
		"negative zero":             {planned: `{"offset":-0}`, desired: `{"offset":0}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stackTemplate := planReviewedForDesired()
			stackTemplate.PendingPlanConfigJSON = json.RawMessage(tc.planned)
			stackTemplate.DesiredConfigJSON = json.RawMessage(tc.desired)

			assert.Equal(t, domain.PlanMatches, stackTemplate.PlanState())
		})
	}
}

func TestPlanState_ConfigsThatDifferInValueAreStale(t *testing.T) {
	cases := map[string]struct {
		planned string
		desired string
	}{
		"list order differs":         {planned: `{"zones":["a","b"]}`, desired: `{"zones":["b","a"]}`},
		"key added":                  {planned: `{"size":"m"}`, desired: `{"size":"m","count":2}`},
		"key removed":                {planned: `{"size":"m","count":2}`, desired: `{"size":"m"}`},
		"explicit null versus unset": {planned: `{"size":null}`, desired: `{}`},
		"string versus number":       {planned: `{"count":"2"}`, desired: `{"count":2}`},
		"nested value changed":       {planned: `{"tags":{"env":"dev"}}`, desired: `{"tags":{"env":"prod"}}`},
		// Both pairs are distinct in jsonb but the same float64 (#693): read
		// as floats, a plan for one value would pass the apply gate for the
		// other.
		"integers past 2^53 one apart":  {planned: `{"id":9007199254740993}`, desired: `{"id":9007199254740992}`},
		"decimals past float precision": {planned: `{"ratio":0.1}`, desired: `{"ratio":0.10000000000000000001}`},
		"nested numbers past 2^53":      {planned: `{"ids":[9007199254740993]}`, desired: `{"ids":[9007199254740992]}`},
		"list item added":               {planned: `{"zones":["a"]}`, desired: `{"zones":["a","b"]}`},
		"boolean flipped":               {planned: `{"enabled":true}`, desired: `{"enabled":false}`},
		"null versus a value":           {planned: `{"size":null}`, desired: `{"size":"m"}`},
		"same size, another key":        {planned: `{"size":null}`, desired: `{"zone":null}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stackTemplate := planReviewedForDesired()
			stackTemplate.PendingPlanConfigJSON = json.RawMessage(tc.planned)
			stackTemplate.DesiredConfigJSON = json.RawMessage(tc.desired)

			assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
		})
	}
}

func TestPlanState_UnparseablePlannedConfigIsStale(t *testing.T) {
	stackTemplate := planReviewedForDesired()
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{"size":`)

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_UnparseableDesiredConfigIsStale(t *testing.T) {
	stackTemplate := planReviewedForDesired()
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"size":`)

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_IdenticalUnparseableConfigsAreStale(t *testing.T) {
	// Equal bytes are not evidence of an equal config: what cannot be parsed
	// cannot be vouched for, so the gate stays shut.
	stackTemplate := planReviewedForDesired()
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{"size":`)
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"size":`)

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestPlanState_IgnoresWhatIsLive(t *testing.T) {
	// The gate compares the plan with desired only; an older apply of another
	// revision and config has no say in it.
	stackTemplate := planReviewedForDesired()
	stackTemplate.LastAppliedRunID = "run-old"
	stackTemplate.LastAppliedTemplateRevisionID = "rev-1"
	stackTemplate.LastAppliedConfigJSON = json.RawMessage(`{"size":"s"}`)

	assert.Equal(t, domain.PlanMatches, stackTemplate.PlanState())
}

// @openspec ui/installed-template#never-applied
func TestLiveState_NothingAppliedIsNever(t *testing.T) {
	stackTemplate := planReviewedForDesired()

	assert.Equal(t, domain.LiveNever, stackTemplate.LiveState())
}

func TestLiveState_SnapshotWithoutApplyRunIDIsNever(t *testing.T) {
	stackTemplate := appliedAsDesired()
	stackTemplate.LastAppliedRunID = ""

	assert.Equal(t, domain.LiveNever, stackTemplate.LiveState())
}

// @openspec ui/installed-template#still-set-to-what-was-applied
func TestLiveState_ApplyOfExactlyDesiredMatches(t *testing.T) {
	stackTemplate := appliedAsDesired()

	assert.Equal(t, domain.LiveMatches, stackTemplate.LiveState())
}

// @openspec ui/installed-template#changed-since-the-last-apply
// @openspec ui/variables#the-state-after-a-save
func TestLiveState_DesiredConfigEditedAfterApplyDiffers(t *testing.T) {
	stackTemplate := appliedAsDesired()
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"size":"l"}`)

	assert.Equal(t, domain.LiveDiffers, stackTemplate.LiveState())
}

// @openspec ui/installed-template#changed-since-the-last-apply
func TestLiveState_DesiredRevisionChangedAfterApplyDiffers(t *testing.T) {
	stackTemplate := appliedAsDesired()
	stackTemplate.DesiredTemplateRevisionID = "rev-3"

	assert.Equal(t, domain.LiveDiffers, stackTemplate.LiveState())
}

func TestLiveState_AppliedWithEmptyRevisionDiffers(t *testing.T) {
	// The same default '' as a plan's: an apply that does not say which
	// module it applied reads as pending work.
	stackTemplate := appliedAsDesired()
	stackTemplate.LastAppliedTemplateRevisionID = ""

	assert.Equal(t, domain.LiveDiffers, stackTemplate.LiveState())
}

func TestLiveState_AppliedWithNilConfigDiffers(t *testing.T) {
	// An apply recorded without its config cannot be vouched for, so it reads
	// as pending work rather than a steady state.
	stackTemplate := appliedAsDesired()
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{}`)
	stackTemplate.LastAppliedConfigJSON = nil

	assert.Equal(t, domain.LiveDiffers, stackTemplate.LiveState())
}

func TestLiveState_ConfigEqualAsJSONButNotAsBytesMatches(t *testing.T) {
	stackTemplate := appliedAsDesired()
	stackTemplate.LastAppliedConfigJSON = json.RawMessage(`{"zone":"a","region":"eu"}`)
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"region":"eu","zone":"a"}`)

	assert.Equal(t, domain.LiveMatches, stackTemplate.LiveState())
}

func TestPlanState_PlannedConfigWithASecondValueIsStale(t *testing.T) {
	// Two JSON values are not one config, even when the first matches:
	// fail closed rather than read only the first.
	stackTemplate := planReviewedForDesired()
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{"size":"m"} {"size":"l"}`)

	assert.Equal(t, domain.PlanStale, stackTemplate.PlanState())
}

func TestLiveState_IntegersPast2To53OneApartDiffer(t *testing.T) {
	// The same float64, distinct in jsonb (#693).
	stackTemplate := appliedAsDesired()
	stackTemplate.LastAppliedConfigJSON = json.RawMessage(`{"id":9007199254740993}`)
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"id":9007199254740992}`)

	assert.Equal(t, domain.LiveDiffers, stackTemplate.LiveState())
}

func TestLiveState_UnparseableAppliedConfigDiffers(t *testing.T) {
	stackTemplate := appliedAsDesired()
	stackTemplate.LastAppliedConfigJSON = json.RawMessage(`not json`)

	assert.Equal(t, domain.LiveDiffers, stackTemplate.LiveState())
}

func TestLiveState_IgnoresThePendingPlan(t *testing.T) {
	// A plan of something else waiting for approval is not live yet.
	stackTemplate := appliedAsDesired()
	stackTemplate.PendingPlanRunID = "run-plan"
	stackTemplate.PendingPlanTemplateRevisionID = "rev-3"
	stackTemplate.PendingPlanConfigJSON = json.RawMessage(`{"size":"l"}`)

	assert.Equal(t, domain.LiveMatches, stackTemplate.LiveState())
}

func TestDesiredConfig_UnsetIsEmptyObject(t *testing.T) {
	stackTemplate := domain.StackTemplate{InstalledConfigJSON: json.RawMessage(`{"size":"s"}`)}

	assert.JSONEq(t, `{}`, string(stackTemplate.DesiredConfig()))
}

func TestDesiredConfig_SetIsReturnedAsIs(t *testing.T) {
	stackTemplate := domain.StackTemplate{DesiredConfigJSON: json.RawMessage(`{"size":"m"}`)}

	assert.Equal(t, json.RawMessage(`{"size":"m"}`), stackTemplate.DesiredConfig())
}

func TestConfigOrEmpty_NilIsEmptyObject(t *testing.T) {
	assert.Equal(t, json.RawMessage(`{}`), domain.ConfigOrEmpty(nil))
}

func TestConfigOrEmpty_ZeroLengthIsEmptyObject(t *testing.T) {
	assert.Equal(t, json.RawMessage(`{}`), domain.ConfigOrEmpty(json.RawMessage{}))
}

func TestConfigOrEmpty_NonEmptyIsUnchanged(t *testing.T) {
	assert.Equal(t, json.RawMessage(`{"size":"m"}`), domain.ConfigOrEmpty(json.RawMessage(`{"size":"m"}`)))
}

func TestStackTemplateLifecycle_KnownStatesAreValid(t *testing.T) {
	cases := []domain.StackTemplateLifecycle{
		domain.StackTemplateActive,
		domain.StackTemplateDestroying,
		domain.StackTemplateDestroyed,
		domain.StackTemplateFailed,
		domain.StackTemplateOrphaned,
	}
	for _, lifecycle := range cases {
		t.Run(string(lifecycle), func(t *testing.T) {
			assert.True(t, lifecycle.Valid())
		})
	}
}

func TestStackTemplateLifecycle_UnknownStatesAreInvalid(t *testing.T) {
	cases := []domain.StackTemplateLifecycle{"", "deleted", "Active"}
	for _, lifecycle := range cases {
		t.Run(string(lifecycle), func(t *testing.T) {
			assert.False(t, lifecycle.Valid())
		})
	}
}

// CanRun is the lifecycle's half of StartTemplateRun's gate.

var everyOperation = []domain.OperationType{domain.OperationPlan, domain.OperationApply, domain.OperationDestroy}

func TestStackTemplateLifecycle_ActiveCanRunEveryOperation(t *testing.T) {
	for _, operation := range everyOperation {
		t.Run(string(operation), func(t *testing.T) {
			assert.True(t, domain.StackTemplateActive.CanRun(operation))
		})
	}
}

// What a destroy that failed part way didn't reach is still up, and a second
// destroy is how it comes down (#576).
func TestStackTemplateLifecycle_FailedCanRunADestroy(t *testing.T) {
	assert.True(t, domain.StackTemplateFailed.CanRun(domain.OperationDestroy))
}

func TestStackTemplateLifecycle_FailedCannotRunAPlanOrAnApply(t *testing.T) {
	for _, operation := range []domain.OperationType{domain.OperationPlan, domain.OperationApply} {
		t.Run(string(operation), func(t *testing.T) {
			assert.False(t, domain.StackTemplateFailed.CanRun(operation))
		})
	}
}

func TestStackTemplateLifecycle_EveryOtherLifecycleCanRunNothing(t *testing.T) {
	lifecycles := []domain.StackTemplateLifecycle{domain.StackTemplateDestroying, domain.StackTemplateDestroyed, domain.StackTemplateOrphaned, ""}
	for _, lifecycle := range lifecycles {
		for _, operation := range everyOperation {
			t.Run(string(lifecycle)+"/"+string(operation), func(t *testing.T) {
				assert.False(t, lifecycle.CanRun(operation))
			})
		}
	}
}
