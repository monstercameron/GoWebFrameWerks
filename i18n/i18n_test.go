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
		// Primary RTL languages (including legacy ISO 639-1 codes).
		{"ar", "rtl"},
		{"ar-EG", "rtl"},
		{"he", "rtl"},
		{"he_IL", "rtl"},
		{"iw", "rtl"},
		{"iw-IL", "rtl"},
		{"fa", "rtl"},
		{"fa-IR", "rtl"},
		{"ur-PK", "rtl"},
		{"yi", "rtl"},
		{"yi-US", "rtl"},
		{"ji", "rtl"},
		{"ps", "rtl"},
		{"ps-AF", "rtl"},
		{"sd", "rtl"},
		{"dv", "rtl"},
		{"ckb", "rtl"},
		{"ckb-IQ", "rtl"},
		{"ug", "rtl"},
		{"ks", "rtl"},
		{"syr", "rtl"},
		{"nqo", "rtl"},
		// BCP-47 explicit script subtag overrides (take precedence over language).
		{"az-Arab", "rtl"},
		{"az-Arab-IR", "rtl"},
		{"az-Latn", "ltr"},
		{"ku-Latn", "ltr"},
		{"ku-Arab", "rtl"},
		{"pa-Arab", "rtl"},
		{"pa-Guru", "ltr"},
		{"sr-Cyrl", "ltr"},
		{"sr-Latn", "ltr"},
		{"zh-Hans", "ltr"},
		{"zh-Hant", "ltr"},
		{"en-Hebr", "rtl"},
		{"uz_Arab", "rtl"},
		{"ar-Latn", "ltr"},
		{"ha-Adlm", "rtl"},
		{"en-Syrc", "rtl"},
		{"en-Thaa", "rtl"},
		{"en-Nkoo", "rtl"},
		{"en-Mand", "rtl"},
		{"en-Samr", "rtl"},
		{"en-Mend", "rtl"},
		{"en-Rohg", "rtl"},
		{"en-Yezi", "rtl"},
		{"hi-Deva", "ltr"},
		// Singletons terminate script scanning.
		{"en-x-arab", "ltr"},
		{"ar-u-nu-latn", "rtl"},
		// Standard LTR and edge cases.
		{"EN-us", "ltr"},
		{"fr", "ltr"},
		{"", "ltr"},
		{"   ", "ltr"},
	}
	for _, tc := range cases {
		if got := i18n.Dir(tc.locale); got != tc.want {
			t.Errorf("Dir(%q) = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestSyncDocumentLang(t *testing.T) {
	// Nil context is a safe no-op.
	i18n.SyncDocumentLang(nil)

	// Without an rx.Owner (one-shot path).
	ctxNoOwner := i18n.WithLocale(context.Background(), "ar")
	i18n.SyncDocumentLang(ctxNoOwner)

	// With an rx.Owner (reactive WatchSync path).
	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	ctx := i18n.WithLocale(rootCtx, "en")
	i18n.SyncDocumentLang(ctx)
	i18n.SetLocale(ctx, "he-IL")
	rx.Flush(ctx)
	if got := i18n.Locale(ctx)(rx.Untracked()); got != "he-IL" {
		t.Fatalf("after SetLocale Locale(ctx) = %q, want he-IL", got)
	}
	i18n.SetLocale(ctx, "ku-Latn")
	rx.Flush(ctx)
	if got := i18n.Dir(i18n.Locale(ctx)(rx.Untracked())); got != "ltr" {
		t.Fatalf("Dir(ku-Latn) = %q, want ltr", got)
	}
}

func TestSelectAndBindSelect(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddCatalog("en", i18n.Catalog{
		Selects: map[string]map[string]string{
			"profile_updated": {
				"male":   "{name} updated his profile",
				"female": "{name} updated her profile",
				"other":  "{name} updated their profile",
			},
		},
	})
	b.AddSelects("es", map[string]map[string]string{
		"profile_updated": {
			"male":   "{name} actualizó su perfil (él)",
			"female": "{name} actualizó su perfil (ella)",
			"other":  "{name} actualizó su perfil",
		},
	})

	// Nil-bundle guards.
	var nilBundle *i18n.Bundle
	nilBundle.AddSelects("en", map[string]map[string]string{"k": {"a": "b"}})
	nilBundle.AddOrdinals("en", map[string]i18n.PluralForms{"k": {Other: "{n}"}})

	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	ctx := i18n.WithBundle(i18n.WithLocale(rootCtx, "en"), b)

	cases := []struct {
		selector string
		want     string
	}{
		{"male", "Alex updated his profile"},
		{"female", "Alex updated her profile"},
		{"nonbinary", "Alex updated their profile"},
		{"", "Alex updated their profile"},
	}
	for _, tc := range cases {
		if got := i18n.Select(ctx, "profile_updated", tc.selector, i18n.Str("name", "Alex")); got != tc.want {
			t.Errorf("Select(%q) = %q, want %q", tc.selector, got, tc.want)
		}
	}

	if got := i18n.Select(ctx, "missing.select", "male"); got != "missing.select" {
		t.Errorf("missing Select = %q, want %q", got, "missing.select")
	}

	selSig := rx.New("male")
	memo := rx.NewMemo(ctx, i18n.BindSelect(ctx, "profile_updated", func(tr *rx.Track) string {
		return selSig.Get(tr)
	}, i18n.Str("name", "Sam")))

	if got := memo.Get(rx.Untracked()); got != "Sam updated his profile" {
		t.Fatalf("initial BindSelect = %q", got)
	}
	selSig.Set("unknown")
	rx.Flush(ctx)
	if got := memo.Get(rx.Untracked()); got != "Sam updated their profile" {
		t.Fatalf("fallback BindSelect = %q", got)
	}
	i18n.SetLocale(ctx, "es")
	selSig.Set("female")
	rx.Flush(ctx)
	if got := memo.Get(rx.Untracked()); got != "Sam actualizó su perfil (ella)" {
		t.Fatalf("es BindSelect = %q", got)
	}

	// MissingKeys includes selects.
	b.AddMessages("es", map[string]string{"dummy": "x"})
	b.AddMessages("en", map[string]string{"dummy": "x"})
	b.AddSelects("en", map[string]map[string]string{"only_en_select": {"other": "ok"}})
	missing := b.MissingKeys("es")
	found := false
	for _, k := range missing {
		if k == "only_en_select" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("MissingKeys(es) = %v, expected to include only_en_select", missing)
	}
}

func TestOrdinalAndBindOrdinal(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddCatalog("en", i18n.Catalog{
		Ordinals: map[string]i18n.PluralForms{
			"rank": {
				One:   "{n}st",
				Two:   "{n}nd",
				Few:   "{n}rd",
				Other: "{n}th",
			},
		},
	})
	b.AddOrdinals("fr", map[string]i18n.PluralForms{
		"rank": {
			One:   "{n}er",
			Other: "{n}e",
		},
	})

	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	ctx := i18n.WithBundle(i18n.WithLocale(rootCtx, "en"), b)

	enCases := []struct {
		n    float64
		want string
	}{
		{0, "0th"},
		{1, "1st"},
		{2, "2nd"},
		{3, "3rd"},
		{4, "4th"},
		{11, "11th"},
		{12, "12th"},
		{13, "13th"},
		{21, "21st"},
		{22, "22nd"},
		{23, "23rd"},
		{101, "101st"},
		{111, "111th"},
	}
	for _, tc := range enCases {
		if got := i18n.Ordinal(ctx, "rank", tc.n); got != tc.want {
			t.Errorf("Ordinal(en, %v) = %q, want %q", tc.n, got, tc.want)
		}
	}

	// Explicit {n} override works.
	if got := i18n.Ordinal(ctx, "rank", 1, i18n.Str("n", "one")); got != "onest" {
		t.Errorf("Ordinal explicit n = %q, want %q", got, "onest")
	}
	// Missing ordinal key returns key.
	if got := i18n.Ordinal(ctx, "missing.ordinal", 2); got != "missing.ordinal" {
		t.Errorf("missing Ordinal = %q, want %q", got, "missing.ordinal")
	}

	nSig := rx.New(1.0)
	memo := rx.NewMemo(ctx, i18n.BindOrdinal(ctx, "rank", func(tr *rx.Track) float64 {
		return nSig.Get(tr)
	}))
	if got := memo.Get(rx.Untracked()); got != "1st" {
		t.Fatalf("initial BindOrdinal = %q, want 1st", got)
	}
	nSig.Set(22)
	rx.Flush(ctx)
	if got := memo.Get(rx.Untracked()); got != "22nd" {
		t.Fatalf("updated BindOrdinal = %q, want 22nd", got)
	}
	i18n.SetLocale(ctx, "fr")
	nSig.Set(1)
	rx.Flush(ctx)
	if got := memo.Get(rx.Untracked()); got != "1er" {
		t.Fatalf("fr BindOrdinal(1) = %q, want 1er", got)
	}
	nSig.Set(2)
	rx.Flush(ctx)
	if got := memo.Get(rx.Untracked()); got != "2e" {
		t.Fatalf("fr BindOrdinal(2) = %q, want 2e", got)
	}
}

func TestContextLocaleSignals(t *testing.T) {
	// Default without WithLocale.
	if got := i18n.Locale(context.Background())(rx.Untracked()); got != "en" {
		t.Fatalf("default Locale() = %q, want en", got)
	}

	ctx := i18n.WithLocale(context.Background(), "fr")
	if got := i18n.Locale(ctx)(rx.Untracked()); got != "fr" {
		t.Fatalf("Locale(ctx) = %q, want fr", got)
	}

	i18n.SetLocale(ctx, "ar")
	if got := i18n.Locale(ctx)(rx.Untracked()); got != "ar" {
		t.Fatalf("after SetLocale Locale(ctx) = %q, want ar", got)
	}

	// Empty SetLocale is ignored; empty WithLocale defaults to "en".
	i18n.SetLocale(ctx, "")
	if got := i18n.Locale(ctx)(rx.Untracked()); got != "ar" {
		t.Fatalf("SetLocale('') changed locale to %q", got)
	}

	ctx2 := i18n.WithLocale(context.Background(), "")
	if got := i18n.Locale(ctx2)(rx.Untracked()); got != "en" {
		t.Fatalf("WithLocale('') = %q, want en", got)
	}
}
