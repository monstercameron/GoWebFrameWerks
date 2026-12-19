//go:build !js || !wasm

package a11y

import (
	"context"
	"runtime"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func boolPtr(v bool) *bool { return &v }

// mountedEl is a portable (native + js/wasm) headless element harness that
// evaluates h.Node descriptors with real rx.WatchSync bindings, DOM event
// handlers, and h.OnMount hooks.
type mountedEl struct {
	tag    string
	attrs  map[string]string
	bools  map[string]bool
	events map[string][]view.EventHandler
	handle *mockHandle
}

type mockHandle struct {
	disconnected bool
}

func (*mockHandle) Focus()                         {}
func (*mockHandle) Blur()                          {}
func (*mockHandle) ScrollIntoView(view.ScrollOpts) {}
func (*mockHandle) ShowModal()                     {}
func (*mockHandle) Close()                         {}
func (*mockHandle) Select()                        {}
func (*mockHandle) BoundingRect() view.Rect        { return view.Rect{} }
func (h *mockHandle) IsConnected() bool            { return !h.disconnected }
func (*mockHandle) RawJS() (any, bool)             { return nil, false }

func mountElem(t *testing.T, ctx context.Context, node h.Node) *mountedEl {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	m := &mountedEl{
		tag:    el.Tag,
		attrs:  make(map[string]string),
		bools:  make(map[string]bool),
		events: make(map[string][]view.EventHandler),
		handle: &mockHandle{},
	}
	var mountHooks []view.MountHook
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Bool {
				if it.Set {
					m.bools[it.Name] = true
				}
			} else if it.Set {
				m.attrs[it.Name] = it.Value
			}
		case view.DynamicAttr:
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(tr *rx.Track) {
				v := eval(tr)
				if v == "" {
					delete(m.attrs, name)
				} else {
					m.attrs[name] = v
				}
			})
		case view.DynamicBoolAttr:
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(tr *rx.Track) {
				if eval(tr) {
					m.bools[name] = true
				} else {
					delete(m.bools, name)
				}
			})
		case view.EventHandler:
			m.events[it.Event] = append(m.events[it.Event], it)
		case view.MountHook:
			mountHooks = append(mountHooks, it)
		}
	}
	for _, mh := range mountHooks {
		if mh.Fn != nil {
			mh.Fn(ctx, m.handle)
		}
	}
	return m
}

func (m *mountedEl) attr(name string) (string, bool) {
	v, ok := m.attrs[name]
	return v, ok
}

func (m *mountedEl) hasBool(name string) bool {
	return m.bools[name]
}

func (m *mountedEl) fire(event string, data view.EventData) (prevented bool) {
	prevented, _ = m.fireWithStop(event, data)
	return prevented
}

func (m *mountedEl) fireWithStop(event string, data view.EventData) (prevented bool, stopped bool) {
	data.PreventFn = func() {
		prevented = true
		data.DefaultPrevented = true
	}
	data.StopFn = func() {
		stopped = true
	}
	for _, hnd := range m.events[event] {
		if hnd.Prevent {
			data.PreventFn()
		}
		if hnd.Stop {
			data.StopFn()
		}
		if hnd.Fn != nil {
			hnd.Fn(data)
		}
	}
	return prevented, stopped
}

func TestDialogBehaviorAndARIA(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var changes []bool
	d := NewDialog(ctx, DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Delete item dialog opened",
		OnOpenChange: func(open bool) {
			changes = append(changes, open)
		},
	})

	if d.ID() != "dialog-1" || d.TitleID() != "dialog-1-title" || d.DescID() != "dialog-1-desc" {
		t.Fatalf("unexpected deterministic IDs: id=%q title=%q desc=%q", d.ID(), d.TitleID(), d.DescID())
	}
	if d.OpenSignal().Peek() {
		t.Fatal("expected dialog initially closed")
	}

	// Escape while closed is a no-op.
	if d.HandleKeyDown("Escape") {
		t.Fatal("expected Escape while closed to return false")
	}

	trigger := mountElem(t, ctx, h.Button(d.Trigger()))
	dialogEl := mountElem(t, ctx, h.Div(d.Dialog()))
	titleEl := mountElem(t, ctx, h.H2(d.Title()))
	descEl := mountElem(t, ctx, h.P(d.Desc()))
	backdropEl := mountElem(t, ctx, h.Div(d.Backdrop()))

	// Verify static and initial reactive ARIA attributes.
	if v, _ := trigger.attr("aria-haspopup"); v != "dialog" {
		t.Fatalf("trigger aria-haspopup: got %q, want dialog", v)
	}
	if v, _ := trigger.attr("aria-expanded"); v != "false" {
		t.Fatalf("trigger aria-expanded: got %q, want false", v)
	}
	if v, _ := trigger.attr("aria-controls"); v != d.ID() {
		t.Fatalf("trigger aria-controls: got %q, want %q", v, d.ID())
	}
	if v, _ := dialogEl.attr("id"); v != d.ID() {
		t.Fatalf("dialog id: got %q, want %q", v, d.ID())
	}
	if v, _ := dialogEl.attr("role"); v != "dialog" {
		t.Fatalf("dialog role: got %q, want dialog", v)
	}
	if v, _ := dialogEl.attr("aria-modal"); v != "true" {
		t.Fatalf("dialog aria-modal: got %q, want true", v)
	}
	if v, _ := dialogEl.attr("aria-labelledby"); v != d.TitleID() {
		t.Fatalf("dialog aria-labelledby: got %q, want %q", v, d.TitleID())
	}
	if v, _ := dialogEl.attr("aria-describedby"); v != d.DescID() {
		t.Fatalf("dialog aria-describedby: got %q, want %q", v, d.DescID())
	}
	if v, _ := dialogEl.attr("tabindex"); v != "-1" {
		t.Fatalf("dialog tabindex: got %q, want -1", v)
	}
	if v, _ := titleEl.attr("id"); v != d.TitleID() {
		t.Fatalf("title id: got %q, want %q", v, d.TitleID())
	}
	if v, _ := descEl.attr("id"); v != d.DescID() {
		t.Fatalf("desc id: got %q, want %q", v, d.DescID())
	}

	// Click trigger opens dialog, updates aria-expanded, announces title, activates focus trap.
	trigger.fire("click", view.EventData{})
	if !d.OpenSignal().Peek() {
		t.Fatal("expected dialog open after trigger click")
	}
	if v, _ := trigger.attr("aria-expanded"); v != "true" {
		t.Fatalf("trigger aria-expanded after open: got %q, want true", v)
	}
	anns := Announcements(ctx)
	if len(anns) != 1 || anns[0].Message != "Delete item dialog opened" || anns[0].Politeness != Polite {
		t.Fatalf("unexpected announcements: %+v", anns)
	}

	if runtime.GOOS != "js" {
		s := getState(ctx)
		s.mu.Lock()
		trapCount := len(s.activeTraps)
		s.mu.Unlock()
		if trapCount != 1 {
			t.Fatalf("expected 1 active focus trap while open, got %d", trapCount)
		}
	}

	// Show again is idempotent (no duplicate callback or announcement).
	d.Show()
	if len(changes) != 1 {
		t.Fatalf("expected 1 open change, got %v", changes)
	}

	// Unhandled key on dialog does not preventDefault or close.
	if prevented := dialogEl.fire("keydown", view.EventData{Key: "Enter"}); prevented {
		t.Fatal("expected Enter on dialog not to preventDefault")
	}
	if !d.OpenSignal().Peek() {
		t.Fatal("expected dialog still open after Enter")
	}

	// Escape closes dialog and prevents default.
	if prevented := dialogEl.fire("keydown", view.EventData{Key: "Escape"}); !prevented {
		t.Fatal("expected Escape on dialog to preventDefault")
	}
	if d.OpenSignal().Peek() {
		t.Fatal("expected dialog closed after Escape")
	}
	if v, _ := trigger.attr("aria-expanded"); v != "false" {
		t.Fatalf("trigger aria-expanded after close: got %q, want false", v)
	}
	if runtime.GOOS != "js" {
		s := getState(ctx)
		s.mu.Lock()
		trapCount := len(s.activeTraps)
		s.mu.Unlock()
		if trapCount != 0 {
			t.Fatalf("expected 0 active focus traps after close, got %d", trapCount)
		}
	}

	// Backdrop click closes when CloseOnBackdrop is true.
	d.Toggle()
	if !d.OpenSignal().Peek() {
		t.Fatal("expected dialog open after Toggle")
	}
	backdropEl.fire("click", view.EventData{})
	if d.OpenSignal().Peek() {
		t.Fatal("expected dialog closed after backdrop click")
	}

	wantChanges := []bool{true, false, true, false}
	if !slices.Equal(changes, wantChanges) {
		t.Fatalf("OnOpenChange sequence: got %v, want %v", changes, wantChanges)
	}
}

func TestDialogOptionsNonModalAndEscapeDisabled(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	d := NewDialog(ctx, DialogOptions{
		InitialOpen:     true,
		CloseOnEscape:   boolPtr(false),
		CloseOnBackdrop: false,
		Modal:           boolPtr(false),
	})

	if !d.OpenSignal().Peek() {
		t.Fatal("expected InitialOpen=true")
	}
	dialogEl := mountElem(t, ctx, h.Div(d.Dialog()))
	if v, _ := dialogEl.attr("aria-modal"); v != "false" {
		t.Fatalf("aria-modal: got %q, want false", v)
	}
	if d.HandleKeyDown("Escape") {
		t.Fatal("expected Escape ignored when CloseOnEscape=false")
	}
	if !d.OpenSignal().Peek() {
		t.Fatal("expected dialog to remain open")
	}
	if got := d.backdropItems(); len(got) != 0 {
		t.Fatalf("expected empty BackdropAttrs when CloseOnBackdrop=false, got %d items", len(got))
	}
}

func TestDialogSurfaceClickStopsPropagationToBackdrop(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	d := NewDialog(ctx, DialogOptions{
		InitialOpen:     true,
		CloseOnBackdrop: true,
	})
	dialogEl := mountElem(t, ctx, h.Div(d.Dialog()))
	backdropEl := mountElem(t, ctx, h.Div(d.Backdrop()))

	// Clicking inside the dialog surface stops propagation so a wrapping backdrop does not close it.
	_, stopped := dialogEl.fireWithStop("click", view.EventData{})
	if !stopped {
		t.Fatal("expected DialogAttrs click handler to call StopPropagation()")
	}
	if !stopped {
		backdropEl.fire("click", view.EventData{})
	}
	if !d.OpenSignal().Peek() {
		t.Fatal("dialog closed when clicking inside dialog surface")
	}

	// Clicking directly on the backdrop closes the dialog.
	backdropEl.fire("click", view.EventData{})
	if d.OpenSignal().Peek() {
		t.Fatal("expected dialog closed after clicking backdrop directly")
	}
}

func TestDialogOwnerlessFallbackRearmsOnShow(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("native focus trap mock requires !wasm")
	}

	// Ownerless context with a11y scope (no rx.Owner).
	ctx := WithContext(context.Background())
	d := NewDialog(ctx, DialogOptions{
		InitialOpen: false,
	})
	dialogEl := mountElem(t, ctx, h.Div(d.Dialog()))

	s := getState(ctx)
	activeTraps := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.activeTraps)
	}

	if got := activeTraps(); got != 0 {
		t.Fatalf("initial closed activeTraps = %d, want 0", got)
	}

	// Show() must arm FocusTrap on the stored mounted ElRef even without an rx.Owner.
	d.Show()
	if got := activeTraps(); got != 1 {
		t.Fatalf("after Show() activeTraps = %d, want 1", got)
	}

	// Close() releases it.
	d.Close()
	if got := activeTraps(); got != 0 {
		t.Fatalf("after Close() activeTraps = %d, want 0", got)
	}

	// Re-opening via Show() re-arms FocusTrap.
	d.Show()
	if got := activeTraps(); got != 1 {
		t.Fatalf("after second Show() activeTraps = %d, want 1", got)
	}

	// Once element is disconnected, closing and re-showing must clear fallbackEl and not arm a stale trap.
	dialogEl.handle.disconnected = true
	d.Close()
	d.Show()
	if got := activeTraps(); got != 0 {
		t.Fatalf("after disconnect + Show() activeTraps = %d, want 0", got)
	}
}

