//go:build fwdev

package i18n

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// TestUntranslatedKeyWarnsOnlyInTheLocaleMissingIt checks that a dev build warns
// when T shows a key that the locale has no message for, and stays quiet when
// the locale has its own text, including through its parent locale.
func TestUntranslatedKeyWarnsOnlyInTheLocaleMissingIt(t *testing.T) {
	b := NewBundle("en-US")
	b.AddMessages("en-US", map[string]string{"hello": "Hello", "bye": "Bye"})
	b.AddMessages("ar", map[string]string{"hello": "مرحبا"})
	b.AddMessages("ar-EG", map[string]string{"hello": "أهلا"})

	var warnings []string
	devhook.SetWarnHook(func(msg string) { warnings = append(warnings, msg) })
	t.Cleanup(func() { devhook.SetWarnHook(nil) })

	cases := []struct {
		name, locale, key string
		want              []string
	}{
		{"own text", "en-US", "bye", nil},
		{"own text in a regional locale", "ar-EG", "hello", nil},
		{"parent locale holds the key", "ar-SA", "hello", nil},
		{"missing in the locale", "ar-EG", "bye", []string{"i18n: untranslated key bye in locale ar-EG"}},
		{"missing in a locale with no messages", "fr-FR", "hello", []string{"i18n: untranslated key hello in locale fr-FR"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			warnings = nil
			ctx := WithBundle(WithLocale(context.Background(), tc.locale), b)
			_ = T(ctx, tc.key)
			if !slices.Equal(warnings, tc.want) {
				t.Fatalf("got warnings %q, want %q", warnings, tc.want)
			}
		})
	}
}
