//go:build js && wasm

package app

import (
	"context"
	"slices"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestWasmMountReplacesRedirectedAddress checks the history calls of a first
// load whose guard redirects: one entry, its saved index kept, nothing pushed,
// and the target already in the address bar when the page renders.
func TestWasmMountReplacesRedirectedAddress(t *testing.T) {
	for _, hydrate := range []bool{false, true} {
		name := "client-rendered"
		if hydrate {
			name = "hydrated"
		}
		t.Run(name, func(t *testing.T) {
			env := installFakeBrowserDOM(t)
			root := env.newNode(1, "div", "").setAttr("id", "app")
			env.body.appendChild(root)
			if hydrate {
				root.setAttr("data-fw-root", "")
				div := env.newNode(1, "div", "")
				div.appendChild(env.newNode(3, "", "new"))
				root.appendChild(div)
			}

			win := js.Global().Get("window")
			win.Get("location").Set("pathname", "/old")
			hist := win.Get("history")
			state := js.Global().Get("Object").New()
			state.Set("__fw_idx", 3)
			hist.Set("state", state)
			var calls []string
			var indexes []int
			hist.Set("replaceState", env.trackFunc(func(_ js.Value, args []js.Value) any {
				indexes = append(indexes, args[0].Get("__fw_idx").Int())
				calls = append(calls, "replace "+args[2].String())
				return nil
			}))
			hist.Set("pushState", env.trackFunc(func(_ js.Value, args []js.Value) any {
				calls = append(calls, "push "+args[2].String())
				return nil
			}))

			var atRender []string
			mux := router.New()
			mux.Handle("/new", func(context.Context, *router.Context) h.Node {
				atRender = slices.Clone(calls)
				return h.Div(h.T("new"))
			})
			mux.Handle("/old", func(context.Context, *router.Context) h.Node { return h.Div(h.T("old")) },
				router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
					return router.SafeLocalRedirect("/new?view=data#section", "/", 301)
				}))

			mounted := make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			errCh := make(chan error, 1)
			go func() {
				errCh <- New(mux, WithOnMount(func(context.Context) { close(mounted) })).MountContext(ctx, "#app")
			}()
			select {
			case <-mounted:
			case err := <-errCh:
				t.Fatalf("MountContext returned early: %v", err)
			}

			want := []string{"replace /new?view=data#section"}
			if !slices.Equal(calls, want) {
				t.Errorf("history calls = %q, want %q", calls, want)
			}
			if !slices.Equal(atRender, want) {
				t.Errorf("history calls before the page rendered = %q, want %q", atRender, want)
			}
			if !slices.Equal(indexes, []int{3}) {
				t.Errorf("history indexes = %v, want [3]", indexes)
			}
			cancel()
			if err := <-errCh; err != nil {
				t.Fatalf("MountContext: %v", err)
			}
		})
	}
}
