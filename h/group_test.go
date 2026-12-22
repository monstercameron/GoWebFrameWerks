package h_test

import (
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

func TestWhenItemMultiPreservesAttributesStylesAndEvents(t *testing.T) {
	if got := h.WhenItem(false, h.ID("x"), h.Role("button")); got != nil {
		t.Fatalf("WhenItem(false, ...) = %#v, want nil", got)
	}

	clicked := false
	multi := h.WhenItem(true,
		h.ID("save-btn"),
		h.Aria("label", "Save"),
		view.StaticStyle{ClassName: "btn-primary"},
		h.On("click", func(h.Event) { clicked = true }),
		h.T("Save"),
	)
	if _, isFrag := multi.(*view.FragmentNode); isFrag {
		t.Fatalf("WhenItem(true, ...) returned *view.FragmentNode, want flattened ItemGroup")
	}

	btn := h.Button(multi).(*view.ElementNode)
	if len(btn.Items) != 5 {
		t.Fatalf("Button items len = %d, want 5 (got %#v)", len(btn.Items), btn.Items)
	}
	if a, ok := btn.Items[0].(view.Attr); !ok || a.Name != "id" || a.Value != "save-btn" {
		t.Fatalf("item[0] = %#v, want id=save-btn", btn.Items[0])
	}
	if a, ok := btn.Items[1].(view.Attr); !ok || a.Name != "aria-label" || a.Value != "Save" {
		t.Fatalf("item[1] = %#v, want aria-label=Save", btn.Items[1])
	}
	if s, ok := btn.Items[2].(view.StaticStyle); !ok || s.ClassName != "btn-primary" {
		t.Fatalf("item[2] = %#v, want StaticStyle(btn-primary)", btn.Items[2])
	}
	ev, ok := btn.Items[3].(view.EventHandler)
	if !ok || ev.Event != "click" {
		t.Fatalf("item[3] = %#v, want click EventHandler", btn.Items[3])
	}
	ev.Fn(view.EventData{Type: "click"})
	if !clicked {
		t.Fatal("click handler inside WhenItem was not invoked")
	}
	if txt, ok := btn.Items[4].(view.TextNode); !ok || txt.Content != "Save" {
		t.Fatalf("item[4] = %#v, want TextNode(Save)", btn.Items[4])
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
			name:        "mod_plus_literal_with_shift_held",
			combo:       "Mod++",
			event:       view.EventData{Type: "keydown", Key: "+", CtrlKey: true, ShiftKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "question_mark_with_shift_held",
			combo:       "?",
			event:       view.EventData{Type: "keydown", Key: "?", ShiftKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "bang_with_shift_held",
			combo:       "!",
			event:       view.EventData{Type: "keydown", Key: "!", ShiftKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "slash_with_shift_held_intl_layout",
			combo:       "Meta+/",
			event:       view.EventData{Type: "keydown", Key: "/", MetaKey: true, ShiftKey: true},
			wantMatch:   true,
			wantPrevent: true,
		},
		{
			name:        "explicit_shift_question_requires_shift",
			combo:       "Shift+?",
			event:       view.EventData{Type: "keydown", Key: "?", ShiftKey: false},
			wantMatch:   false,
			wantPrevent: false,
		},
		{
			name:        "explicit_shift_question_matches_shift",
			combo:       "Shift+?",
			event:       view.EventData{Type: "keydown", Key: "?", ShiftKey: true},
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
		var called atomic.Int32
		item := h.Shortcut("Escape", func(h.Event) { called.Add(1) }, h.Stop(), h.Capture(), h.Throttle(25*time.Millisecond))
		gh, _ := bugfixShortcutTimerParts(t, item)

		if gh.Handler.Stop {
			t.Fatalf("listener-level Stop must be false so unrelated keys still propagate")
		}
		if !gh.Handler.Capture {
			t.Fatalf("expected Capture=true forwarded to OnDocument")
		}
		if gh.Handler.Throttle != 0 || gh.Handler.Debounce != 0 {
			t.Fatalf("Throttle/Debounce must be applied inside Shortcut (not listener-level) so PreventDefault stays synchronous; got throttle=%v debounce=%v", gh.Handler.Throttle, gh.Handler.Debounce)
		}

		stopped := false
		gh.Handler.Fn(view.EventData{
			Type:   "keydown",
			Key:    "a",
			StopFn: func() { stopped = true },
		})
		if stopped || called.Load() != 0 {
			t.Fatalf("unrelated key triggered stop=%v called=%d", stopped, called.Load())
		}

		gh.Handler.Fn(view.EventData{
			Type:   "keydown",
			Key:    "Escape",
			StopFn: func() { stopped = true },
		})
		if !stopped || called.Load() != 1 {
			t.Fatalf("matching key got stop=%v called=%d, want true, 1", stopped, called.Load())
		}
	})

	t.Run("debounce_prevents_default_synchronously_and_debounces_fn", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var called atomic.Int32
			item := h.Shortcut("Mod+S", func(h.Event) { called.Add(1) }, h.Debounce(30*time.Millisecond))
			gh, _ := bugfixShortcutTimerParts(t, item)

			if gh.Handler.Debounce != 0 {
				t.Fatalf("listener-level Debounce must be 0, got %v", gh.Handler.Debounce)
			}

			preventCount := 0
			for i := 0; i < 3; i++ {
				gh.Handler.Fn(view.EventData{
					Type:      "keydown",
					Key:       "s",
					CtrlKey:   true,
					PreventFn: func() { preventCount++ },
				})
			}
			if preventCount != 3 {
				t.Fatalf("synchronous preventCount = %d, want 3 (Ctrl+S must never leak to browser Save dialog)", preventCount)
			}
			if called.Load() != 0 {
				t.Fatalf("debounced fn ran immediately: called = %d, want 0", called.Load())
			}

			time.Sleep(time.Second)
			if called.Load() != 1 {
				t.Fatalf("after debounce window: called = %d, want 1", called.Load())
			}
		})
	})

	t.Run("throttle_prevents_default_synchronously_on_throttled_presses", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var called atomic.Int32
			item := h.Shortcut("Mod+S", func(h.Event) { called.Add(1) }, h.Throttle(40*time.Millisecond))
			gh, _ := bugfixShortcutTimerParts(t, item)

			preventCount := 0
			for i := 0; i < 3; i++ {
				gh.Handler.Fn(view.EventData{
					Type:      "keydown",
					Key:       "s",
					CtrlKey:   true,
					PreventFn: func() { preventCount++ },
				})
			}
			if preventCount != 3 {
				t.Fatalf("synchronous preventCount = %d, want 3", preventCount)
			}
			if called.Load() != 1 {
				t.Fatalf("leading-edge throttle called = %d, want 1", called.Load())
			}

			time.Sleep(time.Second)
			if called.Load() != 2 {
				t.Fatalf("after trailing-edge throttle: called = %d, want 2", called.Load())
			}
		})
	})
}

func TestItemsIsDeprecatedAliasOfGroup(t *testing.T) {
	if got := h.Items(); got != nil {
		t.Fatalf("Items() got %T, want nil", got)
	}
	cases := []struct {
		name  string
		items []h.Item
	}{
		{name: "single", items: []h.Item{h.ID("only")}},
		{name: "nested", items: []h.Item{h.ID("panel"), nil, h.Group(h.Role("region")), h.T("hello")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := h.Div(h.Group(tc.items...)).(*view.ElementNode)
			got := h.Div(h.Items(tc.items...)).(*view.ElementNode)
			if len(got.Items) != len(want.Items) {
				t.Fatalf("Items flattened to %d items, want %d (Group)", len(got.Items), len(want.Items))
			}
			for i := range want.Items {
				if !reflect.DeepEqual(got.Items[i], want.Items[i]) {
					t.Fatalf("item[%d] = %#v, want %#v (Group)", i, got.Items[i], want.Items[i])
				}
			}
		})
	}
}
