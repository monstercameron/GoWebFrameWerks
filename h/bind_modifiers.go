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
// BindValueToWith, or BindNumber.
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

// BindValueWith creates a two-way controlled binding for <input>/<textarea>
// backed by sig with composable BindModifier options. When no modifiers are
// supplied, it delegates directly to BindValue. Returns nil if sig is nil.
func BindValueWith(sig *rx.Signal[string], mods ...BindModifier) Item {
	if sig == nil {
		return nil
	}
	if len(mods) == 0 {
		return BindValue(sig)
	}
	return BindValueToWith(sig.Get, sig.Set, mods...)
}

// BindValueToWith creates a two-way controlled binding from an explicit getter
// and setter with composable BindModifier options. When no modifiers take
// effect, it delegates directly to BindValueFn. Returns nil if both getter
// and setter are nil.
func BindValueToWith(getter rx.Getter[string], setter func(string), mods ...BindModifier) Item {
	if getter == nil && setter == nil {
		return nil
	}
	cfg := resolveBindConfig(mods)
	if !cfg.lazy && cfg.debounce <= 0 && len(cfg.transforms) == 0 {
		return BindValueFn(getter, setter)
	}

	var read func(view.TrackToken) string
	var peek func() string
	if getter != nil {
		read = func(tok view.TrackToken) string { return getter(toTrack(tok)) }
		peek = func() string { return getter(rx.Untracked()) }
	}

	if setter == nil {
		return view.BindValueItem{
			Read: read,
			Peek: peek,
		}
	}

	transforms := cfg.transforms
	applyWrite := func(raw string) {
		setter(applyBindTransforms(raw, transforms))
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
// backed by sig with composable BindModifier options (such as Lazy and
// DebounceBind). Input text is trimmed and parsed cleanly so incomplete
// mid-typing values like "-" or "1." never clobber sig, while programmatic
// updates to sig sync back to the input value.
//
// Returns nil if sig is nil.
func BindNumber(sig *rx.Signal[float64], mods ...BindModifier) Item {
	if sig == nil {
		return nil
	}
	return BindValueToWith(
		func(t *rx.Track) string {
			return strconv.FormatFloat(sig.Get(t), 'f', -1, 64)
		},
		func(s string) {
			if v, ok := parseNumberInput(s); ok {
				sig.Set(v)
			}
		},
		mods...,
	)
}
