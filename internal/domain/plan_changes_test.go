package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
)

// @openspec ui/run#the-order-of-the-changes
func TestSortPlanResourceChanges_OrdersRemovalsFirstThenChangesThenAdditionsThenTheRest(t *testing.T) {
	// Every action gets the same address, so action alone decides the order.
	changes := []domain.PlanResourceChange{
		{Address: "x", Action: "read"},
		{Address: "x", Action: domain.PlanChangeImport},
		{Address: "x", Action: domain.PlanChangeCreate},
		{Address: "x", Action: domain.PlanChangeUpdate},
		{Address: "x", Action: domain.PlanChangeDestroy},
		{Address: "x", Action: domain.PlanChangeReplace},
	}

	domain.SortPlanResourceChanges(changes)

	assert.Equal(t, []domain.PlanChangeAction{
		domain.PlanChangeReplace,
		domain.PlanChangeDestroy,
		domain.PlanChangeUpdate,
		domain.PlanChangeCreate,
		domain.PlanChangeImport,
		"read", // an action the parser does not know comes last
	}, actionsOf(changes))
}

// @openspec ui/run#the-order-of-the-changes
func TestSortPlanResourceChanges_OrdersSameActionByAddress(t *testing.T) {
	changes := []domain.PlanResourceChange{
		{Address: "aws_s3_bucket.logs", Action: domain.PlanChangeCreate},
		{Address: "aws_iam_role.app", Action: domain.PlanChangeCreate},
		{Address: "aws_s3_bucket.data", Action: domain.PlanChangeCreate},
	}

	domain.SortPlanResourceChanges(changes)

	assert.Equal(t, []string{"aws_iam_role.app", "aws_s3_bucket.data", "aws_s3_bucket.logs"}, addressesOf(changes))
}

// @openspec ui/run#the-order-of-the-changes
func TestSortPlanResourceChanges_ForgetImportAndMoveShareARankAndSortByAddress(t *testing.T) {
	changes := []domain.PlanResourceChange{
		{Address: "c", Action: domain.PlanChangeForget},
		{Address: "a", Action: domain.PlanChangeMove},
		{Address: "b", Action: domain.PlanChangeImport},
	}

	domain.SortPlanResourceChanges(changes)

	assert.Equal(t, []string{"a", "b", "c"}, addressesOf(changes))
}

func TestSortPlanResourceChanges_OrdersSameAddressByDeposedKey(t *testing.T) {
	changes := []domain.PlanResourceChange{
		{Address: "aws_instance.web", Action: domain.PlanChangeDestroy, Deposed: "bbbb"},
		{Address: "aws_instance.web", Action: domain.PlanChangeDestroy, Deposed: "aaaa"},
		{Address: "aws_instance.web", Action: domain.PlanChangeDestroy},
	}

	domain.SortPlanResourceChanges(changes)

	assert.Equal(t, []string{"", "aaaa", "bbbb"}, deposedOf(changes))
}

func TestPlanChangesValidate_AcceptsCompleteList(t *testing.T) {
	changes := domain.PlanChanges{Changes: []domain.PlanResourceChange{validChange()}, Total: 1}

	assert.NoError(t, changes.Validate())
}

func TestPlanChangesValidate_AcceptsEmptyPlan(t *testing.T) {
	assert.NoError(t, domain.PlanChanges{}.Validate())
}

func TestPlanChangesValidate_AcceptsTruncatedListThatSaysSo(t *testing.T) {
	changes := domain.PlanChanges{Changes: []domain.PlanResourceChange{validChange()}, Total: 5, Truncated: true}

	assert.NoError(t, changes.Validate())
}

func TestPlanChangesValidate_AcceptsExactlyTheRowLimit(t *testing.T) {
	// MaxPlanResourceChanges is 1000.
	changes := domain.PlanChanges{Changes: changesOf(1000), Total: 1000}

	assert.NoError(t, changes.Validate())
}

