package i18n_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestNegotiatePrecedence(t *testing.T) {
	cfg := i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "en-US", "fr", "ar", "he-IL"},
		CookieName:    "fw_locale",
	}

	cases := []struct {
		name       string
		urlPath    string
		cookie     string
		acceptLang string
		wantLoc    string
		wantDir    string
	}{
		{
			name:       "url prefix wins over cookie and accept-language",
			urlPath:    "/fr/pricing",
			cookie:     "ar",
			acceptLang: "he-IL,en;q=0.8",
			wantLoc:    "fr",
			wantDir:    "ltr",
		},
		{
			name:       "url prefix subtag fallback",
			urlPath:    "/fr-CA/docs",
			cookie:     "en",
			acceptLang: "en",
			wantLoc:    "fr",
			wantDir:    "ltr",
		},
		{
			name:       "cookie wins over accept-language when url has no locale",
			urlPath:    "/about",
			cookie:     "ar",
			acceptLang: "fr,en;q=0.8",
			wantLoc:    "ar",
			wantDir:    "rtl",
		},
		{
			name:       "accept-language quality weights",
			urlPath:    "/",
			cookie:     "",
			acceptLang: "de;q=0.9, he-IL;q=0.95, en;q=0.5",
			wantLoc:    "he-IL",
			wantDir:    "rtl",
		},
		{
			name:       "accept-language ignores q=0 and invalid q",
			urlPath:    "/",
			cookie:     "",
			acceptLang: "fr;q=0, ar;q=invalid, en-US;q=0.7",
			wantLoc:    "en-US",
			wantDir:    "ltr",
		},
		{
			name:       "accept-language rejects q=NaN and Inf",
			urlPath:    "/",
			cookie:     "",
			acceptLang: "fr;q=NaN, ar;q=nan, en-US;q=+Inf, he-IL;q=0.4",
			wantLoc:    "he-IL",
			wantDir:    "rtl",
		},
		{
			name:       "wildcard ignored falls back to default",
			urlPath:    "/",
			cookie:     "zz",
			acceptLang: "*;q=0.8",
			wantLoc:    "en",
			wantDir:    "ltr",
		},
		{
			name:       "url query string stripped on first segment",
			urlPath:    "/ar?tab=1",
			cookie:     "",
			acceptLang: "",
			wantLoc:    "ar",
			wantDir:    "rtl",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loc, dir := i18n.Negotiate(tc.urlPath, tc.cookie, tc.acceptLang, cfg)
			if loc != tc.wantLoc || dir != tc.wantDir {
				t.Fatalf("Negotiate() = (%q, %q), want (%q, %q)", loc, dir, tc.wantLoc, tc.wantDir)
			}
		})
	}
}

func TestNegotiateEmptyConfig(t *testing.T) {
	loc, dir := i18n.Negotiate("/unknown", "", "", i18n.Config{})
	if loc != "en" || dir != "ltr" {
		t.Fatalf("Negotiate() = (%q, %q), want (en, ltr)", loc, dir)
	}
}

func TestDir(t *testing.T) {
	cases := []struct {
		locale string
		want   string
	}{
		{"ar", "rtl"},
		{"ar-EG", "rtl"},
		{"he", "rtl"},
		{"he_IL", "rtl"},
		{"fa", "rtl"},
		{"ur-PK", "rtl"},
		{"EN-us", "ltr"},
		{"fr", "ltr"},
		{"", "ltr"},
	}
	for _, tc := range cases {
		if got := i18n.Dir(tc.locale); got != tc.want {
			t.Errorf("Dir(%q) = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestContextLocaleSignals(t *testing.T) {
	// Default without WithLocale.
	if got := i18n.Locale(context.Background()).Peek(); got != "en" {
		t.Fatalf("default Locale() = %q, want en", got)
	}

	ctx := i18n.WithLocale(context.Background(), "fr")
	if got := i18n.Locale(ctx).Get(rx.Untracked()); got != "fr" {
		t.Fatalf("Locale(ctx) = %q, want fr", got)
	}

	i18n.SetLocale(ctx, "ar")
	if got := i18n.Locale(ctx).Peek(); got != "ar" {
		t.Fatalf("after SetLocale Locale(ctx) = %q, want ar", got)
	}

	// Empty SetLocale is ignored; empty WithLocale defaults to "en".
	i18n.SetLocale(ctx, "")
	if got := i18n.Locale(ctx).Peek(); got != "ar" {
		t.Fatalf("SetLocale('') changed locale to %q", got)
	}

	ctx2 := i18n.WithLocale(context.Background(), "")
	if got := i18n.Locale(ctx2).Peek(); got != "en" {
		t.Fatalf("WithLocale('') = %q, want en", got)
	}
}
