//go:build js && wasm

package rpc

import (
	"context"
	"slices"
	"syscall/js"
	"testing"
	"time"
)

// installFakeFetch replaces global fetch with one that answers every request
// with status and a body that yields steps in order. A step is a chunk of SSE
// text, or one of the markers below.
const (
	stepEOF  = "\x00eof"  // reader reports done
	stepFail = "\x00fail" // reader rejects, as a dropped connection does
	stepHang = "\x00hang" // reader never settles
)

func installFakeFetch(t *testing.T, status int, steps []string) (cancels *int) {
	t.Helper()
	g := js.Global()
	old := g.Get("fetch")
	promise := g.Get("Promise")
	u8 := g.Get("Uint8Array")
	i := 0
	read := js.FuncOf(func(js.Value, []js.Value) any {
		if i >= len(steps) {
			return promise.Call("resolve", map[string]any{"done": true})
		}
		step := steps[i]
		i++
		switch step {
		case stepEOF:
			return promise.Call("resolve", map[string]any{"done": true})
		case stepFail:
			return promise.Call("reject", g.Get("Error").New("connection reset"))
		case stepHang:
			return promise.New(js.FuncOf(func(js.Value, []js.Value) any { return nil }))
		}
		arr := u8.New(len(step))
		js.CopyBytesToJS(arr, []byte(step))
		return promise.Call("resolve", map[string]any{"done": false, "value": arr})
	})
	cancelCount := new(int)
	cancel := js.FuncOf(func(js.Value, []js.Value) any { *cancelCount++; return nil })
	reader := map[string]any{"read": read, "cancel": cancel}
	getReader := js.FuncOf(func(js.Value, []js.Value) any { return reader })
	fetch := js.FuncOf(func(js.Value, []js.Value) any {
		return promise.Call("resolve", map[string]any{
			"status": status,
			"body":   map[string]any{"getReader": getReader},
			"arrayBuffer": js.FuncOf(func(js.Value, []js.Value) any {
				return promise.Call("resolve", u8.New(0).Get("buffer"))
			}),
		})
	})
	g.Set("fetch", fetch)
	t.Cleanup(func() {
		g.Set("fetch", old)
		fetch.Release()
		read.Release()
		cancel.Release()
		getReader.Release()
	})
	return cancelCount
}

func TestStreamResultWasm(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		steps      []string
		singleOnly bool
		want       StreamOutcome
		wantMsgs   int
	}{
		{"clean end across split frames", 200, []string{"data: 1\n", "\nevent: en", "d\ndata: {}\n\n"}, false, StreamCompleted, 1},
		{"error event then end", 200, []string{"data: 1\n\nevent: error\ndata: {\"message\":\"boom\"}\n\nevent: end\ndata: {}\n\n"}, false, StreamFailed, 1},
		{"failed status", 500, nil, false, StreamFailed, 0},
		{"eof before end", 200, []string{"data: 1\n\n", stepEOF}, true, StreamTruncated, 1},
		{"read failure", 200, []string{"data: 1\n\n", stepFail}, true, StreamTruncated, 1},
		{"error event then eof", 200, []string{"event: error\ndata: {\"message\":\"boom\"}\n\n", stepEOF}, true, StreamFailed, 0},
	}
	for _, tc := range tests {
		modes := []bool{false, true}
		if tc.singleOnly {
			modes = []bool{true}
		}
		for _, single := range modes {
			name := tc.name
			if single {
				name += "/single"
			}
			t.Run(name, func(t *testing.T) {
				installFakeFetch(t, tc.status, tc.steps)
				def := Stream[string, int](NewRegistry(), "wasm.result")
				msgs := 0
				done := make(chan StreamResult, 4)
				opts := []SubscribeOption{OnDone(func(r StreamResult) { done <- r })}
				if single {
					opts = append(opts, SingleAttempt())
				}
				def.SubscribeWith(context.Background(), "x", func(int) { msgs++ }, nil, opts...)
				select {
				case got := <-done:
					if got.Outcome != tc.want {
						t.Fatalf("outcome got %v (%v), want %v", got.Outcome, got.Err, tc.want)
					}
					if (got.Outcome == StreamCompleted) != (got.Err == nil) {
						t.Fatalf("err got %v for outcome %v", got.Err, got.Outcome)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("no terminal result")
				}
				if msgs != tc.wantMsgs {
					t.Fatalf("messages got %d, want %d", msgs, tc.wantMsgs)
				}
				select {
				case r := <-done:
					t.Fatalf("second terminal result %+v", r)
				case <-time.After(50 * time.Millisecond):
				}
			})
		}
	}
}

