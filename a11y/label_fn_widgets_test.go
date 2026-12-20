//go:build !js || !wasm

package a11y_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// labelFnPage builds a menubar, a listbox and a combobox whose names and
// option labels come from a per-locale table read through the locale on ctx.
type labelFnPage struct {
	menubar  *a11y.Menubar
	listbox  *a11y.Listbox
	combobox *a11y.Combobox
	node     h.Node
}

var labelFnTable = map[string]map[string]string{
	"en": {"bar": "Main menu", "list": "Fruit", "apple": "Apple", "pear": "Pear"},
	"es": {"bar": "Menu principal", "list": "Fruta", "apple": "Manzana", "pear": "Pera"},
}

func labelFnLookup(ctx context.Context, key string) func(*rx.Track) string {
	loc := i18n.Locale(ctx)
	return func(t *rx.Track) string { return labelFnTable[loc(t)][key] }
}

func newLabelFnPage(ctx context.Context) *labelFnPage {
	p := &labelFnPage{}
	p.menubar = a11y.NewMenubar(ctx, a11y.MenubarOptions{Label: "static bar", LabelFn: labelFnLookup(ctx, "bar")})
	p.listbox = a11y.NewListbox(ctx, a11y.ListboxOptions{
		Label:   "static list",
		LabelFn: labelFnLookup(ctx, "list"),
		Options: []a11y.ListboxOption{{Value: "apple", Label: "Apple", LabelFn: labelFnLookup(ctx, "apple")}},
	})
	p.combobox = a11y.NewCombobox(ctx, a11y.ComboboxOptions{
		Options: []a11y.ComboboxOption{
			{Value: "apple", Label: "Apple", LabelFn: labelFnLookup(ctx, "apple")},
			{Value: "pear", Label: "Pear", LabelFn: labelFnLookup(ctx, "pear")},
			{Value: "plain", Label: "Plain"},
		},
	})
	p.node = h.Div(
		h.Div(p.menubar.Bar(), h.TestID("bar")),
		h.Div(p.listbox.Listbox(), h.TestID("list")),
	)
	return p
}

func TestMenubarListboxLabelFnFollowsLocale(t *testing.T) {
	var p *labelFnPage
	var ctx context.Context
	dom := testkit.Mount(t, func(c context.Context) h.Node {
		ctx = c
		p = newLabelFnPage(c)
		return p.node
	})
	tests := []struct {
		name, locale, testID, want string
	}{
		{"menubar en", "en", "bar", "Main menu"},
		{"listbox en", "en", "list", "Fruit"},
		{"menubar es", "es", "bar", "Menu principal"},
		{"listbox es", "es", "list", "Fruta"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLocale(ctx, tc.locale)
			dom.Flush()
			got, _ := dom.ByTestID(tc.testID).Attr("aria-label")
			if got != tc.want {
				t.Fatalf("aria-label: got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestComboboxFilterFollowsLocale(t *testing.T) {
	var p *labelFnPage
	var ctx context.Context
	testkit.Mount(t, func(c context.Context) h.Node {
		ctx = c
		p = newLabelFnPage(c)
		return p.node
	})
	tests := []struct {
		name, locale, query string
		want                []int
	}{
		{"english query matches english text", "en", "app", []int{0}},
		{"spanish query finds nothing in english", "en", "manz", nil},
		{"spanish query matches after switch", "es", "manz", []int{0}},
		{"english query finds nothing in spanish", "es", "app", nil},
		{"static option still matches", "es", "plain", []int{2}},
		{"empty query matches all", "es", "", []int{0, 1, 2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLocale(ctx, tc.locale)
			p.combobox.QuerySignal().Set(tc.query)
			got := p.combobox.Filtered(rx.Untracked())
			if !slices.Equal(got, tc.want) && (len(got) != 0 || len(tc.want) != 0) {
				t.Fatalf("Filtered: got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestComboboxFilterFollowsSwitchWithoutQueryChange(t *testing.T) {
	var p *labelFnPage
	var ctx context.Context
	testkit.Mount(t, func(c context.Context) h.Node {
		ctx = c
		p = newLabelFnPage(c)
		return p.node
	})
	p.combobox.QuerySignal().Set("pera")
	if got := p.combobox.Filtered(rx.Untracked()); len(got) != 0 {
		t.Fatalf("english: got %v, want none", got)
	}
	i18n.SetLocale(ctx, "es")
	if got := p.combobox.Filtered(rx.Untracked()); !slices.Equal(got, []int{1}) {
		t.Fatalf("after switch: got %v, want [1]", got)
	}
}

func TestLabelFnFallbackAndEmpty(t *testing.T) {
	empty := func(*rx.Track) string { return "" }
	tests := []struct {
		name      string
		label     string
		labelFn   func(*rx.Track) string
		want      string
		wantExist bool
	}{
		{"nil LabelFn falls back to Label", "Static", nil, "Static", true},
		{"LabelFn wins over Label", "Static", func(*rx.Track) string { return "Live" }, "Live", true},
		{"empty Label and nil LabelFn omit the attribute", "", nil, "", false},
		{"empty LabelFn result omits the attribute", "Static", empty, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dom := testkit.Mount(t, func(ctx context.Context) h.Node {
				mb := a11y.NewMenubar(ctx, a11y.MenubarOptions{Label: tc.label, LabelFn: tc.labelFn})
				lb := a11y.NewListbox(ctx, a11y.ListboxOptions{Label: tc.label, LabelFn: tc.labelFn})
				return h.Div(
					h.Div(mb.Bar(), h.TestID("bar")),
					h.Div(lb.Listbox(), h.TestID("list")),
				)
			})
			for _, id := range []string{"bar", "list"} {
				got, ok := dom.ByTestID(id).Attr("aria-label")
				if ok != tc.wantExist || got != tc.want {
					t.Fatalf("%s aria-label: got %q (present %v), want %q (present %v)", id, got, ok, tc.want, tc.wantExist)
				}
			}
		})
	}
}

func TestMenubarListboxLabelFnSSR(t *testing.T) {
	mux := router.New()
	mux.Handle("/", router.Page(func(ctx context.Context, _ *router.Context) router.Component {
		return labelFnComponent{node: newLabelFnPage(ctx).node}
	}))
	a := app.New(mux, app.WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es"}}))
	tests := []struct {
		name, locale string
		want         []string
	}{
		{"english", "en", []string{`aria-label="Main menu"`, `aria-label="Fruit"`}},
		{"spanish", "es", []string{`aria-label="Menu principal"`, `aria-label="Fruta"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.New(t, testkit.WithApp(a), testkit.WithLocale(tc.locale))
			res := env.RenderSSR("/")
			for _, want := range tc.want {
				if !strings.Contains(res.HTML, want) {
					t.Errorf("SSR HTML missing %s", want)
				}
			}
			if strings.Contains(res.HTML, "static bar") || strings.Contains(res.HTML, "static list") {
				t.Errorf("SSR HTML used the static Label instead of LabelFn")
			}
		})
	}
}

type labelFnComponent struct{ node h.Node }

func (c labelFnComponent) View(context.Context) h.Node { return c.node }
