package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Trigger returns a single composable h.Item wiring WAI-ARIA attributes,
// trigger ElRef binding, click toggle, and keyboard shortcuts onto the trigger.
func (dp *DatePicker) Trigger() h.Item {
	return h.Group(
		h.ID(dp.TriggerID()),
		h.Ref(dp.triggerRef),
		h.Aria("haspopup", "dialog"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(dp.open.Get(t))
		}),
		h.Aria("controls", dp.DialogID()),
		h.On("mousedown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.On("click", func(_ h.Event) {
			dp.Toggle()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) || e.ShiftKey() {
				return
			}
			switch e.Key() {
			case "ArrowDown":
				dp.Show()
				e.PreventDefault()
			case "Escape":
				if dp.open.Peek() {
					dp.Close()
					e.PreventDefault()
				}
			}
		}),
	)
}

// Dialog returns a single composable h.Item wiring WAI-ARIA dialog
// attributes, reactive HiddenIf visibility, outside-click dismissal, and
// Escape handling onto the popup dialog container.
func (dp *DatePicker) Dialog() h.Item {
	return h.Group(
		h.ID(dp.DialogID()),
		h.Ref(dp.dialogRef),
		h.Role("dialog"),
		h.Aria("modal", "true"),
		h.Aria("labelledby", dp.TriggerID()),
		h.HiddenIf(func(t *rx.Track) bool {
			return !dp.open.Get(t)
		}),
		h.On("mousedown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) || e.ShiftKey() {
				return
			}
			if e.Key() == "Escape" && dp.open.Peek() {
				dp.Close()
				e.PreventDefault()
			}
		}),
		h.OnDocument("mousedown", func(e h.Event) {
			if e.Button() == 0 && dp.open.Peek() {
				dp.Close()
			}
		}),
	)
}

// Grid returns a single composable h.Item wiring role="grid" and WAI-ARIA
// calendar keyboard navigation onto the calendar grid element.
func (dp *DatePicker) Grid() h.Item {
	return h.Group(
		h.ID(dp.GridID()),
		h.Role("grid"),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if dp.HandleGridKeyDown(e.Key(), e.ShiftKey()) {
				e.PreventDefault()
			}
		}),
	)
}

// Cell returns a single composable h.Item wiring WAI-ARIA gridcell
// attributes, roving tabindex, ElRef binding, click selection, and focus
// synchronization for calendar date d.
func (dp *DatePicker) Cell(d CalendarDate) h.Item {
	if !d.Valid() {
		return nil
	}
	ref := dp.bindCellRef(d)
	return h.Group(
		h.ID(dp.CellID(d)),
		h.Role("gridcell"),
		h.Attr("data-date", d.ISO()),
		h.Ref(ref),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			if owner, ok := rx.OwnerFromContext(mountCtx); ok {
				owner.OnCleanup(func() {
					dp.unbindCellRef(d, ref)
				})
			}
		}),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			sel := dp.selected.Get(t)
			return boolStr(sel != nil && sel.Equal(d))
		}),
		h.BindAttr("aria-disabled", func(t *rx.Track) string {
			return boolStr(dp.isDisabled(d, t))
		}),
		h.BindAttr("aria-current", func(_ *rx.Track) string {
			if d.Equal(Today()) {
				return "date"
			}
			return ""
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if dp.isTabbable(d, t) {
				return "0"
			}
			return "-1"
		}),
		h.On("click", func(_ h.Event) {
			dp.Select(d)
		}),
		h.OnFocus(func(_ h.Event) {
			if !dp.isDisabled(d, rx.Untracked()) {
				dp.focused.Set(d)
			}
		}),
	)
}
