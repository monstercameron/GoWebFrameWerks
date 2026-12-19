package h

import (
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Group bundles multiple Items (attributes, styles, event handlers, refs, or
// child nodes) into a single composable Item that element builders flatten
// automatically.
func Group(items ...Item) Item {
	return Items(items...)
}

type shortcutChord struct {
	key         string
	wantMod     bool
	wantCtrl    bool
	wantMeta    bool
	wantShift   bool
	wantAlt     bool
	ignoreShift bool
}

func isPrintableSymbolKey(key string) bool {
	r, size := utf8.DecodeRuneInString(key)
	if size == 0 || size != len(key) || r == utf8.RuneError {
		return false
	}
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

func parseShortcutChord(combo string) (shortcutChord, bool) {
	s := strings.TrimSpace(combo)
	if s == "" {
		return shortcutChord{}, false
	}

	var parts []string
	var rawKey string
	if s == "+" {
		rawKey = "+"
	} else {
		split := strings.Split(s, "+")
		if len(split) >= 3 && strings.TrimSpace(split[len(split)-1]) == "" && strings.TrimSpace(split[len(split)-2]) == "" {
			// Trailing separator "+" followed by literal "+" key (e.g. "Ctrl++" or "Ctrl + +").
			// Keeping split[:len(split)-2] as modifier parts ensures malformed inputs
			// such as "++" or "Ctrl+++" are still rejected by the empty-modifier check.
			rawKey = "+"
			parts = split[:len(split)-2]
		} else {
			rawKey = strings.TrimSpace(split[len(split)-1])
			parts = split[:len(split)-1]
		}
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

	// Printable non-letter symbol/punctuation keys (such as "?", "+", "!", "/")
	// often require holding Shift on physical keyboards; ignore Shift unless
	// the combo explicitly specifies Shift.
	if !chord.wantShift && isPrintableSymbolKey(chord.key) {
		chord.ignoreShift = true
	}

	return chord, true
}

func (c shortcutChord) matches(e Event) bool {
	if e.AltKey() != c.wantAlt {
		return false
	}
	if c.wantShift {
		if !e.ShiftKey() {
			return false
		}
	} else if e.ShiftKey() && !c.ignoreShift {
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

func wrapShortcutInvoker(fn func(Event), debounce, throttle time.Duration) func(Event) {
	if debounce > 0 {
		var (
			mu    sync.Mutex
			timer *time.Timer
		)
		return func(e Event) {
			mu.Lock()
			if timer != nil {
				timer.Stop()
			}
			timer = time.AfterFunc(debounce, func() {
				fn(e)
			})
			mu.Unlock()
		}
	}
	if throttle > 0 {
		var (
			mu        sync.Mutex
			lastRun   time.Time
			throttled bool
			pending   Event
		)
		return func(e Event) {
			now := time.Now()
			mu.Lock()
			if !throttled && (lastRun.IsZero() || now.Sub(lastRun) >= throttle) {
				lastRun = now
				mu.Unlock()
				fn(e)
				return
			}
			pending = e
			if !throttled {
				throttled = true
				rem := throttle - now.Sub(lastRun)
				if rem < 0 {
					rem = throttle
				}
				time.AfterFunc(rem, func() {
					mu.Lock()
					throttled = false
					ev := pending
					lastRun = time.Now()
					mu.Unlock()
					fn(ev)
				})
			}
			mu.Unlock()
		}
	}
	return fn
}

// Shortcut registers a document-level keyboard shortcut listener for combo
// (such as "Mod+S", "Ctrl+Shift+K", "Alt+Enter", "Escape", "Mod+Shift+Z",
// "?", "Mod++", or "Meta+/").
//
// "Mod" matches Ctrl on Windows/Linux and Meta/Command on macOS. Explicit
// modifiers ("Ctrl", "Meta"/"Cmd", "Shift", "Alt") require exact matches so
// "Mod+S" does not match "Mod+Shift+S". For printable non-letter symbol keys
// (such as "?", "+", "!", "/"), Shift is ignored unless explicitly included in
// combo so shifted punctuation keys work across keyboard layouts.
//
// Events firing during IME composition (e.IsComposing()) are ignored. When a
// keydown event matches combo, e.PreventDefault() is called synchronously in
// the event tick before invoking fn(e) unless AllowDefault() is passed in opts
// (even when Debounce or Throttle is configured, so browser defaults like
// Ctrl+S Save never leak). The listener is automatically removed when the
// enclosing element's reactive Owner disposes.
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
	invokeFn := wrapShortcutInvoker(fn, cfg.debounce, cfg.throttle)

	// Forward only Capture/Passive to OnDocument so Prevent, Stop, Debounce,
	// and Throttle apply exclusively to matching shortcut keydowns and
	// PreventDefault always runs synchronously in the browser event tick.
	var docOpts []EventOption
	if cfg.capture {
		docOpts = append(docOpts, Capture())
	}
	if cfg.passive {
		docOpts = append(docOpts, Passive())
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
		invokeFn(e)
	}, docOpts...)
}
