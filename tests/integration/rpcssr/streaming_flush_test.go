//go:build !js || !wasm

package rpcssr

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestStreamingFlushOrder(t *testing.T) {
	t.Run("out_of_order_completion_flushes_without_head_of_line_blocking", func(t *testing.T) {
		gates := map[string]chan struct{}{
			"1": make(chan struct{}),
			"2": make(chan struct{}),
			"3": make(chan struct{}),
		}
		chunkStyle := css.Style(css.Padding("8px"), css.Color("navy"))

		reg := rpc.NewRegistry()
		loadSection := rpc.Query[string, string](reg, "section.load")
		rpc.Handle(reg, loadSection, func(ctx context.Context, id string) (string, error) {
			select {
			case <-gates[id]:
				return "section-" + id + "-ready", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})

		mux := router.New()
		mux.Handle("/dashboard", func(ctx context.Context, _ *router.Context) h.Node {
			r1 := loadSection.Resource(ctx, func(*rx.Track) string { return "1" })
			r2 := loadSection.Resource(ctx, func(*rx.Track) string { return "2" })
			r3 := loadSection.Resource(ctx, func(*rx.Track) string { return "3" })
			return h.Main(
				h.H1(h.T("Dashboard Shell")),
				h.Suspense(h.Span(h.T("pending-1")), func(context.Context) h.Node {
					return h.Await(r1, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.P(h.T(v.Peek()))
					})
				}),
				h.Suspense(h.Span(h.T("pending-2")), func(context.Context) h.Node {
					return h.Await(r2, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.P(chunkStyle, h.T(v.Peek()))
					})
				}),
				h.Suspense(h.Span(h.T("pending-3")), func(context.Context) h.Node {
					return h.Await(r3, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.P(h.T(v.Peek()))
					})
				}),
			)
		})

		a := app.New(mux, app.WithRPC(reg))
		rec := newFlushRecorder()
		errCh := make(chan error, 1)
		go func() {
			errCh <- a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
		}()

		// Flush 1 must be the shell containing all fallback placeholders before any query resolves.
		shell := waitChan(t, rec.chunks, "shell flush")
		for _, want := range []string{
			"Dashboard Shell",
			`data-fw-suspense="1"`, "pending-1",
			`data-fw-suspense="2"`, "pending-2",
			`data-fw-suspense="3"`, "pending-3",
		} {
			if !strings.Contains(shell.data, want) {
				t.Fatalf("shell flush missing %q; shell=%s", want, shell.data)
			}
		}
		if strings.Contains(shell.data, "</body>") {
			t.Fatalf("shell flush closed </body> prematurely: %s", shell.data)
		}

		// Release in order 3 -> 1 -> 2 and assert each flushes immediately in that exact order.
		releaseOrder := []struct {
			id      string
			wantCSS bool
		}{
			{id: "3", wantCSS: false},
			{id: "1", wantCSS: false},
			{id: "2", wantCSS: true},
		}
		for _, step := range releaseOrder {
			close(gates[step.id])
			c := waitChan(t, rec.chunks, "chunk "+step.id+" flush")
			wantTpl := `<template data-fw-chunk="` + step.id + `">`
			wantVal := "section-" + step.id + "-ready"
			if !strings.Contains(c.data, wantTpl) || !strings.Contains(c.data, wantVal) {
				t.Fatalf("flush seq=%d got %q, want %s with %s", c.seq, c.data, wantTpl, wantVal)
			}
			if step.wantCSS && !strings.Contains(c.data, `data-fw-css-chunk="`+step.id+`"`) {
				t.Fatalf("flush seq=%d missing data-fw-css-chunk=%q; data=%s", c.seq, step.id, c.data)
			}
			if strings.Contains(c.data, "</body>") {
				t.Fatalf("chunk %s flush unexpectedly included </body>: %s", step.id, c.data)
			}
		}

		tail := waitChan(t, rec.chunks, "closing </body></html> flush")
		if !strings.HasSuffix(tail.data, "</body></html>") {
			t.Fatalf("final flush got %q, want suffix </body></html>", tail.data)
		}
		if err := waitChan(t, errCh, "RenderToStream completion"); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("http_wire_streams_chunks_incrementally_with_csp_nonce_swapper", func(t *testing.T) {
		fastGate := make(chan struct{})
		slowGate := make(chan struct{})

		reg := rpc.NewRegistry()
		itemQ := rpc.Query[string, string](reg, "wire.item")
		rpc.Handle(reg, itemQ, func(ctx context.Context, id string) (string, error) {
			gate := slowGate
			if id == "fast" {
				gate = fastGate
			}
			select {
			case <-gate:
				return "wire-" + id, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})

		mux := router.New()
		mux.Handle("/wire", func(ctx context.Context, _ *router.Context) h.Node {
			fastRes := itemQ.Resource(ctx, func(*rx.Track) string { return "fast" })
			slowRes := itemQ.Resource(ctx, func(*rx.Track) string { return "slow" })
			return h.Div(
				h.Suspense(h.T("wait-slow"), func(context.Context) h.Node {
					return h.Await(slowRes, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Span(h.T(v.Peek()))
					})
				}),
				h.Suspense(h.T("wait-fast"), func(context.Context) h.Node {
					return h.Await(fastRes, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Span(h.T(v.Peek()))
					})
				}),
			)
		})

		a := app.New(mux, app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler(
			app.WithSSRMode(app.SSRStream),
			app.WithCSPNonce(func(*http.Request) string { return "nonce123" }),
		))
		t.Cleanup(srv.Close)

		resp, err := srv.Client().Get(srv.URL + "/wire")
		if err != nil {
			t.Fatalf("GET /wire error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status got %d, want %d", resp.StatusCode, http.StatusOK)
		}

		// Read incrementally from the real TCP stream.
		reader := bufio.NewReader(resp.Body)
		readUntil := func(needle string) string {
			var b strings.Builder
			for {
				chunk := make([]byte, 2048)
				n, rErr := reader.Read(chunk)
				if n > 0 {
					b.Write(chunk[:n])
					if strings.Contains(b.String(), needle) {
						return b.String()
					}
				}
				if rErr != nil {
					t.Fatalf("stream ended (%v) before seeing %q; got=%s", rErr, needle, b.String())
				}
			}
		}

		shellPart := readUntil(`data-fw-suspense="2"`)
		if !strings.Contains(shellPart, `<script nonce="nonce123">`) || !strings.Contains(shellPart, "MutationObserver") {
			t.Fatalf("shell missing CSP-nonced pre-Wasm swapper script: %s", shellPart)
		}

		// Unblock fast (chunk 2) while slow (chunk 1) is still blocked.
		close(fastGate)
		fastPart := readUntil("wire-fast")
		if !strings.Contains(fastPart, `<template data-fw-chunk="2">`) {
			t.Fatalf("expected fast chunk 2 before slow chunk 1; got=%s", fastPart)
		}
		if strings.Contains(fastPart, "wire-slow") {
			t.Fatalf("slow chunk must not appear before slowGate closes; got=%s", fastPart)
		}

		close(slowGate)
		slowPart := readUntil("</body></html>")
		if !strings.Contains(slowPart, `<template data-fw-chunk="1">`) || !strings.Contains(slowPart, "wire-slow") {
			t.Fatalf("expected slow chunk 1 before closing tags; got=%s", slowPart)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("multiple_awaits_in_single_suspense_wait_for_all", func(t *testing.T) {
		gateA := make(chan struct{})
		gateB := make(chan struct{})
		reg := rpc.NewRegistry()
		loadQ := rpc.Query[string, string](reg, "multi.load")
		rpc.Handle(reg, loadQ, func(ctx context.Context, key string) (string, error) {
			g := gateA
			if key == "b" {
				g = gateB
			}
			select {
			case <-g:
				return "val-" + key, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})

		mux := router.New()
		mux.Handle("/multi", func(ctx context.Context, _ *router.Context) h.Node {
			resA := loadQ.Resource(ctx, func(*rx.Track) string { return "a" })
			resB := loadQ.Resource(ctx, func(*rx.Track) string { return "b" })
			return h.Suspense(h.Span(h.T("loading-pair")), func(context.Context) h.Node {
				return h.Div(
					h.Await(resA, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Span(h.T(v.Peek()))
					}),
					h.Await(resB, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Span(h.T(v.Peek()))
					}),
				)
			})
		})

		a := app.New(mux, app.WithRPC(reg))
		rec := newFlushRecorder()
		errCh := make(chan error, 1)
		go func() {
			errCh <- a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/multi", nil))
		}()

		waitChan(t, rec.chunks, "shell flush")

		// Release only A; single Suspense chunk must NOT flush yet.
		close(gateA)
		select {
		case c := <-rec.chunks:
			t.Fatalf("suspense chunk flushed prematurely before B resolved: %q", c.data)
		default:
		}

		// Releasing B must flush both A and B together inside one template chunk.
		close(gateB)
		chunk := waitChan(t, rec.chunks, "combined chunk flush")
		if !strings.Contains(chunk.data, "val-a") || !strings.Contains(chunk.data, "val-b") {
			t.Fatalf("combined chunk missing val-a or val-b: %s", chunk.data)
		}
		if err := waitChan(t, errCh, "RenderToStream completion"); err != nil {
			t.Fatalf("RenderToStream error: %v", err)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("client_disconnect_mid_stream_cancels_pending_rpc_queries", func(t *testing.T) {
		var mu sync.Mutex
		canceled := make(chan string, 2)
		started := make(chan string, 2)

		reg := rpc.NewRegistry()
		slowQ := rpc.Query[string, string](reg, "disconnect.load")
		rpc.Handle(reg, slowQ, func(ctx context.Context, id string) (string, error) {
			started <- id
			<-ctx.Done()
			mu.Lock()
			canceled <- id
			mu.Unlock()
			return "", ctx.Err()
		})

		mux := router.New()
		mux.Handle("/disconnect", func(ctx context.Context, _ *router.Context) h.Node {
			r1 := slowQ.Resource(ctx, func(*rx.Track) string { return "q1" })
			r2 := slowQ.Resource(ctx, func(*rx.Track) string { return "q2" })
			return h.Div(
				h.Suspense(h.T("w1"), func(context.Context) h.Node {
					return h.Await(r1, func(_ context.Context, v rx.Read[string]) h.Node { return h.T(v.Peek()) })
				}),
				h.Suspense(h.T("w2"), func(context.Context) h.Node {
					return h.Await(r2, func(_ context.Context, v rx.Read[string]) h.Node { return h.T(v.Peek()) })
				}),
			)
		})

		reqCtx, cancelReq := context.WithCancel(context.Background())
		a := app.New(mux, app.WithRPC(reg))
		rec := newFlushRecorder()
		errCh := make(chan error, 1)
		go func() {
			req := httptest.NewRequest(http.MethodGet, "/disconnect", nil).WithContext(reqCtx)
			errCh <- a.RenderToStream(reqCtx, rec, req)
		}()

		waitChan(t, rec.chunks, "shell flush before disconnect")
		waitChan(t, started, "first query start")
		waitChan(t, started, "second query start")

		cancelReq()
		waitChan(t, canceled, "first query cancel")
		waitChan(t, canceled, "second query cancel")
		waitChan(t, errCh, "RenderToStream exit after cancel")
		assertNoGoroutineLeaks(t)
	})
}
