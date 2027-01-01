package app_test

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// Desired state (a template's revision and config) is what a run snapshots
// and a plan vouches for. These cover the rule that keeps a waiting plan
// honest (desired can't move while a run is in flight), what a desired config
// may hold, and what a started run snapshots.

// operator can run and edit the fixture's stack template.
const operator = "olly"

// @openspec ui/variables#a-plan-waits
func TestUpdateStackTemplateConfig_RefusedWhileAPlanWaitsForApproval(t *testing.T) {
	// The apply gate is only the backstop; this is the rule that keeps a
	// waiting plan describing desired state.
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`),
	})

	var inFlight *app.RunInFlightError
	require.ErrorAs(t, err, &inFlight)
	assert.Equal(t, app.RunInFlightError{RunNumber: apptest.RunNumber, Status: domain.TemplateRunWaitingApproval}, *inFlight)
	assert.JSONEq(t, `{"size":"m"}`, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON))
}

// @openspec ui/change-revision#a-run-in-the-way
func TestChangeStackTemplateRevision_RefusedWhileAPlanWaitsForApproval(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GivenRevision("rev-3", apptest.SizeVariable)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-3",
	})

	require.ErrorIs(t, err, app.ErrTemplateRunInFlight)
	assert.Equal(t, apptest.RevisionID, w.Store.StackTemplates[apptest.StackTemplateID].DesiredTemplateRevisionID)
}

// @openspec ui/variables#a-value-you-change
func TestUpdateStackTemplateConfig_StoresAValidConfigAsDesired(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`),
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{"size":"l"}`, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON))
}

// fieldProblem is a FieldError reduced to where it is and what it is.
type fieldProblem struct {
	Path  []string
	Issue app.Issue
}

func fieldProblems(err error) []fieldProblem {
	problems := []fieldProblem{}
	for _, fieldErr := range app.FieldErrors(err) {
		problems = append(problems, fieldProblem{Path: fieldErr.Path, Issue: fieldErr.Issue})
	}
	return problems
}

// @openspec ui/variables#a-value-of-the-wrong-type
// @openspec ui/variables#a-required-value-left-empty
func TestUpdateStackTemplateConfig_ReportsEveryBadVariableUnderItsOwnField(t *testing.T) {
	// One answer marks every field: each sent value's problem in name order,
	// then missing required variables in declared order.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision(apptest.RevisionID,
		domain.TemplateVariable{Name: "region", TypeExpression: "string", Required: true},
		domain.TemplateVariable{Name: "size", TypeExpression: "string"},
		domain.TemplateVariable{Name: "password", TypeExpression: "string", Sensitive: true},
		domain.TemplateVariable{Name: "count", TypeExpression: "number"},
	)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID,
		ConfigJSON: json.RawMessage(`{"zzz":1,"password":"hunter2","count":"many","size":null}`),
	})

	require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
	assert.Equal(t, []fieldProblem{
		{Path: []string{"config", "count"}, Issue: app.IssueInvalid},
		{Path: []string{"config", "password"}, Issue: app.IssueSensitive},
		{Path: []string{"config", "size"}, Issue: app.IssueNull},
		{Path: []string{"config", "zzz"}, Issue: app.IssueUnknown},
		{Path: []string{"config", "region"}, Issue: app.IssueRequired},
	}, fieldProblems(err))
	assert.JSONEq(t, `{"size":"m"}`, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON))
}

// @openspec backend/auth/visibility#a-value-for-a-sensitive-variable
func TestUpdateStackTemplateConfig_SensitiveValueIsNeverStored(t *testing.T) {
	// Config is stored in the clear and shown to every viewer of the stack.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision(apptest.RevisionID, domain.TemplateVariable{Name: "password", TypeExpression: "string", Sensitive: true})
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"password":"hunter2"}`),
	})

	require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
	assert.NotContains(t, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON), "hunter2")
}

// @openspec backend/auth/visibility#a-value-for-a-sensitive-variable
func TestAddTemplateToStack_SensitiveValueIsRefusedAndNothingInstalled(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GivenRevision(apptest.RevisionID, domain.TemplateVariable{Name: "password", TypeExpression: "string", Sensitive: true})
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.AddTemplateToStack(apptest.As(operator), app.AddTemplateToStackCommand{
		TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateRevisionID: apptest.RevisionID, ConfigJSON: json.RawMessage(`{"password":"hunter2"}`),
	})

	assert.Equal(t, []fieldProblem{{Path: []string{"config", "password"}, Issue: app.IssueSensitive}}, fieldProblems(err))
	assert.Empty(t, w.Store.StackTemplates)
}

