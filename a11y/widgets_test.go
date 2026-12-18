package a11y

import (
	"context"
	"runtime"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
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
	if d.Open().Peek() {
		t.Fatal("expected dialog initially closed")
	}

	// Escape while closed is a no-op.
	if d.HandleKeyDown("Escape") {
		t.Fatal("expected Escape while closed to return false")
	}

	trigger := mountElem(t, ctx, h.Button(d.TriggerAttrs()...))
	dialogEl := mountElem(t, ctx, h.Div(d.DialogAttrs()...))
	titleEl := mountElem(t, ctx, h.H2(d.TitleAttrs()...))
	descEl := mountElem(t, ctx, h.P(d.DescAttrs()...))
	backdropEl := mountElem(t, ctx, h.Div(d.BackdropAttrs()...))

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
	if !d.Open().Peek() {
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
	if !d.Open().Peek() {
		t.Fatal("expected dialog still open after Enter")
	}

	// Escape closes dialog and prevents default.
	if prevented := dialogEl.fire("keydown", view.EventData{Key: "Escape"}); !prevented {
		t.Fatal("expected Escape on dialog to preventDefault")
	}
	if d.Open().Peek() {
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
	if !d.Open().Peek() {
		t.Fatal("expected dialog open after Toggle")
	}
	backdropEl.fire("click", view.EventData{})
	if d.Open().Peek() {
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

	if !d.Open().Peek() {
		t.Fatal("expected InitialOpen=true")
	}
	dialogEl := mountElem(t, ctx, h.Div(d.DialogAttrs()...))
	if v, _ := dialogEl.attr("aria-modal"); v != "false" {
		t.Fatalf("aria-modal: got %q, want false", v)
	}
	if d.HandleKeyDown("Escape") {
		t.Fatal("expected Escape ignored when CloseOnEscape=false")
	}
	if !d.Open().Peek() {
		t.Fatal("expected dialog to remain open")
	}
	if got := d.BackdropAttrs(); len(got) != 0 {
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
	dialogEl := mountElem(t, ctx, h.Div(d.DialogAttrs()...))
	backdropEl := mountElem(t, ctx, h.Div(d.BackdropAttrs()...))

	// Clicking inside the dialog surface stops propagation so a wrapping backdrop does not close it.
	_, stopped := dialogEl.fireWithStop("click", view.EventData{})
	if !stopped {
		t.Fatal("expected DialogAttrs click handler to call StopPropagation()")
	}
	if !stopped {
		backdropEl.fire("click", view.EventData{})
	}
	if !d.Open().Peek() {
		t.Fatal("dialog closed when clicking inside dialog surface")
	}

	// Clicking directly on the backdrop closes the dialog.
	backdropEl.fire("click", view.EventData{})
	if d.Open().Peek() {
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
	dialogEl := mountElem(t, ctx, h.Div(d.DialogAttrs()...))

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

	trigger := mountElem(t, ctx, h.Button(m.TriggerAttrs()...))
	menuEl := mountElem(t, ctx, h.Div(m.MenuAttrs()...))
	itemEls := make([]*mountedEl, 6)
	for i := range itemEls {
		itemEls[i] = mountElem(t, ctx, h.Button(m.ItemAttrs(i)...))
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
	if !m.Open().Peek() || m.ActiveIndex().Peek() != 1 {
		t.Fatalf("after trigger ArrowDown: open=%v active=%d, want true/1", m.Open().Peek(), m.ActiveIndex().Peek())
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
	if got := m.ActiveIndex().Peek(); got != 3 {
		t.Fatalf("after ArrowDown: got %d, want 3", got)
	}

	// ArrowDown -> index 4 ("Clone"), then wraps skipping disabled 5 & 0 -> index 1 ("Copy").
	m.HandleMenuKey("ArrowDown")
	if got := m.ActiveIndex().Peek(); got != 4 {
		t.Fatalf("after second ArrowDown: got %d, want 4", got)
	}
	m.HandleMenuKey("ArrowDown")
	if got := m.ActiveIndex().Peek(); got != 1 {
		t.Fatalf("after wrap ArrowDown: got %d, want 1", got)
	}

	// ArrowUp wraps backwards skipping disabled 0 & 5 -> index 4 ("Clone").
	m.HandleMenuKey("ArrowUp")
	if got := m.ActiveIndex().Peek(); got != 4 {
		t.Fatalf("after wrap ArrowUp: got %d, want 4", got)
	}

	// Home / End move to first / last enabled.
	m.HandleMenuKey("Home")
	if got := m.ActiveIndex().Peek(); got != 1 {
		t.Fatalf("after Home: got %d, want 1", got)
	}
	m.HandleMenuKey("End")
	if got := m.ActiveIndex().Peek(); got != 4 {
		t.Fatalf("after End: got %d, want 4", got)
	}

	// Single-char case-insensitive typeahead cycles enabled items starting with 'c'
	// (skips disabled "Cut" at index 2!): from 4 ("Clone") -> 1 ("Copy") -> 4 ("Clone").
	if !m.HandleMenuKey("c") {
		t.Fatal("expected typeahead 'c' handled")
	}
	if got := m.ActiveIndex().Peek(); got != 1 {
		t.Fatalf("typeahead 'c' from 4: got %d, want 1", got)
	}
	if !m.HandleMenuKey("C") {
		t.Fatal("expected typeahead 'C' handled")
	}
	if got := m.ActiveIndex().Peek(); got != 4 {
		t.Fatalf("typeahead 'C' from 1: got %d, want 4", got)
	}
	if !m.HandleMenuKey("p") || m.ActiveIndex().Peek() != 3 {
		t.Fatalf("typeahead 'p': active=%d, want 3", m.ActiveIndex().Peek())
	}
	// Disabled-only letter 'a' ("Archive") is not matched.
	if m.HandleMenuKey("a") {
		t.Fatal("expected disabled-only typeahead 'a' to return false")
	}

	// Mouseenter on disabled item is ignored; on enabled item updates active index.
	itemEls[2].fire("mouseenter", view.EventData{})
	if got := m.ActiveIndex().Peek(); got != 3 {
		t.Fatalf("mouseenter disabled should not change active: got %d, want 3", got)
	}
	itemEls[4].fire("mouseenter", view.EventData{})
	if got := m.ActiveIndex().Peek(); got != 4 {
		t.Fatalf("mouseenter enabled should update active: got %d, want 4", got)
	}

	// Enter selects active item, closes menu, and fires callbacks.
	menuEl.fire("keydown", view.EventData{Key: "Enter"})
	if m.Open().Peek() || m.ActiveIndex().Peek() != -1 {
		t.Fatalf("after Enter select: open=%v active=%d, want false/-1", m.Open().Peek(), m.ActiveIndex().Peek())
	}
	if !slices.Equal(itemClicks, []string{"Clone"}) || !slices.Equal(menuSelected, []int{4}) {
		t.Fatalf("unexpected callbacks: itemClicks=%v menuSelected=%v", itemClicks, menuSelected)
	}

	// ArrowUp on trigger opens at last enabled item (index 4).
	m.HandleTriggerKey("ArrowUp")
	if !m.Open().Peek() || m.ActiveIndex().Peek() != 4 {
		t.Fatalf("after trigger ArrowUp: open=%v active=%d, want true/4", m.Open().Peek(), m.ActiveIndex().Peek())
	}

	// Escape closes menu.
	m.HandleMenuKey("Escape")
	if m.Open().Peek() {
		t.Fatal("expected closed after Escape")
	}

	// Space / Enter on trigger toggles.
	m.HandleTriggerKey(" ")
	if !m.Open().Peek() {
		t.Fatal("expected open after trigger Space")
	}
	m.HandleTriggerKey("Enter")
	if m.Open().Peek() {
		t.Fatal("expected closed after trigger Enter")
	}

	// Clicking disabled item does nothing.
	m.Show()
	itemEls[2].fire("click", view.EventData{})
	if !m.Open().Peek() || len(menuSelected) != 1 {
		t.Fatal("clicking disabled menuitem should be ignored")
	}
	// Clicking enabled item selects it.
	itemEls[1].fire("click", view.EventData{})
	if m.Open().Peek() || !slices.Equal(menuSelected, []int{4, 1}) {
		t.Fatalf("after click Copy: open=%v selected=%v", m.Open().Peek(), menuSelected)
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
	if m.ActiveIndex().Peek() != 0 {
		t.Fatalf("initial active: got %d, want 0", m.ActiveIndex().Peek())
	}
	// Up at start stays at 0 when Loop=false.
	m.HandleMenuKey("ArrowUp")
	if m.ActiveIndex().Peek() != 0 {
		t.Fatalf("ArrowUp at start with Loop=false: got %d, want 0", m.ActiveIndex().Peek())
	}
	m.HandleMenuKey("ArrowDown")
	if m.ActiveIndex().Peek() != 2 {
		t.Fatalf("ArrowDown skipping disabled: got %d, want 2", m.ActiveIndex().Peek())
	}
	// Down at end stays at 2 when Loop=false.
	m.HandleMenuKey("ArrowDown")
	if m.ActiveIndex().Peek() != 2 {
		t.Fatalf("ArrowDown at end with Loop=false: got %d, want 2", m.ActiveIndex().Peek())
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

	inputEl := mountElem(t, ctx, h.Input(cb.InputAttrs()...))
	listboxEl := mountElem(t, ctx, h.Div(cb.ListboxAttrs()...))
	optEls := make([]*mountedEl, 4)
	for i := range optEls {
		optEls[i] = mountElem(t, ctx, h.Div(cb.OptionAttrs(i)...))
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
	if got := cb.Filtered().Peek(); !slices.Equal(got, []int{0, 1, 2, 3}) {
		t.Fatalf("initial Filtered: got %v, want [0 1 2 3]", got)
	}

	// ArrowDown opens at first enabled option (0: Apple) and updates aria-activedescendant.
	if !inputEl.fire("keydown", view.EventData{Key: "ArrowDown"}) {
		t.Fatal("expected ArrowDown handled")
	}
	if !cb.Open().Peek() || cb.ActiveIndex().Peek() != 0 {
		t.Fatalf("after ArrowDown: open=%v active=%d, want true/0", cb.Open().Peek(), cb.ActiveIndex().Peek())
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
	if cb.ActiveIndex().Peek() != 2 {
		t.Fatalf("after ArrowDown skip disabled: got %d, want 2", cb.ActiveIndex().Peek())
	}
	if v, _ := inputEl.attr("aria-activedescendant"); v != cb.OptionID(2) {
		t.Fatalf("aria-activedescendant: got %q, want %q", v, cb.OptionID(2))
	}

	// End -> Banana (3); Home -> Apple (0).
	cb.HandleKeyDown("End")
	if cb.ActiveIndex().Peek() != 3 {
		t.Fatalf("after End: got %d, want 3", cb.ActiveIndex().Peek())
	}
	cb.HandleKeyDown("Home")
	if cb.ActiveIndex().Peek() != 0 {
		t.Fatalf("after Home: got %d, want 0", cb.ActiveIndex().Peek())
	}

	// Case-insensitive filtering via Query signal ("a" matches Apple, Apricot, Avocado, Banana; "ap" matches 0, 1; "av" matches 2).
	cb.Query().Set("AV")
	if got := cb.Filtered().Peek(); !slices.Equal(got, []int{2}) {
		t.Fatalf("Filtered('AV'): got %v, want [2]", got)
	}
	// ActiveIndex 0 is now filtered out, so aria-activedescendant must clear!
	if _, ok := inputEl.attr("aria-activedescendant"); ok {
		t.Fatal("expected aria-activedescendant cleared when active option is filtered out")
	}
	// ArrowDown jumps to first enabled in filtered set (2: Avocado).
	cb.HandleKeyDown("ArrowDown")
	if cb.ActiveIndex().Peek() != 2 {
		t.Fatalf("after ArrowDown on filtered list: got %d, want 2", cb.ActiveIndex().Peek())
	}
	if v, _ := inputEl.attr("aria-activedescendant"); v != cb.OptionID(2) {
		t.Fatalf("aria-activedescendant: got %q, want %q", v, cb.OptionID(2))
	}

	// Enter selects Avocado, closes listbox, sets Selected & Query, sets aria-selected.
	if !cb.HandleKeyDown("Enter") {
		t.Fatal("expected Enter handled")
	}
	if cb.Open().Peek() {
		t.Fatal("expected combobox closed after Enter")
	}
	if cb.Selected().Peek() != "avocado" || cb.Query().Peek() != "Avocado" {
		t.Fatalf("after Enter: selected=%q query=%q, want avocado/Avocado", cb.Selected().Peek(), cb.Query().Peek())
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
	cb.Query().Set("")
	cb.HandleKeyDown("ArrowUp") // opens at last enabled (3: Banana)
	if !cb.Open().Peek() || cb.ActiveIndex().Peek() != 3 {
		t.Fatalf("after ArrowUp open: open=%v active=%d, want true/3", cb.Open().Peek(), cb.ActiveIndex().Peek())
	}
	if !cb.HandleKeyDown("Escape") {
		t.Fatal("expected Escape handled")
	}
	if cb.Open().Peek() || cb.ActiveIndex().Peek() != -1 {
		t.Fatalf("after Escape: open=%v active=%d, want false/-1", cb.Open().Peek(), cb.ActiveIndex().Peek())
	}

	// Disabled option click is ignored; enabled option click selects.
	optEls[1].fire("click", view.EventData{})
	if cb.Selected().Peek() != "avocado" {
		t.Fatal("disabled option click must not change selection")
	}
	optEls[3].fire("click", view.EventData{})
	if cb.Selected().Peek() != "banana" {
		t.Fatalf("enabled option click: got %q, want banana", cb.Selected().Peek())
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
	if got := cbCustom.Filtered().Peek(); !slices.Equal(got, []int{1}) {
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

		if tabs.Active().Peek() != 0 || tabs.Focused().Peek() != 0 {
			t.Fatalf("initial state: active=%d focused=%d, want 0/0", tabs.Active().Peek(), tabs.Focused().Peek())
		}

		listEl := mountElem(t, ctx, h.Div(tabs.ListAttrs()...))
		tabEls := []*mountedEl{
			mountElem(t, ctx, h.Button(tabs.TabAttrs(0)...)),
			mountElem(t, ctx, h.Button(tabs.TabAttrs(1)...)),
			mountElem(t, ctx, h.Button(tabs.TabAttrs(2)...)),
		}
		panelEls := []*mountedEl{
			mountElem(t, ctx, h.Div(tabs.PanelAttrs(0)...)),
			mountElem(t, ctx, h.Div(tabs.PanelAttrs(1)...)),
			mountElem(t, ctx, h.Div(tabs.PanelAttrs(2)...)),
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
		if tabs.Active().Peek() != 2 || tabs.Focused().Peek() != 2 {
			t.Fatalf("after ArrowRight: active=%d focused=%d, want 2/2", tabs.Active().Peek(), tabs.Focused().Peek())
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
		if tabs.Active().Peek() != 0 {
			t.Fatalf("after wrap ArrowRight: got %d, want 0", tabs.Active().Peek())
		}
		// ArrowLeft wraps to 2.
		tabs.HandleKeyDown("ArrowLeft")
		if tabs.Active().Peek() != 2 {
			t.Fatalf("after wrap ArrowLeft: got %d, want 2", tabs.Active().Peek())
		}
		// Home / End.
		tabs.HandleKeyDown("Home")
		if tabs.Active().Peek() != 0 {
			t.Fatalf("after Home: got %d, want 0", tabs.Active().Peek())
		}
		tabs.HandleKeyDown("End")
		if tabs.Active().Peek() != 2 {
			t.Fatalf("after End: got %d, want 2", tabs.Active().Peek())
		}

		// Clicking disabled tab does nothing.
		tabEls[1].fire("click", view.EventData{})
		if tabs.Active().Peek() != 2 {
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

		listEl := mountElem(t, ctx, h.Div(tabs.ListAttrs()...))
		if v, _ := listEl.attr("aria-orientation"); v != "vertical" {
			t.Fatalf("aria-orientation: got %q, want vertical", v)
		}

		// Horizontal keys are ignored in vertical tabs.
		if tabs.HandleKeyDown("ArrowRight") || tabs.HandleKeyDown("ArrowLeft") {
			t.Fatal("vertical tabs must ignore ArrowRight/ArrowLeft")
		}

		// ArrowUp at 0 with Loop=false stays at 0.
		tabs.HandleKeyDown("ArrowUp")
		if tabs.Focused().Peek() != 0 || tabs.Active().Peek() != 0 {
			t.Fatalf("ArrowUp at 0: active=%d focused=%d", tabs.Active().Peek(), tabs.Focused().Peek())
		}

		// ArrowDown moves focus ONLY in manual activation mode.
		tabs.HandleKeyDown("ArrowDown")
		if tabs.Focused().Peek() != 1 || tabs.Active().Peek() != 0 {
			t.Fatalf("manual ArrowDown: active=%d focused=%d, want 0/1", tabs.Active().Peek(), tabs.Focused().Peek())
		}
		tabs.HandleKeyDown("End")
		if tabs.Focused().Peek() != 2 || tabs.Active().Peek() != 0 {
			t.Fatalf("manual End: active=%d focused=%d, want 0/2", tabs.Active().Peek(), tabs.Focused().Peek())
		}
		// ArrowDown at end with Loop=false stays at 2.
		tabs.HandleKeyDown("ArrowDown")
		if tabs.Focused().Peek() != 2 {
			t.Fatalf("ArrowDown at end with Loop=false: got %d, want 2", tabs.Focused().Peek())
		}
		if len(changes) != 0 {
			t.Fatalf("expected no OnChange before activation, got %v", changes)
		}

		// Space activates focused tab 2.
		tabs.HandleKeyDown(" ")
		if tabs.Active().Peek() != 2 || !slices.Equal(changes, []int{2}) {
			t.Fatalf("after Space: active=%d changes=%v, want 2/[2]", tabs.Active().Peek(), changes)
		}

		// Home moves focus to 0, Enter activates 0.
		tabs.HandleKeyDown("Home")
		if tabs.Focused().Peek() != 0 || tabs.Active().Peek() != 2 {
			t.Fatalf("manual Home: active=%d focused=%d, want 2/0", tabs.Active().Peek(), tabs.Focused().Peek())
		}
		tabs.HandleKeyDown("Enter")
		if tabs.Active().Peek() != 0 || !slices.Equal(changes, []int{2, 0}) {
			t.Fatalf("after Enter: active=%d changes=%v, want 0/[2 0]", tabs.Active().Peek(), changes)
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

	triggerEl := mountElem(t, ctx, h.Button(tp.TriggerAttrs()...))
	tipEl := mountElem(t, ctx, h.Div(tp.TooltipAttrs()...))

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
	if !tp.Open().Peek() {
		t.Fatal("expected tooltip open on mouseenter")
	}
	if v, _ := triggerEl.attr("aria-describedby"); v != tp.ID() {
		t.Fatalf("aria-describedby when open: got %q, want %q", v, tp.ID())
	}
	if v, _ := tipEl.attr("aria-hidden"); v != "false" {
		t.Fatalf("aria-hidden when open: got %q, want false", v)
	}

	triggerEl.fire("mouseleave", view.EventData{})
	if tp.Open().Peek() {
		t.Fatal("expected tooltip closed on mouseleave")
	}
	if _, ok := triggerEl.attr("aria-describedby"); ok {
		t.Fatal("expected aria-describedby removed after mouseleave")
	}

	// Focus show + Escape dismiss.
	triggerEl.fire("focus", view.EventData{})
	if !tp.Open().Peek() {
		t.Fatal("expected tooltip open on focus")
	}
	if prevented := triggerEl.fire("keydown", view.EventData{Key: "Escape"}); !prevented {
		t.Fatal("expected Escape on open tooltip to preventDefault")
	}
	if tp.Open().Peek() {
		t.Fatal("expected tooltip dismissed on Escape")
	}

	// Focus + Blur dismiss.
	triggerEl.fire("focus", view.EventData{})
	triggerEl.fire("blur", view.EventData{})
	if tp.Open().Peek() {
		t.Fatal("expected tooltip closed on blur")
	}

	wantChanges := []bool{true, false, true, false, true, false}
	if !slices.Equal(changes, wantChanges) {
		t.Fatalf("OnOpenChange sequence: got %v, want %v", changes, wantChanges)
	}
}
