package h

import "strings"

// Group bundles multiple Items (attributes, styles, event handlers, refs, or
// child nodes) into a single composable Item that element builders flatten
// automatically.
func Group(items ...Item) Item {
	return Items(items...)
}

type shortcutChord struct {
	key       string
	wantMod   bool
	wantCtrl  bool
	wantMeta  bool
	wantShift bool
	wantAlt   bool
}

func parseShortcutChord(combo string) (shortcutChord, bool) {
	s := strings.TrimSpace(combo)
	if s == "" {
		return shortcutChord{}, false
	}

	var parts []string
	var rawKey string
	switch {
	case s == "+":
		rawKey = "+"
	case strings.HasSuffix(s, "++"):
		rawKey = "+"
		prefix := strings.TrimSpace(s[:len(s)-2])
		if prefix != "" {
			parts = strings.Split(prefix, "+")
		}
	default:
		split := strings.Split(s, "+")
		if len(split) == 0 {
			return shortcutChord{}, false
		}
		rawKey = strings.TrimSpace(split[len(split)-1])
		parts = split[:len(split)-1]
	}

	if rawKey == "" {
		return shortcutChord{}, false
	}

	var chord shortcutChord
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			return shortcutChord{}, false
		}
		switch tok {
		case "mod":
			chord.wantMod = true
		case "ctrl", "control":
			chord.wantCtrl = true
		case "meta", "cmd", "command":
			chord.wantMeta = true
		case "shift":
			chord.wantShift = true
		case "alt", "option", "opt":
			chord.wantAlt = true
		default:
			return shortcutChord{}, false
		}
	}

	keyLower := strings.ToLower(rawKey)
	switch keyLower {
	case "mod", "ctrl", "control", "meta", "cmd", "command", "shift", "alt", "option", "opt":
		// Reject modifier-only chords with no primary key.
		return shortcutChord{}, false
	case "esc":
		chord.key = "escape"
	case "return":
		chord.key = "enter"
	case "space", "spacebar":
		chord.key = " "
	case "plus":
		chord.key = "+"
	default:
		chord.key = rawKey
	}
	return chord, true
}

func (c shortcutChord) matches(e Event) bool {
	if e.ShiftKey() != c.wantShift || e.AltKey() != c.wantAlt {
		return false
	}
	if c.wantMod {
		if !e.CtrlKey() && !e.MetaKey() {
			return false
		}
		if c.wantCtrl && !e.CtrlKey() {
			return false
		}
		if c.wantMeta && !e.MetaKey() {
			return false
		}
	} else {
		if e.CtrlKey() != c.wantCtrl || e.MetaKey() != c.wantMeta {
			return false
		}
	}

	evKey := e.Key()
	if c.key == " " {
		return evKey == " " || strings.EqualFold(evKey, "spacebar") || strings.EqualFold(e.Code(), "space")
	}
	return strings.EqualFold(evKey, c.key)
}

// Shortcut registers a document-level keyboard shortcut listener for combo
// (such as "Mod+S", "Ctrl+Shift+K", "Alt+Enter", "Escape", "Mod+Shift+Z", or
// "Meta+/").
//
// "Mod" matches Ctrl on Windows/Linux and Meta/Command on macOS. Explicit
// modifiers ("Ctrl", "Meta"/"Cmd", "Shift", "Alt") require exact matches so
// "Mod+S" does not match "Mod+Shift+S".
//
// Events firing during IME composition (e.IsComposing()) are ignored. When a
// keydown event matches combo, e.PreventDefault() is called automatically
// before fn(e) unless AllowDefault() is passed in opts. The listener is
// automatically removed when the enclosing element's reactive Owner disposes.
func Shortcut(combo string, fn func(Event), opts ...EventOption) Item {
	if fn == nil {
		return nil
	}
	chord, ok := parseShortcutChord(combo)
	if !ok {
		return nil
	}

	var cfg eventConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyEvent(&cfg)
		}
	}

	allowDefault := cfg.allowDefault
	stopOnMatch := cfg.stop

	// Forward only listener-level options to OnDocument so Prevent/Stop apply
	// exclusively to matching shortcut keydowns rather than all document keys.
	var docOpts []EventOption
	if cfg.capture {
		docOpts = append(docOpts, Capture())
	}
	if cfg.passive {
		docOpts = append(docOpts, Passive())
	}
	if cfg.debounce > 0 {
		docOpts = append(docOpts, Debounce(cfg.debounce))
	}
	if cfg.throttle > 0 {
		docOpts = append(docOpts, Throttle(cfg.throttle))
	}

	return OnDocument("keydown", func(e Event) {
		if e.IsComposing() {
			return
		}
		if !chord.matches(e) {
			return
		}
		if !allowDefault {
			e.PreventDefault()
		}
		if stopOnMatch {
			e.StopPropagation()
		}
		fn(e)
	}, docOpts...)
}