// @openspec backend/auth/visibility#a-value-for-a-sensitive-variable
func TestChangeStackTemplateRevision_SensitiveValueIsRefusedAndTheRevisionStays(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision("rev-3", domain.TemplateVariable{Name: "password", TypeExpression: "string", Sensitive: true})
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-3",
		ConfigJSON: json.RawMessage(`{"password":"hunter2"}`),
	})

	assert.Equal(t, []fieldProblem{{Path: []string{"config", "password"}, Issue: app.IssueSensitive}}, fieldProblems(err))
	stored := w.Store.StackTemplates[apptest.StackTemplateID]
	assert.Equal(t, apptest.RevisionID, stored.DesiredTemplateRevisionID)
	assert.JSONEq(t, `{"size":"m"}`, string(stored.DesiredConfigJSON))
}

// The default is the template's to write, and only the type is asked about: this
// one can't be worked out, and the value is checked all the same.
func TestUpdateStackTemplateConfig_ChecksAValueWithoutWorkingOutItsTypesDefaults(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision(apptest.RevisionID, domain.TemplateVariable{
		Name: "node", TypeExpression: "object({ pool = object({ size = optional(number, var.size) }) })",
	})
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"node":{"pool":{"size":"big"}}}`),
	})

	problems := app.FieldErrors(err)
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0].Message, "node.pool.size: ")
}

// variablesWorld is the idle template, its revision declaring variables.
func variablesWorld(t *testing.T, variables ...domain.TemplateVariable) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision(apptest.RevisionID, variables...)
	w.GrantStack(operator, authorization.RelationOperator)
	return w
}

// nodeWorld is the idle template, its revision declaring node, of that type.
func nodeWorld(t *testing.T, typeExpression string) *apptest.World {
	t.Helper()
	return variablesWorld(t, domain.TemplateVariable{Name: "node", TypeExpression: typeExpression})
}

// The api doesn't parse a type that is long, or slow to parse for its length,
// and leaves the value unchecked, as with any type it can't read: tofu has the
// last word.
func TestUpdateStackTemplateConfig_DoesNotReadATypeTooLargeOrTooSlow(t *testing.T) {
	deep := strings.Repeat("list(", 101) + "number" + strings.Repeat(")", 101)
	cases := map[string]string{
		"brackets a hundred thousand deep": strings.Repeat("(", 100_000),
		"lists 101 deep":                   deep,
		"that deep after a comment":        "/*" + strings.Repeat(")", 200) + "*/" + deep,
		"signs 101 deep":                   "object({ a = optional(number, " + strings.Repeat("-", 101) + "1) })",
		"over 64 KiB":                      "number /*" + strings.Repeat("x", 64<<10) + "*/",
		"a default of 1,001 dollar signs":  `object({ a = optional(string, "` + strings.Repeat("$", 1_001) + `") })`,
		"a default of 1,001 empty lines":   "object({ a = optional(string, <<E\n" + strings.Repeat("\n", 1_001) + "E\n) })",
		"a default's name of 1,002 parts":  "object({ a = optional(string, " + strings.Repeat("a::", 1_001) + "a()) })",
	}
	for name, typeExpression := range cases {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, updateConfig(nodeWorld(t, typeExpression), `{"node":"no such thing"}`))
		})
	}
}

func TestUpdateStackTemplateConfig_ReadsTypesOf512KiBInAll(t *testing.T) {
	// Each type is 64 KiB, so the eighth is the last one read.
	typeExpression := "number /*" + strings.Repeat("x", 64<<10-11) + "*/"
	w := variablesWorld(t,
		domain.TemplateVariable{Name: "a1", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a2", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a3", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a4", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a5", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a6", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a7", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a8", TypeExpression: typeExpression},
		domain.TemplateVariable{Name: "a9", TypeExpression: typeExpression},
	)

	err := updateConfig(w, `{"a1":1,"a2":1,"a3":1,"a4":1,"a5":1,"a6":1,"a7":1,"a8":"x","a9":"x"}`)

	assert.Equal(t, []fieldProblem{{Path: []string{"config", "a8"}, Issue: app.IssueInvalid}}, fieldProblems(err))
}

// The wording after the path is cty's, as in Terraform's own errors.
func TestUpdateStackTemplateConfig_SaysWhereAValueDoesNotFitItsType(t *testing.T) {
	cases := map[string]struct{ typeExpression, value, message string }{
		"an element of a list":              {"list(number)", `[1,"a"]`, `node[1]: a number is required`},
		"an element of a set":               {"set(number)", `[1,"a"]`, `node[1]: a number is required`},
		"an element of a tuple":             {"tuple([string, bool])", `["a","yes"]`, `node[1]: a bool is required`},
		"a tuple too short":                 {"tuple([string, bool])", `["a"]`, `node: tuple required`},
		"a tuple too long":                  {"tuple([string])", `["a","b"]`, `node: tuple required`},
		"deep inside a map":                 {"map(list(number))", `{"cpu":[1],"mem":["a"]}`, `node["mem"][0]: a number is required`},
		"four members of a map":             {"map(number)", `{"d":"x","c":"x","b":"x","a":"x"}`, `node["a"]: a number is required`},
		"four attributes":                   {"object({ a = bool, b = bool, c = bool, d = bool })", `{"d":"x","c":"x","b":"x","a":"x"}`, `node.a: a bool is required`},
		"an attribute deep inside":          {"object({ pools = list(object({ size = number })) })", `{"pools":[{"size":1},{"size":"a"}]}`, `node.pools[1].size: a number is required`},
		"a missing attribute":               {"list(object({ name = string, size = number }))", `[{"name":"a","size":1},{"name":"b"}]`, `node[1]: attribute "size" is required`},
		"two missing attributes":            {"object({ name = string, size = number, zone = optional(string) })", `{}`, `node: attributes "name" and "size" are required`},
		"one missing beside an optional":    {"object({ name = string, zone = optional(string) })", `{"zone":"z"}`, `node: attribute "name" is required`},
		"an attribute in another form":      {"object({ café = number })", `{"café":"a"}`, "node.café: a number is required"},
		"a bool for a number":               {"number", `true`, `node: number required, but have bool`},
		"a number for a bool":               {"bool", `1`, `node: bool required, but have number`},
		"a list for a string":               {"list(string)", `["a",["b"]]`, `node[1]: string required, but have tuple`},
		"a string for a list":               {"list(string)", `"a"`, `node: list of string required, but have string`},
		"a list for an object":              {"object({ name = string })", `["a"]`, `node: object required, but have tuple`},
		"an object for a list":              {"list(string)", `{"a":"b"}`, `node: list of string required`},
		"a list beside a string in a map":   {"map(any)", `{"a":"x","b":["y"]}`, `node: all map elements must have the same type`},
		"an object beside a list in a list": {"list(any)", `[["a"],{"b":1}]`, `node: all list elements must have the same type`},
	}
	for name, sent := range cases {
		t.Run(name, func(t *testing.T) {
			err := updateConfig(nodeWorld(t, sent.typeExpression), `{"node":`+sent.value+`}`)

			problems := app.FieldErrors(err)
			require.Len(t, problems, 1)
			assert.Equal(t, sent.message, problems[0].Message)
		})
	}
}

// Terraform converts each of these in a .tfvars.json, so refusing one would
// refuse a value tofu runs with.
func TestUpdateStackTemplateConfig_ValueTerraformWouldConvertIsAccepted(t *testing.T) {
	cases := map[string]struct{ typeExpression, value string }{
		"a number in quotes":              {"number", `"3"`},
		"a bool in quotes, in a list":     {"list(bool)", `["true","0"]`},
		"a number and a bool for strings": {"set(string)", `[1,true]`},
		"a null inside":                   {"object({ name = string, sizes = list(number) })", `{"name":null,"sizes":[1,null]}`},
		"an optional attribute left out":  {"object({ name = string, size = optional(number, 3) })", `{"name":"a"}`},
		"an attribute the type lacks":     {"object({ name = string })", `{"name":"a","other":[1]}`},
		"an attribute in another form":    {"object({ caf\u00e9 = string })", `{"cafe\u0301":"a"}`},
		"simple values for any":           {"list(any)", `["a",1,null,true]`},
		"a null beside a list for any":    {"map(any)", `{"a":["x"],"b":null}`},
		"anything for any":                {"object({ rest = any })", `{"rest":["a",{"b":[1]}]}`},
		"anything without a type":         {"", `["a",{"b":[1]}]`},
	}
	for name, sent := range cases {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, updateConfig(nodeWorld(t, sent.typeExpression), `{"node":`+sent.value+`}`))
		})
	}
}

// Reading a number takes time with the square of its length, so tofu, which
// takes one of any length, is left to read this text.
func TestUpdateStackTemplateConfig_DoesNotReadANumberOfMoreThan1000Characters(t *testing.T) {
	err := updateConfig(nodeWorld(t, "number"), `{"node":"`+strings.Repeat("x", 1_001)+`"}`)

	assert.NoError(t, err)
}

func TestUpdateStackTemplateConfig_RequiredVariableSentAsNullIsMissing(t *testing.T) {
	w := variablesWorld(t, domain.TemplateVariable{Name: "region", TypeExpression: "string", Required: true})

	err := updateConfig(w, `{"region":null}`)

	assert.Equal(t, []fieldProblem{{Path: []string{"config", "region"}, Issue: app.IssueRequired}}, fieldProblems(err))
}

func TestUpdateStackTemplateConfig_RefusesWhatIsNotOneObject(t *testing.T) {
	for _, config := range []string{`null`, `["a"]`, `{} {}`, `{"node":`} {
		t.Run(config, func(t *testing.T) {
			err := updateConfig(nodeWorld(t, "string"), config)

			assert.Equal(t, []fieldProblem{{Path: []string{"config"}, Issue: app.IssueNotObject}}, fieldProblems(err))
		})
	}
}

// Checking a value takes memory in step with its size, whatever its shape and
// its type. Each config here is under 300 KB.
func TestUpdateStackTemplateConfig_ChecksAValueInMemoryLikeItsSize(t *testing.T) {
	cases := map[string]struct{ typeExpression, value string }{
		"a long text 1,000 deep":                 {"", strings.Repeat("[", 1_000) + `"` + strings.Repeat("x", 250_000) + `"` + strings.Repeat("]", 1_000)},
		"lists 9,000 deep":                       {"", strings.Repeat("[", 9_000) + strings.Repeat("]", 9_000)},
		"a number of 10 million digits in a set": {"set(number)", `["1e10000000"]`},
		"9,000 objects of optional attributes":   {"list(object({" + optionalAttributes(400) + "}))", repeated("{}", 9_000)},
	}
	for name, sent := range cases {
		t.Run(name, func(t *testing.T) {
			w := nodeWorld(t, sent.typeExpression)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)

			err := updateConfig(w, `{"node":`+sent.value+`}`)

			runtime.ReadMemStats(&after)
			require.NoError(t, err)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(20<<20))
		})
	}
}

// optionalAttributes declares a0, a1 and so on, n of them.
func optionalAttributes(n int) string {
	var declared strings.Builder
	for i := range n {
		fmt.Fprintf(&declared, "a%d = optional(number),", i)
	}
	return declared.String()
}

// jsonb can't store a NUL, so a value holding one used to fail in the store
// as a server error (#448). Each config below sends one as the JSON escape
// \u0000, the way a client does.
func TestUpdateStackTemplateConfig_NULIsRefusedUnderTheVariableHoldingIt(t *testing.T) {
	configs := map[string]struct {
		config   string
		variable string
	}{
		"in a string":              {`{"size":"m\u0000"}`, "size"},
		"in an element of a list":  {`{"zones":["a","b\u0000"]}`, "zones"},
		"in a key of a nested map": {`{"tags":{"te\u0000am":"x"}}`, "tags"},
	}
	for name, sent := range configs {
		t.Run(name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenIdleStackTemplate()
			w.GivenRevision(apptest.RevisionID, apptest.SizeVariable,
				domain.TemplateVariable{Name: "zones", TypeExpression: "list(string)"},
				domain.TemplateVariable{Name: "tags", TypeExpression: "map(string)"},
			)
			w.GrantStack(operator, authorization.RelationOperator)

			_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
				TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(sent.config),
			})

			require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
			assert.Equal(t, []fieldProblem{{Path: []string{"config", sent.variable}, Issue: app.IssueInvalid}}, fieldProblems(err))
			assert.JSONEq(t, `{"size":"m"}`, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON))
		})
	}
}

// \\u0000 is a backslash followed by the text u0000, not a NUL: the value is
// read as JSON, not searched for the escape.
func TestUpdateStackTemplateConfig_EscapedBackslashBeforeU0000IsStored(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"size":"m\\u0000"}`),
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{"size":"m\\u0000"}`, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON))
}

// @openspec ui/variables#a-required-value-left-empty
func TestAddTemplateToStack_NULIsRefusedUnderTheVariableHoldingIt(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GivenRevision(apptest.RevisionID, apptest.SizeVariable)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.AddTemplateToStack(apptest.As(operator), app.AddTemplateToStackCommand{
		TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateRevisionID: apptest.RevisionID, ConfigJSON: json.RawMessage(`{"size":"m\u0000"}`),
	})

	require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
	assert.Equal(t, []fieldProblem{{Path: []string{"config", "size"}, Issue: app.IssueInvalid}}, fieldProblems(err))
	assert.Empty(t, w.Store.StackTemplates)
}

func TestChangeStackTemplateRevision_NULIsRefusedUnderTheVariableHoldingIt(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision("rev-3", apptest.SizeVariable)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-3",
		ConfigJSON: json.RawMessage(`{"size":"l\u0000"}`),
	})

	require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
	assert.Equal(t, []fieldProblem{{Path: []string{"config", "size"}, Issue: app.IssueInvalid}}, fieldProblems(err))
	assert.Equal(t, apptest.RevisionID, w.Store.StackTemplates[apptest.StackTemplateID].DesiredTemplateRevisionID)
}

// A config holds at most 10,000 values, every element and member at any depth
// counted, because every read of a stack decodes and compares it.

// repeated is a JSON array of n copies of element.
func repeated(element string, n int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(element+",", n), ",") + "]"
}

// configBoundWorld is the idle template, its revision declaring ports, a list of
// numbers, and two untyped variables.
func configBoundWorld(t *testing.T) *apptest.World {
	t.Helper()
	return variablesWorld(t,
		domain.TemplateVariable{Name: "ports", TypeExpression: "list(number)"},
		domain.TemplateVariable{Name: "items"},
		domain.TemplateVariable{Name: "more"},
	)
}

func updateConfig(w *apptest.World, config string) error {
	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(config),
	})
	return err
}

// oneValueEach are values that count as one, however they are written.
var oneValueEach = map[string]string{
	"numbers":                 `0`,
	"texts with JSON's signs": `",[{\",[{\\"`,
	"empty lists":             "[ \n]",
	"empty objects":           "{\t\r}",
}

func TestUpdateStackTemplateConfig_ConfigOfMoreThan10000ValuesIsRefused(t *testing.T) {
	for name, value := range oneValueEach {
		t.Run(name, func(t *testing.T) {
			w := configBoundWorld(t)

			// items and its 10,000 elements are 10,001 values.
			err := updateConfig(w, `{"items":`+repeated(value, 10_000)+`}`)

			require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
			assert.Equal(t, []fieldProblem{{Path: []string{"config"}, Issue: app.IssueTooLong}}, fieldProblems(err))
			assert.JSONEq(t, `{"size":"m"}`, string(w.Store.StackTemplates[apptest.StackTemplateID].DesiredConfigJSON))
		})
	}
}

func TestUpdateStackTemplateConfig_ConfigOf10000ValuesIsStored(t *testing.T) {
	for name, value := range oneValueEach {
		t.Run(name, func(t *testing.T) {
			w := configBoundWorld(t)

			// items and its 9,999 elements are 10,000 values.
			err := updateConfig(w, `{"items":`+repeated(value, 9_999)+`}`)

			require.NoError(t, err)
		})
	}
}

func TestUpdateStackTemplateConfig_ValuesAreCountedAcrossVariables(t *testing.T) {
	w := configBoundWorld(t)

	// Two variables and their 5,000 and 4,999 elements are 10,001 values,
	// though neither holds 10,000 on its own.
	err := updateConfig(w, `{"items":`+repeated("0", 5_000)+`,"more":`+repeated("0", 4_999)+`}`)

	assert.Equal(t, []fieldProblem{{Path: []string{"config"}, Issue: app.IssueTooLong}}, fieldProblems(err))
}

func TestUpdateStackTemplateConfig_MembersOfNestedObjectsAreCounted(t *testing.T) {
	w := configBoundWorld(t)

	// items, its 3,334 objects and their 6,668 members are 10,003 values.
	err := updateConfig(w, `{"items":`+repeated(`{"a":0,"b":0}`, 3_334)+`}`)

	assert.Equal(t, []fieldProblem{{Path: []string{"config"}, Issue: app.IssueTooLong}}, fieldProblems(err))
}

// @openspec backend/auth/visibility#a-variable-that-becomes-sensitive
func TestChangeStackTemplateRevision_CarriesOnlyValuesTheTargetStillTakesInTheClear(t *testing.T) {
	// rev-3 keeps size, drops gone, and makes token sensitive: token's old
	// plaintext must not survive into a config everyone can read.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	stackTemplate := w.Store.StackTemplates[apptest.StackTemplateID]
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"size":"m","token":"abc","gone":"x"}`)
	w.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate
	w.GivenRevision("rev-3", apptest.SizeVariable, domain.TemplateVariable{Name: "token", TypeExpression: "string", Sensitive: true})
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-3",
	})

	require.NoError(t, err)
	changed := w.Store.StackTemplates[apptest.StackTemplateID]
	assert.Equal(t, domain.TemplateRevisionID("rev-3"), changed.DesiredTemplateRevisionID)
	assert.JSONEq(t, `{"size":"m"}`, string(changed.DesiredConfigJSON))
}

