//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// issue230Server serves reg over HTTP/1.1 or HTTP/2.
func issue230Server(t *testing.T, reg *Registry, http2 bool, writeTimeout time.Duration) *httptest.Server {
	t.Helper()
	// The pings stay out of the way, so that only the deadline can end a stream.
	srv := httptest.NewUnstartedServer(reg.HTTPHandler(WithStreamWriteTimeout(writeTimeout), WithPingInterval(time.Hour)))
	if http2 {
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv
}

func issue230Open(t *testing.T, srv *httptest.Server, name string) *http.Response {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/_fw/rpc/"+name, strings.NewReader(`"go"`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if want := map[bool]int{false: 1, true: 2}[srv.EnableHTTP2]; resp.ProtoMajor != want {
		t.Fatalf("protocol: got HTTP/%d, want HTTP/%d", resp.ProtoMajor, want)
	}
	return resp
}

// TestQuietStreamOutlivesWriteTimeout covers #230: a stream that has nothing to
// send for longer than the write timeout goes on, before the first value and
// between two values.
func TestQuietStreamOutlivesWriteTimeout(t *testing.T) {
	const writeTimeout = 250 * time.Millisecond
	for _, tc := range []struct {
		name  string
		http2 bool
	}{{"HTTP/1.1", false}, {"HTTP/2", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := NewRegistry()
			HandleStream(reg, Stream[string, string](reg, "quiet"), func(ctx context.Context, _ string, w *StreamWriter[string]) error {
				for _, v := range []string{"first", "second"} {
					select {
					case <-time.After(3 * writeTimeout):
					case <-ctx.Done():
						return ctx.Err()
					}
					if err := w.Send(v); err != nil {
						return err
					}
				}
				return nil
			})
			body, err := io.ReadAll(issue230Open(t, issue230Server(t, reg, tc.http2, writeTimeout), "quiet").Body)
			if err != nil {
				t.Fatalf("stream was cut off: %v (got %q)", err, body)
			}
			for _, want := range []string{`"first"`, `"second"`, "event: end"} {
				if !strings.Contains(string(body), want) {
					t.Errorf("body = %q, want it to contain %s", body, want)
				}
			}
		})
	}
}

// TestStalledStreamStillTimesOut sends one frame that does not fit into the
// buffers of a client that never reads. The handler sends nothing else, so only
// the write deadline can end the stream.
func TestStalledStreamStillTimesOut(t *testing.T) {
	for _, tc := range []struct {
		name  string
		http2 bool
	}{{"HTTP/1.1", false}, {"HTTP/2", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := NewRegistry()
			ended := make(chan error, 1)
			HandleStream(reg, Stream[string, string](reg, "stalled"), func(_ context.Context, _ string, w *StreamWriter[string]) error {
				if err := w.Send(strings.Repeat("A", 32<<20)); err != nil {
					ended <- err
					return err
				}
				// Not ctx: net/http cancels it before the session learns why.
				<-w.session.abortCh
				ended <- w.session.closeErr()
				return nil
			})
			issue230Open(t, issue230Server(t, reg, tc.http2, 250*time.Millisecond), "stalled")
			select {
			case err := <-ended:
				if !errors.Is(err, ErrStreamWriteTimeout) {
					t.Fatalf("stream ended with %v, want ErrStreamWriteTimeout", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("a stalled client held the stream open")
			}
		})
	}
}

// TestStreamDeadlineCoversOnlyWrites checks the deadline itself: none while the
// stream is open and idle, and one again for the end of the response.
func TestStreamDeadlineCoversOnlyWrites(t *testing.T) {
	reg := NewRegistry()
	w := newStalledResponseWriter(100)
	deadline := func() time.Time {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.writeDeadline
	}
	var idle time.Time
	HandleStream(reg, Stream[string, string](reg, "idle"), func(context.Context, string, *StreamWriter[string]) error {
		idle = deadline()
		return nil
	})
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/idle", strings.NewReader(`"go"`))
	req.Header.Set("Content-Type", "application/json")
	reg.HTTPHandler(WithPingInterval(time.Hour)).ServeHTTP(w, req)
	if !idle.IsZero() {
		t.Errorf("deadline of an open, idle stream: got %v, want none", idle)
	}
	if deadline().IsZero() {
		t.Error("deadline after the stream ended: got none, want one for the end of the response")
	}
}
