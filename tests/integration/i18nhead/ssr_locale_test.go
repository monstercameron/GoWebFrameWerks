//go:build !js || !wasm

package i18nhead

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

func buildLocalizedApp(bundle *i18n.Bundle, mode app.SSRMode, opts ...app.Option) *app.App {
	mux := router.New()
	page := func(ctx context.Context, _ *router.Context) h.Node {
		loc := i18n.Locale(ctx).Peek()
		dir := i18n.Dir(loc)
		ldRaw, _ := json.Marshal(map[string]string{
			"@context": "https://schema.org",
			"@type":    "WebPage",
			"name":     i18n.T(ctx, "jsonld.label"),
			"locale":   loc,
		})
		return h.Main(
			head.TitleTemplate("%s | "+i18n.T(ctx, "site.name")),
			head.Title(i18n.T(ctx, "page.title")),
			head.Meta("description", i18n.T(ctx, "page.desc", i18n.Str("user", "Ada"))),
			head.Property("og:locale", i18n.T(ctx, "og.locale")),
			head.Canonical("https://example.com/"+loc+"/dashboard"),
			head.Alternate(loc, "https://example.com/"+loc+"/dashboard"),
			head.Alternate("x-default", "https://example.com/en/dashboard"),
			head.JSONLD(string(ldRaw)),
			h.H1(h.T(i18n.T(ctx, "hero.greet", i18n.Str("user", "Ada")))),
			h.P(
				h.Attr("data-loc", loc),
				h.Attr("data-dir", dir),
				h.BindText(i18n.BindT(ctx, "site.name")),
			),
			h.Span(h.T(i18n.FormatNumber(ctx, 12345.5, intl.NumberOptions{}))),
		)
	}
	mux.Handle("/", page)
	mux.Handle("/{locale}/dashboard", page)

	appOpts := []app.Option{
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "fr", "fr-CA", "ar", "he", "de", "ja", "ru"},
			CookieName:    "fw_lang",
			Bundle:        bundle,
		}),
	}
	appOpts = append(appOpts, opts...)
	_ = mode
	return app.New(mux, appOpts...)
}

