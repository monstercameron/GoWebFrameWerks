package rpc

import (
	"context"
	"errors"
	"testing"
)

// TestStreamFeedOutcomes drives SubscribeWith through a TransportFunc and
// checks the one terminal result and the callbacks before it.
func TestStreamFeedOutcomes(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name     string
		drive    func(f *StreamFeed)
		want     StreamOutcome
		wantMsgs []int
		wantErrs int
	}{
		{"completed", func(f *StreamFeed) { f.Message([]byte("1")); f.Message([]byte("2")); f.End() }, StreamCompleted, []int{1, 2}, 0},
		{"error event then end", func(f *StreamFeed) { f.Message([]byte("1")); f.Error(boom); f.End() }, StreamFailed, []int{1}, 1},
		{"failed", func(f *StreamFeed) { f.Fail(boom) }, StreamFailed, nil, 1},
		{"truncated", func(f *StreamFeed) { f.Message([]byte("1")); f.Truncate(nil) }, StreamTruncated, []int{1}, 1},
		{"canceled", func(f *StreamFeed) { f.Message([]byte("1")); f.Cancel() }, StreamCanceled, []int{1}, 0},
		{"deadline", func(f *StreamFeed) { f.DeadlineExceeded() }, StreamDeadlineExceeded, nil, 0},
		{"late message dropped", func(f *StreamFeed) { f.End(); f.Message([]byte("9")); f.Error(boom) }, StreamCompleted, nil, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			def := Stream[string, int](NewRegistry(), "feed.outcomes")
			ctx := WithTransport(context.Background(), func(_ context.Context, name string, kind ProcedureKind, _ Codec, in any, out any) error {
				if name != "feed.outcomes" || kind != KindStream || in != "x" {
					t.Errorf("transport got (%q, %v, %v), want (feed.outcomes, stream, x)", name, kind, in)
				}
				tc.drive(out.(*StreamFeed))
				return nil
			})
			var (
				msgs    []int
				errs    []error
				results []StreamResult
			)
			def.SubscribeWith(ctx, "x", func(n int) { msgs = append(msgs, n) }, func(err error) { errs = append(errs, err) },
				OnDone(func(r StreamResult) { results = append(results, r) }))
			if len(results) != 1 {
				t.Fatalf("results got %d, want 1", len(results))
			}
			if results[0].Outcome != tc.want {
				t.Fatalf("outcome got %v, want %v", results[0].Outcome, tc.want)
			}
			if len(msgs) != len(tc.wantMsgs) {
				t.Fatalf("messages got %v, want %v", msgs, tc.wantMsgs)
			}
			for i := range msgs {
				if msgs[i] != tc.wantMsgs[i] {
					t.Fatalf("messages got %v, want %v", msgs, tc.wantMsgs)
				}
			}
			if len(errs) != tc.wantErrs {
				t.Fatalf("errors got %d (%v), want %d", len(errs), errs, tc.wantErrs)
			}
		})
	}
}

// TestStreamFeedTransportError checks that a transport error fails the stream.
func TestStreamFeedTransportError(t *testing.T) {
	def := Stream[string, int](NewRegistry(), "feed.err")
	want := errors.New("no mock")
	ctx := WithTransport(context.Background(), func(context.Context, string, ProcedureKind, Codec, any, any) error { return want })
	var got []StreamResult
	def.SubscribeWith(ctx, "x", nil, nil, OnDone(func(r StreamResult) { got = append(got, r) }))
	if len(got) != 1 || got[0].Outcome != StreamFailed || !errors.Is(got[0].Err, want) {
		t.Fatalf("got %+v, want one StreamFailed wrapping %v", got, want)
	}
}
