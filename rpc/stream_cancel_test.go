package rpc

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// feedStream subscribes through a TransportFunc and returns the feed the
// transport was handed, so a test drives frames from its own goroutines.
func feedStream(t *testing.T, name string, onMsg func(int), onErr func(error), onDone func(StreamResult)) (feed *StreamFeed, cancel func()) {
	t.Helper()
	def := Stream[string, int](NewRegistry(), name)
	ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, out any) error {
		feed = out.(*StreamFeed)
		return nil
	})
	cancel = def.SubscribeWith(ctx, "x", onMsg, onErr, OnDone(onDone))
	t.Cleanup(cancel)
	if feed == nil {
		t.Fatal("transport was not called")
	}
	return feed, cancel
}

// TestCancelInsideCallback checks that a callback that cancels its own
// subscription sees no further callback and one canceled result, whatever the
// transport delivers afterwards.
func TestCancelInsideCallback(t *testing.T) {
	boom := context.DeadlineExceeded
	tests := []struct {
		name  string
		after func(f *StreamFeed)
	}{
		{"more messages", func(f *StreamFeed) { f.Message([]byte("2")); f.Message([]byte("3")) }},
		{"error event", func(f *StreamFeed) { f.Error(boom) }},
		{"messages then end", func(f *StreamFeed) { f.Message([]byte("2")); f.End() }},
		{"truncated", func(f *StreamFeed) { f.Truncate(nil) }},
		{"failed", func(f *StreamFeed) { f.Fail(boom) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var (
				msgs    []int
				errs    []error
				cancel  func()
				results = make(chan StreamResult, 4)
			)
			feed, c := feedStream(t, "cancel.inside",
				func(n int) {
					msgs = append(msgs, n)
					if n == 1 {
						cancel()
					}
				},
				func(err error) { errs = append(errs, err) },
				func(r StreamResult) { results <- r })
			cancel = c
			feed.Message([]byte("1"))
			tc.after(feed)
			select {
			case r := <-results:
				if r.Outcome != StreamCanceled {
					t.Fatalf("outcome got %v, want canceled", r.Outcome)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no terminal result")
			}
			if !slices.Equal(msgs, []int{1}) {
				t.Fatalf("messages got %v, want [1]", msgs)
			}
			if len(errs) != 0 {
				t.Fatalf("errors after cancel got %v, want none", errs)
			}
			select {
			case r := <-results:
				t.Fatalf("second terminal result %+v", r)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

// TestDoneWaitsForCallbackInFlight checks that the terminal result is not
// reported while a callback is still running, so it really follows the last
// callback, and that no callback starts once the subscription was canceled.
func TestDoneWaitsForCallbackInFlight(t *testing.T) {
	tests := []struct {
		name string
		call func(f *StreamFeed)
	}{
		{"message", func(f *StreamFeed) { f.Message([]byte("1")) }},
		{"error event", func(f *StreamFeed) { f.Error(context.Canceled) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var (
				mu      sync.Mutex
				calls   int
				inside  = make(chan struct{})
				release = make(chan struct{})
				results = make(chan StreamResult, 4)
				once    sync.Once
			)
			block := func() {
				mu.Lock()
				calls++
				mu.Unlock()
				once.Do(func() { close(inside) })
				<-release
			}
			feed, cancel := feedStream(t, "cancel.inflight",
				func(int) { block() }, func(error) { block() },
				func(r StreamResult) { results <- r })
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				tc.call(feed)
			}()
			<-inside
			cancel()
			select {
			case r := <-results:
				t.Fatalf("result %+v reported while a callback was running", r)
			case <-time.After(100 * time.Millisecond):
			}
			feed.Message([]byte("2"))
			feed.Error(context.Canceled)
			close(release)
			<-finished
			select {
			case r := <-results:
				if r.Outcome != StreamCanceled {
					t.Fatalf("outcome got %v, want canceled", r.Outcome)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no terminal result after the callback returned")
			}
			mu.Lock()
			defer mu.Unlock()
			if calls != 1 {
				t.Fatalf("callbacks got %d, want 1", calls)
			}
			select {
			case r := <-results:
				t.Fatalf("second terminal result %+v", r)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}
