package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TooltipOptions configures a headless WAI-ARIA APG Tooltip controller.
type TooltipOptions struct {
	InitialOpen  bool
	OnOpenChange func(open bool)
}

// Tooltip manages headless WAI-ARIA APG tooltip state, deterministic ID,
// hover/focus/Escape interactions, and reactive aria-describedby/aria-hidden.
type Tooltip struct {
	id           string
	open         *rx.Signal[bool]
	onOpenChange func(open bool)
}

// NewTooltip creates a new headless Tooltip controller with a deterministic ID
// derived from ctx via UseID.
func NewTooltip(ctx context.Context, opts TooltipOptions) *Tooltip {
	return &Tooltip{
		id:           UseID(ctx, "tooltip"),
		open:         rx.New(opts.InitialOpen),
		onOpenChange: opts.OnOpenChange,
	}
}

// OpenSignal returns the reactive tooltip visibility signal.
func (tp *Tooltip) OpenSignal() *rx.Signal[bool] { return tp.open }

// ID returns the deterministic tooltip element ID.
func (tp *Tooltip) ID() string { return tp.id }

// Show displays the tooltip.
func (tp *Tooltip) Show() { tp.setOpen(true) }

// Close dismisses the tooltip.
func (tp *Tooltip) Close() { tp.setOpen(false) }

// Toggle shows the tooltip when it is hidden and closes it when it is shown.
func (tp *Tooltip) Toggle() { tp.setOpen(!tp.open.Peek()) }

func (tp *Tooltip) setOpen(next bool) {
	if tp.open.Peek() == next {
		return
	}
	tp.open.Set(next)
	if tp.onOpenChange != nil {
		tp.onOpenChange(next)
	}
}

// HandleKeyDown processes a keyboard key name on the tooltip trigger and
// reports whether the key was handled (Escape dismisses an open tooltip).
func (tp *Tooltip) HandleKeyDown(key string) bool {
	if key == "Escape" && tp.open.Peek() {
		tp.Close()
		return true
	}
	return false
}

// triggerItems builds the attributes and handlers that Trigger groups into one
// item.
func (tp *Tooltip) triggerItems() []h.Item {
	return []h.Item{
		h.BindAttr("aria-describedby", func(t *rx.Track) string {
			if tp.open.Get(t) {
				return tp.id
			}
			return ""
		}),
		h.On("mouseenter", func(_ h.Event) {
			tp.Show()
		}),
		h.On("mouseleave", func(_ h.Event) {
			tp.Close()
		}),
		h.OnFocus(func(_ h.Event) {
			tp.Show()
		}),
		h.OnBlur(func(_ h.Event) {
			tp.Close()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if tp.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	}
}

// Trigger returns TriggerAttrs grouped into a single composable h.Item.
func (tp *Tooltip) Trigger() h.Item {
	return h.Group(tp.triggerItems()...)
}

// tooltipItems builds the attributes and handlers that Tooltip groups into one
// item.
func (tp *Tooltip) tooltipItems() []h.Item {
	return []h.Item{
		h.ID(tp.id),
		h.Role("tooltip"),
		h.BindAttr("aria-hidden", func(t *rx.Track) string {
			return boolStr(!tp.open.Get(t))
		}),
	}
}

// Tooltip returns TooltipAttrs grouped into a single composable h.Item.
func (tp *Tooltip) Tooltip() h.Item {
	return h.Group(tp.tooltipItems()...)
}
