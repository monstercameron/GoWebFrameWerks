package h_test

import (
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestGroupFlattensAndBundlesItems(t *testing.T) {
	if got := h.Group(); got != nil {
		t.Fatalf("Group() got %T, want nil", got)
	}
	if got := h.Group(nil, nil); got != nil {
		t.Fatalf("Group(nil, nil) got %T, want nil", got)
	}

	single := h.Group(h.ID("only"))
	attr, ok := single.(view.Attr)
	if !ok || attr.Name != "id" || attr.Value != "only" {
		t.Fatalf("Group(single) got %#v, want view.Attr{id=only}", single)
	}

	nested := h.Group(
		h.ID("panel"),
		nil,
		h.Group(
			h.Role("region"),
			h.Data("role", "editor"),
		),
		h.T("hello"),
	)

	el := h.Div(nested).(*view.ElementNode)
	if len(el.Items) != 4 {
		t.Fatalf("flattened Div items len = %d, want 4", len(el.Items))
	}
	if a := el.Items[0].(view.Attr); a.Name != "id" || a.Value != "panel" {
		t.Fatalf("item[0] = %#v, want id=panel", a)
	}
	if a := el.Items[1].(view.Attr); a.Name != "role" || a.Value != "region" {
		t.Fatalf("item[1] = %#v, want role=region", a)
	}
	if a := el.Items[2].(view.Attr); a.Name != "data-role" || a.Value != "editor" {
		t.Fatalf("item[2] = %#v, want data-role=editor", a)
	}
	if txt := el.Items[3].(view.TextNode); txt.Content != "hello" {
		t.Fatalf("item[3] = %#v, want TextNode(hello)", txt)
	}
}

func TestShortcutInvalidCombosReturnNil(t *testing.T) {
	noop := func(h.Event) {}
	invalid := []string{
		"",
		"   ",
		"Mod",
		"Ctrl+Shift",
		"Alt+",
		"+S",
		"Bogus+S",
		"Ctrl+Alt+Meta",
	}
	for _, combo := range invalid {
		if got := h.Shortcut(combo, noop); got != nil {
			t.Errorf("Shortcut(%q, fn) = %T, want nil", combo, got)
		}
	}
	if got := h.Shortcut("Mod+S", nil); got != nil {
		t.Errorf("Shortcut(\"Mod+S\", nil) = %T, want nil", got)
	}
}

func TestShortcutMatchingAndModifiers(t *testing.T) {
	cases := []struct {
		name        string
		combo       string
		event       view.EventData
		wantMatch   bool
		wantPrevent bool
	}{
		{
			name:        "mod_s_matches_ctrl_s",
			combo:       "Mod+S",
			event:       view.EventData{Type: "keydown", Key: "s", CtrlKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "mod_s_matches_meta_s",
			combo:       "Mod+S",
			event:       view.EventData{Type: "keydown", Key: "s", MetaKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "mod_s_rejects_plain_s",
			combo:       "Mod+S",
			event:       view.EventData{Type: "keydown", Key: "s"},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "mod_s_rejects_mod_shift_s",
			combo:       "Mod+S",
			event:       view.EventData{Type: "keydown", Key: "S", CtrlKey: true, ShiftKey: true},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "mod_s_rejects_mod_alt_s",
			combo:       "Mod+S",
			event:       view.EventData{Type: "keydown", Key: "s", MetaKey: true, AltKey: true},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "mod_shift_z_matches_meta_shift_z",
			combo:       "Mod+Shift+Z",
			event:       view.EventData{Type: "keydown", Key: "Z", MetaKey: true, ShiftKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "mod_shift_z_rejects_mod_z",
			combo:       "Mod+Shift+Z",
			event:       view.EventData{Type: "keydown", Key: "z", MetaKey: true},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "ctrl_shift_k_exact_match",
			combo:       "Ctrl+Shift+K",
			event:       view.EventData{Type: "keydown", Key: "K", CtrlKey: true, ShiftKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "ctrl_shift_k_rejects_meta_shift_k",
			combo:       "Ctrl+Shift+K",
			event:       view.EventData{Type: "keydown", Key: "K", MetaKey: true, ShiftKey: true},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "ctrl_lowercase_s",
			combo:       "Ctrl+s",
			event:       view.EventData{Type: "keydown", Key: "s", CtrlKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "alt_enter",
			combo:       "Alt+Enter",
			event:       view.EventData{Type: "keydown", Key: "Enter", AltKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "escape_no_modifiers",
			combo:       "Escape",
			event:       view.EventData{Type: "keydown", Key: "Escape"},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "escape_rejects_ctrl_escape",
			combo:       "Escape",
			event:       view.EventData{Type: "keydown", Key: "Escape", CtrlKey: true},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "esc_alias",
			combo:       "Esc",
			event:       view.EventData{Type: "keydown", Key: "Escape"},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "meta_slash",
			combo:       "Meta+/",
			event:       view.EventData{Type: "keydown", Key: "/", MetaKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "cmd_slash_alias",
			combo:       "Cmd+/",
			event:       view.EventData{Type: "keydown", Key: "/", MetaKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "mod_plus_literal",
			combo:       "Mod++",
			event:       view.EventData{Type: "keydown", Key: "+", CtrlKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "space_alias",
			combo:       "Ctrl+Space",
			event:       view.EventData{Type: "keydown", Key: " ", CtrlKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "skips_ime_composing",
			combo:       "Mod+S",
			event:       view.EventData{Type: "keydown", Key: "s", CtrlKey: true, IsComposing: true},
			wantMatch:   false,
			wantPrevent: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := 0
			item := h.Shortcut(tc.combo, func(e h.Event) {
				called++
			})
			gh, ok := item.(view.GlobalEventHandler)
			if !ok {
				t.Fatalf("Shortcut(%q) returned %T, want view.GlobalEventHandler", tc.combo, item)
			}
			if gh.Target != "document" || gh.Handler.Event != "keydown" {
				t.Fatalf("got target=%q event=%q, want document/keydown", gh.Target, gh.Handler.Event)
			}
			// Listener-level Prevent must stay false so non-matching keys are never blocked.
			if gh.Handler.Prevent {
				t.Fatalf("listener-level Prevent must be false")
			}

			prevented := false
			ev := tc.event
			ev.PreventFn = func() { prevented = true }
			gh.Handler.Fn(ev)

			if want := tc.wantMatch; (called == 1) != want {
				t.Fatalf("called = %d, wantMatch = %v", called, want)
			}
			if prevented != tc.wantPrevent {
				t.Fatalf("prevented = %v, want %v", prevented, tc.wantPrevent)
			}
		})
	}
}

func TestShortcutEventOptions(t *testing.T) {
	t.Run("allow_default_does_not_prevent", func(t *testing.T) {
		called := 0
		item := h.Shortcut("Mod+S", func(h.Event) { called++ }, h.AllowDefault())
		gh := item.(view.GlobalEventHandler)

		prevented := false
		gh.Handler.Fn(view.EventData{
			Type:      "keydown",
			Key:       "s",
			CtrlKey:   true,
			PreventFn: func() { prevented = true },
		})

		if called != 1 {
			t.Fatalf("called = %d, want 1", called)
		}
		if prevented {
			t.Fatalf("prevented = true, want false when AllowDefault() is passed")
		}
	})

	t.Run("stop_applies_only_on_match", func(t *testing.T) {
		called := 0
		item := h.Shortcut("Escape", func(h.Event) { called++ }, h.Stop(), h.Capture(), h.Throttle(25*time.Millisecond))
		gh := item.(view.GlobalEventHandler)

		if gh.Handler.Stop {
			t.Fatalf("listener-level Stop must be false so unrelated keys still propagate")
		}
		if !gh.Handler.Capture {
			t.Fatalf("expected Capture=true forwarded to OnDocument")
		}
		if gh.Handler.Throttle != 25*time.Millisecond {
			t.Fatalf("expected Throttle=25ms forwarded, got %v", gh.Handler.Throttle)
		}

		stopped := false
		gh.Handler.Fn(view.EventData{
			Type:   "keydown",
			Key:    "a",
			StopFn: func() { stopped = true },
		})
		if stopped || called != 0 {
			t.Fatalf("unrelated key triggered stop=%v called=%d", stopped, called)
		}

		gh.Handler.Fn(view.EventData{
			Type:   "keydown",
			Key:    "Escape",
			StopFn: func() { stopped = true },
		})
		if !stopped || called != 1 {
			t.Fatalf("matching key got stop=%v called=%d, want true, 1", stopped, called)
		}
	})
}