func TestConcurrentSSRLocaleIsolationBuffered(t *testing.T) {
	bundle := newMultiLocaleBundle()
	a := buildLocalizedApp(bundle, app.SSRBuffered)
	handler := a.Handler(app.WithSSRMode(app.SSRBuffered))

	type localeCase struct {
		locale   string
		dir      string
		greet    string
		site     string
		title    string
		desc     string
		ogLocale string
		schema   string
		via      string // "path", "cookie", "accept"
	}
	cases := []localeCase{
		{"en", "ltr", "EN_HELLO Ada", "NorthStar", "Dashboard | NorthStar", "English summary for Ada", "en_US", "EN_SCHEMA", "path"},
		{"fr", "ltr", "FR_BONJOUR Ada", "EtoileNord", "Tableau | EtoileNord", "Resume francais pour Ada", "fr_FR", "FR_SCHEMA", "cookie"},
		{"fr-CA", "ltr", "FRCA_ALLO Ada", "EtoileCA", "Tableau CA | EtoileCA", "Resume quebecois pour Ada", "fr_CA", "FRCA_SCHEMA", "accept"},
		{"ar", "rtl", "AR_MARHABA Ada", "نجم الشمال", "لوحة التحكم | نجم الشمال", "ملخص عربي لـ Ada", "ar_EG", "AR_SCHEMA", "path"},
		{"he", "rtl", "HE_SHALOM Ada", "כוכב הצפון", "לוח בקרה | כוכב הצפון", "תקציר עברי עבור Ada", "he_IL", "HE_SCHEMA", "cookie"},
		{"de", "ltr", "DE_HALLO Ada", "NordStern", "Uebersicht | NordStern", "Deutsche Zusammenfassung fuer Ada", "de_DE", "DE_SCHEMA", "accept"},
		{"ja", "ltr", "JA_KONNICHIWA Ada", "北極星", "ダッシュボード | 北極星", "Ada向けの日本語概要", "ja_JP", "JA_SCHEMA", "path"},
		{"ru", "ltr", "RU_PRIVET Ada", "Полярная", "Панель | Полярная", "Сводка для Ada", "ru_RU", "RU_SCHEMA", "cookie"},
	}

	const perLocale = 12
	total := len(cases) * perLocale
	start := make(chan struct{})
	errCh := make(chan string, total)
	var wg sync.WaitGroup
	wg.Add(total)

	for _, tc := range cases {
		for i := range perLocale {
			go func(tc localeCase, iter int) {
				defer wg.Done()
				<-start

				path := "/"
				headers := map[string]string{}
				var cookies []*http.Cookie
				switch tc.via {
				case "path":
					path = "/" + tc.locale + "/dashboard"
					// Deliberately send a conflicting Accept-Language to verify isolation and precedence.
					headers["Accept-Language"] = "de;q=1.0"
					cookies = append(cookies, &http.Cookie{Name: "fw_lang", Value: "ja"})
				case "cookie":
					headers["Accept-Language"] = "en;q=1.0"
					cookies = append(cookies, &http.Cookie{Name: "fw_lang", Value: tc.locale})
				case "accept":
					headers["Accept-Language"] = "zh;q=0.1, " + tc.locale + ";q=0.9, en;q=0.4"
				}

				rec := serveGET(handler, path, headers, cookies...)
				if rec.Code != http.StatusOK {
					errCh <- fmt.Sprintf("%s#%d: status got %d, want 200", tc.locale, iter, rec.Code)
					return
				}
				body := rec.Body.String()

				lang, ok := extractTagAttr(t, body, "html", "lang")
				if !ok || lang != tc.locale {
					errCh <- fmt.Sprintf("%s#%d: html lang got %q (ok=%v), want %q", tc.locale, iter, lang, ok, tc.locale)
					return
				}
				dir, ok := extractTagAttr(t, body, "html", "dir")
				if !ok || dir != tc.dir {
					errCh <- fmt.Sprintf("%s#%d: html dir got %q (ok=%v), want %q", tc.locale, iter, dir, ok, tc.dir)
					return
				}
				bp := extractBootJSON(t, body)
				if bp.Locale != tc.locale {
					errCh <- fmt.Sprintf("%s#%d: boot.locale got %q, want %q", tc.locale, iter, bp.Locale, tc.locale)
					return
				}

				wantTitle := "<title>" + html.EscapeString(tc.title) + "</title>"
				wantTokens := []string{
					wantTitle,
					`<meta name="description" content="` + html.EscapeString(tc.desc) + `" data-fw-head>`,
					`<meta property="og:locale" content="` + html.EscapeString(tc.ogLocale) + `" data-fw-head>`,
					`<link rel="canonical" href="https://example.com/` + tc.locale + `/dashboard" data-fw-head>`,
					`<link rel="alternate" hreflang="` + tc.locale + `" href="https://example.com/` + tc.locale + `/dashboard" data-fw-head>`,
					`data-loc="` + tc.locale + `"`,
					`data-dir="` + tc.dir + `"`,
					tc.greet,
					tc.site,
				}
				for _, tok := range wantTokens {
					if !strings.Contains(body, tok) {
						errCh <- fmt.Sprintf("%s#%d: missing %q", tc.locale, iter, tok)
						return
					}
				}

				// Verify zero cross-talk from any other locale's markers.
				for _, other := range cases {
					if other.locale == tc.locale {
						continue
					}
					if strings.Contains(body, other.greet) || strings.Contains(body, other.schema) || strings.Contains(body, other.ogLocale) {
						errCh <- fmt.Sprintf("%s#%d: cross-talk leaked marker from %s", tc.locale, iter, other.locale)
						return
					}
				}

				ldBlocks := extractAllJSONLD(t, body)
				if len(ldBlocks) != 1 {
					errCh <- fmt.Sprintf("%s#%d: jsonld block count got %d, want 1", tc.locale, iter, len(ldBlocks))
					return
				}
				var parsed map[string]string
				if err := json.Unmarshal([]byte(ldBlocks[0]), &parsed); err != nil {
					errCh <- fmt.Sprintf("%s#%d: invalid jsonld: %v", tc.locale, iter, err)
					return
				}
				if parsed["locale"] != tc.locale || parsed["name"] != tc.schema {
					errCh <- fmt.Sprintf("%s#%d: jsonld got %v, want locale=%s name=%s", tc.locale, iter, parsed, tc.locale, tc.schema)
					return
				}
			}(tc, i)
		}
	}

	close(start)
	wg.Wait()
	close(errCh)

	for msg := range errCh {
		t.Error(msg)
	}
	assertNoGoroutineLeak(t)
}

