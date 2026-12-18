package a11y

import (
	"context"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MenuItem describes an item within a headless WAI-ARIA APG Menu.
type MenuItem struct {
	ID       string
	Label    string
	Disabled bool
	OnSelect func()
}

// MenuOptions configures a headless WAI-ARIA APG Menu controller.
type MenuOptions struct {
	Items        []MenuItem
	Loop         *bool // default true
	OnSelect     func(idx int, item MenuItem)
	OnOpenChange func(open bool)
}

// Menu manages headless WAI-ARIA APG menu button and menu state, roving
// tabindex, keyboard navigation, and single-character typeahead.
type Menu struct {
	triggerID    string
	menuID       string
	items        []MenuItem
	loop         bool
	open         *rx.Signal[bool]
	activeIndex  *rx.Signal[int]
	onSelect     func(idx int, item MenuItem)
	onOpenChange func(open bool)
}

// NewMenu creates a new headless Menu controller with deterministic IDs
// derived from ctx via UseID.
func NewMenu(ctx context.Context, opts MenuOptions) *Menu {
	base := UseID(ctx, "menu")
	items := make([]MenuItem, len(opts.Items))
	copy(items, opts.Items)
	return &Menu{
		triggerID:    base + "-trigger",
		menuID:       base,
		items:        items,
		loop:         boolOrDefault(opts.Loop, true),
		open:         rx.New(false),
		activeIndex:  rx.New(-1),
		onSelect:     opts.OnSelect,
		onOpenChange: opts.OnOpenChange,
	}
}

// Open returns the reactive open-state signal.
func (m *Menu) Open() *rx.Signal[bool] { return m.open }

// ActiveIndex returns the reactive active menuitem index signal (-1 when none).
func (m *Menu) ActiveIndex() *rx.Signal[int] { return m.activeIndex }

// TriggerID returns the deterministic trigger element ID.
func (m *Menu) TriggerID() string { return m.triggerID }

// ID returns the deterministic menu element ID.
func (m *Menu) ID() string { return m.menuID }

// ItemID returns the deterministic element ID for menuitem idx.
func (m *Menu) ItemID(idx int) string {
	if idx >= 0 && idx < len(m.items) && m.items[idx].ID != "" {
		return m.items[idx].ID
	}
	return m.menuID + "-item-" + strconv.Itoa(idx)
}

// Show opens the menu and focuses the first enabled item.
func (m *Menu) Show() {
	m.openAt(m.firstEnabled())
}

func (m *Menu) openAt(idx int) {
	if idx < 0 || idx >= len(m.items) || m.items[idx].Disabled {
		idx = m.firstEnabled()
	}
	wasOpen := m.open.Peek()
	m.activeIndex.Set(idx)
	if !wasOpen {
		m.open.Set(true)
		if m.onOpenChange != nil {
			m.onOpenChange(true)
		}
	}
}

// Close closes the menu and clears the active index.
func (m *Menu) Close() {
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

// Select activates enabled menuitem idx, closes the menu, and invokes callbacks.
func (m *Menu) Select(idx int) {
	if idx < 0 || idx >= len(m.items) || m.items[idx].Disabled {
		return
	}
	item := m.items[idx]
	m.Close()
	if item.OnSelect != nil {
		item.OnSelect()
	}
	if m.onSelect != nil {
		m.onSelect(idx, item)
	}
}

func (m *Menu) firstEnabled() int {
	for i := range m.items {
		if !m.items[i].Disabled {
			return i
		}
	}
	return -1
}

func (m *Menu) lastEnabled() int {
	for i := len(m.items) - 1; i >= 0; i-- {
		if !m.items[i].Disabled {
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
			if !m.items[from].Disabled {
				return from
			}
			return -1
		}
		if !m.items[cand].Disabled {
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
		if m.items[idx].Disabled {
			continue
		}
		label := strings.TrimSpace(m.items[idx].Label)
		if label == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(label)
		if unicode.ToLower(first) == target {
			m.activeIndex.Set(idx)
			return true
		}
	}
	return false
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
		}
		return true
	case "ArrowUp":
		if next := m.nextEnabled(m.activeIndex.Peek(), -1); next >= 0 {
			m.activeIndex.Set(next)
		}
		return true
	case "Home":
		if first := m.firstEnabled(); first >= 0 {
			m.activeIndex.Set(first)
		}
		return true
	case "End":
		if last := m.lastEnabled(); last >= 0 {
			m.activeIndex.Set(last)
		}
		return true
	case "Escape":
		m.Close()
		return true
	case "Enter", " ", "Space":
		idx := m.activeIndex.Peek()
		if idx >= 0 && idx < len(m.items) && !m.items[idx].Disabled {
			m.Select(idx)
		}
		return true
	default:
		return m.typeahead(key)
	}
}

// TriggerAttrs returns WAI-ARIA attributes and event handlers for the menu trigger.
func (m *Menu) TriggerAttrs() []h.Item {
	return []h.Item{
		h.ID(m.triggerID),
		h.Aria("haspopup", "menu"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(m.open.Get(t))
		}),
		h.Aria("controls", m.menuID),
		h.On("click", func(_ h.Event) {
			m.Toggle()
		}),
		h.OnKeyDown(func(e h.Event) {
			if m.HandleTriggerKey(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// MenuAttrs returns WAI-ARIA attributes and keydown handler for the menu container.
func (m *Menu) MenuAttrs() []h.Item {
	return []h.Item{
		h.ID(m.menuID),
		h.Role("menu"),
		h.Aria("labelledby", m.triggerID),
		h.OnKeyDown(func(e h.Event) {
			if m.HandleMenuKey(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// ItemAttrs returns WAI-ARIA attributes, roving tabindex, and pointer handlers
// for menuitem idx.
func (m *Menu) ItemAttrs(idx int) []h.Item {
	if idx < 0 || idx >= len(m.items) {
		return nil
	}
	disabled := m.items[idx].Disabled
	return []h.Item{
		h.ID(m.ItemID(idx)),
		h.Role("menuitem"),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if !disabled && m.activeIndex.Get(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.Aria("disabled", boolStr(disabled)),
		h.BindAttr("data-active", func(t *rx.Track) string {
			return boolStr(!disabled && m.activeIndex.Get(t) == idx)
		}),
		h.On("click", func(_ h.Event) {
			if !disabled {
				m.Select(idx)
			}
		}),
		h.On("mouseenter", func(_ h.Event) {
			if !disabled {
				m.activeIndex.Set(idx)
			}
		}),
	}
}
