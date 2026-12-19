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

// bugfixShortcutTimerParts splits a Shortcut item into its document listener
// and optional mount hook, accepting both the bare listener and an ItemGroup.
func bugfixShortcutTimerParts(t *testing.T, item h.Item) (view.GlobalEventHandler, *view.MountHook) {
	t.Helper()
	var gh view.GlobalEventHandler
	var hook *view.MountHook
	var visit func(h.Item)
	visit = func(it h.Item) {
		switch v := it.(type) {
		case view.GlobalEventHandler:
			gh = v
		case view.MountHook:
			hook = &v
		case view.ItemGroup:
			for _, sub := range v.Items {
				visit(sub)
			}
		default:
			t.Fatalf("unexpected Shortcut item part %T", it)
		}
	}
	visit(item)
	if gh.Handler.Fn == nil {
		t.Fatal("Shortcut item has no document listener")
	}
	return gh, hook
}

func bugfixShortcutTimerAdvance(d time.Duration) {
	tm := time.NewTimer(d)
	defer tm.Stop()
	<-tm.C
	synctest.Wait()
}

func TestBugfixShortcutTimerStopsOnOwnerDispose(t *testing.T) {
	press := func(gh view.GlobalEventHandler) {
		gh.Handler.Fn(view.EventData{Key: "s", CtrlKey: true})
	}
	cases := []struct {
		name string
		opt  h.EventOption
		// presses before disposal; throttle needs two so a trailing call is pending.
		presses int
		// callsBeforeDispose is the number of immediate (leading) invocations.
		callsBeforeDispose int32
	}{
		{"debounce", h.Debounce(50 * time.Millisecond), 1, 0},
		{"throttle_trailing", h.Throttle(50 * time.Millisecond), 2, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/disposed_before_delay_never_runs_handler", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, owner := rx.NewRootContext(context.Background())
				var calls atomic.Int32
				gh, hook := bugfixShortcutTimerParts(t, h.Shortcut("Mod+S", func(h.Event) { calls.Add(1) }, tc.opt))
				if hook != nil {
					hook.Fn(ctx, nil)
				}
				for range tc.presses {
					press(gh)
				}
				if got := calls.Load(); got != tc.callsBeforeDispose {
					t.Fatalf("calls before dispose got %d, want %d", got, tc.callsBeforeDispose)
				}
				owner.Dispose()
				bugfixShortcutTimerAdvance(time.Second)
				if got := calls.Load(); got != tc.callsBeforeDispose {
					t.Fatalf("handler ran after owner disposal: calls got %d, want %d", got, tc.callsBeforeDispose)
				}
			})
		})
		t.Run(tc.name+"/live_owner_still_delivers", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, owner := rx.NewRootContext(context.Background())
				t.Cleanup(owner.Dispose)
				var calls atomic.Int32
				gh, hook := bugfixShortcutTimerParts(t, h.Shortcut("Mod+S", func(h.Event) { calls.Add(1) }, tc.opt))
				if hook == nil {
					t.Fatal("delayed Shortcut has no mount hook")
				}
				hook.Fn(ctx, nil)
				for range tc.presses {
					press(gh)
				}
				bugfixShortcutTimerAdvance(time.Second)
				want := tc.callsBeforeDispose
				if tc.name == "debounce" {
					want = 1
				} else {
					want = 2
				}
				if got := calls.Load(); got != want {
					t.Fatalf("calls got %d, want %d", got, want)
				}
			})
		})
	}

	t.Run("pending_unowned_debounce_moves_to_owner_on_bind", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var calls atomic.Int32
			gh, hook := bugfixShortcutTimerParts(t, h.Shortcut("Mod+S", func(h.Event) { calls.Add(1) }, h.Debounce(50*time.Millisecond)))
			press(gh)
			if hook != nil {
				hook.Fn(ctx, nil)
			}
			owner.Dispose()
			bugfixShortcutTimerAdvance(time.Second)
			if got := calls.Load(); got != 0 {
				t.Fatalf("handler ran after owner disposal: calls got %d, want 0", got)
			}
		})
	})

	t.Run("no_delay_options_return_bare_listener", func(t *testing.T) {
		if _, ok := h.Shortcut("Mod+S", func(h.Event) {}).(view.GlobalEventHandler); !ok {
			t.Fatal("undelayed Shortcut must stay a bare view.GlobalEventHandler")
		}
	})
}
