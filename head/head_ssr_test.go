//go:build !js || !wasm

package head_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSSRPreloadAlternateAndRobots(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	hc := head.NewCollector()
	tree := h.Div(
		head.TitleTemplate("%s | Docs"),
		head.Robots("index, follow"),
		head.Preload("/fonts/inter.woff2", "font",
			head.WithCrossOrigin("anonymous"),
			head.WithPreloadType("font/woff2"),
			head.WithFetchPriority("high"),
		),
		head.Alternate("en", "https://example.com/en/guide"),
		head.Alternate("es", "https://example.com/es/guide"),
		h.Main(
			head.Title("Getting Started"),
			// Deepest-wins override for robots and es alternate.
			head.Robots("noindex, nofollow"),
			head.Alternate("es", "https://example.com/es-mx/guide"),
			head.Preload("/hero.webp", "image", head.WithFetchPriority("high")),
		),
	)

	_ = app.RenderNodeSSR(ctx, tree, nil, hc, nil)
	rendered := hc.RenderHTML()

	wants := []string{
		`<title data-fw-head>Getting Started | Docs</title>`,
		`<meta name="robots" content="noindex, nofollow" data-fw-head>`,
		`<link rel="preload" href="/fonts/inter.woff2" as="font" type="font/woff2" crossorigin="anonymous" fetchpriority="high" data-fw-head>`,
		`<link rel="preload" href="/hero.webp" as="image" fetchpriority="high" data-fw-head>`,
		`<link rel="alternate" hreflang="en" href="https://example.com/en/guide" data-fw-head>`,
		`<link rel="alternate" hreflang="es" href="https://example.com/es-mx/guide" data-fw-head>`,
	}
	for _, w := range wants {
		if !strings.Contains(rendered, w) {
			t.Errorf("SSR RenderHTML() missing %q\ngot: %s", w, rendered)
		}
	}
	if strings.Contains(rendered, "https://example.com/es/guide") {
		t.Errorf("SSR RenderHTML() kept overridden es alternate: %s", rendered)
	}
}
