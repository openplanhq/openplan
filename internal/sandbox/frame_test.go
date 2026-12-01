package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// The worker reads what a sandbox writes to its stdout, and tenant code ran in
// that sandbox, so the stream is hostile input. Well-formed streams here come
// from Serve itself, so each round trip crosses both halves of the protocol;
// malformed ones are written out byte by byte from the documented frame: one
// byte of kind ('o' output, 'r' result), a four-byte big-endian length, then
// the payload.

func TestABodysOutputAndResultReachTheWorker(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("Plan: 1 to add.\n", map[string]int{"add": 1})))

	got := run(runsc.runtime(t), planJob)

	require.NoError(t, got.err)
	assert.JSONEq(t, `{"add":1}`, string(got.data))
	assert.Equal(t, "Plan: 1 to add.\n", got.output)
}

func TestOutputLongerThanOneFrameReachesTheWorkerWhole(t *testing.T) {
	// 40 KiB is more than one 32 KiB output frame may carry, which the worker
	// refuses, so this passes only if Serve splits it, into an exactly 32 KiB
	// frame the worker accepts and an 8 KiB one.
	long := strings.Repeat("x", 40<<10)
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes(long, nil)))

	got := run(runsc.runtime(t), planJob)

	require.NoError(t, got.err)
	assert.Equal(t, long, got.output)
}

func TestABodysErrorReachesTheWorkerAsItsMessage(t *testing.T) {
	// Callers match the error by its text, the only form that crosses.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, func(context.Context, json.RawMessage, io.Writer) (any, error) {
		return nil, errors.New("state lock held by another run")
	}))

	got := run(runsc.runtime(t), planJob)

	require.EqualError(t, got.err, "state lock held by another run")
	assert.Nil(t, got.data)
}

func TestServeExitsZeroForABodyThatSucceeds(t *testing.T) {
	handlers := map[string]sandbox.Handler{"plan": writes("", "planned")}

	code := sandbox.Serve(context.Background(), handlers, []string{"plan"}, strings.NewReader(`{}`), io.Discard)

	assert.Equal(t, 0, code)
}

func TestServeExitsOneForABodyThatFails(t *testing.T) {
	handlers := map[string]sandbox.Handler{"plan": func(context.Context, json.RawMessage, io.Writer) (any, error) {
		return nil, errors.New("init failed")
	}}

	code := sandbox.Serve(context.Background(), handlers, []string{"plan"}, strings.NewReader(`{}`), io.Discard)

	assert.Equal(t, 1, code)
}

func TestServeExitsTwoForAnActivityNoBodyAnswers(t *testing.T) {
	answered := serve(map[string]sandbox.Handler{}, "apply")

	assert.Equal(t, 2, answered.code)
}

func TestAnActivityNoBodyAnswersFailsItsRunNamingIt(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", serve(map[string]sandbox.Handler{}, "apply").stdout)

	got := run(runsc.runtime(t), planJob)

	assert.EqualError(t, got.err, `no activity "apply"`)
}

func TestServeExitsTwoWithoutExactlyOneActivityName(t *testing.T) {
	handlers := map[string]sandbox.Handler{"plan": writes("", "planned")}

	code := sandbox.Serve(context.Background(), handlers, []string{"plan", "apply"}, strings.NewReader(`{}`), io.Discard)

	assert.Equal(t, 2, code)
}

func TestServeAcceptsARequestOfExactlySixteenMiB(t *testing.T) {
	ran := false
	handlers := map[string]sandbox.Handler{"plan": func(context.Context, json.RawMessage, io.Writer) (any, error) {
		ran = true
		return nil, nil
	}}

	code := sandbox.Serve(context.Background(), handlers, []string{"plan"}, strings.NewReader(strings.Repeat(" ", 16<<20)), io.Discard)

	assert.Equal(t, 0, code)
	assert.True(t, ran)
}

