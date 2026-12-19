//go:build !js || !wasm

package a11y_test

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func ptrBool(v bool) *bool { return &v }

func TestMenubarNavigationCoordinationAndEscape(t *testing.T) {
	var (
		mb    *a11y.Menubar
		menus []*a11y.Menu
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		fileMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
			Items: []a11y.MenuItem{
				{Label: "New"},
				{Label: "Open"},
			},
		})
		editMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
			Items: []a11y.MenuItem{
				{Label: "Undo"},
				{Label: "Redo"},
			},
		})
		viewMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
			Items: []a11y.MenuItem{
				{Label: "Zoom In"},
				{Label: "Zoom Out"},
			},
		})
		menus = []*a11y.Menu{fileMenu, editMenu, viewMenu}
		mb = a11y.NewMenubar(ctx, a11y.MenubarOptions{
			Menus: menus,
			Label: "Application menu",
		})

		labels := []string{"File", "Edit", "View"}
		children := make([]h.Item, 0, len(menus)+2)
		children = append(children, mb.Bar())
		children = append(children, h.Span(
			h.Attr("data-testid", "any-open"),
			h.Text(func(tr *rx.Track) string {
				if mb.IsAnyOpen(tr) {
					return "open"
				}
				return "closed"
			}),
		))
		for i, m := range menus {
			idx := i
			menu := m
			itemNodes := make([]h.Item, 0, 3)
			itemNodes = append(itemNodes, h.Items(menu.Menu()))
			for j := 0; j < 2; j++ {
				itemNodes = append(itemNodes, h.Button(
					h.Items(menu.Item(j)),
					h.TestID("menu-"+string(rune('0'+idx))+"-item-"+string(rune('0'+j))),
				))
			}
			children = append(children, h.Div(
				h.Button(
					h.Items(menu.Trigger()),
					mb.TriggerWrap(idx),
					h.T(labels[idx]),
				),
				h.Div(itemNodes...),
			))
		}
		return h.Div(children...)
	})

	bar := dom.ByRole("menubar", "Application menu")
	if !bar.Exists() {
		t.Fatal("expected menubar element with role=menubar and aria-label")
	}
	if v, _ := bar.Attr("id"); v != mb.ID() {
		t.Fatalf("menubar id = %q, want %q", v, mb.ID())
	}

	trig0 := dom.ByRole("menuitem", "File")
	trig1 := dom.ByRole("menuitem", "Edit")
	trig2 := dom.ByRole("menuitem", "View")

	// Initial roving tabindex: trigger 0 is "0", others "-1".
	if v, _ := trig0.Attr("tabindex"); v != "0" {
		t.Fatalf("trig0 initial tabindex = %q, want 0", v)
	}
	if v, _ := trig1.Attr("tabindex"); v != "-1" {
		t.Fatalf("trig1 initial tabindex = %q, want -1", v)
	}
	if mb.IsAnyOpen(rx.Untracked()) || dom.ByTestID("any-open").Text() != "closed" {
		t.Fatalf("expected initially closed, AnyOpen=%v text=%q", mb.IsAnyOpen(rx.Untracked()), dom.ByTestID("any-open").Text())
	}

	// Closed state: ArrowRight / ArrowLeft / Home / End move real DOM focus across triggers.
	trig0.KeyDown("ArrowRight")
	if dom.FocusedID() != menus[1].TriggerID() || mb.ActiveIndexSignal().Peek() != 1 {
		t.Fatalf("ArrowRight closed: focused=%q active=%d, want %q/1", dom.FocusedID(), mb.ActiveIndexSignal().Peek(), menus[1].TriggerID())
	}
	if v, _ := trig1.Attr("tabindex"); v != "0" {
		t.Fatalf("trig1 tabindex after move = %q, want 0", v)
	}
	if v, _ := trig0.Attr("tabindex"); v != "-1" {
		t.Fatalf("trig0 tabindex after move = %q, want -1", v)
	}

	// Wrap forward from last trigger -> first trigger.
	trig1.KeyDown("End")
	if dom.FocusedID() != menus[2].TriggerID() || mb.ActiveIndexSignal().Peek() != 2 {
		t.Fatalf("End closed: focused=%q active=%d, want %q/2", dom.FocusedID(), mb.ActiveIndexSignal().Peek(), menus[2].TriggerID())
	}
	trig2.KeyDown("ArrowRight")
	if dom.FocusedID() != menus[0].TriggerID() || mb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("ArrowRight wrap closed: focused=%q active=%d, want %q/0", dom.FocusedID(), mb.ActiveIndexSignal().Peek(), menus[0].TriggerID())
	}
	// Wrap backward from first trigger -> last trigger, then Home -> first.
	trig0.KeyDown("ArrowLeft")
	if dom.FocusedID() != menus[2].TriggerID() || mb.ActiveIndexSignal().Peek() != 2 {
		t.Fatalf("ArrowLeft wrap closed: focused=%q active=%d, want %q/2", dom.FocusedID(), mb.ActiveIndexSignal().Peek(), menus[2].TriggerID())
	}
	trig2.KeyDown("Home")
	if dom.FocusedID() != menus[0].TriggerID() || mb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("Home closed: focused=%q active=%d, want %q/0", dom.FocusedID(), mb.ActiveIndexSignal().Peek(), menus[0].TriggerID())
	}

	// Click trigger 0 opens File menu; AnyOpen reacts to true.
	trig0.Click()
	if !menus[0].OpenSignal().Peek() || menus[1].OpenSignal().Peek() || menus[2].OpenSignal().Peek() {
		t.Fatalf("expected only menu 0 open: [%v %v %v]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}
	if !mb.IsAnyOpen(rx.Untracked()) || dom.ByTestID("any-open").Text() != "open" {
		t.Fatalf("expected AnyOpen=true, text=%q", dom.ByTestID("any-open").Text())
	}

	// Pressing ArrowRight on an open menu's menuitem bubbles to Menubar,
	// closing menu 0 and opening menu 1.
	menu0Item0 := dom.ByTestID("menu-0-item-0")
	if !menu0Item0.Exists() {
		t.Fatal("expected mounted menuitem")
	}
	menu0Item0.KeyDown("ArrowRight")
	if menus[0].OpenSignal().Peek() || !menus[1].OpenSignal().Peek() || menus[2].OpenSignal().Peek() {
		t.Fatalf("ArrowRight while open: [%v %v %v], want [false true false]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}
	if mb.ActiveIndexSignal().Peek() != 1 {
		t.Fatalf("ActiveMenu after ArrowRight open = %d, want 1", mb.ActiveIndexSignal().Peek())
	}

	// ArrowRight again opens menu 2, and ArrowRight wraps to menu 0.
	bar.KeyDown("ArrowRight")
	if !menus[2].OpenSignal().Peek() || menus[1].OpenSignal().Peek() {
		t.Fatalf("expected menu 2 open, got [%v %v %v]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}
	bar.KeyDown("ArrowRight")
	if !menus[0].OpenSignal().Peek() || menus[2].OpenSignal().Peek() {
		t.Fatalf("expected wrap to menu 0 open, got [%v %v %v]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}

	// ArrowLeft while open wraps backward to menu 2.
	bar.KeyDown("ArrowLeft")
	if !menus[2].OpenSignal().Peek() || menus[0].OpenSignal().Peek() {
		t.Fatalf("expected ArrowLeft wrap to menu 2 open, got [%v %v %v]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}

	// Clicking another trigger closes the previously open menu and opens the clicked one.
	trig1.Click()
	if !menus[1].OpenSignal().Peek() || menus[2].OpenSignal().Peek() {
		t.Fatalf("after clicking trig1: [%v %v %v], want [false true false]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}

	// Direct Menu.Show() on sibling menu also closes other menus via reactive coordination.
	menus[0].Show()
	dom.Flush()
	if !menus[0].OpenSignal().Peek() || menus[1].OpenSignal().Peek() {
		t.Fatalf("after direct menus[0].Show(): [%v %v %v], want [true false false]", menus[0].OpenSignal().Peek(), menus[1].OpenSignal().Peek(), menus[2].OpenSignal().Peek())
	}

	// Home/End while a menu is open are not hijacked by Menubar (returns false).
	if mb.HandleKeyDown("Home") || mb.HandleKeyDown("End") {
		t.Fatal("Menubar.HandleKeyDown(Home/End) should return false while a menu is open")
	}

	// Escape closes all menus and returns real DOM focus to the active trigger.
	menus[2].Show()
	dom.Flush()
	bar.KeyDown("Escape")
	if mb.IsAnyOpen(rx.Untracked()) || dom.ByTestID("any-open").Text() != "closed" {
		t.Fatalf("expected all menus closed after Escape, AnyOpen=%v", mb.IsAnyOpen(rx.Untracked()))
	}
	if dom.FocusedID() != menus[2].TriggerID() {
		t.Fatalf("after Escape focused=%q, want %q", dom.FocusedID(), menus[2].TriggerID())
	}

	// CloseAll closes any open menu programmatically.
	mb.OpenMenu(1)
	dom.Flush()
	if !menus[1].OpenSignal().Peek() {
		t.Fatal("expected menu 1 open after OpenMenu(1)")
	}
	mb.CloseAll()
	dom.Flush()
	if mb.IsAnyOpen(rx.Untracked()) {
		t.Fatal("expected AnyOpen=false after CloseAll()")
	}
	// Escape when no menu is open must return false so enclosing widgets (e.g. Dialog) still see it.
	if mb.HandleKeyDown("Escape") {
		t.Fatal("expected Menubar.HandleKeyDown(Escape) to return false when no menu is open")
	}
}

func TestMenubarNoLoopAndEdgeCases(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	m0 := a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{{Label: "A"}}})
	m1 := a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{{Label: "B"}}})
	mb := a11y.NewMenubar(ctx, a11y.MenubarOptions{
		Menus: []*a11y.Menu{m0, m1},
		Loop:  ptrBool(false),
	})

	mb.HandleKeyDown("ArrowLeft")
	if mb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("ArrowLeft at 0 with Loop=false: got %d, want 0", mb.ActiveIndexSignal().Peek())
	}
	mb.HandleKeyDown("ArrowRight")
	if mb.ActiveIndexSignal().Peek() != 1 {
		t.Fatalf("ArrowRight to 1: got %d, want 1", mb.ActiveIndexSignal().Peek())
	}
	mb.HandleKeyDown("ArrowRight")
	if mb.ActiveIndexSignal().Peek() != 1 {
		t.Fatalf("ArrowRight at end with Loop=false: got %d, want 1", mb.ActiveIndexSignal().Peek())
	}

	// Open clamping with Loop=false.
	m1.Show()
	mb.HandleKeyDown("ArrowRight")
	if !m1.OpenSignal().Peek() || m0.OpenSignal().Peek() {
		t.Fatal("ArrowRight at end while open with Loop=false should stay on m1")
	}

	// Empty menubar & out-of-range TriggerWrap do not panic.
	empty := a11y.NewMenubar(ctx, a11y.MenubarOptions{})
	if empty.IsAnyOpen(nil) {
		t.Fatal("empty menubar should not report AnyOpen")
	}
	if empty.HandleKeyDown("ArrowRight") {
		t.Fatal("empty menubar HandleKeyDown should return false")
	}
	if empty.TriggerWrap(0) != nil || mb.TriggerWrap(-1) != nil || mb.TriggerWrap(5) != nil {
		t.Fatal("out-of-range TriggerWrap should return nil")
	}
}

func TestListboxRovingFocusDisabledFnSelectionAndTypeahead(t *testing.T) {
	dynDisabled := rx.New(true)
	var (
		lb      *a11y.Listbox
		changes []string
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		lb = a11y.NewListbox(ctx, a11y.ListboxOptions{
			Label:       "Favorite fruit",
			Orientation: a11y.OrientationVertical,
			Options: []a11y.ListboxOption{
				{ID: "opt-apple", Value: "apple", Label: "Apple"},
				{Value: "apricot", Label: "Apricot", Disabled: true},
				{Value: "banana", Label: "Banana", DisabledFn: func(tr *rx.Track) bool { return dynDisabled.Get(tr) }},
				{Value: "cherry", Label: "Cherry"},
				{Value: "coconut", Label: "Coconut"},
			},
			OnChange: func(value string, _ int) {
				changes = append(changes, value)
			},
		})

		items := make([]h.Item, 0, 6)
		items = append(items, lb.Listbox())
		for i, lbl := range []string{"Apple", "Apricot", "Banana", "Cherry", "Coconut"} {
			items = append(items, h.Div(lb.Option(i), h.T(lbl)))
		}
		return h.Div(items...)
	})

	box := dom.ByRole("listbox", "Favorite fruit")
	if !box.Exists() {
		t.Fatal("expected listbox with role=listbox and aria-label")
	}
	if v, _ := box.Attr("aria-orientation"); v != "vertical" {
		t.Fatalf("aria-orientation = %q, want vertical", v)
	}

	opts := dom.QueryAll("option")
	if len(opts) != 5 {
		t.Fatalf("expected 5 option elements, got %d", len(opts))
	}
	if v, _ := opts[0].Attr("id"); v != "opt-apple" {
		t.Fatalf("custom option id = %q, want opt-apple", v)
	}
	if v, _ := opts[0].Attr("tabindex"); v != "0" {
		t.Fatalf("initial focused option tabindex = %q, want 0", v)
	}
	if v, _ := opts[0].Attr("data-active"); v != "true" {
		t.Fatalf("initial focused option data-active = %q, want true", v)
	}
	if v, _ := opts[1].Attr("aria-disabled"); v != "true" {
		t.Fatalf("static disabled aria-disabled = %q, want true", v)
	}
	if v, _ := opts[2].Attr("aria-disabled"); v != "true" {
		t.Fatalf("reactive disabled aria-disabled = %q, want true", v)
	}

	// Vertical listbox ignores ArrowLeft/ArrowRight.
	if lb.HandleKeyDown("ArrowRight") || lb.HandleKeyDown("ArrowLeft") {
		t.Fatal("vertical listbox must ignore ArrowRight/ArrowLeft")
	}

	// ArrowDown skips static disabled (1: Apricot) AND reactive disabled (2: Banana) -> lands on 3 (Cherry).
	opts[0].KeyDown("ArrowDown")
	if lb.FocusedIndexSignal().Peek() != 3 || dom.FocusedID() != lb.OptionID(3) {
		t.Fatalf("ArrowDown skip disabled: focusedIdx=%d focusedID=%q, want 3/%q", lb.FocusedIndexSignal().Peek(), dom.FocusedID(), lb.OptionID(3))
	}
	if v, _ := opts[3].Attr("tabindex"); v != "0" {
		t.Fatalf("option 3 tabindex = %q, want 0", v)
	}
	if v, _ := opts[0].Attr("tabindex"); v != "-1" {
		t.Fatalf("option 0 tabindex = %q, want -1", v)
	}

	// Enter selects focused option (Cherry).
	opts[3].KeyDown("Enter")
	if lb.SelectedSignal().Peek() != "cherry" {
		t.Fatalf("Selected after Enter = %q, want cherry", lb.SelectedSignal().Peek())
	}
	if v, _ := opts[3].Attr("aria-selected"); v != "true" {
		t.Fatalf("option 3 aria-selected = %q, want true", v)
	}

	// Re-enable option 2 (Banana) via reactive signal -> aria-disabled flips to "false" and ArrowUp visits it!
	dynDisabled.Set(false)
	dom.Flush()
	if v, _ := opts[2].Attr("aria-disabled"); v != "false" {
		t.Fatalf("option 2 aria-disabled after enable = %q, want false", v)
	}
	opts[3].KeyDown("ArrowUp")
	if lb.FocusedIndexSignal().Peek() != 2 || dom.FocusedID() != lb.OptionID(2) {
		t.Fatalf("ArrowUp to newly enabled option: focusedIdx=%d focusedID=%q, want 2/%q", lb.FocusedIndexSignal().Peek(), dom.FocusedID(), lb.OptionID(2))
	}

	// Space selects Banana.
	opts[2].KeyDown(" ")
	if lb.SelectedSignal().Peek() != "banana" {
		t.Fatalf("Selected after Space = %q, want banana", lb.SelectedSignal().Peek())
	}

	// Typeahead 'c' cycles Cherry (3) -> Coconut (4) -> Cherry (3), moving real DOM focus.
	opts[2].KeyDown("c")
	if lb.FocusedIndexSignal().Peek() != 3 || dom.FocusedID() != lb.OptionID(3) {
		t.Fatalf("typeahead 'c' #1: focusedIdx=%d focusedID=%q, want 3/%q", lb.FocusedIndexSignal().Peek(), dom.FocusedID(), lb.OptionID(3))
	}
	opts[3].KeyDown("C")
	if lb.FocusedIndexSignal().Peek() != 4 || dom.FocusedID() != lb.OptionID(4) {
		t.Fatalf("typeahead 'C' #2: focusedIdx=%d focusedID=%q, want 4/%q", lb.FocusedIndexSignal().Peek(), dom.FocusedID(), lb.OptionID(4))
	}

	// Disable Banana again -> typeahead 'b' must not match, and click / SelectValue on disabled is ignored.
	dynDisabled.Set(true)
	dom.Flush()
	if lb.HandleKeyDown("b") {
		t.Fatal("typeahead 'b' should not match reactively disabled Banana")
	}
	opts[2].Click()
	lb.SelectValue("apricot")
	if lb.SelectedSignal().Peek() != "banana" {
		t.Fatalf("disabled click/SelectValue mutated selection to %q", lb.SelectedSignal().Peek())
	}

	// Home / End move real DOM focus to first / last enabled options.
	opts[4].KeyDown("Home")
	if lb.FocusedIndexSignal().Peek() != 0 || dom.FocusedID() != "opt-apple" {
		t.Fatalf("Home: focusedIdx=%d focusedID=%q, want 0/opt-apple", lb.FocusedIndexSignal().Peek(), dom.FocusedID())
	}
	opts[0].KeyDown("End")
	if lb.FocusedIndexSignal().Peek() != 4 || dom.FocusedID() != lb.OptionID(4) {
		t.Fatalf("End: focusedIdx=%d focusedID=%q, want 4/%q", lb.FocusedIndexSignal().Peek(), dom.FocusedID(), lb.OptionID(4))
	}

	// Click enabled option selects & focuses it.
	opts[0].Click()
	if lb.SelectedSignal().Peek() != "apple" || dom.FocusedID() != "opt-apple" {
		t.Fatalf("after click Apple: selected=%q focusedID=%q", lb.SelectedSignal().Peek(), dom.FocusedID())
	}

	// SelectValue selects enabled option programmatically.
	lb.SelectValue("coconut")
	dom.Flush()
	if lb.SelectedSignal().Peek() != "coconut" || lb.FocusedIndexSignal().Peek() != 4 {
		t.Fatalf("after SelectValue(coconut): selected=%q focusedIdx=%d", lb.SelectedSignal().Peek(), lb.FocusedIndexSignal().Peek())
	}

	wantChanges := []string{"cherry", "banana", "apple", "coconut"}
	if !slices.Equal(changes, wantChanges) {
		t.Fatalf("OnChange sequence = %v, want %v", changes, wantChanges)
	}
}

func TestListboxHorizontalNoLoopAndInitialValue(t *testing.T) {
	var lb *a11y.Listbox
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		lb = a11y.NewListbox(ctx, a11y.ListboxOptions{
			Orientation:  a11y.OrientationHorizontal,
			InitialValue: "m",
			Loop:         ptrBool(false),
			Options: []a11y.ListboxOption{
				{ID: "sz-s", Value: "s", Label: "Small"},
				{ID: "sz-m", Value: "m", Label: "Medium"},
				{ID: "sz-l", Value: "l", Label: "Large"},
			},
		})
		return h.Div(
			lb.Listbox(),
			h.Div(lb.Option(0), h.T("Small")),
			h.Div(lb.Option(1), h.T("Medium")),
			h.Div(lb.Option(2), h.T("Large")),
		)
	})

	box := dom.ByRole("listbox")
	if v, _ := box.Attr("aria-orientation"); v != "horizontal" {
		t.Fatalf("aria-orientation = %q, want horizontal", v)
	}
	if lb.SelectedSignal().Peek() != "m" || lb.FocusedIndexSignal().Peek() != 1 {
		t.Fatalf("initial state: selected=%q focused=%d, want m/1", lb.SelectedSignal().Peek(), lb.FocusedIndexSignal().Peek())
	}

	opts := dom.QueryAll("option")
	opts[1].KeyDown("ArrowRight")
	if dom.FocusedID() != "sz-l" || lb.FocusedIndexSignal().Peek() != 2 {
		t.Fatalf("ArrowRight: focusedID=%q idx=%d, want sz-l/2", dom.FocusedID(), lb.FocusedIndexSignal().Peek())
	}
	// Clamped at end when Loop=false.
	opts[2].KeyDown("ArrowRight")
	if dom.FocusedID() != "sz-l" || lb.FocusedIndexSignal().Peek() != 2 {
		t.Fatalf("ArrowRight clamp: focusedID=%q idx=%d, want sz-l/2", dom.FocusedID(), lb.FocusedIndexSignal().Peek())
	}
	opts[2].KeyDown("ArrowLeft")
	if dom.FocusedID() != "sz-m" || lb.FocusedIndexSignal().Peek() != 1 {
		t.Fatalf("ArrowLeft: focusedID=%q idx=%d, want sz-m/1", dom.FocusedID(), lb.FocusedIndexSignal().Peek())
	}
	// ArrowDown/ArrowUp also work when Orientation is zero-value/horizontal.
	opts[1].KeyDown("ArrowUp")
	if dom.FocusedID() != "sz-s" || lb.FocusedIndexSignal().Peek() != 0 {
		t.Fatalf("ArrowUp: focusedID=%q idx=%d, want sz-s/0", dom.FocusedID(), lb.FocusedIndexSignal().Peek())
	}

	// Edge cases: empty listbox & out-of-range Option.
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	empty := a11y.NewListbox(ctx, a11y.ListboxOptions{})
	if empty.FocusedIndexSignal().Peek() != -1 {
		t.Fatalf("empty listbox FocusedIndex = %d, want -1", empty.FocusedIndexSignal().Peek())
	}
	if empty.Option(0) != nil || lb.Option(-1) != nil {
		t.Fatal("out-of-range Option should return nil")
	}
}

func TestToolbarHorizontalVerticalRovingFocusAndComposition(t *testing.T) {
	t.Run("horizontal with loop and single-item composition", func(t *testing.T) {
		var tb *a11y.Toolbar
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			tb = a11y.NewToolbar(ctx, a11y.ToolbarOptions{
				Count: 3,
				Label: "Formatting",
			})
			return h.Div(
				tb.Toolbar(),
				h.Button(h.ID("btn-bold"), tb.Item(0), h.T("Bold")),
				h.Button(tb.Item(1), h.ID("btn-italic"), h.T("Italic")),
				h.Button(h.ID("btn-underline"), tb.Item(2), h.T("Underline")),
			)
		})

		bar := dom.ByRole("toolbar", "Formatting")
		if !bar.Exists() {
			t.Fatal("expected toolbar with role=toolbar and aria-label=Formatting")
		}
		if v, _ := bar.Attr("aria-orientation"); v != "horizontal" {
			t.Fatalf("aria-orientation = %q, want horizontal", v)
		}

		b0 := dom.ByRole("button", "Bold")
		b1 := dom.ByRole("button", "Italic")
		b2 := dom.ByRole("button", "Underline")

		// Caller-supplied IDs are preserved regardless of order relative to tb.Item(i).
		if v, _ := b0.Attr("id"); v != "btn-bold" {
			t.Fatalf("b0 id = %q, want btn-bold", v)
		}
		if v, _ := b1.Attr("id"); v != "btn-italic" {
			t.Fatalf("b1 id = %q, want btn-italic", v)
		}

		// Initial roving tabindex.
		if v, _ := b0.Attr("tabindex"); v != "0" {
			t.Fatalf("b0 tabindex = %q, want 0", v)
		}
		if v, _ := b1.Attr("tabindex"); v != "-1" {
			t.Fatalf("b1 tabindex = %q, want -1", v)
		}

		// Vertical keys are ignored in horizontal toolbar.
		if tb.HandleKeyDown("ArrowDown") || tb.HandleKeyDown("ArrowUp") {
			t.Fatal("horizontal toolbar must ignore ArrowDown/ArrowUp")
		}

		// ArrowRight moves real DOM focus and updates tabindex.
		b0.KeyDown("ArrowRight")
		if dom.FocusedID() != "btn-italic" || tb.FocusedIndexSignal().Peek() != 1 {
			t.Fatalf("ArrowRight #1: focusedID=%q idx=%d, want btn-italic/1", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		if v, _ := b1.Attr("tabindex"); v != "0" {
			t.Fatalf("b1 tabindex after ArrowRight = %q, want 0", v)
		}
		if v, _ := b0.Attr("tabindex"); v != "-1" {
			t.Fatalf("b0 tabindex after ArrowRight = %q, want -1", v)
		}

		// End -> btn-underline; ArrowRight wraps -> btn-bold; ArrowLeft wraps -> btn-underline; Home -> btn-bold.
		b1.KeyDown("End")
		if dom.FocusedID() != "btn-underline" || tb.FocusedIndexSignal().Peek() != 2 {
			t.Fatalf("End: focusedID=%q idx=%d, want btn-underline/2", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		b2.KeyDown("ArrowRight")
		if dom.FocusedID() != "btn-bold" || tb.FocusedIndexSignal().Peek() != 0 {
			t.Fatalf("ArrowRight wrap: focusedID=%q idx=%d, want btn-bold/0", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		b0.KeyDown("ArrowLeft")
		if dom.FocusedID() != "btn-underline" || tb.FocusedIndexSignal().Peek() != 2 {
			t.Fatalf("ArrowLeft wrap: focusedID=%q idx=%d, want btn-underline/2", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		b2.KeyDown("Home")
		if dom.FocusedID() != "btn-bold" || tb.FocusedIndexSignal().Peek() != 0 {
			t.Fatalf("Home: focusedID=%q idx=%d, want btn-bold/0", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
	})

	t.Run("vertical without loop", func(t *testing.T) {
		var tb *a11y.Toolbar
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			tb = a11y.NewToolbar(ctx, a11y.ToolbarOptions{
				Count:       3,
				Orientation: a11y.OrientationVertical,
				Loop:        ptrBool(false),
			})
			return h.Div(
				tb.Toolbar(),
				h.Button(h.ID("v-0"), tb.Item(0), h.T("Top")),
				h.Button(h.ID("v-1"), tb.Item(1), h.T("Middle")),
				h.Button(h.ID("v-2"), tb.Item(2), h.T("Bottom")),
			)
		})

		bar := dom.ByRole("toolbar")
		if v, _ := bar.Attr("aria-orientation"); v != "vertical" {
			t.Fatalf("aria-orientation = %q, want vertical", v)
		}
		if tb.HandleKeyDown("ArrowLeft") || tb.HandleKeyDown("ArrowRight") {
			t.Fatal("vertical toolbar must ignore ArrowLeft/ArrowRight")
		}

		b0 := dom.ByRole("button", "Top")
		b2 := dom.ByRole("button", "Bottom")

		// ArrowUp at 0 clamps to 0.
		b0.KeyDown("ArrowUp")
		if dom.FocusedID() != "v-0" || tb.FocusedIndexSignal().Peek() != 0 {
			t.Fatalf("ArrowUp clamp: focusedID=%q idx=%d, want v-0/0", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		// ArrowDown moves to 1, then End to 2, then ArrowDown clamps at 2.
		b0.KeyDown("ArrowDown")
		if dom.FocusedID() != "v-1" || tb.FocusedIndexSignal().Peek() != 1 {
			t.Fatalf("ArrowDown: focusedID=%q idx=%d, want v-1/1", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		b2.KeyDown("End")
		if dom.FocusedID() != "v-2" || tb.FocusedIndexSignal().Peek() != 2 {
			t.Fatalf("End: focusedID=%q idx=%d, want v-2/2", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}
		b2.KeyDown("ArrowDown")
		if dom.FocusedID() != "v-2" || tb.FocusedIndexSignal().Peek() != 2 {
			t.Fatalf("ArrowDown clamp: focusedID=%q idx=%d, want v-2/2", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
		}

		// Empty / negative count & out-of-range Item do not panic.
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		empty := a11y.NewToolbar(ctx, a11y.ToolbarOptions{Count: -1})
		if empty.FocusedIndexSignal().Peek() != -1 || empty.HandleKeyDown("ArrowRight") {
			t.Fatal("empty toolbar should have FocusedIndex=-1 and ignore keys")
		}
		if empty.Item(0) != nil || tb.Item(-1) != nil || tb.Item(3) != nil {
			t.Fatal("out-of-range Item should return nil")
		}
	})
}

func TestMenubarNestedInDialogEscapePropagation(t *testing.T) {
	var (
		dlg  *a11y.Dialog
		menu *a11y.Menu
		mb   *a11y.Menubar
	)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		dlg = a11y.NewDialog(ctx, a11y.DialogOptions{InitialOpen: true})
		menu = a11y.NewMenu(ctx, a11y.MenuOptions{
			Items: []a11y.MenuItem{{ID: "nested-mi-0", Label: "Action"}},
		})
		mb = a11y.NewMenubar(ctx, a11y.MenubarOptions{
			Menus: []*a11y.Menu{menu},
			Label: "Dialog menubar",
		})
		return h.Div(
			dlg.Dialog(),
			h.Div(
				mb.Bar(),
				h.Button(menu.Trigger(), mb.TriggerWrap(0), h.TestID("mb-trig"), h.T("File")),
				h.If(menu.IsOpen, func(_ context.Context) h.Node {
					return h.Div(
						menu.Menu(),
						h.Button(menu.Item(0), h.TestID("mb-item"), h.T("Action")),
					)
				}),
			),
		)
	})

	// Open menu inside dialog.
	dom.ByTestID("mb-trig").KeyDown("ArrowDown")
	if !menu.OpenSignal().Peek() || !dlg.OpenSignal().Peek() {
		t.Fatalf("expected menu and dialog both open: menu=%v dlg=%v", menu.OpenSignal().Peek(), dlg.OpenSignal().Peek())
	}

	// First Escape from inside the open menu closes ONLY the menu; dialog remains open!
	dom.ByTestID("mb-item").KeyDown("Escape")
	if menu.OpenSignal().Peek() {
		t.Fatal("expected menu closed on first Escape")
	}
	if !dlg.OpenSignal().Peek() {
		t.Fatal("enclosing dialog must stay open when inner menu handled Escape")
	}

	// Second Escape from the closed menubar trigger is NOT swallowed by Menubar, so dialog closes!
	dom.ByTestID("mb-trig").KeyDown("Escape")
	if dlg.OpenSignal().Peek() {
		t.Fatal("expected enclosing dialog to close on second Escape when no menu is open")
	}
}

func TestListboxRetainsTabStopWhenFocusedOptionBecomesDisabled(t *testing.T) {
	dynDisabled := rx.New(false)
	var lb *a11y.Listbox

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		lb = a11y.NewListbox(ctx, a11y.ListboxOptions{
			Label: "Choices",
			Options: []a11y.ListboxOption{
				{ID: "c-0", Value: "a", Label: "Alpha"},
				{ID: "c-1", Value: "b", Label: "Beta", DisabledFn: func(tr *rx.Track) bool { return dynDisabled.Get(tr) }},
				{ID: "c-2", Value: "c", Label: "Gamma"},
			},
		})
		return h.Div(
			lb.Listbox(),
			h.Div(lb.Option(0), h.T("Alpha")),
			h.Div(lb.Option(1), h.T("Beta")),
			h.Div(lb.Option(2), h.T("Gamma")),
		)
	})

	opts := dom.QueryAll("option")
	opts[0].KeyDown("ArrowDown")
	if lb.FocusedIndexSignal().Peek() != 1 {
		t.Fatalf("focused = %d, want 1", lb.FocusedIndexSignal().Peek())
	}
	if v, _ := opts[1].Attr("tabindex"); v != "0" {
		t.Fatalf("opt 1 tabindex = %q, want 0", v)
	}
	if v, _ := opts[0].Attr("tabindex"); v != "-1" {
		t.Fatalf("opt 0 tabindex = %q, want -1", v)
	}

	// Disable the currently focused option reactively: tabindex="0" must fall back to option 0!
	dynDisabled.Set(true)
	dom.Flush()
	if v, _ := opts[1].Attr("tabindex"); v != "-1" {
		t.Fatalf("disabled opt 1 tabindex = %q, want -1", v)
	}
	if v, _ := opts[0].Attr("tabindex"); v != "0" {
		t.Fatalf("fallback opt 0 tabindex = %q, want 0", v)
	}
	if v, _ := opts[2].Attr("tabindex"); v != "-1" {
		t.Fatalf("opt 2 tabindex = %q, want -1", v)
	}
}

func TestToolbarDisabledSkippingAndReactiveTabStop(t *testing.T) {
	dynDisabled := rx.New(false)
	var tb *a11y.Toolbar

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		tb = a11y.NewToolbar(ctx, a11y.ToolbarOptions{
			Count:    4,
			Label:    "Tools",
			Disabled: []bool{true, false, false, false},
			DisabledFn: func(idx int, tr *rx.Track) bool {
				return idx == 2 && dynDisabled.Get(tr)
			},
		})
		return h.Div(
			tb.Toolbar(),
			h.Button(h.ID("tb-0"), tb.Item(0), h.T("Cut")),
			h.Button(h.ID("tb-1"), tb.Item(1), h.T("Copy")),
			h.Button(h.ID("tb-2"), tb.Item(2), h.T("Paste")),
			h.Button(h.ID("tb-3"), tb.Item(3), h.T("Undo")),
		)
	})

	// Initial focus skips statically disabled index 0 -> starts at 1.
	if tb.FocusedIndexSignal().Peek() != 1 {
		t.Fatalf("initial focused = %d, want 1", tb.FocusedIndexSignal().Peek())
	}
	b0 := dom.ByRole("button", "Cut")
	b1 := dom.ByRole("button", "Copy")
	b2 := dom.ByRole("button", "Paste")
	b3 := dom.ByRole("button", "Undo")

	if v, _ := b0.Attr("aria-disabled"); v != "true" {
		t.Fatalf("b0 aria-disabled = %q, want true", v)
	}
	if v, _ := b0.Attr("tabindex"); v != "-1" {
		t.Fatalf("b0 tabindex = %q, want -1", v)
	}
	if v, _ := b1.Attr("tabindex"); v != "0" {
		t.Fatalf("b1 tabindex = %q, want 0", v)
	}

	// ArrowRight moves to 2 (Paste).
	b1.KeyDown("ArrowRight")
	if dom.FocusedID() != "tb-2" || tb.FocusedIndexSignal().Peek() != 2 {
		t.Fatalf("ArrowRight to 2: focused=%q idx=%d", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
	}

	// Reactively disable item 2 -> tabindex="0" falls back to first enabled item (1)!
	dynDisabled.Set(true)
	dom.Flush()
	if v, _ := b2.Attr("aria-disabled"); v != "true" {
		t.Fatalf("b2 aria-disabled = %q, want true", v)
	}
	if v, _ := b2.Attr("tabindex"); v != "-1" {
		t.Fatalf("b2 tabindex = %q, want -1", v)
	}
	if v, _ := b1.Attr("tabindex"); v != "0" {
		t.Fatalf("fallback b1 tabindex = %q, want 0", v)
	}

	// ArrowRight from 1 skips reactively disabled 2 -> lands on 3 (Undo).
	b1.KeyDown("ArrowRight")
	if dom.FocusedID() != "tb-3" || tb.FocusedIndexSignal().Peek() != 3 {
		t.Fatalf("ArrowRight skip disabled 2: focused=%q idx=%d, want tb-3/3", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
	}
	// ArrowRight wraps past disabled 0 -> lands on 1 (Copy).
	b3.KeyDown("ArrowRight")
	if dom.FocusedID() != "tb-1" || tb.FocusedIndexSignal().Peek() != 1 {
		t.Fatalf("ArrowRight wrap skip disabled 0: focused=%q idx=%d, want tb-1/1", dom.FocusedID(), tb.FocusedIndexSignal().Peek())
	}
}
