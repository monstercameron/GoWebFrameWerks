package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MenubarOptions configures a headless WAI-ARIA APG Menubar controller that
// coordinates multiple Menu widgets horizontally.
type MenubarOptions struct {
	Menus []*Menu
	Label string
	Loop  *bool // default true
}

// Menubar coordinates multiple Menu controllers in a horizontal WAI-ARIA APG
// menubar with roving tabindex, sibling-menu exclusion, and keyboard navigation.
type Menubar struct {
	id          string
	menus       []*Menu
	label       string
	loop        bool
	activeMenu  *rx.Signal[int]
	triggerRefs []*h.ElRef
}

// NewMenubar creates a new headless Menubar controller with deterministic IDs
// derived from ctx via UseID.
func NewMenubar(ctx context.Context, opts MenubarOptions) *Menubar {
	id := UseID(ctx, "menubar")
	menus := make([]*Menu, len(opts.Menus))
	copy(menus, opts.Menus)

	refs := make([]*h.ElRef, len(menus))
	initial := -1
	for i, m := range menus {
		refs[i] = &h.ElRef{}
		if initial < 0 && m != nil {
			initial = i
		}
	}

	mb := &Menubar{
		id:          id,
		menus:       menus,
		label:       opts.Label,
		loop:        boolOrDefault(opts.Loop, true),
		activeMenu:  rx.New(initial),
		triggerRefs: refs,
	}

	// Keep menus mutually exclusive even when a child Menu is opened directly
	// via Menu.Show() or Menu.Trigger().
	if _, ok := rx.OwnerFromContext(ctx); ok {
		for i, m := range mb.menus {
			if m == nil {
				continue
			}
			idx := i
			menu := m
			var prev bool
			rx.WatchSync(ctx, func(t *rx.Track) {
				isOpen := menu.IsOpen(t)
				if isOpen && !prev {
					mb.closeOthers(idx)
					mb.activeMenu.Set(idx)
				}
				prev = isOpen
			})
		}
	}

	return mb
}

// ID returns the deterministic menubar container ID.
func (mb *Menubar) ID() string { return mb.id }

// ActiveIndexSignal returns the reactive index signal for the currently active
// menubar trigger (used for roving tabindex).
func (mb *Menubar) ActiveIndexSignal() *rx.Signal[int] { return mb.activeMenu }

// ActiveIndex returns the current active menu and subscribes the track to its changes. ActiveIndexSignal returns the writable signal.
func (mb *Menubar) ActiveIndex(t *rx.Track) int {
	return mb.ActiveIndexSignal().Get(t)
}

// IsAnyOpen reports whether any menu in the menubar is currently open.
// When called inside a reactive computation with a non-nil *rx.Track, it
// subscribes to every coordinated menu's Open() signal.
func (mb *Menubar) IsAnyOpen(t *rx.Track) bool {
	if t == nil {
		t = rx.Untracked()
	}
	open := false
	for _, m := range mb.menus {
		if m != nil && m.IsOpen(t) {
			open = true
		}
	}
	return open
}

// CloseAll closes every menu coordinated by the menubar.
func (mb *Menubar) CloseAll() {
	for _, m := range mb.menus {
		if m != nil {
			m.Close()
		}
	}
}

// OpenMenu opens menu idx, closes all sibling menus, and updates ActiveMenu.
func (mb *Menubar) OpenMenu(idx int) {
	if idx < 0 || idx >= len(mb.menus) || mb.menus[idx] == nil {
		return
	}
	mb.closeOthers(idx)
	mb.activeMenu.Set(idx)
	mb.menus[idx].Show()
}

func (mb *Menubar) closeOthers(keepIdx int) {
	for i, m := range mb.menus {
		if i != keepIdx && m != nil {
			m.Close()
		}
	}
}

func (mb *Menubar) openIndex() int {
	for i, m := range mb.menus {
		if m != nil && m.OpenSignal().Peek() {
			return i
		}
	}
	return -1
}

func (mb *Menubar) firstValid() int {
	for i, m := range mb.menus {
		if m != nil {
			return i
		}
	}
	return -1
}

func (mb *Menubar) lastValid() int {
	for i := len(mb.menus) - 1; i >= 0; i-- {
		if mb.menus[i] != nil {
			return i
		}
	}
	return -1
}

