package mcpserver

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// readSSEIDs streams "id:" values from an SSE body into the returned channel.
// The goroutine ends when the body is closed.
func readSSEIDs(body io.Reader) (<-chan string, <-chan string) {
	ids := make(chan string, 64)
	pings := make(chan string, 64)
	go func() {
		defer close(ids)
		scanner := bufio.NewScanner(body)
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				ids <- strings.TrimPrefix(line, "id: ")
			case line == ": ping":
				pings <- line
			}
		}
	}()
	return ids, pings
}

func TestSSEBrokerResumeFromLastEventID(t *testing.T) {
	tests := []struct {
		name       string
		lastEvent  string
		wantReplay []string
	}{
		{name: "no header streams live only", lastEvent: "", wantReplay: nil},
		{name: "resume after id 1 replays 2 and 3", lastEvent: "1", wantReplay: []string{"2", "3"}},
		{name: "resume after newest id replays nothing", lastEvent: "3", wantReplay: nil},
		{name: "malformed header is ignored", lastEvent: "abc", wantReplay: nil},
		{name: "future id replays nothing", lastEvent: "99", wantReplay: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			broker := NewSSEBroker()
			broker.heartbeatInterval = time.Hour
			for i := range 3 {
				broker.Broadcast("notifications/progress", map[string]any{"progress": i})
			}

			srv := httptest.NewServer(broker)
			t.Cleanup(srv.Close)

			reqCtx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatalf("NewRequestWithContext: %v", err)
			}
			if tc.lastEvent != "" {
				req.Header.Set("Last-Event-ID", tc.lastEvent)
			}
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatalf("GET SSE stream: %v", err)
			}
			t.Cleanup(func() { _ = resp.Body.Close() })

			ids, pings := readSSEIDs(resp.Body)
			select {
			case <-pings:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for initial ping")
			}

			// The ping is written after subscription, so a live broadcast now
			// must reach this client as the frame after the replayed ones.
			broker.Broadcast("notifications/progress", map[string]any{"progress": 3})

			want := append(append([]string{}, tc.wantReplay...), "4")
			for i, wantID := range want {
				select {
				case got, ok := <-ids:
					if !ok {
						t.Fatalf("stream closed at frame %d, want id %s", i, wantID)
					}
					if got != wantID {
						t.Fatalf("frame %d: got id %s, want %s", i, got, wantID)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("timed out waiting for frame %d with id %s", i, wantID)
				}
			}
		})
	}
}

func TestSSEBrokerReplayBufferIsBounded(t *testing.T) {
	broker := NewSSEBroker()
	const extra = 5
	total := defaultSSEReplayDepth + extra
	for i := range total {
		broker.Broadcast("notifications/progress", map[string]any{"progress": i})
	}

	broker.mu.RLock()
	defer broker.mu.RUnlock()
	if got := len(broker.replay); got != defaultSSEReplayDepth {
		t.Fatalf("got %d buffered frames, want %d", got, defaultSSEReplayDepth)
	}
	wantOldest := uint64(extra + 1)
	if got := broker.replay[0].id; got != wantOldest {
		t.Fatalf("got oldest buffered id %d, want %d", got, wantOldest)
	}
	if got := broker.replay[len(broker.replay)-1].id; got != uint64(total) {
		t.Fatalf("got newest buffered id %d, want %d", got, total)
	}
}
