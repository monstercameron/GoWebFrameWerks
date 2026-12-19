//go:build !js || !wasm

package fuzzparsers_test

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func FuzzHeadMetadata(f *testing.F) {
	type seed struct {
		title   string
		tmpl    string
		metaVal string
		href    string
		as      string
		jsonld  string
	}
	seeds := []seed{
		{"Home", "%s | App", "Welcome", "https://example.com/a", "style", `{"@type":"WebPage","name":"Home"}`},
		{"<script>alert(1)</script>", "%s — Site", `"quoted" & <tag>`, "javascript:alert(1)", "script\x00anonymous", `{"x":"</script><script>alert(1)</script>"}`},
		{"", "", "", "vbscript:msgbox(1)", "font", "<!--\u2028\u2029-->"},
		{"Title", "%s %s", "line1\r\nUser-agent: *", "data:text/html,<script>", "fetch", `{"a":"b&c<d>e"}`},
		{"T", "Pre %s", "ok", "http://example.com/s.xml\r\nDisallow: /", "image", ""},
		{"日本語", "%s", "\x00\x1f\x7f\xff\xc0\xaf", "/relative/asset.css", "style", `{"u":"\u003c"}`},
		{"A", strings.Repeat("%s", 16), "v", "https://example.com/x?a=1&b=2", "document", `{"ok":true}`},
	}
	for _, s := range seeds {
		f.Add(s.title, s.tmpl, s.metaVal, s.href, s.as, s.jsonld)
	}

	f.Fuzz(func(t *testing.T, title, tmpl, metaVal, href, as, jsonld string) {
		title = clampString(title, 256)
		tmpl = clampString(tmpl, 128)
		metaVal = clampString(metaVal, 256)
		href = clampString(href, 256)
		as = clampString(as, 64)
		jsonld = clampString(jsonld, 512)

		// 1. Collector directives + RenderHTML invariants.
		c := head.NewCollector()
		c.Add(head.TitleTemplate(tmpl).(view.HeadDirective))
		c.Add(head.Title(title).(view.HeadDirective))
		c.Add(head.Meta("description", metaVal).(view.HeadDirective))
		c.Add(head.Property("og:title", metaVal).(view.HeadDirective))
		c.Add(head.Robots(metaVal).(view.HeadDirective))
		c.Add(head.Canonical(href).(view.HeadDirective))
		c.Add(head.Preload(href, as,
			head.WithCrossOrigin(metaVal),
			head.WithPreloadType(as),
			head.WithFetchPriority(as),
		).(view.HeadDirective))
		c.Add(head.Alternate("en", href).(view.HeadDirective))
		c.Add(head.JSONLD(jsonld).(view.HeadDirective))

		snap := c.Snapshot()
		rendered := c.RenderHTML()

		// Property 1: JSONLD escaping is idempotent and strips raw HTML/JS breakouts.
		for _, raw := range snap.JSONLD {
			if strings.ContainsAny(raw, "<>&") {
				t.Fatalf("JSONLD leaked raw HTML delimiter: %q (from %q)", raw, jsonld)
			}
			if strings.Contains(raw, "\u2028") || strings.Contains(raw, "\u2029") {
				t.Fatalf("JSONLD leaked raw line separator: %q", raw)
			}
			c2 := head.NewCollector()
			c2.Add(head.JSONLD(raw).(view.HeadDirective))
			if got := c2.Snapshot().JSONLD[0]; got != raw {
				t.Fatalf("JSONLD escaping not idempotent: got %q, want %q", got, raw)
			}
		}

		// Property 2: closing </script> count matches emitted JSONLD blocks exactly.
		if got, want := strings.Count(strings.ToLower(rendered), "</script>"), len(snap.JSONLD); got != want {
			t.Fatalf("closing </script> count got %d, want %d in %q", got, want, rendered)
		}

		// Property 3: NUL bytes in preload fields never smuggle extra attributes.
		for _, p := range snap.Preloads {
			if strings.ContainsRune(p.As, '\x00') ||
				strings.ContainsRune(p.CrossOrigin, '\x00') ||
				strings.ContainsRune(p.Type, '\x00') ||
				strings.ContainsRune(p.FetchPriority, '\x00') {
				t.Fatalf("preload link retained NUL byte: %+v", p)
			}
		}

		// Property 4: rendered canonical/preload/alternate href never retains unsafe schemes.
		lowerHref := strings.ToLower(strings.TrimSpace(snap.Canonical))
		if strings.HasPrefix(lowerHref, "javascript:") ||
			strings.HasPrefix(lowerHref, "vbscript:") ||
			strings.HasPrefix(lowerHref, "data:") {
			t.Fatalf("Canonical retained unsafe scheme: %q", snap.Canonical)
		}

		// Property 5: linear output size bound relative to inputs.
		// metaVal appears in meta, property, robots, and preload crossorigin (4x);
		// href appears in canonical, preload, and alternate (3x);
		// as appears in preload as, type, and fetchpriority (3x).
		// html.EscapeString expands up to 5x and escapeJSONLD up to 6x per byte.
		titleMax := len(tmpl) + len(tmpl)*len(title)
		maxRendered := titleMax*5 + len(metaVal)*5*4 + len(href)*5*3 + len(as)*5*3 + len(jsonld)*6 + 1024
		if len(rendered) > maxRendered {
			t.Fatalf("RenderHTML size bound exceeded: got %d, want <= %d", len(rendered), maxRendered)
		}

		// Property 6: HintCollector deduplicates and omits unsafe URLs.
		ctx, hc := head.WithHints(context.Background())
		head.PreloadResource(ctx, href, head.PreloadAs(as))
		head.PreloadResource(ctx, href, head.PreloadAs(as))
		if len(hc.Snapshot()) > 1 {
			t.Fatalf("HintCollector failed to deduplicate identical (rel, href): got %d", len(hc.Snapshot()))
		}
		if got := hc.RenderHTML(); strings.Contains(strings.ToLower(got), "javascript:") {
			t.Fatalf("HintCollector emitted javascript: URL: %q", got)
		}

		// Property 7: RobotsTxtHandler emits only allowed directives and no control bytes.
		robotsH := head.RobotsTxtHandler([]head.RobotsRule{{
			UserAgent: metaVal,
			Allow:     []string{href},
			Disallow:  []string{title},
		}}, href)
		rRec := httptest.NewRecorder()
		robotsH.ServeHTTP(rRec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
		rBody := rRec.Body.String()
		for i := 0; i < len(rBody); i++ {
			b := rBody[i]
			if b != '\n' && (b < 0x20 || b == 0x7f) {
				t.Fatalf("robots.txt leaked control byte 0x%02x in %q", b, rBody)
			}
		}
		for _, line := range strings.Split(rBody, "\n") {
			if line == "" {
				continue
			}
			if !strings.HasPrefix(line, "User-agent: ") &&
				!strings.HasPrefix(line, "Allow: ") &&
				!strings.HasPrefix(line, "Disallow: ") &&
				!strings.HasPrefix(line, "Crawl-delay: ") &&
				!strings.HasPrefix(line, "Sitemap: ") {
				t.Fatalf("robots.txt injected unexpected line: %q", line)
			}
		}

		// Property 8: SitemapHandler always produces valid XML with only http(s) locs.
		sitemapH := head.SitemapHandler(func(_ *http.Request) []head.SitemapEntry {
			return []head.SitemapEntry{{
				URL:        href,
				LastMod:    metaVal,
				ChangeFreq: as,
				Priority:   0.5,
			}}
		})
		sRec := httptest.NewRecorder()
		sitemapH.ServeHTTP(sRec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
		if sRec.Code != http.StatusOK {
			t.Fatalf("SitemapHandler status got %d, want 200", sRec.Code)
		}
		var doc struct {
			XMLName xml.Name `xml:"urlset"`
			URLs    []struct {
				Loc string `xml:"loc"`
			} `xml:"url"`
		}
		if err := xml.Unmarshal(sRec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("SitemapHandler emitted invalid XML: %v\nbody: %q", err, sRec.Body.String())
		}
		for _, u := range doc.URLs {
			lower := strings.ToLower(u.Loc)
			if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
				t.Fatalf("SitemapHandler emitted non-http(s) loc: %q", u.Loc)
			}
		}
	})
}

func TestHeadMetadataPropertiesAndBounds(t *testing.T) {
	t.Run("preload NUL bytes cannot smuggle crossorigin attribute", func(t *testing.T) {
		c := head.NewCollector()
		c.Add(head.Preload("/app.css", "style\x00anonymous\x00text/css\x00high").(view.HeadDirective))
		snap := c.Snapshot()
		if len(snap.Preloads) != 1 {
			t.Fatalf("len(Preloads) got %d, want 1", len(snap.Preloads))
		}
		p := snap.Preloads[0]
		if p.CrossOrigin != "" || p.Type != "" || p.FetchPriority != "" {
			t.Errorf("NUL bytes smuggled preload attributes: got %+v", p)
		}
		if got := c.RenderHTML(); strings.Contains(got, "crossorigin=") {
			t.Errorf("RenderHTML emitted smuggled crossorigin attribute: %q", got)
		}
	})

	t.Run("title template resolves cleanly and escapes HTML", func(t *testing.T) {
		c := head.NewCollector()
		c.Add(head.TitleTemplate("%s | <App>").(view.HeadDirective))
		c.Add(head.Title("A & B").(view.HeadDirective))
		got := c.RenderHTML()
		want := "<title data-fw-head>A &amp; B | &lt;App&gt;</title>"
		if got != want {
			t.Errorf("RenderHTML() got %q, want %q", got, want)
		}
	})

	t.Run("SitemapHandler rejects non-http schemes", func(t *testing.T) {
		h := head.SitemapHandler(func(_ *http.Request) []head.SitemapEntry {
			return []head.SitemapEntry{
				{URL: "javascript:alert(1)"},
				{URL: "ftp://example.com/a"},
				{URL: "/relative"},
				{URL: "https://example.com/ok"},
			}
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
		var doc struct {
			URLs []struct {
				Loc string `xml:"loc"`
			} `xml:"url"`
		}
		if err := xml.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("xml.Unmarshal failed: %v", err)
		}
		if len(doc.URLs) != 1 || doc.URLs[0].Loc != "https://example.com/ok" {
			t.Errorf("got URLs %+v, want [{Loc:https://example.com/ok}]", doc.URLs)
		}
	})

	t.Run("JSONLD double-escaping is idempotent", func(t *testing.T) {
		payload := `{"x":"</script>&\u2028\u2029"}`
		c1 := head.NewCollector()
		c1.Add(head.JSONLD(payload).(view.HeadDirective))
		once := c1.Snapshot().JSONLD[0]

		c2 := head.NewCollector()
		c2.Add(head.JSONLD(once).(view.HeadDirective))
		twice := c2.Snapshot().JSONLD[0]

		if once != twice {
			t.Errorf("JSONLD not idempotent: once=%q twice=%q", once, twice)
		}
	})

	t.Run("HintCollector ignores unsafe URLs and deduplicates by rel+href", func(t *testing.T) {
		ctx, hc := head.WithHints(context.Background())
		head.PreloadResource(ctx, "javascript:alert(1)", head.AsScript)
		head.PreloadResource(ctx, "/app.wasm", head.AsFetch)
		head.PreloadResource(ctx, "/app.wasm", head.AsFetch)
		snaps := hc.Snapshot()
		if len(snaps) != 1 {
			t.Fatalf("len(Snapshot) got %d, want 1 (%+v)", len(snaps), snaps)
		}
		if snaps[0].CrossOrigin != "anonymous" {
			t.Errorf("fetch preload CrossOrigin got %q, want \"anonymous\"", snaps[0].CrossOrigin)
		}
	})
}
