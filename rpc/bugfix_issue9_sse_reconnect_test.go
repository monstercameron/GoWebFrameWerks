//go:build !js || !wasm

package rpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestBugfixIssue9SSEReconnectWithLastEventID covers #9: a stream that drops
// before its end event is reopened after the retry: delay, with the last id:
// sent back as Last-Event-ID, as EventSource does.
func TestBugfixIssue9SSEReconnectWithLastEventID(t *testing.T) {
	var requests atomic.Int32
	lastIDs := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		lastIDs <- r.Header.Get("Last-Event-ID")
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			fmt.Fprint(w, "id: 7\nretry: 10\ndata: {\"n\":1}\n\n")
			return
		}
		fmt.Fprint(w, "id: 8\ndata: {\"n\":2}\n\nevent: end\ndata: {}\n\n")
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(WithBaseURL(context.Background(), srv.URL))
	t.Cleanup(cancel)
	msgs := make(chan string, 4)
	m := &procMeta{name: "bugfix.sse.reconnect", kind: KindStream, codec: defaultCodec}
	subscribeTransport(ctx, m, []byte("null"), nil, func(raw []byte) { msgs <- string(raw) }, func(err error) {
		t.Errorf("unexpected stream error: %v", err)
	})

	wantIDs := []string{"", "7"}
	for i, want := range wantIDs {
		select {
		case got := <-lastIDs:
			if got != want {
				t.Fatalf("request %d Last-Event-ID = %q, want %q", i+1, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("request %d never arrived", i+1)
		}
	}
	for i, want := range []string{`{"n":1}`, `{"n":2}`} {
		select {
		case got := <-msgs:
			if got != want {
				t.Fatalf("message %d = %q, want %q", i, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("message %d (%q) never delivered", i, want)
		}
	}

	// The end event finishes the subscription: no further request follows it.
	select {
	case <-lastIDs:
		t.Fatal("subscription reconnected after its end event")
	case <-time.After(200 * time.Millisecond):
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
}

// TestParseSSERetry covers #9: retry: honours only an all-digit millisecond value.
func TestParseSSERetry(t *testing.T) {
	tests := []struct {
		in    string
		want  time.Duration
		valid bool
	}{
		{"10", 10 * time.Millisecond, true},
		{"0", 0, true},
		{"", 0, false},
		{"-1", 0, false},
		{"1x", 0, false},
		{" 5", 0, false},
		{"99999999999999999999", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := parseSSERetry(tc.in)
			if ok != tc.valid || got != tc.want {
				t.Fatalf("parseSSERetry(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.valid)
			}
		})
	}
}
