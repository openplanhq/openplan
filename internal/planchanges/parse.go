// Package planchanges reads a saved plan's `tofu show -json` into the
// resource changes a run's Changes view lists.
//
// It runs on the executor, inside the sandbox that ran the plan: the JSON
// holds variable values, the prior state and sensitive values in plaintext,
// so it never leaves that sandbox. Only what Read returns does, with every
// sensitive value and every one of the run's secrets already replaced.
package planchanges

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	version "github.com/hashicorp/go-version"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/vishu42/openplan/internal/domain"
)

// planJSON is the part of `tofu show -json` this package reads. The rest,
// prior_state and configuration above all, is skipped rather than decoded:
// it can be most of the file, and this runs inside the plan's
// memory-limited sandbox.
type planJSON struct {
	FormatVersion   string                   `json:"format_version"`
	ResourceChanges []*tfjson.ResourceChange `json:"resource_changes"`
}

// Read reads a plan's JSON once, into its counts and its resource changes.
//
// The counts are the plan's own: JSON that can't be read is an error, and
// the plan fails with it, as it always has. The list is the reviewer's: it is
// nil when this openplan can't list the changes, such as a format major
// version other than 1, which the format's rules say a reader must refuse,
// and the plan stands without it.
//
// The list masks what tofu marks sensitive and, wherever they appear in it,
// secrets, the run's credential values, longest first as the executor lists
// them: tofu marks only what a template declares sensitive, so a secret
// passed through a variable that isn't would otherwise be listed in the
// clear, though the run's log masks it (#920).
func Read(body []byte, secrets ...string) (domain.PlanSummary, *domain.PlanChanges, error) {
	var plan planJSON
	decoder := json.NewDecoder(bytes.NewReader(body))
	// Numbers stay as written: a large integer read as a float would show
	// as a different value than the one being applied.
	decoder.UseNumber()
	if err := decoder.Decode(&plan); err != nil {
		return domain.PlanSummary{}, nil, fmt.Errorf("decode saved plan: %w", err)
	}
	return summarize(plan.ResourceChanges), list(plan, scrubber(secrets)), nil
}

// summarize counts the changes the way tofu's own "Plan: N to add, N to
// change, N to destroy" line does: a replacement is one add and one destroy,
// and reads, no-ops and forgets count as nothing.
func summarize(resources []*tfjson.ResourceChange) domain.PlanSummary {
	var summary domain.PlanSummary
	for _, resource := range resources {
		if resource == nil || resource.Change == nil {
			continue
		}
		for _, action := range resource.Change.Actions {
			switch action {
			case tfjson.ActionCreate:
				summary.Add++
			case tfjson.ActionUpdate:
				summary.Change++
			case tfjson.ActionDelete:
				summary.Destroy++
			case tfjson.ActionNoop, tfjson.ActionRead, tfjson.ActionForget:
			}
		}
	}
	return summary
}

// list is the plan's resource changes in reading order, cut to the domain
// limits, or nil when the plan's format isn't one this openplan reads.
//
// Reads and no-ops are left out, as tofu's own "Plan:" line leaves them out,
// except a no-op that imports or moves a resource, which a reviewer should
// still see.
func list(plan planJSON, scrub scrubber) *domain.PlanChanges {
	if !supportedFormat(plan.FormatVersion) {
		return nil
	}
	changes := make([]domain.PlanResourceChange, 0, len(plan.ResourceChanges))
	for _, resource := range plan.ResourceChanges {
		if resource == nil || resource.Change == nil {
			continue
		}
		change, ok, err := resourceChange(resource, scrub)
		if err != nil {
			return nil
		}
		if ok {
			changes = append(changes, change)
		}
	}
	domain.SortPlanResourceChanges(changes)
	fitted := fit(changes)
	return &fitted
}

// supportedFormat reports whether version is a 1.x plan format. 0.x is
// refused although terraform-json reads it: it has no before_sensitive or
// after_sensitive, so nothing in it says which values to mask.
func supportedFormat(formatVersion string) bool {
	parsed, err := version.NewVersion(formatVersion)
	return err == nil && parsed.Segments()[0] == 1
}

