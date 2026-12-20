package a11y

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MenuItem describes an item within a headless WAI-ARIA APG Menu.
type MenuItem struct {
	ID    string
	Label string
	// LabelFn supplies a current localized label when non-nil. Label remains
	// the fallback for callers that use static text.
	LabelFn    func(*rx.Track) string
	Disabled   bool
	DisabledFn func(*rx.Track) bool
	// CheckedFn, when non-nil, renders the item with role="menuitemcheckbox"
	// (or "menuitemradio" when Radio is set) and a reactive aria-checked
	// attribute.
	CheckedFn func(*rx.Track) bool
	// Radio marks a CheckedFn item as one choice in a mutually exclusive
	// group: the role becomes "menuitemradio" and aria-checked is kept. Radio
	// has no effect without CheckedFn. Selecting a radio item does not uncheck
	// its siblings; the application state drives every CheckedFn, so the
	// previous choice unchecks when that state changes. Keyboard navigation
	// and activation are the same as for checkbox items.
	Radio    bool
	OnSelect func()
}

// MenuOptions configures a headless WAI-ARIA APG Menu controller.
type MenuOptions struct {
	Items []MenuItem
	// TriggerID overrides the generated trigger element id. Set it when the
	// application already gives the trigger an id, so the two do not conflict;
	// the menu's aria-labelledby follows the value. Empty means generated.
	TriggerID    string
	Loop         *bool // default true
	PanelAttrs   []h.Item
	OnSelect     func(idx int, item MenuItem)
	OnOpenChange func(open bool)
}

// Menu manages headless WAI-ARIA APG menu button and menu state, roving
// tabindex, keyboard navigation, single-character typeahead, and outside-click
// / focus-leaving dismissal.
type Menu struct {
	ctx               context.Context
	triggerID         string
	menuID            string
	items             []MenuItem
	panelAttrs        []h.Item
	loop              bool
	open              *rx.Signal[bool]
	activeIndex       *rx.Signal[int]
	triggerRef        *h.ElRef
	itemRefs          []*h.ElRef
	onSelect          func(idx int, item MenuItem)
	onOpenChange      func(open bool)
	insidePointerDown atomic.Bool
	insideMouseDown   atomic.Bool
	insideFocusIn     atomic.Bool
}

// NewMenu creates a new headless Menu controller with deterministic IDs
// derived from ctx via UseID.
func NewMenu(ctx context.Context, opts MenuOptions) *Menu {
	base := UseID(ctx, "menu")
	items := make([]MenuItem, len(opts.Items))
	copy(items, opts.Items)
	var panelAttrs []h.Item
	if len(opts.PanelAttrs) > 0 {
		panelAttrs = make([]h.Item, len(opts.PanelAttrs))
		copy(panelAttrs, opts.PanelAttrs)
	}
	itemRefs := make([]*h.ElRef, len(items))
	for i := range itemRefs {
		itemRefs[i] = &h.ElRef{}
	}
	triggerID := opts.TriggerID
	if triggerID == "" {
		triggerID = base + "-trigger"
	}
	return &Menu{
		ctx:          ctx,
		triggerID:    triggerID,
		menuID:       base,
		items:        items,
		panelAttrs:   panelAttrs,
		loop:         boolOrDefault(opts.Loop, true),
		open:         rx.New(false),
		activeIndex:  rx.New(-1),
		triggerRef:   &h.ElRef{},
		itemRefs:     itemRefs,
		onSelect:     opts.OnSelect,
		onOpenChange: opts.OnOpenChange,
	}
}

// OpenSignal returns the reactive open-state signal.
func (m *Menu) OpenSignal() *rx.Signal[bool] { return m.open }

// ActiveIndexSignal returns the reactive active menuitem index signal (-1 when none).
func (m *Menu) ActiveIndexSignal() *rx.Signal[int] { return m.activeIndex }

// ActiveIndex returns the current active index and subscribes the track to its changes. ActiveIndexSignal returns the writable signal.
func (m *Menu) ActiveIndex(t *rx.Track) int {
	return m.ActiveIndexSignal().Get(t)
}

// TriggerID returns the deterministic trigger element ID.
func (m *Menu) TriggerID() string { return m.triggerID }

// ID returns the deterministic menu element ID.
func (m *Menu) ID() string { return m.menuID }

// Items returns a copy of the configured menu items.
func (m *Menu) Items() []MenuItem {
	out := make([]MenuItem, len(m.items))
	copy(out, m.items)
	return out
}

// ItemID returns the deterministic element ID for menuitem idx.
func (m *Menu) ItemID(idx int) string {
	if idx >= 0 && idx < len(m.items) && m.items[idx].ID != "" {
		return m.items[idx].ID
	}
	return m.menuID + "-item-" + strconv.Itoa(idx)
}

