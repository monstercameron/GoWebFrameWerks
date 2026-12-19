//go:build !js || !wasm

package i18nhead

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestHeadPerLocaleLayoutPageOverride(t *testing.T) {
	bundle := newMultiLocaleBundle()
	mux := router.New()
	mux.Layout(func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		loc := i18n.Locale(ctx)(rx.Untracked())
		orgLD, _ := json.Marshal(map[string]string{
			"@context": "https://schema.org",
			"@type":    "Organization",
			"name":     i18n.T(ctx, "site.name"),
		})
		return h.Div(
			head.TitleTemplate("%s | "+i18n.T(ctx, "site.name")),
			head.Robots("index, follow"),
			head.Meta("description", "layout-desc-"+loc),
			head.Alternate("en", "https://example.com/en/guide"),
			head.Alternate("ar", "https://example.com/ar/guide"),
			head.Alternate("x-default", "https://example.com/en/guide"),
			head.JSONLD(string(orgLD)),
			outlet,
		)
	}, func(r *router.Mux) {
		r.Handle("/{locale}/guide", func(ctx context.Context, _ *router.Context) h.Node {
			loc := i18n.Locale(ctx)(rx.Untracked())
			artLD, _ := json.Marshal(map[string]string{
				"@context": "https://schema.org",
				"@type":    "Article",
				"headline": i18n.T(ctx, "page.title"),
				"inLang":   loc,
			})
			return h.Main(
				head.BindTitle(i18n.BindT(ctx, "page.title")),
				head.Meta("description", i18n.T(ctx, "page.desc", i18n.Str("user", "Grace"))),
				head.Property("og:title", i18n.T(ctx, "page.title")),
				head.Property("og:locale", i18n.T(ctx, "og.locale")),
				head.Canonical("https://example.com/"+loc+"/guide?ref=ssr&v=1"),
				// Deepest-wins override for current locale alternate link.
				head.Alternate(loc, "https://example.com/"+loc+"/guide?canonical=1&v=2"),
				head.JSONLD(string(artLD)),
				h.H1(h.T(i18n.T(ctx, "page.title"))),
			)
		})
	})

	a := app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "fr", "ar", "ja"},
		Bundle:        bundle,
	}))

	cases := []struct {
		locale   string
		dir      string
		title    string
		desc     string
		ogLocale string
		site     string
		headline string
	}{
		{"en", "ltr", "Dashboard | NorthStar", "English summary for Grace", "en_US", "NorthStar", "Dashboard"},
		{"fr", "ltr", "Tableau | EtoileNord", "Resume francais pour Grace", "fr_FR", "EtoileNord", "Tableau"},
		{"ar", "rtl", "لوحة التحكم | نجم الشمال", "ملخص عربي لـ Grace", "ar_EG", "نجم الشمال", "لوحة التحكم"},
		{"ja", "ltr", "ダッシュボード | 北極星", "Grace向けの日本語概要", "ja_JP", "北極星", "ダッシュボード"},
	}

	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/"+tc.locale+"/guide", nil)
			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Fatalf("RenderToString error = %v", err)
			}
			gotDir, _ := extractTagAttr(t, res.HTML, "html", "dir")
			if gotDir != tc.dir {
				t.Errorf("html dir got %q, want %q", gotDir, tc.dir)
			}
			wants := []string{
				"<title data-fw-head>" + html.EscapeString(tc.title) + "</title>",
				`<meta name="robots" content="index, follow" data-fw-head>`,
				`<meta name="description" content="` + html.EscapeString(tc.desc) + `" data-fw-head>`,
				`<meta property="og:title" content="` + html.EscapeString(tc.headline) + `" data-fw-head>`,
				`<meta property="og:locale" content="` + tc.ogLocale + `" data-fw-head>`,
				`<link rel="canonical" href="https://example.com/` + tc.locale + `/guide?ref=ssr&amp;v=1" data-fw-head>`,
				`<link rel="alternate" hreflang="` + tc.locale + `" href="https://example.com/` + tc.locale + `/guide?canonical=1&amp;v=2" data-fw-head>`,
				`<link rel="alternate" hreflang="x-default" href="https://example.com/en/guide" data-fw-head>`,
			}
			for _, w := range wants {
				if !strings.Contains(res.HTML, w) {
					t.Errorf("missing %q in HTML:\n%s", w, res.HTML)
				}
			}
			if strings.Contains(res.HTML, "layout-desc-"+tc.locale) {
				t.Errorf("layout description was not overridden by page: %s", res.HTML)
			}

			// Both layout Organization and page Article JSON-LD blocks must survive.
			blocks := extractAllJSONLD(t, res.HTML)
			if len(blocks) != 2 {
				t.Fatalf("JSON-LD block count got %d, want 2", len(blocks))
			}
			var org, art map[string]string
			if err := json.Unmarshal([]byte(blocks[0]), &org); err != nil {
				t.Fatalf("unmarshal org JSON-LD: %v", err)
			}
			if err := json.Unmarshal([]byte(blocks[1]), &art); err != nil {
				t.Fatalf("unmarshal article JSON-LD: %v", err)
			}
			if org["@type"] != "Organization" || org["name"] != tc.site {
				t.Errorf("org JSON-LD got %v, want name=%q", org, tc.site)
			}
			if art["@type"] != "Article" || art["headline"] != tc.headline || art["inLang"] != tc.locale {
				t.Errorf("article JSON-LD got %v, want headline=%q inLang=%q", art, tc.headline, tc.locale)
			}
		})
	}
}

