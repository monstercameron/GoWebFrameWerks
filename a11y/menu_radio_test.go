//go:build !js || !wasm

package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestMenuItemRadioRole(t *testing.T) {
	lang := rx.New("en")
	word := rx.New(false)
	var m *Menu
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		radio := func(id, label string) MenuItem {
			return MenuItem{ID: id, Label: label, Radio: true,
				CheckedFn: func(tr *rx.Track) bool { return lang.Get(tr) == id },
				OnSelect:  func() { lang.Set(id) }}
		}
		m = NewMenu(ctx, MenuOptions{Items: []MenuItem{
			{ID: "mr-save", Label: "Save"},
			{ID: "mr-wrap", Label: "Wrap", CheckedFn: word.Get, OnSelect: func() { word.Set(!word.Peek()) }},
			radio("en", "English"),
			radio("fr", "French"),
			{ID: "mr-orphan", Label: "Orphan", Radio: true},
		}})
		return h.Div(
			h.Button(m.Trigger(), h.T("Menu")),
			h.Div(m.Menu(),
				h.Button(m.Item(0), h.TestID("i0")), h.Button(m.Item(1), h.TestID("i1")),
				h.Button(m.Item(2), h.TestID("i2")), h.Button(m.Item(3), h.TestID("i3")),
				h.Button(m.Item(4), h.TestID("i4"))),
		)
	})

	for i, want := range []string{"menuitem", "menuitemcheckbox", "menuitemradio", "menuitemradio", "menuitem"} {
		if got, _ := dom.ByTestID("i" + string(rune('0'+i))).Attr("role"); got != want {
			t.Errorf("item %d role = %q, want %q", i, got, want)
		}
	}
	if _, has := dom.ByTestID("i4").Attr("aria-checked"); has {
		t.Error("Radio without CheckedFn must not render aria-checked")
	}
	checked := func(id string) string { v, _ := dom.ByTestID(id).Attr("aria-checked"); return v }
	if checked("i2") != "true" || checked("i3") != "false" {
		t.Fatalf("initial aria-checked = %q/%q, want true/false", checked("i2"), checked("i3"))
	}

	// Keyboard: arrow down to the French item, then activate it.
	m.Show()
	dom.Flush()
	m.HandleMenuKey("End") // last enabled is the orphan item
	m.HandleMenuKey("ArrowUp")
	if got := m.ActiveIndexSignal().Peek(); got != 3 {
		t.Fatalf("active index after End, ArrowUp = %d, want 3", got)
	}
	m.Select(3)
	dom.Flush()
	if checked("i2") != "false" || checked("i3") != "true" {
		t.Fatalf("aria-checked after selecting French = %q/%q, want false/true", checked("i2"), checked("i3"))
	}
}
