package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// itemAttr evaluates attribute name on item the way the client binds it and
// reports whether it is present.
func itemAttr(item h.Item, name string) (string, bool) {
	var walk func(it view.Item) (string, bool)
	walk = func(it view.Item) (string, bool) {
		switch a := it.(type) {
		case view.ItemGroup:
			for _, c := range a.Items {
				if v, ok := walk(c); ok {
					return v, true
				}
			}
		case view.Attr:
			if a.Name == name && a.Set {
				return a.Value, true
			}
		case view.DynamicAttr:
			if a.Name == name {
				return a.Eval(rx.Untracked()), true
			}
		}
		return "", false
	}
	return walk(item)
}

func newDisabledMenubar(t *testing.T, n int, opts MenubarOptions) (*Menubar, func()) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	opts.Menus = make([]*Menu, n)
	for i := range opts.Menus {
		opts.Menus[i] = NewMenu(ctx, MenuOptions{Items: []MenuItem{{Label: "x"}}})
	}
	return NewMenubar(ctx, opts), owner.Dispose
}

// tabStops returns the indexes whose trigger currently has tabindex 0.
func tabStops(mb *Menubar) []int {
	var out []int
	for i := range mb.menus {
		if v, _ := itemAttr(mb.TriggerWrap(i), "tabindex"); v == "0" {
			out = append(out, i)
		}
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestMenubarDisabledNavigation covers #114: arrow, Home and End skip disabled
// triggers and exactly one enabled trigger keeps tabindex 0.
func TestMenubarDisabledNavigation(t *testing.T) {
	noLoop := false
	cases := []struct {
		name     string
		disabled []bool
		loop     *bool
		keys     []string
		wantAt   int
	}{
		{"right skips middle", []bool{false, true, false}, nil, []string{"ArrowRight"}, 2},
		{"left from first wraps past disabled", []bool{false, true, false}, nil, []string{"ArrowLeft"}, 2},
		{"right then right wraps", []bool{false, true, false}, nil, []string{"ArrowRight", "ArrowRight"}, 0},
		{"end", []bool{false, false, true}, nil, []string{"End"}, 1},
		{"home", []bool{true, false, false}, nil, []string{"End", "Home"}, 1},
		{"no loop stays at edge", []bool{false, true, false}, &noLoop, []string{"ArrowRight", "ArrowRight"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mb, dispose := newDisabledMenubar(t, len(tc.disabled), MenubarOptions{Disabled: tc.disabled, Loop: tc.loop})
			defer dispose()
			for _, k := range tc.keys {
				mb.HandleKeyDown(k)
			}
			if got := mb.ActiveIndexSignal().Peek(); got != tc.wantAt {
				t.Fatalf("active = %d, want %d", got, tc.wantAt)
			}
			if got, want := tabStops(mb), []int{tc.wantAt}; !equalInts(got, want) {
				t.Fatalf("tab stops = %v, want %v", got, want)
			}
		})
	}
}

// TestMenubarDisabledReactive toggles the middle trigger on and off.
func TestMenubarDisabledReactive(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	off := rx.New(false)
	mid := rx.New(false)
	menus := make([]*Menu, 3)
	for i := range menus {
		menus[i] = NewMenu(ctx, MenuOptions{Items: []MenuItem{{Label: "x"}}})
	}
	mb := NewMenubar(ctx, MenubarOptions{Menus: menus, DisabledFn: func(i int, tr *rx.Track) bool {
		return (i == 1 && mid.Get(tr)) || off.Get(tr)
	}})

	mb.HandleKeyDown("ArrowRight")
	if got := mb.ActiveIndexSignal().Peek(); got != 1 {
		t.Fatalf("enabled middle: active = %d, want 1", got)
	}

	// The active trigger becomes disabled: the tab stop moves to the nearest
	// enabled trigger and arrows continue from there.
	mid.Set(true)
	if got, want := tabStops(mb), []int{2}; !equalInts(got, want) {
		t.Fatalf("after disabling active: tab stops = %v, want %v", got, want)
	}
	mb.HandleKeyDown("ArrowLeft")
	if got := mb.ActiveIndexSignal().Peek(); got != 0 {
		t.Fatalf("ArrowLeft from disabled active: active = %d, want 0", got)
	}
	mb.HandleKeyDown("ArrowRight")
	if got := mb.ActiveIndexSignal().Peek(); got != 2 {
		t.Fatalf("ArrowRight over disabled middle: active = %d, want 2", got)
	}

	mid.Set(false)
	mb.HandleKeyDown("ArrowLeft")
	if got := mb.ActiveIndexSignal().Peek(); got != 1 {
		t.Fatalf("re-enabled middle: active = %d, want 1", got)
	}
	if got, want := tabStops(mb), []int{1}; !equalInts(got, want) {
		t.Fatalf("after re-enabling: tab stops = %v, want %v", got, want)
	}
}

// TestMenubarDisabledOpen checks that opening a disabled trigger's menu does
// nothing, and that disabling the open menu closes it once.
func TestMenubarDisabledOpen(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	mid := rx.New(true)
	closes := 0
	menus := make([]*Menu, 3)
	for i := range menus {
		menus[i] = NewMenu(ctx, MenuOptions{
			Items: []MenuItem{{Label: "x"}},
			OnOpenChange: func(open bool) {
				if !open {
					closes++
				}
			},
		})
	}
	mb := NewMenubar(ctx, MenubarOptions{Menus: menus, DisabledFn: func(i int, tr *rx.Track) bool {
		return i == 1 && mid.Get(tr)
	}})

	mb.OpenMenu(1)
	if menus[1].OpenSignal().Peek() || mb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("OpenMenu on disabled: open=%v active=%d, want closed/0", menus[1].OpenSignal().Peek(), mb.ActiveIndexSignal().Peek())
	}

	mb.OpenMenu(0)
	mb.HandleKeyDown("ArrowRight")
	if !menus[2].OpenSignal().Peek() || menus[1].OpenSignal().Peek() {
		t.Fatalf("ArrowRight while open: menu1=%v menu2=%v, want false/true", menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}

	mid.Set(false)
	mb.OpenMenu(1)
	closes = 0
	mid.Set(true)
	if menus[1].OpenSignal().Peek() || closes != 1 {
		t.Fatalf("disable open menu: open=%v closes=%d, want closed/1", menus[1].OpenSignal().Peek(), closes)
	}
}

// TestMenubarAllDisabled checks that nothing is focusable and nothing panics.
func TestMenubarAllDisabled(t *testing.T) {
	mb, dispose := newDisabledMenubar(t, 3, MenubarOptions{Disabled: []bool{true, true, true}})
	defer dispose()
	for _, k := range []string{"ArrowRight", "ArrowLeft", "Home", "End", "Escape"} {
		if mb.HandleKeyDown(k) {
			t.Fatalf("HandleKeyDown(%q) handled with every trigger disabled", k)
		}
	}
	mb.OpenMenu(0)
	if got := tabStops(mb); len(got) != 0 {
		t.Fatalf("tab stops = %v, want none", got)
	}
	if mb.menus[0].OpenSignal().Peek() {
		t.Fatal("menu 0 opened while disabled")
	}
	if got := mb.ActiveIndexSignal().Peek(); got != -1 {
		t.Fatalf("active = %d, want -1", got)
	}
}

// TestMenubarTabindexInvariant checks every disabled combination of three
// triggers: exactly one tab stop on an enabled trigger, none when all are off.
func TestMenubarTabindexInvariant(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		dis := []bool{mask&1 != 0, mask&2 != 0, mask&4 != 0}
		mb, dispose := newDisabledMenubar(t, 3, MenubarOptions{Disabled: dis})
		stops := tabStops(mb)
		enabled := 0
		for _, d := range dis {
			if !d {
				enabled++
			}
		}
		if enabled == 0 {
			if len(stops) != 0 {
				t.Fatalf("mask %d: tab stops = %v, want none", mask, stops)
			}
		} else if len(stops) != 1 || dis[stops[0]] {
			t.Fatalf("mask %d: tab stops = %v, want one enabled", mask, stops)
		}
		dispose()
	}
}

// TestMenubarAndToolbarIDOption covers #113: an application id is used for the
// container id and the getter, and the default stays generated.
func TestMenubarAndToolbarIDOption(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	menus := []*Menu{NewMenu(ctx, MenuOptions{Items: []MenuItem{{Label: "x"}}})}

	mb := NewMenubar(ctx, MenubarOptions{Menus: menus, ID: "editor-menus"})
	if got := mb.ID(); got != "editor-menus" {
		t.Fatalf("Menubar.ID() = %q, want editor-menus", got)
	}
	if got, _ := itemAttr(mb.Bar(), "id"); got != "editor-menus" {
		t.Fatalf("menubar id attr = %q, want editor-menus", got)
	}
	tb := NewToolbar(ctx, ToolbarOptions{Count: 1, ID: "editor-tools"})
	if got := tb.ID(); got != "editor-tools" {
		t.Fatalf("Toolbar.ID() = %q, want editor-tools", got)
	}
	if got, _ := itemAttr(tb.Toolbar(), "id"); got != "editor-tools" {
		t.Fatalf("toolbar id attr = %q, want editor-tools", got)
	}

	def := NewToolbar(ctx, ToolbarOptions{Count: 1})
	if def.ID() == "" || def.ID() == "editor-tools" {
		t.Fatalf("default Toolbar.ID() = %q, want generated", def.ID())
	}
	if got, _ := itemAttr(def.Toolbar(), "id"); got != def.ID() {
		t.Fatalf("default toolbar id attr = %q, want %q", got, def.ID())
	}
}