func TestHeadEscapingPerLocaleXSSAndUnicode(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"title": `News </title><script>alert(1)</script> & "Quotes"`,
		"desc":  `Safe " onload="alert(1)" <tag> & 'apos'`,
		"ld":    "Break </script><script>evil()</script> & \u2028 line \u2029 para 🚀",
	})
	b.AddMessages("ar", map[string]string{
		"title": "أخبار </title><script>alert('ar')</script> & \"اقتباس\"",
		"desc":  "وصف \" onload=\"alert(2)\" <عنصر> & مرحبا",
		"ld":    "نص </script><script>evil()</script> & عربي \u2028 \u2029",
	})

	mux := router.New()
	mux.Handle("/{locale}/xss", func(ctx context.Context, _ *router.Context) h.Node {
		loc := i18n.Locale(ctx)(rx.Untracked())
		ld, _ := json.Marshal(map[string]string{
			"@context": "https://schema.org",
			"name":     i18n.T(ctx, "ld"),
			"lang":     loc,
		})
		return h.Main(
			head.TitleTemplate("%s — Site"),
			head.Title(i18n.T(ctx, "title")),
			head.Meta("description", i18n.T(ctx, "desc")),
			head.Canonical("javascript:alert(1)"),
			head.Alternate("x-evil", "vbscript:msgbox(1)"),
			head.Alternate("en-US", "https://example.com/en?a=1&b=2"),
			head.Alternate("ar-EG", "https://example.com/ar?a=1&b=2"),
			head.JSONLD(string(ld)),
			h.P(h.T(i18n.T(ctx, "title"))),
		)
	})

	a := app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "ar"},
		Bundle:        b,
	}))

	for _, tc := range []struct {
		locale string
		wantLD string
	}{
		{"en", "Break </script><script>evil()</script> & \u2028 line \u2029 para 🚀"},
		{"ar", "نص </script><script>evil()</script> & عربي \u2028 \u2029"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/"+tc.locale+"/xss", nil)
			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Fatalf("RenderToString error = %v", err)
			}
			for _, forbidden := range []string{
				"<script>alert(",
				"<script>evil()",
				`onload="alert(`,
				"javascript:alert",
				"vbscript:msgbox",
				"\u2028",
				"\u2029",
			} {
				if strings.Contains(res.HTML, forbidden) {
					t.Errorf("forbidden unescaped sequence %q found in HTML:\n%s", forbidden, res.HTML)
				}
			}
			// head.Canonical and head.Alternate sanitize unsafe schemes to "about:blank".
			if !strings.Contains(res.HTML, `<link rel="canonical" href="about:blank" data-fw-head>`) {
				t.Errorf("expected unsafe javascript: canonical neutralized to about:blank: %s", res.HTML)
			}
			if !strings.Contains(res.HTML, `<link rel="alternate" hreflang="x-evil" href="about:blank" data-fw-head>`) {
				t.Errorf("expected unsafe vbscript: alternate neutralized to about:blank: %s", res.HTML)
			}
			if !strings.Contains(res.HTML, `hreflang="en-US" href="https://example.com/en?a=1&amp;b=2"`) {
				t.Errorf("missing escaped en-US alternate query string in HTML: %s", res.HTML)
			}
			if !strings.Contains(res.HTML, `hreflang="ar-EG" href="https://example.com/ar?a=1&amp;b=2"`) {
				t.Errorf("missing escaped ar-EG alternate query string in HTML: %s", res.HTML)
			}
			blocks := extractAllJSONLD(t, res.HTML)
			if len(blocks) != 1 {
				t.Fatalf("JSON-LD block count got %d, want 1", len(blocks))
			}
			if strings.Contains(blocks[0], "<") || strings.Contains(blocks[0], ">") || strings.Contains(blocks[0], "&") {
				t.Errorf("JSON-LD contains raw HTML-sensitive chars: %s", blocks[0])
			}
			var decoded map[string]string
			if err := json.Unmarshal([]byte(blocks[0]), &decoded); err != nil {
				t.Fatalf("JSON-LD invalid JSON: %v\nraw: %s", err, blocks[0])
			}
			if decoded["name"] != tc.wantLD {
				t.Errorf("JSON-LD name got %q, want %q", decoded["name"], tc.wantLD)
			}
		})
	}
}