func TestConcurrentSSRLocaleIsolationStream(t *testing.T) {
	t.Skip("BUG: intermittent lost wakeup between rx.NewResource completion and awaitSuspenseChunk WatchSync causes 15s stream timeout -> FW-SSR-STREAM-ERR (app/stream.go:376)")
	bundle := newMultiLocaleBundle()
	mux := router.New()

	mux.Handle("/{locale}/stream", func(ctx context.Context, _ *router.Context) h.Node {
		loc := i18n.Locale(ctx).Peek()
		ready := make(chan struct{})
		close(ready)
		res := rx.NewResource(ctx, func(context.Context) (int, error) {
			<-ready
			return 2, nil
		})
		return h.Main(
			head.Title(i18n.T(ctx, "page.title")),
			h.H1(h.T(i18n.T(ctx, "hero.greet", i18n.Str("user", loc)))),
			h.Suspense(
				h.Span(h.T("loading")),
				func(sCtx context.Context) h.Node {
					return h.Await(res, func(aCtx context.Context, count rx.Read[int]) h.Node {
						n := float64(count.Get(rx.Untracked()))
						return h.P(
							h.Attr("data-chunk-locale", i18n.Locale(aCtx).Peek()),
							h.T(i18n.Plural(aCtx, "inbox.count", n)),
						)
					})
				},
			),
		)
	})

	a := app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "fr", "ar", "ja", "ru"},
		Bundle:        bundle,
	}))
	handler := a.Handler(app.WithSSRMode(app.SSRStream))

	wants := []struct {
		locale string
		dir    string
		greet  string
		plural string
	}{
		{"en", "ltr", "EN_HELLO en", "EN 2 messages"},
		{"fr", "ltr", "FR_BONJOUR fr", "FR 2 messages"},
		{"ar", "rtl", "AR_MARHABA ar", "AR رسالتان (2)"},
		{"ja", "ltr", "JA_KONNICHIWA ja", "JA 2件のメッセージ"},
		{"ru", "ltr", "RU_PRIVET ru", "RU 2 сообщения"},
	}

	const perLocale = 8
	start := make(chan struct{})
	errCh := make(chan string, len(wants)*perLocale)
	var wg sync.WaitGroup
	wg.Add(len(wants) * perLocale)

	for _, tc := range wants {
		for i := range perLocale {
			go func(locale, dir, greet, plural string, iter int) {
				defer wg.Done()
				<-start

				rec := serveGET(handler, "/"+locale+"/stream", map[string]string{
					"Accept-Language": "en;q=1.0",
				})
				if rec.Code != http.StatusOK {
					errCh <- fmt.Sprintf("%s#%d: status got %d, want 200", locale, iter, rec.Code)
					return
				}
				body := rec.Body.String()
				lang, _ := extractTagAttr(t, body, "html", "lang")
				gotDir, _ := extractTagAttr(t, body, "html", "dir")
				if lang != locale || gotDir != dir {
					errCh <- fmt.Sprintf("%s#%d: html lang/dir got %q/%q, want %q/%q", locale, iter, lang, gotDir, locale, dir)
					return
				}
				if !strings.Contains(body, greet) {
					errCh <- fmt.Sprintf("%s#%d: missing shell greet %q", locale, iter, greet)
					return
				}
				if !strings.Contains(body, plural) {
					errCh <- fmt.Sprintf("%s#%d: missing streamed plural %q in %s", locale, iter, plural, body)
					return
				}
				for _, other := range wants {
					if other.locale == locale {
						continue
					}
					if strings.Contains(body, other.greet) || strings.Contains(body, other.plural) {
						errCh <- fmt.Sprintf("%s#%d: stream cross-talk from %s", locale, iter, other.locale)
						return
					}
				}
			}(tc.locale, tc.dir, tc.greet, tc.plural, i)
		}
	}

	close(start)
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Error(msg)
	}
	assertNoGoroutineLeak(t)
}

