package queue_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/queue"
)

// errBadPayload is what keyFromPayload reports for a payload it cannot read,
// so a test can check the registry passes the derivation's own error on.
var errBadPayload = errors.New("payload has no name")

// keyFromPayload derives a key the way real kinds do: from a field of the
// payload, so the same resource always lands on the same key.
func keyFromPayload(payload json.RawMessage) (string, error) {
	var fields struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(payload, &fields); err != nil || fields.Name == "" {
		return "", errBadPayload
	}
	return "stack/" + fields.Name, nil
}

func emptyKey(json.RawMessage) (string, error) { return "", nil }

func TestNewSpecRegistryRejectsASpecWithAnEmptyKind(t *testing.T) {
	_, err := queue.NewSpecRegistry(queue.Spec{Kind: "", Key: keyFromPayload})

	require.Error(t, err)
}

func TestNewSpecRegistryRejectsASpecWithoutAKeyDerivation(t *testing.T) {
	// Without Key, every enqueue of the kind would fail; the registry makes
	// that a startup failure instead.
	_, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply"})

	require.Error(t, err)
}

func TestNewSpecRegistryRejectsTwoSpecsForOneKind(t *testing.T) {
	// Two specs for one kind would leave which key derivation and mode apply
	// up to registration order.
	_, err := queue.NewSpecRegistry(
		queue.Spec{Kind: "stack.apply", Mode: queue.ModeJob, Key: keyFromPayload},
		queue.Spec{Kind: "stack.apply", Mode: queue.ModeReconcile, Key: keyFromPayload},
	)

	require.Error(t, err)
}

func TestSpecReturnsTheSpecRegisteredForAKind(t *testing.T) {
	registry, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply", Mode: queue.ModeReconcile, Key: keyFromPayload})
	require.NoError(t, err)

	spec, ok := registry.Spec("stack.apply")

	require.True(t, ok)
	assert.Equal(t, queue.ModeReconcile, spec.Mode)
}

func TestSpecReportsAnUnregisteredKindAsMissing(t *testing.T) {
	registry, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply", Key: keyFromPayload})
	require.NoError(t, err)

	_, ok := registry.Spec("stack.destroy")

	assert.False(t, ok)
}

func TestResolveFillsTheKeyAndModeFromTheKindsSpec(t *testing.T) {
	registry, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply", Mode: queue.ModeReconcile, Key: keyFromPayload})
	require.NoError(t, err)
	request := queue.Request{
		Kind:         "stack.apply",
		Payload:      json.RawMessage(`{"name":"network"}`),
		ActorSubject: "user:alice",
		TenantID:     "tenant-1",
	}

	resolved, err := registry.Resolve(request)

	require.NoError(t, err)
	assert.Equal(t, queue.Resolved{
		Kind:         "stack.apply",
		Key:          "stack/network",
		Mode:         queue.ModeReconcile,
		Payload:      json.RawMessage(`{"name":"network"}`),
		ActorSubject: "user:alice",
		TenantID:     "tenant-1",
	}, resolved)
}

func TestResolveRejectsAnUnregisteredKindWithErrUnknownKind(t *testing.T) {
	registry, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply", Key: keyFromPayload})
	require.NoError(t, err)

	_, err = registry.Resolve(queue.Request{Kind: "stack.destroy", Payload: json.RawMessage(`{"name":"network"}`)})

	assert.ErrorIs(t, err, queue.ErrUnknownKind)
}

func TestResolvePassesOnTheKeyDerivationsError(t *testing.T) {
	registry, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply", Key: keyFromPayload})
	require.NoError(t, err)

	_, err = registry.Resolve(queue.Request{Kind: "stack.apply", Payload: json.RawMessage(`{}`)})

	assert.ErrorIs(t, err, errBadPayload)
}

func TestResolveRejectsAnEmptyDerivedKey(t *testing.T) {
	// An empty key would put every intent of the kind on one row, so a Job
	// kind would silently swallow all but the first.
	registry, err := queue.NewSpecRegistry(queue.Spec{Kind: "stack.apply", Key: emptyKey})
	require.NoError(t, err)

	_, err = registry.Resolve(queue.Request{Kind: "stack.apply", Payload: json.RawMessage(`{"name":"network"}`)})

	require.Error(t, err)
}

func TestNewRegistryRejectsTwoHandlersForOneKind(t *testing.T) {
	_, err := queue.NewRegistry(handlerFor("stack.apply", succeed), handlerFor("stack.apply", succeed))

	require.Error(t, err)
}

func TestNewRegistryRejectsAHandlerWhoseSpecIsInvalid(t *testing.T) {
	// The handler registry is built on the spec registry, so a spec it would
	// reject must fail here too rather than at enqueue time.
	_, err := queue.NewRegistry(handler{kind: "stack.apply", deliver: succeed, key: nil})

	require.Error(t, err)
}

func TestRegistryHandlerReturnsTheHandlerRegisteredForAKind(t *testing.T) {
	registry, err := queue.NewRegistry(handlerFor("stack.apply", succeed), handlerFor("stack.destroy", succeed))
	require.NoError(t, err)

	found, ok := registry.Handler("stack.apply")

	require.True(t, ok)
	assert.Equal(t, queue.Kind("stack.apply"), found.Spec().Kind)
}

func TestRegistryHandlerReportsAnUnregisteredKindAsMissing(t *testing.T) {
	registry, err := queue.NewRegistry(handlerFor("stack.apply", succeed))
	require.NoError(t, err)

	_, ok := registry.Handler("stack.destroy")

	assert.False(t, ok)
}

func TestRegistryKindsListsEveryRegisteredKind(t *testing.T) {
	registry, err := queue.NewRegistry(handlerFor("stack.apply", succeed), handlerFor("stack.destroy", succeed))
	require.NoError(t, err)

	kinds := registry.Kinds()

	assert.ElementsMatch(t, []queue.Kind{"stack.apply", "stack.destroy"}, kinds)
}

func TestRegistrySpecsResolvesWithTheHandlersKeyDerivation(t *testing.T) {
	// A producer enqueues through Specs(); it must derive the same key the
	// handler declared, or the delivering side and the enqueuing side would
	// disagree about which row a resource lives on.
	registry, err := queue.NewRegistry(handlerFor("stack.apply", succeed))
	require.NoError(t, err)

	resolved, err := registry.Specs().Resolve(queue.Request{Kind: "stack.apply", Payload: json.RawMessage(`{"name":"network"}`)})

	require.NoError(t, err)
	assert.Equal(t, "stack/network", resolved.Key)
}

func TestCursorIsValidWithATimeAndAPositiveID(t *testing.T) {
	cursor := queue.Cursor{CreatedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), ID: 7}

	assert.True(t, cursor.Valid())
}

func TestCursorWithoutATimeIsInvalid(t *testing.T) {
	cursor := queue.Cursor{ID: 7}

	assert.False(t, cursor.Valid())
}

func TestCursorWithoutAPositiveIDIsInvalid(t *testing.T) {
	cursor := queue.Cursor{CreatedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), ID: 0}

	assert.False(t, cursor.Valid())
}
