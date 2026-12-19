//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestIslandTriggerModesAndAttributes(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name        string
		trigger     IslandTrigger
		wantTrigger string
		props       string
	}{
		{"hero-counter", IslandLoad, "load", "initial=1"},
		{"lazy-chart", IslandVisible, "visible", "series=cpu"},
		{"idle-widget", IslandIdle, "idle", "mode=compact"},
		{"search-box", IslandInteraction, "interaction", "placeholder=Search"},
		{"default-empty", IslandTrigger(""), "load", ""},
		{"default-unknown", IslandTrigger("bogus"), "load", "x=1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := Island(tc.name, tc.trigger, tc.props, h.Span(h.T("SSR fallback")))
			htmlOut := RenderNodeSSR(ctx, node, nil, nil, nil)

			wantOpen := `<div data-fw-island="` + tc.name + `" data-fw-island-trigger="` + tc.wantTrigger + `" data-fw-island-props="` + tc.props + `">`
			if !strings.HasPrefix(htmlOut, wantOpen) {
				t.Fatalf("unexpected island open tag:\ngot:  %s\nwant prefix: %s", htmlOut, wantOpen)
			}
			if !strings.HasSuffix(htmlOut, `<span>SSR fallback</span></div>`) {
				t.Fatalf("unexpected island inner/close HTML: %s", htmlOut)
			}
		})
	}

	nilContentHTML := RenderIslandSSR(ctx, "empty.island_1", IslandIdle, "", nil)
	wantEmpty := `<div data-fw-island="empty.island_1" data-fw-island-trigger="idle" data-fw-island-props=""></div>`
	if nilContentHTML != wantEmpty {
		t.Fatalf("nil ssrContent HTML = %q, want %q", nilContentHTML, wantEmpty)
	}
}

func TestIslandNameValidationAndPropsCap(t *testing.T) {
	validNames := []string{
		"a",
		"counter",
		"nav-bar",
		"user_profile",
		"widget.v2",
		"A1._-z9",
		strings.Repeat("x", MaxIslandNameLength),
	}
	for _, name := range validNames {
		if !IsValidIslandName(name) {
			t.Errorf("IsValidIslandName(%q) = false, want true", name)
		}
	}

	invalidNames := []string{
		"",
		"bad name",
		"a/b",
		"a:b",
		`bad"quote`,
		"<script>",
		"island$1",
		strings.Repeat("x", MaxIslandNameLength+1),
	}
	for _, name := range invalidNames {
		if IsValidIslandName(name) {
			t.Errorf("IsValidIslandName(%q) = true, want false", name)
		}
		out := RenderIslandSSR(context.Background(), name, IslandLoad, "p=1", h.P(h.T("Static SEO")))
		if strings.Contains(out, IslandAttrName) {
			t.Errorf("Island(%q) leaked %s attribute: %s", name, IslandAttrName, out)
		}
		if out != "<p>Static SEO</p>" {
			t.Errorf("Island(%q) = %q, want %q", name, out, "<p>Static SEO</p>")
		}
		if emptyOut := RenderIslandSSR(context.Background(), name, IslandLoad, "p=1", nil); emptyOut != "" {
			t.Errorf("Island(%q, nil) = %q, want empty", name, emptyOut)
		}
	}

	// Oversized props with a 4-byte UTF-8 emoji straddling MaxIslandPropsBytes must truncate cleanly.
	prefix := strings.Repeat("a", MaxIslandPropsBytes-2)
	oversized := prefix + "🚀tail"
	htmlOut := RenderIslandSSR(context.Background(), "capped", IslandLoad, oversized, h.Span(h.T("ok")))
	discovered := DiscoverIslands(htmlOut)
	if len(discovered) != 1 {
		t.Fatalf("DiscoverIslands count = %d, want 1", len(discovered))
	}
	gotProps := discovered[0].Props
	if len(gotProps) > MaxIslandPropsBytes {
		t.Fatalf("capped props len = %d > MaxIslandPropsBytes (%d)", len(gotProps), MaxIslandPropsBytes)
	}
	if !utf8.ValidString(gotProps) {
		t.Fatalf("capped props is not valid UTF-8")
	}
	if gotProps != prefix {
		t.Fatalf("capped props len = %d, want %d (clean UTF-8 boundary before split rune)", len(gotProps), len(prefix))
	}

	// Attribute escaping for XSS payloads in props.
	xssProps := `{"title":"</script><img src=x onerror=alert(1)> & 'quote'"}`
	escapedHTML := RenderIslandSSR(context.Background(), "xss-check", IslandInteraction, xssProps, h.Span(h.T("safe")))
	if strings.Contains(escapedHTML, "<img") || strings.Contains(escapedHTML, "</script>") {
		t.Fatalf("unescaped payload leaked into SSR HTML: %s", escapedHTML)
	}
	roundTrip := DiscoverIslands(escapedHTML)
	if len(roundTrip) != 1 || roundTrip[0].Props != xssProps {
		t.Fatalf("DiscoverIslands round-trip = %+v, want props %q", roundTrip, xssProps)
	}
}

