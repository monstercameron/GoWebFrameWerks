//go:build !js || !wasm

package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestLabelFnFollowsLocale covers issue #40: labels supplied as LabelFn or
// SkipLinkFn update in place when the signal they read changes, without the
// widget being rebuilt.
func TestLabelFnFollowsLocale(t *testing.T) {
	locale := rx.New("en")
	labels := map[string]map[string]string{
		"en": {"copy": "Copy", "option": "Go", "skip": "Skip to main"},
		"es": {"copy": "Copiar", "option": "Ir", "skip": "Saltar al contenido"},
	}
	label := func(key string) func(*rx.Track) string {
		return func(tr *rx.Track) string { return labels[locale.Get(tr)][key] }
	}

	var (
		menu *Menu
		cb   *Combobox
	)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		menu = NewMenu(ctx, MenuOptions{
			Items: []MenuItem{{ID: "fn-copy", Label: "Copy", LabelFn: label("copy")}},
		})
		cb = NewCombobox(ctx, ComboboxOptions{
			Options: []ComboboxOption{{Value: "go", Label: "Go", LabelFn: label("option")}},
		})
		return h.Div(
			h.Div(SkipLinkFn("main", label("skip")), h.TestID("skip")),
			h.Div(menu.Panel(nil), h.TestID("menu")),
			h.Div(cb.Panel(nil), h.TestID("combo")),
		)
	})

	menu.OpenSignal().Set(true)
	cb.OpenSignal().Set(true)

	tests := []struct {
		name   string
		lang   string
		testID string
		want   string
	}{
		{name: "skip link english", lang: "en", testID: "skip", want: "Skip to main"},
		{name: "menu item english", lang: "en", testID: "menu", want: "Copy"},
		{name: "combobox option english", lang: "en", testID: "combo", want: "Go"},
		{name: "skip link after switch", lang: "es", testID: "skip", want: "Saltar al contenido"},
		{name: "menu item after switch", lang: "es", testID: "menu", want: "Copiar"},
		{name: "combobox option after switch", lang: "es", testID: "combo", want: "Ir"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			locale.Set(tc.lang)
			if got := dom.ByTestID(tc.testID).Text(); got != tc.want {
				t.Fatalf("text: got %q, want %q", got, tc.want)
			}
		})
	}
}