func (m *Menu) isDisabled(idx int, t *rx.Track) bool {
	if idx < 0 || idx >= len(m.items) {
		return true
	}
	item := m.items[idx]
	return item.Disabled || (item.DisabledFn != nil && item.DisabledFn(t))
}

// tabStopIndex returns the item holding the roving tab stop. That is the active
// item while it is enabled. When the active item becomes disabled, the first
// enabled item takes the stop so the open menu stays reachable. A closed menu
// (no active item) has no tab stop.
func (m *Menu) tabStopIndex(t *rx.Track) int {
	active := m.activeIndex.Get(t)
	if active < 0 {
		return -1
	}
	if !m.isDisabled(active, t) {
		return active
	}
	for i := range m.items {
		if !m.isDisabled(i, t) {
			return i
		}
	}
	return -1
}

func (m *Menu) focusTrigger() {
	if m.triggerRef != nil && m.triggerRef.IsConnected() {
		m.triggerRef.Focus()
	}
}

func (m *Menu) focusItem(idx int) {
	if idx >= 0 && idx < len(m.itemRefs) && m.itemRefs[idx] != nil && m.itemRefs[idx].IsConnected() {
		m.itemRefs[idx].Focus()
	}
}

// Show opens the menu and focuses the first enabled item.
func (m *Menu) Show() {
	m.openAt(m.firstEnabled())
}

func (m *Menu) resetDismissGuards() {
	m.insidePointerDown.Store(false)
	m.insideMouseDown.Store(false)
	m.insideFocusIn.Store(false)
}

func (m *Menu) openAt(idx int) {
	if idx < 0 || idx >= len(m.items) || m.isDisabled(idx, rx.Untracked()) {
		idx = m.firstEnabled()
	}
	m.resetDismissGuards()
	wasOpen := m.open.Peek()
	m.activeIndex.Set(idx)
	if !wasOpen {
		m.open.Set(true)
		if m.onOpenChange != nil {
			m.onOpenChange(true)
		}
	}
	rx.AfterCommit(m.ctx, func() {
		if m.open.Peek() && m.activeIndex.Peek() == idx {
			m.focusItem(idx)
		}
	})
}

// Close closes the menu and clears the active index.
func (m *Menu) Close() {
	m.resetDismissGuards()
	if !m.open.Peek() {
		return
	}
	m.open.Set(false)
	m.activeIndex.Set(-1)
	if m.onOpenChange != nil {
		m.onOpenChange(false)
	}
}

// Toggle opens or closes the menu.
func (m *Menu) Toggle() {
	if m.open.Peek() {
		m.Close()
		return
	}
	m.Show()
}

// Select activates enabled menuitem idx, closes the menu, restores trigger
// focus, and invokes callbacks (allowing callbacks to override focus).
func (m *Menu) Select(idx int) {
	if idx < 0 || idx >= len(m.items) || m.isDisabled(idx, rx.Untracked()) {
		return
	}
	item := m.items[idx]
	m.Close()
	m.focusTrigger()
	if item.OnSelect != nil {
		item.OnSelect()
	}
	if m.onSelect != nil {
		m.onSelect(idx, item)
	}
}

