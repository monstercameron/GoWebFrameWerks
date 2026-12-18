//go:build !js || !wasm

package i18ndash

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

func TestBundleMissingKeysZero(t *testing.T) {
	bundle := NewBundle()
	for _, loc := range SupportedLocales {
		t.Run(loc, func(t *testing.T) {
			missing := bundle.MissingKeys(loc)
			if len(missing) != 0 {
				t.Fatalf("MissingKeys(%q) = %v, want empty", loc, missing)
			}
		})
	}
}

func TestSSRAcceptLanguageArabicRTL(t *testing.T) {
	hdrs := make(http.Header)
	hdrs.Set("Accept-Language", "ar,en;q=0.8")

	env := testkit.New(
		t,
		testkit.WithApp(NewApp()),
		testkit.WithHeaders(hdrs),
	)
	res := env.RenderSSR("/")
	if res.Status != http.StatusOK {
		t.Fatalf("SSR status = %d, want %d", res.Status, http.StatusOK)
	}
	if !strings.Contains(res.HTML, `<html lang="ar" dir="rtl">`) {
		t.Fatalf("SSR HTML missing <html lang=\"ar\" dir=\"rtl\">; body snippet:\n%.400s", res.HTML)
	}
	if !strings.Contains(res.HTML, "لوحة العمليات العالمية") {
		t.Fatalf("SSR HTML missing Arabic title; body snippet:\n%.600s", res.HTML)
	}
	if !strings.Contains(res.HTML, `dir="rtl"`) {
		t.Fatalf("SSR HTML missing dir=\"rtl\" on dashboard root")
	}
}

func TestLiveLocaleSwitch(t *testing.T) {
	d := testkit.RoundTripHydrate(t, NewApp(), "/")

	root := d.ByTestID("dashboard-root")
	dirVal := d.ByTestID("dir-value")
	title := d.ByTestID("app-title")
	welcome := d.ByTestID("welcome-msg")
	alerts := d.ByTestID("alerts-plural")
	revenue := d.ByTestID("revenue-value")
	updated := d.ByTestID("updated-value")
	synced := d.ByTestID("synced-value")

	assertState := func(loc, wantDir, wantTitle, wantWelcome, wantAlerts string) {
		t.Helper()
		if got, ok := root.Attr("lang"); !ok || got != loc {
			t.Fatalf("root lang = %q (%v), want %q", got, ok, loc)
		}
		if got, ok := root.Attr("dir"); !ok || got != wantDir {
			t.Fatalf("root dir = %q (%v), want %q", got, ok, wantDir)
		}
		if got := dirVal.Text(); got != wantDir {
			t.Fatalf("dir-value text = %q, want %q", got, wantDir)
		}
		if got := title.Text(); got != wantTitle {
			t.Fatalf("app-title = %q, want %q", got, wantTitle)
		}
		if got := welcome.Text(); got != wantWelcome {
			t.Fatalf("welcome-msg = %q, want %q", got, wantWelcome)
		}
		if got := alerts.Text(); got != wantAlerts {
			t.Fatalf("alerts-plural = %q, want %q", got, wantAlerts)
		}
		if got := revenue.Text(); got == "" {
			t.Fatalf("revenue-value is empty for locale %q", loc)
		}
		if got := updated.Text(); got == "" {
			t.Fatalf("updated-value is empty for locale %q", loc)
		}
		if got := synced.Text(); got == "" {
			t.Fatalf("synced-value is empty for locale %q", loc)
		}
	}

	// Initial state: en (LTR)
	assertState("en", "ltr", "Global Operations Dashboard", "Welcome back, Amira", "3 unread alerts")

	// Switch en -> ar (RTL, CLDR "few" for 3)
	d.ByTestID("locale-ar").Click()
	d.Flush()
	assertState("ar", "rtl", "لوحة العمليات العالمية", "مرحبًا بعودتك، Amira", "3 تنبيهات غير مقروءة")

	// Switch ar -> ru (LTR, CLDR "few" for 3)
	d.ByTestID("locale-ru").Click()
	d.Flush()
	assertState("ru", "ltr", "Панель глобальных операций", "С возвращением, Amira", "3 непрочитанных уведомления")

	// Switch ru -> de (LTR, CLDR "other" for 3)
	d.ByTestID("locale-de").Click()
	d.Flush()
	assertState("de", "ltr", "Globales Betriebs-Dashboard", "Willkommen zurück, Amira", "3 ungelesene Meldungen")

	// Exercise live alert count update (+1 -> 4, -1 -> 3) under de
	d.ByTestID("alerts-inc").Click()
	d.Flush()
	if got := alerts.Text(); got != "4 ungelesene Meldungen" {
		t.Fatalf("after inc alerts-plural = %q, want %q", got, "4 ungelesene Meldungen")
	}

	// Also verify direct SetLocale via app.New + testkit.Mount
	bundle := NewBundle()
	_ = app.WithI18n // ensure app import is exercised
	ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), bundle)
	if got := i18n.T(ctx, "app.title"); got != "Global Operations Dashboard" {
		t.Fatalf("i18n.T = %q, want %q", got, "Global Operations Dashboard")
	}
	i18n.SetLocale(ctx, "es")
	if got := i18n.T(ctx, "app.title"); got != "Panel de Operaciones Globales" {
		t.Fatalf("after SetLocale(es), i18n.T = %q, want %q", got, "Panel de Operaciones Globales")
	}
}

func BenchmarkLocaleSwitch(b *testing.B) {
	b.ReportAllocs()

	bundle := NewBundle()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	ctx = i18n.WithLocale(ctx, "en")
	ctx = i18n.WithBundle(ctx, bundle)

	countSig := rx.New(3.0)
	revSig := rx.New(128450.75)
	timeSig := rx.New(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC))
	ageSig := rx.New(-5.0)

	getTitle := i18n.BindT(ctx, "app.title")
	getDir := i18n.BindDir(ctx)
	getPlural := i18n.BindPlural(ctx, "alerts.unread", countSig.Get)
	getCurr := i18n.BindCurrency(ctx, "USD", revSig.Get)
	getDT := i18n.BindDateTime(ctx, timeSig.Get, intl.DateTimeOptions{DateStyle: "medium", TimeStyle: "short", TimeZone: "UTC"})
	getRel := i18n.BindRelativeTime(ctx, ageSig.Get, intl.UnitMinute)

	var sink string
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		sink = getTitle(t) + "|" + getDir(t) + "|" + getPlural(t) + "|" + getCurr(t) + "|" + getDT(t) + "|" + getRel(t)
	})

	locales := [...]string{"ar", "ru", "de", "en"}
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		i18n.SetLocale(ctx, locales[i&3])
	}
	_ = sink
}
