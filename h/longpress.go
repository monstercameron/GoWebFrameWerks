package h

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// LongPressOption configures LongPress.
type LongPressOption func(*longPressConfig)

type longPressConfig struct {
	disabled rx.Getter[bool]
}

// LongPressDisabled suppresses both actions while disabled reports true. A
// press already in progress is ignored when the timer fires or the click
// arrives, so a control disabled mid-press never runs its hold action.
func LongPressDisabled(disabled rx.Getter[bool]) LongPressOption {
	return func(c *longPressConfig) { c.disabled = disabled }
}

// longPress holds the state of one LongPress item. A press is owned by the
// first primary-button pointer that goes down on the element; every other
// pointer is ignored until that press ends. The hold timer is an rx.After
// scheduled on the mount Owner, so disposing the element cancels a pending
// hold and a fired timer never invokes onHold after disposal.
//
// The click that browsers dispatch after releasing a pointer is the tap
// action: a click after a fired hold is swallowed, every other click (mouse,
// touch or keyboard activation) runs onTap. That keeps keyboard activation of
// the tap action working without a pointer.
type longPress struct {
	hold     time.Duration
	onHold   func(Event)
	onTap    func(Event)
	disabled rx.Getter[bool]

	mu       sync.Mutex
	ctx      context.Context
	pressing bool
	pointer  int
	gen      uint64
	cancel   func()
	// held is set when onHold fired for the current press and cleared by the
	// next click or the next press. It marks the click that follows the hold.
	held bool
}

func (lp *longPress) isDisabled() bool {
	if lp.disabled == nil {
		return false
	}
	return lp.disabled(rx.Untracked())
}

// bind scopes the hold timers to the Owner in ctx. Presses started before the
// mount hook ran use context.Background and are not owned.
func (lp *longPress) bind(ctx context.Context) {
	if ctx == nil {
		return
	}
	lp.mu.Lock()
	lp.ctx = ctx
	lp.mu.Unlock()
}

// down starts a press for the first primary-button pointer and arms the hold
// timer. Secondary pointers and buttons are ignored.
func (lp *longPress) down(e Event) {
	if !e.IsPrimaryButton() || lp.isDisabled() {
		return
	}
	lp.mu.Lock()
	if lp.pressing {
		lp.mu.Unlock()
		return
	}
	lp.pressing = true
	lp.pointer = e.PointerID()
	lp.held = false
	lp.gen++
	gen := lp.gen
	ctx := lp.ctx
	lp.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}

	stop := rx.After(ctx, lp.hold, func() { lp.fire(gen, e) })

	lp.mu.Lock()
	if lp.gen != gen || !lp.pressing {
		lp.mu.Unlock()
		stop()
		return
	}
	lp.cancel = stop
	lp.mu.Unlock()
}

// fire runs onHold when the press identified by gen is still active and the
// control is enabled. The lock is released before user code runs.
func (lp *longPress) fire(gen uint64, e Event) {
	lp.mu.Lock()
	if lp.gen != gen || !lp.pressing {
		lp.mu.Unlock()
		return
	}
	lp.mu.Unlock()
	if lp.isDisabled() {
		lp.end(e.PointerID())
		return
	}
	lp.mu.Lock()
	if lp.gen != gen || !lp.pressing {
		lp.mu.Unlock()
		return
	}
	lp.held = true
	lp.mu.Unlock()
	if lp.onHold != nil {
		lp.onHold(e)
	}
}

// end ends the press owned by pointerID and stops its hold timer. Other
// pointers are ignored. Ending a press does not clear held, so the click that
// follows a fired hold is still swallowed.
func (lp *longPress) end(pointerID int) {
	lp.mu.Lock()
	if !lp.pressing || lp.pointer != pointerID {
		lp.mu.Unlock()
		return
	}
	lp.pressing = false
	stop := lp.cancel
	lp.cancel = nil
	lp.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// click swallows the click that follows a fired hold and otherwise runs the
// tap action. A keyboard activation (click count 0) is never swallowed: it
// is not part of a pointer sequence, so it also clears a stale held flag left
// by a press that was released outside the element.
func (lp *longPress) click(e Event) {
	lp.mu.Lock()
	if e.Detail() == 0 {
		lp.held = false
	}
	if lp.held {
		lp.held = false
		lp.mu.Unlock()
		e.PreventDefault()
		e.StopPropagation()
		return
	}
	lp.mu.Unlock()
	if lp.isDisabled() || lp.onTap == nil {
		return
	}
	lp.onTap(e)
}

// LongPress attaches a press-and-hold action and a tap action to an element.
//
// When the primary pointer stays down on the element for at least hold,
// onHold runs once. The click after a fired hold is swallowed. A tap is a
// click that did not follow a hold, and runs onTap; because keyboard
// activation also produces a click, onTap is the keyboard path for the
// control, while onHold is pointer-only. Pointer exit (pointerleave) and
// pointer cancellation end the press before the threshold, so no hold runs,
// and a second pointer is ignored while the first holds the press.
//
// Timers are owned by the element's Owner: disposal mid-press cancels the
// pending hold and no callback runs afterwards. A nil onHold or onTap disables
// that action. It returns nil when both are nil.
func LongPress(hold time.Duration, onHold, onTap func(Event), opts ...LongPressOption) Item {
	if onHold == nil && onTap == nil {
		return nil
	}
	var cfg longPressConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if hold < 0 {
		hold = 0
	}
	lp := &longPress{hold: hold, onHold: onHold, onTap: onTap, disabled: cfg.disabled}
	return Group(
		OnPointerDown(lp.down),
		OnPointerUp(func(e Event) { lp.end(e.PointerID()) }),
		OnPointerCancel(func(e Event) { lp.end(e.PointerID()) }),
		OnPointerLeave(func(e Event) { lp.end(e.PointerID()) }),
		OnClick(lp.click),
		view.MountHook{Fn: func(ctx context.Context, _ view.ElementHandle) { lp.bind(ctx) }},
	)
}