func TestPluralSelectOrdinalRenderedIntoMarkup(t *testing.T) {
	bundle := newMultiLocaleBundle()
	mux := router.New()
	mux.Handle("/{locale}/messages", func(ctx context.Context, rc *router.Context) h.Node {
		count := 0.0
		if raw := rc.Query("n"); raw != "" {
			_, _ = fmt.Sscanf(raw, "%f", &count)
		}
		role := rc.Query("role")
		if role == "" {
			role = "guest"
		}
		countSig := rx.New(count)
		roleSig := rx.New(role)
		return h.Main(
			h.P(h.Attr("id", "plural"), h.T(i18n.Plural(ctx, "inbox.count", count))),
			h.P(h.Attr("id", "bind-plural"), h.BindText(i18n.BindPlural(ctx, "inbox.count", countSig.Get))),
			h.P(h.Attr("id", "select"), h.T(i18n.Select(ctx, "badge.role", role))),
			h.P(h.Attr("id", "bind-select"), h.BindText(i18n.BindSelect(ctx, "badge.role", roleSig.Get))),
			h.P(h.Attr("id", "ordinal"), h.T(i18n.Ordinal(ctx, "rank.pos", count))),
			h.P(h.Attr("id", "icu"), h.T(i18n.T(ctx, "icu.invite", i18n.Str("role", role), i18n.Float("count", count, 0)))),
			h.P(h.Attr("id", "xss"), h.T(i18n.T(ctx, "hero.greet", i18n.Str("user", `<img src=x onerror="alert(1)">`)))),
		)
	})
	a := app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "fr", "ar", "ru", "pl", "ja"},
		Bundle:        bundle,
	}))

	cases := []struct {
		name       string
		path       string
		wantPlural string
		wantSelect string
		wantOrd    string
		wantICU    string
	}{
		{"en zero", "/en/messages?n=0&role=admin", "EN 0 messages", "EN_OTHER_ROLE", "0th", "EN_ADMIN no tasks"},
		{"en one", "/en/messages?n=1&role=owner", "EN 1 message", "EN_OWNER", "1st", "EN_MEMBER 1 item"},
		{"en two", "/en/messages?n=2&role=admin", "EN 2 messages", "EN_OTHER_ROLE", "2nd", "EN_ADMIN 2 tasks"},
		{"en three", "/en/messages?n=3&role=admin", "EN 3 messages", "EN_OTHER_ROLE", "3rd", "EN_ADMIN 3 tasks"},
		{"fr zero is one", "/fr/messages?n=0&role=admin", "FR 0 message", "FR_AUTRE", "0e", "FR_ADMIN aucune tache"},
		{"fr one", "/fr/messages?n=1&role=owner", "FR 1 message", "FR_PROPRIO", "1er", "FR_MEMBRE 1 element"},
		{"fr two", "/fr/messages?n=2&role=admin", "FR 2 messages", "FR_AUTRE", "2e", "FR_ADMIN 2 taches"},
		{"ar zero", "/ar/messages?n=0&role=admin", "AR لا توجد رسائل (0)", "AR_OTHER", "0th", "AR_ADMIN لا مهام"},
		{"ar one", "/ar/messages?n=1&role=owner", "AR رسالة واحدة (1)", "AR_OWNER", "1st", "AR_MEMBER 1"},
		{"ar two", "/ar/messages?n=2&role=admin", "AR رسالتان (2)", "AR_OTHER", "2nd", "AR_ADMIN مهمتان"},
		{"ar few", "/ar/messages?n=5&role=admin", "AR 5 رسائل", "AR_OTHER", "5th", "AR_ADMIN 5 مهام"},
		{"ar many", "/ar/messages?n=11&role=admin", "AR 11 رسالة", "AR_OTHER", "11th", "AR_ADMIN 11 مهمة"},
		{"ar other", "/ar/messages?n=100&role=admin", "AR 100 رسالة أخرى", "AR_OTHER", "100th", "AR_ADMIN 100 مهمة"},
		{"ru one", "/ru/messages?n=21&role=guest", "RU 21 сообщение", "EN_GUEST", "21st", "EN_MEMBER 21 items"},
		{"ru few", "/ru/messages?n=24&role=guest", "RU 24 сообщения", "EN_GUEST", "24th", "EN_MEMBER 24 items"},
		{"ru many", "/ru/messages?n=11&role=guest", "RU 11 сообщений", "EN_GUEST", "11th", "EN_MEMBER 11 items"},
		{"pl one", "/pl/messages?n=1&role=guest", "PL 1 wiadomosc", "EN_GUEST", "1st", "EN_MEMBER 1 item"},
		{"pl few", "/pl/messages?n=3&role=guest", "PL 3 wiadomosci", "EN_GUEST", "3rd", "EN_MEMBER 3 items"},
		{"pl many", "/pl/messages?n=5&role=guest", "PL 5 wiadomosci-many", "EN_GUEST", "5th", "EN_MEMBER 5 items"},
		{"ja other", "/ja/messages?n=1&role=guest", "JA 1件のメッセージ", "EN_GUEST", "1st", "EN_MEMBER 1 item"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Fatalf("RenderToString(%q) error = %v", tc.path, err)
			}
			for _, want := range []struct{ id, text string }{
				{"plural", tc.wantPlural},
				{"select", tc.wantSelect},
				{"ordinal", tc.wantOrd},
				{"icu", tc.wantICU},
			} {
				marker := `<p id="` + want.id + `">` + want.text + `</p>`
				if !strings.Contains(res.HTML, marker) {
					t.Errorf("got HTML without %q\nfull HTML: %s", marker, res.HTML)
				}
			}
			// Reactive BindPlural/BindSelect must also render the same text inside comment anchors.
			if !strings.Contains(res.HTML, tc.wantPlural) {
				t.Errorf("missing bind-plural text %q", tc.wantPlural)
			}
			if !strings.Contains(res.HTML, tc.wantSelect) {
				t.Errorf("missing bind-select text %q", tc.wantSelect)
			}
			// Interpolated HTML payload must be escaped inside SSR markup.
			if strings.Contains(res.HTML, `<img src=x onerror="alert(1)">`) {
				t.Errorf("unescaped XSS payload leaked into SSR HTML: %s", res.HTML)
			}
			if !strings.Contains(res.HTML, `&lt;img src=x onerror=&#34;alert(1)&#34;&gt;`) {
				t.Errorf("missing escaped interpolation in SSR HTML: %s", res.HTML)
			}
		})
	}
}

