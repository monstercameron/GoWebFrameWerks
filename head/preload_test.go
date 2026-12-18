package head_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestPreloadAsConstants(t *testing.T) {
	cases := []struct {
		got  head.PreloadAs
		want string
	}{
		{head.AsFetch, "fetch"},
		{head.AsScript, "script"},
		{head.AsStyle, "style"},
		{head.AsFont, "font"},
		{head.AsImage, "image"},
		{head.AsDocument, "document"},
	}
	for _, tc := range cases {
		if string(tc.got) != tc.want {
			t.Errorf("PreloadAs = %q, want %q", tc.got, tc.want)
		}
	}
}

func TestPreloadResourceDeduplicationAndCrossOrigin(t *testing.T) {
	ctx, hc := head.WithHints(context.Background())

	head.PreloadResource(ctx, "/app.wasm", head.AsFetch)
	head.PreloadResource(ctx, "/fonts/inter.woff2", head.AsFont)
	head.PreloadResource(ctx, "/styles/main.css", head.AsStyle)
	head.PreloadResource(ctx, "/scripts/boot.js", head.AsScript)
	head.PreloadResource(ctx, "/hero.webp", head.AsImage)
	head.PreloadResource(ctx, "/next.html", head.AsDocument)

	// Duplicate (rel, href) entries must deduplicate without extra tags.
	head.PreloadResource(ctx, "/app.wasm", head.AsFetch)
	head.PreloadResource(ctx, "/fonts/inter.woff2", head.AsFont)

	// Same href with a different rel must be preserved separately.
	head.PreloadModule(ctx, "/scripts/boot.js")

	snap := hc.Snapshot()
	if len(snap) != 7 {
		t.Fatalf("len(Snapshot()) = %d, want 7: %+v", len(snap), snap)
	}

	if snap[0].CrossOrigin != "anonymous" || snap[0].As != head.AsFetch {
		t.Errorf("wasm preload = %+v, want as=fetch crossorigin=anonymous", snap[0])
	}
	if snap[1].CrossOrigin != "anonymous" || snap[1].As != head.AsFont {
		t.Errorf("font preload = %+v, want as=font crossorigin=anonymous", snap[1])
	}
	if snap[2].CrossOrigin != "" || snap[3].CrossOrigin != "" || snap[4].CrossOrigin != "" || snap[5].CrossOrigin != "" {
		t.Errorf("non-fetch/font preloads should omit crossorigin: %+v", snap[2:6])
	}
	if snap[6].Rel != "modulepreload" || snap[6].Href != "/scripts/boot.js" {
		t.Errorf("modulepreload = %+v", snap[6])
	}

	// Mutating Snapshot must not affect collector.
	snap[0].Href = "/mutated"
	if hc.Snapshot()[0].Href != "/app.wasm" {
		t.Fatal("HintCollector mutated through Snapshot")
	}

	rendered := hc.RenderHTML()
	wants := []string{
		`<link rel="preload" href="/app.wasm" as="fetch" crossorigin="anonymous" data-fw-head>`,
		`<link rel="preload" href="/fonts/inter.woff2" as="font" crossorigin="anonymous" data-fw-head>`,
		`<link rel="preload" href="/styles/main.css" as="style" data-fw-head>`,
		`<link rel="preload" href="/scripts/boot.js" as="script" data-fw-head>`,
		`<link rel="preload" href="/hero.webp" as="image" data-fw-head>`,
		`<link rel="preload" href="/next.html" as="document" data-fw-head>`,
		`<link rel="modulepreload" href="/scripts/boot.js" data-fw-head>`,
	}
	for _, w := range wants {
		if !strings.Contains(rendered, w) {
			t.Errorf("RenderHTML() missing %q\ngot: %s", w, rendered)
		}
	}
	if strings.Count(rendered, `href="/app.wasm"`) != 1 {
		t.Errorf("expected /app.wasm once in RenderHTML(): %s", rendered)
	}
}

