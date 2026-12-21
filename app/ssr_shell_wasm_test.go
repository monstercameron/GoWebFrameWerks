//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSSRShellFallbackClientBoot mounts the exact document shape that
// WithSSRShellFallback serves (an empty #app without data-fw-root and a boot
// payload with no route and no loader data) and checks the client resolves the
// URL's route, runs its loader and renders the data instead of hydrating.
func TestSSRShellFallbackClientBoot(t *testing.T) {
	env := installFakeBrowserDOM(t)
	bootScript := env.newNode(1, "script", "").setAttr("id", "__fw_boot")
	bootScript.appendChild(env.newNode(3, "", `{"v":1,"build":"","config":{"viewTransitions":false,"hashMode":false},"route":{"pattern":"","path":"","status":200},"resources":{},"css":[],"locale":"en"}`))
	env.body.appendChild(bootScript)
	env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))

	runs := 0
	seen := ""
	mux := router.New()
	mux.Handle("/", router.Loaded(
		func(context.Context, *router.Context) (string, error) {
			runs++
			return "client-loaded-data", nil
		},
		func(_ context.Context, _ *router.Context, d rx.Read[string]) h.Node {
			seen = d.Peek()
			return h.Div(h.ID("out"), h.T(seen))
		},
	))

	mounted := make(chan struct{})
	a := New(mux, WithOnMount(func(context.Context) { close(mounted) }))
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- a.MountContext(ctx, "#app") }()
	<-mounted
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("MountContext = %v, want nil", err)
	}
	if runs != 1 {
		t.Errorf("client loader runs = %d, want 1", runs)
	}
	if seen != "client-loaded-data" {
		t.Errorf("rendered data = %q, want %q", seen, "client-loaded-data")
	}
}