func TestPlanChangesValidate_RefusesOneRowOverTheLimit(t *testing.T) {
	changes := domain.PlanChanges{Changes: changesOf(1001), Total: 1001}

	assert.Error(t, changes.Validate())
}

func TestPlanChangesValidate_AcceptsTotalAtItsLimit(t *testing.T) {
	// The total limit is 1<<24 = 16777216.
	changes := domain.PlanChanges{Total: 16777216, Truncated: true}

	assert.NoError(t, changes.Validate())
}

func TestPlanChangesValidate_RefusesTotalOverItsLimit(t *testing.T) {
	changes := domain.PlanChanges{Total: 16777217, Truncated: true}

	assert.Error(t, changes.Validate())
}

func TestPlanChangesValidate_RefusesTotalBelowTheListedCount(t *testing.T) {
	changes := domain.PlanChanges{Changes: changesOf(2), Total: 1}

	assert.Error(t, changes.Validate())
}

func TestPlanChangesValidate_RefusesNegativeTotal(t *testing.T) {
	changes := domain.PlanChanges{Total: -1}

	assert.Error(t, changes.Validate())
}

func TestPlanChangesValidate_RefusesCutListNotMarkedTruncated(t *testing.T) {
	changes := domain.PlanChanges{Changes: changesOf(1), Total: 2}

	assert.Error(t, changes.Validate())
}

func TestPlanChangesValidate_RefusesCompleteListMarkedTruncated(t *testing.T) {
	changes := domain.PlanChanges{Changes: changesOf(1), Total: 1, Truncated: true}

	assert.Error(t, changes.Validate())
}

func TestPlanChangesValidate_AcceptsActionTheParserDoesNotKnow(t *testing.T) {
	// tofu may add actions in a minor version; they are kept, not refused.
	change := validChange()
	change.Action = "read"

	assert.NoError(t, listOf(change).Validate())
}

func TestPlanChangesValidate_AcceptsTextFieldAtItsLimit(t *testing.T) {
	// Text fields are capped at 2048 bytes.
	change := validChange()
	change.ActionReason = strings.Repeat("r", 2048)

	assert.NoError(t, listOf(change).Validate())
}

func TestPlanChangesValidate_AcceptsValueAtItsLimit(t *testing.T) {
	// MaxPlanChangeValueBytes is 16384: a JSON string of 16382 characters plus
	// its two quotes.
	change := validChange()
	change.After = json.RawMessage(`"` + strings.Repeat("v", 16382) + `"`)

	assert.NoError(t, listOf(change).Validate())
}

func TestPlanChangesValidate_AcceptsEscapedBackslashBeforeU0000(t *testing.T) {
	// `"\\u0000"` decodes to a backslash and the text u0000, not a NUL; a
	// search for the escape sequence would wrongly refuse it.
	change := validChange()
	change.After = json.RawMessage(`{"path":"C:\\u0000"}`)

	assert.NoError(t, listOf(change).Validate())
}

func TestPlanChangesValidate_RefusesChangeAHostileExecutorCouldSend(t *testing.T) {
	// The changes come from a sandbox running the template's own code. Each
	// row breaks one rule on an otherwise valid change.
	cases := map[string]func(*domain.PlanResourceChange){
		"no address":                  func(c *domain.PlanResourceChange) { c.Address = "" },
		"no action":                   func(c *domain.PlanResourceChange) { c.Action = "" },
		"text field one byte over":    func(c *domain.PlanResourceChange) { c.ActionReason = strings.Repeat("r", 2049) },
		"address not UTF-8":           func(c *domain.PlanResourceChange) { c.Address = "aws_s3_bucket.\xff" },
		"value one byte over":         func(c *domain.PlanResourceChange) { c.After = json.RawMessage(`"` + strings.Repeat("v", 16383) + `"`) },
		"value not JSON":              func(c *domain.PlanResourceChange) { c.Before = json.RawMessage(`{"size":`) },
		"replace paths not JSON":      func(c *domain.PlanResourceChange) { c.ReplacePaths = json.RawMessage(`[[`) },
		"NUL in a value string":       func(c *domain.PlanResourceChange) { c.After = json.RawMessage(`{"name":"a\u0000b"}`) },
		"NUL in a value key":          func(c *domain.PlanResourceChange) { c.After = json.RawMessage(`{"a\u0000b":"x"}`) },
		"NUL in a nested list string": func(c *domain.PlanResourceChange) { c.Before = json.RawMessage(`{"tags":[["ok","\u0000"]]}`) },
	}
	for name, breakRule := range cases {
		t.Run(name, func(t *testing.T) {
			change := validChange()
			breakRule(&change)

			assert.Error(t, listOf(change).Validate())
		})
	}
}

