//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func newGuardSession(t *testing.T, ctx context.Context, buffer int, g *streamGuard) (*sseStreamSession, context.CancelFunc) {
	t.Helper()
	sctx, cancel := context.WithCancel(ctx)
	s := newSSEStreamSession(sctx, cancel, buffer, time.Second)
	s.guard = g
	return s, cancel
}

func newTestGuard(fn StreamDeliveryFunc, bound time.Duration) *streamGuard {
	return streamGuardConfig{deliver: fn, bound: bound}.delivery(&Call{Name: "t", Headers: http.Header{}})
}

func TestStreamAdmission(t *testing.T) {
	tests := []struct {
		name       string
		admit      StreamAdmitFunc
		wantStatus int
		wantBody   string
		wantRan    bool
	}{
		{"admitted", func(context.Context, *Call) error { return nil }, http.StatusOK, "event: end", true},
		{"no hook", nil, http.StatusOK, "event: end", true},
		{"status error", func(context.Context, *Call) error {
			return &StatusError{Status: http.StatusTooManyRequests, Code: "busy", Message: "slow down"}
		}, http.StatusTooManyRequests, `"code":"busy"`, false},
		{"status error out of range", func(context.Context, *Call) error {
			return &StatusError{Status: 200, Code: "nope", Message: "no"}
		}, http.StatusForbidden, `"code":"nope"`, false},
		{"plain error", func(context.Context, *Call) error { return errors.New("secret detail") }, http.StatusInternalServerError, `"code":"internal_error"`, false},
		{"panic", func(context.Context, *Call) error { panic("boom") }, http.StatusInternalServerError, `"code":"internal_error"`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			st := Stream[string, string](reg, "sse.admit")
			var ran, mwRan atomic.Bool
			WithMiddleware(reg, func(next HandlerFunc) HandlerFunc {
				return func(ctx context.Context, c *Call, in any) (any, error) {
					mwRan.Store(true)
					return next(ctx, c, in)
				}
			})
			HandleStream(reg, st, func(_ context.Context, _ string, w *StreamWriter[string]) error {
				ran.Store(true)
				return w.Send("hello")
			})
			var opts []HTTPHandlerOption
			if tc.admit != nil {
				opts = append(opts, WithStreamAdmission(tc.admit))
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/sse.admit", strings.NewReader(`"go"`))
			req.Header.Set("Content-Type", "application/json")
			reg.HTTPHandler(opts...).ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("body = %q, want it to contain %q", rec.Body.String(), tc.wantBody)
			}
			if tc.wantStatus != http.StatusOK {
				if ct := rec.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/event-stream") {
					t.Fatalf("rejected response has Content-Type %q", ct)
				}
				if strings.Contains(rec.Body.String(), "event:") {
					t.Fatalf("rejected response carries an event body: %q", rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "secret detail") {
					t.Fatalf("rejected response leaks error detail: %q", rec.Body.String())
				}
			}
			if ran.Load() != tc.wantRan || mwRan.Load() != tc.wantRan {
				t.Fatalf("handler ran = %v, middleware ran = %v, want both %v", ran.Load(), mwRan.Load(), tc.wantRan)
			}
		})
	}
}

func TestStreamAdmissionLeavesQueriesAlone(t *testing.T) {
	reg := NewRegistry()
	q := Query[string, string](reg, "q.plain")
	Handle(reg, q, func(_ context.Context, in string) (string, error) { return in, nil })
	var called atomic.Bool
	h := reg.HTTPHandler(WithStreamAdmission(func(context.Context, *Call) error {
		called.Store(true)
		return errors.New("no")
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/q.plain", strings.NewReader(`"x"`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || called.Load() {
		t.Fatalf("query status = %d, admission called = %v, want 200 and false", rec.Code, called.Load())
	}
}

// TestStreamDeliveryCheckDeniesOneSession shows the rotation pattern: the
// application revokes one session in its own store and the check denies only
// that session's stream while a parallel stream continues.
func TestStreamDeliveryCheckDeniesOneSession(t *testing.T) {
	reg := NewRegistry()
	st := Stream[string, string](reg, "sse.sess")
	var revoked sync.Map
	proceed := make(chan struct{})
	HandleStream(reg, st, func(_ context.Context, in string, w *StreamWriter[string]) error {
		<-proceed
		if err := w.Send("first-" + in); err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			if err := w.Send("later-" + in); err != nil {
				return err
			}
		}
		return nil
	})
	srv := httptest.NewServer(reg.HTTPHandler(
		WithPingInterval(time.Hour),
		WithStreamDeliveryCheck(func(_ context.Context, c *Call) error {
			if _, gone := revoked.Load(c.Headers.Get("X-Session")); gone {
				return errors.New("session rotated")
			}
			return nil
		}, time.Second),
	))
	t.Cleanup(srv.Close)

	type result struct {
		body string
		err  error
	}
	open := func(session string) (*http.Response, chan result) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/sse.sess", strings.NewReader(`"`+session+`"`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Session", session)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("open %s: %v", session, err)
		}
		out := make(chan result, 1)
		go func() {
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			out <- result{string(b), err}
		}()
		return resp, out
	}
	_, a := open("a")
	_, b := open("b")
	// Both streams are open; rotate session a, then let the handlers continue.
	revoked.Store("a", true)
	close(proceed)

	ra, rb := <-a, <-b
	if ra.err != nil || rb.err != nil {
		t.Fatalf("read errors: %v, %v", ra.err, rb.err)
	}
	if !strings.Contains(ra.body, `"code":"stream_denied"`) || strings.Contains(ra.body, "later-a") || strings.Contains(ra.body, "first-a") {
		t.Fatalf("revoked stream body = %q, want a terminal denial and no protected output", ra.body)
	}
	if !strings.Contains(rb.body, "later-b") || !strings.Contains(rb.body, "event: end") || strings.Contains(rb.body, "stream_denied") {
		t.Fatalf("parallel stream body = %q, want full output and end", rb.body)
	}
}

func TestStreamDeliveryRevokesFullQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const buffer = 3
		release := make(chan struct{})
		entered := make(chan struct{}, 1)
		g := newTestGuard(func(ctx context.Context, _ *Call) error {
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return errors.New("revoked")
			case <-ctx.Done():
				return ctx.Err()
			}
		}, time.Minute)
		s, cancel := newGuardSession(t, context.Background(), buffer, g)
		defer cancel()
		rec := httptest.NewRecorder()
		go s.writerLoop(rec, nil)

		if err := s.enqueue([]byte("data: secret-0\n\n")); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		<-entered // frame 0 is held by the check; the queue is now empty.
		for i := 0; i < buffer; i++ {
			if err := s.enqueue([]byte("data: secret-queued\n\n")); err != nil {
				t.Fatalf("enqueue %d: %v", i, err)
			}
		}
		if got := len(s.queue); got != buffer {
			t.Fatalf("queued frames = %d, want a full queue of %d", got, buffer)
		}
		blocked := make(chan error, 1)
		go func() { blocked <- s.enqueue([]byte("data: secret-blocked\n\n")) }()
		// Revoke only once the producer is parked on the full queue; revoking
		// earlier lets it enqueue into the space the denial drain frees.
		synctest.Wait()

		close(release)
		<-s.doneCh
		if err := <-blocked; err == nil {
			t.Fatalf("blocked producer got nil error after revocation")
		}
		if got := len(s.queue); got != 0 {
			t.Fatalf("queued frames after revocation = %d, want 0 (credits released)", got)
		}
		body := rec.Body.String()
		if strings.Contains(body, "secret") || !strings.Contains(body, `"code":"stream_denied"`) {
			t.Fatalf("body = %q, want only the terminal denial", body)
		}
		if !errors.Is(s.closeErr(), ErrStreamDenied) {
			t.Fatalf("closeErr = %v, want ErrStreamDenied", s.closeErr())
		}
		if err := s.enqueue([]byte("data: late\n\n")); err == nil {
			t.Fatalf("enqueue after revocation succeeded")
		}
	})
}

func TestStreamDeliveryDeadline(t *testing.T) {
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	tests := []struct {
		name  string
		check StreamDeliveryFunc
	}{
		{"cooperative check", func(ctx context.Context, _ *Call) error { <-ctx.Done(); return nil }},
		{"check ignoring its context", func(context.Context, *Call) error {
			<-stuck
			return nil
		}},
		{"check panics", func(context.Context, *Call) error { panic("boom") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, cancel := newGuardSession(t, context.Background(), 4, newTestGuard(tc.check, 20*time.Millisecond))
			defer cancel()
			rec := httptest.NewRecorder()
			go s.writerLoop(rec, nil)
			if err := s.enqueue([]byte("data: protected\n\n")); err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			select {
			case <-s.doneCh:
			case <-time.After(5 * time.Second):
				t.Fatalf("stream did not end within the bound")
			}
			if body := rec.Body.String(); strings.Contains(body, "protected") || !strings.Contains(body, "stream_denied") {
				t.Fatalf("body = %q, want a denial and no protected output", body)
			}
		})
	}
}

func TestStreamDeliveryStalledReader(t *testing.T) {
	tests := []struct {
		name    string
		allow   bool
		wantErr error
	}{
		{"allowed frame stalls on write", true, ErrStreamWriteTimeout},
		{"denied while reader stalled", false, ErrStreamDenied},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := newTestGuard(func(context.Context, *Call) error {
				if tc.allow {
					return nil
				}
				return errors.New("revoked")
			}, time.Second)
			s, cancel := newGuardSession(t, context.Background(), 2, g)
			s.writeTimeout = 40 * time.Millisecond
			defer cancel()
			w := newStalledResponseWriter(0)
			defer close(w.unblockCh)
			go s.writerLoop(w, nil)
			if err := s.enqueue([]byte("data: x\n\n")); err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			select {
			case <-s.doneCh:
			case <-time.After(5 * time.Second):
				t.Fatalf("stream hung on a stalled reader")
			}
			if tc.allow && !errors.Is(s.closeErr(), tc.wantErr) {
				t.Fatalf("closeErr = %v, want %v", s.closeErr(), tc.wantErr)
			}
			if !tc.allow && s.closeErr() == nil {
				t.Fatalf("closeErr = nil, want a failure")
			}
			if !s.closed.Load() {
				t.Fatalf("session still open after a stalled reader")
			}
		})
	}
}

func TestStreamDeliveryCancelWhilePending(t *testing.T) {
	entered := make(chan struct{})
	ctxErr := make(chan error, 1)
	g := newTestGuard(func(ctx context.Context, _ *Call) error {
		close(entered)
		<-ctx.Done()
		ctxErr <- ctx.Err()
		return nil
	}, time.Minute)
	s, cancel := newGuardSession(t, context.Background(), 2, g)
	rec := httptest.NewRecorder()
	go s.writerLoop(rec, nil)
	if err := s.enqueue([]byte("data: protected\n\n")); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	<-entered
	cancel()
	<-s.doneCh
	if err := <-ctxErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("check context error = %v, want context.Canceled", err)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("body = %q, want nothing written to a canceled client", rec.Body.String())
	}
	if len(s.queue) != 0 {
		t.Fatalf("queued frames = %d, want 0", len(s.queue))
	}
}
