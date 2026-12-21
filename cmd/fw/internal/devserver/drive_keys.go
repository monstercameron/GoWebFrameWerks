package devserver

import (
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// keyDef is what Input.dispatchKeyEvent needs to behave like one physical key:
// the KeyboardEvent key and code, the Windows virtual key code that gives the
// key its default action (Tab moves focus, Enter submits), and the text the
// key types, if any.
type keyDef struct {
	key  string
	code string
	vk   int
	text string
}

// namedKeys are the keys without a printable character, plus Enter and Space.
// Names are matched without regard to case.
var namedKeys = map[string]keyDef{
	"enter":       {"Enter", "Enter", 13, "\r"},
	"tab":         {"Tab", "Tab", 9, ""},
	"escape":      {"Escape", "Escape", 27, ""},
	"backspace":   {"Backspace", "Backspace", 8, ""},
	"delete":      {"Delete", "Delete", 46, ""},
	"insert":      {"Insert", "Insert", 45, ""},
	"arrowleft":   {"ArrowLeft", "ArrowLeft", 37, ""},
	"arrowup":     {"ArrowUp", "ArrowUp", 38, ""},
	"arrowright":  {"ArrowRight", "ArrowRight", 39, ""},
	"arrowdown":   {"ArrowDown", "ArrowDown", 40, ""},
	"home":        {"Home", "Home", 36, ""},
	"end":         {"End", "End", 35, ""},
	"pageup":      {"PageUp", "PageUp", 33, ""},
	"pagedown":    {"PageDown", "PageDown", 34, ""},
	"space":       {" ", "Space", 32, " "},
	"contextmenu": {"ContextMenu", "ContextMenu", 93, ""},
}

// keyAliases maps common spellings to the names in namedKeys.
var keyAliases = map[string]string{
	"esc": "escape", "return": "enter", "del": "delete", "ins": "insert",
	"left": "arrowleft", "right": "arrowright", "up": "arrowup", "down": "arrowdown",
	"pgup": "pageup", "pgdn": "pagedown", " ": "space", "spacebar": "space",
}

// modifierKeys are the keys a chord holds down before the main key.
var modifierKeys = map[string]struct {
	def  keyDef
	mask int
}{
	"control": {keyDef{"Control", "ControlLeft", 17, ""}, cdp.ModCtrl},
	"shift":   {keyDef{"Shift", "ShiftLeft", 16, ""}, cdp.ModShift},
	"alt":     {keyDef{"Alt", "AltLeft", 18, ""}, cdp.ModAlt},
	"meta":    {keyDef{"Meta", "MetaLeft", 91, ""}, cdp.ModMeta},
}

var modifierAliases = map[string]string{
	"ctrl": "control", "option": "alt", "cmd": "meta", "command": "meta", "win": "meta", "super": "meta",
	"commandorcontrol": "", "cmdorctrl": "", "mod": "",
}

// punctuation lists the US-layout keys that type a symbol: the unshifted
// character, its shifted partner, the code and the virtual key code.
var punctuation = []struct {
	plain, shifted rune
	code           string
	vk             int
}{
	{';', ':', "Semicolon", 186}, {'=', '+', "Equal", 187}, {',', '<', "Comma", 188},
	{'-', '_', "Minus", 189}, {'.', '>', "Period", 190}, {'/', '?', "Slash", 191},
	{'`', '~', "Backquote", 192}, {'[', '{', "BracketLeft", 219}, {'\\', '|', "Backslash", 220},
	{']', '}', "BracketRight", 221}, {'\'', '"', "Quote", 222},
}

// shiftedDigits are the symbols on the digit row, in digit order 1..9, 0.
const shiftedDigits = "!@#$%^&*()"

// keyForRune returns the US-layout key that types r. Characters no key types,
// such as accented letters and emoji, are not found; callers insert those as text.
func keyForRune(r rune) (keyDef, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return keyDef{string(r), "Key" + string(r-'a'+'A'), int(r-'a') + 65, string(r)}, true
	case r >= 'A' && r <= 'Z':
		return keyDef{string(r), "Key" + string(r), int(r-'A') + 65, string(r)}, true
	case r >= '0' && r <= '9':
		return keyDef{string(r), "Digit" + string(r), int(r-'0') + 48, string(r)}, true
	case r == ' ':
		return namedKeys["space"], true
	case r == '\n' || r == '\r':
		return namedKeys["enter"], true
	case r == '\t':
		return namedKeys["tab"], true
	}
	if i := strings.IndexRune(shiftedDigits, r); i >= 0 {
		d := (i + 1) % 10
		return keyDef{string(r), fmt.Sprintf("Digit%d", d), 48 + d, string(r)}, true
	}
	for _, p := range punctuation {
		if r == p.plain || r == p.shifted {
			return keyDef{string(r), p.code, p.vk, string(r)}, true
		}
	}
	return keyDef{}, false
}

