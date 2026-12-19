package head_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestDirectivesAndCollectorDeepestWins(t *testing.T) {
	c := head.NewCollector()

	// RootLayout
	c.Add(head.TitleTemplate("%s | MyApp").(view.HeadDirective))
	c.Add(head.Title("Home").(view.HeadDirective))
	c.Add(head.Meta("description", "Root desc").(view.HeadDirective))
	c.Add(head.Property("og:title", "Root OG").(view.HeadDirective))
	c.Add(head.Canonical("https://example.com/root").(view.HeadDirective))

	// NestedLayout
	c.Add(head.Meta("description", "Section desc").(view.HeadDirective))
	c.Add(head.Meta("robots", "index,follow").(view.HeadDirective))

	// Page (deepest wins)
	c.Add(head.Title("Pricing").(view.HeadDirective))
	c.Add(head.Property("og:title", "Pricing OG").(view.HeadDirective))
	c.Add(head.Canonical("https://example.com/pricing").(view.HeadDirective))
	c.Add(head.JSONLD(`{"@type":"WebPage","name":"Pricing</script><script>alert(1)</script>"}`).(view.HeadDirective))

	if got, want := c.ResolvedTitle(), "Pricing | MyApp"; got != want {
		t.Fatalf("ResolvedTitle() = %q, want %q", got, want)
	}

	snap := c.Snapshot()
	if got, want := snap.Title, "Pricing | MyApp"; got != want {
		t.Errorf("snap.Title = %q, want %q", got, want)
	}
	if got, want := snap.TitleTemplate, "%s | MyApp"; got != want {
		t.Errorf("snap.TitleTemplate = %q, want %q", got, want)
	}
	if got, want := snap.Meta["description"], "Section desc"; got != want {
		t.Errorf("snap.Meta[description] = %q, want %q", got, want)
	}
	if got, want := snap.Meta["robots"], "index,follow"; got != want {
		t.Errorf("snap.Meta[robots] = %q, want %q", got, want)
	}
	if got, want := snap.Property["og:title"], "Pricing OG"; got != want {
		t.Errorf("snap.Property[og:title] = %q, want %q", got, want)
	}
	if got, want := snap.Canonical, "https://example.com/pricing"; got != want {
		t.Errorf("snap.Canonical = %q, want %q", got, want)
	}
	if len(snap.JSONLD) != 1 {
		t.Fatalf("len(snap.JSONLD) = %d, want 1", len(snap.JSONLD))
	}
	if strings.Contains(snap.JSONLD[0], "</") {
		t.Errorf("JSONLD still contains unescaped </: %q", snap.JSONLD[0])
	}

	// Mutating Snapshot must not mutate Collector.
	snap.Meta["description"] = "mutated"
	snap.JSONLD[0] = "mutated"
	if got := c.Snapshot().Meta["description"]; got != "Section desc" {
		t.Errorf("Collector mutated via Snapshot: got %q", got)
	}

	rendered := c.RenderHTML()
	wants := []string{
		`<title data-fw-head>Pricing | MyApp</title>`,
		`<meta name="description" content="Section desc" data-fw-head>`,
		`<meta name="robots" content="index,follow" data-fw-head>`,
		`<meta property="og:title" content="Pricing OG" data-fw-head>`,
		`<link rel="canonical" href="https://example.com/pricing" data-fw-head>`,
		`<script type="application/ld+json" data-fw-head>{"@type":"WebPage","name":"Pricing\u003c/script\u003e\u003cscript\u003ealert(1)\u003c/script\u003e"}</script>`,
	}
	for _, w := range wants {
		if !strings.Contains(rendered, w) {
			t.Errorf("RenderHTML() missing %q\ngot: %s", w, rendered)
		}
	}
}

func TestBindTitleAndTemplate(t *testing.T) {
	sig := rx.New("Initial")
	c := head.NewCollector()
	c.Add(head.BindTitle(sig.Get).(view.HeadDirective))
	if got, want := c.ResolvedTitle(), "Initial"; got != want {
		t.Fatalf("ResolvedTitle() = %q, want %q", got, want)
	}

	sig.Set("Updated")
	c.Add(head.BindTitle(sig.Get).(view.HeadDirective))
	if got, want := c.ResolvedTitle(), "Updated"; got != want {
		t.Fatalf("ResolvedTitle() = %q, want %q", got, want)
	}

	// Nil getter should evaluate to empty string without panicking.
	c.Add(head.BindTitle(nil).(view.HeadDirective))
	if got := c.ResolvedTitle(); got != "" {
		t.Fatalf("ResolvedTitle() with nil getter = %q, want empty", got)
	}

	// Template without %s returns raw title.
	c.Add(head.TitleTemplate("StaticApp").(view.HeadDirective))
	c.Add(head.Title("Page").(view.HeadDirective))
	if got, want := c.ResolvedTitle(), "Page"; got != want {
		t.Fatalf("ResolvedTitle() = %q, want %q", got, want)
	}
}