func TestIslandRegistry(t *testing.T) {
	var nilReg *IslandRegistry
	nilReg.Register("counter", func(context.Context, string) h.Node { return h.None() })
	if nilReg.Has("counter") {
		t.Fatal("nil registry Has() returned true")
	}
	if _, ok := nilReg.Lookup("counter"); ok {
		t.Fatal("nil registry Lookup() returned true")
	}
	if names := nilReg.Names(); len(names) != 0 {
		t.Fatalf("nil registry Names() = %v, want empty", names)
	}

	reg := NewIslandRegistry()
	if len(reg.Names()) != 0 {
		t.Fatalf("new registry Names() = %v, want empty", reg.Names())
	}

	reg.Register("", func(context.Context, string) h.Node { return h.None() })
	reg.Register("bad name", func(context.Context, string) h.Node { return h.None() })
	reg.Register("nil-fn", nil)
	if len(reg.Names()) != 0 {
		t.Fatalf("invalid registrations modified Names(): %v", reg.Names())
	}

	reg.Register("zeta.widget", func(_ context.Context, props string) h.Node {
		return h.Div(h.T("zeta:" + props))
	})
	reg.Register("alpha-card", func(_ context.Context, props string) h.Node {
		return h.Div(h.T("alpha:" + props))
	})
	reg.Register("alpha-card", func(_ context.Context, props string) h.Node {
		return h.Div(h.T("alpha2:" + props))
	})

	if !reg.Has("alpha-card") || !reg.Has("zeta.widget") {
		t.Fatal("expected registered islands to report Has=true")
	}
	if reg.Has("missing") || reg.Has("bad name") {
		t.Fatal("unexpected Has=true for unregistered or invalid island")
	}

	names := reg.Names()
	if len(names) != 2 || names[0] != "alpha-card" || names[1] != "zeta.widget" {
		t.Fatalf("Names() = %v, want [alpha-card zeta.widget]", names)
	}

	fn, ok := reg.Lookup("alpha-card")
	if !ok || fn == nil {
		t.Fatal("Lookup(alpha-card) failed")
	}
	rendered := RenderNodeSSR(context.Background(), fn(context.Background(), "v2"), nil, nil, nil)
	if rendered != "<div>alpha2:v2</div>" {
		t.Fatalf("updated alpha-card rendered %q, want %q", rendered, "<div>alpha2:v2</div>")
	}

	// Verify concurrent reads/writes under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := "worker.item"
			if idx%2 == 0 {
				reg.Register(name, func(context.Context, string) h.Node { return h.None() })
			} else {
				_ = reg.Has(name)
				_, _ = reg.Lookup(name)
				_ = reg.Names()
			}
		}(i)
	}
	wg.Wait()
}

