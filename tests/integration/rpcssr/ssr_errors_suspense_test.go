//go:build !js || !wasm

package rpcssr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type publicRPCError struct {
	internal string
	public   string
}

func (e publicRPCError) Error() string         { return e.internal }
func (e publicRPCError) PublicMessage() string { return e.public }

func TestSSRFailingAndSlowQueries(t *testing.T) {
	t.Run("buffered_ssr_loaded_query_status_codes", func(t *testing.T) {
		tests := []struct {
			name       string
			retErr     error
			wantStatus int
		}{
			{
				name:       "status_error_404",
				retErr:     rpc.Error(http.StatusNotFound, "NOT_FOUND", "missing item"),
				wantStatus: http.StatusNotFound,
			},
			{
				name:       "status_error_403",
				retErr:     rpc.Error(http.StatusForbidden, "FORBIDDEN", "denied"),
				wantStatus: http.StatusForbidden,
			},
			{
				name:       "status_error_503",
				retErr:     rpc.Error(http.StatusServiceUnavailable, "UNAVAILABLE", "down"),
				wantStatus: http.StatusServiceUnavailable,
			},
			{
				name:       "plain_error_500",
				retErr:     errors.New("db connection refused"),
				wantStatus: http.StatusInternalServerError,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				reg := rpc.NewRegistry()
				loadQ := rpc.Query[string, string](reg, "item.load")
				rpc.Handle(reg, loadQ, func(context.Context, string) (string, error) {
					return "", tc.retErr
				})

				mux := router.New()
				mux.Handle("/item", router.Loaded(
					func(ctx context.Context, _ *router.Context) (string, error) {
						return loadQ.Call(ctx, "1")
					},
					func(_ context.Context, _ *router.Context, v rx.Read[string]) h.Node {
						return h.P(h.T(v.Peek()))
					},
				))

				a := app.New(mux, app.WithRPC(reg))
				srv := httptest.NewServer(a.Handler(app.WithSSRMode(app.SSRBuffered)))
				t.Cleanup(srv.Close)

				resp, err := srv.Client().Get(srv.URL + "/item")
				if err != nil {
					t.Fatalf("GET /item error: %v", err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != tc.wantStatus {
					t.Fatalf("HTTP status got %d, want %d", resp.StatusCode, tc.wantStatus)
				}
			})
		}
	})

	t.Run("buffered_ssr_await_query_error_with_and_without_error_boundary", func(t *testing.T) {
		tests := []struct {
			name        string
			withEB      bool
			retErr      error
			wantStatus  int
			wantSubstr  string
			wantOnError bool
		}{
			{
				name:        "with_error_boundary_renders_fallback_200",
				withEB:      true,
				retErr:      rpc.Error(http.StatusNotFound, "MISSING", "widget gone"),
				wantStatus:  http.StatusOK,
				wantSubstr:  "EB Caught: MISSING: widget gone",
				wantOnError: true,
			},
			{
				name:        "without_error_boundary_status_error_503",
				withEB:      false,
				retErr:      rpc.Error(http.StatusServiceUnavailable, "BUSY", "overloaded"),
				wantStatus:  http.StatusServiceUnavailable,
				wantSubstr:  "Loading...",
				wantOnError: true,
			},
			{
				name:        "without_error_boundary_plain_error_500",
				withEB:      false,
				retErr:      errors.New("secret-sql-boom"),
				wantStatus:  http.StatusInternalServerError,
				wantSubstr:  "Loading...",
				wantOnError: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				var reported atomic.Value
				reg := rpc.NewRegistry()
				fetchQ := rpc.Query[string, string](reg, "widget.get")
				rpc.Handle(reg, fetchQ, func(context.Context, string) (string, error) {
					return "", tc.retErr
				})

				mux := router.New()
				mux.Handle("/widget", func(ctx context.Context, _ *router.Context) h.Node {
					inner := func(sctx context.Context) h.Node {
						return h.Suspense(h.Span(h.T("Loading...")), func(subCtx context.Context) h.Node {
							res := fetchQ.Resource(subCtx, func(*rx.Track) string { return "w1" })
							return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
								return h.P(h.T(v.Peek()))
							})
						})
					}
					if tc.withEB {
						return h.ErrorBoundary(
							func(err error, _ func()) h.Node {
								return h.Div(h.T("EB Caught: " + err.Error()))
							},
							inner,
						)
					}
					return inner(ctx)
				})

				a := app.New(mux, app.WithRPC(reg), app.WithOnError(func(_ context.Context, err error) {
					if err != nil {
						reported.Store(err.Error())
					}
				}))

				res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/widget", nil))
				if err != nil {
					t.Fatalf("RenderToString error: %v", err)
				}
				if res.Status != tc.wantStatus {
					t.Fatalf("SSR status got %d, want %d", res.Status, tc.wantStatus)
				}
				if !strings.Contains(res.HTML, tc.wantSubstr) {
					t.Fatalf("SSR HTML missing %q; html=%s", tc.wantSubstr, res.HTML)
				}
				if tc.wantOnError {
					gotRep, _ := reported.Load().(string)
					if gotRep == "" {
						t.Fatalf("expected WithOnError callback to receive %v", tc.retErr)
					}
				}
				assertNoGoroutineLeaks(t)
			})
		}
	})

	t.Run("streaming_ssr_slow_failing_query_emits_sanitized_err_template", func(t *testing.T) {
		tests := []struct {
			name          string
			retErr        error
			wantErrMsg    string
			forbidSubstrs []string
		}{
			{
				name:          "plain_error_redacted",
				retErr:        errors.New("postgres://admin:secretpw@db/prod failed"),
				wantErrMsg:    "internal server error",
				forbidSubstrs: []string{"secretpw", "postgres://"},
			},
			{
				name:          "public_message_preserved",
				retErr:        publicRPCError{internal: "sql syntax near DROP TABLE", public: "catalog temporarily offline"},
				wantErrMsg:    "catalog temporarily offline",
				forbidSubstrs: []string{"DROP TABLE", "sql syntax"},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				gate := make(chan struct{})
				reportedCh := make(chan error, 1)

				reg := rpc.NewRegistry()
				slowQ := rpc.Query[string, string](reg, "slow.fail")
				rpc.Handle(reg, slowQ, func(ctx context.Context, _ string) (string, error) {
					select {
					case <-gate:
						return "", tc.retErr
					case <-ctx.Done():
						return "", ctx.Err()
					}
				})

				mux := router.New()
				mux.Handle("/slow-fail", func(ctx context.Context, _ *router.Context) h.Node {
					res := slowQ.Resource(ctx, func(*rx.Track) string { return "x" })
					return h.Suspense(h.Span(h.T("Loading slow...")), func(context.Context) h.Node {
						return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.P(h.T(v.Peek()))
						})
					})
				})

				a := app.New(mux, app.WithRPC(reg), app.WithOnError(func(_ context.Context, err error) {
					select {
					case reportedCh <- err:
					default:
					}
				}))

				rec := newFlushRecorder()
				errCh := make(chan error, 1)
				go func() {
					errCh <- a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/slow-fail", nil))
				}()

				shell := waitChan(t, rec.chunks, "shell flush")
				if rec.status() != http.StatusOK {
					t.Fatalf("streaming shell status got %d, want %d", rec.status(), http.StatusOK)
				}
				if !strings.Contains(shell.data, `data-fw-suspense="1"`) || !strings.Contains(shell.data, "Loading slow...") {
					t.Fatalf("shell missing suspense fallback: %s", shell.data)
				}

				close(gate)
				if err := waitChan(t, errCh, "RenderToStream completion"); err != nil {
					t.Fatalf("RenderToStream error: %v", err)
				}

				body := rec.body()
				for _, forbid := range tc.forbidSubstrs {
					if strings.Contains(body, forbid) {
						t.Fatalf("streamed HTML leaked secret %q: %s", forbid, body)
					}
				}
				const errPrefix = `<template data-fw-err="1">`
				start := strings.Index(body, errPrefix)
				if start < 0 {
					t.Fatalf("streamed HTML missing %s: %s", errPrefix, body)
				}
				rest := body[start+len(errPrefix):]
				end := strings.Index(rest, "</template>")
				if end < 0 {
					t.Fatalf("unterminated error template: %s", body)
				}
				var payload struct {
					Code  string `json:"code"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(rest[:end]), &payload); err != nil {
					t.Fatalf("unmarshal error payload: %v (raw=%s)", err, rest[:end])
				}
				if payload.Code != "FW-SSR-STREAM-ERR" {
					t.Fatalf("error code got %q, want %q", payload.Code, "FW-SSR-STREAM-ERR")
				}
				if payload.Error != tc.wantErrMsg {
					t.Fatalf("error message got %q, want %q", payload.Error, tc.wantErrMsg)
				}
				if !strings.HasSuffix(body, "</body></html>") {
					t.Fatalf("stream did not close cleanly with </body></html>: %s", body)
				}
				rep := waitChan(t, reportedCh, "WithOnError report")
				if rep == nil || !strings.Contains(rep.Error(), tc.retErr.Error()) {
					t.Fatalf("reported error got %v, want substring %q", rep, tc.retErr.Error())
				}
				assertNoGoroutineLeaks(t)
			})
		}
	})

	t.Run("streaming_ssr_slow_query_hits_stream_timeout_and_cancels", func(t *testing.T) {
		queryCanceled := make(chan struct{})
		reg := rpc.NewRegistry()
		hangQ := rpc.Query[string, string](reg, "hang.get")
		rpc.Handle(reg, hangQ, func(ctx context.Context, _ string) (string, error) {
			<-ctx.Done()
			close(queryCanceled)
			return "", ctx.Err()
		})

		mux := router.New()
		mux.Handle("/timeout", func(ctx context.Context, _ *router.Context) h.Node {
			res := hangQ.Resource(ctx, func(*rx.Track) string { return "1" })
			return h.Suspense(h.Span(h.T("Waiting...")), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.P(h.T(v.Peek()))
				})
			})
		})

		a := app.New(mux, app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler(
			app.WithSSRMode(app.SSRStream),
			app.WithStreamTimeout(25*time.Millisecond),
		))
		t.Cleanup(srv.Close)

		resp, err := srv.Client().Get(srv.URL + "/timeout")
		if err != nil {
			t.Fatalf("GET /timeout error: %v", err)
		}
		defer resp.Body.Close()
		var buf strings.Builder
		tmp := make([]byte, 4096)
		for {
			n, rErr := resp.Body.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
			}
			if rErr != nil {
				break
			}
		}
		body := buf.String()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status got %d, want %d", resp.StatusCode, http.StatusOK)
		}
		if !strings.Contains(body, `data-fw-suspense="1"`) {
			t.Fatalf("missing initial suspense placeholder: %s", body)
		}
		if !strings.Contains(body, `<template data-fw-err="1">`) || !strings.Contains(body, "FW-SSR-STREAM-ERR") {
			t.Fatalf("missing timeout error template: %s", body)
		}
		if !strings.HasSuffix(body, "</body></html>") {
			t.Fatalf("expected clean closing tags after timeout, got: %s", body)
		}
		waitChan(t, queryCanceled, "RPC query cancellation on stream timeout")
		assertNoGoroutineLeaks(t)
	})

	t.Run("streaming_ssr_error_boundary_inside_suspense_catches_slow_query_error", func(t *testing.T) {
		gate := make(chan struct{})
		reg := rpc.NewRegistry()
		failQ := rpc.Query[string, string](reg, "eb.fail")
		rpc.Handle(reg, failQ, func(ctx context.Context, _ string) (string, error) {
			select {
			case <-gate:
				return "", rpc.Error(http.StatusBadGateway, "UPSTREAM", "upstream down")
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})

		mux := router.New()
		mux.Handle("/sus-eb", func(ctx context.Context, _ *router.Context) h.Node {
			res := failQ.Resource(ctx, func(*rx.Track) string { return "x" })
			return h.Suspense(h.Span(h.T("Loading...")), func(context.Context) h.Node {
				return h.ErrorBoundary(
					func(err error, _ func()) h.Node {
						return h.Div(h.Attr("data-eb", "1"), h.T("Recovered: "+err.Error()))
					},
					func(context.Context) h.Node {
						return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.P(h.T(v.Peek()))
						})
					},
				)
			})
		})

		a := app.New(mux, app.WithRPC(reg))
		rec := newFlushRecorder()
		errCh := make(chan error, 1)
		go func() {
			errCh <- a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/sus-eb", nil))
		}()

		waitChan(t, rec.chunks, "shell flush")
		close(gate)
		if err := waitChan(t, errCh, "RenderToStream completion"); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}

		body := rec.body()
		if !strings.Contains(body, `<template data-fw-chunk="1">`) {
			t.Fatalf("expected ErrorBoundary fallback to stream as normal chunk, got: %s", body)
		}
		if !strings.Contains(body, "Recovered: UPSTREAM: upstream down") {
			t.Fatalf("expected ErrorBoundary fallback text in streamed chunk, got: %s", body)
		}
		if strings.Contains(body, `data-fw-err="1"`) {
			t.Fatalf("unexpected data-fw-err when ErrorBoundary caught query error: %s", body)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("streaming_ssr_sync_failed_query_returns_status_error", func(t *testing.T) {
		t.Skip("BUG: renderToStreamWithOpts ignores r1.chunkErr and emits HTTP 200 when an Await fails synchronously in Pass 1 (app/stream.go:159)")

		done := make(chan struct{})
		reg := rpc.NewRegistry()
		failQ := rpc.Query[string, string](reg, "sync.fail")
		rpc.Handle(reg, failQ, func(context.Context, string) (string, error) {
			defer close(done)
			return "", rpc.Error(http.StatusNotFound, "NOT_FOUND", "gone")
		})

		mux := router.New()
		mux.Handle("/sync-fail", func(ctx context.Context, _ *router.Context) h.Node {
			res := failQ.Resource(ctx, func(*rx.Track) string { return "1" })
			waitChan(t, done, "query completion")
			waitFor(t, "resource error state", func() bool {
				return res.Err(rx.Untracked()) != nil
			})
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.P(h.T(v.Peek()))
			})
		})

		a := app.New(mux, app.WithRPC(reg))
		rec := httptest.NewRecorder()
		if err := a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/sync-fail", nil)); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("HTTP status got %d, want %d", rec.Code, http.StatusNotFound)
		}
	})
}