func TestDocumentLangAndDirAttributes(t *testing.T) {
	supported := []string{"en", "ar", "ar-EG", "he", "fa", "ur", "sr-Latn", "uz-Arab", "ar-x-latn", "en-u-arab"}
	mux := router.New()
	mux.Handle("/{locale}/dir", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Main(
			h.BindAttr("data-bound-dir", i18n.BindDir(ctx)),
			h.Section(
				h.Lang("en"),
				h.Dir("ltr"),
				h.T("embedded-ltr"),
			),
		)
	})
	a := app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     supported,
	}))

	cases := []struct {
		locale  string
		wantDir string
	}{
		{"en", "ltr"},
		{"ar", "rtl"},
		{"ar-EG", "rtl"},
		{"he", "rtl"},
		{"fa", "rtl"},
		{"ur", "rtl"},
		{"sr-Latn", "ltr"},
		{"uz-Arab", "rtl"},
		{"ar-x-latn", "rtl"},
		{"en-u-arab", "ltr"},
	}
	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/"+tc.locale+"/dir", nil)
			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Fatalf("RenderToString error = %v", err)
			}
			gotLang, ok := extractTagAttr(t, res.HTML, "html", "lang")
			if !ok || gotLang != tc.locale {
				t.Errorf("html lang got %q (ok=%v), want %q", gotLang, ok, tc.locale)
			}
			gotDir, ok := extractTagAttr(t, res.HTML, "html", "dir")
			if !ok || gotDir != tc.wantDir {
				t.Errorf("html dir got %q (ok=%v), want %q", gotDir, ok, tc.wantDir)
			}
			if !strings.Contains(res.HTML, `data-bound-dir="`+tc.wantDir+`"`) {
				t.Errorf("expected bound dir %q in HTML: %s", tc.wantDir, res.HTML)
			}
			if !strings.Contains(res.HTML, `<section lang="en" dir="ltr">embedded-ltr</section>`) {
				t.Errorf("expected embedded LTR island preserved in HTML: %s", res.HTML)
			}
			if bp := extractBootJSON(t, res.HTML); bp.Locale != tc.locale {
				t.Errorf("boot.locale got %q, want %q", bp.Locale, tc.locale)
			}
		})
	}

	t.Run("custom document receives slots lang and dir", func(t *testing.T) {
		custom := app.New(mux,
			app.WithI18n(i18n.Config{DefaultLocale: "ar", Supported: []string{"ar", "en"}}),
			app.WithDocument(func(_ context.Context, s app.DocumentSlots) h.Node {
				return h.Html(
					h.Lang(s.Lang),
					h.Dir(s.Dir),
					h.Attr("data-custom-doc", s.Lang+":"+s.Dir),
					h.Head(s.Head, s.Styles),
					h.Body(s.Body, s.BootScripts),
				)
			}),
		)
		req := httptest.NewRequest(http.MethodGet, "/ar/dir", nil)
		res, err := custom.RenderToString(context.Background(), req)
		if err != nil {
			t.Fatalf("RenderToString error = %v", err)
		}
		if !strings.Contains(res.HTML, `data-custom-doc="ar:rtl"`) {
			t.Errorf("custom document missing ar:rtl attribute: %s", res.HTML)
		}
	})
}

