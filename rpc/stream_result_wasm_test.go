//go:build js && wasm

package rpc

import (
	"context"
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

func installFakeFetch(t *testing.T, status int, steps []string) {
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
	cancel := js.FuncOf(func(js.Value, []js.Value) any { return nil })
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
}

func TestStreamResultWasm(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		steps    []string
		want     StreamOutcome
		wantMsgs int
	}{
		{"clean end across split frames", 200, []string{"data: 1\n", "\nevent: en", "d\ndata: {}\n\n"}, StreamCompleted, 1},
		{"error event then end", 200, []string{"data: 1\n\nevent: error\ndata: {\"message\":\"boom\"}\n\nevent: end\ndata: {}\n\n"}, StreamFailed, 1},
		{"failed status", 500, nil, StreamFailed, 0},
		{"eof before end", 200, []string{"data: 1\n\n", stepEOF}, StreamTruncated, 1},
		{"read failure", 200, []string{"data: 1\n\n", stepFail}, StreamTruncated, 1},
		{"error event then eof", 200, []string{"event: error\ndata: {\"message\":\"boom\"}\n\n", stepEOF}, StreamFailed, 0},
	}
	for _, tc := range tests {
		for _, single := range []bool{false, true} {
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
