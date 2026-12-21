package devserver

import (
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

func TestParseChord(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		wantKey  string
		wantCode string
		wantVK   int
		wantMods int
		wantHeld []string
		typing   bool
		wantErr  bool
	}{
		{name: "plain letter", spec: "k", wantKey: "k", wantCode: "KeyK", wantVK: 75, typing: true},
		{name: "plain capital keeps its case", spec: "K", wantKey: "K", wantCode: "KeyK", wantVK: 75, typing: true},
		{name: "Enter types a carriage return", spec: "Enter", wantKey: "Enter", wantCode: "Enter", wantVK: 13, typing: true},
		{name: "alias and case", spec: "esc", wantKey: "Escape", wantCode: "Escape", wantVK: 27},
		{name: "arrow alias", spec: "Down", wantKey: "ArrowDown", wantCode: "ArrowDown", wantVK: 40},
		{name: "function key", spec: "F5", wantKey: "F5", wantCode: "F5", wantVK: 116},
		{name: "control letter is a shortcut", spec: "Control+K", wantKey: "k", wantCode: "KeyK", wantVK: 75, wantMods: cdp.ModCtrl, wantHeld: []string{"Control"}},
		{name: "ctrl alias in lower case", spec: "ctrl+a", wantKey: "a", wantCode: "KeyA", wantVK: 65, wantMods: cdp.ModCtrl, wantHeld: []string{"Control"}},
		{name: "shift makes the capital", spec: "Control+Shift+k", wantKey: "K", wantCode: "KeyK", wantVK: 75, wantMods: cdp.ModCtrl | cdp.ModShift, wantHeld: []string{"Control", "Shift"}},
		{name: "shift tab", spec: "Shift+Tab", wantKey: "Tab", wantCode: "Tab", wantVK: 9, wantMods: cdp.ModShift, wantHeld: []string{"Shift"}},
		{name: "shift keeps typing", spec: "Shift+a", wantKey: "A", wantCode: "KeyA", wantVK: 65, wantMods: cdp.ModShift, wantHeld: []string{"Shift"}, typing: true},
		{name: "plus key alone", spec: "+", wantKey: "+", wantCode: "Equal", wantVK: 187, typing: true},
		{name: "control plus", spec: "Control++", wantKey: "+", wantCode: "Equal", wantVK: 187, wantMods: cdp.ModCtrl, wantHeld: []string{"Control"}},
		{name: "repeated modifier counts once", spec: "Alt+Alt+x", wantKey: "x", wantCode: "KeyX", wantVK: 88, wantMods: cdp.ModAlt, wantHeld: []string{"Alt"}},
		{name: "meta alias", spec: "Cmd+Enter", wantKey: "Enter", wantCode: "Enter", wantVK: 13, wantMods: cdp.ModMeta, wantHeld: []string{"Meta"}},
		{name: "empty", spec: "", wantErr: true},
		{name: "unknown key", spec: "Control+Banana", wantErr: true},
		{name: "unknown modifier", spec: "Hyper+k", wantErr: true},
		{name: "dangling plus", spec: "Control+", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := parseChord(tc.spec)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseChord(%q) error = %v, want error %v", tc.spec, err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if c.main.key != tc.wantKey || c.main.code != tc.wantCode || c.main.vk != tc.wantVK {
				t.Errorf("main = %+v, want key %q code %q vk %d", c.main, tc.wantKey, tc.wantCode, tc.wantVK)
			}
			if c.mods != tc.wantMods {
				t.Errorf("mods = %d, want %d", c.mods, tc.wantMods)
			}
			var held []string
			for _, h := range c.held {
				held = append(held, h.def.key)
			}
			if !reflect.DeepEqual(held, tc.wantHeld) {
				t.Errorf("held = %v, want %v", held, tc.wantHeld)
			}
			if c.types() != tc.typing {
				t.Errorf("types() = %v, want %v", c.types(), tc.typing)
			}
		})
	}
}

func TestKeyForRune(t *testing.T) {
	tests := []struct {
		r    rune
		want keyDef
		ok   bool
	}{
		{'a', keyDef{"a", "KeyA", 65, "a"}, true},
		{'Z', keyDef{"Z", "KeyZ", 90, "Z"}, true},
		{'7', keyDef{"7", "Digit7", 55, "7"}, true},
		{'!', keyDef{"!", "Digit1", 49, "!"}, true},
		{')', keyDef{")", "Digit0", 48, ")"}, true},
		{' ', keyDef{" ", "Space", 32, " "}, true},
		{'\n', keyDef{"Enter", "Enter", 13, "\r"}, true},
		{'?', keyDef{"?", "Slash", 191, "?"}, true},
		{'-', keyDef{"-", "Minus", 189, "-"}, true},
		{'é', keyDef{}, false},
		{'你', keyDef{}, false},
	}
	for _, tc := range tests {
		got, ok := keyForRune(tc.r)
		if ok != tc.ok || got != tc.want {
			t.Errorf("keyForRune(%q) = %+v, %v; want %+v, %v", tc.r, got, ok, tc.want, tc.ok)
		}
	}
}
