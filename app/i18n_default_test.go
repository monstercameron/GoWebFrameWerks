package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestBindI18nDefaultLocaleDrivesPath runs on native and js/wasm. The bound
// default is the locale i18n.Path leaves unprefixed, so a DefaultLocale of "es"
// keeps Spanish links at the root and prefixes English ones.
func TestBindI18nDefaultLocaleDrivesPath(t *testing.T) {
	mux := router.New()
	a := New(mux, WithI18n(i18n.Config{DefaultLocale: "es", Supported: []string{"es", "en"}}))

	tests := []struct {
		name   string
		locale string
		want   string
	}{
		{name: "default locale without bootLocale", locale: "", want: "/encores"},
		{name: "default locale given explicitly", locale: "es", want: "/encores"},
		{name: "other locale is prefixed", locale: "en", want: "/en/encores"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := a.BindI18n(context.Background(), tc.locale)
			if got := i18n.Path(ctx, "/encores"); got != tc.want {
				t.Errorf("Path(/encores) got %q, want %q", got, tc.want)
			}
		})
	}
}