func TestIslandFullDocumentSSRAndDiscovery(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(42)
		cardStyle := css.Style(css.Padding("12px"))
		return h.Main(
			head.Title("Islands Demo"),
			h.Article(
				h.H1(h.T("Static SEO Headline")),
				h.P(h.T("Zero Wasm hydration needed for this static article.")),
			),
			Island("counter", IslandLoad, "start=42",
				h.Div(cardStyle, h.Span(h.TestID("count"), h.TextInt(count.Get))),
			),
			Island("analytics.chart", IslandVisible, "range=7d&tz=UTC",
				h.Div(h.T("Chart SSR preview")),
			),
			Island("feedback-drawer", IslandIdle, "theme=dark",
				h.Button(h.T("Send Feedback")),
			),
			Island("search_input", IslandInteraction, "min=2",
				h.Input(h.Type("search"), h.Placeholder("Search docs")),
			),
		)
	})

	a := New(mux, WithBuildHash("island-v1"))
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Status)
	}

	for _, want := range []string{
		`<title data-fw-head>Islands Demo</title>`,
		`<h1>Static SEO Headline</h1>`,
		`<p>Zero Wasm hydration needed for this static article.</p>`,
		`data-fw-island="counter"`,
		`data-fw-island-trigger="load"`,
		`data-fw-island-props="start=42"`,
		`data-fw-island="analytics.chart"`,
		`data-fw-island-trigger="visible"`,
		`data-fw-island-props="range=7d&amp;tz=UTC"`,
		`data-fw-island="feedback-drawer"`,
		`data-fw-island-trigger="idle"`,
		`data-fw-island="search_input"`,
		`data-fw-island-trigger="interaction"`,
	} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("SSR document missing %q:\n%s", want, res.HTML)
		}
	}

	// Ensure static article markup outside islands carries zero data-fw markers.
	articleStart := strings.Index(res.HTML, "<article>")
	articleEnd := strings.Index(res.HTML, "</article>")
	if articleStart < 0 || articleEnd <= articleStart {
		t.Fatalf("missing <article> block in HTML: %s", res.HTML)
	}
	articleHTML := res.HTML[articleStart:articleEnd]
	if strings.Contains(articleHTML, "data-fw") {
		t.Fatalf("static article unexpectedly emitted data-fw attributes: %s", articleHTML)
	}

	// Verify Strict CSP delivery and zero inline event/script injection from Island.
	rec := httptest.NewRecorder()
	a.Handler(WithSSRMode(SSRBuffered)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Handler status = %d, want 200", rec.Code)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp == "" {
		t.Fatal("missing Content-Security-Policy header")
	}

	discovered := DiscoverIslands(res.HTML)
	if len(discovered) != 4 {
		t.Fatalf("DiscoverIslands count = %d, want 4: %+v", len(discovered), discovered)
	}
	wantDiscovered := []DiscoveredIsland{
		{Name: "counter", Trigger: IslandLoad, Props: "start=42"},
		{Name: "analytics.chart", Trigger: IslandVisible, Props: "range=7d&tz=UTC"},
		{Name: "feedback-drawer", Trigger: IslandIdle, Props: "theme=dark"},
		{Name: "search_input", Trigger: IslandInteraction, Props: "min=2"},
	}
	for i, w := range wantDiscovered {
		if discovered[i] != w {
			t.Errorf("discovered[%d] = %+v, want %+v", i, discovered[i], w)
		}
	}

	// DiscoverIslands must ignore HTML comments and invalid island names in raw HTML.
	noisy := `<!-- <div data-fw-island="commented" data-fw-island-trigger="idle"></div> -->` +
		`<div data-fw-island="bad name" data-fw-island-trigger="load"></div>` +
		`<section data-fw-island='quoted.one' data-fw-island-trigger='visible' data-fw-island-props='a &amp; b'></section>`
	parsed := DiscoverIslands(noisy)
	if len(parsed) != 1 || parsed[0] != (DiscoveredIsland{Name: "quoted.one", Trigger: IslandVisible, Props: "a & b"}) {
		t.Fatalf("DiscoverIslands(noisy) = %+v", parsed)
	}
}

func TestIslandMountNativeNoop(t *testing.T) {
	reg := NewIslandRegistry()
	reg.Register("counter", func(context.Context, string) h.Node { return h.Div() })

	if dispose := MountIslands(nil, nil); dispose != nil {
		dispose()
		dispose()
	} else {
		t.Fatal("MountIslands(nil, nil) returned nil dispose")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if dispose := MountIslands(canceledCtx, reg); dispose != nil {
		dispose()
	} else {
		t.Fatal("MountIslands(canceledCtx) returned nil dispose")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	dispose := MountIslands(ctx, reg)
	if dispose == nil {
		t.Fatal("MountIslands(ctx, reg) returned nil dispose")
	}
	dispose()
	dispose()

	if owner.Disposed() {
		t.Fatal("MountIslands dispose() unexpectedly disposed caller root owner")
	}

	owner.Dispose()
	if d2 := MountIslands(ctx, reg); d2 != nil {
		d2()
	} else {
		t.Fatal("MountIslands with disposed owner returned nil dispose")
	}
}
