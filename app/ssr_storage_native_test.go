//go:build !js || !wasm

package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// newStorageLeakApp builds an app whose /w/{v} route writes v into local
// storage, session storage and a cookie during render, and whose /r route
// renders what it reads back from each of them.
func newStorageLeakApp() *App {
	mux := router.New()
	mux.Handle("/w/{v}", func(ctx context.Context, rc *router.Context) h.Node {
		v := rc.PeekPathValue("v")
		storage.LocalSignal(ctx, "mode", "").Set(v)
		storage.SessionSignal(ctx, "draft", "").Set(v)
		_ = storage.SetCookie(ctx, "pref", v, storage.CookieOptions{Path: "/"})
		return h.Span(h.T("wrote-" + v))
	})
	mux.Handle("/r", func(ctx context.Context, rc *router.Context) h.Node {
		mode := storage.LocalSignal(ctx, "mode", "").Peek()
		draft := storage.SessionSignal(ctx, "draft", "").Peek()
		pref, err := storage.Cookie(ctx, "pref")
		if err != nil {
			pref = "none"
		}
		return h.Div(
			h.Span(h.T("mode="+mode)),
			h.Span(h.T(" draft="+draft)),
			h.Span(h.T(" pref="+pref)),
		)
	})
	return New(mux, WithBuildHash("storage-leak"))
}

func renderPath(t *testing.T, a *App, path string) string {
	t.Helper()
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, path, nil))
	if err != nil {
		t.Fatalf("RenderToString(%q) error: %v", path, err)
	}
	return res.HTML
}

func TestSSRStorageIsScopedToOneRequest(t *testing.T) {
	a := newStorageLeakApp()
	renderPath(t, a, "/w/dark")

	got := renderPath(t, a, "/r")
	for _, leak := range []string{"mode=dark", "draft=dark", "pref=dark"} {
		if strings.Contains(got, leak) {
			t.Fatalf("second request saw write from first request (%s) in %s", leak, got)
		}
	}
}

func TestSSRStorageConcurrentRequestsDoNotLeak(t *testing.T) {
	a := newStorageLeakApp()
	const workers = 32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			defer wg.Done()
			v := fmt.Sprintf("v%d", i)
			if i%2 == 0 {
				// Writers store a unique value and must read back only their own.
				res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/w/"+v, nil))
				if err != nil {
					t.Errorf("writer %d: %v", i, err)
					return
				}
				if !strings.Contains(res.HTML, "wrote-"+v) {
					t.Errorf("writer %d: missing own marker", i)
				}
				return
			}
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/r", nil))
			if err != nil {
				t.Errorf("reader %d: %v", i, err)
				return
			}
			if strings.Contains(res.HTML, "mode=v") || strings.Contains(res.HTML, "draft=v") || strings.Contains(res.HTML, "pref=v") {
				t.Errorf("reader %d saw a value written by another request: %s", i, res.HTML)
			}
		}()
	}
	wg.Wait()
}
