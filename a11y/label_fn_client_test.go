package a11y

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ariaLabelOf evaluates the aria-label that node's root element would render
// right now, the way the client binds it, and reports whether one is present.
func ariaLabelOf(t *testing.T, node h.Node) (string, bool) {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("node is %T, want *view.ElementNode", node)
	}
	var walk func(items []view.Item) (string, bool)
	walk = func(items []view.Item) (string, bool) {
		for _, it := range items {
			switch a := it.(type) {
			case view.ItemGroup:
				if v, ok := walk(a.Items); ok {
					return v, true
				}
			case view.Attr:
				if a.Name == "aria-label" {
					return a.Value, a.Value != ""
				}
			case view.DynamicAttr:
				if a.Name == "aria-label" {
					v := a.Eval(rx.Untracked())
					return v, v != ""
				}
			}
		}
		return "", false
	}
	return walk(el.Items)
}

// TestLabelFnClientFollowsLocale runs on native and js/wasm: a locale switch
// through i18n.SetLocale changes the menubar and listbox aria-label and the
// combobox filter results without rebuilding the widgets.
func TestLabelFnClientFollowsLocale(t *testing.T) {
	table := map[string]map[string]string{
		"en": {"bar": "Main menu", "list": "Fruit", "apple": "Apple"},
		"es": {"bar": "Menu principal", "list": "Fruta", "apple": "Manzana"},
	}
	ctx, owner := rx.NewRootContext(i18n.WithLocale(context.Background(), "en"))
	t.Cleanup(owner.Dispose)
	loc := i18n.Locale(ctx)
	fn := func(key string) func(*rx.Track) string {
		return func(tr *rx.Track) string { return table[loc(tr)][key] }
	}
	mb := NewMenubar(ctx, MenubarOptions{Label: "static", LabelFn: fn("bar")})
	lb := NewListbox(ctx, ListboxOptions{Label: "static", LabelFn: fn("list")})
	cb := NewCombobox(ctx, ComboboxOptions{Options: []ComboboxOption{
		{Value: "apple", Label: "Apple", LabelFn: fn("apple")},
		{Value: "plain", Label: "Plain"},
	}})
	bar, list := h.Div(mb.Bar()), h.Div(lb.Listbox())

	tests := []struct {
		name, locale, query, wantBar, wantList string
		wantFiltered                           []int
	}{
		{"english", "en", "app", "Main menu", "Fruit", []int{0}},
		{"spanish", "es", "manz", "Menu principal", "Fruta", []int{0}},
		{"spanish hides english text", "es", "app", "Menu principal", "Fruta", nil},
		{"back to english", "en", "manz", "Main menu", "Fruit", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLocale(ctx, tc.locale)
			cb.QuerySignal().Set(tc.query)
			if got, _ := ariaLabelOf(t, bar); got != tc.wantBar {
				t.Errorf("menubar aria-label: got %q, want %q", got, tc.wantBar)
			}
			if got, _ := ariaLabelOf(t, list); got != tc.wantList {
				t.Errorf("listbox aria-label: got %q, want %q", got, tc.wantList)
			}
			got := cb.Filtered(rx.Untracked())
			if !slices.Equal(got, tc.wantFiltered) && (len(got) != 0 || len(tc.wantFiltered) != 0) {
				t.Errorf("Filtered: got %v, want %v", got, tc.wantFiltered)
			}
		})
	}
}

// TestLabelFnClientNilAndEmpty covers the fallback to Label and the empty
// string cases for the menubar and listbox names.
func TestLabelFnClientNilAndEmpty(t *testing.T) {
	live := func(*rx.Track) string { return "Live" }
	empty := func(*rx.Track) string { return "" }
	tests := []struct {
		name      string
		label     string
		labelFn   func(*rx.Track) string
		want      string
		wantExist bool
	}{
		{"nil LabelFn falls back to Label", "Static", nil, "Static", true},
		{"LabelFn wins over Label", "Static", live, "Live", true},
		{"empty Label and nil LabelFn", "", nil, "", false},
		{"empty LabelFn result", "Static", empty, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			mb := NewMenubar(ctx, MenubarOptions{Label: tc.label, LabelFn: tc.labelFn})
			lb := NewListbox(ctx, ListboxOptions{Label: tc.label, LabelFn: tc.labelFn})
			for name, node := range map[string]h.Node{"menubar": h.Div(mb.Bar()), "listbox": h.Div(lb.Listbox())} {
				got, ok := ariaLabelOf(t, node)
				if got != tc.want || ok != tc.wantExist {
					t.Errorf("%s aria-label: got %q (present %v), want %q (present %v)", name, got, ok, tc.want, tc.wantExist)
				}
			}
		})
	}
}
