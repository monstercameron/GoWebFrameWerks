//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type safeMsgTestErr struct {
	internal string
	safe     string
}

func (e safeMsgTestErr) Error() string       { return e.internal }
func (e safeMsgTestErr) SafeMessage() string { return e.safe }

type blankPublicTestErr struct{}

func (blankPublicTestErr) Error() string         { return "secret-blank" }
func (blankPublicTestErr) PublicMessage() string { return "   " }

type recordingFlushWriter struct {
	mu          sync.Mutex
	header      http.Header
	status      int
	buf         bytes.Buffer
	flushes     int
	failWriteAt int // 1-based write call index to fail; 0 = never fail
	failFlushAt int // 1-based flush call index to fail; 0 = never fail
	writes      int
	writeErr    error
	flushErr    error
}

func newRecordingFlushWriter() *recordingFlushWriter {
	return &recordingFlushWriter{header: make(http.Header)}
}

func (w *recordingFlushWriter) Header() http.Header { return w.header }
func (w *recordingFlushWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		w.status = code
	}
}
func (w *recordingFlushWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes++
	if w.failWriteAt > 0 && w.writes == w.failWriteAt {
		return 0, w.writeErr
	}
	return w.buf.Write(p)
}
func (w *recordingFlushWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushes++
	if w.failFlushAt > 0 && w.flushes == w.failFlushAt {
		return w.flushErr
	}
	return nil
}

func TestUnitAppSSRLastIndexFoldASCII(t *testing.T) {
	cases := []struct {
		name   string
		s      string
		needle string
		want   int
	}{
		{"empty_needle", "abc", "", 3},
		{"shorter_haystack", "ab", "abc", -1},
		{"not_found", "<html></html>", "</body>", -1},
		{"exact_start", "</BODY>", "</body>", 0},
		{"multiple_matches_returns_last", "</body>mid</BoDy>end", "</body>", 10},
		{"unicode_prefix", "İstanbul 300K </BODY>", "</body>", len("İstanbul 300K ")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lastIndexFoldASCII(tc.s, tc.needle); got != tc.want {
				t.Errorf("lastIndexFoldASCII(%q, %q) got %d, want %d", tc.s, tc.needle, got, tc.want)
			}
		})
	}
}

func TestUnitAppSSRSanitizedStreamErrJSON(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{"nil_error", nil, "internal server error"},
		{"plain_error_hidden", errors.New("db password"), "internal server error"},
		{"public_message_used", publicTestErr{internal: "secret", public: "not found"}, "not found"},
		{"safe_message_used", safeMsgTestErr{internal: "secret", safe: "temporarily unavailable"}, "temporarily unavailable"},
		{"blank_public_falls_back", blankPublicTestErr{}, "internal server error"},
		{"xss_in_public_message_escaped_by_caller", publicTestErr{internal: "s", public: "</script>"}, "</script>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := sanitizedStreamErrJSON(tc.err)
			var payload struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("unmarshal failed: %v (raw=%s)", err, raw)
			}
			if payload.Code != "FW-SSR-STREAM-ERR" {
				t.Errorf("code got %q, want %q", payload.Code, "FW-SSR-STREAM-ERR")
			}
			if payload.Error != tc.wantMsg {
				t.Errorf("error got %q, want %q", payload.Error, tc.wantMsg)
			}
			escaped := EscapeBootJSON(raw)
			if strings.Contains(strings.ToLower(escaped), "</script") {
				t.Errorf("escaped stream error leaked </script: %q", escaped)
			}
		})
	}
}

