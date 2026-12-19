//go:build !js || !wasm

package pwa

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func TestBugfixDecodeQueueAndReadLenStrBounds(t *testing.T) {
	t.Run("readLenStr_overflow_and_bounds", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
			pos  int
		}{
			{name: "max_int64", raw: strconv.FormatInt(math.MaxInt64, 10) + ":a", pos: 0},
			{name: "max_int64_minus_1", raw: strconv.FormatInt(math.MaxInt64-1, 10) + ":a", pos: 0},
			{name: "max_int32", raw: strconv.FormatInt(math.MaxInt32, 10) + ":a", pos: 0},
			{name: "negative_pos", raw: "1:a", pos: -1},
			{name: "empty_len", raw: ":a", pos: 0},
			{name: "negative_len", raw: "-5:a", pos: 0},
			{name: "truncated", raw: "10:abc", pos: 0},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if val, _, ok := readLenStr(tc.raw, tc.pos); ok {
					t.Errorf("readLenStr(%q, %d): got (%q, true), want ok=false", tc.raw, tc.pos, val)
				}
			})
		}
	})

	t.Run("decodeQueue_rejects_unbounded_count_and_overflow_len", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{name: "huge_count_no_body", raw: "9999999999999:"},
			{name: "max_int64_count", raw: strconv.FormatInt(math.MaxInt64, 10) + ":"},
			{name: "count_exceeds_remaining_bytes", raw: "100:0:0:1:00:"},
			{name: "empty_count", raw: ":0:0:1:00:"},
			{name: "id_len_max_int64", raw: "1:" + strconv.FormatInt(math.MaxInt64, 10) + ":a"},
			{name: "key_len_max_int64", raw: "1:1:a" + strconv.FormatInt(math.MaxInt64, 10) + ":b"},
			{name: "attempts_len_max_int64", raw: "1:1:a1:b" + strconv.FormatInt(math.MaxInt64, 10) + ":0"},
			{name: "payload_len_max_int64", raw: "1:1:a1:b1:0" + strconv.FormatInt(math.MaxInt64, 10) + ":x"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := decodeQueue(tc.raw, storage.StringCodec)
				if err == nil {
					t.Errorf("decodeQueue(%q): got (%v, nil), want error", tc.raw, got)
				}
			})
		}
	})

	t.Run("decodeQueue_valid_minimal_and_roundtrip", func(t *testing.T) {
		items, err := decodeQueue("1:0:0:1:00:", storage.StringCodec)
		if err != nil {
			t.Fatalf("decodeQueue minimal entry: got err %v, want nil", err)
		}
		if len(items) != 1 || items[0].ID != "" || items[0].IdempotencyKey != "" || items[0].Attempts != 0 || items[0].Item != "" {
			t.Fatalf("decodeQueue minimal entry: got %+v, want 1 empty item", items)
		}

		orig := []QueuedMutation[string]{
			{ID: "id-1", IdempotencyKey: "k-1", Attempts: 2, Item: "a:b:c"},
			{ID: "id-2", IdempotencyKey: "k-2", Attempts: 0, Item: "hello world"},
		}
		raw, err := encodeQueue(orig, storage.StringCodec)
		if err != nil {
			t.Fatalf("encodeQueue: got %v, want nil", err)
		}
		decoded, err := decodeQueue(raw, storage.StringCodec)
		if err != nil {
			t.Fatalf("decodeQueue: got %v, want nil", err)
		}
		if len(decoded) != len(orig) {
			t.Fatalf("len(decoded): got %d, want %d", len(decoded), len(orig))
		}
		for i := range orig {
			if decoded[i] != orig[i] {
				t.Errorf("decoded[%d]: got %+v, want %+v", i, decoded[i], orig[i])
			}
		}
	})
}

type hookStringCodec struct {
	onEncode func(v string)
}

func (c hookStringCodec) Encode(v string) (string, error) {
	if c.onEncode != nil {
		c.onEncode(v)
	}
	return v, nil
}

func (hookStringCodec) Decode(raw string) (string, error) {
	return raw, nil
}