func TestCanonicalSanitizationAndHTMLEscaping(t *testing.T) {
	c := head.NewCollector()
	c.Add(head.Canonical("javascript:alert(1)").(view.HeadDirective))
	if got, want := c.Snapshot().Canonical, "about:blank"; got != want {
		t.Fatalf("Canonical(javascript:) = %q, want %q", got, want)
	}

	c.Add(head.Title(`A & B <script>`).(view.HeadDirective))
	c.Add(head.Meta(`x"y`, `1 & "2"`).(view.HeadDirective))
	rendered := c.RenderHTML()
	if strings.Contains(rendered, "<script>alert") {
		t.Fatalf("RenderHTML() leaked unescaped script tag: %s", rendered)
	}
	if !strings.Contains(rendered, "<title data-fw-head>A &amp; B &lt;script&gt;</title>") {
		t.Fatalf("title not escaped: %s", rendered)
	}
	if !strings.Contains(rendered, `name="x&#34;y" content="1 &amp; &#34;2&#34;"`) {
		t.Fatalf("meta not escaped: %s", rendered)
	}
}

func TestCollectorEdgeCases(t *testing.T) {
	var nilCol *head.Collector
	nilCol.Add(head.Title("Ignored").(view.HeadDirective))
	if got := nilCol.ResolvedTitle(); got != "" {
		t.Errorf("nil Collector.ResolvedTitle() = %q, want empty", got)
	}
	if got := nilCol.RenderHTML(); got != "" {
		t.Errorf("nil Collector.RenderHTML() = %q, want empty", got)
	}
	if got := nilCol.Snapshot(); got.Title != "" || len(got.Meta) != 0 {
		t.Errorf("nil Collector.Snapshot() = %+v, want zero", got)
	}

	// Zero-value Collector is safe to use.
	var zero head.Collector
	zero.Add(head.Meta("", "ignored").(view.HeadDirective))
	zero.Add(head.Property("", "ignored").(view.HeadDirective))
	zero.Add(head.JSONLD("").(view.HeadDirective))
	zero.Add(head.Meta("author", "Alice").(view.HeadDirective))
	zero.Add(head.Property("og:type", "article").(view.HeadDirective))
	if got := zero.Snapshot().Meta["author"]; got != "Alice" {
		t.Errorf("zero Collector Meta[author] = %q, want Alice", got)
	}
	if got := zero.Snapshot().Property["og:type"]; got != "article" {
		t.Errorf("zero Collector Property[og:type] = %q, want article", got)
	}
}

func TestJSONLDDoubleEscapedScriptCommentBreakout(t *testing.T) {
	c := head.NewCollector()
	payload := "{\"comment\":\"<!-- <script>alert(1)</script>\",\"amp\":\"a&b\",\"sep\":\"\u2028\u2029\"}"
	d := head.JSONLD(payload).(view.HeadDirective)
	c.Add(d)

	snap := c.Snapshot()
	if len(snap.JSONLD) != 1 {
		t.Fatalf("len(snap.JSONLD) = %d, want 1", len(snap.JSONLD))
	}
	got := snap.JSONLD[0]
	if strings.ContainsAny(got, "<>&") {
		t.Fatalf("JSONLD contains unescaped HTML char: %q", got)
	}
	if strings.Contains(got, "\u2028") || strings.Contains(got, "\u2029") {
		t.Fatalf("JSONLD contains raw U+2028/U+2029: %q", got)
	}
	want := `{"comment":"\u003c!-- \u003cscript\u003ealert(1)\u003c/script\u003e","amp":"a\u0026b","sep":"\u2028\u2029"}`
	if got != want {
		t.Fatalf("JSONLD = %q, want %q", got, want)
	}

	rendered := c.RenderHTML()
	if !strings.Contains(rendered, `<script type="application/ld+json" data-fw-head>`+want+`</script>`) {
		t.Fatalf("RenderHTML() = %s, missing expected escaped JSON-LD", rendered)
	}
}

