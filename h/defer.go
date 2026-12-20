package h

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DeferTrigger selects when a Defer block transitions from its placeholder to
// loading and rendering its deferred content.
type DeferTrigger uint8

const (
	// DeferOnViewport triggers when the defer container enters the browser
	// viewport via IntersectionObserver. This is the zero-value default.
	DeferOnViewport DeferTrigger = iota
	// DeferImmediate triggers immediately upon client mount (still renders
	// Placeholder during SSR).
	DeferImmediate
	// DeferOnIdle triggers when the browser becomes idle via
	// requestIdleCallback (falling back to setTimeout(0)).
	DeferOnIdle
	// DeferOnInteraction triggers on the first click or focus event on the
	// defer container.
	DeferOnInteraction
	// DeferOnHover triggers on the first mouseenter event on the defer
	// container.
	DeferOnHover
	// DeferOnTimer triggers after DeferOptions.Delay elapses post-mount.
	DeferOnTimer
	// DeferWhen triggers reactively when DeferOptions.When becomes true.
	DeferWhen
)

// DeferOptions configures an in-page lazy Defer block.
type DeferOptions struct {
	// Trigger selects the activation strategy (default DeferOnViewport).
	Trigger DeferTrigger
	// Delay specifies how long to wait after mount when Trigger is DeferOnTimer.
	Delay time.Duration
	// When specifies the reactive predicate watched when Trigger is DeferWhen.
	When rx.Getter[bool]
	// Placeholder is rendered before the trigger fires, and always during SSR.
	Placeholder Node
	// Loading is optionally rendered while Load is running after triggering.
	// When nil, Placeholder remains visible during loading.
	Loading Node
	// MinLoading enforces a minimum visible duration for Loading to avoid
	// flicker on fast async loads.
	MinLoading time.Duration
	// Load is an optional asynchronous prefetch/loader run after triggering and
	// before mounting render(ctx).
	Load func(ctx context.Context) error
	// Error optionally renders a fallback node if Load returns a non-nil error.
	Error func(err error) Node
	// ContainerAttrs are optional attributes/items attached to the outer wrapper <div>.
	ContainerAttrs []Item
}

type deferState uint8

const (
	deferPlaceholder deferState = iota
	deferLoading
	deferReady
	deferError
)