func TestBugfixMutationQueueConcurrentInterleaving(t *testing.T) {
	t.Run("enqueue_during_inflight_send_is_not_dropped_or_duplicated", func(t *testing.T) {
		ctx, _, st, _ := testPWACtx(t)

		inSendM1 := make(chan struct{})
		releaseSendM1 := make(chan struct{})
		var mu sync.Mutex
		seen := make(map[string]int)

		q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "interleave-send",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				mu.Lock()
				seen[m.Item]++
				mu.Unlock()
				if m.Item == "m1" {
					close(inSendM1)
					<-releaseSendM1
				}
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatalf("NewMutationQueue: got %v, want nil", err)
		}
		if err := q.Enqueue(ctx, "m1"); err != nil {
			t.Fatalf("Enqueue(m1): got %v, want nil", err)
		}

		flushErr := make(chan error, 1)
		go func() {
			flushErr <- q.Flush(ctx)
		}()

		// Wait until Flush is mid-Send("m1"), then Enqueue("m2") completely.
		<-inSendM1
		if err := q.Enqueue(ctx, "m2"); err != nil {
			t.Fatalf("Enqueue(m2): got %v, want nil", err)
		}
		close(releaseSendM1)

		if err := <-flushErr; err != nil {
			t.Fatalf("Flush: got %v, want nil", err)
		}
		if err := q.Flush(ctx); err != nil {
			t.Fatalf("final Flush: got %v, want nil", err)
		}

		if got := q.PendingCount(rx.Untracked()); got != 0 {
			t.Errorf("PendingCount: got %d, want 0", got)
		}
		if raw, _ := st.RawGet(storage.AreaLocal, "fw:mq:interleave-send"); raw != "" {
			t.Errorf("stored queue: got %q, want empty", raw)
		}
		for _, want := range []string{"m1", "m2"} {
			if got := seen[want]; got != 1 {
				t.Errorf("seen[%q]: got %d, want 1", want, got)
			}
		}
	})

	t.Run("enqueue_paused_in_encode_serializes_with_flush_dequeue", func(t *testing.T) {
		ctx, _, st, _ := testPWACtx(t)

		inSendM1 := make(chan struct{})
		releaseSendM1 := make(chan struct{})
		inEncodeM2 := make(chan struct{})
		releaseEncodeM2 := make(chan struct{})
		var hookedM2 atomic.Bool

		var mu sync.Mutex
		seen := make(map[string]int)

		q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "interleave-encode-enqueue",
			Codec: hookStringCodec{
				onEncode: func(v string) {
					if v == "m2" && hookedM2.CompareAndSwap(false, true) {
						close(inEncodeM2)
						<-releaseEncodeM2
					}
				},
			},
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				mu.Lock()
				seen[m.Item]++
				mu.Unlock()
				if m.Item == "m1" {
					close(inSendM1)
					<-releaseSendM1
				}
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatalf("NewMutationQueue: got %v, want nil", err)
		}
		if err := q.Enqueue(ctx, "m1"); err != nil {
			t.Fatalf("Enqueue(m1): got %v, want nil", err)
		}

		flushDone := make(chan error, 1)
		go func() {
			flushDone <- q.Flush(ctx)
		}()
		<-inSendM1

		// Start Enqueue("m2") and hold it inside Encode (holding persistMu).
		enqueueDone := make(chan error, 1)
		go func() {
			enqueueDone <- q.Enqueue(ctx, "m2")
		}()
		<-inEncodeM2

		// Release Send("m1") so Flush races to dequeue while Enqueue("m2") is mid-commit.
		close(releaseSendM1)
		// Unblock Enqueue("m2") so both operations complete in serialized persist order.
		close(releaseEncodeM2)

		if err := <-enqueueDone; err != nil {
			t.Fatalf("Enqueue(m2): got %v, want nil", err)
		}
		if err := <-flushDone; err != nil {
			t.Fatalf("Flush: got %v, want nil", err)
		}
		if err := q.Flush(ctx); err != nil {
			t.Fatalf("final Flush: got %v, want nil", err)
		}

		if got := q.PendingCount(rx.Untracked()); got != 0 {
			t.Errorf("PendingCount: got %d, want 0", got)
		}
		if raw, _ := st.RawGet(storage.AreaLocal, "fw:mq:interleave-encode-enqueue"); raw != "" {
			t.Errorf("stored queue: got %q, want empty", raw)
		}
		if len(seen) != 2 || seen["m1"] != 1 || seen["m2"] != 1 {
			t.Errorf("seen: got %v, want map[m1:1 m2:1]", seen)
		}
	})

	t.Run("flush_dequeue_paused_in_encode_serializes_with_enqueue", func(t *testing.T) {
		ctx, _, st, _ := testPWACtx(t)

		inDequeueEncode := make(chan struct{})
		releaseDequeueEncode := make(chan struct{})
		var armDequeueHook atomic.Bool
		var firedDequeueHook atomic.Bool

		var mu sync.Mutex
		seen := make(map[string]int)

		q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "interleave-encode-dequeue",
			Codec: hookStringCodec{
				onEncode: func(v string) {
					if armDequeueHook.Load() && v == "m2" && firedDequeueHook.CompareAndSwap(false, true) {
						close(inDequeueEncode)
						<-releaseDequeueEncode
					}
				},
			},
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				mu.Lock()
				seen[m.Item]++
				mu.Unlock()
				if m.Item == "m1" {
					armDequeueHook.Store(true)
				}
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatalf("NewMutationQueue: got %v, want nil", err)
		}
		if err := q.Enqueue(ctx, "m1"); err != nil {
			t.Fatalf("Enqueue(m1): got %v, want nil", err)
		}
		if err := q.Enqueue(ctx, "m2"); err != nil {
			t.Fatalf("Enqueue(m2): got %v, want nil", err)
		}

		flushDone := make(chan error, 1)
		go func() {
			flushDone <- q.Flush(ctx)
		}()

		// Wait until Flush is inside dequeueHead's encode of remaining item "m2".
		<-inDequeueEncode

		// Concurrently enqueue "m3" while Flush is mid-dequeue.
		enqueueDone := make(chan error, 1)
		go func() {
			enqueueDone <- q.Enqueue(ctx, "m3")
		}()

		close(releaseDequeueEncode)

		if err := <-enqueueDone; err != nil {
			t.Fatalf("Enqueue(m3): got %v, want nil", err)
		}
		if err := <-flushDone; err != nil {
			t.Fatalf("Flush: got %v, want nil", err)
		}
		if err := q.Flush(ctx); err != nil {
			t.Fatalf("final Flush: got %v, want nil", err)
		}

		if got := q.PendingCount(rx.Untracked()); got != 0 {
			t.Errorf("PendingCount: got %d, want 0", got)
		}
		if raw, _ := st.RawGet(storage.AreaLocal, "fw:mq:interleave-encode-dequeue"); raw != "" {
			t.Errorf("stored queue: got %q, want empty", raw)
		}
		for _, want := range []string{"m1", "m2", "m3"} {
			if got := seen[want]; got != 1 {
				t.Errorf("seen[%q]: got %d, want 1", want, got)
			}
		}
	})
}

