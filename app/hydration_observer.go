package app

import (
	"sync"
	"sync/atomic"
	"time"
)

// HydrationFallbackEvent captures structured telemetry when client hydration
// encounters an SSR/client DOM mismatch and falls back to client rendering.
// Unlike dev-only diagnostics, this hook runs in both development and
// production builds.
type HydrationFallbackEvent struct {
	Path      string
	NodePath  string
	Expected  string
	Actual    string
	Reason    string
	Timestamp time.Time
}

var (
	hydrationFallbackActive atomic.Bool
	hydrationFallbackMu     sync.RWMutex
	hydrationFallbackHook   func(HydrationFallbackEvent)
	hydrationFallbackSeq    uint64
)

// SetHydrationFallbackObserver installs a process-wide production observer
// invoked whenever client hydration falls back to CSR mount (either at the
// root or within a scoped Cond/Switch/For/Portal/Await/Suspense subtree).
//
// Passing nil clears the active observer. The returned restore function is
// safe to call multiple times and restores the previously registered observer
// if no newer observer has replaced it.
func SetHydrationFallbackObserver(fn func(HydrationFallbackEvent)) (restore func()) {
	hydrationFallbackMu.Lock()
	prev := hydrationFallbackHook
	hydrationFallbackSeq++
	mySeq := hydrationFallbackSeq
	hydrationFallbackHook = fn
	hydrationFallbackActive.Store(fn != nil)
	hydrationFallbackMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			hydrationFallbackMu.Lock()
			if hydrationFallbackSeq == mySeq {
				hydrationFallbackHook = prev
				hydrationFallbackActive.Store(prev != nil)
			}
			hydrationFallbackMu.Unlock()
		})
	}
}

func hasHydrationFallbackObserver() bool {
	return hydrationFallbackActive.Load()
}

// ReportHydrationFallback emits ev to the registered hydration fallback
// observer, if any. When no observer is registered, it returns immediately
// with zero allocations and without acquiring any lock.
func ReportHydrationFallback(ev HydrationFallbackEvent) {
	if !hydrationFallbackActive.Load() {
		return
	}

	hydrationFallbackMu.RLock()
	fn := hydrationFallbackHook
	hydrationFallbackMu.RUnlock()
	if fn == nil {
		return
	}

	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}

	defer func() {
		_ = recover()
	}()
	fn(ev)
}
