//go:build !js || !wasm

package rpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

// resumeServer serves events 1..3 with ids. The first connection drops after
// event 2. replay makes the second connection ignore Last-Event-ID and start
// again from event 1 (at-least-once delivery).
func resumeServer(t *testing.T, replay bool) (*httptest.Server, *atomic.Int32, chan string) {
	t.Helper()
	var reqs atomic.Int32
	ids := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqs.Add(1)
		last := r.Header.Get("Last-Event-ID")
		ids <- last
		w.Header().Set("Content-Type", "text/event-stream")
		from := 1
		if n > 1 && !replay {
			var cur int
			fmt.Sscanf(last, "%d", &cur)
			from = cur + 1
		}
		to := 3
		if n == 1 {
			to = 2
		}
		for i := from; i <= to; i++ {
			fmt.Fprintf(w, "id: %d\nretry: 10\ndata: %d\n\n", i, i)
		}
		if n > 1 {
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs, ids
}

func TestSubscribeResume(t *testing.T) {
	tests := []struct {
		name     string
		replay   bool
		opts     []SubscribeOption
		want     []int
		outcome  StreamOutcome
		wantReqs int32
		wantLast []string
	}{
		{"resume, server honors cursor", false, []SubscribeOption{ResumeFromCursor()}, []int{1, 2, 3}, StreamCompleted, 2, []string{"", "2"}},
		{"resume, server replays overlap", true, []SubscribeOption{ResumeFromCursor()}, []int{1, 2, 3}, StreamCompleted, 2, []string{"", "2"}},
		{"no option, server replays overlap", true, nil, []int{1, 2, 1, 2, 3}, StreamCompleted, 2, []string{"", "2"}},
		{"resume with single attempt", false, []SubscribeOption{ResumeFromCursor(), SingleAttempt()}, []int{1, 2}, StreamTruncated, 1, []string{""}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, reqs, ids := resumeServer(t, tc.replay)
			def := Stream[string, int](NewRegistry(), "resume.feed")
			ctx, cancel := context.WithCancel(WithBaseURL(context.Background(), srv.URL))
			t.Cleanup(cancel)
			_, msgs, _, done := subscribeResult(ctx, def, tc.opts...)
			res := waitResult(t, done)
			if res.Outcome != tc.outcome {
				t.Fatalf("outcome got %v, want %v", res.Outcome, tc.outcome)
			}
			var got []int
			for len(msgs) > 0 {
				got = append(got, <-msgs)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("messages got %v, want %v", got, tc.want)
			}
			if reqs.Load() != tc.wantReqs {
				t.Fatalf("requests got %d, want %d", reqs.Load(), tc.wantReqs)
			}
			var last []string
			for len(ids) > 0 {
				last = append(last, <-ids)
			}
			if !slices.Equal(last, tc.wantLast) {
				t.Fatalf("Last-Event-ID got %q, want %q", last, tc.wantLast)
			}
			assertNoSecondResult(t, done)
		})
	}
}

func TestDuplicateWindow(t *testing.T) {
	st := &streamState{resume: true}
	for i := 0; i < maxResumeIDs+10; i++ {
		if st.duplicate(fmt.Sprint(i)) {
			t.Fatalf("id %d reported duplicate on first sight", i)
		}
	}
	if !st.duplicate(fmt.Sprint(maxResumeIDs + 9)) {
		t.Fatal("recent id not reported duplicate")
	}
	if st.duplicate("0") {
		t.Fatal("evicted id still reported duplicate")
	}
	if st.duplicate("") {
		t.Fatal("empty id reported duplicate")
	}
	if len(st.seen) > maxResumeIDs {
		t.Fatalf("remembered %d ids, want at most %d", len(st.seen), maxResumeIDs)
	}
}
