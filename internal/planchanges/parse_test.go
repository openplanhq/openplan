package planchanges_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/planchanges"
)

// The fixtures are literal `show -json` output, trimmed to the fields under
// test. Their shapes follow the JSON Output Format docs
// (developer.hashicorp.com/terraform/internals/json-format,
// opentofu.org/docs/internals/json-format) for format_version 1.2, which
// Terraform 1.5+ and OpenTofu 1.6+ write, and the real plans terraform-json
// v0.29.0 keeps in its testdata: action_reason (Terraform 1.15),
// moved_block's previous_address (1.5.3), identity's importing (1.13), and
// 110_sensitive_values' before_sensitive/after_sensitive (1.1).

// The masks and action words are stored and shown, so they are spelled out
// here rather than taken from domain: a renamed one fails a test.
const (
	sensitive        = `"(sensitive)"`
	sensitiveChanged = `"(sensitive, changed)"`
	knownAfter       = `"(known after apply)"`
	tooLarge         = `"(too large to show)"`
)

// secret is the value every masking test hides; it must never appear in
// what Read returns, anywhere.
const secret = "hunter2-do-not-show"

// plan wraps resource changes in the top level of a `show -json` plan.
func plan(resourceChanges ...string) []byte {
	return planWithFormat("1.2", resourceChanges...)
}

func planWithFormat(formatVersion string, resourceChanges ...string) []byte {
	return []byte(fmt.Sprintf(`{"format_version":%q,"terraform_version":"1.9.0","resource_changes":[%s]}`,
		formatVersion, strings.Join(resourceChanges, ",")))
}

// resource is a null_resource change whose action list is actions (a JSON
// array) and whose change object carries change (the JSON members after
// "actions", or "" for the bare minimum tofu writes).
func resource(address, actions, change string) string {
	if change != "" {
		change = "," + change
	}
	return fmt.Sprintf(`{"address":%q,"mode":"managed","type":"null_resource","name":"x",`+
		`"provider_name":"registry.opentofu.org/hashicorp/null","change":{"actions":%s%s}}`,
		address, actions, change)
}

// readChanges reads a plan that must have a listable format, for a run whose
// secrets are secrets, and holds every list it returns to the limits the
// control plane checks it against: a list Validate refuses is dropped whole.
func readChanges(t *testing.T, body []byte, secrets ...string) domain.PlanChanges {
	t.Helper()
	_, changes, err := planchanges.Read(body, secrets...)
	require.NoError(t, err)
	require.NotNil(t, changes)
	require.NoError(t, changes.Validate())
	return *changes
}

// onlyRow reads a plan expected to list exactly one change.
func onlyRow(t *testing.T, body []byte, secrets ...string) domain.PlanResourceChange {
	t.Helper()
	changes := readChanges(t, body, secrets...)
	require.Len(t, changes.Changes, 1)
	return changes.Changes[0]
}

// assertNoSecret checks the secret is nowhere in the encoded list: not in a
// value, not in a key, not in any text field.
func assertNoSecret(t *testing.T, changes domain.PlanChanges) {
	t.Helper()
	encoded, err := json.Marshal(changes)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), secret)
}

// --- actions ---

func TestRead_FoldsEachActionListIntoOneAction(t *testing.T) {
	cases := []struct {
		name                string
		actions             string
		want                domain.PlanChangeAction
		createBeforeDestroy bool
	}{
		{"create is create", `["create"]`, "create", false},
		{"update is update", `["update"]`, "update", false},
		{"delete is destroy", `["delete"]`, "destroy", false},
		{"delete then create is a replace that destroys first", `["delete","create"]`, "replace", false},
		{"create then delete is a replace that creates first", `["create","delete"]`, "replace", true},
		{"forget is forget", `["forget"]`, "forget", false},
		// A list a later format may add keeps tofu's words, so it still
		// shows as what tofu called it rather than vanishing.
		{"an unknown list keeps its words", `["create","archive"]`, "create-archive", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := onlyRow(t, plan(resource("null_resource.x", tc.actions, "")))

			assert.Equal(t, tc.want, row.Action)
			assert.Equal(t, tc.createBeforeDestroy, row.CreateBeforeDestroy)
		})
	}
}