func TestMenuKeyboardTypeaheadAndARIA(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var itemClicks []string
	var menuSelected []int
	var openChanges []bool

	m := NewMenu(ctx, MenuOptions{
		Items: []MenuItem{
			{ID: "act-disabled-top", Label: "Archive", Disabled: true},
			{Label: "Copy", OnSelect: func() { itemClicks = append(itemClicks, "Copy") }},
			{Label: "Cut", Disabled: true},
			{Label: "Paste", OnSelect: func() { itemClicks = append(itemClicks, "Paste") }},
			{Label: "Clone", OnSelect: func() { itemClicks = append(itemClicks, "Clone") }},
			{Label: "Delete", Disabled: true},
		},
		OnSelect: func(idx int, _ MenuItem) {
			menuSelected = append(menuSelected, idx)
		},
		OnOpenChange: func(open bool) {
			openChanges = append(openChanges, open)
		},
	})

	trigger := mountElem(t, ctx, h.Button(m.Trigger()))
	menuEl := mountElem(t, ctx, h.Div(m.Menu()))
	itemEls := make([]*mountedEl, 6)
	for i := range itemEls {
		itemEls[i] = mountElem(t, ctx, h.Button(m.Item(i)))
	}

	// Verify static ARIA relationships.
	if v, _ := trigger.attr("aria-haspopup"); v != "menu" {
		t.Fatalf("trigger aria-haspopup: got %q, want menu", v)
	}
	if v, _ := trigger.attr("aria-controls"); v != m.ID() {
		t.Fatalf("trigger aria-controls: got %q, want %q", v, m.ID())
	}
	if v, _ := menuEl.attr("role"); v != "menu" {
		t.Fatalf("menu role: got %q, want menu", v)
	}
	if v, _ := menuEl.attr("aria-labelledby"); v != m.TriggerID() {
		t.Fatalf("menu aria-labelledby: got %q, want %q", v, m.TriggerID())
	}
	if v, _ := itemEls[0].attr("id"); v != "act-disabled-top" {
		t.Fatalf("custom item id: got %q, want act-disabled-top", v)
	}
	if v, _ := itemEls[0].attr("aria-disabled"); v != "true" {
		t.Fatalf("disabled item aria-disabled: got %q, want true", v)
	}
	if v, _ := itemEls[1].attr("aria-disabled"); v != "false" {
		t.Fatalf("enabled item aria-disabled: got %q, want false", v)
	}

	// ArrowDown on trigger opens at first enabled item (index 1: Copy).
	if !trigger.fire("keydown", view.EventData{Key: "ArrowDown"}) {
		t.Fatal("expected ArrowDown on trigger to be handled")
	}
	if !m.OpenSignal().Peek() || m.ActiveIndexSignal().Peek() != 1 {
		t.Fatalf("after trigger ArrowDown: open=%v active=%d, want true/1", m.OpenSignal().Peek(), m.ActiveIndexSignal().Peek())
	}
	if v, _ := trigger.attr("aria-expanded"); v != "true" {
		t.Fatalf("trigger aria-expanded: got %q, want true", v)
	}
	if v, _ := itemEls[1].attr("tabindex"); v != "0" {
		t.Fatalf("active item tabindex: got %q, want 0", v)
	}
	if v, _ := itemEls[1].attr("data-active"); v != "true" {
		t.Fatalf("active item data-active: got %q, want true", v)
	}
	if v, _ := itemEls[3].attr("tabindex"); v != "-1" {
		t.Fatalf("inactive item tabindex: got %q, want -1", v)
	}

	// ArrowDown skips disabled index 2 ("Cut") and lands on index 3 ("Paste").
	m.HandleMenuKey("ArrowDown")
	if got := m.ActiveIndexSignal().Peek(); got != 3 {
		t.Fatalf("after ArrowDown: got %d, want 3", got)
	}

	// ArrowDown -> index 4 ("Clone"), then wraps skipping disabled 5 & 0 -> index 1 ("Copy").
	m.HandleMenuKey("ArrowDown")
	if got := m.ActiveIndexSignal().Peek(); got != 4 {
		t.Fatalf("after second ArrowDown: got %d, want 4", got)
	}
	m.HandleMenuKey("ArrowDown")
	if got := m.ActiveIndexSignal().Peek(); got != 1 {
		t.Fatalf("after wrap ArrowDown: got %d, want 1", got)
	}

	// ArrowUp wraps backwards skipping disabled 0 & 5 -> index 4 ("Clone").
	m.HandleMenuKey("ArrowUp")
	if got := m.ActiveIndexSignal().Peek(); got != 4 {
		t.Fatalf("after wrap ArrowUp: got %d, want 4", got)
	}

	// Home / End move to first / last enabled.
	m.HandleMenuKey("Home")
	if got := m.ActiveIndexSignal().Peek(); got != 1 {
		t.Fatalf("after Home: got %d, want 1", got)
	}
	m.HandleMenuKey("End")
	if got := m.ActiveIndexSignal().Peek(); got != 4 {
		t.Fatalf("after End: got %d, want 4", got)
	}

	// Single-char case-insensitive typeahead cycles enabled items starting with 'c'
	// (skips disabled "Cut" at index 2!): from 4 ("Clone") -> 1 ("Copy") -> 4 ("Clone").
	if !m.HandleMenuKey("c") {
		t.Fatal("expected typeahead 'c' handled")
	}
	if got := m.ActiveIndexSignal().Peek(); got != 1 {
		t.Fatalf("typeahead 'c' from 4: got %d, want 1", got)
	}
	if !m.HandleMenuKey("C") {
		t.Fatal("expected typeahead 'C' handled")
	}
	if got := m.ActiveIndexSignal().Peek(); got != 4 {
		t.Fatalf("typeahead 'C' from 1: got %d, want 4", got)
	}
	if !m.HandleMenuKey("p") || m.ActiveIndexSignal().Peek() != 3 {
		t.Fatalf("typeahead 'p': active=%d, want 3", m.ActiveIndexSignal().Peek())
	}
	// Disabled-only letter 'a' ("Archive") is not matched.
	if m.HandleMenuKey("a") {
		t.Fatal("expected disabled-only typeahead 'a' to return false")
	}

	// Mouseenter on disabled item is ignored; on enabled item updates active index.
	itemEls[2].fire("mouseenter", view.EventData{})
	if got := m.ActiveIndexSignal().Peek(); got != 3 {
		t.Fatalf("mouseenter disabled should not change active: got %d, want 3", got)
	}
	itemEls[4].fire("mouseenter", view.EventData{})
	if got := m.ActiveIndexSignal().Peek(); got != 4 {
		t.Fatalf("mouseenter enabled should update active: got %d, want 4", got)
	}

	// Enter selects active item, closes menu, and fires callbacks.
	menuEl.fire("keydown", view.EventData{Key: "Enter"})
	if m.OpenSignal().Peek() || m.ActiveIndexSignal().Peek() != -1 {
		t.Fatalf("after Enter select: open=%v active=%d, want false/-1", m.OpenSignal().Peek(), m.ActiveIndexSignal().Peek())
	}
	if !slices.Equal(itemClicks, []string{"Clone"}) || !slices.Equal(menuSelected, []int{4}) {
		t.Fatalf("unexpected callbacks: itemClicks=%v menuSelected=%v", itemClicks, menuSelected)
	}

	// ArrowUp on trigger opens at last enabled item (index 4).
	m.HandleTriggerKey("ArrowUp")
	if !m.OpenSignal().Peek() || m.ActiveIndexSignal().Peek() != 4 {
		t.Fatalf("after trigger ArrowUp: open=%v active=%d, want true/4", m.OpenSignal().Peek(), m.ActiveIndexSignal().Peek())
	}

	// Escape closes menu.
	m.HandleMenuKey("Escape")
	if m.OpenSignal().Peek() {
		t.Fatal("expected closed after Escape")
	}

	// Space / Enter on trigger toggles.
	m.HandleTriggerKey(" ")
	if !m.OpenSignal().Peek() {
		t.Fatal("expected open after trigger Space")
	}
	m.HandleTriggerKey("Enter")
	if m.OpenSignal().Peek() {
		t.Fatal("expected closed after trigger Enter")
	}

	// Clicking disabled item does nothing.
	m.Show()
	itemEls[2].fire("click", view.EventData{})
	if !m.OpenSignal().Peek() || len(menuSelected) != 1 {
		t.Fatal("clicking disabled menuitem should be ignored")
	}
	// Clicking enabled item selects it.
	itemEls[1].fire("click", view.EventData{})
	if m.OpenSignal().Peek() || !slices.Equal(menuSelected, []int{4, 1}) {
		t.Fatalf("after click Copy: open=%v selected=%v", m.OpenSignal().Peek(), menuSelected)
	}
	if len(openChanges) == 0 {
		t.Fatal("expected OnOpenChange calls")
	}
}

func TestMenuNoLoop(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	m := NewMenu(ctx, MenuOptions{
		Loop: boolPtr(false),
		Items: []MenuItem{
			{Label: "First"},
			{Label: "Middle", Disabled: true},
			{Label: "Last"},
		},
	})
	m.Show()
	if m.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("initial active: got %d, want 0", m.ActiveIndexSignal().Peek())
	}
	// Up at start stays at 0 when Loop=false.
	m.HandleMenuKey("ArrowUp")
	if m.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("ArrowUp at start with Loop=false: got %d, want 0", m.ActiveIndexSignal().Peek())
	}
	m.HandleMenuKey("ArrowDown")
	if m.ActiveIndexSignal().Peek() != 2 {
		t.Fatalf("ArrowDown skipping disabled: got %d, want 2", m.ActiveIndexSignal().Peek())
	}
	// Down at end stays at 2 when Loop=false.
	m.HandleMenuKey("ArrowDown")
	if m.ActiveIndexSignal().Peek() != 2 {
		t.Fatalf("ArrowDown at end with Loop=false: got %d, want 2", m.ActiveIndexSignal().Peek())
	}
}

func TestComboboxFilterNavigationAndARIA(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var picked []ComboboxOption
	cb := NewCombobox(ctx, ComboboxOptions{
		Options: []ComboboxOption{
			{Value: "apple", Label: "Apple"},
			{Value: "apricot", Label: "Apricot", Disabled: true},
			{Value: "avocado", Label: "Avocado"},
			{Value: "banana", Label: "Banana"},
		},
		OnSelect: func(opt ComboboxOption) {
			picked = append(picked, opt)
		},
	})

	inputEl := mountElem(t, ctx, h.Input(cb.Input()))
	listboxEl := mountElem(t, ctx, h.Div(cb.Listbox()))
	optEls := make([]*mountedEl, 4)
	for i := range optEls {
		optEls[i] = mountElem(t, ctx, h.Div(cb.Option(i)))
	}

	if v, _ := inputEl.attr("role"); v != "combobox" {
		t.Fatalf("input role: got %q, want combobox", v)
	}
	if v, _ := inputEl.attr("aria-autocomplete"); v != "list" {
		t.Fatalf("input aria-autocomplete: got %q, want list", v)
	}
	if v, _ := inputEl.attr("aria-expanded"); v != "false" {
		t.Fatalf("input aria-expanded: got %q, want false", v)
	}
	if v, _ := inputEl.attr("aria-controls"); v != cb.ListboxID() {
		t.Fatalf("input aria-controls: got %q, want %q", v, cb.ListboxID())
	}
	if _, ok := inputEl.attr("aria-activedescendant"); ok {
		t.Fatal("expected aria-activedescendant absent when closed")
	}
	if v, _ := listboxEl.attr("role"); v != "listbox" {
		t.Fatalf("listbox role: got %q, want listbox", v)
	}
	if v, _ := optEls[1].attr("aria-disabled"); v != "true" {
		t.Fatalf("disabled option aria-disabled: got %q, want true", v)
	}

	// Initially all 4 options match empty query.
	if got := cb.Filtered(rx.Untracked()); !slices.Equal(got, []int{0, 1, 2, 3}) {
		t.Fatalf("initial Filtered: got %v, want [0 1 2 3]", got)
	}

	// ArrowDown opens at first enabled option (0: Apple) and updates aria-activedescendant.
	if !inputEl.fire("keydown", view.EventData{Key: "ArrowDown"}) {
		t.Fatal("expected ArrowDown handled")
	}
	if !cb.OpenSignal().Peek() || cb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("after ArrowDown: open=%v active=%d, want true/0", cb.OpenSignal().Peek(), cb.ActiveIndexSignal().Peek())
	}
	if v, _ := inputEl.attr("aria-expanded"); v != "true" {
		t.Fatalf("aria-expanded: got %q, want true", v)
	}
	if v, _ := inputEl.attr("aria-activedescendant"); v != cb.OptionID(0) {
		t.Fatalf("aria-activedescendant: got %q, want %q", v, cb.OptionID(0))
	}
	if v, _ := optEls[0].attr("data-active"); v != "true" {
		t.Fatalf("option 0 data-active: got %q, want true", v)
	}

	// Next ArrowDown skips disabled Apricot (1) and lands on Avocado (2).
	cb.HandleKeyDown("ArrowDown")
	if cb.ActiveIndexSignal().Peek() != 2 {
		t.Fatalf("after ArrowDown skip disabled: got %d, want 2", cb.ActiveIndexSignal().Peek())
	}
	if v, _ := inputEl.attr("aria-activedescendant"); v != cb.OptionID(2) {
		t.Fatalf("aria-activedescendant: got %q, want %q", v, cb.OptionID(2))
	}

	// End -> Banana (3); Home -> Apple (0).
	cb.HandleKeyDown("End")
	if cb.ActiveIndexSignal().Peek() != 3 {
		t.Fatalf("after End: got %d, want 3", cb.ActiveIndexSignal().Peek())
	}
	cb.HandleKeyDown("Home")
	if cb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("after Home: got %d, want 0", cb.ActiveIndexSignal().Peek())
	}

	// Case-insensitive filtering via Query signal ("a" matches Apple, Apricot, Avocado, Banana; "ap" matches 0, 1; "av" matches 2).
	cb.QuerySignal().Set("AV")
	if got := cb.Filtered(rx.Untracked()); !slices.Equal(got, []int{2}) {
		t.Fatalf("Filtered('AV'): got %v, want [2]", got)
	}
	// ActiveIndex 0 is now filtered out, so aria-activedescendant must clear!
	if _, ok := inputEl.attr("aria-activedescendant"); ok {
		t.Fatal("expected aria-activedescendant cleared when active option is filtered out")
	}
	// ArrowDown jumps to first enabled in filtered set (2: Avocado).
	cb.HandleKeyDown("ArrowDown")
	if cb.ActiveIndexSignal().Peek() != 2 {
		t.Fatalf("after ArrowDown on filtered list: got %d, want 2", cb.ActiveIndexSignal().Peek())
	}
	if v, _ := inputEl.attr("aria-activedescendant"); v != cb.OptionID(2) {
		t.Fatalf("aria-activedescendant: got %q, want %q", v, cb.OptionID(2))
	}

	// Enter selects Avocado, closes listbox, sets Selected & Query, sets aria-selected.
	if !cb.HandleKeyDown("Enter") {
		t.Fatal("expected Enter handled")
	}
	if cb.OpenSignal().Peek() {
		t.Fatal("expected combobox closed after Enter")
	}
	if cb.SelectedSignal().Peek() != "avocado" || cb.QuerySignal().Peek() != "Avocado" {
		t.Fatalf("after Enter: selected=%q query=%q, want avocado/Avocado", cb.SelectedSignal().Peek(), cb.QuerySignal().Peek())
	}
	if v, _ := optEls[2].attr("aria-selected"); v != "true" {
		t.Fatalf("selected option aria-selected: got %q, want true", v)
	}
	if v, _ := optEls[0].attr("aria-selected"); v != "false" {
		t.Fatalf("unselected option aria-selected: got %q, want false", v)
	}
	if len(picked) != 1 || picked[0].Value != "avocado" {
		t.Fatalf("unexpected OnSelect payload: %+v", picked)
	}

	// Escape closes open listbox.
	cb.QuerySignal().Set("")
	cb.HandleKeyDown("ArrowUp") // opens at last enabled (3: Banana)
	if !cb.OpenSignal().Peek() || cb.ActiveIndexSignal().Peek() != 3 {
		t.Fatalf("after ArrowUp open: open=%v active=%d, want true/3", cb.OpenSignal().Peek(), cb.ActiveIndexSignal().Peek())
	}
	if !cb.HandleKeyDown("Escape") {
		t.Fatal("expected Escape handled")
	}
	if cb.OpenSignal().Peek() || cb.ActiveIndexSignal().Peek() != -1 {
		t.Fatalf("after Escape: open=%v active=%d, want false/-1", cb.OpenSignal().Peek(), cb.ActiveIndexSignal().Peek())
	}

	// Disabled option click is ignored; enabled option click selects.
	optEls[1].fire("click", view.EventData{})
	if cb.SelectedSignal().Peek() != "avocado" {
		t.Fatal("disabled option click must not change selection")
	}
	optEls[3].fire("click", view.EventData{})
	if cb.SelectedSignal().Peek() != "banana" {
		t.Fatalf("enabled option click: got %q, want banana", cb.SelectedSignal().Peek())
	}

	// Custom filter & bare context without rx.Owner works safely.
	cbCustom := NewCombobox(context.Background(), ComboboxOptions{
		Options: []ComboboxOption{
			{Value: "us", Label: "United States"},
			{Value: "uk", Label: "United Kingdom"},
		},
		InitialQuery: "uk",
		Filter: func(opt ComboboxOption, query string) bool {
			return opt.Value == query
		},
	})
	if got := cbCustom.Filtered(rx.Untracked()); !slices.Equal(got, []int{1}) {
		t.Fatalf("custom filter: got %v, want [1]", got)
	}
}