func TestStreamResultWasmCancelAndDeadline(t *testing.T) {
	tests := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		stop bool
		want StreamOutcome
	}{
		{"cancel", func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }, true, StreamCanceled},
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 50*time.Millisecond)
		}, false, StreamDeadlineExceeded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			installFakeFetch(t, 200, []string{"data: 1\n\n", stepHang})
			def := Stream[string, int](NewRegistry(), "wasm.cancel")
			ctx, cancel := tc.ctx()
			defer cancel()
			got1 := make(chan int, 1)
			done := make(chan StreamResult, 4)
			stop := def.SubscribeWith(ctx, "x", func(n int) { got1 <- n }, nil, OnDone(func(r StreamResult) { done <- r }))
			<-got1
			if tc.stop {
				stop()
			}
			select {
			case got := <-done:
				if got.Outcome != tc.want || got.Err == nil {
					t.Fatalf("result got %+v, want outcome %v with error", got, tc.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no terminal result")
			}
			select {
			case r := <-done:
				t.Fatalf("second terminal result %+v", r)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

func wasmSub(def *StreamDef[string, int], ctx context.Context, msgs *[]int, opts ...SubscribeOption) (cancel func(), done chan StreamResult) {
	done = make(chan StreamResult, 4)
	opts = append(opts, OnDone(func(r StreamResult) { done <- r }))
	return def.SubscribeWith(ctx, "x", func(n int) { *msgs = append(*msgs, n) }, nil, opts...), done
}

func wasmOneResult(t *testing.T, done chan StreamResult) StreamResult {
	t.Helper()
	var r StreamResult
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("no terminal result")
	}
	select {
	case r2 := <-done:
		t.Fatalf("second terminal result %+v", r2)
	case <-time.After(50 * time.Millisecond):
	}
	return r
}

// TestStreamWasmDuplicateIDs checks that the Wasm reader drops an event whose
// id it already delivered under ResumeFromCursor, keeps events without an id,
// and delivers every duplicate when the option is off or SingleAttempt wins.
func TestStreamWasmDuplicateIDs(t *testing.T) {
	const body = "id: 1\ndata: 1\n\nid: 2\ndata: 2\n\nid: 1\ndata: 1\n\ndata: 9\n\ndata: 9\n\nid:2\ndata: 2\n\nevent: end\ndata: {}\n\n"
	tests := []struct {
		name  string
		steps []string
		opts  []SubscribeOption
		want  []int
	}{
		{"resume drops repeated ids, keeps id-less events", []string{body}, []SubscribeOption{ResumeFromCursor()}, []int{1, 2, 9, 9}},
		{"repeat split across chunks", []string{"id: 1\ndata: 1\n\nid", ": 1\nda", "ta: 1\n\nevent: end\ndata: {}\n\n"}, []SubscribeOption{ResumeFromCursor()}, []int{1}},
		{"CRLF frames", []string{"id: 1\r\ndata: 1\r\n\r\nid: 1\r\ndata: 1\r\n\r\nevent: end\r\ndata: {}\r\n\r\n"}, []SubscribeOption{ResumeFromCursor()}, []int{1}},
		{"no option delivers every duplicate", []string{body}, nil, []int{1, 2, 1, 9, 9, 2}},
		{"single attempt wins over resume", []string{body}, []SubscribeOption{ResumeFromCursor(), SingleAttempt()}, []int{1, 2, 1, 9, 9, 2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			installFakeFetch(t, 200, tc.steps)
			def := Stream[string, int](NewRegistry(), "wasm.dup")
			var msgs []int
			_, done := wasmSub(def, context.Background(), &msgs, tc.opts...)
			if r := wasmOneResult(t, done); r.Outcome != StreamCompleted {
				t.Fatalf("outcome got %v (%v), want completed", r.Outcome, r.Err)
			}
			if !slices.Equal(msgs, tc.want) {
				t.Fatalf("messages got %v, want %v", msgs, tc.want)
			}
		})
	}
}

// TestStreamWasmCancelInCallback cancels from the callback of the first event
// of a chunk that holds three more: no later callback, one canceled result and
// a cancelled reader.
func TestStreamWasmCancelInCallback(t *testing.T) {
	cancels := installFakeFetch(t, 200, []string{"data: 1\n\ndata: 2\n\ndata: 3\n\nevent: end\ndata: {}\n\n"})
	def := Stream[string, int](NewRegistry(), "wasm.cancelcb")
	var (
		msgs   []int
		cancel func()
	)
	done := make(chan StreamResult, 4)
	cancel = def.SubscribeWith(context.Background(), "x", func(n int) {
		msgs = append(msgs, n)
		cancel()
	}, func(err error) { t.Errorf("error callback after cancel: %v", err) }, OnDone(func(r StreamResult) { done <- r }))
	r := wasmOneResult(t, done)
	if r.Outcome != StreamCanceled {
		t.Fatalf("outcome got %v, want canceled", r.Outcome)
	}
	if !slices.Equal(msgs, []int{1}) {
		t.Fatalf("messages got %v, want [1]", msgs)
	}
	deadline := time.After(5 * time.Second)
	for *cancels == 0 {
		select {
		case <-deadline:
			t.Fatal("reader was not cancelled")
		case <-time.After(5 * time.Millisecond):
		}
	}
}