func TestRead_LeavesOutChangesNobodyNeedsToReview(t *testing.T) {
	cases := []struct {
		name   string
		change string
	}{
		{"a data source read", resource("data.http.ip", `["read"]`, "")},
		{"a no-op", resource("null_resource.x", `["no-op"]`, `"before":{},"after":{}`)},
		{"an empty action list", resource("null_resource.x", `[]`, "")},
		// Defensive, not a tofu snapshot: tofu omits previous_address for a
		// resource that wasn't moved, but one equal to the address must
		// still not read as a move.
		{"a no-op whose previous address is its address", `{"address":"null_resource.x","previous_address":"null_resource.x",` +
			`"mode":"managed","type":"null_resource","name":"x","change":{"actions":["no-op"]}}`},
		{"a null resource change", `null`},
		{"a resource with no change object", `{"address":"null_resource.x","change":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes := readChanges(t, plan(tc.change))

			assert.Empty(t, changes.Changes)
			assert.Zero(t, changes.Total)
		})
	}
}

func TestRead_ShowsANoOpImportAsAnImportWithItsID(t *testing.T) {
	row := onlyRow(t, plan(resource("aws_instance.web", `["no-op"]`,
		`"before":{"id":"i-0abc"},"after":{"id":"i-0abc"},"after_unknown":{},`+
			`"before_sensitive":{},"after_sensitive":{},"importing":{"id":"i-0abc"}`)))

	assert.Equal(t, domain.PlanChangeAction("import"), row.Action)
	assert.Equal(t, "i-0abc", row.ImportingID)
}

func TestRead_ShowsANoOpMoveAsAMoveFromItsPreviousAddress(t *testing.T) {
	// From terraform-json's moved_block testdata.
	row := onlyRow(t, plan(`{"address":"random_id.test2","previous_address":"random_id.test","mode":"managed",`+
		`"type":"random_id","name":"test2","provider_name":"registry.terraform.io/hashicorp/random",`+
		`"change":{"actions":["no-op"],"before":{"id":"uBIJLwrgNTh6OQ"},"after":{"id":"uBIJLwrgNTh6OQ"},`+
		`"after_unknown":{},"before_sensitive":{},"after_sensitive":{}}}`))

	assert.Equal(t, domain.PlanChangeAction("move"), row.Action)
	assert.Equal(t, "random_id.test", row.PreviousAddress)
}

func TestRead_KeepsTheActionOfAnImportThatAlsoChangesTheResource(t *testing.T) {
	// Importing with changes is an update the reviewer must see as one; the
	// import is carried beside it.
	row := onlyRow(t, plan(resource("aws_instance.web", `["update"]`,
		`"before":{"tags":{}},"after":{"tags":{"env":"prod"}},"importing":{"id":"i-0abc"}`)))

	assert.Equal(t, domain.PlanChangeAction("update"), row.Action)
	assert.Equal(t, "i-0abc", row.ImportingID)
}

func TestRead_CarriesTheResourceIdentityAndWhyItIsReplaced(t *testing.T) {
	// From terraform-json's action_reason testdata, with replace_paths and a
	// module added.
	row := onlyRow(t, plan(`{"address":"module.app.null_resource.example","module_address":"module.app",`+
		`"mode":"managed","type":"null_resource","name":"example",`+
		`"provider_name":"registry.terraform.io/hashicorp/null",`+
		`"change":{"actions":["delete","create"],"before":{"id":"8868159889619753631","triggers":{"name":"demo"}},`+
		`"after":{"triggers":{"name":"demo"}},"after_unknown":{"id":true,"triggers":{}},`+
		`"before_sensitive":{"triggers":{}},"after_sensitive":{"triggers":{}},"replace_paths":[["triggers","name"]]},`+
		`"action_reason":"replace_because_tainted"}`))

	assert.Equal(t, domain.PlanResourceChange{
		Address:       "module.app.null_resource.example",
		ModuleAddress: "module.app",
		Mode:          "managed",
		Type:          "null_resource",
		Name:          "example",
		ProviderName:  "registry.terraform.io/hashicorp/null",
		Action:        "replace",
		ActionReason:  "replace_because_tainted",
		ReplacePaths:  json.RawMessage(`[["triggers","name"]]`),
		Before:        json.RawMessage(`{"id":"8868159889619753631","triggers":{"name":"demo"}}`),
		After:         json.RawMessage(`{"id":` + knownAfter + `,"triggers":{"name":"demo"}}`),
	}, row)
}

func TestRead_CarriesTheDeposedKeyOfADeposedObject(t *testing.T) {
	// A create_before_destroy replacement whose destroy failed leaves the old
	// object deposed; the next plan deletes it under the same address.
	row := onlyRow(t, plan(`{"address":"aws_instance.web","mode":"managed","type":"aws_instance","name":"web",`+
		`"deposed":"00000001","change":{"actions":["delete"],"before":{"id":"i-old"},"after":null,`+
		`"after_unknown":{},"before_sensitive":{},"after_sensitive":false}}`))

	assert.Equal(t, domain.PlanChangeAction("destroy"), row.Action)
	assert.Equal(t, "00000001", row.Deposed)
}

func TestRead_ADestroyHasNoAfterValue(t *testing.T) {
	// tofu writes an empty after_unknown for a destroy; that marks nothing,
	// so it must not conjure an after value.
	row := onlyRow(t, plan(resource("null_resource.x", `["delete"]`,
		`"before":{"id":"1"},"after":null,"after_unknown":{},"before_sensitive":{},"after_sensitive":false`)))

	assert.Nil(t, row.After)
	assert.JSONEq(t, `{"id":"1"}`, string(row.Before))
}

// @openspec ui/run#the-order-of-the-changes
func TestRead_ListsChangesInReadingOrder(t *testing.T) {
	changes := readChanges(t, plan(
		resource("b.create", `["create"]`, ""),
		resource("a.create", `["create"]`, ""),
		resource("z.update", `["update"]`, ""),
		resource("y.destroy", `["delete"]`, ""),
		resource("x.replace", `["create","delete"]`, ""),
	))

	assert.Equal(t, []string{"x.replace", "y.destroy", "z.update", "a.create", "b.create"}, addressesOf(changes.Changes))
}

func addressesOf(changes []domain.PlanResourceChange) []string {
	addresses := make([]string, 0, len(changes))
	for _, change := range changes {
		addresses = append(addresses, change.Address)
	}
	return addresses
}

// --- summary ---

func TestRead_CountsChangesTheWayTofusPlanLineDoes(t *testing.T) {
	// One of each: create (+1 add), update (+1 change), delete (+1 destroy),
	// both replace orders (+1 add +1 destroy each), and read, no-op and
	// forget, which count as nothing. Add 3, change 1, destroy 3.
	summary, _, err := planchanges.Read(plan(
		resource("a", `["create"]`, ""),
		resource("b", `["update"]`, ""),
		resource("c", `["delete"]`, ""),
		resource("d", `["delete","create"]`, ""),
		resource("e", `["create","delete"]`, ""),
		resource("f", `["read"]`, ""),
		resource("g", `["no-op"]`, ""),
		resource("h", `["forget"]`, ""),
	))

	require.NoError(t, err)
	assert.Equal(t, domain.PlanSummary{Add: 3, Change: 1, Destroy: 3}, summary)
}

func TestRead_CountsEveryChangeEvenWhenTheListIsCut(t *testing.T) {
	summary, changes, err := planchanges.Read(plan(creates(domain.MaxPlanResourceChanges + 1)...))

	require.NoError(t, err)
	assert.Equal(t, domain.PlanSummary{Add: 1001}, summary)
	require.NotNil(t, changes)
	assert.Len(t, changes.Changes, 1000)
}

// --- format version ---

func TestRead_ListsAnyFormatVersionOne(t *testing.T) {
	for _, formatVersion := range []string{"1.0", "1.2", "1.99"} {
		t.Run(formatVersion, func(t *testing.T) {
			changes := readChanges(t, planWithFormat(formatVersion, resource("null_resource.x", `["create"]`, "")))

			assert.Len(t, changes.Changes, 1)
		})
	}
}

func TestRead_KeepsTheCountsButNoListForAFormatItCannotRead(t *testing.T) {
	// The format's rules say a reader must refuse another major version; a
	// missing or garbled one can't be trusted either. 0.x has no sensitive
	// marks, so its sensitive values would be listed in the clear. The plan
	// still stands on its counts.
	for _, formatVersion := range []string{"0.1", "2.0", "", "not-a-version"} {
		t.Run(formatVersion, func(t *testing.T) {
			summary, changes, err := planchanges.Read(planWithFormat(formatVersion, resource("null_resource.x", `["create"]`, "")))

			require.NoError(t, err)
			assert.Nil(t, changes)
			assert.Equal(t, domain.PlanSummary{Add: 1}, summary)
		})
	}
}

func TestRead_KeepsTheCountsButNoListWhenTheFormatVersionIsAbsent(t *testing.T) {
	summary, changes, err := planchanges.Read([]byte(`{"resource_changes":[` +
		resource("null_resource.x", `["delete"]`, "") + `]}`))

	require.NoError(t, err)
	assert.Nil(t, changes)
	assert.Equal(t, domain.PlanSummary{Destroy: 1}, summary)
}

// --- sensitive values ---

// @openspec ui/run#a-sensitive-value
func TestRead_MasksEverySensitiveValue(t *testing.T) {
	cases := []struct {
		name       string
		change     string
		wantBefore string
		wantAfter  string
	}{
		{
			name: "a whole after marked sensitive",
			change: `"before":null,"after":{"value":"` + secret + `"},"after_unknown":{},` +
				`"before_sensitive":false,"after_sensitive":true`,
			wantAfter: sensitive,
		},
		{
			name: "a whole before marked sensitive",
			change: `"before":{"value":"` + secret + `"},"after":null,"after_unknown":{},` +
				`"before_sensitive":true,"after_sensitive":false`,
			wantBefore: sensitive,
		},
		{
			name: "a top-level attribute on both sides",
			change: `"before":{"user":"admin","password":"` + secret + `"},` +
				`"after":{"user":"admin","password":"` + secret + `"},"after_unknown":{},` +
				`"before_sensitive":{"password":true},"after_sensitive":{"password":true}`,
			wantBefore: `{"user":"admin","password":` + sensitive + `}`,
			wantAfter:  `{"user":"admin","password":` + sensitive + `}`,
		},
		{
			name: "an attribute nested in an object",
			change: `"before":null,"after":{"config":{"auth":{"token":"` + secret + `","scheme":"bearer"}}},` +
				`"after_unknown":{},"before_sensitive":false,"after_sensitive":{"config":{"auth":{"token":true}}}`,
			wantAfter: `{"config":{"auth":{"token":` + sensitive + `,"scheme":"bearer"}}}`,
		},
		{
			name: "a whole nested object",
			change: `"before":null,"after":{"name":"db","creds":{"user":"u","pass":"` + secret + `"}},` +
				`"after_unknown":{},"before_sensitive":false,"after_sensitive":{"creds":true}`,
			wantAfter: `{"name":"db","creds":` + sensitive + `}`,
		},
		{
			name: "one element of a list",
			change: `"before":null,"after":{"keys":["public","` + secret + `"]},` +
				`"after_unknown":{},"before_sensitive":false,"after_sensitive":{"keys":[false,true]}`,
			wantAfter: `{"keys":["public",` + sensitive + `]}`,
		},
		{
			name: "an attribute inside a list of blocks",
			change: `"before":null,"after":{"ingress":[{"port":443},{"port":22,"secret":"` + secret + `"}]},` +
				`"after_unknown":{},"before_sensitive":false,"after_sensitive":{"ingress":[{},{"secret":true}]}`,
			wantAfter: `{"ingress":[{"port":443},{"port":22,"secret":` + sensitive + `}]}`,
		},
		{
			name: "a value in a map",
			change: `"before":null,"after":{"env":{"PUBLIC":"yes","API_KEY":"` + secret + `"}},` +
				`"after_unknown":{},"before_sensitive":false,"after_sensitive":{"env":{"API_KEY":true}}`,
			wantAfter: `{"env":{"PUBLIC":"yes","API_KEY":` + sensitive + `}}`,
		},
		{
			// Each side is masked by its own marks: a value that stops being
			// sensitive still hides what it was.
			name: "a before that was sensitive and an after that is not",
			change: `"before":{"note":"` + secret + `"},"after":{"note":"public"},"after_unknown":{},` +
				`"before_sensitive":{"note":true},"after_sensitive":{}`,
			wantBefore: `{"note":` + sensitive + `}`,
			wantAfter:  `{"note":"public"}`,
		},
		{
			name: "a sensitive value beside an unknown one",
			change: `"before":null,"after":{"password":"` + secret + `"},"after_unknown":{"id":true},` +
				`"before_sensitive":false,"after_sensitive":{"password":true}`,
			wantAfter: `{"id":` + knownAfter + `,"password":` + sensitive + `}`,
		},
		{
			// Masking comes before scrubbing, so a NUL can't break the match
			// between a value and its mark.
			name: "a sensitive value holding a NUL",
			change: `"before":null,"after":{"password":"` + secret + `\u0000"},"after_unknown":{},` +
				`"before_sensitive":false,"after_sensitive":{"password":true}`,
			wantAfter: `{"password":` + sensitive + `}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes := readChanges(t, plan(resource("null_resource.x", `["update"]`, tc.change)))

			assertNoSecret(t, changes)
			require.Len(t, changes.Changes, 1)
			assertValue(t, tc.wantBefore, changes.Changes[0].Before)
			assertValue(t, tc.wantAfter, changes.Changes[0].After)
		})
	}
}

