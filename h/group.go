package h

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Group bundles multiple Items (attributes, styles, event handlers, refs, or
// child nodes) into a single composable Item that element builders flatten
// automatically. Group is the canonical bundling helper; Items is a deprecated
// alias with identical behavior.
func Group(items ...Item) Item {
	flat := compactItems(items)
	if len(flat) == 0 {
		return nil
	}
	if len(flat) == 1 {
		return flat[0]
	}
	return view.ItemGroup{Items: flat}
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

// shortcutTimers owns the delayed invocation state of one debounced or
// throttled Shortcut. Delayed callbacks are scheduled through rx.Debouncer and
// rx.After, which stop on disposal of the Owner carried by the mount context
// and re-check disposal on the timer goroutine, so a pending callback never
// runs the user handler against a disposed component. Until bind delivers the
// mount context (for example when the handler is driven directly in a unit
// test) timers fall back to context.Background and are unowned.
type shortcutTimers struct {
	fn       func(Event)
	debounce time.Duration
	throttle time.Duration

	mu        sync.Mutex
	ctx       context.Context
	deb       *rx.Debouncer
	pending   Event
	lastRun   time.Time
	throttled bool
}

func (s *shortcutTimers) timerCtx() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

// bind scopes the timers to the Owner in ctx. Work already pending on an
// unowned debouncer is moved onto an owned one.
func (s *shortcutTimers) bind(ctx context.Context) {
	if ctx == nil {
		return
	}
	s.mu.Lock()
	s.ctx = ctx
	old := s.deb
	s.deb = nil
	var d *rx.Debouncer
	retrigger := false
	if old != nil {
		retrigger = old.Pending()
		d = rx.NewDebouncer(ctx, s.debounce, s.flushDebounce)
		s.deb = d
	}
	s.mu.Unlock()
	if old != nil {
		old.Cancel()
		if retrigger {
			d.Trigger()
		}
	}
}

func (s *shortcutTimers) flushDebounce() {
	s.mu.Lock()
	e := s.pending
	s.pending = Event{}
	s.mu.Unlock()
	s.fn(e)
}

func (s *shortcutTimers) invokeDebounced(e Event) {
	s.mu.Lock()
	s.pending = e
	if s.deb == nil {
		s.deb = rx.NewDebouncer(s.timerCtx(), s.debounce, s.flushDebounce)
	}
	d := s.deb
	s.mu.Unlock()
	d.Trigger()
}

func (s *shortcutTimers) invokeThrottled(e Event) {
	now := time.Now()
	s.mu.Lock()
	if !s.throttled && (s.lastRun.IsZero() || now.Sub(s.lastRun) >= s.throttle) {
		s.lastRun = now
		s.mu.Unlock()
		s.fn(e)
		return
	}
	s.pending = e
	if s.throttled {
		s.mu.Unlock()
		return
	}
	s.throttled = true
	rem := s.throttle - now.Sub(s.lastRun)
	if rem < 0 {
		rem = s.throttle
	}
	ctx := s.timerCtx()
	s.mu.Unlock()
	rx.After(ctx, rem, s.flushThrottle)
}

func (s *shortcutTimers) flushThrottle() {
	s.mu.Lock()
	s.throttled = false
	ev := s.pending
	s.pending = Event{}
	s.lastRun = time.Now()
	s.mu.Unlock()
	s.fn(ev)
}

// wrapShortcutInvoker returns the invoker for fn and, when debounce or
// throttle is set, the timers that must be bound to the mount Owner.
func wrapShortcutInvoker(fn func(Event), debounce, throttle time.Duration) (func(Event), *shortcutTimers) {
	switch {
	case debounce > 0:
		s := &shortcutTimers{fn: fn, debounce: debounce}
		return s.invokeDebounced, s
	case throttle > 0:
		s := &shortcutTimers{fn: fn, throttle: throttle}
		return s.invokeThrottled, s
	}
	return fn, nil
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
// enclosing element's reactive Owner disposes, and so does any pending
// debounced or throttled trailing invocation: it is cancelled and never runs
// the handler after disposal. With SkipEditable, a match whose target is an
// input, textarea, select or contenteditable node is ignored before any of
// that happens. With Debounce or Throttle the returned Item is a
// group holding the listener and a mount hook.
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
	skipEditable := cfg.skipEditable
	invokeFn, timers := wrapShortcutInvoker(fn, cfg.debounce, cfg.throttle)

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

	listener := OnDocument("keydown", func(e Event) {
		if e.IsComposing() {
			return
		}
		if !chord.matches(e) {
			return
		}
		if skipEditable && e.TargetEditable() {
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
	if timers == nil {
		return listener
	}
	// The mount hook hands the element's Owner to the timers so delayed
	// invocations stop when the component is disposed.
	return Group(listener, view.MountHook{
		Fn: func(ctx context.Context, _ view.ElementHandle) { timers.bind(ctx) },
	})
}