// resourceChange is one resource's row, or false for a change nobody needs
// to review.
func resourceChange(resource *tfjson.ResourceChange, scrub scrubber) (domain.PlanResourceChange, bool, error) {
	change := resource.Change
	words := actionWords(change.Actions)
	action, createBeforeDestroy := foldActions(words)
	importing := change.Importing != nil
	moved := resource.PreviousAddress != "" && resource.PreviousAddress != resource.Address
	switch words {
	case readActions:
		return domain.PlanResourceChange{}, false, nil
	case noOpActions, "":
		switch {
		case importing:
			action = domain.PlanChangeImport
		case moved:
			action = domain.PlanChangeMove
		default:
			return domain.PlanResourceChange{}, false, nil
		}
	}

	// Mode, action and reason are tofu's own words, never a template's value,
	// and the list is sorted, filtered and explained by them, so a short
	// secret that occurs in one (the "e" in "destroy") doesn't mask it: they
	// are only scrubbed of NULs.
	var tofusWords scrubber
	row := domain.PlanResourceChange{
		Address:             scrub.fitText(resource.Address),
		PreviousAddress:     scrub.fitText(resource.PreviousAddress),
		ModuleAddress:       scrub.fitText(resource.ModuleAddress),
		Mode:                tofusWords.fitText(string(resource.Mode)),
		Type:                scrub.fitText(resource.Type),
		Name:                scrub.fitText(resource.Name),
		ProviderName:        scrub.fitText(resource.ProviderName),
		Deposed:             scrub.fitText(resource.DeposedKey),
		Action:              domain.PlanChangeAction(tofusWords.fitText(string(action))),
		CreateBeforeDestroy: createBeforeDestroy,
		ActionReason:        tofusWords.fitText(string(resource.ActionReason)),
	}
	if importing {
		row.ImportingID = scrub.fitText(change.Importing.ID)
	}
	var err error
	if len(change.ReplacePaths) > 0 {
		if row.ReplacePaths, err = encodeValue(scrub.value(change.ReplacePaths)); err != nil {
			return domain.PlanResourceChange{}, false, err
		}
	}
	shownBefore := scrub.value(mask(change.Before, change.BeforeSensitive))
	if change.Before != nil {
		if row.Before, err = encodeValue(shownBefore); err != nil {
			return domain.PlanResourceChange{}, false, err
		}
	}
	// after is unset for a destroy or a forget, though tofu still writes an
	// empty after_unknown for one. An unknown value is absent from after, so
	// it is put back, marked, before anything is masked.
	if change.After != nil || anyMarked(change.AfterUnknown) {
		after := markUnknown(change.After, change.AfterUnknown)
		shownAfter := scrub.value(mask(after, change.AfterSensitive))
		if change.Before != nil {
			shownAfter = scrub.sayChanged(change.Before, after, shownBefore, shownAfter)
		}
		if row.After, err = encodeValue(shownAfter); err != nil {
			return domain.PlanResourceChange{}, false, err
		}
	}
	return row, true, nil
}

// tofu's action lists that resourceChange settles before folding: a read
// is never listed, and a no-op only when it imports or moves the resource.
const (
	readActions = "read"
	noOpActions = "no-op"
)

// actionWords is tofu's action list as one comma-joined string, the form
// the switches here match on.
func actionWords(actions tfjson.Actions) string {
	words := make([]string, len(actions))
	for i, action := range actions {
		words[i] = string(action)
	}
	return strings.Join(words, ",")
}

// foldActions turns tofu's action list, as actionWords joins it, into one
// action. Both replace orders are a replace; createBeforeDestroy says which
// order. A list it doesn't recognise keeps its words, so an action added in
// a later version still shows as what tofu called it.
func foldActions(words string) (domain.PlanChangeAction, bool) {
	switch words {
	case "create":
		return domain.PlanChangeCreate, false
	case "update":
		return domain.PlanChangeUpdate, false
	case "delete":
		return domain.PlanChangeDestroy, false
	case "delete,create":
		return domain.PlanChangeReplace, false
	case "create,delete":
		return domain.PlanChangeReplace, true
	case "forget":
		return domain.PlanChangeForget, false
	default:
		return domain.PlanChangeAction(strings.ReplaceAll(words, ",", "-")), false
	}
}

// mask replaces every value its sensitivity marks as sensitive. The marks
// mirror the value's shape with true on sensitive leaves, and true on a whole
// object or list marks all of it.
func mask(value, sensitive any) any {
	if marked, ok := sensitive.(bool); ok {
		if marked {
			return domain.PlanValueSensitive
		}
		return value
	}
	switch typed := value.(type) {
	case map[string]any:
		marks, _ := sensitive.(map[string]any)
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[key] = mask(child, marks[key])
		}
		return out
	case []any:
		marks, _ := sensitive.([]any)
		out := make([]any, len(typed))
		for i, child := range typed {
			var mark any
			if i < len(marks) {
				mark = marks[i]
			}
			out[i] = mask(child, mark)
		}
		return out
	default:
		return value
	}
}

// unknownValue is markUnknown's mark until it is scrubbed: a type of its own,
// so that a template's text that spells the mark isn't taken for one.
type unknownValue string

// markUnknown puts back, as PlanValueKnownAfter, every value after_unknown
// marks: tofu leaves those out of after, which would read as removed.
func markUnknown(value, unknown any) any {
	if marked, ok := unknown.(bool); ok {
		if marked {
			return unknownValue(domain.PlanValueKnownAfter)
		}
		return value
	}
	switch marks := unknown.(type) {
	case map[string]any:
		object, _ := value.(map[string]any)
		out := make(map[string]any, len(object)+len(marks))
		maps.Copy(out, object)
		for key, mark := range marks {
			out[key] = markUnknown(out[key], mark)
		}
		return out
	case []any:
		list, _ := value.([]any)
		length := max(len(list), len(marks))
		out := make([]any, length)
		for i := range out {
			var child, mark any
			if i < len(list) {
				child = list[i]
			}
			if i < len(marks) {
				mark = marks[i]
			}
			out[i] = markUnknown(child, mark)
		}
		return out
	default:
		return value
	}
}