// assertValue compares a stored value with the expected JSON, where "" means
// the value is absent.
func assertValue(t *testing.T, want string, got json.RawMessage) {
	t.Helper()
	if want == "" {
		assert.Nil(t, got)
		return
	}
	assert.JSONEq(t, want, string(got))
}

// Both sides of a value are masked before anyone compares them, so what the
// masks hide would read as unchanged: the list says so itself. secret-a and
// secret-b are two of the run's own secrets, which are masked wherever they
// appear, though nothing in the plan marks them.
func TestRead_SaysThatAMaskedValueChanges(t *testing.T) {
	cases := []struct {
		name      string
		change    string
		wantAfter string
	}{
		// @openspec ui/run#a-sensitive-value-that-changes
		{
			name: "beside one that changes in the clear",
			change: `"before":{"size":"small","password":"` + secret + `"},"after":{"size":"large","password":"` + secret + `x"},` +
				`"after_unknown":{},"before_sensitive":{"password":true},"after_sensitive":{"password":true}`,
			wantAfter: `{"size":"large","password":` + sensitiveChanged + `}`,
		},
		{
			name: "from unset",
			change: `"before":{"password":null},"after":{"password":"` + secret + `"},` +
				`"after_unknown":{},"before_sensitive":{"password":true},"after_sensitive":{"password":true}`,
			wantAfter: `{"password":` + sensitiveChanged + `}`,
		},
		{
			name: "to one known only after the apply",
			change: `"before":{"password":"` + secret + `"},"after":{},` +
				`"after_unknown":{"password":true},"before_sensitive":{"password":true},"after_sensitive":{"password":true}`,
			wantAfter: `{"password":` + sensitiveChanged + `}`,
		},
		{
			// A template's own text can spell openplan's mark for an unknown value.
			name: "from the words of the unknown mark to an unknown value",
			change: `"before":{"password":"(known after apply)"},"after":{},` +
				`"after_unknown":{"password":true},"before_sensitive":{"password":true},"after_sensitive":{"password":true}`,
			wantAfter: `{"password":` + sensitiveChanged + `}`,
		},
		{
			name: "nested in an object",
			change: `"before":{"auth":{"user":"u","token":"` + secret + `"}},"after":{"auth":{"user":"u","token":"` + secret + `x"}},` +
				`"after_unknown":{},"before_sensitive":{"auth":{"token":true}},"after_sensitive":{"auth":{"token":true}}`,
			wantAfter: `{"auth":{"user":"u","token":` + sensitiveChanged + `}}`,
		},
		{
			name: "one element of a list",
			change: `"before":{"keys":["` + secret + `","` + secret + `"]},"after":{"keys":["` + secret + `","` + secret + `x"]},` +
				`"after_unknown":{},"before_sensitive":{"keys":[true,true]},"after_sensitive":{"keys":[true,true]}`,
			wantAfter: `{"keys":[` + sensitive + `,` + sensitiveChanged + `]}`,
		},
		// @openspec ui/run#one-of-the-runs-secrets-for-another
		{
			name: "from one of the run's secrets to another",
			change: `"before":{"url":"db://secret-a@host"},"after":{"url":"db://secret-b@host"},` +
				`"after_unknown":{},"before_sensitive":{},"after_sensitive":{}`,
			wantAfter: `{"url":` + sensitiveChanged + `}`,
		},
		{
			// The run's secrets are masked in keys too, where two of them
			// become one name.
			name: "by a key that reads as another does",
			change: `"before":{"tags":{"secret-a":"1"}},"after":{"tags":{"secret-a":"1","secret-b":"1"}},` +
				`"after_unknown":{},"before_sensitive":{},"after_sensitive":{}`,
			wantAfter: `{"tags":` + sensitiveChanged + `}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes := readChanges(t, plan(resource("null_resource.x", `["update"]`, tc.change)), "secret-a", "secret-b")

			assertNoSecret(t, changes)
			require.Len(t, changes.Changes, 1)
			assertValue(t, tc.wantAfter, changes.Changes[0].After)
		})
	}
}

// Two keys that hold secrets become one, and which of the two is kept is up
// to Go's map order, so this reads the plan until both have been.
func TestRead_AddsNoValueWhereTwoKeysBecomeOne(t *testing.T) {
	body := plan(resource("null_resource.x", `["update"]`,
		`"before":{"tags":{"secret-b":{"id":"x"}}},"after":{"tags":{"secret-a":{},"secret-b":{"id":"y"}}},`+
			`"after_unknown":{},"before_sensitive":{},"after_sensitive":{}`))

	for range 200 {
		row := onlyRow(t, body, "secret-a", "secret-b")

		require.NotContains(t, string(row.After), "null")
	}
}

func TestRead_MasksSensitiveValuesOnImportAndMoveRows(t *testing.T) {
	// No-op rows carry both sides too, though nothing in them changes.
	changes := readChanges(t, plan(
		`{"address":"aws_db_instance.new","previous_address":"aws_db_instance.old","mode":"managed",`+
			`"type":"aws_db_instance","name":"new","change":{"actions":["no-op"],`+
			`"before":{"password":"`+secret+`"},"after":{"password":"`+secret+`"},"after_unknown":{},`+
			`"before_sensitive":{"password":true},"after_sensitive":{"password":true}}}`,
		resource("aws_db_instance.imported", `["no-op"]`,
			`"before":{"password":"`+secret+`"},"after":{"password":"`+secret+`"},"after_unknown":{},`+
				`"before_sensitive":{"password":true},"after_sensitive":{"password":true},"importing":{"id":"db-1"}`),
	))

	require.Len(t, changes.Changes, 2)
	assertNoSecret(t, changes)
}

func TestRead_MasksASensitiveValueTooLargeToShowAsSensitive(t *testing.T) {
	// Masking first means a huge secret is reported as sensitive, not just
	// as large, so nothing about it is shown.
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"blob":"`+secret+strings.Repeat("a", domain.MaxPlanChangeValueBytes)+`"},`+
			`"after_unknown":{},"before_sensitive":false,"after_sensitive":{"blob":true}`)))

	assert.JSONEq(t, `{"blob":`+sensitive+`}`, string(row.After))
}