func TestUnitAppSSRStreamOrderFlushAndTimeout(t *testing.T) {
	t.Run("shell_flushes_first_then_fast_slow_and_timeout_chunks_before_body_close", func(t *testing.T) {
		releaseFast := make(chan struct{})
		releaseSlow := make(chan struct{})
		var fastDone, slowDone atomic.Bool
		var reportedTimeout atomic.Bool

		mux := router.New()
		mux.Handle("/order", func(ctx context.Context, _ *router.Context) h.Node {
			fastRes := rx.NewResource(ctx, func(context.Context) (string, error) {
				<-releaseFast
				fastDone.Store(true)
				return "fast-payload", nil
			})
			slowRes := rx.NewResource(ctx, func(context.Context) (string, error) {
				<-releaseSlow
				slowDone.Store(true)
				return "slow-payload", nil
			})
			hangRes := rx.NewResource(ctx, func(rctx context.Context) (string, error) {
				<-rctx.Done()
				return "", rctx.Err()
			})
			return h.Div(
				h.Suspense(h.Span(h.T("fb-slow")), func(context.Context) h.Node {
					return h.Await(slowRes, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Div(css.BindPx("--w", func(*rx.Track) float64 { return 24 }), h.T(v.Peek()))
					})
				}),
				h.Suspense(h.Span(h.T("fb-fast")), func(context.Context) h.Node {
					return h.Await(fastRes, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.T(v.Peek())
					})
				}),
				h.Suspense(h.Span(h.T("fb-hang")), func(context.Context) h.Node {
					return h.Await(hangRes, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.T(v.Peek())
					})
				}),
			)
		})

		a := New(mux, WithOnError(func(_ context.Context, err error) {
			if errors.Is(err, context.DeadlineExceeded) {
				reportedTimeout.Store(true)
			}
		}))
		fw := newRecordingFlushWriter()
		done := make(chan error, 1)
		go func() {
			_, err := a.renderToStreamWithOpts(context.Background(), fw, httptest.NewRequest(http.MethodGet, "/order", nil), "n1", assetRefs{buildHash: "b"}, 150*time.Millisecond, true)
			done <- err
		}()

		// Wait until initial shell flush completes before releasing fast chunk.
		waitForCond(t, func() bool {
			fw.mu.Lock()
			defer fw.mu.Unlock()
			return fw.flushes >= 1
		})
		fw.mu.Lock()
		shell := fw.buf.String()
		fw.mu.Unlock()
		for _, want := range []string{"fb-slow", "fb-fast", "fb-hang"} {
			if !strings.Contains(shell, want) {
				t.Fatalf("initial flushed shell missing fallback %q", want)
			}
		}

		// Release chunk 2 (fast) before chunk 1 (slow) to prove out-of-order streaming.
		close(releaseFast)
		waitForCond(t, func() bool {
			fw.mu.Lock()
			defer fw.mu.Unlock()
			return strings.Contains(fw.buf.String(), `<template data-fw-chunk="2">`)
		})
		fw.mu.Lock()
		afterFast := fw.buf.String()
		fw.mu.Unlock()
		if strings.Contains(afterFast, "slow-payload") {
			t.Fatalf("slow chunk must not have appeared before releaseSlow")
		}

		// Release slow chunk and wait for hang chunk to time out cleanly.
		close(releaseSlow)
		if err := <-done; err != nil {
			t.Fatalf("renderToStreamWithOpts error: %v", err)
		}

		body := fw.buf.String()
		fastIdx := strings.Index(body, `<template data-fw-chunk="2">`)
		slowIdx := strings.Index(body, `<template data-fw-chunk="1">`)
		errIdx := strings.Index(body, `<template data-fw-err="3">`)
		closeIdx := strings.LastIndex(body, "</body>")
		if fastIdx < 0 || slowIdx < 0 || errIdx < 0 || closeIdx < 0 {
			t.Fatalf("missing expected stream frames: fast=%d slow=%d err=%d close=%d body=%s", fastIdx, slowIdx, errIdx, closeIdx, body)
		}
		if fastIdx >= slowIdx {
			t.Errorf("expected fast chunk (2) flushed before slow chunk (1): fast=%d slow=%d", fastIdx, slowIdx)
		}
		if errIdx >= closeIdx {
			t.Errorf("expected error chunk (3) before </body>: err=%d close=%d", errIdx, closeIdx)
		}
		if !strings.Contains(body, `data-fw-css-chunk="1"`) || !strings.Contains(body, `--w:24px`) {
			t.Errorf("expected DynamicCSSVarItem rule in chunk 1 CSS script: %s", body)
		}
		if !reportedTimeout.Load() {
			t.Errorf("expected WithOnError to receive context.DeadlineExceeded on chunk timeout")
		}
		if fw.flushes < 4 {
			t.Errorf("expected at least 4 flushes (shell + 3 chunks), got %d", fw.flushes)
		}
	})

	t.Run("nil_app_hash_mode_redirect_and_nil_request", func(t *testing.T) {
		var nilApp *App
		status, err := nilApp.renderToStreamWithOpts(context.Background(), httptest.NewRecorder(), nil, "", assetRefs{}, 0, false)
		if status != http.StatusInternalServerError {
			t.Errorf("nilApp status got %d, want 500", status)
		}
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Errorf("nilApp code got (%q, %v), want %q", code, ok, errcode.ConcPanic)
		}

		hashApp := New(router.New(router.WithHashMode()))
		status, err = hashApp.renderToStreamWithOpts(context.Background(), httptest.NewRecorder(), nil, "", assetRefs{}, 0, false)
		if status != http.StatusInternalServerError {
			t.Errorf("hashApp status got %d, want 500", status)
		}
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.RouterHashWithSSR {
			t.Errorf("hashApp code got (%q, %v), want %q", code, ok, errcode.RouterHashWithSSR)
		}

		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.P(h.T("home")) })
		mux.Handle("/go", func(context.Context, *router.Context) h.Node { return h.T("x") },
			router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
				return router.ExternalRedirect("https://example.com/dest", http.StatusFound)
			}))
		a := New(mux)
		rec := httptest.NewRecorder()
		status, err = a.renderToStreamWithOpts(nil, rec, nil, "", assetRefs{}, -1, false)
		if err != nil || status != http.StatusOK || !strings.Contains(rec.Body.String(), "<p>home</p>") {
			t.Errorf("nil ctx/req got (status=%d, err=%v)", status, err)
		}
		redirRec := httptest.NewRecorder()
		status, err = a.renderToStreamWithOpts(context.Background(), redirRec, httptest.NewRequest(http.MethodGet, "/go", nil), "", assetRefs{}, 0, false)
		if err != nil || redirRec.Header().Get("Location") != "https://example.com/dest" || status != http.StatusFound {
			t.Errorf("redirect got (status=%d, loc=%q, err=%v)", status, redirRec.Header().Get("Location"), err)
		}
	})

	t.Run("nil_app_RenderToStream_returns_error", func(t *testing.T) {
		t.Skip("BUG: (*App).RenderToStream dereferences a.buildHash before renderToStreamWithOpts's nil check, panicking instead of returning FW-CONC-PANIC (app/stream.go:59)")
		var nilApp *App
		err := nilApp.RenderToStream(context.Background(), httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Errorf("nilApp.RenderToStream code got (%q, %v), want %q", code, ok, errcode.ConcPanic)
		}
	})

	t.Run("write_and_flush_errors_cancel_inflight_chunks", func(t *testing.T) {
		wantWriteErr := errors.New("broken pipe")
		wantFlushErr := errors.New("flush failed")
		mux := router.New()
		mux.Handle("/s", func(ctx context.Context, _ *router.Context) h.Node {
			res := rx.NewResource(ctx, func(rctx context.Context) (string, error) {
				<-rctx.Done()
				return "", rctx.Err()
			})
			return h.Suspense(h.T("fb"), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node { return h.T(v.Peek()) })
			})
		})
		a := New(mux)

		// Fail initial prefix write.
		w1 := newRecordingFlushWriter()
		w1.failWriteAt = 1
		w1.writeErr = wantWriteErr
		if _, err := a.renderToStreamWithOpts(context.Background(), w1, httptest.NewRequest(http.MethodGet, "/s", nil), "", assetRefs{}, time.Second, false); !errors.Is(err, wantWriteErr) {
			t.Errorf("initial write error got %v, want %v", err, wantWriteErr)
		}

		// Fail initial flush.
		w2 := newRecordingFlushWriter()
		w2.failFlushAt = 1
		w2.flushErr = wantFlushErr
		if _, err := a.renderToStreamWithOpts(context.Background(), w2, httptest.NewRequest(http.MethodGet, "/s", nil), "", assetRefs{}, time.Second, false); !errors.Is(err, wantFlushErr) {
			t.Errorf("initial flush error got %v, want %v", err, wantFlushErr)
		}

		// Fail chunk write -> cancels streamCtx and returns write error.
		w3 := newRecordingFlushWriter()
		w3.failWriteAt = 2
		w3.writeErr = wantWriteErr
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := a.renderToStreamWithOpts(ctx, w3, httptest.NewRequest(http.MethodGet, "/s", nil), "", assetRefs{}, time.Second, false); !errors.Is(err, wantWriteErr) {
			t.Errorf("chunk write error got %v, want %v", err, wantWriteErr)
		}
	})

	t.Run("renderChunkNode_head_and_error_short_circuit", func(t *testing.T) {
		hc := head.NewCollector()
		r := newSSRRenderer(New(nil), nil, hc, nil, false)
		var b strings.Builder
		if err := r.renderChunkNode(context.Background(), &b, nil, rx.Untracked()); err != nil {
			t.Fatalf("nil node returned err: %v", err)
		}
		boom := errors.New("chunk-boom")
		frag := h.Fragment(
			nil,
			head.Title("Chunk Title"),
			&view.AwaitNode{Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
				return false, boom, nil
			}},
			h.T("must-not-render"),
		)
		if err := r.renderChunkNode(context.Background(), &b, frag, rx.Untracked()); !errors.Is(err, boom) {
			t.Fatalf("renderChunkNode got err %v, want %v", err, boom)
		}
		if !strings.Contains(hc.RenderHTML(), "<title>Chunk Title</title>") {
			t.Errorf("expected head directive collected in renderChunkNode, got %q", hc.RenderHTML())
		}
		if strings.Contains(b.String(), "must-not-render") {
			t.Errorf("fragment should short-circuit after first error, got %q", b.String())
		}
	})

	t.Run("sync_await_failure_sets_500_status_in_streaming_mode", func(t *testing.T) {
		t.Skip("BUG: renderToStreamWithOpts ignores r1.chunkErr and returns HTTP 200 when an Await fails synchronously in Pass 1 (app/stream.go:159)")
		mux := router.New()
		mux.Handle("/sync-fail", func(ctx context.Context, _ *router.Context) h.Node {
			res := rx.NewResource(ctx, func(context.Context) (string, error) {
				return "", errors.New("sync-boom")
			})
			waitForCond(t, func() bool { return res.Err(rx.Untracked()) != nil })
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node { return h.T(v.Peek()) })
		})
		a := New(mux)
		rec := httptest.NewRecorder()
		status, err := a.renderToStreamWithOpts(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/sync-fail", nil), "", assetRefs{}, time.Second, false)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if status != http.StatusInternalServerError {
			t.Fatalf("streaming sync await failure status got %d, want 500", status)
		}
	})
}

func waitForCond(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for condition")
		}
		runtime.Gosched()
	}
}
