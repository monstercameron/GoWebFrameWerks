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
	// LabelFn, when non-nil, supplies the menubar's accessible name reactively
	// and takes precedence over Label, so a locale switch updates aria-label in
	// place. A nil LabelFn falls back to Label.
	LabelFn func(*rx.Track) string
	Loop    *bool // default true
	// ID overrides the generated menubar container id. Set it when the
	// application gives the container a stable id, so the two do not conflict;
	// ID() and the emitted id attribute use it. Empty means generated.
	ID string
	// Disabled marks static disabled triggers by menu index, like
	// ToolbarOptions.Disabled. A nil menu is never focusable either way.
	Disabled []bool
	// DisabledFn dynamically evaluates whether trigger idx is disabled, like
	// ToolbarOptions.DisabledFn. Disabled triggers are skipped by arrow, Home
	// and End navigation, cannot open their menu, and never hold the tab stop.
	DisabledFn func(idx int, t *rx.Track) bool
}

// Menubar coordinates multiple Menu controllers in a horizontal WAI-ARIA APG
// menubar with roving tabindex, sibling-menu exclusion, and keyboard navigation.
type Menubar struct {
	id          string
	menus       []*Menu
	label       string
	labelFn     func(*rx.Track) string
	loop        bool
	disabled    []bool
	disabledFn  func(idx int, t *rx.Track) bool
	activeMenu  *rx.Signal[int]
	triggerRefs []*h.ElRef
}

// NewMenubar creates a new headless Menubar controller with deterministic IDs
// derived from ctx via UseID.
func NewMenubar(ctx context.Context, opts MenubarOptions) *Menubar {
	id := UseID(ctx, "menubar")
	if opts.ID != "" {
		id = opts.ID
	}
	menus := make([]*Menu, len(opts.Menus))
	copy(menus, opts.Menus)

	refs := make([]*h.ElRef, len(menus))
	for i := range refs {
		refs[i] = &h.ElRef{}
	}
	var disabled []bool
	if len(opts.Disabled) > 0 {
		disabled = make([]bool, len(opts.Disabled))
		copy(disabled, opts.Disabled)
	}

	mb := &Menubar{
		id:          id,
		menus:       menus,
		label:       opts.Label,
		labelFn:     opts.LabelFn,
		loop:        boolOrDefault(opts.Loop, true),
		disabled:    disabled,
		disabledFn:  opts.DisabledFn,
		triggerRefs: refs,
	}
	mb.activeMenu = rx.New(mb.firstValid())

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
				disabled := mb.isDisabled(idx, t)
				if isOpen && disabled {
					// A disabled trigger cannot own an open menu.
					menu.Close()
					prev = false
					return
				}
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

// ID returns the menubar container ID: MenubarOptions.ID when set, otherwise
// the deterministic generated one.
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
	if mb.isDisabled(idx, rx.Untracked()) {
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

// isDisabled reports whether trigger idx cannot take focus: out of range, a
// nil menu, or marked disabled statically or through DisabledFn.
func (mb *Menubar) isDisabled(idx int, t *rx.Track) bool {
	if idx < 0 || idx >= len(mb.menus) || mb.menus[idx] == nil {
		return true
	}
	if idx < len(mb.disabled) && mb.disabled[idx] {
		return true
	}
	if mb.disabledFn != nil {
		if t == nil {
			t = rx.Untracked()
		}
		return mb.disabledFn(idx, t)
	}
	return false
}

func (mb *Menubar) firstValid() int {
	for i := range mb.menus {
		if !mb.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (mb *Menubar) lastValid() int {
	for i := len(mb.menus) - 1; i >= 0; i-- {
		if !mb.isDisabled(i, rx.Untracked()) {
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
			if !mb.isDisabled(from, rx.Untracked()) {
				return from
			}
			return -1
		}
		if !mb.isDisabled(cand, rx.Untracked()) {
			return cand
		}
	}
	return -1
}

// nearestEnabled returns the enabled trigger closest to from, preferring the
// later one on a tie, or -1 when every trigger is disabled.
func (mb *Menubar) nearestEnabled(from int, t *rx.Track) int {
	n := len(mb.menus)
	if from < 0 || from >= n {
		for i := 0; i < n; i++ {
			if !mb.isDisabled(i, t) {
				return i
			}
		}
		return -1
	}
	for d := 0; d < n; d++ {
		if i := from + d; i < n && !mb.isDisabled(i, t) {
			return i
		}
		if i := from - d; i >= 0 && !mb.isDisabled(i, t) {
			return i
		}
	}
	return -1
}

// tabbableIndex returns the one trigger that holds tabindex 0: the active
// trigger while it is enabled, otherwise the nearest enabled one.
func (mb *Menubar) tabbableIndex(t *rx.Track) int {
	cur := mb.activeMenu.Get(t)
	if !mb.isDisabled(cur, t) {
		return cur
	}
	return mb.nearestEnabled(cur, t)
}

func (mb *Menubar) focusTrigger(idx int) {
	if mb.isDisabled(idx, rx.Untracked()) {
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
	if mb.isDisabled(cur, rx.Untracked()) {
		cur = mb.nearestEnabled(cur, rx.Untracked())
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
	if mb.labelFn != nil {
		items = append(items, h.BindAttr("aria-label", mb.labelFn))
	} else if mb.label != "" {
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
	return h.Group(mb.barItems()...)
}

// TriggerWrap returns a composable h.Item to attach to menu idx's trigger
// button alongside Menu.Trigger(). It binds the trigger's ElRef, manages
// roving tabindex, tracks focus, and closes sibling menus on interaction.
func (mb *Menubar) TriggerWrap(idx int) h.Item {
	if idx < 0 || idx >= len(mb.menus) || mb.menus[idx] == nil {
		return nil
	}
	items := []h.Item{
		h.Role("menuitem"),
		h.Ref(mb.triggerRefs[idx]),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if !mb.isDisabled(idx, t) && mb.tabbableIndex(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.OnFocus(func(_ h.Event) {
			if !mb.isDisabled(idx, rx.Untracked()) {
				mb.activeMenu.Set(idx)
			}
		}),
		h.On("click", func(_ h.Event) {
			if mb.isDisabled(idx, rx.Untracked()) {
				return
			}
			mb.activeMenu.Set(idx)
			mb.closeOthers(idx)
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) || mb.isDisabled(idx, rx.Untracked()) {
				return
			}
			switch e.Key() {
			case "ArrowDown", "ArrowUp", "Enter", " ", "Space":
				mb.activeMenu.Set(idx)
				mb.closeOthers(idx)
			}
		}),
	}
	if mb.disabledFn != nil || (idx < len(mb.disabled) && mb.disabled[idx]) {
		items = append(items, h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(mb.isDisabled(idx, t))
		}))
	}
	return h.Group(items...)
}
