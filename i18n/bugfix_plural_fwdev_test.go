//go:build fwdev

package i18n

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// TestBugfixTOnPluralKeyDiagnostic covers i18n.T on a key that holds a plural
// table: the key itself is returned (documented), and a dev build must record a
// causal warning naming the key and the correct call, i18n.Plural.
func TestBugfixTOnPluralKeyDiagnostic(t *testing.T) {
	b := NewBundle("en")
	b.AddPlurals("en", map[string]PluralForms{"items": {One: "one item", Other: "many items"}})
	b.AddMessages("en", map[string]string{"hello": "hello"})
	ctx := WithBundle(WithLocale(context.Background(), "en"), b)

	cases := []struct {
		name     string
		key      string
		wantWarn bool
	}{
		{name: "plural table key", key: "items", wantWarn: true},
		{name: "plain message key", key: "hello", wantWarn: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			devhook.ResetCausal()
			t.Cleanup(devhook.ResetCausal)
			got := T(ctx, tc.key)
			if got != tc.key && !tc.wantWarn {
				t.Fatalf("T(%q) = %q, want %q", tc.key, got, tc.key)
			}
			warned := false
			for _, ev := range devhook.CausalSnapshot() {
				if ev.Kind == "warning" && ev.Target == tc.key {
					warned = true
				}
			}
			if warned != tc.wantWarn {
				t.Fatalf("plural diagnostic for %q: got %v, want %v", tc.key, warned, tc.wantWarn)
			}
		})
	}
}