func TestServeRefusesARequestOverSixteenMiBWithoutRunningTheBody(t *testing.T) {
	// 16 MiB is the request bound; one byte past it is refused before the
	// body sees any of it.
	ran := false
	handlers := map[string]sandbox.Handler{"plan": func(context.Context, json.RawMessage, io.Writer) (any, error) {
		ran = true
		return nil, nil
	}}

	code := sandbox.Serve(context.Background(), handlers, []string{"plan"}, strings.NewReader(strings.Repeat(" ", 16<<20+1)), io.Discard)

	assert.Equal(t, 2, code)
	assert.False(t, ran)
}

func TestServeExitsOneForAResultItCannotEncode(t *testing.T) {
	answered := serve(map[string]sandbox.Handler{"plan": writes("", make(chan int))}, "plan")

	assert.Equal(t, 1, answered.code)
}

func TestAResultTheBodyCannotEncodeFailsItsRunSayingSo(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", make(chan int))))

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "encode the result")
}

func TestAResultLargerThanAnOutputFrameReachesTheWorker(t *testing.T) {
	// A result may run to 1 MiB, past the 32 KiB an output frame may: 100 KiB
	// of plan JSON is ordinary.
	large := strings.Repeat("x", 100<<10)
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", large)))

	got := run(runsc.runtime(t), planJob)

	require.NoError(t, got.err)
	assert.JSONEq(t, `"`+large+`"`, string(got.data))
}

func TestAnOutputFrameLongerThan32KiBIsRefusedBeforeItsPayloadIsRead(t *testing.T) {
	// 0x00008001 is 32 KiB + 1; no payload follows, so reading it would
	// have failed differently.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'o', 0x00, 0x00, 0x80, 0x01})

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "frame too large")
	assert.Nil(t, got.data)
}

func TestAResultFrameLongerThanOneMiBIsRefusedBeforeItsPayloadIsRead(t *testing.T) {
	// 0x00100001 is 1 MiB + 1, MaxResultSize's next byte.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'r', 0x00, 0x10, 0x00, 0x01})

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "frame too large")
	assert.Nil(t, got.data)
}

func TestAFrameCutShortInItsPayloadIsAnError(t *testing.T) {
	// Declares 10 bytes, carries 3.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'o', 0x00, 0x00, 0x00, 0x0a, 'a', 'b', 'c'})

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "read the sandbox's output: unexpected EOF")
}

func TestAFrameCutShortInItsHeaderIsAnError(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'o', 0x00, 0x00})

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "read the sandbox's output: unexpected EOF")
}

func TestAFrameOfAnUnknownKindIsRefused(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'x', 0x00, 0x00, 0x00, 0x00})

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, `unknown frame kind 'x'`)
}

func TestAResultThatIsNotJSONIsRefused(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'r', 0x00, 0x00, 0x00, 0x03, 'n', 'o', 't'})

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "decode the activity's result")
	assert.Nil(t, got.data)
}

func TestAnythingWrittenAfterTheResultFailsTheRun(t *testing.T) {
	// The result must be last: a body sharing its sandbox with tofu could
	// otherwise have its answer followed, or replaced, by tofu's.
	stream := append(served(t, writes("", "planned")), 'o', 0x00, 0x00, 0x00, 0x01, 'x')
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", stream)

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "the sandbox wrote past its result")
	assert.Nil(t, got.data)
}

func TestASecondResultCannotReplaceTheFirst(t *testing.T) {
	stream := append(served(t, writes("", "planned")), served(t, writes("", "replaced"))...)
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", stream)

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, "the sandbox wrote past its result")
	assert.Nil(t, got.data)
}

func TestASandboxWritingGarbageIsKilled(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", []byte{'x', 0x00, 0x00, 0x00, 0x00})
	runtime := runsc.runtime(t)

	require.Error(t, run(runtime, planJob).err)

	assert.Contains(t, runsc.calls(t), "--root "+runtime.State+"/runsc --platform systrap --overlay2 root:memory --network sandbox kill --all "+runsc.sandboxID(t)+" KILL")
}