func TestTabsHorizontalVerticalAndActivationModes(t *testing.T) {
	t.Run("horizontal automatic activation with disabled skipping and ARIA", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var changes []int
		tabs := NewTabs(ctx, TabsOptions{
			Items: []TabItem{
				{ID: "tab-overview", Label: "Overview"},
				{Label: "Billing", Disabled: true},
				{Label: "Security"},
			},
			InitialIndex: 1, // disabled -> falls back to first enabled (0)
			Orientation:  OrientationHorizontal,
			OnChange: func(idx int) {
				changes = append(changes, idx)
			},
		})

		if tabs.ActiveIndexSignal().Peek() != 0 || tabs.FocusedIndexSignal().Peek() != 0 {
			t.Fatalf("initial state: active=%d focused=%d, want 0/0", tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
		}

		listEl := mountElem(t, ctx, h.Div(tabs.List()))
		tabEls := []*mountedEl{
			mountElem(t, ctx, h.Button(tabs.Tab(0))),
			mountElem(t, ctx, h.Button(tabs.Tab(1))),
			mountElem(t, ctx, h.Button(tabs.Tab(2))),
		}
		panelEls := []*mountedEl{
			mountElem(t, ctx, h.Div(tabs.Panel(0))),
			mountElem(t, ctx, h.Div(tabs.Panel(1))),
			mountElem(t, ctx, h.Div(tabs.Panel(2))),
		}

		if v, _ := listEl.attr("role"); v != "tablist" {
			t.Fatalf("tablist role: got %q, want tablist", v)
		}
		if v, _ := listEl.attr("aria-orientation"); v != "horizontal" {
			t.Fatalf("tablist aria-orientation: got %q, want horizontal", v)
		}
		if v, _ := tabEls[0].attr("id"); v != "tab-overview" {
			t.Fatalf("tab 0 id: got %q, want tab-overview", v)
		}
		if v, _ := tabEls[0].attr("aria-controls"); v != "tab-overview-panel" {
			t.Fatalf("tab 0 aria-controls: got %q, want tab-overview-panel", v)
		}
		if v, _ := panelEls[0].attr("aria-labelledby"); v != "tab-overview" {
			t.Fatalf("panel 0 aria-labelledby: got %q, want tab-overview", v)
		}
		if v, _ := panelEls[0].attr("tabindex"); v != "0" {
			t.Fatalf("panel 0 tabindex: got %q, want 0", v)
		}
		if panelEls[0].hasBool("hidden") || !panelEls[2].hasBool("hidden") {
			t.Fatalf("initial panel hidden states: p0=%v p2=%v, want false/true", panelEls[0].hasBool("hidden"), panelEls[2].hasBool("hidden"))
		}

		// Vertical keys are ignored in horizontal tabs.
		if tabs.HandleKeyDown("ArrowDown") || tabs.HandleKeyDown("ArrowUp") {
			t.Fatal("horizontal tabs must ignore ArrowDown/ArrowUp")
		}

		// ArrowRight skips disabled tab 1 -> activates tab 2 immediately (automatic mode).
		if !tabEls[0].fire("keydown", view.EventData{Key: "ArrowRight"}) {
			t.Fatal("expected ArrowRight handled")
		}
		if tabs.ActiveIndexSignal().Peek() != 2 || tabs.FocusedIndexSignal().Peek() != 2 {
			t.Fatalf("after ArrowRight: active=%d focused=%d, want 2/2", tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
		}
		if v, _ := tabEls[2].attr("aria-selected"); v != "true" {
			t.Fatalf("tab 2 aria-selected: got %q, want true", v)
		}
		if v, _ := tabEls[2].attr("tabindex"); v != "0" {
			t.Fatalf("tab 2 tabindex: got %q, want 0", v)
		}
		if v, _ := tabEls[0].attr("tabindex"); v != "-1" {
			t.Fatalf("tab 0 tabindex: got %q, want -1", v)
		}
		if !panelEls[0].hasBool("hidden") || panelEls[2].hasBool("hidden") {
			t.Fatalf("panel hidden states after switch: p0=%v p2=%v, want true/false", panelEls[0].hasBool("hidden"), panelEls[2].hasBool("hidden"))
		}

		// ArrowRight wraps back to 0.
		tabs.HandleKeyDown("ArrowRight")
		if tabs.ActiveIndexSignal().Peek() != 0 {
			t.Fatalf("after wrap ArrowRight: got %d, want 0", tabs.ActiveIndexSignal().Peek())
		}
		// ArrowLeft wraps to 2.
		tabs.HandleKeyDown("ArrowLeft")
		if tabs.ActiveIndexSignal().Peek() != 2 {
			t.Fatalf("after wrap ArrowLeft: got %d, want 2", tabs.ActiveIndexSignal().Peek())
		}
		// Home / End.
		tabs.HandleKeyDown("Home")
		if tabs.ActiveIndexSignal().Peek() != 0 {
			t.Fatalf("after Home: got %d, want 0", tabs.ActiveIndexSignal().Peek())
		}
		tabs.HandleKeyDown("End")
		if tabs.ActiveIndexSignal().Peek() != 2 {
			t.Fatalf("after End: got %d, want 2", tabs.ActiveIndexSignal().Peek())
		}

		// Clicking disabled tab does nothing.
		tabEls[1].fire("click", view.EventData{})
		if tabs.ActiveIndexSignal().Peek() != 2 {
			t.Fatal("clicking disabled tab should be ignored")
		}
		if !slices.Equal(changes, []int{2, 0, 2, 0, 2}) {
			t.Fatalf("OnChange sequence: got %v, want [2 0 2 0 2]", changes)
		}
	})

	t.Run("vertical manual activation without loop", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var changes []int
		tabs := NewTabs(ctx, TabsOptions{
			Items: []TabItem{
				{Label: "General"},
				{Label: "Advanced"},
				{Label: "Danger"},
			},
			Orientation:      OrientationVertical,
			ManualActivation: true,
			Loop:             boolPtr(false),
			OnChange: func(idx int) {
				changes = append(changes, idx)
			},
		})

		listEl := mountElem(t, ctx, h.Div(tabs.List()))
		if v, _ := listEl.attr("aria-orientation"); v != "vertical" {
			t.Fatalf("aria-orientation: got %q, want vertical", v)
		}

		// Horizontal keys are ignored in vertical tabs.
		if tabs.HandleKeyDown("ArrowRight") || tabs.HandleKeyDown("ArrowLeft") {
			t.Fatal("vertical tabs must ignore ArrowRight/ArrowLeft")
		}

		// ArrowUp at 0 with Loop=false stays at 0.
		tabs.HandleKeyDown("ArrowUp")
		if tabs.FocusedIndexSignal().Peek() != 0 || tabs.ActiveIndexSignal().Peek() != 0 {
			t.Fatalf("ArrowUp at 0: active=%d focused=%d", tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
		}

		// ArrowDown moves focus ONLY in manual activation mode.
		tabs.HandleKeyDown("ArrowDown")
		if tabs.FocusedIndexSignal().Peek() != 1 || tabs.ActiveIndexSignal().Peek() != 0 {
			t.Fatalf("manual ArrowDown: active=%d focused=%d, want 0/1", tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
		}
		tabs.HandleKeyDown("End")
		if tabs.FocusedIndexSignal().Peek() != 2 || tabs.ActiveIndexSignal().Peek() != 0 {
			t.Fatalf("manual End: active=%d focused=%d, want 0/2", tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
		}
		// ArrowDown at end with Loop=false stays at 2.
		tabs.HandleKeyDown("ArrowDown")
		if tabs.FocusedIndexSignal().Peek() != 2 {
			t.Fatalf("ArrowDown at end with Loop=false: got %d, want 2", tabs.FocusedIndexSignal().Peek())
		}
		if len(changes) != 0 {
			t.Fatalf("expected no OnChange before activation, got %v", changes)
		}

		// Space activates focused tab 2.
		tabs.HandleKeyDown(" ")
		if tabs.ActiveIndexSignal().Peek() != 2 || !slices.Equal(changes, []int{2}) {
			t.Fatalf("after Space: active=%d changes=%v, want 2/[2]", tabs.ActiveIndexSignal().Peek(), changes)
		}

		// Home moves focus to 0, Enter activates 0.
		tabs.HandleKeyDown("Home")
		if tabs.FocusedIndexSignal().Peek() != 0 || tabs.ActiveIndexSignal().Peek() != 2 {
			t.Fatalf("manual Home: active=%d focused=%d, want 2/0", tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
		}
		tabs.HandleKeyDown("Enter")
		if tabs.ActiveIndexSignal().Peek() != 0 || !slices.Equal(changes, []int{2, 0}) {
			t.Fatalf("after Enter: active=%d changes=%v, want 0/[2 0]", tabs.ActiveIndexSignal().Peek(), changes)
		}
	})
}

func TestTooltipHoverFocusEscapeAndARIA(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var changes []bool
	tp := NewTooltip(ctx, TooltipOptions{
		OnOpenChange: func(open bool) {
			changes = append(changes, open)
		},
	})

	if tp.ID() != "tooltip-1" {
		t.Fatalf("tooltip ID: got %q, want tooltip-1", tp.ID())
	}
	if tp.HandleKeyDown("Escape") {
		t.Fatal("Escape while closed should return false")
	}

	triggerEl := mountElem(t, ctx, h.Button(tp.Trigger()))
	tipEl := mountElem(t, ctx, h.Div(tp.Tooltip()))

	if _, ok := triggerEl.attr("aria-describedby"); ok {
		t.Fatal("expected aria-describedby absent while closed")
	}
	if v, _ := tipEl.attr("id"); v != tp.ID() {
		t.Fatalf("tooltip id: got %q, want %q", v, tp.ID())
	}
	if v, _ := tipEl.attr("role"); v != "tooltip" {
		t.Fatalf("tooltip role: got %q, want tooltip", v)
	}
	if v, _ := tipEl.attr("aria-hidden"); v != "true" {
		t.Fatalf("tooltip aria-hidden while closed: got %q, want true", v)
	}

	// Hover show/hide.
	triggerEl.fire("mouseenter", view.EventData{})
	if !tp.OpenSignal().Peek() {
		t.Fatal("expected tooltip open on mouseenter")
	}
	if v, _ := triggerEl.attr("aria-describedby"); v != tp.ID() {
		t.Fatalf("aria-describedby when open: got %q, want %q", v, tp.ID())
	}
	if v, _ := tipEl.attr("aria-hidden"); v != "false" {
		t.Fatalf("aria-hidden when open: got %q, want false", v)
	}

	triggerEl.fire("mouseleave", view.EventData{})
	if tp.OpenSignal().Peek() {
		t.Fatal("expected tooltip closed on mouseleave")
	}
	if _, ok := triggerEl.attr("aria-describedby"); ok {
		t.Fatal("expected aria-describedby removed after mouseleave")
	}

	// Focus show + Escape dismiss.
	triggerEl.fire("focus", view.EventData{})
	if !tp.OpenSignal().Peek() {
		t.Fatal("expected tooltip open on focus")
	}
	if prevented := triggerEl.fire("keydown", view.EventData{Key: "Escape"}); !prevented {
		t.Fatal("expected Escape on open tooltip to preventDefault")
	}
	if tp.OpenSignal().Peek() {
		t.Fatal("expected tooltip dismissed on Escape")
	}

	// Focus + Blur dismiss.
	triggerEl.fire("focus", view.EventData{})
	triggerEl.fire("blur", view.EventData{})
	if tp.OpenSignal().Peek() {
		t.Fatal("expected tooltip closed on blur")
	}

	wantChanges := []bool{true, false, true, false, true, false}
	if !slices.Equal(changes, wantChanges) {
		t.Fatalf("OnOpenChange sequence: got %v, want %v", changes, wantChanges)
	}
}

func TestWidgetSingleItemComposition(t *testing.T) {
	var (
		dlg    *Dialog
		menu   *Menu
		tabs   *Tabs
		cb     *Combobox
		tip    *Tooltip
		picked string
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		dlg = NewDialog(ctx, DialogOptions{CloseOnBackdrop: true})
		dlgNoBackdrop := NewDialog(ctx, DialogOptions{CloseOnBackdrop: false})
		if dlgNoBackdrop.Backdrop() != nil {
			t.Errorf("expected nil Backdrop() when CloseOnBackdrop=false")
		}

		menu = NewMenu(ctx, MenuOptions{
			Items: []MenuItem{
				{Label: "Edit"},
				{Label: "Share"},
			},
		})
		if menu.Item(99) != nil {
			t.Errorf("expected nil Menu.Item(out-of-range)")
		}

		tabs = NewTabs(ctx, TabsOptions{
			Items: []TabItem{
				{Label: "One"},
				{Label: "Two"},
			},
		})
		if tabs.Tab(99) != nil || tabs.Panel(99) != nil {
			t.Errorf("expected nil Tabs.Tab/Panel(out-of-range)")
		}

		cb = NewCombobox(ctx, ComboboxOptions{
			Options: []ComboboxOption{
				{Value: "go", Label: "Go"},
				{Value: "rust", Label: "Rust"},
			},
			OnSelect: func(opt ComboboxOption) {
				picked = opt.Value
			},
		})
		if cb.Option(99) != nil {
			t.Errorf("expected nil Combobox.Option(out-of-range)")
		}

		tip = NewTooltip(ctx, TooltipOptions{})

		return h.Div(
			// Dialog composed inline with single-item helpers
			h.Button(dlg.Trigger(), h.TestID("dlg-trigger"), h.T("Open Dialog")),
			h.Div(
				dlg.Backdrop(),
				h.TestID("dlg-backdrop"),
				h.Div(
					dlg.Dialog(),
					h.TestID("dlg-surface"),
					h.H2(dlg.Title(), h.TestID("dlg-title"), h.T("Confirm")),
					h.P(dlg.Desc(), h.TestID("dlg-desc"), h.T("Are you sure?")),
				),
			),
			// Menu composed inline
			h.Button(menu.Trigger(), h.TestID("menu-trigger"), h.T("Actions")),
			h.Div(
				menu.Menu(),
				h.TestID("menu-popup"),
				h.Button(menu.Item(0), h.TestID("menu-item-0"), h.T("Edit")),
				h.Button(menu.Item(1), h.TestID("menu-item-1"), h.T("Share")),
			),
			// Tabs composed inline
			h.Div(
				tabs.List(),
				h.TestID("tabs-list"),
				h.Button(tabs.Tab(0), h.TestID("tab-0"), h.T("One")),
				h.Button(tabs.Tab(1), h.TestID("tab-1"), h.T("Two")),
			),
			h.Div(tabs.Panel(0), h.TestID("panel-0"), h.T("Panel One")),
			h.Div(tabs.Panel(1), h.TestID("panel-1"), h.T("Panel Two")),
			// Combobox composed inline
			h.Input(cb.Input(), h.TestID("cb-input")),
			h.Div(
				cb.Listbox(),
				h.TestID("cb-listbox"),
				h.Div(cb.Option(0), h.TestID("cb-opt-0"), h.T("Go")),
				h.Div(cb.Option(1), h.TestID("cb-opt-1"), h.T("Rust")),
			),
			// Tooltip composed inline
			h.Button(tip.Trigger(), h.TestID("tip-trigger"), h.T("Info")),
			h.Div(tip.Tooltip(), h.TestID("tip-popup"), h.T("Helpful tip")),
		)
	})

	// Dialog single-item verification
	dlgTrigger := dom.ByTestID("dlg-trigger")
	dlgSurface := dom.ByTestID("dlg-surface")
	dlgBackdrop := dom.ByTestID("dlg-backdrop")
	if v, _ := dlgSurface.Attr("role"); v != "dialog" {
		t.Fatalf("dialog role: got %q, want dialog", v)
	}
	if v, _ := dom.ByTestID("dlg-title").Attr("id"); v != dlg.TitleID() {
		t.Fatalf("dialog title id: got %q, want %q", v, dlg.TitleID())
	}
	if v, _ := dom.ByTestID("dlg-desc").Attr("id"); v != dlg.DescID() {
		t.Fatalf("dialog desc id: got %q, want %q", v, dlg.DescID())
	}
	dlgTrigger.Click()
	if !dlg.OpenSignal().Peek() {
		t.Fatal("expected dialog open after trigger click")
	}
	if v, _ := dlgTrigger.Attr("aria-expanded"); v != "true" {
		t.Fatalf("dialog trigger aria-expanded: got %q, want true", v)
	}
	// Clicking dialog surface must not bubble to backdrop.
	dlgSurface.Click()
	if !dlg.OpenSignal().Peek() {
		t.Fatal("expected dialog still open after clicking surface")
	}
	// Clicking backdrop closes dialog.
	dlgBackdrop.Click()
	if dlg.OpenSignal().Peek() {
		t.Fatal("expected dialog closed after clicking backdrop")
	}

	// Menu single-item verification
	menuTrigger := dom.ByTestID("menu-trigger")
	if v, _ := menuTrigger.Attr("aria-haspopup"); v != "menu" {
		t.Fatalf("menu trigger aria-haspopup: got %q, want menu", v)
	}
	if v, _ := dom.ByTestID("menu-popup").Attr("role"); v != "menu" {
		t.Fatalf("menu popup role: got %q, want menu", v)
	}
	if v, _ := dom.ByTestID("menu-item-0").Attr("role"); v != "menuitem" {
		t.Fatalf("menu item role: got %q, want menuitem", v)
	}
	menuTrigger.Click()
	if !menu.OpenSignal().Peek() {
		t.Fatal("expected menu open after trigger click")
	}

	// Tabs single-item verification
	if v, _ := dom.ByTestID("tabs-list").Attr("role"); v != "tablist" {
		t.Fatalf("tabs list role: got %q, want tablist", v)
	}
	if v, _ := dom.ByTestID("tab-0").Attr("aria-selected"); v != "true" {
		t.Fatalf("tab 0 aria-selected: got %q, want true", v)
	}
	dom.ByTestID("tab-1").Click()
	if tabs.ActiveIndexSignal().Peek() != 1 {
		t.Fatalf("tabs active after click: got %d, want 1", tabs.ActiveIndexSignal().Peek())
	}
	if v, _ := dom.ByTestID("tab-1").Attr("aria-selected"); v != "true" {
		t.Fatalf("tab 1 aria-selected: got %q, want true", v)
	}
	if _, hidden := dom.ByTestID("panel-0").Attr("hidden"); !hidden {
		t.Fatal("expected panel 0 hidden after switching to tab 1")
	}
	if _, hidden := dom.ByTestID("panel-1").Attr("hidden"); hidden {
		t.Fatal("expected panel 1 visible after switching to tab 1")
	}

	// Combobox single-item verification
	cbInput := dom.ByTestID("cb-input")
	if v, _ := cbInput.Attr("role"); v != "combobox" {
		t.Fatalf("combobox input role: got %q, want combobox", v)
	}
	if v, _ := dom.ByTestID("cb-listbox").Attr("role"); v != "listbox" {
		t.Fatalf("combobox listbox role: got %q, want listbox", v)
	}
	dom.ByTestID("cb-opt-1").Click()
	if picked != "rust" || cb.SelectedSignal().Peek() != "rust" {
		t.Fatalf("combobox selected: picked=%q selected=%q, want rust", picked, cb.SelectedSignal().Peek())
	}

	// Tooltip single-item verification
	tipPopup := dom.ByTestID("tip-popup")
	if v, _ := tipPopup.Attr("role"); v != "tooltip" {
		t.Fatalf("tooltip role: got %q, want tooltip", v)
	}
	if v, _ := tipPopup.Attr("aria-hidden"); v != "true" {
		t.Fatalf("tooltip aria-hidden initially: got %q, want true", v)
	}
	tip.Show()
	dom.Flush()
	if v, _ := tipPopup.Attr("aria-hidden"); v != "false" {
		t.Fatalf("tooltip aria-hidden when open: got %q, want false", v)
	}
	if v, _ := dom.ByTestID("tip-trigger").Attr("aria-describedby"); v != tip.ID() {
		t.Fatalf("tooltip trigger aria-describedby: got %q, want %q", v, tip.ID())
	}
}

func TestMenuDOMFocusMovement(t *testing.T) {
	t.Run("conditionally mounted via h.If with full keyboard focus lifecycle", func(t *testing.T) {
		var (
			m        *Menu
			inputRef = &h.ElRef{}
			actions  []string
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m = NewMenu(ctx, MenuOptions{
				Items: []MenuItem{
					{ID: "mi-archive", Label: "Archive", Disabled: true},
					{ID: "mi-copy", Label: "Copy", OnSelect: func() {
						actions = append(actions, "Copy")
					}},
					{ID: "mi-cut", Label: "Cut", Disabled: true},
					{ID: "mi-paste", Label: "Paste", OnSelect: func() {
						actions = append(actions, "Paste")
					}},
					{ID: "mi-rename", Label: "Rename", OnSelect: func() {
						actions = append(actions, "Rename")
						inputRef.Focus()
					}},
				},
			})

			return h.Div(
				h.Button(m.Trigger(), h.TestID("trigger"), h.T("Menu")),
				h.If(m.IsOpen, func(_ context.Context) h.Node {
					return h.Div(
						m.Menu(),
						h.TestID("menu"),
						h.Button(m.Item(0), h.TestID("item-0"), h.T("Archive")),
						h.Button(m.Item(1), h.TestID("item-1"), h.T("Copy")),
						h.Button(m.Item(2), h.TestID("item-2"), h.T("Cut")),
						h.Button(m.Item(3), h.TestID("item-3"), h.T("Paste")),
						h.Button(m.Item(4), h.TestID("item-4"), h.T("Rename")),
					)
				}),
				h.Input(h.ID("rename-input"), h.Ref(inputRef), h.TestID("rename-input")),
			)
		})

		trigger := dom.ByTestID("trigger")

		// Escape on trigger while closed does not consume the key.
		if m.HandleTriggerKey("Escape") {
			t.Fatal("expected Escape on closed trigger to return false")
		}

		// ArrowDown on trigger opens h.If menu and OnMount focuses first enabled item (Copy).
		trigger.KeyDown("ArrowDown")
		if !m.OpenSignal().Peek() {
			t.Fatal("expected menu open after ArrowDown on trigger")
		}
		if got := dom.FocusedID(); got != "mi-copy" {
			t.Fatalf("focus on open via h.If: got %q, want mi-copy", got)
		}

		// ArrowDown skips disabled Cut (2) and focuses Paste (3).
		dom.ByTestID("item-1").KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "mi-paste" {
			t.Fatalf("focus after ArrowDown: got %q, want mi-paste", got)
		}

		// ArrowUp returns focus to Copy (1).
		dom.ByTestID("item-3").KeyDown("ArrowUp")
		if got := dom.FocusedID(); got != "mi-copy" {
			t.Fatalf("focus after ArrowUp: got %q, want mi-copy", got)
		}

		// End moves focus to Rename (4).
		dom.ByTestID("item-1").KeyDown("End")
		if got := dom.FocusedID(); got != "mi-rename" {
			t.Fatalf("focus after End: got %q, want mi-rename", got)
		}

		// Home moves focus to Copy (1).
		dom.ByTestID("item-4").KeyDown("Home")
		if got := dom.FocusedID(); got != "mi-copy" {
			t.Fatalf("focus after Home: got %q, want mi-copy", got)
		}

		// Typeahead 'p' moves focus to Paste (3).
		dom.ByTestID("item-1").KeyDown("p")
		if got := dom.FocusedID(); got != "mi-paste" {
			t.Fatalf("focus after typeahead 'p': got %q, want mi-paste", got)
		}

		// Escape from inside menu closes it and restores focus to trigger.
		dom.ByTestID("item-3").KeyDown("Escape")
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Escape from menu")
		}
		if got := dom.FocusedID(); got != m.TriggerID() {
			t.Fatalf("focus after Escape from menu: got %q, want %q", got, m.TriggerID())
		}

		// ArrowUp on trigger re-mounts menu via h.If and focuses last enabled item (Rename).
		trigger.KeyDown("ArrowUp")
		if !m.OpenSignal().Peek() {
			t.Fatal("expected menu open after ArrowUp on trigger")
		}
		if got := dom.FocusedID(); got != "mi-rename" {
			t.Fatalf("focus on reopen via ArrowUp: got %q, want mi-rename", got)
		}

		// Escape from trigger while open closes menu and returns/keeps focus on trigger.
		trigger.KeyDown("Escape")
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Escape on trigger")
		}
		if got := dom.FocusedID(); got != m.TriggerID() {
			t.Fatalf("focus after Escape on trigger: got %q, want %q", got, m.TriggerID())
		}

		// Select normal action via Enter -> restores focus to trigger.
		trigger.KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "mi-copy" {
			t.Fatalf("focus before Enter Copy: got %q, want mi-copy", got)
		}
		dom.ByTestID("item-1").KeyDown("Enter")
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Enter Copy")
		}
		if got := dom.FocusedID(); got != m.TriggerID() {
			t.Fatalf("focus after normal Enter select: got %q, want %q", got, m.TriggerID())
		}

		// Select action that moves focus to an input -> OnSelect focus override wins!
		trigger.KeyDown("ArrowUp")
		if got := dom.FocusedID(); got != "mi-rename" {
			t.Fatalf("focus before Enter Rename: got %q, want mi-rename", got)
		}
		dom.ByTestID("item-4").KeyDown("Enter")
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Enter Rename")
		}
		if got := dom.FocusedID(); got != "rename-input" {
			t.Fatalf("focus after OnSelect override: got %q, want rename-input", got)
		}
		if !slices.Equal(actions, []string{"Copy", "Rename"}) {
			t.Fatalf("actions: got %v, want [Copy Rename]", actions)
		}
	})

	t.Run("always-mounted menu focuses active item on openAt", func(t *testing.T) {
		var m *Menu
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m = NewMenu(ctx, MenuOptions{
				Items: []MenuItem{
					{ID: "am-first", Label: "First"},
					{ID: "am-second", Label: "Second"},
				},
			})
			return h.Div(
				h.Button(m.Trigger(), h.TestID("trigger"), h.T("Menu")),
				h.Div(
					m.Menu(),
					h.TestID("menu"),
					h.Button(m.Item(0), h.TestID("item-0"), h.T("First")),
					h.Button(m.Item(1), h.TestID("item-1"), h.T("Second")),
				),
			)
		})

		dom.ByTestID("trigger").KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "am-first" {
			t.Fatalf("always-mounted focus on open: got %q, want am-first", got)
		}
		dom.ByTestID("trigger").KeyDown("ArrowUp")
		if got := dom.FocusedID(); got != "am-second" {
			t.Fatalf("always-mounted focus on ArrowUp: got %q, want am-second", got)
		}
	})
}