func TestBugfixMutationQueueConcurrentStress(t *testing.T) {
	ctx, _, st, _ := testPWACtx(t)

	const (
		producers    = 16
		perProducer  = 20
		totalItems   = producers * perProducer
		flushWorkers = 4
	)

	var mu sync.Mutex
	seen := make(map[string]int, totalItems)

	q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
		Name: "stress",
		Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
			mu.Lock()
			seen[m.Item]++
			mu.Unlock()
			return MutationSendResult{Status: 200}
		},
	})
	if err != nil {
		t.Fatalf("NewMutationQueue: got %v, want nil", err)
	}

	var stopFlush atomic.Bool
	var flushWG sync.WaitGroup
	for i := 0; i < flushWorkers; i++ {
		flushWG.Add(1)
		go func() {
			defer flushWG.Done()
			for !stopFlush.Load() {
				_ = q.Flush(ctx)
			}
		}()
	}

	var prodWG sync.WaitGroup
	for p := 0; p < producers; p++ {
		prodWG.Add(1)
		go func(pid int) {
			defer prodWG.Done()
			for j := 0; j < perProducer; j++ {
				id := "p" + strconv.Itoa(pid) + "-i" + strconv.Itoa(j)
				if err := q.Enqueue(ctx, id); err != nil {
					t.Errorf("Enqueue(%q): got %v, want nil", id, err)
				}
				if j%3 == 0 {
					_ = q.Flush(ctx)
				}
			}
		}(p)
	}

	prodWG.Wait()
	stopFlush.Store(true)
	flushWG.Wait()

	if err := q.Flush(ctx); err != nil {
		t.Fatalf("final Flush: got %v, want nil", err)
	}
	if got := q.PendingCount(rx.Untracked()); got != 0 {
		t.Errorf("PendingCount: got %d, want 0", got)
	}
	if raw, _ := st.RawGet(storage.AreaLocal, "fw:mq:stress"); raw != "" {
		t.Errorf("stored queue after drain: got %q, want empty", raw)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != totalItems {
		t.Fatalf("distinct items sent: got %d, want %d", len(seen), totalItems)
	}
	for p := 0; p < producers; p++ {
		for j := 0; j < perProducer; j++ {
			id := "p" + strconv.Itoa(p) + "-i" + strconv.Itoa(j)
			if got := seen[id]; got != 1 {
				t.Errorf("seen[%q]: got %d, want 1", id, got)
			}
		}
	}
}