// Defer renders an Angular @defer-style in-page lazy block wrapped in a <div>.
//
// During SSR, OnMount hooks do not execute and event handlers are omitted, so
// Defer always renders opts.Placeholder cleanly without starting timers,
// observers, watchers, or async loaders.
//
// On client mount (or hydration), the configured trigger activates at most once
// and tears down all observers, timers, callbacks, and in-flight Load contexts
// when the owning rx.Owner disposes or ctx cancels.
func Defer(ctx context.Context, opts DeferOptions, render func(ctx context.Context) Node) Node {
	if ctx == nil {
		ctx = context.Background()
	}

	state := rx.New(deferPlaceholder)

	var (
		mu             sync.Mutex
		activeCtx      = ctx
		triggered      bool
		disposed       bool
		cleanupAdded   bool
		loadErr        error
		triggerCleanup []func()
		loadCancel     context.CancelFunc
	)

	addCleanup := func(fn func()) {
		if fn == nil {
			return
		}
		mu.Lock()
		if disposed {
			mu.Unlock()
			fn()
			return
		}
		triggerCleanup = append(triggerCleanup, fn)
		mu.Unlock()
	}

	dispose := func() {
		mu.Lock()
		if disposed {
			mu.Unlock()
			return
		}
		disposed = true
		fns := triggerCleanup
		triggerCleanup = nil
		lc := loadCancel
		loadCancel = nil
		mu.Unlock()

		for i := len(fns) - 1; i >= 0; i-- {
			fns[i]()
		}
		if lc != nil {
			lc()
		}
	}

	registerOwnerCleanup := func(c context.Context) {
		mu.Lock()
		if cleanupAdded {
			mu.Unlock()
			return
		}
		cleanupAdded = true
		mu.Unlock()

		if owner, ok := rx.OwnerFromContext(c); ok && owner != nil {
			if owner.Disposed() {
				dispose()
				return
			}
			owner.OnCleanup(dispose)
		}
		if c.Done() != nil {
			if c.Err() != nil {
				dispose()
				return
			}
			stop := context.AfterFunc(c, dispose)
			addCleanup(func() { stop() })
		}
	}

	isDone := func() bool {
		mu.Lock()
		d := triggered || disposed
		mu.Unlock()
		return d
	}

	trigger := func() {
		mu.Lock()
		if triggered || disposed {
			mu.Unlock()
			return
		}
		curCtx := activeCtx
		if curCtx == nil {
			curCtx = context.Background()
		}
		if curCtx.Err() != nil {
			mu.Unlock()
			dispose()
			return
		}
		if owner, ok := rx.OwnerFromContext(curCtx); ok && owner != nil && owner.Disposed() {
			mu.Unlock()
			dispose()
			return
		}
		triggered = true
		fns := triggerCleanup
		triggerCleanup = nil
		mu.Unlock()

		for i := len(fns) - 1; i >= 0; i-- {
			fns[i]()
		}

		if opts.Load == nil {
			state.Set(deferReady)
			return
		}

		loadCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(curCtx))
		mu.Lock()
		if disposed {
			mu.Unlock()
			cancel()
			return
		}
		loadCancel = cancel
		mu.Unlock()

		state.Set(deferLoading)

		var start time.Time
		if opts.MinLoading > 0 {
			start = time.Now()
		}

		loadFn := opts.Load
		go func() {
			err := runDeferLoad(loadCtx, false, loadFn)

			finish := func() {
				mu.Lock()
				if disposed || loadCtx.Err() != nil {
					if loadCancel != nil {
						lc := loadCancel
						loadCancel = nil
						mu.Unlock()
						lc()
						return
					}
					mu.Unlock()
					return
				}
				lc := loadCancel
				loadCancel = nil
				if err != nil {
					loadErr = err
					mu.Unlock()
					state.Set(deferError)
				} else {
					mu.Unlock()
					state.Set(deferReady)
				}
				if lc != nil {
					lc()
				}
			}

			if opts.MinLoading > 0 {
				if remaining := opts.MinLoading - time.Since(start); remaining > 0 {
					rx.Timeout(loadCtx, remaining, finish)
					return
				}
			}
			finish()
		}()
	}

	placeholderNode := opts.Placeholder
	if placeholderNode == nil {
		placeholderNode = None()
	}
	loadingNode := opts.Loading
	if loadingNode == nil {
		loadingNode = placeholderNode
	}

	body := Switch(
		state.Get,
		Case(deferPlaceholder, func(_ context.Context) Node {
			return placeholderNode
		}),
		Case(deferLoading, func(_ context.Context) Node {
			return loadingNode
		}),
		Case(deferReady, func(branchCtx context.Context) Node {
			if render == nil {
				return None()
			}
			return render(branchCtx)
		}),
		Case(deferError, func(_ context.Context) Node {
			if opts.Error == nil {
				return None()
			}
			mu.Lock()
			err := loadErr
			mu.Unlock()
			return opts.Error(err)
		}),
	)

	items := make([]Item, 0, len(opts.ContainerAttrs)+4)
	items = append(items, opts.ContainerAttrs...)

	switch opts.Trigger {
	case DeferOnInteraction:
		items = append(items,
			OnClick(func(_ Event) { trigger() }),
			OnFocus(func(_ Event) { trigger() }),
		)
	case DeferOnHover:
		items = append(items,
			OnMouseEnter(func(_ Event) { trigger() }),
		)
	}

	items = append(items, OnMount(func(mountCtx context.Context, el *ElRef) {
		if mountCtx == nil {
			mountCtx = ctx
		}
		mu.Lock()
		activeCtx = mountCtx
		mu.Unlock()

		registerOwnerCleanup(mountCtx)
		if isDone() {
			return
		}

		switch opts.Trigger {
		case DeferImmediate:
			trigger()
		case DeferOnViewport:
			addCleanup(observeDeferViewport(mountCtx, el, trigger))
		case DeferOnIdle:
			addCleanup(scheduleDeferIdle(mountCtx, trigger))
		case DeferOnTimer:
			addCleanup(rx.Timeout(mountCtx, opts.Delay, trigger))
		case DeferWhen:
			if opts.When == nil {
				return
			}
			rx.WatchSync(mountCtx, func(t *rx.Track) {
				if isDone() {
					return
				}
				if opts.When(t) {
					trigger()
				}
			})
		case DeferOnInteraction, DeferOnHover:
			// Triggered by event listeners attached to the wrapper <div>.
		default:
			addCleanup(observeDeferViewport(mountCtx, el, trigger))
		}
	}))

	items = append(items, body)
	return Div(items...)
}

// runDeferLoad calls fn, the Options.Load callback or a viewport or idle
// callback of the browser event loop, and converts a panic into a coded
// FW-CONC-PANIC error. Load runs on a bare goroutine with no app.Go wrapper, so
// without this a panic would end the Go runtime on js/wasm and crash the test
// process natively. The error then takes the same Error-fallback path as a
// returned load error. When report is true the error is also sent to the
// rx.Owner of ctx, for callbacks that have no caller to return it to.
func runDeferLoad(ctx context.Context, report bool, load func(context.Context) error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			var cause error
			if e, ok := rec.(error); ok {
				cause = e
			}
			err = errcode.New(errcode.ConcPanic, "panic in h.Defer callback", cause)
			if owner, ok := rx.OwnerFromContext(ctx); ok && report && owner != nil {
				owner.ReportError(err)
			}
		}
	}()
	return load(ctx)
}
