//go:build !js || !wasm

package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestBindFloatValueKeepsEquivalentTypedText replays the keystrokes that lost
// editing state: "1.05" -> delete "5" -> "1.0" -> type "7". The typed text must
// survive each keystroke while it still parses to the bound value, so the
// intermediate "1.0" is not rewritten to "1" under the caret.
func TestBindFloatValueKeepsEquivalentTypedText(t *testing.T) {
	cases := []struct {
		name      string
		steps     []string
		wantText  []string
		wantValue []float64
	}{
		{
			name:      "delete trailing digit then type",
			steps:     []string{"1.0", "1.07"},
			wantText:  []string{"1.0", "1.07"},
			wantValue: []float64{1, 1.07},
		},
		{
			name:      "leading zero decimal point",
			steps:     []string{"0."},
			wantText:  []string{"0."},
			wantValue: []float64{0},
		},
		{
			name:      "invalid intermediate input leaves the signal",
			steps:     []string{"-", "2.5"},
			wantText:  []string{"-", "2.5"},
			wantValue: []float64{1.05, 2.5},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sig := rx.New(1.05)
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Input(h.ID("n"), h.BindFloatValue(sig))
			})
			el := dom.QueryAll("#n")
			if len(el) != 1 {
				t.Fatalf("input matched %d elements, want 1", len(el))
			}
			for i, step := range tc.steps {
				el[0].Input(step)
				dom.Flush()
				if got := el[0].Value(); got != tc.wantText[i] {
					t.Errorf("step %q: displayed %q, want %q", step, got, tc.wantText[i])
				}
				if got := sig.Peek(); got != tc.wantValue[i] {
					t.Errorf("step %q: signal %v, want %v", step, got, tc.wantValue[i])
				}
			}
		})
	}
}

// TestBindFloatValueFnKeepsEquivalentTypedText covers the callback form.
func TestBindFloatValueFnKeepsEquivalentTypedText(t *testing.T) {
	sig := rx.New(1.05)
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.ID("n"), h.BindFloatValueFn(sig.Get, sig.Set))
	})
	el := dom.QueryAll("#n")
	if len(el) != 1 {
		t.Fatalf("input matched %d elements, want 1", len(el))
	}
	el[0].Input("1.0")
	dom.Flush()
	if got := el[0].Value(); got != "1.0" {
		t.Fatalf("displayed %q, want %q", got, "1.0")
	}
	if got := sig.Peek(); got != 1 {
		t.Fatalf("callback value %v, want 1", got)
	}
}

// TestBindFloatValueExternalUpdateReplacesTypedText checks that a value set
// from outside that is numerically different replaces the typed text, while a
// numerically equal one keeps it.
func TestBindFloatValueExternalUpdateReplacesTypedText(t *testing.T) {
	sig := rx.New(1.05)
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.ID("n"), h.BindFloatValue(sig))
	})
	el := dom.QueryAll("#n")[0]
	el.Input("1.0")
	dom.Flush()

	sig.Set(1)
	dom.Flush()
	if got := el.Value(); got != "1.0" {
		t.Errorf("equal external value: displayed %q, want typed %q", got, "1.0")
	}

	sig.Set(2)
	dom.Flush()
	if got := el.Value(); got != "2" {
		t.Errorf("different external value: displayed %q, want %q", got, "2")
	}
}