func (mb *Menubar) nextValid(from, step int) int {
	n := len(mb.menus)
	if n == 0 {
		return -1
	}
	if from < 0 || from >= n {
		if step > 0 {
			return mb.firstValid()
		}
		return mb.lastValid()
	}
	for i := 1; i <= n; i++ {
		cand := from + step*i
		if mb.loop {
			cand = ((cand % n) + n) % n
		} else if cand < 0 || cand >= n {
			if mb.menus[from] != nil {
				return from
			}
			return -1
		}
		if mb.menus[cand] != nil {
			return cand
		}
	}
	return -1
}

func (mb *Menubar) focusTrigger(idx int) {
	if idx < 0 || idx >= len(mb.menus) || mb.menus[idx] == nil {
		return
	}
	mb.activeMenu.Set(idx)
	mb.triggerRefs[idx].Focus()
}

// HandleKeyDown processes a keyboard key name on the menubar and reports
// whether the key was handled.
func (mb *Menubar) HandleKeyDown(key string) bool {
	if mb.firstValid() < 0 {
		return false
	}

	openIdx := mb.openIndex()
	cur := openIdx
	if cur < 0 {
		cur = mb.activeMenu.Peek()
	}
	if cur < 0 || cur >= len(mb.menus) || mb.menus[cur] == nil {
		cur = mb.firstValid()
	}

	switch key {
	case "ArrowRight":
		next := mb.nextValid(cur, 1)
		if openIdx >= 0 {
			if next >= 0 && next != openIdx {
				mb.menus[openIdx].Close()
				mb.closeOthers(next)
				mb.activeMenu.Set(next)
				mb.menus[next].Show()
			}
			return true
		}
		mb.focusTrigger(next)
		return true

	case "ArrowLeft":
		prev := mb.nextValid(cur, -1)
		if openIdx >= 0 {
			if prev >= 0 && prev != openIdx {
				mb.menus[openIdx].Close()
				mb.closeOthers(prev)
				mb.activeMenu.Set(prev)
				mb.menus[prev].Show()
			}
			return true
		}
		mb.focusTrigger(prev)
		return true

	case "Home":
		if openIdx >= 0 {
			return false
		}
		mb.focusTrigger(mb.firstValid())
		return true

	case "End":
		if openIdx >= 0 {
			return false
		}
		mb.focusTrigger(mb.lastValid())
		return true

	case "Escape":
		if openIdx < 0 {
			return false
		}
		mb.CloseAll()
		mb.focusTrigger(cur)
		return true

	default:
		return false
	}
}

// barItems builds the attributes and handlers that Bar groups into one
// item.
func (mb *Menubar) barItems() []h.Item {
	items := make([]h.Item, 0, 4)
	items = append(items,
		h.ID(mb.id),
		h.Role("menubar"),
	)
	if mb.label != "" {
		items = append(items, h.Aria("label", mb.label))
	}
	items = append(items, h.OnKeyDown(func(e h.Event) {
		if e.DefaultPrevented() || hasKeyModifier(e) {
			return
		}
		if mb.HandleKeyDown(e.Key()) {
			e.PreventDefault()
		}
	}))
	return items
}

// Bar returns a single composable h.Item for the menubar container.
func (mb *Menubar) Bar() h.Item {
	return h.Items(mb.barItems()...)
}

// TriggerWrap returns a composable h.Item to attach to menu idx's trigger
// button alongside Menu.Trigger(). It binds the trigger's ElRef, manages
// roving tabindex, tracks focus, and closes sibling menus on interaction.
func (mb *Menubar) TriggerWrap(idx int) h.Item {
	if idx < 0 || idx >= len(mb.menus) || mb.menus[idx] == nil {
		return nil
	}
	return h.Items(
		h.Role("menuitem"),
		h.Ref(mb.triggerRefs[idx]),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if mb.activeMenu.Get(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.OnFocus(func(_ h.Event) {
			mb.activeMenu.Set(idx)
		}),
		h.On("click", func(_ h.Event) {
			mb.activeMenu.Set(idx)
			mb.closeOthers(idx)
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			switch e.Key() {
			case "ArrowDown", "ArrowUp", "Enter", " ", "Space":
				mb.activeMenu.Set(idx)
				mb.closeOthers(idx)
			}
		}),
	)
}
