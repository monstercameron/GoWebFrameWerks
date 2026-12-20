package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestShortcutSkipEditable covers the opt-in editable-target exclusion: with
// SkipEditable a matching key on an editable target is neither prevented,
// stopped nor delivered, while every other case behaves as before.
func TestShortcutSkipEditable(t *testing.T) {
	cases := []struct {
		name        string
		opts        []h.EventOption
		ev          view.EventData
		wantCalls   int
		wantPrevent int
		wantStopped int
	}{
		{
			name:        "page_target_skip_editable_fires",
			opts:        []h.EventOption{h.SkipEditable()},
			ev:          view.EventData{Key: "/"},
			wantCalls:   1,
			wantPrevent: 1,
		},
		{
			name:        "editable_target_skip_editable_ignored",
			opts:        []h.EventOption{h.SkipEditable(), h.Stop()},
			ev:          view.EventData{Key: "/", TargetEditable: true},
			wantCalls:   0,
			wantPrevent: 0,
			wantStopped: 0,
		},
		{
			name:        "editable_target_without_option_still_fires",
			ev:          view.EventData{Key: "/", TargetEditable: true},
			wantCalls:   1,
			wantPrevent: 1,
		},
		{
			name:        "composing_editable_target_ignored_by_ime_check",
			opts:        []h.EventOption{h.SkipEditable()},
			ev:          view.EventData{Key: "/", TargetEditable: true, IsComposing: true},
			wantCalls:   0,
			wantPrevent: 0,
		},
		{
			name:        "editable_target_with_allow_default_skipped_without_prevent",
			opts:        []h.EventOption{h.SkipEditable(), h.AllowDefault()},
			ev:          view.EventData{Key: "/", TargetEditable: true},
			wantCalls:   0,
			wantPrevent: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls, prevent, stopped := 0, 0, 0
			item := h.Shortcut("/", func(h.Event) { calls++ }, tc.opts...)
			gh, ok := item.(view.GlobalEventHandler)
			if !ok {
				t.Fatalf("Shortcut(%q) got %T, want view.GlobalEventHandler", "/", item)
			}
			ev := tc.ev
			ev.PreventFn = func() { prevent++ }
			ev.StopFn = func() { stopped++ }
			gh.Handler.Fn(ev)
			if calls != tc.wantCalls {
				t.Errorf("handler calls: got %d, want %d", calls, tc.wantCalls)
			}
			if prevent != tc.wantPrevent {
				t.Errorf("PreventDefault calls: got %d, want %d", prevent, tc.wantPrevent)
			}
			if stopped != tc.wantStopped {
				t.Errorf("StopPropagation calls: got %d, want %d", stopped, tc.wantStopped)
			}
		})
	}
}