func TestMenuDisabledFnReactive(t *testing.T) {
	canDelete := rx.New(false)
	var (
		m        *Menu
		selected []string
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		m = NewMenu(ctx, MenuOptions{
			Items: []MenuItem{
				{ID: "dyn-copy", Label: "Copy", OnSelect: func() { selected = append(selected, "Copy") }},
				{
					ID:    "dyn-delete",
					Label: "Delete",
					DisabledFn: func(tr *rx.Track) bool {
						return !canDelete.Get(tr)
					},
					OnSelect: func() { selected = append(selected, "Delete") },
				},
				{ID: "dyn-export", Label: "Export", OnSelect: func() { selected = append(selected, "Export") }},
			},
		})
		return h.Div(
			h.Button(m.Trigger(), h.TestID("trigger"), h.T("Actions")),
			h.Div(
				m.Menu(),
				h.TestID("menu"),
				h.Button(m.Item(0), h.TestID("item-0"), h.T("Copy")),
				h.Button(m.Item(1), h.TestID("item-1"), h.T("Delete")),
				h.Button(m.Item(2), h.TestID("item-2"), h.T("Export")),
			),
		)
	})

	deleteBtn := dom.ByTestID("item-1")
	if v, _ := deleteBtn.Attr("aria-disabled"); v != "true" {
		t.Fatalf("initial aria-disabled: got %q, want true", v)
	}
	if v, _ := deleteBtn.Attr("tabindex"); v != "-1" {
		t.Fatalf("initial tabindex: got %q, want -1", v)
	}

	// Open menu: ArrowDown from Copy (0) skips reactively-disabled Delete (1) -> Export (2).
	dom.ByTestID("trigger").KeyDown("ArrowDown")
	if got := dom.FocusedID(); got != "dyn-copy" {
		t.Fatalf("initial focused: got %q, want dyn-copy", got)
	}
	dom.ByTestID("item-0").KeyDown("ArrowDown")
	if got := m.ActiveIndexSignal().Peek(); got != 2 {
		t.Fatalf("ArrowDown skipping DisabledFn item: active=%d, want 2", got)
	}
	if got := dom.FocusedID(); got != "dyn-export" {
		t.Fatalf("focused skipping DisabledFn item: got %q, want dyn-export", got)
	}

	// Clicking or programmatically selecting disabled Delete is blocked.
	deleteBtn.Click()
	m.Select(1)
	if !m.OpenSignal().Peek() || len(selected) != 0 {
		t.Fatalf("disabled item must not select: open=%v selected=%v", m.OpenSignal().Peek(), selected)
	}

	// Flip signal -> Delete becomes enabled reactively.
	canDelete.Set(true)
	dom.Flush()
	if v, _ := deleteBtn.Attr("aria-disabled"); v != "false" {
		t.Fatalf("re-enabled aria-disabled: got %q, want false", v)
	}

	// ArrowUp from Export (2) now lands on and focuses Delete (1).
	dom.ByTestID("item-2").KeyDown("ArrowUp")
	if got := m.ActiveIndexSignal().Peek(); got != 1 {
		t.Fatalf("ArrowUp after re-enable: active=%d, want 1", got)
	}
	if got := dom.FocusedID(); got != "dyn-delete" {
		t.Fatalf("focused after re-enable: got %q, want dyn-delete", got)
	}
	if v, _ := deleteBtn.Attr("tabindex"); v != "0" {
		t.Fatalf("active re-enabled tabindex: got %q, want 0", v)
	}
	if v, _ := deleteBtn.Attr("data-active"); v != "true" {
		t.Fatalf("active re-enabled data-active: got %q, want true", v)
	}

	// Enter selects re-enabled Delete and restores trigger focus.
	deleteBtn.KeyDown("Enter")
	if m.OpenSignal().Peek() || !slices.Equal(selected, []string{"Delete"}) {
		t.Fatalf("after selecting re-enabled item: open=%v selected=%v", m.OpenSignal().Peek(), selected)
	}
	if got := dom.FocusedID(); got != m.TriggerID() {
		t.Fatalf("focus after selecting re-enabled item: got %q, want %q", got, m.TriggerID())
	}

	// Flip signal back to disabled -> aria-disabled returns to true and Select is blocked again.
	canDelete.Set(false)
	dom.Flush()
	if v, _ := deleteBtn.Attr("aria-disabled"); v != "true" {
		t.Fatalf("re-disabled aria-disabled: got %q, want true", v)
	}
	m.Show()
	dom.Flush()
	m.Select(1)
	if !m.OpenSignal().Peek() || len(selected) != 1 {
		t.Fatalf("re-disabled item must not select: open=%v selected=%v", m.OpenSignal().Peek(), selected)
	}
}