func TestBugfixDefaultJitterOverflow(t *testing.T) {
	cases := []struct {
		name string
		d    time.Duration
	}{
		{name: "zero", d: 0},
		{name: "negative", d: -time.Second},
		{name: "normal", d: time.Second},
		{name: "half_max_int64", d: math.MaxInt64 / 2},
		{name: "near_overflow_boundary", d: math.MaxInt64/120 + 100},
		{name: "max_int64", d: math.MaxInt64},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i < 64; i++ {
				got := defaultJitter(tc.d)
				if tc.d <= 0 {
					if got != 0 {
						t.Fatalf("defaultJitter(%v): got %v, want 0", tc.d, got)
					}
					continue
				}
				if got <= 0 {
					t.Fatalf("defaultJitter(%v): got non-positive %v, want > 0", tc.d, got)
				}
			}
		})
	}
}

func TestBugfixRegisterSWURLValidation(t *testing.T) {
	ctx, _, _, _ := testPWACtx(t)

	cases := []struct {
		name    string
		url     string
		wantErr error
	}{
		{name: "valid_relative", url: "/sw.js", wantErr: nil},
		{name: "valid_https", url: "https://example.com/sw.js", wantErr: nil},
		{name: "valid_relative_colon_path", url: "/a/b:c.js", wantErr: nil},
		{name: "valid_relative_space_path", url: "my folder/sw.js", wantErr: nil},
		{name: "valid_long_scheme_no_panic", url: "customlongscheme12345://example.com/sw.js", wantErr: nil},
		{name: "empty", url: "", wantErr: ErrInvalidURL},
		{name: "whitespace_only", url: "   \t\r\n", wantErr: ErrInvalidURL},
		{name: "empty_scheme", url: ":sw.js", wantErr: ErrInvalidURL},
		{name: "javascript", url: "javascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "leading_space_javascript", url: " javascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "leading_tab_javascript", url: "\tjavascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_tab_javascript", url: "java\tscript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_lf_javascript", url: "java\nscript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_cr_vbscript", url: "vb\rscript:msgbox(1)", wantErr: ErrInvalidURL},
		{name: "leading_c0_data", url: "\x01data:text/javascript,1", wantErr: ErrInvalidURL},
		{name: "embedded_nul_scheme", url: "java\x00script:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_space_scheme", url: "java script:alert(1)", wantErr: ErrInvalidURL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Register(ctx, tc.url)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Register(%q): got %v, want %v", tc.url, err, tc.wantErr)
			}
		})
	}
}