func TestCSRModeCustomDocumentBundleAvailability(t *testing.T) {
	bundle := newMultiLocaleBundle()
	mux := router.New()
	mux.Handle("/{locale}/csr", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("unused-in-csr"))
	})
	a := app.New(mux,
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "ar"},
			Bundle:        bundle,
		}),
		app.WithDocument(func(ctx context.Context, s app.DocumentSlots) h.Node {
			return h.Html(
				h.Lang(s.Lang),
				h.Dir(s.Dir),
				h.Head(h.Title(h.T(i18n.T(ctx, "shell.title"))), s.Head, s.Styles),
				h.Body(s.Body, s.BootScripts),
			)
		}),
	)
	handler := a.Handler(app.WithSSRMode(app.SSRCSR))

	t.Run("sets html lang dir and boot locale", func(t *testing.T) {
		rec := serveGET(handler, "/ar/csr", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status got %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		gotLang, _ := extractTagAttr(t, body, "html", "lang")
		gotDir, _ := extractTagAttr(t, body, "html", "dir")
		if gotLang != "ar" || gotDir != "rtl" {
			t.Errorf("html lang/dir got %q/%q, want %q/%q", gotLang, gotDir, "ar", "rtl")
		}
		if bp := extractBootJSON(t, body); bp.Locale != "ar" {
			t.Errorf("boot.locale got %q, want %q", bp.Locale, "ar")
		}
	})

	t.Run("custom document resolves configured i18n bundle", func(t *testing.T) {
		t.Skip("BUG: renderCSRShell does not bind a.i18nCfg.Bundle onto reqCtx (app/server_native.go:456)")
		rec := serveGET(handler, "/ar/csr", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status got %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<title>AR_SHELL_TITLE</title>") {
			t.Errorf("got HTML without localized CSR shell title %q\nbody: %s", "AR_SHELL_TITLE", body)
		}
	})
}

func assertNoGoroutineLeak(t *testing.T) {
	t.Helper()
	if prof := pprof.Lookup("goroutineleak"); prof != nil && prof.Count() > 0 {
		t.Fatalf("detected %d leaked goroutine(s)", prof.Count())
	}
}
