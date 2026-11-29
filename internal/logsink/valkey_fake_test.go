package logsink_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/logsink"
)

// fakeValkey stands in for Valkey at the package's own seams, logsink.Stream (the
// executor's writes) and logsink.Reader (the api's reads), keeping streams in
// memory. It models only what those calls promise: ids of milliseconds and a
// sequence within one, inclusive XRANGE bounds with "-" and "+", an error for
// any other bound that is not an id, XREAD returning entries after an id or
// blocking until one comes, its context ends, or Block passes (redis.Nil),
// EXPIRE/EXPIRE NX doing nothing to a key that does not exist, and every
// call failing on a context that has already ended, as go-redis does.
type fakeValkey struct {
	mu      sync.Mutex
	streams map[string][]redis.XMessage
	ttls    map[string]time.Duration
	// added counts appends; it makes the next id.
	added uint64
	// changed is closed and replaced on every append, waking blocked XREADs.
	changed chan struct{}
	// held, while set, keeps XREAD from returning the entries it has found,
	// so a test can append entries a tailer has not yet seen.
	held chan struct{}

	// Faults to inject: each call takes the head of its queue, and an empty
	// queue or a nil head means the call succeeds.
	xaddErrs, expireNXErrs, xrangeErrs, xreadErrs []error
}

var (
	_ logsink.Stream = (*fakeValkey)(nil)
	_ logsink.Reader = (*fakeValkey)(nil)
)

var errValkeyDown = errors.New("valkey: connection refused")

func newValkey() *fakeValkey {
	return &fakeValkey{streams: map[string][]redis.XMessage{}, ttls: map[string]time.Duration{}, changed: make(chan struct{})}
}

func popErr(queue *[]error) error {
	if len(*queue) == 0 {
		return nil
	}
	err := (*queue)[0]
	*queue = (*queue)[1:]
	return err
}

func (v *fakeValkey) XAdd(ctx context.Context, a *redis.XAddArgs) *redis.StringCmd {
	cmd := redis.NewStringCmd(ctx)
	if err := ctx.Err(); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := popErr(&v.xaddErrs); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	values, ok := a.Values.(map[string]any)
	if !ok {
		cmd.SetErr(fmt.Errorf("fake valkey: values are %T, want map[string]any", a.Values))
		return cmd
	}
	cmd.SetVal(v.addLocked(a.Stream, values))
	return cmd
}

// idsPerMillisecond is how many entries the fake puts in one millisecond.
// Valkey stamps an id with its clock's millisecond and numbers the entries
// within it, so the pieces of one flusher pass share a millisecond; four per
// millisecond, from 5-0, makes ids cross both parts' boundaries in most tests.
const idsPerMillisecond = 4

func (v *fakeValkey) addLocked(key string, values map[string]any) string {
	id := fmt.Sprintf("%d-%d", 5+v.added/idsPerMillisecond, v.added%idsPerMillisecond)
	v.added++
	v.streams[key] = append(v.streams[key], redis.XMessage{ID: id, Values: maps.Clone(values)})
	close(v.changed)
	v.changed = make(chan struct{})
	return id
}

func (v *fakeValkey) Expire(ctx context.Context, key string, ttl time.Duration) *redis.BoolCmd {
	cmd := redis.NewBoolCmd(ctx)
	if err := ctx.Err(); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	_, exists := v.streams[key]
	if exists {
		v.ttls[key] = ttl
	}
	cmd.SetVal(exists)
	return cmd
}

func (v *fakeValkey) ExpireNX(ctx context.Context, key string, ttl time.Duration) *redis.BoolCmd {
	cmd := redis.NewBoolCmd(ctx)
	if err := ctx.Err(); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := popErr(&v.expireNXErrs); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	_, exists := v.streams[key]
	_, hasTTL := v.ttls[key]
	if exists && !hasTTL {
		v.ttls[key] = ttl
	}
	cmd.SetVal(exists && !hasTTL)
	return cmd
}