// lookupKey resolves a key name such as "Enter", "esc", "ArrowDown", "F5" or a
// single character such as "k".
func lookupKey(name string) (keyDef, bool) {
	if name == "" {
		return keyDef{}, false
	}
	lower := strings.ToLower(name)
	if alias, ok := keyAliases[lower]; ok {
		lower = alias
	}
	if def, ok := namedKeys[lower]; ok {
		return def, true
	}
	if len(lower) >= 2 && lower[0] == 'f' {
		n := 0
		for _, c := range lower[1:] {
			if c < '0' || c > '9' {
				n = 0
				break
			}
			n = n*10 + int(c-'0')
		}
		if n >= 1 && n <= 12 {
			return keyDef{fmt.Sprintf("F%d", n), fmt.Sprintf("F%d", n), 111 + n, ""}, true
		}
	}
	if r := []rune(name); len(r) == 1 {
		return keyForRune(r[0])
	}
	return keyDef{}, false
}

// chord is a key combination such as Control+Shift+K, ready to send.
type chord struct {
	held []heldKey // modifier keys, in the order they are pressed
	mods int
	main keyDef
}

// parseChord parses "Control+K", "Shift+Tab" or a single key name. A trailing
// plus names the plus key ("Control++"), and "+" alone is the plus key.
func parseChord(spec string) (chord, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return chord{}, fmt.Errorf("empty key")
	}
	mainName, rest := spec, ""
	switch {
	case spec == "+":
	case strings.HasSuffix(spec, "++"):
		mainName, rest = "+", spec[:len(spec)-2]
	default:
		if i := strings.LastIndex(spec, "+"); i >= 0 {
			mainName, rest = spec[i+1:], spec[:i]
			if mainName == "" {
				return chord{}, fmt.Errorf("key %q ends with a plus and no key", spec)
			}
		}
	}
	var c chord
	if rest != "" {
		for _, part := range strings.Split(rest, "+") {
			name := strings.ToLower(strings.TrimSpace(part))
			if alias, ok := modifierAliases[name]; ok {
				name = alias
				if name == "" { // platform shortcut key: Command on macOS, Control elsewhere
					name = "control"
					if runtime.GOOS == "darwin" {
						name = "meta"
					}
				}
			}
			m, ok := modifierKeys[name]
			if !ok {
				return chord{}, fmt.Errorf("unknown modifier %q in %q (use Control, Shift, Alt or Meta)", part, spec)
			}
			if c.mods&m.mask != 0 {
				continue
			}
			c.mods |= m.mask
			c.held = append(c.held, heldKey{m.def, m.mask})
		}
	}
	def, ok := lookupKey(mainName)
	if !ok {
		return chord{}, fmt.Errorf("unknown key %q in %q (try Enter, Tab, Escape, ArrowDown, F5 or a single character)", mainName, spec)
	}
	if r := []rune(def.key); c.mods != 0 && len(r) == 1 && unicode.IsLetter(r[0]) {
		// A held modifier decides the case: Control+K is the k key, Control+Shift+k the K key.
		if c.mods&cdp.ModShift != 0 {
			def, _ = keyForRune(unicode.ToUpper(r[0]))
		} else {
			def, _ = keyForRune(unicode.ToLower(r[0]))
		}
	}
	c.main = def
	return c, nil
}

// types reports whether pressing the chord types its character: a held
// Control, Alt or Meta turns the key into a shortcut.
func (c chord) types() bool {
	return c.main.text != "" && c.mods&(cdp.ModCtrl|cdp.ModAlt|cdp.ModMeta) == 0
}

// heldKey is a modifier key a chord holds down, with its modifier bit.
type heldKey struct {
	def  keyDef
	mask int
}
