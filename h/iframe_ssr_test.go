//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func TestIFrameServerRender(t *testing.T) {
	opts := h.IFrameOpts{
		Src:     "https://www.youtube-nocookie.com/embed/abc",
		Origins: []string{"https://www.youtube-nocookie.com"},
		Title:   "Me at the zoo",
		Allow:   []string{"fullscreen"},
		Sandbox: []string{"allow-scripts", "allow-presentation"},
	}
	out := app.RenderNodeSSR(context.Background(), h.IFrame(opts, h.ID("player"), h.Ref(new(h.ElRef))), nil, nil, nil)
	for _, want := range []string{
		`<iframe`,
		`src="https://www.youtube-nocookie.com/embed/abc"`,
		`title="Me at the zoo"`,
		`sandbox="allow-scripts allow-presentation"`,
		`allow="fullscreen"`,
		`referrerpolicy="strict-origin-when-cross-origin"`,
		`loading="lazy"`,
		`id="player"`,
		`</iframe>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("SSR output missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(strings.ToLower(out), "srcdoc") {
		t.Fatalf("SSR output contains srcdoc:\n%s", out)
	}
}

func TestIFrameServerRenderEmptySandbox(t *testing.T) {
	// A nil Sandbox still renders sandbox="", the most restrictive frame.
	opts := h.IFrameOpts{
		Src:     "https://www.youtube-nocookie.com/embed/abc",
		Origins: []string{"https://www.youtube-nocookie.com"},
		Title:   "Me at the zoo",
	}
	out := app.RenderNodeSSR(context.Background(), h.IFrame(opts), nil, nil, nil)
	if !strings.Contains(out, `sandbox=""`) {
		t.Fatalf("SSR output lost the empty sandbox attribute:\n%s", out)
	}
}