// --- run secrets ---

// redacted is the mask the run's log puts in place of a secret, spelled out
// like the others. tofu masks only what a template declares sensitive, so the
// run's own secrets are masked by value as well, wherever they appear (#920).
const redacted = `"******"`

// @openspec backend/environment/handling#in-its-planned-changes
func TestRead_MasksARunSecretWhereverItAppears(t *testing.T) {
	cases := []struct {
		name       string
		change     string
		wantBefore string
		wantAfter  string
	}{
		{
			name:      "a value tofu doesn't mark sensitive",
			change:    `"before":null,"after":{"password":"` + secret + `"},"after_unknown":{},"before_sensitive":false,"after_sensitive":{}`,
			wantAfter: `{"password":` + redacted + `}`,
		},
		{
			name: "both sides",
			change: `"before":{"password":"` + secret + `"},"after":{"password":"` + secret + `"},"after_unknown":{},` +
				`"before_sensitive":{},"after_sensitive":{}`,
			wantBefore: `{"password":` + redacted + `}`,
			wantAfter:  `{"password":` + redacted + `}`,
		},
		{
			name: "inside a longer string",
			change: `"before":null,"after":{"url":"postgres://admin:` + secret + `@db:5432/app"},"after_unknown":{},` +
				`"before_sensitive":false,"after_sensitive":{}`,
			wantAfter: `{"url":"postgres://admin:******@db:5432/app"}`,
		},
		{
			name: "deep in a list of blocks",
			change: `"before":null,"after":{"ingress":[{"port":443},{"port":22,"note":"` + secret + `"}]},` +
				`"after_unknown":{},"before_sensitive":false,"after_sensitive":{}`,
			wantAfter: `{"ingress":[{"port":443},{"port":22,"note":` + redacted + `}]}`,
		},
		{
			name: "a map key",
			change: `"before":null,"after":{"tags":{"` + secret + `":"owner"}},"after_unknown":{},` +
				`"before_sensitive":false,"after_sensitive":{}`,
			wantAfter: `{"tags":{` + redacted + `:"owner"}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes := readChanges(t, plan(resource("null_resource.x", `["update"]`, tc.change)), secret)

			assertNoSecret(t, changes)
			require.Len(t, changes.Changes, 1)
			assertValue(t, tc.wantBefore, changes.Changes[0].Before)
			assertValue(t, tc.wantAfter, changes.Changes[0].After)
		})
	}
}

// An address carries for_each keys and an import its ID, and either can come
// from a value that holds a secret.
// @openspec backend/environment/handling#in-its-planned-changes
func TestRead_MasksARunSecretInEveryTextField(t *testing.T) {
	row := onlyRow(t, plan(`{"address":"null_resource.x[\"`+secret+`\"]","previous_address":"null_resource.y[\"`+secret+`\"]",`+
		`"module_address":"module.m[\"`+secret+`\"]","mode":"managed","type":"null_resource","name":"x",`+
		`"change":{"actions":["update"],"replace_paths":[["tags","`+secret+`"]],"importing":{"id":"`+secret+`"}}}`), secret)

	assert.Equal(t, domain.PlanResourceChange{
		Address:         `null_resource.x["******"]`,
		PreviousAddress: `null_resource.y["******"]`,
		ModuleAddress:   `module.m["******"]`,
		Mode:            "managed",
		Type:            "null_resource",
		Name:            "x",
		Action:          "update",
		ImportingID:     "******",
		ReplacePaths:    json.RawMessage(`[["tags","******"]]`),
	}, row)
}

// tofu writes JSON as Go does, escaping &, < and > as &, < and
// >, so a secret is looked for in the decoded value, never in the text.
func TestRead_MasksARunSecretTofuWritesEscaped(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"password":"p&ss<w>rd"},"after_unknown":{}`)), "p&ss<w>rd")

	assert.JSONEq(t, `{"password":`+redacted+`}`, string(row.After))
}