func (m *Menu) firstEnabled() int {
	for i := range m.items {
		if !m.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (m *Menu) lastEnabled() int {
	for i := len(m.items) - 1; i >= 0; i-- {
		if !m.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (m *Menu) nextEnabled(from, step int) int {
	n := len(m.items)
	if n == 0 {
		return -1
	}
	if from < 0 || from >= n {
		if step > 0 {
			return m.firstEnabled()
		}
		return m.lastEnabled()
	}
	for i := 1; i <= n; i++ {
		cand := from + step*i
		if m.loop {
			cand = ((cand % n) + n) % n
		} else if cand < 0 || cand >= n {
			if !m.isDisabled(from, rx.Untracked()) {
				return from
			}
			return -1
		}
		if !m.isDisabled(cand, rx.Untracked()) {
			return cand
		}
	}
	return -1
}

func (m *Menu) typeahead(key string) bool {
	r, size := utf8.DecodeRuneInString(key)
	if size == 0 || size != len(key) || r == utf8.RuneError || !unicode.IsPrint(r) || unicode.IsSpace(r) {
		return false
	}
	n := len(m.items)
	if n == 0 {
		return false
	}
	target := unicode.ToLower(r)
	start := 0
	if cur := m.activeIndex.Peek(); cur >= 0 && cur < n {
		start = (cur + 1) % n
	}
	for i := 0; i < n; i++ {
		idx := (start + i) % n
		if m.isDisabled(idx, rx.Untracked()) {
			continue
		}
		label := strings.TrimSpace(m.itemLabel(m.items[idx], rx.Untracked()))
		if label == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(label)
		if unicode.ToLower(first) == target {
			m.activeIndex.Set(idx)
			m.focusItem(idx)
			return true
		}
	}
	return false
}

func (m *Menu) itemLabel(item MenuItem, t *rx.Track) string {
	if item.LabelFn != nil {
		return item.LabelFn(t)
	}
	return item.Label
}

// HandleTriggerKey handles keyboard input on the menu trigger button.
func (m *Menu) HandleTriggerKey(key string) bool {
	switch key {
	case "ArrowDown":
		m.openAt(m.firstEnabled())
		return true
	case "ArrowUp":
		m.openAt(m.lastEnabled())
		return true
	case "Enter", " ", "Space":
		m.Toggle()
		return true
	case "Escape":
		if m.open.Peek() {
			m.Close()
			m.focusTrigger()
			return true
		}
		return false
	case "Tab":
		if m.open.Peek() {
			m.Close()
		}
		return false
	default:
		return false
	}
}

// HandleMenuKey handles keyboard input while focus is inside the open menu.
func (m *Menu) HandleMenuKey(key string) bool {
	if !m.open.Peek() {
		return false
	}
	switch key {
	case "ArrowDown":
		if next := m.nextEnabled(m.activeIndex.Peek(), 1); next >= 0 {
			m.activeIndex.Set(next)
			m.focusItem(next)
		}
		return true
	case "ArrowUp":
		if next := m.nextEnabled(m.activeIndex.Peek(), -1); next >= 0 {
			m.activeIndex.Set(next)
			m.focusItem(next)
		}
		return true
	case "Home":
		if first := m.firstEnabled(); first >= 0 {
			m.activeIndex.Set(first)
			m.focusItem(first)
		}
		return true
	case "End":
		if last := m.lastEnabled(); last >= 0 {
			m.activeIndex.Set(last)
			m.focusItem(last)
		}
		return true
	case "Escape":
		m.Close()
		m.focusTrigger()
		return true
	case "Tab":
		m.Close()
		return false
	case "Enter", " ", "Space":
		idx := m.activeIndex.Peek()
		if idx >= 0 && idx < len(m.items) && !m.isDisabled(idx, rx.Untracked()) {
			m.Select(idx)
		}
		return true
	default:
		return m.typeahead(key)
	}
}

// triggerItems builds the attributes and handlers that Trigger groups into one
// item.
func (m *Menu) triggerItems() []h.Item {
	return []h.Item{
		h.ID(m.triggerID),
		h.Ref(m.triggerRef),
		h.Aria("haspopup", "menu"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(m.open.Get(t))
		}),
		h.Aria("controls", m.menuID),
		h.On("pointerdown", func(e h.Event) {
			if e.Button() == 0 && m.open.Peek() {
				m.insidePointerDown.Store(true)
			}
		}, h.Capture()),
		h.On("mousedown", func(e h.Event) {
			if e.Button() == 0 && m.open.Peek() {
				m.insideMouseDown.Store(true)
			}
		}, h.Capture()),
		h.On("focusin", func(_ h.Event) {
			if m.open.Peek() {
				m.insideFocusIn.Store(true)
			}
		}, h.Capture()),
		h.On("click", func(_ h.Event) {
			m.Toggle()
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			if m.HandleTriggerKey(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// Trigger returns the trigger attributes grouped into a single composable h.Item.
// It sets the generated trigger id. An application h.ID on the same element
// replaces it in the DOM (the later id wins), which leaves aria-labelledby
// pointing at a missing element. Set MenuOptions.TriggerID to the application
// id instead; development builds (-tags fwdev) report the conflict.
func (m *Menu) Trigger() h.Item {
	return h.Items(m.triggerItems()...)
}

// menuItems builds the attributes and handlers that Menu groups into one
// item.
func (m *Menu) menuItems() []h.Item {
	return []h.Item{
		h.ID(m.menuID),
		h.Role("menu"),
		h.Aria("labelledby", m.triggerID),
		h.On("pointerdown", func(e h.Event) {
			if e.Button() == 0 && m.open.Peek() {
				m.insidePointerDown.Store(true)
			}
		}, h.Capture()),
		h.On("mousedown", func(e h.Event) {
			if e.Button() == 0 && m.open.Peek() {
				m.insideMouseDown.Store(true)
			}
		}, h.Capture()),
		h.On("focusin", func(_ h.Event) {
			if m.open.Peek() {
				m.insideFocusIn.Store(true)
			}
		}, h.Capture()),
		h.On("pointerdown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.On("mousedown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			if m.HandleMenuKey(e.Key()) {
				e.PreventDefault()
			}
		}),
		h.OnDocument("pointerdown", func(e h.Event) {
			if e.Button() != 0 {
				return
			}
			if m.insidePointerDown.Swap(false) {
				return
			}
			if m.open.Peek() {
				m.Close()
			}
		}),
		h.OnDocument("mousedown", func(e h.Event) {
			if e.Button() != 0 {
				return
			}
			if m.insideMouseDown.Swap(false) {
				return
			}
			if m.open.Peek() {
				m.Close()
			}
		}),
		h.OnDocument("focusin", func(_ h.Event) {
			if m.insideFocusIn.Swap(false) {
				return
			}
			if m.open.Peek() {
				m.Close()
			}
		}),
		h.OnWindow("blur", func(_ h.Event) {
			if m.open.Peek() {
				m.Close()
			}
		}),
	}
}

// Menu returns MenuAttrs grouped into a single composable h.Item.
func (m *Menu) Menu() h.Item {
	return h.Items(m.menuItems()...)
}

// itemItems builds the attributes and handlers that Item groups into one
// item.
func (m *Menu) itemItems(idx int) []h.Item {
	if idx < 0 || idx >= len(m.items) {
		return nil
	}
	item := m.items[idx]
	role := "menuitem"
	if item.CheckedFn != nil {
		role = "menuitemcheckbox"
		if item.Radio {
			role = "menuitemradio"
		}
	}
	attrs := []h.Item{
		h.ID(m.ItemID(idx)),
		h.Role(role),
		h.Ref(m.itemRefs[idx]),
		h.OnMount(func(_ context.Context, el *h.ElRef) {
			if m.open.Peek() && m.activeIndex.Peek() == idx {
				el.Focus()
			}
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if m.tabStopIndex(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(m.isDisabled(idx, t))
		}),
		h.BindAttr("data-active", func(t *rx.Track) string {
			return boolStr(!m.isDisabled(idx, t) && m.activeIndex.Get(t) == idx)
		}),
		h.On("click", func(_ h.Event) {
			if !m.isDisabled(idx, rx.Untracked()) {
				m.Select(idx)
			}
		}),
		h.On("mouseenter", func(_ h.Event) {
			if !m.isDisabled(idx, rx.Untracked()) {
				m.activeIndex.Set(idx)
				m.focusItem(idx)
			}
		}),
	}
	if item.CheckedFn != nil {
		checkedFn := item.CheckedFn
		attrs = append(attrs, h.BindAttr("aria-checked", func(t *rx.Track) string {
			return boolStr(checkedFn(t))
		}))
	}
	return attrs
}

// Item returns ItemAttrs(idx) grouped into a single composable h.Item.
func (m *Menu) Item(idx int) h.Item {
	return h.Items(m.itemItems(idx)...)
}

// Panel renders a conditionally mounted WAI-ARIA menu popup (<ul>) whenever
// the menu is open. Each item is rendered via renderItem(idx, item) when
// non-nil, or a default <li> carrying m.Item(idx) and item.Label when nil.
// Any panelAttrs are applied directly to the outer <ul> container.
func (m *Menu) Panel(renderItem func(idx int, item MenuItem) h.Node, panelAttrs ...h.Item) h.Node {
	attrsCopy := make([]h.Item, 0, len(m.panelAttrs)+len(panelAttrs))
	attrsCopy = append(attrsCopy, m.panelAttrs...)
	attrsCopy = append(attrsCopy, panelAttrs...)
	return h.If(m.open.Get, func(_ context.Context) h.Node {
		ulItems := make([]h.Item, 0, 1+len(attrsCopy)+len(m.items))
		ulItems = append(ulItems, m.Menu())
		ulItems = append(ulItems, attrsCopy...)
		for i, item := range m.items {
			var node h.Node
			if renderItem != nil {
				node = renderItem(i, item)
			} else {
				if item.LabelFn != nil {
					node = h.Li(m.Item(i), h.Text(item.LabelFn))
				} else {
					node = h.Li(m.Item(i), h.T(item.Label))
				}
			}
			if node != nil {
				ulItems = append(ulItems, node)
			}
		}
		return h.Ul(ulItems...)
	})
}

// MenuButton renders a complete headless accessible menu button (trigger
// <button> + conditionally mounted WAI-ARIA popup menu <ul>) in a single call.
// Per-item handlers live directly on MenuItem.OnSelect. Extra triggerAttrs are
// applied to the trigger button.
func MenuButton(ctx context.Context, label string, opts MenuOptions, triggerAttrs ...h.Item) h.Node {
	m := NewMenu(ctx, opts)
	btnItems := make([]h.Item, 0, 2+len(triggerAttrs))
	btnItems = append(btnItems, m.Trigger())
	btnItems = append(btnItems, triggerAttrs...)
	btnItems = append(btnItems, h.T(label))
	return h.Div(
		h.Button(btnItems...),
		m.Panel(nil),
	)
}