func TestTabsDOMFocusMovement(t *testing.T) {
	t.Run("horizontal automatic activation moves DOM focus", func(t *testing.T) {
		var tabs *Tabs
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			tabs = NewTabs(ctx, TabsOptions{
				Items: []TabItem{
					{ID: "htab-0", Label: "Overview"},
					{ID: "htab-1", Label: "Billing", Disabled: true},
					{ID: "htab-2", Label: "Security"},
				},
				Orientation: OrientationHorizontal,
			})
			return h.Div(
				h.Div(
					tabs.List(),
					h.Button(tabs.Tab(0), h.TestID("tab-0"), h.T("Overview")),
					h.Button(tabs.Tab(1), h.TestID("tab-1"), h.T("Billing")),
					h.Button(tabs.Tab(2), h.TestID("tab-2"), h.T("Security")),
				),
				h.Div(tabs.Panel(0), h.T("Overview panel")),
				h.Div(tabs.Panel(1), h.T("Billing panel")),
				h.Div(tabs.Panel(2), h.T("Security panel")),
			)
		})

		dom.ByTestID("tab-0").KeyDown("ArrowRight")
		if got := dom.FocusedID(); got != "htab-2" {
			t.Fatalf("focus after ArrowRight skipping disabled: got %q, want htab-2", got)
		}

		dom.ByTestID("tab-2").KeyDown("ArrowRight")
		if got := dom.FocusedID(); got != "htab-0" {
			t.Fatalf("focus after wrap ArrowRight: got %q, want htab-0", got)
		}

		dom.ByTestID("tab-0").KeyDown("ArrowLeft")
		if got := dom.FocusedID(); got != "htab-2" {
			t.Fatalf("focus after wrap ArrowLeft: got %q, want htab-2", got)
		}

		dom.ByTestID("tab-2").KeyDown("Home")
		if got := dom.FocusedID(); got != "htab-0" {
			t.Fatalf("focus after Home: got %q, want htab-0", got)
		}

		dom.ByTestID("tab-0").KeyDown("End")
		if got := dom.FocusedID(); got != "htab-2" {
			t.Fatalf("focus after End: got %q, want htab-2", got)
		}
	})

	t.Run("vertical manual activation moves DOM focus without activating", func(t *testing.T) {
		var tabs *Tabs
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			tabs = NewTabs(ctx, TabsOptions{
				Items: []TabItem{
					{ID: "vtab-0", Label: "General"},
					{ID: "vtab-1", Label: "Advanced"},
					{ID: "vtab-2", Label: "Danger"},
				},
				Orientation:      OrientationVertical,
				ManualActivation: true,
			})
			return h.Div(
				h.Div(
					tabs.List(),
					h.Button(tabs.Tab(0), h.TestID("vtab-0"), h.T("General")),
					h.Button(tabs.Tab(1), h.TestID("vtab-1"), h.T("Advanced")),
					h.Button(tabs.Tab(2), h.TestID("vtab-2"), h.T("Danger")),
				),
				h.Div(tabs.Panel(0), h.T("General panel")),
				h.Div(tabs.Panel(1), h.T("Advanced panel")),
				h.Div(tabs.Panel(2), h.T("Danger panel")),
			)
		})

		dom.ByTestID("vtab-0").KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "vtab-1" {
			t.Fatalf("focus after ArrowDown: got %q, want vtab-1", got)
		}
		if tabs.ActiveIndexSignal().Peek() != 0 {
			t.Fatalf("manual activation should not change active on ArrowDown: got %d, want 0", tabs.ActiveIndexSignal().Peek())
		}

		dom.ByTestID("vtab-1").KeyDown("End")
		if got := dom.FocusedID(); got != "vtab-2" {
			t.Fatalf("focus after End: got %q, want vtab-2", got)
		}

		dom.ByTestID("vtab-2").KeyDown("ArrowUp")
		if got := dom.FocusedID(); got != "vtab-1" {
			t.Fatalf("focus after ArrowUp: got %q, want vtab-1", got)
		}

		dom.ByTestID("vtab-1").KeyDown("Home")
		if got := dom.FocusedID(); got != "vtab-0" {
			t.Fatalf("focus after Home: got %q, want vtab-0", got)
		}

		dom.ByTestID("vtab-0").KeyDown("ArrowDown")
		dom.ByTestID("vtab-1").KeyDown("Enter")
		if tabs.ActiveIndexSignal().Peek() != 1 || dom.FocusedID() != "vtab-1" {
			t.Fatalf("after Enter on vtab-1: active=%d focused=%q, want 1/vtab-1", tabs.ActiveIndexSignal().Peek(), dom.FocusedID())
		}
	})
}

func TestNestedEscapeInsideDialogPreservesDialog(t *testing.T) {
	var (
		dlg  *Dialog
		menu *Menu
		cb   *Combobox
		tip  *Tooltip
	)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		dlg = NewDialog(ctx, DialogOptions{InitialOpen: true})
		menu = NewMenu(ctx, MenuOptions{
			Items: []MenuItem{{ID: "dlg-mi-0", Label: "Copy"}},
		})
		cb = NewCombobox(ctx, ComboboxOptions{
			Options: []ComboboxOption{{Value: "go", Label: "Go"}},
		})
		tip = NewTooltip(ctx, TooltipOptions{})
		return h.Div(
			dlg.Dialog(),
			h.TestID("dlg"),
			h.Button(menu.Trigger(), h.TestID("m-trig"), h.T("Menu")),
			h.If(menu.IsOpen, func(_ context.Context) h.Node {
				return h.Div(
					menu.Menu(),
					h.Button(menu.Item(0), h.TestID("m-item"), h.T("Copy")),
				)
			}),
			h.Input(cb.Input(), h.TestID("cb-in")),
			h.Button(tip.Trigger(), h.TestID("tip-trig"), h.T("Help")),
		)
	})

	// 1. Open Menu -> Escape closes Menu only; Dialog stays open.
	dom.ByTestID("m-trig").KeyDown("ArrowDown")
	dom.ByTestID("m-item").KeyDown("Escape")
	if menu.OpenSignal().Peek() || !dlg.OpenSignal().Peek() {
		t.Fatalf("after Menu Escape: menu=%v dlg=%v, want false/true", menu.OpenSignal().Peek(), dlg.OpenSignal().Peek())
	}

	// 2. Open Combobox -> Escape closes Combobox only; Dialog stays open.
	dom.ByTestID("cb-in").KeyDown("ArrowDown")
	dom.ByTestID("cb-in").KeyDown("Escape")
	if cb.OpenSignal().Peek() || !dlg.OpenSignal().Peek() {
		t.Fatalf("after Combobox Escape: cb=%v dlg=%v, want false/true", cb.OpenSignal().Peek(), dlg.OpenSignal().Peek())
	}

	// 3. Open Tooltip -> Escape closes Tooltip only; Dialog stays open.
	tip.Show()
	dom.Flush()
	dom.ByTestID("tip-trig").KeyDown("Escape")
	if tip.OpenSignal().Peek() || !dlg.OpenSignal().Peek() {
		t.Fatalf("after Tooltip Escape: tip=%v dlg=%v, want false/true", tip.OpenSignal().Peek(), dlg.OpenSignal().Peek())
	}

	// 4. Escape when no inner widget is open closes Dialog.
	dom.ByTestID("cb-in").KeyDown("Escape")
	if dlg.OpenSignal().Peek() {
		t.Fatal("expected Dialog to close when inner widget did not handle Escape")
	}
}

