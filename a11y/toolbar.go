package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ToolbarOptions configures a headless WAI-ARIA APG Toolbar controller.
type ToolbarOptions struct {
	Count       int
	Label       string
	Orientation Orientation
	Loop        *bool // default true
	// Disabled marks static disabled states by item index.
	Disabled []bool
	// DisabledFn dynamically evaluates whether item idx is disabled.
	DisabledFn func(idx int, t *rx.Track) bool
	// ID overrides the generated toolbar container id. Set it when the
	// application gives the container a stable id, so the two do not conflict;
	// ID() and the emitted id attribute use it. Empty means generated.
	ID string
}

// Toolbar manages headless WAI-ARIA APG toolbar roving tabindex and real DOM
// keyboard focus movement across toolbar controls.
type Toolbar struct {
	id           string
	count        int
	label        string
	orientation  Orientation
	loop         bool
	disabled     []bool
	disabledFn   func(idx int, t *rx.Track) bool
	focusedIndex *rx.Signal[int]
	itemRefs     []*h.ElRef
}

// NewToolbar creates a new headless Toolbar controller with deterministic IDs
// derived from ctx via UseID.
func NewToolbar(ctx context.Context, opts ToolbarOptions) *Toolbar {
	id := UseID(ctx, "toolbar")
	if opts.ID != "" {
		id = opts.ID
	}
	count := opts.Count
	if count < 0 {
		count = 0
	}

	refs := make([]*h.ElRef, count)
	for i := range refs {
		refs[i] = &h.ElRef{}
	}

	var disabled []bool
	if len(opts.Disabled) > 0 {
		disabled = make([]bool, len(opts.Disabled))
		copy(disabled, opts.Disabled)
	}

	tb := &Toolbar{
		id:          id,
		count:       count,
		label:       opts.Label,
		orientation: opts.Orientation,
		loop:        boolOrDefault(opts.Loop, true),
		disabled:    disabled,
		disabledFn:  opts.DisabledFn,
		itemRefs:    refs,
	}
	tb.focusedIndex = rx.New(tb.firstEnabled())
	return tb
}

// ID returns the toolbar container ID: ToolbarOptions.ID when set, otherwise
// the deterministic generated one.
func (tb *Toolbar) ID() string { return tb.id }

// FocusedIndexSignal returns the reactive focused toolbar item index signal.
func (tb *Toolbar) FocusedIndexSignal() *rx.Signal[int] { return tb.focusedIndex }

// FocusedIndex returns the current focused index and subscribes the track to its changes. FocusedIndexSignal returns the writable signal.
func (tb *Toolbar) FocusedIndex(t *rx.Track) int {
	return tb.FocusedIndexSignal().Get(t)
}

func (tb *Toolbar) isDisabled(idx int, t *rx.Track) bool {
	if idx < 0 || idx >= tb.count {
		return true
	}
	if idx < len(tb.disabled) && tb.disabled[idx] {
		return true
	}
	if tb.disabledFn != nil {
		if t == nil {
			t = rx.Untracked()
		}
		return tb.disabledFn(idx, t)
	}
	return false
}

func (tb *Toolbar) firstEnabled() int {
	for i := 0; i < tb.count; i++ {
		if !tb.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (tb *Toolbar) lastEnabled() int {
	for i := tb.count - 1; i >= 0; i-- {
		if !tb.isDisabled(i, rx.Untracked()) {
			return i
		}
	}
	return -1
}

func (tb *Toolbar) nextEnabled(from, step int) int {
	n := tb.count
	if n == 0 {
		return -1
	}
	if from < 0 || from >= n {
		if step > 0 {
			return tb.firstEnabled()
		}
		return tb.lastEnabled()
	}
	for i := 1; i <= n; i++ {
		cand := from + step*i
		if tb.loop {
			cand = ((cand % n) + n) % n
		} else if cand < 0 || cand >= n {
			if !tb.isDisabled(from, rx.Untracked()) {
				return from
			}
			return -1
		}
		if !tb.isDisabled(cand, rx.Untracked()) {
			return cand
		}
	}
	return -1
}

func (tb *Toolbar) tabbableIndex(t *rx.Track) int {
	cur := tb.focusedIndex.Get(t)
	if cur >= 0 && cur < tb.count && !tb.isDisabled(cur, t) {
		return cur
	}
	for i := 0; i < tb.count; i++ {
		if !tb.isDisabled(i, t) {
			return i
		}
	}
	return -1
}

// Focus updates FocusedIndex and moves DOM focus to enabled item idx.
func (tb *Toolbar) Focus(idx int) {
	if idx < 0 || idx >= tb.count || tb.isDisabled(idx, rx.Untracked()) {
		return
	}
	tb.focusedIndex.Set(idx)
	tb.itemRefs[idx].Focus()
}

// HandleKeyDown processes a keyboard key name on a toolbar item and reports
// whether the key was handled.
func (tb *Toolbar) HandleKeyDown(key string) bool {
	if tb.count == 0 {
		return false
	}

	nextKey, prevKey := "ArrowRight", "ArrowLeft"
	if tb.orientation == OrientationVertical {
		nextKey, prevKey = "ArrowDown", "ArrowUp"
	}

	switch key {
	case nextKey:
		tb.Focus(tb.nextEnabled(tb.focusedIndex.Peek(), 1))
		return true

	case prevKey:
		tb.Focus(tb.nextEnabled(tb.focusedIndex.Peek(), -1))
		return true

	case "Home":
		tb.Focus(tb.firstEnabled())
		return true

	case "End":
		tb.Focus(tb.lastEnabled())
		return true

	default:
		return false
	}
}

// toolbarItems builds the attributes and handlers that Toolbar groups into one
// item.
func (tb *Toolbar) toolbarItems() []h.Item {
	items := make([]h.Item, 0, 4)
	items = append(items,
		h.ID(tb.id),
		h.Role("toolbar"),
		h.Aria("orientation", tb.orientation.String()),
	)
	if tb.label != "" {
		items = append(items, h.Aria("label", tb.label))
	}
	return items
}

// Toolbar returns a single composable h.Item for the toolbar container.
func (tb *Toolbar) Toolbar() h.Item {
	return h.Group(tb.toolbarItems()...)
}

// itemItems builds the attributes and handlers that Item groups into one
// item.
func (tb *Toolbar) itemItems(idx int) []h.Item {
	if idx < 0 || idx >= tb.count {
		return nil
	}
	items := []h.Item{
		h.Ref(tb.itemRefs[idx]),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if !tb.isDisabled(idx, t) && tb.tabbableIndex(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.OnFocus(func(_ h.Event) {
			if !tb.isDisabled(idx, rx.Untracked()) {
				tb.focusedIndex.Set(idx)
			}
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			if tb.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
	if tb.disabledFn != nil || (idx < len(tb.disabled) && tb.disabled[idx]) {
		items = append(items, h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(tb.isDisabled(idx, t))
		}))
	}
	return items
}

// Item returns a single composable h.Item containing ItemAttrs(idx).
func (tb *Toolbar) Item(idx int) h.Item {
	return h.Group(tb.itemItems(idx)...)
}
