package router

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const maxNavHistory = 20

// NavTiming captures timing metrics and bottleneck classification for a single
// navigation or route resolution.
type NavTiming struct {
	Path        string
	TotalMs     float64
	CodeLoadMs  float64
	DataLoadMs  float64
	RenderMs    float64
	PrefetchHit bool
	// Bottleneck is one of "instant", "data", "code", or "render".
	Bottleneck string
}

type navTimingState struct {
	// revSig uses *rx.Signal[int] (already instantiated by apps) rather than a
	// dedicated *rx.Signal[NavTiming] to avoid generic bloat in Wasm builds.
	revSig  *rx.Signal[int]
	rev     int
	last    NavTiming
	history []NavTiming
}

func (c *Context) ensureNavTimingLocked() *navTimingState {
	if c.navTiming == nil {
		c.navTiming = &navTimingState{
			revSig: rx.New(0),
		}
	}
	return c.navTiming
}

func classifyNavBottleneck(t NavTiming) string {
	if t.Bottleneck != "" {
		return t.Bottleneck
	}
	if t.CodeLoadMs <= 0 && t.DataLoadMs <= 0 && t.RenderMs <= 0 {
		if t.PrefetchHit || t.TotalMs < 16 {
			return "instant"
		}
		return "render"
	}
	if t.PrefetchHit && t.TotalMs < 16 && t.CodeLoadMs < 8 && t.DataLoadMs < 8 {
		return "instant"
	}
	if t.DataLoadMs >= t.CodeLoadMs && t.DataLoadMs >= t.RenderMs {
		return "data"
	}
	if t.CodeLoadMs >= t.RenderMs {
		return "code"
	}
	return "render"
}

// RecordNavTiming appends timing to rc's bounded navigation history (last 20
// entries) and updates the reactive LastNavTiming signal.
func RecordNavTiming(rc *Context, timing NavTiming) {
	if rc == nil {
		return
	}
	rc = rc.target()
	if rc == nil {
		return
	}
	timing.Bottleneck = classifyNavBottleneck(timing)

	rc.mu.Lock()
	st := rc.ensureNavTimingLocked()
	st.last = timing
	if len(st.history) >= maxNavHistory {
		copy(st.history, st.history[1:])
		st.history[len(st.history)-1] = timing
	} else {
		st.history = append(st.history, timing)
	}
	st.rev++
	nextRev := st.rev
	sig := st.revSig
	rc.mu.Unlock()

	sig.Set(nextRev)
}

// LastNavTiming returns the most recently recorded NavTiming on rc, tracking
// reactive dependencies when t != nil.
func LastNavTiming(rc *Context, t *rx.Track) NavTiming {
	if rc == nil {
		return NavTiming{}
	}
	rc = rc.target()
	if rc == nil {
		return NavTiming{}
	}
	rc.mu.Lock()
	st := rc.ensureNavTimingLocked()
	sig := st.revSig
	rc.mu.Unlock()

	_ = sig.Get(t)

	rc.mu.Lock()
	last := st.last
	rc.mu.Unlock()
	return last
}

// NavHistory returns a copy of up to the last 20 recorded NavTiming entries on
// rc in chronological order (oldest first, newest last).
func NavHistory(rc *Context) []NavTiming {
	if rc == nil {
		return nil
	}
	rc = rc.target()
	if rc == nil {
		return nil
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.navTiming == nil || len(rc.navTiming.history) == 0 {
		return nil
	}
	out := make([]NavTiming, len(rc.navTiming.history))
	copy(out, rc.navTiming.history)
	return out
}

func (c *Context) addDataLoadDuration(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.dataLoadNanos.Add(int64(d))
}

func (c *Context) takeDataLoadMs() float64 {
	if c == nil {
		return 0
	}
	ns := c.dataLoadNanos.Swap(0)
	if ns <= 0 {
		return 0
	}
	return float64(ns) / float64(time.Millisecond)
}

func (c *Context) markPrefetchHit() {
	if c == nil {
		return
	}
	c.prefetchHit.Store(true)
}

func (c *Context) takePrefetchHit() bool {
	if c == nil {
		return false
	}
	return c.prefetchHit.Swap(false)
}

// PrefetchOnViewport returns an h.Item that triggers Prefetch(ctx, path) when
// the element mounts (for immediate viewport warming) and also attaches
// PrefetchOnIntent for hover/focus warming. Built directly on router.Prefetch
// and router.PrefetchOnIntent with zero additional Wasm package dependencies.
func PrefetchOnViewport(ctx context.Context, path string) h.Item {
	if path == "" || isExternalHref(path) {
		return h.Group()
	}
	return h.Group(
		PrefetchOnIntent(ctx, path),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			prefCtx := mountCtx
			if From(prefCtx) == nil {
				prefCtx = ctx
			}
			dispatchNav(func() {
				Prefetch(prefCtx, path)
			})
		}),
	)
}

// WithAppShell associates a cached layout app shell with a route or layout
// group so the shell chrome stays rendered immediately around route content
// (including loading, error, and scoped not-found slots).
func WithAppShell(shell func(ctx context.Context, rc *Context, outlet h.Node) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if shell != nil {
			c.appShell = shell
		}
	})
}