func TestMenuAndComboboxTabClosesPopupWithoutPreventDefault(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	m := NewMenu(ctx, MenuOptions{
		Items: []MenuItem{{Label: "Copy"}, {Label: "Paste"}},
	})
	menuEl := mountElem(t, ctx, h.Div(m.Menu()))
	m.Show()
	if prevented := menuEl.fire("keydown", view.EventData{Key: "Tab"}); prevented {
		t.Fatal("Menu Tab must not preventDefault")
	}
	if m.OpenSignal().Peek() || m.ActiveIndexSignal().Peek() != -1 {
		t.Fatalf("Menu after Tab: open=%v active=%d, want false/-1", m.OpenSignal().Peek(), m.ActiveIndexSignal().Peek())
	}

	cb := NewCombobox(ctx, ComboboxOptions{
		Options: []ComboboxOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}},
	})
	cbInput := mountElem(t, ctx, h.Input(cb.Input()))
	cb.HandleKeyDown("ArrowDown")
	if !cb.OpenSignal().Peek() || cb.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("Combobox before Tab: open=%v active=%d", cb.OpenSignal().Peek(), cb.ActiveIndexSignal().Peek())
	}
	if prevented := cbInput.fire("keydown", view.EventData{Key: "Tab"}); prevented {
		t.Fatal("Combobox Tab must not preventDefault")
	}
	if cb.OpenSignal().Peek() || cb.ActiveIndexSignal().Peek() != -1 {
		t.Fatalf("Combobox after Tab: open=%v active=%d, want false/-1", cb.OpenSignal().Peek(), cb.ActiveIndexSignal().Peek())
	}
}

func TestMenuHoverFocusModifiersAndCheckbox(t *testing.T) {
	checked := rx.New(true)
	var m *Menu

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		m = NewMenu(ctx, MenuOptions{
			Items: []MenuItem{
				{ID: "mh-save", Label: "Save"},
				{ID: "mh-wrap", Label: "Word Wrap", CheckedFn: checked.Get, OnSelect: func() {
					checked.Set(!checked.Peek())
				}},
			},
		})
		return h.Div(
			h.Button(m.Trigger(), h.TestID("trig"), h.T("File")),
			h.Div(
				m.Menu(),
				h.TestID("menu"),
				h.Button(m.Item(0), h.TestID("item-0"), h.T("Save")),
				h.Button(m.Item(1), h.TestID("item-1"), h.T("Word Wrap")),
			),
		)
	})

	// CheckedFn item gets role="menuitemcheckbox" and reactive aria-checked.
	wrapEl := dom.ByTestID("item-1")
	if v, _ := wrapEl.Attr("role"); v != "menuitemcheckbox" {
		t.Fatalf("wrap role = %q, want menuitemcheckbox", v)
	}
	if v, _ := wrapEl.Attr("aria-checked"); v != "true" {
		t.Fatalf("wrap initial aria-checked = %q, want true", v)
	}

	// Open menu inside a batch -> rx.AfterCommit focuses active item once commit completes.
	rx.Batch(context.Background(), func() {
		m.Show()
	})
	dom.Flush()
	if got := dom.FocusedID(); got != "mh-save" {
		t.Fatalf("focused after batched Show = %q, want mh-save", got)
	}

	// Clicking CheckedFn item toggles aria-checked.
	wrapEl.Click()
	if checked.Peek() {
		t.Fatal("expected click on Word Wrap to toggle checked to false")
	}
	if v, _ := wrapEl.Attr("aria-checked"); v != "false" {
		t.Fatalf("wrap aria-checked after toggle = %q, want false", v)
	}

	// Modifier keys (Ctrl+q, Alt+ArrowDown) must NOT be handled or preventDefault.
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	m2 := NewMenu(ctx, MenuOptions{
		Items: []MenuItem{{Label: "Save"}, {Label: "Quit"}},
	})
	menuEl := mountElem(t, ctx, h.Div(m2.Menu()))
	trigEl := mountElem(t, ctx, h.Button(m2.Trigger()))
	m2.Show()
	if prevented := menuEl.fire("keydown", view.EventData{Key: "q", CtrlKey: true}); prevented {
		t.Fatal("Ctrl+q must not trigger menu typeahead or preventDefault")
	}
	if m2.ActiveIndexSignal().Peek() != 0 {
		t.Fatalf("Ctrl+q changed active index to %d, want 0", m2.ActiveIndexSignal().Peek())
	}
	if prevented := trigEl.fire("keydown", view.EventData{Key: "ArrowDown", AltKey: true}); prevented {
		t.Fatal("Alt+ArrowDown on trigger must not be swallowed")
	}

	// Modifier keys are also ignored on Tabs, Listbox, and Toolbar.
	tabs := NewTabs(ctx, TabsOptions{Items: []TabItem{{Label: "A"}, {Label: "B"}}})
	tab0 := mountElem(t, ctx, h.Button(tabs.Tab(0)))
	if tab0.fire("keydown", view.EventData{Key: "ArrowRight", CtrlKey: true}) || tabs.ActiveIndexSignal().Peek() != 0 {
		t.Fatal("Ctrl+ArrowRight on Tabs must be ignored")
	}
	lb := NewListbox(ctx, ListboxOptions{Options: []ListboxOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}})
	lbEl := mountElem(t, ctx, h.Div(lb.Listbox()))
	if lbEl.fire("keydown", view.EventData{Key: "b", MetaKey: true}) || lb.FocusedIndexSignal().Peek() != 0 {
		t.Fatal("Meta+b on Listbox must be ignored")
	}
	tb := NewToolbar(ctx, ToolbarOptions{Count: 2})
	tb0 := mountElem(t, ctx, h.Button(tb.Item(0)))
	if tb0.fire("keydown", view.EventData{Key: "ArrowRight", AltKey: true}) || tb.FocusedIndexSignal().Peek() != 0 {
		t.Fatal("Alt+ArrowRight on Toolbar must be ignored")
	}
}

func TestComboboxIMEComposingAndBindValue(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	cb := NewCombobox(ctx, ComboboxOptions{
		Options: []ComboboxOption{
			{Value: "go", Label: "Go"},
			{Value: "rust", Label: "Rust"},
		},
	})
	inputEl := mountElem(t, ctx, h.Input(cb.Input()))
	cb.HandleKeyDown("ArrowDown")
	// Enter during IME composition must be ignored (neither selects nor prevents default).
	if prevented := inputEl.fire("keydown", view.EventData{Key: "Enter", IsComposing: true}); prevented {
		t.Fatal("IME composing Enter must not preventDefault")
	}
	if cb.SelectedSignal().Peek() != "" || !cb.OpenSignal().Peek() {
		t.Fatalf("IME composing Enter should not select: selected=%q open=%v", cb.SelectedSignal().Peek(), cb.OpenSignal().Peek())
	}

	// Mounted via testkit: h.BindValue(c.query) keeps DOM input value synced with SelectOption!
	var cb2 *Combobox
	dom := testkit.Mount(t, func(mCtx context.Context) h.Node {
		cb2 = NewCombobox(mCtx, ComboboxOptions{
			Options: []ComboboxOption{
				{Value: "go", Label: "Go"},
				{Value: "rust", Label: "Rust"},
			},
		})
		return h.Div(
			h.Input(cb2.Input(), h.TestID("cb-input")),
			h.Div(
				cb2.Listbox(),
				h.Div(cb2.Option(0), h.TestID("opt-0"), h.T("Go")),
				h.Div(cb2.Option(1), h.TestID("opt-1"), h.T("Rust")),
			),
		)
	})

	dom.ByTestID("opt-1").Click()
	if got := dom.ByTestID("cb-input").Value(); got != "Rust" {
		t.Fatalf("combobox input DOM value after option select = %q, want Rust", got)
	}
}