func TestBootJSONLocaleAndEscaping(t *testing.T) {
	mux := router.New()
	mux.Handle("/{locale}/items/{slug}", router.Loaded(
		func(_ context.Context, _ *router.Context) (map[string]string, error) {
			return map[string]string{
				"note": "</script><script>alert(1)</script> & \u2028 \u2029 مرحبا",
			}, nil
		},
		func(_ context.Context, _ *router.Context, _ rx.Read[map[string]string]) h.Node {
			return h.Main(h.T("ok"))
		},
	))
	a := app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "ar"},
	}))

	req := httptest.NewRequest(http.MethodGet, "/ar/items/a%3Cb%3E%26c", nil)
	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString error = %v", err)
	}
	rawBoot, ok := extractElementText(t, res.HTML, `<script type="application/json" id="__fw_boot">`, `</script>`)
	if !ok {
		t.Fatalf("missing __fw_boot in HTML")
	}
	for _, forbidden := range []string{"<", ">", "&", "\u2028", "\u2029"} {
		if strings.Contains(rawBoot, forbidden) {
			t.Errorf("__fw_boot contains unescaped %q: %s", forbidden, rawBoot)
		}
	}
	bp := extractBootJSON(t, res.HTML)
	if bp.Locale != "ar" {
		t.Errorf("boot.locale got %q, want %q", bp.Locale, "ar")
	}
	lang, _ := extractTagAttr(t, res.HTML, "html", "lang")
	if lang != bp.Locale {
		t.Errorf("html lang got %q, want boot.locale %q", lang, bp.Locale)
	}
}

func TestLocalizedSitemapIntegration(t *testing.T) {
	h := head.SitemapHandler(func(*http.Request) []head.SitemapEntry {
		return []head.SitemapEntry{
			{URL: "https://example.com/en/guide?a=1&b=2", Priority: 1.0},
			{URL: "https://example.com/ar/guide?lang=ar&ref=seo", Priority: 0.8},
			{URL: "javascript:alert(1)", Priority: 0.5},
		}
	})
	rec := serveGET(h, "/sitemap.xml", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status got %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "javascript:") {
		t.Errorf("sitemap leaked unsafe URL: %s", body)
	}
	var doc struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("sitemap XML unmarshal failed: %v\nbody: %s", err, body)
	}
	if len(doc.URLs) != 2 {
		t.Fatalf("sitemap URL count got %d, want 2", len(doc.URLs))
	}
	if doc.URLs[0].Loc != "https://example.com/en/guide?a=1&b=2" {
		t.Errorf("url[0] got %q, want %q", doc.URLs[0].Loc, "https://example.com/en/guide?a=1&b=2")
	}
	if doc.URLs[1].Loc != "https://example.com/ar/guide?lang=ar&ref=seo" {
		t.Errorf("url[1] got %q, want %q", doc.URLs[1].Loc, "https://example.com/ar/guide?lang=ar&ref=seo")
	}
}