// A number variable's value is a JSON number in the plan, and the log shows
// it as text like any other value, so it is masked the same: as a string,
// since the mask is no number.
// @openspec backend/environment/handling#in-its-planned-changes
func TestRead_MasksARunSecretInANumber(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"pin":482913,"port":5432},"after_unknown":{}`)), "482913")

	assert.JSONEq(t, `{"pin":`+redacted+`,"port":5432}`, string(row.After))
}

// A value tofu marks sensitive keeps tofu's mark, whether or not it is also
// one of the run's secrets.
// @openspec backend/environment/handling#in-its-planned-changes
func TestRead_KeepsTofusMarkOnASensitiveValueThatIsARunSecret(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"password":"`+secret+`"},"after_unknown":{},`+
			`"before_sensitive":false,"after_sensitive":{"password":true}`)), secret)

	assert.JSONEq(t, `{"password":`+sensitive+`}`, string(row.After))
}

// tofu's marks are matched to a value by key, so masking comes after them: a
// key that is a run secret is masked, and the sensitive value under it, no
// secret itself, still reads as sensitive rather than in the clear.
func TestRead_KeepsTofusMarkUnderAKeyThatIsARunSecret(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"tags":{"`+secret+`":"top-secret-value"}},"after_unknown":{},`+
			`"before_sensitive":false,"after_sensitive":{"tags":{"`+secret+`":true}}`)), secret)

	assert.JSONEq(t, `{"tags":{`+redacted+`:`+sensitive+`}}`, string(row.After))
}

// Mode, action and reason are tofu's own words, never a template's value, and
// the list is sorted, filtered and explained by them, so a short secret that
// occurs in them, "e" here, leaves them whole.
func TestRead_LeavesTofusOwnWordsUnmasked(t *testing.T) {
	row := onlyRow(t, plan(`{"address":"null_resource.x","mode":"managed","type":"null_resource","name":"x",`+
		`"action_reason":"delete_because_no_resource_config","change":{"actions":["delete"]}}`), "e")

	assert.Equal(t, []string{"managed", "destroy", "delete_because_no_resource_config"},
		[]string{row.Mode, string(row.Action), row.ActionReason})
}

// Only a whole secret is masked: text that holds none, or merely starts like
// one (the secret less its last byte), is listed as tofu wrote it.
func TestRead_ListsAValueWithoutARunSecretAsItIs(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"note":"hunter2-do-not-sho","region":"eu-west-1"},"after_unknown":{}`)), secret)

	assert.JSONEq(t, `{"note":"hunter2-do-not-sho","region":"eu-west-1"}`, string(row.After))
}