func TestPreloadAlternateAndRobots(t *testing.T) {
	c := head.NewCollector()

	c.Add(head.Robots("index, follow").(view.HeadDirective))
	c.Add(head.Preload("/fonts/inter.woff2", "font",
		head.WithCrossOrigin("anonymous"),
		head.WithPreloadType("font/woff2"),
		head.WithFetchPriority("high"),
	).(view.HeadDirective))
	// Deepest-wins update for same (href, as) preload.
	c.Add(head.Preload("/fonts/inter.woff2", "font",
		head.WithCrossOrigin("use-credentials"),
		head.WithPreloadType("font/woff2"),
		head.WithFetchPriority("low"),
	).(view.HeadDirective))
	// Unsafe preload URL sanitized via sanitize.URL.
	c.Add(head.Preload("javascript:alert(1)", "script").(view.HeadDirective))
	// Empty href ignored.
	c.Add(head.Preload("", "image").(view.HeadDirective))

	c.Add(head.Alternate("en", "https://example.com/en").(view.HeadDirective))
	c.Add(head.Alternate("es", "https://example.com/es").(view.HeadDirective))
	// Deepest-wins update for same hreflang.
	c.Add(head.Alternate("es", "https://example.com/es-mx").(view.HeadDirective))
	// Unsafe alternate URL sanitized.
	c.Add(head.Alternate("fr", "javascript:alert(2)").(view.HeadDirective))
	// Empty hreflang or href ignored.
	c.Add(head.Alternate("", "https://example.com/none").(view.HeadDirective))
	c.Add(head.Alternate("de", "").(view.HeadDirective))

	// Deepest-wins override for Robots.
	c.Add(head.Robots("noindex, nofollow").(view.HeadDirective))

	snap := c.Snapshot()
	if got := snap.Meta["robots"]; got != "noindex, nofollow" {
		t.Errorf("Meta[robots] = %q, want %q", got, "noindex, nofollow")
	}
	if len(snap.Preloads) != 2 {
		t.Fatalf("len(Preloads) = %d, want 2: %+v", len(snap.Preloads), snap.Preloads)
	}
	if snap.Preloads[0].Href != "/fonts/inter.woff2" || snap.Preloads[0].CrossOrigin != "use-credentials" || snap.Preloads[0].FetchPriority != "low" {
		t.Errorf("Preloads[0] = %+v", snap.Preloads[0])
	}
	if snap.Preloads[1].Href != "about:blank" || snap.Preloads[1].As != "script" {
		t.Errorf("Preloads[1] = %+v, want about:blank script", snap.Preloads[1])
	}
	if len(snap.Alternates) != 3 {
		t.Fatalf("len(Alternates) = %d, want 3: %+v", len(snap.Alternates), snap.Alternates)
	}
	if snap.Alternates[0] != (head.AlternateLink{Hreflang: "en", Href: "https://example.com/en"}) {
		t.Errorf("Alternates[0] = %+v", snap.Alternates[0])
	}
	if snap.Alternates[1] != (head.AlternateLink{Hreflang: "es", Href: "https://example.com/es-mx"}) {
		t.Errorf("Alternates[1] = %+v", snap.Alternates[1])
	}
	if snap.Alternates[2] != (head.AlternateLink{Hreflang: "fr", Href: "about:blank"}) {
		t.Errorf("Alternates[2] = %+v", snap.Alternates[2])
	}

	// Mutating Snapshot must not mutate Collector.
	snap.Preloads[0].Href = "mutated"
	snap.Alternates[0].Href = "mutated"
	if c.Snapshot().Preloads[0].Href != "/fonts/inter.woff2" || c.Snapshot().Alternates[0].Href != "https://example.com/en" {
		t.Error("Collector mutated via Snapshot")
	}

	rendered := c.RenderHTML()
	wants := []string{
		`<meta name="robots" content="noindex, nofollow" data-fw-head>`,
		`<link rel="preload" href="/fonts/inter.woff2" as="font" type="font/woff2" crossorigin="use-credentials" fetchpriority="low" data-fw-head>`,
		`<link rel="preload" href="about:blank" as="script" data-fw-head>`,
		`<link rel="alternate" hreflang="en" href="https://example.com/en" data-fw-head>`,
		`<link rel="alternate" hreflang="es" href="https://example.com/es-mx" data-fw-head>`,
		`<link rel="alternate" hreflang="fr" href="about:blank" data-fw-head>`,
	}
	for _, w := range wants {
		if !strings.Contains(rendered, w) {
			t.Errorf("RenderHTML() missing %q\ngot: %s", w, rendered)
		}
	}
}
