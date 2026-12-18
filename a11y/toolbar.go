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
}

// Toolbar manages headless WAI-ARIA APG toolbar roving tabindex and real DOM
// keyboard focus movement across toolbar controls.
type Toolbar struct {
	id           string
	count        int
	label        string
	orientation  Orientation
	loop         bool
	focusedIndex *rx.Signal[int]
	itemRefs     []*h.ElRef
}

// NewToolbar creates a new headless Toolbar controller with deterministic IDs
// derived from ctx via UseID.
func NewToolbar(ctx context.Context, opts ToolbarOptions) *Toolbar {
	id := UseID(ctx, "toolbar")
	count := opts.Count
	if count < 0 {
		count = 0
	}

	refs := make([]*h.ElRef, count)
	for i := range refs {
		refs[i] = &h.ElRef{}
	}

	initial := -1
	if count > 0 {
		initial = 0
	}

	return &Toolbar{
		id:           id,
		count:        count,
		label:        opts.Label,
		orientation:  opts.Orientation,
		loop:         boolOrDefault(opts.Loop, true),
		focusedIndex: rx.New(initial),
		itemRefs:     refs,
	}
}

// ID returns the deterministic toolbar container ID.
func (tb *Toolbar) ID() string { return tb.id }

// FocusedIndex returns the reactive focused toolbar item index signal.
func (tb *Toolbar) FocusedIndex() *rx.Signal[int] { return tb.focusedIndex }

// Focus updates FocusedIndex and moves DOM focus to item idx.
func (tb *Toolbar) Focus(idx int) {
	if idx < 0 || idx >= tb.count {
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

	cur := tb.focusedIndex.Peek()
	if cur < 0 || cur >= tb.count {
		cur = 0
	}

	switch key {
	case nextKey:
		next := cur + 1
		if next >= tb.count {
			if tb.loop {
				next = 0
			} else {
				next = tb.count - 1
			}
		}
		tb.Focus(next)
		return true

	case prevKey:
		prev := cur - 1
		if prev < 0 {
			if tb.loop {
				prev = tb.count - 1
			} else {
				prev = 0
			}
		}
		tb.Focus(prev)
		return true

	case "Home":
		tb.Focus(0)
		return true

	case "End":
		tb.Focus(tb.count - 1)
		return true

	default:
		return false
	}
}

// ToolbarAttrs returns WAI-ARIA attributes for the toolbar container.
func (tb *Toolbar) ToolbarAttrs() []h.Item {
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

// Toolbar returns a single composable h.Item containing ToolbarAttrs().
func (tb *Toolbar) Toolbar() h.Item {
	return h.Items(tb.ToolbarAttrs()...)
}

// ItemAttrs returns roving tabindex, ElRef binding, and focus/keyboard
// handlers for toolbar item idx.
func (tb *Toolbar) ItemAttrs(idx int) []h.Item {
	if idx < 0 || idx >= tb.count {
		return nil
	}
	return []h.Item{
		h.Ref(tb.itemRefs[idx]),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if tb.focusedIndex.Get(t) == idx {
				return "0"
			}
			return "-1"
		}),
		h.OnFocus(func(_ h.Event) {
			tb.focusedIndex.Set(idx)
		}),
		h.OnKeyDown(func(e h.Event) {
			if tb.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// Item returns a single composable h.Item containing ItemAttrs(idx).
func (tb *Toolbar) Item(idx int) h.Item {
	return h.Items(tb.ItemAttrs(idx)...)
}