func TestPrefetchDNSAndPreconnect(t *testing.T) {
	ctx, hc := head.WithHints(context.Background())

	head.PrefetchDNS(ctx, "https://cdn.example.com")
	head.PrefetchDNS(ctx, "https://cdn.example.com") // deduped
	head.Preconnect(ctx, "https://api.example.com", false)
	head.Preconnect(ctx, "https://fonts.gstatic.com", true)
	head.Preconnect(ctx, "https://fonts.gstatic.com", true) // deduped
	head.PreloadModule(ctx, "/chunks/chart.js")
	head.PreloadModule(ctx, "/chunks/chart.js") // deduped

	rendered := hc.RenderHTML()
	wants := []string{
		`<link rel="dns-prefetch" href="https://cdn.example.com" data-fw-head>`,
		`<link rel="preconnect" href="https://api.example.com" data-fw-head>`,
		`<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin="anonymous" data-fw-head>`,
		`<link rel="modulepreload" href="/chunks/chart.js" data-fw-head>`,
	}
	for _, w := range wants {
		if !strings.Contains(rendered, w) {
			t.Errorf("RenderHTML() missing %q\ngot: %s", w, rendered)
		}
	}
	if len(hc.Snapshot()) != 4 {
		t.Fatalf("expected 4 deduplicated hints, got %d: %+v", len(hc.Snapshot()), hc.Snapshot())
	}
}

func TestPreloadRejectsUnsafeURLsAndHandlesNil(t *testing.T) {
	ctx, hc := head.WithHints(context.Background())

	unsafe := []string{
		"",
		"javascript:alert(1)",
		"JaVa\tScRiPt:alert(1)",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
	}
	for _, u := range unsafe {
		head.PreloadResource(ctx, u, head.AsScript)
		head.PreloadModule(ctx, u)
		head.PrefetchDNS(ctx, u)
		head.Preconnect(ctx, u, true)
	}
	if got := hc.Snapshot(); len(got) != 0 {
		t.Fatalf("expected all unsafe/empty URLs rejected, got %+v", got)
	}
	if got := hc.RenderHTML(); got != "" {
		t.Fatalf("expected empty HTML after rejecting unsafe URLs, got %q", got)
	}

	// Attribute escaping on safe URLs with special characters.
	head.PreloadResource(ctx, `/assets/a"b<c.js`, head.AsScript)
	rendered := hc.RenderHTML()
	if strings.Contains(rendered, `<c`) || strings.Contains(rendered, `"b`) {
		t.Fatalf("RenderHTML() failed to escape special chars: %s", rendered)
	}
	if !strings.Contains(rendered, `href="/assets/a&#34;b&lt;c.js"`) {
		t.Fatalf("RenderHTML() unexpected escaped href: %s", rendered)
	}

	// Nil collector and context without hints are safe no-ops.
	var nilHC *head.HintCollector
	nilHC.Add(head.ResourceHint{Rel: "preload", Href: "/x.js", As: head.AsScript})
	if nilHC.Snapshot() != nil || nilHC.RenderHTML() != "" {
		t.Fatal("nil HintCollector should return nil/empty")
	}
	if head.HintsFromContext(nil) != nil || head.HintsFromContext(context.Background()) != nil {
		t.Fatal("HintsFromContext without collector should return nil")
	}
	head.PreloadResource(context.Background(), "/a.js", head.AsScript)
	head.PreloadModule(context.Background(), "/a.js")
	head.PrefetchDNS(context.Background(), "https://cdn.example.com")
	head.Preconnect(context.Background(), "https://cdn.example.com", true)

	// Existing head.Preload directive builder remains untouched.
	c := head.NewCollector()
	c.Add(head.Preload("/fonts/inter.woff2", "font").(view.HeadDirective))
	if len(c.Snapshot().Preloads) != 1 {
		t.Fatalf("existing head.Preload broken: %+v", c.Snapshot().Preloads)
	}
}