// @openspec backend/templates/catalogue#a-revision-of-another-template
func TestChangeStackTemplateRevision_RevisionOfAnotherTemplateIsRefused(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision("rev-other", apptest.SizeVariable)
	other := w.Store.Revisions["rev-other"]
	other.TemplateID = "tpl-other"
	w.Store.Revisions["rev-other"] = other
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-other",
	})

	require.ErrorIs(t, err, app.ErrStackTemplateRevisionNotChangeable)
	assert.Equal(t, apptest.RevisionID, w.Store.StackTemplates[apptest.StackTemplateID].DesiredTemplateRevisionID)
}

// A stack isn't tied to a template's latest revision, or to the branch the
// template follows: rev-2 is the latest here, from main.
// @openspec backend/templates/catalogue#not-the-latest
func TestAddTemplateToStack_AnyActiveRevisionCanBeInstalled(t *testing.T) {
	refs := map[string]string{"an earlier one": apptest.SourceRef, "another branch's": "feat/x"}
	for name, ref := range refs {
		t.Run(name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenIdleStackTemplate()
			w.GivenRevision("rev-1", apptest.SizeVariable)
			revision := w.Store.Revisions["rev-1"]
			revision.SourceRef = ref
			w.Store.Revisions["rev-1"] = revision
			w.GrantStack(operator, authorization.RelationOperator)

			installed, err := w.Service.AddTemplateToStack(apptest.As(operator), app.AddTemplateToStackCommand{
				TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateRevisionID: "rev-1", Key: "second", ConfigJSON: json.RawMessage(`{"size":"m"}`),
			})

			require.NoError(t, err)
			assert.Equal(t, domain.TemplateRevisionID("rev-1"), w.Store.StackTemplates[installed.ID].DesiredTemplateRevisionID)
		})
	}
}

