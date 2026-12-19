package h

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type bindConfig struct {
	lazy       bool
	debounce   time.Duration
	transforms []func(string) string
}

// BindModifier customizes two-way input bindings created with BindValueWith,
// BindValueFnWith, or BindNumber.
type BindModifier func(*bindConfig)

// Trim strips leading and trailing whitespace via strings.TrimSpace before
// writing user input to the bound signal or setter.
func Trim() BindModifier {
	return func(c *bindConfig) {
		if c != nil {
			c.transforms = append(c.transforms, strings.TrimSpace)
		}
	}
}

// Lowercase normalizes user input with strings.ToLower before writing.
func Lowercase() BindModifier {
	return func(c *bindConfig) {
		if c != nil {
			c.transforms = append(c.transforms, strings.ToLower)
		}
	}
}

// Uppercase normalizes user input with strings.ToUpper before writing.
func Uppercase() BindModifier {
	return func(c *bindConfig) {
		if c != nil {
			c.transforms = append(c.transforms, strings.ToUpper)
		}
	}
}

// Lazy defers signal writes until the DOM "change" event instead of firing on
// every "input" event.
func Lazy() BindModifier {
	return func(c *bindConfig) {
		if c != nil {
			c.lazy = true
		}
	}
}

// DebounceBind coalesces rapid writes to the bound signal or setter so it is
// updated only after d has elapsed since the last edit. Any pending write is
// cancelled automatically when the owning rx.Owner disposes. On native builds
// the delayed write runs on a timer goroutine (rx.Debouncer), so a custom setter
// must be safe to call off the event goroutine; signal setters are.
func DebounceBind(d time.Duration) BindModifier {
	return func(c *bindConfig) {
		if c != nil && d > 0 {
			c.debounce = d
		}
	}
}

func resolveBindConfig(mods []BindModifier) bindConfig {
	var cfg bindConfig
	for _, mod := range mods {
		if mod != nil {
			mod(&cfg)
		}
	}
	return cfg
}

func applyBindTransforms(s string, transforms []func(string) string) string {
	for _, fn := range transforms {
		if fn != nil {
			s = fn(s)
		}
	}
	return s
}

// BindValueWith is BindValue with composable BindModifier options (Lazy,
// Debounce, Trim and custom transforms). It is a separate function so that a
// client that uses no modifier does not link the modifier code. With no
// modifiers it behaves exactly like BindValue. Returns nil if w is nil.
func BindValueWith(w rx.Writable[string], mods ...BindModifier) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
		return nil
	}
	if len(mods) == 0 {
		return BindValue(w)
	}
	return BindValueFnWith(w.Get, w.Set, mods...)
}

// BindValueFnWith creates a two-way controlled binding from an explicit getter
// and setter with composable BindModifier options. When no modifiers take
// effect, it delegates directly to BindValueFn. Returns nil if both get and set
// are nil.
func BindValueFnWith(get rx.Getter[string], set func(string), mods ...BindModifier) Item {
	if get == nil && set == nil {
		return nil
	}
	cfg := resolveBindConfig(mods)
	if !cfg.lazy && cfg.debounce <= 0 && len(cfg.transforms) == 0 {
		return BindValueFn(get, set)
	}

	var read func(view.TrackToken) string
	var peek func() string
	if get != nil {
		read = func(tok view.TrackToken) string { return get(toTrack(tok)) }
		peek = func() string { return get(rx.Untracked()) }
	}

	if set == nil {
		return view.BindValueItem{
			Read: read,
			Peek: peek,
		}
	}

	transforms := cfg.transforms
	applyWrite := func(raw string) {
		set(applyBindTransforms(raw, transforms))
	}

	if cfg.debounce <= 0 {
		if cfg.lazy {
			return Group(
				view.BindValueItem{Read: read, Peek: peek},
				OnChange(func(e Event) { applyWrite(e.Value()) }),
			)
		}
		return view.BindValueItem{
			Read:  read,
			Write: applyWrite,
			Peek:  peek,
		}
	}

	var (
		mu         sync.Mutex
		deb        *rx.Debouncer
		pending    string
		pendingSet bool
		disposed   bool
	)

	flushPending := func() {
		mu.Lock()
		if !pendingSet || disposed {
			mu.Unlock()
			return
		}
		val := pending
		pendingSet = false
		mu.Unlock()
		applyWrite(val)
	}

	mountInit := OnMount(func(ctx context.Context, _ *ElRef) {
		if ctx == nil {
			ctx = context.Background()
		}
		d := rx.NewDebouncer(ctx, cfg.debounce, flushPending)
		mu.Lock()
		if disposed {
			mu.Unlock()
			d.Cancel()
			return
		}
		deb = d
		shouldTrigger := pendingSet
		mu.Unlock()

		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(func() {
				mu.Lock()
				disposed = true
				pendingSet = false
				deb = nil
				mu.Unlock()
			})
		}
		if shouldTrigger {
			d.Trigger()
		}
	})

	debouncedWrite := func(raw string) {
		mu.Lock()
		if disposed {
			mu.Unlock()
			return
		}
		d := deb
		if d == nil {
			mu.Unlock()
			applyWrite(raw)
			return
		}
		pending = raw
		pendingSet = true
		mu.Unlock()
		d.Trigger()
	}

	if cfg.lazy {
		return Group(
			view.BindValueItem{Read: read, Peek: peek},
			OnChange(func(e Event) { debouncedWrite(e.Value()) }),
			mountInit,
		)
	}
	return Group(
		view.BindValueItem{Read: read, Write: debouncedWrite, Peek: peek},
		mountInit,
	)
}

func parseNumberInput(s string) (float64, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.HasSuffix(trimmed, ".") {
		return 0, false
	}
	return parseFloatInput(trimmed)
}

// BindNumber creates a two-way controlled floating-point binding for <input>
// backed by w with composable BindModifier options (such as Lazy and
// DebounceBind). Input text is trimmed and parsed cleanly so incomplete
// mid-typing values like "-" or "1." never clobber w, while programmatic
// updates to w sync back to the input value.
//
// Returns nil if w is nil.
func BindNumber(w rx.Writable[float64], mods ...BindModifier) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
		return nil
	}
	return BindValueFnWith(
		func(t *rx.Track) string {
			return strconv.FormatFloat(w.Get(t), 'f', -1, 64)
		},
		func(s string) {
			if v, ok := parseNumberInput(s); ok {
				w.Set(v)
			}
		},
		mods...,
	)
}
