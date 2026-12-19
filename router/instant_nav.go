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
	if st, ok := c.navTiming.(*navTimingState); ok && st != nil {
		return st
	}
	st := &navTimingState{
		revSig: rx.New(0),
	}
	c.navTiming = st
	c.onNavRecord = c.flushNavTiming
	return st
}

func (c *Context) flushRawNavLocked(st *navTimingState) bool {
	if len(c.rawNavs) == 0 {
		return false
	}
	const nsPerMs = float64(time.Millisecond)
	for _, r := range c.rawNavs {
		t := NavTiming{
			Path:        r.path,
			TotalMs:     float64(r.totalNs) / nsPerMs,
			DataLoadMs:  float64(r.dataNs) / nsPerMs,
			RenderMs:    float64(r.renderNs) / nsPerMs,
			PrefetchHit: r.prefetchHit,
		}
		if r.instantHint {
			t.Bottleneck = "instant"
		}
		t.Bottleneck = classifyNavBottleneck(t)
		st.last = t
		if len(st.history) >= maxNavHistory {
			copy(st.history, st.history[1:])
			st.history[len(st.history)-1] = t
		} else {
			st.history = append(st.history, t)
		}
		st.rev++
	}
	c.rawNavs = c.rawNavs[:0]
	return true
}

func (c *Context) flushNavTiming() {
	c.mu.Lock()
	st, ok := c.navTiming.(*navTimingState)
	if !ok || st == nil || len(c.rawNavs) == 0 {
		c.mu.Unlock()
		return
	}
	changed := c.flushRawNavLocked(st)
	nextRev := st.rev
	sig := st.revSig
	c.mu.Unlock()
	if changed {
		sig.Set(nextRev)
	}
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
	rc.flushRawNavLocked(st)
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
	rc.flushRawNavLocked(st)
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
	if rc.navTiming == nil && len(rc.rawNavs) == 0 {
		return nil
	}
	st := rc.ensureNavTimingLocked()
	rc.flushRawNavLocked(st)
	if len(st.history) == 0 {
		return nil
	}
	out := make([]NavTiming, len(st.history))
	copy(out, st.history)
	return out
}

func (c *Context) addDataLoadDuration(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.dataLoadNanos.Add(int64(d))
}

func (c *Context) markPrefetchHit() {
	if c == nil {
		return
	}
	c.prefetchHit.Store(true)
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
			ec := ensureRouteExtCfg(c)
			ec.wrapSpec = mergeWrapSpecs(ec.wrapSpec, &routeWrapConfig{appShell: shell})
		}
	})
}
