//go:build !js || !wasm

package rpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestBugfixIssue9SSEFinalEventAtEOF covers #9 item 3: a final data event that
// is not followed by a blank line must still be delivered when the stream ends.
func TestBugfixIssue9SSEFinalEventAtEOF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"n\":1}\n\n")
		fmt.Fprint(w, "data: {\"n\":2}\n")
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(WithBaseURL(context.Background(), srv.URL))
	t.Cleanup(cancel)
	msgs := make(chan string, 4)
	m := &procMeta{name: "bugfix.sse", kind: KindStream, codec: defaultCodec}
	subscribeTransport(ctx, m, []byte("null"), nil, func(raw []byte) { msgs <- string(raw) }, func(err error) {
		t.Errorf("unexpected stream error: %v", err)
	})

	want := []string{`{"n":1}`, `{"n":2}`}
	for i, w := range want {
		select {
		case got := <-msgs:
			if got != w {
				t.Fatalf("message %d got %q, want %q", i, got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("message %d (%q) never delivered", i, w)
		}
	}
}
