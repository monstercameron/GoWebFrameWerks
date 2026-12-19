package app

import (
	"context"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	// DefaultUpdateStorageKey is the sessionStorage / HandoffStore key used to
	// persist unsaved tab state across a version-update reload.
	DefaultUpdateStorageKey = "fw:update-state"

	// DefaultUpdateMessage is the default accessible status message displayed in
	// the built-in update banner.
	DefaultUpdateMessage = "Update available — Reload"
)

// BuildUpdateInfo describes a detected client/server build version mismatch.
// It is an alias for internal/buildskew.Info and is identical to rpc.BuildUpdateInfo,
// keeping app's js/wasm binary free of encoding/json and reflect.
type BuildUpdateInfo = buildskew.Info

// UpdatePromptOptions configures EnableUpdatePrompt.
type UpdatePromptOptions struct {
	// SaveState returns key-value state to persist via router.WriteHandoff
	// (window.sessionStorage on js/wasm) before reloading.
	SaveState func() map[string]string

	// StorageKey overrides the storage key used for saved state.
	// Defaults to DefaultUpdateStorageKey.
	StorageKey string

	// Message overrides the update prompt banner text.
	// Defaults to DefaultUpdateMessage.
	Message string

	// AutoReloadAfterMax schedules a jittered automatic reload within
	// [0, ReloadMaxSeconds] when the server returns X-FW-Reload-Max even on
	// non-426 responses. Required (426) responses always schedule a reload.
	AutoReloadAfterMax bool

	// OnUpdate is invoked before dispatching the default update event and UI.
	// Returning false suppresses the default prompt UI and auto-reload.
	OnUpdate func(BuildUpdateInfo) bool
}

// EnableUpdatePrompt subscribes to client/server build mismatch notifications
// on ctx's buildskew hub (emitted by rpc client calls). When a mismatch occurs:
//  1. It persists state via opts.SaveState (if provided) using router.WriteHandoff.
//  2. It invokes opts.OnUpdate(info) if provided (returning false suppresses default UI).
//  3. On js/wasm, it dispatches a cancelable "fw:update-available" event on window.
//  4. Unless prevented, it renders an accessible strict-CSP update banner whose
//     Reload button saves state and reloads the page.
//  5. If info.Required (HTTP 426) or opts.AutoReloadAfterMax with ReloadMaxSeconds > 0,
//     it schedules a jittered reload within [0, ReloadMaxSeconds].
//
// The returned stop function is idempotent and also runs automatically when ctx
// is cancelled or its *rx.Owner is disposed.
func EnableUpdatePrompt(ctx context.Context, clientBuild string, opts UpdatePromptOptions) func() {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return func() {}
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && owner.Disposed() {
		return func() {}
	}

	clientBuild = strings.TrimSpace(clientBuild)
	storageKey := strings.TrimSpace(opts.StorageKey)
	if storageKey == "" {
		storageKey = DefaultUpdateStorageKey
	}
	msg := strings.TrimSpace(opts.Message)
	if msg == "" {
		msg = DefaultUpdateMessage
	}

	ui := newPlatformUpdatePrompt(msg)

	var (
		mu        sync.Mutex
		timer     *time.Timer
		stopped   atomic.Bool
		reloading atomic.Bool
		once      sync.Once
		stopAfter func() bool
	)

	cancelTimerLocked := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
		}
	}

	persistState := func() {
		if opts.SaveState == nil {
			return
		}
		saveUpdateState(ctx, storageKey, opts.SaveState())
	}

	saveAndReload := func() {
		if stopped.Load() {
			return
		}
		if !reloading.CompareAndSwap(false, true) {
			return
		}
		mu.Lock()
		cancelTimerLocked()
		mu.Unlock()
		persistState()
		triggerUpdateReload()
	}

	unsub := buildskew.HubFromContext(ctx).Subscribe(func(info BuildUpdateInfo) {
		if stopped.Load() || ctx.Err() != nil {
			return
		}
		if info.ClientBuild == "" && clientBuild != "" {
			info.ClientBuild = clientBuild
		}
		if !info.Required && clientBuild != "" && info.ServerBuild == clientBuild && info.ReloadMaxSeconds == 0 {
			return
		}

		// Persist unsaved state immediately so state survives automatic or external reloads.
		persistState()

		if opts.OnUpdate != nil && !opts.OnUpdate(info) {
			return
		}

		if dispatchUpdateAvailableEvent(info) {
			ui.show(msg, saveAndReload)
		}

		shouldAutoReload := info.Required || (opts.AutoReloadAfterMax && info.ReloadMaxSeconds > 0)
		if shouldAutoReload {
			delay := jitteredReloadDelay(info.ReloadMaxSeconds)
			mu.Lock()
			if !stopped.Load() && !reloading.Load() {
				cancelTimerLocked()
				timer = time.AfterFunc(delay, saveAndReload)
			}
			mu.Unlock()
		}
	})

	stop := func() {
		once.Do(func() {
			stopped.Store(true)
			mu.Lock()
			cancelTimerLocked()
			sa := stopAfter
			stopAfter = nil
			mu.Unlock()
			if sa != nil {
				sa()
			}
			unsub()
			ui.close()
		})
	}

	if ctx.Done() != nil {
		sa := context.AfterFunc(ctx, stop)
		mu.Lock()
		stopAfter = sa
		mu.Unlock()
		if ctx.Err() != nil {
			stop()
			return stop
		}
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(stop)
	}
	return stop
}

// RestoreUpdateState reads and clears the one-shot state saved before an
// update reload under storageKey (defaulting to DefaultUpdateStorageKey).
func RestoreUpdateState(ctx context.Context, storageKey string) (map[string]string, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	storageKey = strings.TrimSpace(storageKey)
	if storageKey == "" {
		storageKey = DefaultUpdateStorageKey
	}
	return router.ConsumeHandoff(ctx, storageKey)
}

func saveUpdateState(ctx context.Context, storageKey string, state map[string]string) {
	if state == nil {
		return
	}
	_ = router.WriteHandoff(ctx, storageKey, state)
}

var jitterSeq atomic.Uint64

func jitteredReloadDelay(maxSeconds int) time.Duration {
	if maxSeconds <= 0 || int64(maxSeconds) > math.MaxInt64/int64(time.Second) {
		return 0
	}
	maxNS := int64(maxSeconds) * int64(time.Second)
	if maxNS <= 0 {
		return 0
	}
	// Mix wall-clock nanoseconds and an atomic sequence via splitmix64 to avoid
	// importing math/rand/v2 into minimal js/wasm bundles.
	z := uint64(time.Now().UnixNano()) + jitterSeq.Add(0x9e3779b97f4a7c15)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	return time.Duration(z % uint64(maxNS+1))
}
