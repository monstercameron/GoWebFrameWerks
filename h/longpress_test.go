package h_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const longPressHold = 500 * time.Millisecond

// longPressParts flattens a LongPress item into its pointer and click
// handlers and its mount hook.
func longPressParts(t *testing.T, item h.Item) (map[string]func(view.EventData), func(context.Context)) {
	t.Helper()
	handlers := map[string]func(view.EventData){}
	var mount func(context.Context)
	var visit func(h.Item)
	visit = func(it h.Item) {
		switch v := it.(type) {
		case view.EventHandler:
			handlers[v.Event] = v.Fn
		case view.MountHook:
			mount = func(ctx context.Context) { v.Fn(ctx, nil) }
		case view.ItemGroup:
			for _, sub := range v.Items {
				visit(sub)
			}
		default:
			t.Fatalf("unexpected LongPress item part %T", it)
		}
	}
	visit(item)
	if len(handlers) != 5 || mount == nil {
		t.Fatalf("LongPress parts got %d handlers and mount=%v, want 5 handlers and a mount hook", len(handlers), mount != nil)
	}
	return handlers, mount
}

// longPressRig drives one LongPress item and counts the actions it ran.
type longPressRig struct {
	on       map[string]func(view.EventData)
	holds    atomic.Int32
	taps     atomic.Int32
	disabled atomic.Bool
	owner    *rx.Owner
}

func newLongPressRig(t *testing.T, hold time.Duration) *longPressRig {
	t.Helper()
	r := &longPressRig{}
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	r.owner = owner
	item := h.LongPress(hold,
		func(h.Event) { r.holds.Add(1) },
		func(h.Event) { r.taps.Add(1) },
		h.LongPressDisabled(func(*rx.Track) bool { return r.disabled.Load() }),
	)
	on, mount := longPressParts(t, item)
	r.on = on
	mount(ctx)
	return r
}

func (r *longPressRig) down(id int) {
	r.on["pointerdown"](view.EventData{PointerID: id})
}

func (r *longPressRig) up(id int) {
	r.on["pointerup"](view.EventData{PointerID: id})
}

func (r *longPressRig) leave(id int) {
	r.on["pointerleave"](view.EventData{PointerID: id})
}

func (r *longPressRig) cancel(id int) {
	r.on["pointercancel"](view.EventData{PointerID: id})
}

// click is a pointer or touch click, which reports a click count of 1.
func (r *longPressRig) click() {
	r.on["click"](view.EventData{Detail: 1})
}

// keyClick is keyboard activation, which reports a click count of 0.
func (r *longPressRig) keyClick() {
	r.on["click"](view.EventData{Detail: 0})
}

func longPressAdvance(d time.Duration) {
	tm := time.NewTimer(d)
	defer tm.Stop()
	<-tm.C
	synctest.Wait()
}

func (r *longPressRig) check(t *testing.T, wantHolds, wantTaps int32) {
	t.Helper()
	if got := r.holds.Load(); got != wantHolds {
		t.Errorf("holds got %d, want %d", got, wantHolds)
	}
	if got := r.taps.Load(); got != wantTaps {
		t.Errorf("taps got %d, want %d", got, wantTaps)
	}
}

func TestLongPressActions(t *testing.T) {
	cases := []struct {
		name      string
		run       func(t *testing.T, r *longPressRig)
		wantHolds int32
		wantTaps  int32
	}{
		{
			name: "short_tap_runs_tap_on_click",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(100 * time.Millisecond)
				r.up(1)
				r.click()
			},
			wantTaps: 1,
		},
		{
			name: "exact_threshold_fires_hold_and_swallows_click",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(longPressHold)
				r.up(1)
				r.click()
			},
			wantHolds: 1,
		},
		{
			name: "just_before_threshold_is_a_tap",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(longPressHold - time.Millisecond)
				r.up(1)
				r.click()
			},
			wantTaps: 1,
		},
		{
			name: "sustained_hold_fires_once_then_next_click_is_a_tap",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(3 * longPressHold)
				r.up(1)
				r.click()
				r.click()
			},
			wantHolds: 1,
			wantTaps:  1,
		},
		{
			name: "pointer_exit_before_threshold_cancels_hold",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(longPressHold / 2)
				r.leave(1)
				longPressAdvance(2 * longPressHold)
			},
		},
		{
			name: "pointer_cancel_before_threshold_cancels_hold",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(longPressHold / 2)
				r.cancel(1)
				longPressAdvance(2 * longPressHold)
			},
		},
		{
			name: "second_pointer_is_ignored_while_first_holds",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				r.down(2)
				r.up(2)
				longPressAdvance(longPressHold)
				r.up(1)
				r.click()
			},
			wantHolds: 1,
		},
		{
			name: "secondary_button_never_starts_a_press",
			run: func(t *testing.T, r *longPressRig) {
				r.on["pointerdown"](view.EventData{PointerID: 1, Button: 2})
				longPressAdvance(2 * longPressHold)
				r.up(1)
				r.click()
			},
			wantTaps: 1,
		},
		{
			name: "disabled_mid_press_skips_hold_and_click",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				r.disabled.Store(true)
				longPressAdvance(longPressHold)
				r.up(1)
				r.click()
			},
		},
		{
			name: "keyboard_click_without_press_runs_tap",
			run: func(t *testing.T, r *longPressRig) {
				r.keyClick()
			},
			wantTaps: 1,
		},
		{
			name: "hold_release_outside_then_keyboard_click_runs_tap",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(longPressHold)
				r.leave(1)
				r.keyClick()
			},
			wantHolds: 1,
			wantTaps:  1,
		},
		{
			name: "hold_release_outside_then_pointer_press_and_click_runs_tap",
			run: func(t *testing.T, r *longPressRig) {
				r.down(1)
				longPressAdvance(longPressHold)
				r.leave(1)
				r.down(1)
				r.up(1)
				r.click()
			},
			wantHolds: 1,
			wantTaps:  1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newLongPressRig(t, longPressHold)
				tc.run(t, r)
				r.check(t, tc.wantHolds, tc.wantTaps)
			})
		})
	}
}

func TestLongPressOwnerDisposal(t *testing.T) {
	t.Run("disposed_mid_press_runs_no_hold", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newLongPressRig(t, longPressHold)
			r.down(1)
			longPressAdvance(longPressHold / 2)
			r.owner.Dispose()
			longPressAdvance(2 * longPressHold)
			r.check(t, 0, 0)
		})
	})
	t.Run("live_owner_still_fires_hold", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newLongPressRig(t, longPressHold)
			r.down(1)
			longPressAdvance(longPressHold)
			r.check(t, 1, 0)
		})
	})
}

func TestLongPressNilActions(t *testing.T) {
	if got := h.LongPress(longPressHold, nil, nil); got != nil {
		t.Fatalf("LongPress with no actions got %T, want nil", got)
	}
}