// Secrets are masked in the order given, longest first as the executor lists
// them, so one that contains another is masked whole, not down to its tail.
func TestRead_MasksASecretThatContainsAnotherWhole(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"v":"s3cr3t-abc s3cr3t"},"after_unknown":{}`)), "s3cr3t-abc", "s3cr3t")

	assert.JSONEq(t, `{"v":"****** ******"}`, string(row.After))
}

// A secret shorter than its mask grows what it is masked in. Masking comes
// before the value limit, so a value it grows past the limit reads as too
// large rather than failing the whole list at the control plane. "abc" 3000
// times is 9008 bytes as {"v":"..."}; masked, each 3 bytes become 6, which is
// 18008, over the 16384 limit.
func TestRead_ShowsAValueMaskingGrowsPastTheValueLimitAsTooLarge(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"v":"`+strings.Repeat("abc", 3000)+`"},"after_unknown":{}`)), "abc")

	assert.Equal(t, tooLarge, string(row.After))
}

// Masking comes before a long text field is cut, so the cut never leaves the
// start of a secret behind. The address is null_resource.x[" (17 bytes),
// 2023 bytes of filler, the secret and "]: 2061 bytes, which a cut at 2045
// would end inside the secret. Masked first it is 17 + 2023 + 6 + 2 = 2048,
// the limit, so it is kept whole.
func TestRead_MasksARunSecretBeforeCuttingALongAddress(t *testing.T) {
	filler := strings.Repeat("a", 2023)

	row := onlyRow(t, plan(resource(`null_resource.x["`+filler+secret+`"]`, `["create"]`, "")), secret)

	assert.Equal(t, `null_resource.x["`+filler+`******"]`, row.Address)
}

// --- unknown values ---

func TestRead_PutsBackEveryUnknownValueAsKnownAfterApply(t *testing.T) {
	cases := []struct {
		name      string
		change    string
		wantAfter string
	}{
		{
			// From terraform-json's 110_sensitive_values testdata.
			name:      "a top-level attribute absent from after",
			change:    `"before":null,"after":{"triggers":{"foo":"bar"}},"after_unknown":{"id":true,"triggers":{}}`,
			wantAfter: `{"id":` + knownAfter + `,"triggers":{"foo":"bar"}}`,
		},
		{
			name:      "an attribute nested in a list of blocks",
			change:    `"before":null,"after":{"ebs":[{"size":10}]},"after_unknown":{"ebs":[{"volume_id":true}]}`,
			wantAfter: `{"ebs":[{"size":10,"volume_id":` + knownAfter + `}]}`,
		},
		{
			name:      "a list element",
			change:    `"before":null,"after":{"ips":["10.0.0.1"]},"after_unknown":{"ips":[false,true]}`,
			wantAfter: `{"ips":["10.0.0.1",` + knownAfter + `]}`,
		},
		{
			// Defensive, not a tofu snapshot: tofu never marks a whole
			// resource's after unknown, but a marked value must still show.
			name:      "a whole after",
			change:    `"before":null,"after":null,"after_unknown":true`,
			wantAfter: knownAfter,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := onlyRow(t, plan(resource("null_resource.x", `["create"]`, tc.change)))

			assert.JSONEq(t, tc.wantAfter, string(row.After))
		})
	}
}