// anyMarked reports whether marks, a sensitivity or unknown structure, marks
// anything at all.
func anyMarked(marks any) bool {
	switch typed := marks.(type) {
	case bool:
		return typed
	case map[string]any:
		for _, mark := range typed {
			if anyMarked(mark) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(typed, anyMarked)
	}
	return false
}

// scrubber makes tofu's strings fit to store and show: each of the run's
// secrets masked, then each NUL, which Postgres refuses, replaced with U+FFFD,
// the replacement character. A value is scrubbed after tofu's marks are put
// on it, since they are matched to it by key.
type scrubber []string

// text is one string scrubbed.
func (scrub scrubber) text(text string) string {
	return strings.ReplaceAll(domain.Redact(text, scrub), "\x00", "\uFFFD")
}

// value is text over every string in a decoded JSON value, keys included.
func (scrub scrubber) value(value any) any {
	switch typed := value.(type) {
	case string:
		return scrub.text(typed)
	case unknownValue:
		return scrub.text(string(typed))
	case json.Number:
		// The log shows a number as text, so a secret in one is masked as
		// in any text; masked, it is no number, and is kept as a string.
		if masked := scrub.text(string(typed)); masked != string(typed) {
			return masked
		}
		return typed
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[scrub.text(key)] = scrub.value(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = scrub.value(child)
		}
		return out
	default:
		return value
	}
}

// sayChanged is shownAfter with every value that differs from the one before
// it, but reads the same once both are masked, replaced by the mark that says
// so. Whoever approves the plan reads only what is shown, and would otherwise
// take the value for unchanged. The marks go on last, so nothing scrubs them.
func (scrub scrubber) sayChanged(before, after, shownBefore, shownAfter any) any {
	if reflect.DeepEqual(before, after) {
		return shownAfter
	}
	switch shown := shownAfter.(type) {
	case map[string]any:
		was, _ := shownBefore.(map[string]any)
		old, _ := before.(map[string]any)
		current, _ := after.(map[string]any)
		out := maps.Clone(shown)
		for key, child := range current {
			name := scrub.text(key)
			oldChild, had := old[key]
			wasChild, hadShown := was[name]
			nowChild, shows := out[name]
			if had && hadShown && shows && !reflect.DeepEqual(oldChild, child) {
				out[name] = scrub.sayChanged(oldChild, child, wasChild, nowChild)
			}
		}
		shownAfter = out
	case []any:
		was, _ := shownBefore.([]any)
		old, _ := before.([]any)
		current, _ := after.([]any)
		out := slices.Clone(shown)
		for i := range min(len(was), len(old), len(current), len(out)) {
			out[i] = scrub.sayChanged(old[i], current[i], was[i], out[i])
		}
		shownAfter = out
	}
	if reflect.DeepEqual(shownBefore, shownAfter) {
		return domain.PlanValueSensitiveChanged
	}
	return shownAfter
}

// encodeValue encodes a scrubbed value for storage, or the too-large mark
// when it is over the per-value limit, which a mask longer than the secret it
// replaces can push it past.
func encodeValue(value any) (json.RawMessage, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(encoded) > domain.MaxPlanChangeValueBytes {
		return json.Marshal(domain.PlanValueTooLargeToShow)
	}
	return encoded, nil
}

// fitText makes one of tofu's strings storable as a row's text field. It is
// scrubbed first, so a cut never leaves a secret's start behind; and the
// control plane drops the whole list when any field is over the limit, so one
// long address (a for_each over PEM certificates, say) is cut here, on a
// character boundary, rather than hiding every other change.
func (scrub scrubber) fitText(text string) string {
	text = scrub.text(text)
	if len(text) <= domain.MaxPlanChangeTextBytes {
		return text
	}
	cut := domain.MaxPlanChangeTextBytes - len(textCutMarker)
	for !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + textCutMarker
}

// textCutMarker ends a text field fitText cut.
const textCutMarker = "…"

// fit keeps the head of the sorted changes within the row and byte limits.
// Sorting first means a cut drops creates before it drops any destroy.
func fit(changes []domain.PlanResourceChange) domain.PlanChanges {
	kept := 0
	size := 0
	for _, change := range changes {
		if kept == domain.MaxPlanResourceChanges {
			break
		}
		encoded, err := json.Marshal(change)
		if err != nil || size+len(encoded) > domain.MaxPlanChangesBytes {
			break
		}
		size += len(encoded)
		kept++
	}
	return domain.PlanChanges{
		Changes:   changes[:kept],
		Total:     len(changes),
		Truncated: kept < len(changes),
	}
}