func TestPlanChangesValidate_RefusesNULInAnyTextField(t *testing.T) {
	// Postgres text cannot hold a NUL, and every one of these fields is
	// stored as text.
	cases := map[string]func(*domain.PlanResourceChange){
		"address":          func(c *domain.PlanResourceChange) { c.Address = "aws_s3_bucket.\x00" },
		"previous address": func(c *domain.PlanResourceChange) { c.PreviousAddress = "aws_s3_bucket.\x00" },
		"module address":   func(c *domain.PlanResourceChange) { c.ModuleAddress = "module.\x00" },
		"mode":             func(c *domain.PlanResourceChange) { c.Mode = "managed\x00" },
		"type":             func(c *domain.PlanResourceChange) { c.Type = "aws_s3_bucket\x00" },
		"name":             func(c *domain.PlanResourceChange) { c.Name = "lo\x00gs" },
		"provider name":    func(c *domain.PlanResourceChange) { c.ProviderName = "aws\x00" },
		"deposed":          func(c *domain.PlanResourceChange) { c.Deposed = "\x00" },
		"action":           func(c *domain.PlanResourceChange) { c.Action = "create\x00" },
		"action reason":    func(c *domain.PlanResourceChange) { c.ActionReason = "\x00" },
		"importing ID":     func(c *domain.PlanResourceChange) { c.ImportingID = "bucket\x00" },
	}
	for name, breakRule := range cases {
		t.Run(name, func(t *testing.T) {
			change := validChange()
			breakRule(&change)

			assert.Error(t, listOf(change).Validate())
		})
	}
}

func TestPlanChangesValidate_RefusesBadRowAfterGoodOnes(t *testing.T) {
	bad := validChange()
	bad.Address = ""
	changes := domain.PlanChanges{Changes: append(changesOf(2), bad), Total: 3}

	assert.Error(t, changes.Validate())
}

// validChange is one resource change that passes every rule, for a test to
// break one of.
func validChange() domain.PlanResourceChange {
	return domain.PlanResourceChange{
		Address:      "aws_s3_bucket.logs",
		Mode:         "managed",
		Type:         "aws_s3_bucket",
		Name:         "logs",
		ProviderName: "registry.opentofu.org/hashicorp/aws",
		Action:       domain.PlanChangeCreate,
		After:        json.RawMessage(`{"bucket":"logs"}`),
	}
}

// listOf is a complete, untruncated list holding only change.
func listOf(change domain.PlanResourceChange) domain.PlanChanges {
	return domain.PlanChanges{Changes: []domain.PlanResourceChange{change}, Total: 1}
}

func changesOf(n int) []domain.PlanResourceChange {
	changes := make([]domain.PlanResourceChange, n)
	for i := range changes {
		changes[i] = validChange()
	}
	return changes
}

func actionsOf(changes []domain.PlanResourceChange) []domain.PlanChangeAction {
	actions := make([]domain.PlanChangeAction, len(changes))
	for i, change := range changes {
		actions[i] = change.Action
	}
	return actions
}

func addressesOf(changes []domain.PlanResourceChange) []string {
	addresses := make([]string, len(changes))
	for i, change := range changes {
		addresses[i] = change.Address
	}
	return addresses
}

func deposedOf(changes []domain.PlanResourceChange) []string {
	deposed := make([]string, len(changes))
	for i, change := range changes {
		deposed[i] = change.Deposed
	}
	return deposed
}
