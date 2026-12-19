//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue21PersistScript returns the body of the __fw_persist__ script
// element, or "" when the element is absent.
func bugfixIssue21PersistScript(body string) string {
	const open = `<script type="application/json" id="__fw_persist__">`
	start := strings.Index(body, open)
	if start < 0 {
		return ""
	}
	rest := body[start+len(open):]
	end := strings.Index(rest, "</script>")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func TestBugfixIssue21StreamingEmitsPersistScript(t *testing.T) {
	cases := []struct {
		name      string
		withChunk bool
		mode      string // "stream" or "handler"
	}{
		{name: "stream without suspense", withChunk: false, mode: "stream"},
		{name: "handler without suspense", withChunk: false, mode: "handler"},
		{name: "stream with suspense chunk persisting", withChunk: true, mode: "stream"},
		{name: "handler with suspense chunk persisting", withChunk: true, mode: "handler"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var releaseOnce sync.Once
			release := make(chan struct{})
			docFn := func(ctx context.Context, slots DocumentSlots) h.Node {
				// The document callback runs after the shell pass and before the chunk
				// goroutines are awaited, so the boundary is pending when it is released.
				releaseOnce.Do(func() { close(release) })
				return DefaultDocument(ctx, slots)
			}
			mux := router.New()
			mux.Handle("/p", func(ctx context.Context, _ *router.Context) h.Node {
				if _, _, err := rx.PersistString(ctx, "shell", func() (string, error) {
					return "hello", nil
				}); err != nil {
					t.Errorf("shell PersistString: %v", err)
				}
				if !tc.withChunk {
					return h.Div(h.T("body"))
				}
				// The resource blocks until the test releases it, so the Suspense
				// boundary is a real pending chunk rendered after the shell.
				res := rx.NewResource(ctx, func(context.Context) (string, error) {
					<-release
					return "ready", nil
				})
				return h.Div(h.Suspense(h.Span(h.T("loading")), func(childCtx context.Context) h.Node {
					return h.Await(res, func(awaitCtx context.Context, _ rx.Read[string]) h.Node {
						if _, _, err := rx.PersistString(awaitCtx, "chunk", func() (string, error) {
							return "world", nil
						}); err != nil {
							t.Errorf("chunk PersistString: %v", err)
						}
						return h.Span(h.T("done"))
					})
				}))
			})
			a := New(mux, WithDocument(docFn))

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/p", nil)
			switch tc.mode {
			case "stream":
				if err := a.RenderToStream(context.Background(), rec, req); err != nil {
					t.Fatalf("RenderToStream: %v", err)
				}
			case "handler":
				a.Handler().ServeHTTP(rec, req)
			}
			body := rec.Body.String()

			script := bugfixIssue21PersistScript(body)
			if script == "" {
				t.Fatalf("got no __fw_persist__ script, want one carrying the persisted state; body=%s", body)
			}
			if !strings.Contains(script, "hello") {
				t.Errorf("got persist script %q, want it to contain shell value %q", script, "hello")
			}
			if tc.withChunk {
				if !strings.Contains(script, "world") {
					t.Errorf("got persist script %q, want it to contain chunk value %q", script, "world")
				}
				chunkAt := strings.Index(body, `data-fw-chunk="1"`)
				persistAt := strings.Index(body, `id="__fw_persist__"`)
				if chunkAt < 0 || persistAt < chunkAt {
					t.Errorf("got persist script at %d before chunk at %d, want it after the Suspense chunks", persistAt, chunkAt)
				}
			}
			if closeAt, persistAt := strings.LastIndex(body, "</body>"), strings.Index(body, `id="__fw_persist__"`); closeAt >= 0 && persistAt > closeAt {
				t.Errorf("got persist script after </body> (persist=%d, close=%d), want it before </body>", persistAt, closeAt)
			}
		})
	}
}