func TestMenuOutsideClickAndFocusLeaving(t *testing.T) {
	t.Run("outside pointerdown, mousedown, focusin, and window blur dismiss conditionally mounted Menu", func(t *testing.T) {
		var (
			m        *Menu
			selected []string
			changes  []bool
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m = NewMenu(ctx, MenuOptions{
				Items: []MenuItem{
					{ID: "oc-copy", Label: "Copy", OnSelect: func() { selected = append(selected, "Copy") }},
					{ID: "oc-disabled", Label: "Disabled", Disabled: true},
				},
				OnOpenChange: func(open bool) {
					changes = append(changes, open)
				},
			})
			return h.Div(
				h.Button(m.Trigger(), h.TestID("trigger"), h.T("Actions")),
				h.If(m.IsOpen, func(_ context.Context) h.Node {
					return h.Div(
						m.Menu(),
						h.TestID("menu"),
						h.Button(m.Item(0), h.TestID("item-0"), h.T("Copy")),
						h.Button(m.Item(1), h.TestID("item-1"), h.T("Disabled")),
					)
				}),
			)
		})

		trigger := dom.ByTestID("trigger")

		// Outside primary pointerdown closes open menu.
		trigger.Click()
		if !m.OpenSignal().Peek() {
			t.Fatal("expected menu open after trigger click")
		}
		dom.DispatchDocumentEvent("pointerdown", view.EventData{Button: 0})
		if m.OpenSignal().Peek() {
			t.Fatal("expected outside primary pointerdown to close menu")
		}

		// Secondary button (right-click) outside does not close; primary mousedown closes.
		trigger.Click()
		dom.DispatchDocumentEvent("pointerdown", view.EventData{Button: 2})
		dom.DispatchDocumentEvent("mousedown", view.EventData{Button: 2})
		if !m.OpenSignal().Peek() {
			t.Fatal("non-primary outside click should not close menu")
		}
		dom.DispatchDocumentEvent("mousedown", view.EventData{Button: 0})
		if m.OpenSignal().Peek() {
			t.Fatal("expected outside primary mousedown to close menu")
		}

		// Focus moving to an element outside menu & trigger closes menu.
		trigger.Click()
		dom.DispatchDocumentEvent("focusin", view.EventData{})
		if m.OpenSignal().Peek() {
			t.Fatal("expected outside focusin to close menu")
		}

		// Window blur closes menu.
		trigger.Click()
		dom.DispatchWindowEvent("blur", view.EventData{})
		if m.OpenSignal().Peek() {
			t.Fatal("expected window blur to close menu")
		}

		// Clicking disabled item keeps menu open; clicking enabled item selects and closes.
		trigger.Click()
		dom.ByTestID("item-1").Click()
		if !m.OpenSignal().Peek() || len(selected) != 0 {
			t.Fatalf("disabled item click: open=%v selected=%v, want true/[]", m.OpenSignal().Peek(), selected)
		}
		dom.ByTestID("item-0").Click()
		if m.OpenSignal().Peek() || !slices.Equal(selected, []string{"Copy"}) {
			t.Fatalf("enabled item click: open=%v selected=%v, want false/[Copy]", m.OpenSignal().Peek(), selected)
		}
		if got := dom.FocusedID(); got != m.TriggerID() {
			t.Fatalf("focus after item select = %q, want %q", got, m.TriggerID())
		}

		// Clicking trigger twice toggles open -> closed cleanly.
		trigger.Click()
		if !m.OpenSignal().Peek() {
			t.Fatal("expected open on trigger click")
		}
		trigger.Click()
		if m.OpenSignal().Peek() {
			t.Fatal("expected closed on second trigger click")
		}

		// Listeners are cleaned up while unmounted; extra outside events are no-ops.
		prevLen := len(changes)
		dom.DispatchDocumentEvent("pointerdown", view.EventData{Button: 0})
		dom.DispatchDocumentEvent("mousedown", view.EventData{Button: 0})
		dom.DispatchDocumentEvent("focusin", view.EventData{})
		dom.DispatchWindowEvent("blur", view.EventData{})
		if len(changes) != prevLen {
			t.Fatalf("closed/unmounted menu emitted unexpected OnOpenChange: %v", changes[prevLen:])
		}
	})

	t.Run("capture guards keep menu open on inside clicks, trigger toggle, and internal focus handoff", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var selected []string
		m := NewMenu(ctx, MenuOptions{
			Items: []MenuItem{
				{ID: "cg-0", Label: "Edit", OnSelect: func() { selected = append(selected, "Edit") }},
				{ID: "cg-1", Label: "Delete"},
			},
		})

		type eventSet struct {
			capture map[string][]view.EventHandler
			bubble  map[string][]view.EventHandler
			doc     map[string][]view.EventHandler
		}
		extract := func(items []h.Item) *eventSet {
			es := &eventSet{
				capture: make(map[string][]view.EventHandler),
				bubble:  make(map[string][]view.EventHandler),
				doc:     make(map[string][]view.EventHandler),
			}
			for _, it := range items {
				switch v := it.(type) {
				case view.EventHandler:
					if v.Capture {
						es.capture[v.Event] = append(es.capture[v.Event], v)
					} else {
						es.bubble[v.Event] = append(es.bubble[v.Event], v)
					}
				case view.GlobalEventHandler:
					if v.Target == "document" {
						es.doc[v.Handler.Event] = append(es.doc[v.Handler.Event], v.Handler)
					}
				}
			}
			return es
		}
		runList := func(list []view.EventHandler, data view.EventData) (stopped bool) {
			data.PreventFn = func() { data.DefaultPrevented = true }
			data.StopFn = func() { stopped = true }
			for _, hnd := range list {
				if hnd.Stop {
					stopped = true
				}
				if hnd.Fn != nil {
					hnd.Fn(data)
				}
			}
			return stopped
		}

		trigEv := extract(m.triggerItems())
		menuEv := extract(m.menuItems())

		// Simulate real browser dispatch on target: capture on target -> bubble on target -> document bubbling.
		dispatchOn := func(target *eventSet, ev string, data view.EventData) (bubbleStopped bool) {
			if target != nil {
				runList(target.capture[ev], data)
				bubbleStopped = runList(target.bubble[ev], data)
			}
			runList(menuEv.doc[ev], data)
			return bubbleStopped
		}

		// Open menu via trigger click.
		dispatchOn(trigEv, "pointerdown", view.EventData{Button: 0})
		dispatchOn(trigEv, "mousedown", view.EventData{Button: 0})
		dispatchOn(trigEv, "click", view.EventData{Button: 0})
		if !m.OpenSignal().Peek() {
			t.Fatal("expected menu open after trigger click sequence")
		}

		// Inside-menu pointerdown & mousedown keep menu open and stop bubbling propagation.
		if stopped := dispatchOn(menuEv, "pointerdown", view.EventData{Button: 0}); !stopped {
			t.Fatal("expected MenuAttrs bubbling pointerdown to call StopPropagation()")
		}
		if !m.OpenSignal().Peek() {
			t.Fatal("inside-menu pointerdown must keep menu open")
		}
		if stopped := dispatchOn(menuEv, "mousedown", view.EventData{Button: 0}); !stopped {
			t.Fatal("expected MenuAttrs bubbling mousedown to call StopPropagation()")
		}
		if !m.OpenSignal().Peek() {
			t.Fatal("inside-menu mousedown must keep menu open")
		}

		// Internal focus handoff (trigger -> menuitem, menuitem -> menuitem, menuitem -> trigger) keeps menu open.
		dispatchOn(menuEv, "focusin", view.EventData{})
		if !m.OpenSignal().Peek() {
			t.Fatal("focusin inside menu must keep menu open")
		}
		dispatchOn(trigEv, "focusin", view.EventData{})
		if !m.OpenSignal().Peek() {
			t.Fatal("focusin on trigger must keep menu open")
		}

		// Clicking trigger while open: pointerdown + mousedown + focusin keep it open so click toggles cleanly closed!
		dispatchOn(trigEv, "pointerdown", view.EventData{Button: 0})
		dispatchOn(trigEv, "mousedown", view.EventData{Button: 0})
		dispatchOn(trigEv, "focusin", view.EventData{})
		if !m.OpenSignal().Peek() {
			t.Fatal("trigger mousedown/pointerdown must not prematurely close before click toggle")
		}
		dispatchOn(trigEv, "click", view.EventData{Button: 0})
		if m.OpenSignal().Peek() {
			t.Fatal("trigger click while open must toggle menu cleanly closed")
		}

		// Reopen, then click outside (nil target -> only document listeners fire) closes menu.
		m.Show()
		dispatchOn(nil, "pointerdown", view.EventData{Button: 0})
		if m.OpenSignal().Peek() {
			t.Fatal("outside pointerdown must close menu")
		}

		// Reopen, then focus moves outside (nil target -> only document focusin fires) closes menu.
		m.Show()
		dispatchOn(nil, "focusin", view.EventData{})
		if m.OpenSignal().Peek() {
			t.Fatal("outside focusin must close menu")
		}

		// Reopen, click inside menu, and activate item 0 -> OnSelect runs and menu closes.
		m.Show()
		dispatchOn(menuEv, "pointerdown", view.EventData{Button: 0})
		dispatchOn(menuEv, "mousedown", view.EventData{Button: 0})
		m.Select(0)
		if m.OpenSignal().Peek() || !slices.Equal(selected, []string{"Edit"}) {
			t.Fatalf("after inside select: open=%v selected=%v, want false/[Edit]", m.OpenSignal().Peek(), selected)
		}
	})

	t.Run("always-mounted Menu ignores outside events while closed and dismisses when open", func(t *testing.T) {
		var (
			m       *Menu
			changes []bool
		)
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m = NewMenu(ctx, MenuOptions{
				Items: []MenuItem{{ID: "am-oc-0", Label: "One"}},
				OnOpenChange: func(open bool) {
					changes = append(changes, open)
				},
			})
			return h.Div(
				h.Button(m.Trigger(), h.TestID("trigger"), h.T("Menu")),
				h.Div(
					m.Menu(),
					h.TestID("menu"),
					h.Button(m.Item(0), h.TestID("item-0"), h.T("One")),
				),
			)
		})

		// While closed, outside events are no-ops.
		dom.DispatchDocumentEvent("pointerdown", view.EventData{Button: 0})
		dom.DispatchDocumentEvent("mousedown", view.EventData{Button: 0})
		dom.DispatchDocumentEvent("focusin", view.EventData{})
		dom.DispatchWindowEvent("blur", view.EventData{})
		if len(changes) != 0 {
			t.Fatalf("expected 0 OnOpenChange while closed, got %v", changes)
		}

		// Open and dismiss via outside pointerdown.
		dom.ByTestID("trigger").Click()
		if !m.OpenSignal().Peek() {
			t.Fatal("expected always-mounted menu open")
		}
		dom.DispatchDocumentEvent("pointerdown", view.EventData{Button: 0})
		if m.OpenSignal().Peek() {
			t.Fatal("expected always-mounted menu closed after outside pointerdown")
		}
		if !slices.Equal(changes, []bool{true, false}) {
			t.Fatalf("OnOpenChange = %v, want [true false]", changes)
		}
	})
}

func queryByID(dom *testkit.TestDOM, id string) *testkit.TestEl {
	els := dom.QueryAll("#" + id)
	if len(els) == 0 {
		return nil
	}
	return els[0]
}

func TestMenuPanelDefaultCustomAndSelectionPaths(t *testing.T) {
	t.Run("default renderer, Items copy, all selection paths, and outside dismiss", func(t *testing.T) {
		checked := rx.New(false)
		var (
			m          *Menu
			itemEvents []string
			menuEvents []int
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m = NewMenu(ctx, MenuOptions{
				Items: []MenuItem{
					{ID: "mp-new", Label: "New", OnSelect: func() { itemEvents = append(itemEvents, "New") }},
					{ID: "mp-disabled", Label: "Disabled", Disabled: true, OnSelect: func() { itemEvents = append(itemEvents, "Disabled") }},
					{ID: "mp-save", Label: "Save", OnSelect: func() { itemEvents = append(itemEvents, "Save") }},
					{
						ID:        "mp-wrap",
						Label:     "Word Wrap",
						CheckedFn: checked.Get,
						OnSelect: func() {
							checked.Set(!checked.Peek())
							itemEvents = append(itemEvents, "Word Wrap")
						},
					},
				},
				OnSelect: func(idx int, _ MenuItem) {
					menuEvents = append(menuEvents, idx)
				},
			})
			return h.Div(
				h.Button(m.Trigger(), h.TestID("trigger"), h.T("File")),
				m.Panel(nil, h.TestID("menu-panel"), h.Data("surface", "menu")),
			)
		})

		// Items() returns a defensive copy.
		itemsCopy := m.Items()
		if len(itemsCopy) != 4 || itemsCopy[0].Label != "New" || itemsCopy[3].Label != "Word Wrap" {
			t.Fatalf("unexpected Items(): %+v", itemsCopy)
		}
		itemsCopy[0].Label = "Mutated"
		if m.Items()[0].Label != "New" {
			t.Fatal("mutating Items() copy affected Menu internal state")
		}

		// Closed initially: panel is not mounted in DOM.
		if dom.ByTestID("menu-panel").Exists() {
			t.Fatal("expected Menu.Panel unmounted while closed")
		}

		// Open via trigger click -> panel mounts with <ul>, WAI-ARIA attrs, custom panelAttrs, and default <li> items.
		dom.ByTestID("trigger").Click()
		panel := dom.ByTestID("menu-panel")
		if !panel.Exists() {
			t.Fatal("expected Menu.Panel mounted when open")
		}
		if v, _ := panel.Attr("role"); v != "menu" {
			t.Fatalf("panel role = %q, want menu", v)
		}
		if v, _ := panel.Attr("id"); v != m.ID() {
			t.Fatalf("panel id = %q, want %q", v, m.ID())
		}
		if v, _ := panel.Attr("aria-labelledby"); v != m.TriggerID() {
			t.Fatalf("panel aria-labelledby = %q, want %q", v, m.TriggerID())
		}
		if v, _ := panel.Attr("data-surface"); v != "menu" {
			t.Fatalf("panel data-surface = %q, want menu", v)
		}

		// Verify default <li> items and checkbox role.
		newEl := queryByID(dom, "mp-new")
		if newEl == nil || newEl.Text() != "New" {
			t.Fatalf("mp-new = %v, want text New", newEl)
		}
		if v, _ := newEl.Attr("role"); v != "menuitem" {
			t.Fatalf("mp-new role = %q, want menuitem", v)
		}
		wrapEl := queryByID(dom, "mp-wrap")
		if wrapEl == nil {
			t.Fatal("expected mp-wrap in DOM")
		}
		if v, _ := wrapEl.Attr("role"); v != "menuitemcheckbox" {
			t.Fatalf("mp-wrap role = %q, want menuitemcheckbox", v)
		}
		if v, _ := wrapEl.Attr("aria-checked"); v != "false" {
			t.Fatalf("mp-wrap aria-checked = %q, want false", v)
		}

		// Disabled item click does nothing.
		queryByID(dom, "mp-disabled").Click()
		if !m.OpenSignal().Peek() || len(itemEvents) != 0 || len(menuEvents) != 0 {
			t.Fatalf("disabled click should be ignored: open=%v items=%v menu=%v", m.OpenSignal().Peek(), itemEvents, menuEvents)
		}

		// Path 1: Click selection fires both MenuItem.OnSelect and MenuOptions.OnSelect and unmounts panel.
		wrapEl.Click()
		if m.OpenSignal().Peek() || dom.ByTestID("menu-panel").Exists() {
			t.Fatal("expected panel closed and unmounted after item click")
		}
		if !checked.Peek() {
			t.Fatal("expected Word Wrap OnSelect to toggle checked")
		}

		// Path 2: Enter key selection fires both callbacks.
		dom.ByTestID("trigger").Click()
		dom.ByTestID("menu-panel").KeyDown("Enter")
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Enter")
		}

		// Path 3: Space key selection fires both callbacks.
		dom.ByTestID("trigger").Click()
		dom.ByTestID("menu-panel").KeyDown("ArrowDown") // skips disabled idx 1 -> idx 2 (Save)
		dom.ByTestID("menu-panel").KeyDown(" ")
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Space")
		}

		// Path 4: Direct Select(idx) fires both callbacks.
		m.Show()
		m.Select(0)
		if m.OpenSignal().Peek() {
			t.Fatal("expected menu closed after Select(0)")
		}

		wantItemEvents := []string{"Word Wrap", "New", "Save", "New"}
		wantMenuEvents := []int{3, 0, 2, 0}
		if !slices.Equal(itemEvents, wantItemEvents) {
			t.Fatalf("item OnSelect sequence = %v, want %v", itemEvents, wantItemEvents)
		}
		if !slices.Equal(menuEvents, wantMenuEvents) {
			t.Fatalf("menu OnSelect sequence = %v, want %v", menuEvents, wantMenuEvents)
		}

		// Outside pointerdown closes and unmounts Panel.
		dom.ByTestID("trigger").Click()
		if !dom.ByTestID("menu-panel").Exists() {
			t.Fatal("expected panel mounted after reopen")
		}
		dom.DispatchDocumentEvent("pointerdown", view.EventData{Button: 0})
		if m.OpenSignal().Peek() || dom.ByTestID("menu-panel").Exists() {
			t.Fatal("expected panel dismissed and unmounted on outside pointerdown")
		}
	})

	t.Run("custom renderItem callback", func(t *testing.T) {
		var (
			m      *Menu
			picked []string
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m = NewMenu(ctx, MenuOptions{
				Items: []MenuItem{
					{Label: "Edit", OnSelect: func() { picked = append(picked, "Edit") }},
					{Label: "Delete", OnSelect: func() { picked = append(picked, "Delete") }},
				},
			})
			return h.Div(
				h.Button(m.Trigger(), h.TestID("trigger"), h.T("More")),
				m.Panel(func(idx int, item MenuItem) h.Node {
					return h.Li(
						m.Item(idx),
						h.TestID("custom-item-"+item.Label),
						h.Data("row", "custom"),
						h.Span(h.T("* "+item.Label)),
					)
				}, h.TestID("custom-panel")),
			)
		})

		m.Show()
		el := dom.ByTestID("custom-item-Delete")
		if !el.Exists() {
			t.Fatal("expected custom rendered item in DOM")
		}
		if v, _ := el.Attr("data-row"); v != "custom" {
			t.Fatalf("custom item data-row = %q, want custom", v)
		}
		if got := el.Text(); got != "* Delete" {
			t.Fatalf("custom item text = %q, want '* Delete'", got)
		}
		el.Click()
		if m.OpenSignal().Peek() || dom.ByTestID("custom-panel").Exists() {
			t.Fatal("expected custom panel closed after click")
		}
		if !slices.Equal(picked, []string{"Delete"}) {
			t.Fatalf("picked = %v, want [Delete]", picked)
		}
	})
}