func (v *fakeValkey) XRange(ctx context.Context, stream, start, stop string) *redis.XMessageSliceCmd {
	cmd := redis.NewXMessageSliceCmd(ctx)
	if err := ctx.Err(); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	if !validBound(start) || !validBound(stop) {
		cmd.SetErr(errInvalidStreamID)
		return cmd
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := popErr(&v.xrangeErrs); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	var out []redis.XMessage
	for _, message := range v.streams[stream] {
		if (start == "-" || !idLess(message.ID, start)) && (stop == "+" || !idLess(stop, message.ID)) {
			out = append(out, message)
		}
	}
	cmd.SetVal(out)
	return cmd
}

func (v *fakeValkey) XRevRangeN(ctx context.Context, stream, start, stop string, count int64) *redis.XMessageSliceCmd {
	cmd := redis.NewXMessageSliceCmd(ctx)
	if err := ctx.Err(); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	if start != "+" || stop != "-" || count != 1 {
		cmd.SetErr(fmt.Errorf("fake valkey: XREVRANGE %s %s COUNT %d is not modelled", start, stop, count))
		return cmd
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	messages := v.streams[stream]
	if len(messages) > 0 {
		cmd.SetVal([]redis.XMessage{messages[len(messages)-1]})
	}
	return cmd
}

func (v *fakeValkey) XRead(ctx context.Context, a *redis.XReadArgs) *redis.XStreamSliceCmd {
	cmd := redis.NewXStreamSliceCmd(ctx)
	if err := ctx.Err(); err != nil {
		cmd.SetErr(err)
		return cmd
	}
	key, after := a.Streams[0], a.Streams[1]
	if _, _, ok := parseStreamID(after); !ok {
		cmd.SetErr(errInvalidStreamID)
		return cmd
	}
	timeout := time.After(a.Block)
	for {
		v.mu.Lock()
		if err := popErr(&v.xreadErrs); err != nil {
			v.mu.Unlock()
			cmd.SetErr(err)
			return cmd
		}
		var fresh []redis.XMessage
		for _, message := range v.streams[key] {
			if idLess(after, message.ID) {
				fresh = append(fresh, message)
			}
		}
		changed, held := v.changed, v.held
		v.mu.Unlock()
		if len(fresh) > 0 && held == nil {
			cmd.SetVal([]redis.XStream{{Stream: key, Messages: fresh}})
			return cmd
		}
		if held != nil {
			changed = held
		}
		select {
		case <-changed:
		case <-ctx.Done():
			cmd.SetErr(ctx.Err())
			return cmd
		case <-timeout:
			cmd.SetErr(redis.Nil)
			return cmd
		}
	}
}

// errInvalidStreamID is Valkey's answer to an XRANGE or XREAD given
// something that is not a stream id.
var errInvalidStreamID = errors.New("ERR Invalid stream ID specified as stream command argument")

// parseStreamID reads a full milliseconds-sequence id. Valkey also takes a
// bare millisecond, which the registry never sends, so the fake refuses it.
func parseStreamID(id string) (ms, seq uint64, ok bool) {
	msPart, seqPart, found := strings.Cut(id, "-")
	ms, msErr := strconv.ParseUint(msPart, 10, 64)
	seq, seqErr := strconv.ParseUint(seqPart, 10, 64)
	return ms, seq, found && msErr == nil && seqErr == nil
}

// validBound reports whether XRANGE takes bound: "-", "+" or an id.
func validBound(bound string) bool {
	_, _, ok := parseStreamID(bound)
	return ok || bound == "-" || bound == "+"
}

// idLess orders two valid stream ids as Valkey does.
func idLess(a, b string) bool {
	aMS, aSeq, _ := parseStreamID(a)
	bMS, bSeq, _ := parseStreamID(b)
	return aMS < bMS || (aMS == bMS && aSeq < bSeq)
}

// add appends an entry as the executor would, returning its id.
func (v *fakeValkey) add(key string, entry logsink.Entry) string {
	return v.addRaw(key, entry.Values())
}

// addRaw appends a message whose fields need not make an entry.
func (v *fakeValkey) addRaw(key string, values map[string]any) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.addLocked(key, values)
}

// holdReads keeps XREAD from returning anything until releaseReads.
func (v *fakeValkey) holdReads() { v.mu.Lock(); v.held = make(chan struct{}); v.mu.Unlock() }

func (v *fakeValkey) releaseReads() {
	v.mu.Lock()
	defer v.mu.Unlock()
	close(v.held)
	v.held = nil
}

func (v *fakeValkey) failXAdd(errs ...error)     { v.mu.Lock(); v.xaddErrs = errs; v.mu.Unlock() }
func (v *fakeValkey) failExpireNX(errs ...error) { v.mu.Lock(); v.expireNXErrs = errs; v.mu.Unlock() }
func (v *fakeValkey) failXRange(errs ...error)   { v.mu.Lock(); v.xrangeErrs = errs; v.mu.Unlock() }
func (v *fakeValkey) failXRead(errs ...error)    { v.mu.Lock(); v.xreadErrs = errs; v.mu.Unlock() }

// raw is the stream at key as stored: the wire format, before any parsing.
func (v *fakeValkey) raw(key string) []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []map[string]any
	for _, message := range v.streams[key] {
		out = append(out, message.Values)
	}
	return out
}

func (v *fakeValkey) ttl(key string) (time.Duration, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ttl, ok := v.ttls[key]
	return ttl, ok
}

// entries parses the stream at key, without ids, so tests compare content.
func (v *fakeValkey) entries(t *testing.T, key string) []logsink.Entry {
	t.Helper()
	entries, err := v.parse(key)
	require.NoError(t, err)
	return entries
}

// parse is entries for a goroutine other than the test's, where a failed
// require cannot stop the test.
func (v *fakeValkey) parse(key string) ([]logsink.Entry, error) {
	v.mu.Lock()
	messages := append([]redis.XMessage(nil), v.streams[key]...)
	v.mu.Unlock()
	out := make([]logsink.Entry, 0, len(messages))
	for _, message := range messages {
		entry, err := logsink.ParseEntry(message)
		if err != nil {
			return nil, err
		}
		entry.ID = ""
		out = append(out, entry)
	}
	return out, nil
}

// published is the log content the stream's pieces carry, in stream order.
func (v *fakeValkey) published(t *testing.T, key string) string {
	t.Helper()
	return string(concatPieces(v.entries(t, key)))
}

func concatPieces(entries []logsink.Entry) []byte {
	var buf bytes.Buffer
	for _, entry := range entries {
		buf.Write(entry.Data)
	}
	return buf.Bytes()
}

func piece(offset int64, data string) logsink.Entry {
	return logsink.Entry{Kind: logsink.KindPiece, Offset: offset, Data: []byte(data)}
}
