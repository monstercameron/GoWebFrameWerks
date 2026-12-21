//go:build !js || !wasm

package rpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// waitNoStreamGoroutine fails the test while a stream reader goroutine is
// still alive; it polls on a ticker instead of sleeping.
func waitNoStreamGoroutine(t *testing.T) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		if !strings.Contains(string(buf), "rpc.streamSSEAttempt") && !strings.Contains(string(buf), "rpc.subscribeTransport.func") {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("stream reader goroutine leaked:\n%s", buf)
		case <-tick.C:
		}
	}
}

// TestCancelWhileSending cancels subscriptions whose server is mid-send, from
// the caller and from inside a callback, and checks the single terminal
// result, that no callback follows it, that the server saw the connection
// close and that the reader goroutine is gone.
func TestCancelWhileSending(t *testing.T) {
	tests := []struct {
		name         string
		fromCallback bool
	}{
		{"caller cancels while the server sends", false},
		{"callback cancels while the server sends", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			closed := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(closed)
				w.Header().Set("Content-Type", "text/event-stream")
				fl := w.(http.Flusher)
				// The server never stops sending until the client goes away.
				for i := 1; r.Context().Err() == nil; i++ {
					if _, err := fmt.Fprintf(w, "data: %d\n\n", i); err != nil {
						return
					}
					fl.Flush()
				}
			}))
			t.Cleanup(srv.Close)

			var (
				mu     sync.Mutex
				log    []string
				cancel func()
				// ready closes after SubscribeWith returns and cancel is assigned,
				// so the callback on the stream goroutine reads cancel after that write.
				ready   = make(chan struct{})
				started = make(chan struct{})
				once    sync.Once
				results = make(chan StreamResult, 4)
			)
			def := Stream[string, int](NewRegistry(), "cancel.sending")
			ctx := WithBaseURL(context.Background(), srv.URL)
			cancel = def.SubscribeWith(ctx, "x",
				func(n int) {
					mu.Lock()
					log = append(log, "msg")
					mu.Unlock()
					if n == 3 {
						once.Do(func() {
							if tc.fromCallback {
								<-ready
								cancel()
							}
							close(started)
						})
					}
				},
				func(error) {
					mu.Lock()
					log = append(log, "err")
					mu.Unlock()
				},
				OnDone(func(r StreamResult) {
					mu.Lock()
					log = append(log, "done")
					mu.Unlock()
					results <- r
				}))
			close(ready)
			t.Cleanup(cancel)
			<-started
			if !tc.fromCallback {
				cancel()
			}
			select {
			case r := <-results:
				if r.Outcome != StreamCanceled {
					t.Fatalf("outcome got %v, want canceled", r.Outcome)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no terminal result")
			}
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("server connection was not closed")
			}
			waitNoStreamGoroutine(t)
			assertNoSecondResult(t, results)
			mu.Lock()
			defer mu.Unlock()
			if len(log) == 0 || log[len(log)-1] != "done" {
				t.Fatalf("callback ran after the terminal result: %v", log)
			}
			for _, e := range log[:len(log)-1] {
				if e != "msg" {
					t.Fatalf("unexpected callback before done: %v", log)
				}
			}
		})
	}
}