func TestComboboxPanelFilteringSelectionAndCallbacks(t *testing.T) {
	t.Run("default renderer, Options copy, reactive filtering, and per-option OnSelect", func(t *testing.T) {
		var (
			cb           *Combobox
			optCallbacks []string
			cbCallbacks  []string
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			cb = NewCombobox(ctx, ComboboxOptions{
				Options: []ComboboxOption{
					{Value: "apple", Label: "Apple", OnSelect: func() { optCallbacks = append(optCallbacks, "opt:apple") }},
					{Value: "apricot", Label: "Apricot", Disabled: true, OnSelect: func() { optCallbacks = append(optCallbacks, "opt:apricot") }},
					{Value: "avocado", Label: "Avocado", OnSelect: func() { optCallbacks = append(optCallbacks, "opt:avocado") }},
					{Value: "banana", Label: "Banana", OnSelect: func() { optCallbacks = append(optCallbacks, "opt:banana") }},
				},
				OnSelect: func(opt ComboboxOption) {
					cbCallbacks = append(cbCallbacks, "cb:"+opt.Value)
				},
			})
			return h.Div(
				h.Input(cb.Input(), h.TestID("cb-input")),
				cb.Panel(nil, h.TestID("cb-panel"), h.Data("surface", "listbox")),
			)
		})

		// Options() returns a defensive copy.
		optsCopy := cb.Options()
		if len(optsCopy) != 4 || optsCopy[0].Value != "apple" || optsCopy[3].Value != "banana" {
			t.Fatalf("unexpected Options(): %+v", optsCopy)
		}
		optsCopy[0].Label = "Mutated"
		if cb.Options()[0].Label != "Apple" {
			t.Fatal("mutating Options() copy affected Combobox internal state")
		}

		// Closed initially: listbox panel is not mounted.
		if dom.ByTestID("cb-panel").Exists() {
			t.Fatal("expected Combobox.Panel unmounted while closed")
		}

		// ArrowDown opens panel and renders all 4 options.
		dom.ByTestID("cb-input").KeyDown("ArrowDown")
		panel := dom.ByTestID("cb-panel")
		if !panel.Exists() {
			t.Fatal("expected Combobox.Panel mounted when open")
		}
		if v, _ := panel.Attr("role"); v != "listbox" {
			t.Fatalf("panel role = %q, want listbox", v)
		}
		if v, _ := panel.Attr("id"); v != cb.ListboxID() {
			t.Fatalf("panel id = %q, want %q", v, cb.ListboxID())
		}
		if v, _ := panel.Attr("data-surface"); v != "listbox" {
			t.Fatalf("panel data-surface = %q, want listbox", v)
		}
		for i, wantLabel := range []string{"Apple", "Apricot", "Avocado", "Banana"} {
			optEl := queryByID(dom, cb.OptionID(i))
			if optEl == nil || optEl.Text() != wantLabel {
				t.Fatalf("option %d: el=%v, want %q", i, optEl, wantLabel)
			}
		}

		// Filtering reactively updates rendered <li> nodes inside open Panel.
		cb.QuerySignal().Set("av")
		if queryByID(dom, cb.OptionID(0)) != nil || queryByID(dom, cb.OptionID(1)) != nil || queryByID(dom, cb.OptionID(3)) != nil {
			t.Fatal("expected non-matching options removed from Panel when filtered to 'av'")
		}
		avocadoEl := queryByID(dom, cb.OptionID(2))
		if avocadoEl == nil || avocadoEl.Text() != "Avocado" {
			t.Fatal("expected matching option Avocado rendered in Panel")
		}

		// Clicking filtered option invokes both per-option OnSelect and ComboboxOptions.OnSelect, closes & unmounts panel.
		avocadoEl.Click()
		if cb.OpenSignal().Peek() || dom.ByTestID("cb-panel").Exists() {
			t.Fatal("expected Combobox.Panel closed and unmounted after option click")
		}
		if cb.SelectedSignal().Peek() != "avocado" || cb.QuerySignal().Peek() != "Avocado" {
			t.Fatalf("after click: selected=%q query=%q, want avocado/Avocado", cb.SelectedSignal().Peek(), cb.QuerySignal().Peek())
		}

		// Reopen with empty query, verify disabled option click does nothing, then select via Enter and SelectOption.
		cb.QuerySignal().Set("")
		dom.ByTestID("cb-input").KeyDown("ArrowDown") // opens at idx 0 (Apple)
		queryByID(dom, cb.OptionID(1)).Click()        // disabled Apricot -> ignored
		if !cb.OpenSignal().Peek() || cb.SelectedSignal().Peek() != "avocado" {
			t.Fatal("disabled option click must not close or change selection")
		}
		dom.ByTestID("cb-input").KeyDown("Enter") // selects Apple (idx 0)
		if cb.OpenSignal().Peek() || cb.SelectedSignal().Peek() != "apple" {
			t.Fatalf("after Enter: open=%v selected=%q, want false/apple", cb.OpenSignal().Peek(), cb.SelectedSignal().Peek())
		}
		cb.SelectOption(3) // direct SelectOption for Banana

		wantOpt := []string{"opt:avocado", "opt:apple", "opt:banana"}
		wantCb := []string{"cb:avocado", "cb:apple", "cb:banana"}
		if !slices.Equal(optCallbacks, wantOpt) {
			t.Fatalf("option OnSelect sequence = %v, want %v", optCallbacks, wantOpt)
		}
		if !slices.Equal(cbCallbacks, wantCb) {
			t.Fatalf("combobox OnSelect sequence = %v, want %v", cbCallbacks, wantCb)
		}
	})

	t.Run("custom renderOption preserves original option index while filtered", func(t *testing.T) {
		var (
			cb     *Combobox
			picked string
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			cb = NewCombobox(ctx, ComboboxOptions{
				Options: []ComboboxOption{
					{Value: "go", Label: "Go"},
					{Value: "rust", Label: "Rust", OnSelect: func() { picked = "rust" }},
					{Value: "zig", Label: "Zig"},
				},
			})
			return h.Div(
				h.Input(cb.Input(), h.TestID("cb-in")),
				cb.Panel(func(idx int, opt ComboboxOption) h.Node {
					return h.Li(
						cb.Option(idx),
						h.TestID("custom-opt-"+opt.Value),
						h.Data("opt", "custom"),
						h.T("["+opt.Value+"] "+opt.Label),
					)
				}, h.TestID("custom-cb-panel")),
			)
		})

		cb.QuerySignal().Set("ru")
		dom.ByTestID("cb-in").KeyDown("ArrowDown")

		if dom.ByTestID("custom-opt-go").Exists() || dom.ByTestID("custom-opt-zig").Exists() {
			t.Fatal("expected only matching custom option rendered")
		}
		rustEl := dom.ByTestID("custom-opt-rust")
		if !rustEl.Exists() || rustEl.Text() != "[rust] Rust" {
			t.Fatalf("custom rust option: exists=%v text=%q", rustEl.Exists(), rustEl.Text())
		}
		if v, _ := rustEl.Attr("id"); v != cb.OptionID(1) {
			t.Fatalf("custom rust option id = %q, want %q (original index 1)", v, cb.OptionID(1))
		}
		rustEl.Click()
		if cb.SelectedSignal().Peek() != "rust" || picked != "rust" || dom.ByTestID("custom-cb-panel").Exists() {
			t.Fatalf("after custom option click: selected=%q picked=%q panelExists=%v", cb.SelectedSignal().Peek(), picked, dom.ByTestID("custom-cb-panel").Exists())
		}
	})
}

func TestDialogShowForwardsTrapOpts(t *testing.T) {
	modalFalse := false
	tests := []struct {
		name      string
		opts      DialogOptions
		wantInert bool
		wantLock  bool
	}{
		{name: "defaults", opts: DialogOptions{}, wantInert: true, wantLock: true},
		{name: "disable inert", opts: DialogOptions{DisableInertBackground: true}, wantInert: false, wantLock: true},
		{name: "disable scroll lock", opts: DialogOptions{DisableScrollLock: true}, wantInert: true, wantLock: false},
		{name: "disable both", opts: DialogOptions{DisableInertBackground: true, DisableScrollLock: true}, wantInert: false, wantLock: false},
		{name: "non-modal", opts: DialogOptions{Modal: &modalFalse}, wantInert: false, wantLock: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			d := NewDialog(ctx, tc.opts)
			mountElem(t, ctx, h.Div(d.Dialog()))
			d.Show()

			s := getState(ctx)
			s.mu.Lock()
			if len(s.activeTraps) != 1 {
				s.mu.Unlock()
				t.Fatalf("activeTraps len: got %d, want 1", len(s.activeTraps))
			}
			var rec *trapRecord
			for _, r := range s.activeTraps {
				rec = r
			}
			s.mu.Unlock()

			if rec.opts.InertBackground != tc.wantInert || rec.opts.LockScroll != tc.wantLock {
				t.Fatalf("FocusTrap opts: got inert=%v lock=%v, want inert=%v lock=%v",
					rec.opts.InertBackground, rec.opts.LockScroll, tc.wantInert, tc.wantLock)
			}
			d.Close()
		})
	}
}

func TestMenuButtonAndSelectPanelAttrs(t *testing.T) {
	t.Run("MenuButton applies PanelAttrs to popup ul", func(t *testing.T) {
		opts := MenuOptions{
			Items: []MenuItem{
				{Label: "Edit"},
				{Label: "Delete"},
			},
			PanelAttrs: []h.Item{
				h.TestID("menu-btn-panel"),
				h.Data("positioning", "dropdown-floating"),
				h.Data("placement", "bottom-end"),
			},
		}

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			return MenuButton(ctx, "Actions", opts, h.TestID("menu-btn-trigger"))
		})

		// Mutating caller slice after MenuButton mounts must not alter stored attrs.
		opts.PanelAttrs[1] = h.Data("positioning", "mutated")

		if dom.ByTestID("menu-btn-panel").Exists() {
			t.Fatal("expected MenuButton popup closed initially")
		}

		dom.ByTestID("menu-btn-trigger").Click()
		panel := dom.ByTestID("menu-btn-panel")
		if !panel.Exists() {
			t.Fatal("expected MenuButton popup rendered with PanelAttrs testid")
		}
		if v, _ := panel.Attr("role"); v != "menu" {
			t.Fatalf("MenuButton panel role = %q, want menu", v)
		}
		if v, _ := panel.Attr("data-positioning"); v != "dropdown-floating" {
			t.Fatalf("MenuButton panel data-positioning = %q, want dropdown-floating", v)
		}
		if v, _ := panel.Attr("data-placement"); v != "bottom-end" {
			t.Fatalf("MenuButton panel data-placement = %q, want bottom-end", v)
		}
	})

	t.Run("Select applies PanelAttrs to popup ul", func(t *testing.T) {
		opts := ComboboxOptions{
			Options: []ComboboxOption{
				{Value: "go", Label: "Go"},
				{Value: "rust", Label: "Rust"},
			},
			PanelAttrs: []h.Item{
				h.TestID("select-panel"),
				h.Data("positioning", "listbox-floating"),
				h.Data("placement", "top-start"),
			},
		}

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			return Select(ctx, opts, h.TestID("select-input"))
		})

		opts.PanelAttrs[1] = h.Data("positioning", "mutated")

		if dom.ByTestID("select-panel").Exists() {
			t.Fatal("expected Select popup closed initially")
		}

		dom.ByTestID("select-input").KeyDown("ArrowDown")
		panel := dom.ByTestID("select-panel")
		if !panel.Exists() {
			t.Fatal("expected Select popup rendered with PanelAttrs testid")
		}
		if v, _ := panel.Attr("role"); v != "listbox" {
			t.Fatalf("Select panel role = %q, want listbox", v)
		}
		if v, _ := panel.Attr("data-positioning"); v != "listbox-floating" {
			t.Fatalf("Select panel data-positioning = %q, want listbox-floating", v)
		}
		if v, _ := panel.Attr("data-placement"); v != "top-start" {
			t.Fatalf("Select panel data-placement = %q, want top-start", v)
		}
	})

	t.Run("Panel merges option PanelAttrs with caller panelAttrs", func(t *testing.T) {
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			m := NewMenu(ctx, MenuOptions{
				Items:      []MenuItem{{Label: "One"}},
				PanelAttrs: []h.Item{h.Data("from-opt", "menu")},
			})
			c := NewCombobox(ctx, ComboboxOptions{
				Options:    []ComboboxOption{{Value: "1", Label: "One"}},
				PanelAttrs: []h.Item{h.Data("from-opt", "combo")},
			})
			return h.Div(
				h.Button(m.Trigger(), h.TestID("m-trig")),
				m.Panel(nil, h.TestID("m-panel"), h.Data("from-call", "menu-call")),
				h.Input(c.Input(), h.TestID("c-in")),
				c.Panel(nil, h.TestID("c-panel"), h.Data("from-call", "combo-call")),
			)
		})

		dom.ByTestID("m-trig").Click()
		mp := dom.ByTestID("m-panel")
		if v, _ := mp.Attr("data-from-opt"); v != "menu" {
			t.Fatalf("menu panel data-from-opt = %q, want menu", v)
		}
		if v, _ := mp.Attr("data-from-call"); v != "menu-call" {
			t.Fatalf("menu panel data-from-call = %q, want menu-call", v)
		}

		dom.ByTestID("c-in").KeyDown("ArrowDown")
		cp := dom.ByTestID("c-panel")
		if v, _ := cp.Attr("data-from-opt"); v != "combo" {
			t.Fatalf("combo panel data-from-opt = %q, want combo", v)
		}
		if v, _ := cp.Attr("data-from-call"); v != "combo-call" {
			t.Fatalf("combo panel data-from-call = %q, want combo-call", v)
		}
	})
}