func TestRead_KeepsNumbersExactlyAsWritten(t *testing.T) {
	// 12345678901234567890 needs more than float64's 53-bit mantissa: read
	// as a float64 it would come back as 12345678901234567000, a different value
	// than tofu will apply. JSONEq can't tell the two apart, so the bytes
	// are compared.
	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`,
		`"before":null,"after":{"big":12345678901234567890,"ratio":0.10}`)))

	assert.Equal(t, `{"big":12345678901234567890,"ratio":0.10}`, string(row.After))
}

// --- limits ---

// creates is n create changes at distinct addresses.
func creates(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = resource(fmt.Sprintf("null_resource.r%04d", i), `["create"]`, "")
	}
	return out
}

func TestRead_ListsAPlanAtTheRowLimitWhole(t *testing.T) {
	changes := readChanges(t, plan(creates(domain.MaxPlanResourceChanges)...))

	assert.Len(t, changes.Changes, 1000)
	assert.Equal(t, 1000, changes.Total)
	assert.False(t, changes.Truncated)
}

// @openspec ui/run#more-changes-than-openplan-lists
func TestRead_CutsAPlanOverTheRowLimitAndSaysSo(t *testing.T) {
	changes := readChanges(t, plan(creates(domain.MaxPlanResourceChanges+1)...))

	assert.Len(t, changes.Changes, 1000)
	assert.Equal(t, 1001, changes.Total)
	assert.True(t, changes.Truncated)
}

// destroysAndCreates is n destroys and n creates, each carrying a ~15 KiB
// value: 40 of each is about 1.2 MiB, over the 768 KiB budget, while the 40
// destroys alone (~600 KiB) fit.
func destroysAndCreates(n int) []string {
	big := strings.Repeat("v", 15<<10)
	var resources []string
	for i := range n {
		resources = append(resources,
			resource(fmt.Sprintf("null_resource.create%02d", i), `["create"]`, `"before":null,"after":{"v":"`+big+`"}`),
			resource(fmt.Sprintf("null_resource.destroy%02d", i), `["delete"]`, `"before":{"v":"`+big+`"},"after":null`))
	}
	return resources
}

func countAction(changes []domain.PlanResourceChange, action domain.PlanChangeAction) int {
	count := 0
	for _, change := range changes {
		if change.Action == action {
			count++
		}
	}
	return count
}

// encodedSize is the byte budget as the limit defines it: each row's own
// encoding, summed.
func encodedSize(t *testing.T, changes []domain.PlanResourceChange) int {
	t.Helper()
	size := 0
	for _, change := range changes {
		encoded, err := json.Marshal(change)
		require.NoError(t, err)
		size += len(encoded)
	}
	return size
}

func TestRead_CutsAPlanOverTheByteLimitAndSaysSo(t *testing.T) {
	changes := readChanges(t, plan(destroysAndCreates(40)...))

	assert.True(t, changes.Truncated)
	assert.Equal(t, 80, changes.Total)
}

// @openspec ui/run#which-changes-openplan-leaves-out
func TestRead_CutsCreatesBeforeAnyDestroyAtTheByteLimit(t *testing.T) {
	changes := readChanges(t, plan(destroysAndCreates(40)...))

	assert.Equal(t, 40, countAction(changes.Changes, "destroy"))
	assert.Less(t, countAction(changes.Changes, "create"), 40)
}

func TestRead_KeepsTheCutWithinTheByteBudget(t *testing.T) {
	changes := readChanges(t, plan(destroysAndCreates(40)...))

	assert.LessOrEqual(t, encodedSize(t, changes.Changes), domain.MaxPlanChangesBytes)
}

// rowOverhead is what a row from fillBudget encodes to with an empty after
// value, counted by hand from PlanResourceChange's JSON tags:
// {"address":"null_resource.r00","mode":"managed","type":"null_resource",
// "name":"x","provider_name":"registry.opentofu.org/hashicorp/null",
// "action":"create","after":""} is 166 bytes.
const rowOverhead = 166

// fillBudget is 48 creates, r00 to r47 in reading order, each of whose rows
// encodes to 16 KiB, so together they are exactly the 768 KiB budget
// (48 x 16384 = 786432). The last row, r47, carries extra more bytes.
func fillBudget(extra int) []string {
	resources := make([]string, 48)
	for i := range resources {
		value := strings.Repeat("a", 16<<10-rowOverhead)
		if i == len(resources)-1 {
			value += strings.Repeat("a", extra)
		}
		resources[i] = resource(fmt.Sprintf("null_resource.r%02d", i), `["create"]`, `"before":null,"after":"`+value+`"`)
	}
	return resources
}

func TestRead_KeepsAPlanExactlyAtTheByteBudgetWhole(t *testing.T) {
	changes := readChanges(t, plan(fillBudget(0)...))

	assert.Len(t, changes.Changes, 48)
	assert.False(t, changes.Truncated)
}

func TestRead_CutsTheRowThatGoesOneByteOverTheBudget(t *testing.T) {
	changes := readChanges(t, plan(fillBudget(1)...))

	assert.Len(t, changes.Changes, 47)
	assert.Equal(t, 48, changes.Total)
	assert.True(t, changes.Truncated)
}

func TestRead_KeepsAValueAtTheValueLimit(t *testing.T) {
	// A JSON string encodes as its characters plus two quotes, so 16382
	// plain characters is exactly the 16 KiB (16384-byte) limit.
	value := strings.Repeat("a", domain.MaxPlanChangeValueBytes-2)

	row := onlyRow(t, plan(resource("null_resource.x", `["create"]`, `"before":null,"after":"`+value+`"`)))

	assert.Equal(t, `"`+value+`"`, string(row.After))
}

func TestRead_ReplacesAValueOverTheValueLimitWithAMark(t *testing.T) {
	// One character more than the case above: 16385 bytes encoded.
	value := strings.Repeat("a", domain.MaxPlanChangeValueBytes-1)

	row := onlyRow(t, plan(resource("null_resource.x", `["delete"]`, `"before":"`+value+`","after":null`)))

	assert.Equal(t, tooLarge, string(row.Before))
}

func TestRead_ReplacesReplacePathsOverTheValueLimitWithAMark(t *testing.T) {
	// Each path is ["xxxxxxxxxx"]: 14 bytes plus a comma, so 2000 of them
	// are about 30 KiB.
	paths := strings.TrimSuffix(strings.Repeat(`["xxxxxxxxxx"],`, 2000), ",")

	row := onlyRow(t, plan(resource("null_resource.x", `["delete","create"]`, `"replace_paths":[`+paths+`]`)))

	assert.Equal(t, tooLarge, string(row.ReplacePaths))
}

// The text limit is 2048 bytes; a field over it is cut to 2045 bytes and
// ends in "…", which is 3 bytes in UTF-8.

func TestRead_CutsALongAddressRatherThanDroppingTheList(t *testing.T) {
	// A for_each key of 2100 characters, as in a for_each over PEM
	// certificates: the address is 17 + 2100 + 2 = 2119 bytes. The prefix
	// `null_resource.x["` is 17 bytes, so 2028 of the zeros fit before "…".
	long := `null_resource.x["` + strings.Repeat("0", 2100) + `"]`

	changes := readChanges(t, plan(
		resource(long, `["create"]`, ""),
		resource("null_resource.short", `["create"]`, ""),
	))

	assert.Equal(t, []string{
		"null_resource.short",
		`null_resource.x["` + strings.Repeat("0", 2028) + "…",
	}, addressesOf(changes.Changes))
}

func TestRead_CutsALongImportID(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["no-op"]`,
		`"importing":{"id":"`+strings.Repeat("i", 2100)+`"}`)))

	assert.Equal(t, strings.Repeat("i", 2045)+"…", row.ImportingID)
}

func TestRead_KeepsATextFieldAtTheTextLimitWhole(t *testing.T) {
	// `null_resource.x` is 15 bytes; 2033 more make exactly 2048.
	address := "null_resource.x" + strings.Repeat("a", 2033)

	row := onlyRow(t, plan(resource(address, `["create"]`, "")))

	assert.Equal(t, address, row.Address)
}

func TestRead_CutsALongTextFieldOnACharacterBoundary(t *testing.T) {
	// `null_resource.xy` is 16 bytes and each é is 2, so byte 2045 falls in
	// the middle of the 1015th é. The cut backs off to the end of the 1014th:
	// 16 + 2028 = 2044 bytes, then "…".
	address := "null_resource.xy" + strings.Repeat("é", 1100)

	row := onlyRow(t, plan(resource(address, `["create"]`, "")))

	assert.Equal(t, "null_resource.xy"+strings.Repeat("é", 1014)+"…", row.Address)
}

// --- malformed and hostile input ---

func TestRead_FailsOnJSONItCannotDecode(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"an empty body", ``},
		{"not JSON", `Error: no saved plan`},
		{"a truncated document", `{"format_version":"1.2","resource_changes":[{"address":"a"`},
		{"resource changes that are not a list", `{"format_version":"1.2","resource_changes":"all of them"}`},
		{"a format version that is a number", `{"format_version":1.2,"resource_changes":[]}`},
		{"actions that are not a list", `{"format_version":"1.2","resource_changes":[{"address":"a","change":{"actions":"create"}}]}`},
		{"an action that is not a string", `{"format_version":"1.2","resource_changes":[{"address":"a","change":{"actions":[1]}}]}`},
		{"an address that is an object", `{"format_version":"1.2","resource_changes":[{"address":{},"change":{"actions":["create"]}}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, changes, err := planchanges.Read([]byte(tc.body))

			require.Error(t, err)
			assert.Nil(t, changes)
		})
	}
}

func TestRead_ListsAPlanWithNoResourceChanges(t *testing.T) {
	summary, changes, err := planchanges.Read([]byte(`{"format_version":"1.2"}`))

	require.NoError(t, err)
	assert.Equal(t, domain.PlanSummary{}, summary)
	require.NotNil(t, changes)
	assert.Empty(t, changes.Changes)
	assert.Zero(t, changes.Total)
}

func TestRead_ReplacesEveryNULItHandsOn(t *testing.T) {
	// Postgres text and jsonb refuse a NUL; each becomes U+FFFD so the plan
	// can be stored. Every text field, a value, a key and a replace path
	// carry one.
	row := onlyRow(t, plan(`{"address":"null_resource.a\u0000","previous_address":"null_resource.b\u0000",`+
		`"module_address":"module.m\u0000","mode":"managed\u0000","type":"null\u0000","name":"a\u0000",`+
		`"provider_name":"p\u0000","deposed":"d\u0000","action_reason":"r\u0000",`+
		`"change":{"actions":["update"],"before":{"k\u0000":"v\u0000"},"after":["\u0000"],`+
		`"replace_paths":[["k\u0000"]],"importing":{"id":"i\u0000"}}}`))

	assert.Equal(t, domain.PlanResourceChange{
		Address:         "null_resource.a\uFFFD",
		PreviousAddress: "null_resource.b\uFFFD",
		ModuleAddress:   "module.m\uFFFD",
		Mode:            "managed\uFFFD",
		Type:            "null\uFFFD",
		Name:            "a\uFFFD",
		ProviderName:    "p\uFFFD",
		Deposed:         "d\uFFFD",
		Action:          "update",
		ActionReason:    "r\uFFFD",
		ImportingID:     "i\uFFFD",
		ReplacePaths:    json.RawMessage(`[["k` + "\uFFFD" + `"]]`),
		Before:          json.RawMessage(`{"k` + "\uFFFD" + `":"v` + "\uFFFD" + `"}`),
		After:           json.RawMessage(`["` + "\uFFFD" + `"]`),
	}, row)
}

func TestRead_ReplacesANULInAnUnknownAction(t *testing.T) {
	row := onlyRow(t, plan(resource("null_resource.x", `["future\u0000"]`, "")))

	assert.Equal(t, domain.PlanChangeAction("future\uFFFD"), row.Action)
}

func TestRead_ReplacesInvalidUTF8(t *testing.T) {
	// Raw 0xff and a lone surrogate escape are not UTF-8; JSON decoding
	// turns each into U+FFFD, so neither reaches a text column.
	row := onlyRow(t, plan(`{"address":"null_resource.`+"\xff"+`","change":{"actions":["create"],`+
		`"before":null,"after":{"v":"\ud800"}}}`))

	assert.Equal(t, "null_resource.\uFFFD", row.Address)
	assert.Equal(t, `{"v":"`+"\uFFFD"+`"}`, string(row.After))
}

func TestRead_IgnoresMarksOfTheWrongShape(t *testing.T) {
	// Marks that don't mirror the value's shape fail neither the plan nor
	// the list. What such a value shows is deliberately not pinned, so the
	// masking can still move to fail closed.
	changes := readChanges(t, plan(resource("null_resource.x", `["update"]`,
		`"before":{"a":["x"]},"after":{"a":"y"},"after_unknown":"yes",`+
			`"before_sensitive":{"a":{"b":true}},"after_sensitive":[true]`)))

	assert.Len(t, changes.Changes, 1)
}