// @openspec backend/templates/catalogue#someone-moves-a-stack
// @openspec ui/change-revision#once-it-is-changed
func TestChangeStackTemplateRevision_StartsNothingAndTheNextRunIsOfTheNewOne(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision("rev-3", apptest.SizeVariable)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-3",
	})
	require.NoError(t, err)
	assert.Empty(t, w.Store.Runs)
	assert.Empty(t, w.Store.Enqueued)

	started, err := startRun(w, domain.OperationPlan)

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRevisionID("rev-3"), w.Store.Runs[started.ID].TemplateRevisionID)
}

// @openspec ui/variables#after-a-save
func TestUpdateStackTemplateConfig_StartsNoRun(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.UpdateStackTemplateConfig(apptest.As(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`),
	})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Runs)
	assert.Empty(t, w.Store.Enqueued)
}

// @openspec ui/add-template#once-it-is-added
func TestAddTemplateToStack_StartsNoRun(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GivenRevision(apptest.RevisionID, apptest.SizeVariable)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.AddTemplateToStack(apptest.As(operator), app.AddTemplateToStackCommand{
		TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateRevisionID: apptest.RevisionID, ConfigJSON: json.RawMessage(`{"size":"m"}`),
	})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Runs)
	assert.Empty(t, w.Store.Enqueued)
}

func TestStartTemplateRun_RunSnapshotsDesiredState(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(operator, authorization.RelationOperator)

	started, err := w.Service.StartTemplateRun(apptest.As(operator), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationPlan})

	require.NoError(t, err)
	stored := w.Store.Runs[started.ID]
	assert.Equal(t, apptest.RevisionID, stored.TemplateRevisionID)
	assert.JSONEq(t, `{"size":"m"}`, string(stored.ConfigJSON))
	assert.Equal(t, "abc123", stored.ResolvedCommitSHA)
	assert.Equal(t, domain.TemplateRunQueued, stored.Status)
	assert.Equal(t, domain.UserID(operator), stored.TriggerActor)
}

func TestStartTemplateRun_QueuesThePlanOfTheNewRun(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(operator, authorization.RelationOperator)

	started, err := w.Service.StartTemplateRun(apptest.As(operator), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationPlan})

	require.NoError(t, err)
	require.Len(t, w.Store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplatePlan, w.Store.Enqueued[0].Kind)
	assert.Equal(t, started.ID, decodeRunID(t, w.Store.Enqueued[0]))
}

// @openspec backend/runs/approving#an-apply-that-skips-the-approval
// @openspec ui/runs#auto-apply
func TestStartTemplateRun_AutoApprovedApplyQueuesTheApplyWithNoPlan(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(approver, authorization.RelationApprover)

	started, err := w.Service.StartTemplateRun(apptest.As(approver), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationApply, AutoApprove: true})

	require.NoError(t, err)
	require.Len(t, w.Store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplateApply, w.Store.Enqueued[0].Kind)
	assert.Equal(t, started.ID, decodeRunID(t, w.Store.Enqueued[0]))
}

func TestStartTemplateRun_AutoApprovedApplyIsAuditedAsAnApproval(t *testing.T) {
	// The approval is given at start, so its record is written at start. It
	// names the run started, new-run-1, the first id the fixture mints.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(approver, authorization.RelationApprover)

	_, err := w.Service.StartTemplateRun(apptest.As(approver), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationApply, AutoApprove: true})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: approver, Action: domain.AuditActionApprovalGranted, TenantID: apptest.Tenant, StackID: apptest.StackID,
		Outcome: domain.AuditOutcomeSuccess, TargetID: "new-run-1",
	}}, w.Store.Audit)
}

// Only an apply can be auto-approved. Without that rule an auto-approved
// destroy would start the apply workflow: a destroy with no plan anyone
// reviewed.
var notAutoApprovable = []domain.OperationType{domain.OperationDestroy, domain.OperationPlan}

// @openspec backend/runs/approving#anything-else-that-asks-to-skip-it
// @openspec ui/template-settings#approving-a-destroy-before-its-plan
func TestStartTemplateRun_AutoApprovedRunThatIsNotAnApplyIsRefused(t *testing.T) {
	for _, operation := range notAutoApprovable {
		t.Run(string(operation), func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenIdleStackTemplate()
			w.GrantStack(approver, authorization.RelationApprover)

			_, err := w.Service.StartTemplateRun(apptest.As(approver), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: operation, AutoApprove: true})

			require.ErrorIs(t, err, app.ErrInvalidCommand)
			assert.Equal(t, []fieldProblem{{Path: []string{"auto_approve"}, Issue: app.IssueApplyOnly}}, fieldProblems(err))
		})
	}
}

// @openspec backend/runs/approving#anything-else-that-asks-to-skip-it
// @openspec ui/template-settings#approving-a-destroy-before-its-plan
func TestStartTemplateRun_AutoApprovedRunThatIsNotAnApplyQueuesNothing(t *testing.T) {
	for _, operation := range notAutoApprovable {
		t.Run(string(operation), func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenIdleStackTemplate()
			w.GrantStack(approver, authorization.RelationApprover)

			_, err := w.Service.StartTemplateRun(apptest.As(approver), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: operation, AutoApprove: true})

			require.Error(t, err)
			assert.Empty(t, w.Store.Runs)
			assert.Empty(t, w.Store.Enqueued)
		})
	}
}

// @openspec backend/templates/catalogue#a-revision-that-isnt-active
func TestChangeStackTemplateRevision_RevisionThatIsNotActiveIsRefused(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenRevision("rev-3", apptest.SizeVariable)
	w.GivenRevisionStatus("rev-3", domain.TemplateRevisionInvalid)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.ChangeStackTemplateRevision(apptest.As(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, TargetTemplateRevisionID: "rev-3",
	})

	require.ErrorIs(t, err, app.ErrRevisionNotInstallable)
	assert.Equal(t, apptest.RevisionID, w.Store.StackTemplates[apptest.StackTemplateID].DesiredTemplateRevisionID)
}

// @openspec backend/templates/catalogue#a-revision-that-isnt-active
func TestAddTemplateToStack_RevisionThatIsNotActiveIsRefused(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GivenRevision(apptest.RevisionID, apptest.SizeVariable)
	w.GivenRevisionStatus(apptest.RevisionID, domain.TemplateRevisionValidating)
	w.GrantStack(operator, authorization.RelationOperator)

	_, err := w.Service.AddTemplateToStack(apptest.As(operator), app.AddTemplateToStackCommand{
		TenantID: apptest.Tenant, StackID: apptest.StackID, TemplateRevisionID: apptest.RevisionID, ConfigJSON: json.RawMessage(`{"size":"m"}`),
	})

	require.ErrorIs(t, err, app.ErrRevisionNotInstallable)
	assert.Empty(t, w.Store.StackTemplates)
}

// givenIdleStackTemplateIn is the fixture's idle stack template in lifecycle,
// which operator can run.
func givenIdleStackTemplateIn(w *apptest.World, lifecycle domain.StackTemplateLifecycle) {
	w.GivenIdleStackTemplate()
	stackTemplate := w.Store.StackTemplates[apptest.StackTemplateID]
	stackTemplate.Lifecycle = lifecycle
	w.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate
	w.GrantStack(operator, authorization.RelationOperator)
}

func startRun(w *apptest.World, operation domain.OperationType) (domain.TemplateRun, error) {
	return w.Service.StartTemplateRun(apptest.As(operator), app.StartTemplateRunCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: operation})
}

func TestStartTemplateRun_TemplateThatIsNotActiveIsNotRunnable(t *testing.T) {
	w := apptest.NewWorld(t)
	givenIdleStackTemplateIn(w, domain.StackTemplateDestroyed)

	_, err := startRun(w, domain.OperationPlan)

	require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
	assert.Empty(t, w.Store.Runs)
	assert.Empty(t, w.Store.Enqueued)
}

// What a destroy that failed part way didn't reach is still up, and a second
// destroy, planned like the first, is how it comes down (#576).
func TestStartTemplateRun_TemplateWhoseDestroyFailedStartsADestroyPlan(t *testing.T) {
	w := apptest.NewWorld(t)
	givenIdleStackTemplateIn(w, domain.StackTemplateFailed)

	started, err := startRun(w, domain.OperationDestroy)

	require.NoError(t, err)
	require.Len(t, w.Store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplatePlan, w.Store.Enqueued[0].Kind)
	assert.Equal(t, started.ID, decodeRunID(t, w.Store.Enqueued[0]))
}

func TestStartTemplateRun_TemplateWhoseDestroyFailedRunsNothingButADestroy(t *testing.T) {
	for _, operation := range []domain.OperationType{domain.OperationPlan, domain.OperationApply} {
		t.Run(string(operation), func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenIdleStackTemplateIn(w, domain.StackTemplateFailed)

			_, err := startRun(w, operation)

			require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
			assert.Empty(t, w.Store.Runs)
			assert.Empty(t, w.Store.Enqueued)
		})
	}
}

func decodeRunID(t *testing.T, request queue.Request) domain.TemplateRunID {
	t.Helper()
	var payload domain.TemplateRunWorkflowInput
	require.NoError(t, json.Unmarshal(request.Payload, &payload))
	return payload.RunID
}
