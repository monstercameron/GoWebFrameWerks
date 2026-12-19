//go:build !js || !wasm

package i18nhead

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func FuzzHeadAndI18nSSREscaping(f *testing.F) {
	f.Add("ar", "لوحة التحكم", "وصف عربي", "https://example.com/ar?a=1&b=2", "</script><script>alert(1)</script> & \u2028 \u2029")
	f.Add("en", `Title </title><script>x()</script>`, `" onload="alert(1)`, "javascript:alert(1)", "hello & <world>")
	f.Add("fr", "Tableau & Résumé", "Déscription 'test'", "vbscript:msgbox(1)", "line\u2028break")
	f.Add("ja", "日本語タイトル 🚀", "日本語の説明", "https://example.com/ja", `{"nested":"</script>"}`)

	f.Fuzz(func(t *testing.T, rawLoc, title, desc, altHref, ldName string) {
		loc := "en"
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawLoc)), "ar") {
			loc = "ar"
		} else if strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawLoc)), "fr") {
			loc = "fr"
		} else if strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawLoc)), "ja") {
			loc = "ja"
		}

		b := i18n.NewBundle("en")
		b.AddMessages(loc, map[string]string{
			"title": title,
			"desc":  desc,
			"ld":    ldName,
		})

		var marshaledLD []byte
		mux := router.New()
		mux.Handle("/{locale}/fuzz", func(ctx context.Context, _ *router.Context) h.Node {
			ldBytes, err := json.Marshal(map[string]string{
				"@context": "https://schema.org",
				"name":     i18n.T(ctx, "ld"),
			})
			if err != nil {
				t.Fatalf("json.Marshal failed: %v", err)
			}
			marshaledLD = ldBytes
			return h.Main(
				head.Title(i18n.T(ctx, "title")),
				head.Meta("description", i18n.T(ctx, "desc")),
				head.Alternate(loc, altHref),
				head.JSONLD(string(ldBytes)),
				h.P(h.T(i18n.T(ctx, "title"))),
			)
		})

		a := app.New(mux, app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "fr", "ar", "ja"},
			Bundle:        b,
		}))
		req := httptest.NewRequest(http.MethodGet, "/"+loc+"/fuzz", nil)
		res, err := a.RenderToString(context.Background(), req)
		if err != nil {
			t.Fatalf("RenderToString error = %v", err)
		}

		// Property 1: __fw_boot is valid JSON whose locale matches <html lang>.
		htmlLang, ok := extractTagAttr(t, res.HTML, "html", "lang")
		if !ok {
			t.Fatalf("missing html lang attribute")
		}
		bp := extractBootJSON(t, res.HTML)
		if bp.Locale != htmlLang {
			t.Errorf("boot.locale got %q, want html lang %q", bp.Locale, htmlLang)
		}

		// Property 2: JSON-LD script never breaks out and round-trips marshaled string.
		blocks := extractAllJSONLD(t, res.HTML)
		if len(blocks) != 1 {
			t.Fatalf("JSON-LD block count got %d, want 1", len(blocks))
		}
		for _, ch := range []string{"<", ">", "&", "\u2028", "\u2029"} {
			if strings.Contains(blocks[0], ch) {
				t.Errorf("JSON-LD contains unescaped %q: %s", ch, blocks[0])
			}
		}
		var parsed map[string]string
		if err := json.Unmarshal([]byte(blocks[0]), &parsed); err != nil {
			t.Fatalf("JSON-LD invalid JSON: %v\nraw: %s", err, blocks[0])
		}
		wantName := ldName
		if !utf8.ValidString(wantName) {
			var expected map[string]string
			_ = json.Unmarshal(marshaledLD, &expected)
			wantName = expected["name"]
		}
		if parsed["name"] != wantName {
			t.Errorf("JSON-LD name got %q, want %q", parsed["name"], wantName)
		}

		// Property 3: Unsafe javascript:/vbscript: alternate URLs never leak raw scheme.
		trimmedHref := strings.ToLower(strings.TrimSpace(altHref))
		if strings.HasPrefix(trimmedHref, "javascript:") || strings.HasPrefix(trimmedHref, "vbscript:") {
			lowerHTML := strings.ToLower(res.HTML)
			if strings.Contains(lowerHTML, `href="javascript:`) || strings.Contains(lowerHTML, `href="vbscript:`) {
				t.Errorf("unsafe alternate href %q leaked raw scheme into HTML: %s", altHref, res.HTML)
			}
			if strings.Contains(res.HTML, `rel="alternate"`) && !strings.Contains(res.HTML, `<link rel="alternate" hreflang="`+loc+`" href="about:blank" data-fw-head>`) {
				t.Errorf("unsafe alternate href %q was not neutralized to about:blank: %s", altHref, res.HTML)
			}
		}
	})
}

func BenchmarkSSRWithI18nAndHead(b *testing.B) {
	bundle := newMultiLocaleBundle()
	a := buildLocalizedApp(bundle, app.SSRBuffered)
	req := httptest.NewRequest(http.MethodGet, "/ar/dashboard", nil)
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		res, err := a.RenderToString(ctx, req)
		if err != nil {
			b.Fatalf("RenderToString error = %v", err)
		}
		if res.Status != http.StatusOK || len(res.HTML) == 0 {
			b.Fatalf("unexpected render result: status=%d len=%d", res.Status, len(res.HTML))
		}
	}
}
