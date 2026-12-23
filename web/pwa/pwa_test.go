//go:build !js || !wasm

package pwa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/cache"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func testPWACtx(t *testing.T) (context.Context, *Controller, *storage.Storage, *cache.Storage) {
	t.Helper()
	ctrl := NewController()
	st := storage.NewMemoryStorage()
	cs := cache.NewMemoryStorage()
	ctx := WithController(context.Background(), ctrl)
	ctx = storage.WithStorage(ctx, st)
	ctx = cache.WithStorage(ctx, cs)
	ctx, owner := rx.NewRootContext(ctx)
	t.Cleanup(owner.Dispose)
	return ctx, ctrl, st, cs
}

func TestRegistrationLifecycle(t *testing.T) {
	ctx, ctrl, _, _ := testPWACtx(t)

	if _, err := Register(ctx, ""); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("got %v, want ErrInvalidURL", err)
	}

	reg, err := Register(ctx, "/sw.js")
	if err != nil {
		t.Fatalf("Register error: %v", err)
	}

	var updateAvail bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		updateAvail = reg.IsUpdateAvailable(tr)
	})
	if updateAvail {
		t.Fatal("expected UpdateAvailable=false initially")
	}

	ctrl.TriggerUpdateAvailable()
	if !updateAvail {
		t.Fatal("expected UpdateAvailable=true after trigger")
	}

	if err := reg.ApplyUpdate(ctx); err != nil {
		t.Fatalf("ApplyUpdate error: %v", err)
	}
	if updateAvail || !ctrl.UpdateApplied() {
		t.Fatalf("expected UpdateAvailable=false and UpdateApplied=true")
	}
	if got := reg.State(rx.Untracked()); got != (WorkerState{Phase: WorkerActive}) {
		t.Fatalf("state after ApplyUpdate: got %+v, want active", got)
	}
	failed := WorkerState{Phase: WorkerFailed, Reason: "QuotaExceededError"}
	ctrl.SetWorkerState(failed)
	if got := reg.State(rx.Untracked()); got != failed || updateAvail {
		t.Fatalf("got state %+v and update available %v, want %+v and false", got, updateAvail, failed)
	}

	if err := reg.Unregister(ctx); err != nil {
		t.Fatalf("Unregister error: %v", err)
	}
	if !ctrl.Unregistered() {
		t.Fatal("expected Unregistered=true")
	}
	if got := reg.State(rx.Untracked()); got != (WorkerState{}) {
		t.Fatalf("state after Unregister: got %+v, want none", got)
	}
}

func TestWorkerPhaseString(t *testing.T) {
	want := []string{"none", "installing", "waiting", "active", "failed", "unknown"}
	for i, name := range want {
		if got := WorkerPhase(i).String(); got != name {
			t.Errorf("WorkerPhase(%d): got %q, want %q", i, got, name)
		}
	}
}

func TestInstallPromptAndOnline(t *testing.T) {
	ctx, ctrl, _, _ := testPWACtx(t)

	var online bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		online = Online(ctx)(tr)
	})
	if !online {
		t.Fatal("expected Online=true initially")
	}
	ctrl.SetOnline(false)
	if online {
		t.Fatal("expected Online=false after SetOnline(false)")
	}
	ctrl.SetOnline(true)
	if !online {
		t.Fatal("expected Online=true after SetOnline(true)")
	}

	prompt := Install(ctx)
	if _, err := prompt.Prompt(ctx); !errors.Is(err, ErrNoInstallPrompt) {
		t.Fatalf("got %v, want ErrNoInstallPrompt", err)
	}

	ctrl.SetInstallable(true, false)
	if !prompt.CanInstall(rx.Untracked()) {
		t.Fatal("expected CanInstall=true")
	}
	accepted, err := prompt.Prompt(ctx)
	if err != nil || accepted {
		t.Fatalf("got (%v, %v), want (false, nil)", accepted, err)
	}
	if !prompt.CanInstall(rx.Untracked()) {
		t.Fatal("expected CanInstall still true when rejected")
	}

	ctrl.SetInstallable(true, true)
	accepted, err = prompt.Prompt(ctx)
	if err != nil || !accepted {
		t.Fatalf("got (%v, %v), want (true, nil)", accepted, err)
	}
	if prompt.CanInstall(rx.Untracked()) {
		t.Fatal("expected CanInstall=false after acceptance")
	}
}

func TestClearUserCaches(t *testing.T) {
	ctx, _, _, _ := testPWACtx(t)

	precache, err := cache.Open(ctx, "fw-precache-abc123")
	if err != nil {
		t.Fatal(err)
	}
	_ = precache.Put(ctx, "/_fw/assets/app.wasm", cache.Entry{Body: []byte("wasm")})

	if _, err := cache.Open(ctx, "myapp-fw-precache-abc123"); err != nil {
		t.Fatal(err)
	}

	userCache, err := cache.Open(ctx, "user-api-cache")
	if err != nil {
		t.Fatal(err)
	}
	_ = userCache.Put(ctx, "/api/me", cache.Entry{Body: []byte("secret")})

	if err := ClearUserCaches(ctx); err != nil {
		t.Fatalf("ClearUserCaches error: %v", err)
	}

	names, err := cache.CacheNames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"fw-precache-abc123", "myapp-fw-precache-abc123"}) {
		t.Fatalf("remaining caches got %v, want the two of service workers", names)
	}
}

func TestMutationQueuePersistenceAndOutcomes(t *testing.T) {
	ctx, _, st, cs := testPWACtx(t)
	_ = cs

	t.Run("validation", func(t *testing.T) {
		if _, err := NewMutationQueue[string](ctx, MutationQueueOpts[string]{}); !errors.Is(err, ErrNoSendFunc) {
			t.Fatalf("got %v, want ErrNoSendFunc", err)
		}
		type custom struct{}
		if _, err := NewMutationQueue[custom](ctx, MutationQueueOpts[custom]{
			Send: func(_ context.Context, _ QueuedMutation[custom]) MutationSendResult {
				return MutationSendResult{Status: 200}
			},
		}); !errors.Is(err, ErrNoCodec) {
			t.Fatalf("got %v, want ErrNoCodec", err)
		}
	})

	t.Run("persistence_and_idempotency_key", func(t *testing.T) {
		var sentKeys []string
		q1, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "persisted",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				sentKeys = append(sentKeys, m.IdempotencyKey)
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := q1.Enqueue(ctx, "edit-1"); err != nil {
			t.Fatal(err)
		}
		if q1.PendingCount(rx.Untracked()) != 1 {
			t.Fatalf("PendingCount got %d, want 1", q1.PendingCount(rx.Untracked()))
		}

		// Restore in a fresh runtime backed by the same Storage.
		ctx2, owner2 := rx.NewRootContext(storage.WithStorage(WithController(context.Background(), NewController()), st))
		defer owner2.Dispose()

		q2, err := NewMutationQueue(ctx2, MutationQueueOpts[string]{
			Name: "persisted",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				sentKeys = append(sentKeys, m.IdempotencyKey)
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if q2.PendingCount(rx.Untracked()) != 1 {
			t.Fatalf("restored PendingCount got %d, want 1", q2.PendingCount(rx.Untracked()))
		}
		if err := q2.Flush(ctx2); err != nil {
			t.Fatal(err)
		}
		if q2.PendingCount(rx.Untracked()) != 0 || len(sentKeys) != 1 || len(sentKeys[0]) != 36 {
			t.Fatalf("unexpected flush result: pending=%d sentKeys=%v", q2.PendingCount(rx.Untracked()), sentKeys)
		}
	})

	t.Run("401_pause_and_resume", func(t *testing.T) {
		ctxLocal, _, _, _ := testPWACtx(t)
		status := 401
		q, err := NewMutationQueue(ctxLocal, MutationQueueOpts[string]{
			Name: "auth",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				return MutationSendResult{Status: status}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = q.Enqueue(ctxLocal, "draft")
		if err := q.Flush(ctxLocal); !errors.Is(err, ErrQueuePaused) {
			t.Fatalf("got %v, want ErrQueuePaused", err)
		}
		if !q.IsPaused(rx.Untracked()) || q.PendingCount(rx.Untracked()) != 1 {
			t.Fatal("expected queue paused with 1 preserved edit")
		}

		status = 200
		if err := q.Resume(ctxLocal); err != nil {
			t.Fatalf("Resume error: %v", err)
		}
		if q.IsPaused(rx.Untracked()) || q.PendingCount(rx.Untracked()) != 0 {
			t.Fatal("expected queue unpaused and drained after Resume")
		}
	})

	t.Run("409_conflict_resolution", func(t *testing.T) {
		ctxLocal, _, _, _ := testPWACtx(t)
		attempt := 0
		var finalItem string
		q, err := NewMutationQueue(ctxLocal, MutationQueueOpts[string]{
			Name: "conflict",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				attempt++
				if attempt == 1 {
					return MutationSendResult{Status: 409, Body: []byte("server-v2")}
				}
				finalItem = m.Item
				return MutationSendResult{Status: 200}
			},
			OnConflict: func(_ context.Context, local string, serverBody []byte) (string, bool, error) {
				return local + "+" + string(serverBody), true, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = q.Enqueue(ctxLocal, "local-v1")
		if err := q.Flush(ctxLocal); err != nil {
			t.Fatal(err)
		}
		if finalItem != "local-v1+server-v2" {
			t.Fatalf("got %q, want %q", finalItem, "local-v1+server-v2")
		}
	})

	t.Run("422_dead_letter_and_rollback", func(t *testing.T) {
		ctxLocal, _, _, _ := testPWACtx(t)
		var rolledBack string
		var rolledStatus int
		q, err := NewMutationQueue(ctxLocal, MutationQueueOpts[string]{
			Name: "rollback",
			Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
				return MutationSendResult{Status: 422, Err: errors.New("validation failed")}
			},
			OnRollback: func(_ context.Context, item string, status int, _ error) {
				rolledBack = item
				rolledStatus = status
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = q.Enqueue(ctxLocal, "bad-edit")
		if err := q.Flush(ctxLocal); err != nil {
			t.Fatal(err)
		}
		if q.PendingCount(rx.Untracked()) != 0 || q.DeadLetterCount(rx.Untracked()) != 1 {
			t.Fatalf("got pending=%d dead=%d", q.PendingCount(rx.Untracked()), q.DeadLetterCount(rx.Untracked()))
		}
		if rolledBack != "bad-edit" || rolledStatus != 422 {
			t.Fatalf("rollback got (%q, %d)", rolledBack, rolledStatus)
		}
	})

	t.Run("5xx_exponential_backoff_and_jitter", func(t *testing.T) {
		ctxLocal, _, _, _ := testPWACtx(t)
		var delays []time.Duration
		attempts := 0
		q, err := NewMutationQueue(ctxLocal, MutationQueueOpts[string]{
			Name:        "backoff",
			BaseBackoff: 100 * time.Millisecond,
			MaxBackoff:  300 * time.Millisecond,
			MaxRetries:  4,
			Sleep: func(_ context.Context, d time.Duration) error {
				delays = append(delays, d)
				return nil
			},
			Jitter: func(d time.Duration) time.Duration { return d },
			Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
				attempts++
				if attempts < 4 {
					return MutationSendResult{Status: 503}
				}
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = q.Enqueue(ctxLocal, "retry-me")
		if err := q.Flush(ctxLocal); err != nil {
			t.Fatal(err)
		}
		if len(delays) != 3 || delays[0] != 100*time.Millisecond || delays[1] != 200*time.Millisecond || delays[2] != 300*time.Millisecond {
			t.Fatalf("delays got %v, want [100ms 200ms 300ms]", delays)
		}
		if q.PendingCount(rx.Untracked()) != 0 {
			t.Fatalf("PendingCount got %d, want 0", q.PendingCount(rx.Untracked()))
		}
	})

	t.Run("5xx_max_retries_dead_letter_and_409_drop", func(t *testing.T) {
		ctxLocal, _, _, _ := testPWACtx(t)
		q, err := NewMutationQueue(ctxLocal, MutationQueueOpts[int]{
			Name:        "maxretry",
			BaseBackoff: time.Millisecond,
			MaxRetries:  2,
			Sleep:       func(_ context.Context, _ time.Duration) error { return nil },
			Send: func(_ context.Context, m QueuedMutation[int]) MutationSendResult {
				if m.Item == 1 {
					return MutationSendResult{Status: 500}
				}
				return MutationSendResult{Status: 409}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = q.Enqueue(ctxLocal, 1)
		_ = q.Enqueue(ctxLocal, 2)
		if err := q.Flush(ctxLocal); err != nil {
			t.Fatal(err)
		}
		if q.PendingCount(rx.Untracked()) != 0 || q.DeadLetterCount(rx.Untracked()) != 2 {
			t.Fatalf("got pending=%d dead=%d, want 0/2", q.PendingCount(rx.Untracked()), q.DeadLetterCount(rx.Untracked()))
		}
	})

	t.Run("canceled_context_paths", func(t *testing.T) {
		ctxLocal, _, _, _ := testPWACtx(t)
		canceled, cancel := context.WithCancel(ctxLocal)
		cancel()

		if _, err := Register(canceled, "/sw.js"); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if err := ClearUserCaches(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		reg, _ := Register(ctxLocal, "/sw.js")
		if err := reg.ApplyUpdate(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if err := reg.Unregister(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if _, err := Install(ctxLocal).Prompt(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		q, _ := NewMutationQueue(ctxLocal, MutationQueueOpts[bool]{
			Name: "boolq",
			Send: func(_ context.Context, _ QueuedMutation[bool]) MutationSendResult {
				return MutationSendResult{Status: 409}
			},
			OnConflict: func(_ context.Context, _ bool, _ []byte) (bool, bool, error) {
				return false, false, nil
			},
		})
		if err := q.Enqueue(canceled, true); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		_ = q.Enqueue(ctxLocal, true)
		if err := q.Flush(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if err := q.Flush(ctxLocal); err != nil {
			t.Fatalf("Flush error: %v", err)
		}
		if q.PendingCount(rx.Untracked()) != 0 {
			t.Fatalf("got pending=%d, want 0", q.PendingCount(rx.Untracked()))
		}
	})
}

func TestServerManifestAndServiceWorkerJS(t *testing.T) {
	cfg := ServerConfig{
		Name:         "My App",
		ShortName:    "App",
		StartURL:     "/",
		Display:      "standalone",
		ThemeColor:   "#112233",
		Icons:        []IconSpec{{Src: "/icon-192.png", Sizes: "192x192", Type: "image/png"}},
		PrecacheURLs: []string{"/_fw/assets/app.wasm", "/_fw/assets/wasm_exec.js"},
		BuildHash:    "h999",
	}

	manifestBytes := ManifestJSON(cfg)
	var parsed map[string]any
	if err := json.Unmarshal(manifestBytes, &parsed); err != nil {
		t.Fatalf("invalid manifest JSON: %v", err)
	}
	if parsed["name"] != "My App" || parsed["display"] != "standalone" {
		t.Fatalf("unexpected manifest: %v", parsed)
	}

	sw1 := ServiceWorkerJS(cfg)
	sw2 := ServiceWorkerJS(cfg)
	if !bytes.Equal(sw1, sw2) {
		t.Fatal("ServiceWorkerJS is not deterministic")
	}
	swStr := string(sw1)
	if strings.Contains(swStr, "eval(") {
		t.Fatal("ServiceWorkerJS must not contain eval(")
	}
	if !strings.Contains(swStr, "fw-precache-h999") {
		t.Fatal("ServiceWorkerJS missing fw-precache-h999")
	}
	if !strings.Contains(swStr, "/_fw/assets/") || !strings.Contains(swStr, "SKIP_WAITING") {
		t.Fatal("ServiceWorkerJS missing expected asset caching or SKIP_WAITING handler")
	}
}

func TestMutationQueuePersistent409Termination(t *testing.T) {
	ctx, _, _, _ := testPWACtx(t)

	var sendCount int
	var conflictCount int
	var sleepDelays []time.Duration
	var rolledBack string
	var rolledStatus int

	q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
		Name:        "persistent409",
		BaseBackoff: 10 * time.Millisecond,
		MaxBackoff:  50 * time.Millisecond,
		MaxRetries:  3,
		Sleep: func(_ context.Context, d time.Duration) error {
			sleepDelays = append(sleepDelays, d)
			return nil
		},
		Jitter: func(d time.Duration) time.Duration { return d },
		Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
			sendCount++
			return MutationSendResult{Status: 409, Body: []byte("conflict")}
		},
		OnConflict: func(_ context.Context, local string, _ []byte) (string, bool, error) {
			conflictCount++
			return local + "+r", true, nil
		},
		OnRollback: func(_ context.Context, item string, status int, _ error) {
			rolledBack = item
			rolledStatus = status
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, "edit"); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("Flush returned unexpected error: %v", err)
	}
	if sendCount != 3 || conflictCount != 3 {
		t.Fatalf("got send=%d conflict=%d, want 3/3", sendCount, conflictCount)
	}
	if len(sleepDelays) != 2 || sleepDelays[0] != 10*time.Millisecond || sleepDelays[1] != 20*time.Millisecond {
		t.Fatalf("sleepDelays got %v, want [10ms 20ms]", sleepDelays)
	}
	if q.PendingCount(rx.Untracked()) != 0 || q.DeadLetterCount(rx.Untracked()) != 1 {
		t.Fatalf("got pending=%d dead=%d, want 0/1", q.PendingCount(rx.Untracked()), q.DeadLetterCount(rx.Untracked()))
	}
	if rolledStatus != 409 || rolledBack != "edit+r+r+r" {
		t.Fatalf("rollback got (%q, %d), want (%q, 409)", rolledBack, rolledStatus, "edit+r+r+r")
	}
}

func TestMutationQueueCrossTabReloadBeforeFlush(t *testing.T) {
	st := storage.NewMemoryStorage()
	ctrl := NewController()
	baseCtx := storage.WithStorage(WithController(context.Background(), ctrl), st)

	ctxA, ownerA := rx.NewRootContext(baseCtx)
	defer ownerA.Dispose()
	ctxB, ownerB := rx.NewRootContext(baseCtx)
	defer ownerB.Dispose()

	var sentA, sentB []string
	qA, err := NewMutationQueue(ctxA, MutationQueueOpts[string]{
		Name: "crosstab",
		Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
			sentA = append(sentA, m.Item)
			return MutationSendResult{Status: 200}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := qA.Enqueue(ctxA, "first"); err != nil {
		t.Fatal(err)
	}

	// Tab B initializes while "first" is in storage, then Tab A flushes it.
	qB, err := NewMutationQueue(ctxB, MutationQueueOpts[string]{
		Name: "crosstab",
		Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
			sentB = append(sentB, m.Item)
			return MutationSendResult{Status: 200}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := qA.Flush(ctxA); err != nil {
		t.Fatal(err)
	}
	if len(sentA) != 1 || sentA[0] != "first" {
		t.Fatalf("Tab A sent %v, want [first]", sentA)
	}

	// Tab B flushes without having received a BroadcastChannel/storage event:
	// reloadFromStorage must prevent replaying "first".
	if err := qB.Flush(ctxB); err != nil {
		t.Fatal(err)
	}
	if len(sentB) != 0 {
		t.Fatalf("Tab B replayed stale mutations: %v", sentB)
	}
	if qB.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("Tab B pending got %d, want 0", qB.PendingCount(rx.Untracked()))
	}

	// Tab A enqueues "second"; Tab B must reload and flush "second".
	if err := qA.Enqueue(ctxA, "second"); err != nil {
		t.Fatal(err)
	}
	if err := qB.Flush(ctxB); err != nil {
		t.Fatal(err)
	}
	if len(sentB) != 1 || sentB[0] != "second" {
		t.Fatalf("Tab B sent %v, want [second]", sentB)
	}
}

func TestMutationQueueReentrantPendingCountWatcher(t *testing.T) {
	ctx, _, _, _ := testPWACtx(t)

	var q *MutationQueue[string]
	var err error
	var sent []string
	var reentrantEnqueued bool

	q, err = NewMutationQueue(ctx, MutationQueueOpts[string]{
		Name: "reentrant",
		Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
			sent = append(sent, m.Item)
			return MutationSendResult{Status: 200}
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var observed []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		n := q.PendingCount(tr)
		observed = append(observed, n)
		// Re-entrantly call back into q when the first item is enqueued.
		if n == 1 && !reentrantEnqueued {
			reentrantEnqueued = true
			if err := q.Enqueue(ctx, "follow-up"); err != nil {
				t.Fatalf("re-entrant Enqueue failed: %v", err)
			}
		}
	})

	if err := q.Enqueue(ctx, "initial"); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0] != "initial" || sent[1] != "follow-up" {
		t.Fatalf("sent got %v, want [initial follow-up]", sent)
	}
	if q.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("PendingCount got %d, want 0", q.PendingCount(rx.Untracked()))
	}
	if len(observed) < 3 {
		t.Fatalf("expected reactive PendingCount updates, got %v", observed)
	}
}

func TestNewMutationQueueOwnerlessAndLeaderClose(t *testing.T) {
	t.Run("ownerless_background_ctx_no_panic", func(t *testing.T) {
		ctrl := NewController()
		st := storage.NewMemoryStorage()
		ctx := storage.WithStorage(WithController(context.Background(), ctrl), st)

		var sent []string
		q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "ownerless_bg",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				sent = append(sent, m.Item)
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatalf("NewMutationQueue without rx.Owner failed: %v", err)
		}
		if err := q.Enqueue(ctx, "item-1"); err != nil {
			t.Fatalf("Enqueue failed: %v", err)
		}
		if err := q.Flush(ctx); err != nil {
			t.Fatalf("Flush failed: %v", err)
		}
		if len(sent) != 1 || sent[0] != "item-1" {
			t.Fatalf("sent got %v, want [item-1]", sent)
		}
	})

	t.Run("ownerless_cancel_ctx_cleans_up_bc_listener", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := NewController()
			st := storage.NewMemoryStorage()
			baseCtx := storage.WithStorage(WithController(context.Background(), ctrl), st)
			ctx, cancel := context.WithCancel(baseCtx)

			q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
				Name: "ownerless_cancel",
				Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
					return MutationSendResult{Status: 200}
				},
			})
			if err != nil {
				t.Fatalf("NewMutationQueue error: %v", err)
			}

			ctrl.mu.Lock()
			before := len(ctrl.bcListeners[q.lockName])
			ctrl.mu.Unlock()
			if before != 1 {
				t.Fatalf("bcListeners count before cancel got %d, want 1", before)
			}

			cancel()
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				ctrl.mu.Lock()
				n := len(ctrl.bcListeners[q.lockName])
				ctrl.mu.Unlock()
				if n == 0 {
					return
				}
				time.Sleep(2 * time.Millisecond)
			}
			t.Fatal("expected bcListeners to be cleaned up after ctx cancel")
		})
	})

	t.Run("native_leader_close_removes_only_own_listener", func(t *testing.T) {
		ctrl := NewController()
		ctx := WithController(context.Background(), ctrl)

		var callsA, callsB int
		lA := newLeaderCoord(ctx, "shared-lock", func() { callsA++ })
		lB := newLeaderCoord(ctx, "shared-lock", func() { callsB++ })

		lA.notify()
		if callsA != 1 || callsB != 1 {
			t.Fatalf("initial notify got A=%d B=%d, want 1/1", callsA, callsB)
		}

		// Close lA concurrently multiple times to verify idempotency and race safety.
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				lA.close()
			}()
		}
		wg.Wait()

		ctrl.mu.Lock()
		remaining := len(ctrl.bcListeners["shared-lock"])
		ctrl.mu.Unlock()
		if remaining != 1 {
			t.Fatalf("remaining bcListeners got %d, want 1", remaining)
		}

		lB.notify()
		if callsA != 1 || callsB != 2 {
			t.Fatalf("notify after lA.close got A=%d B=%d, want 1/2", callsA, callsB)
		}

		lB.close()
		ctrl.mu.Lock()
		_, stillPresent := ctrl.bcListeners["shared-lock"]
		ctrl.mu.Unlock()
		if stillPresent {
			t.Fatal("expected shared-lock key deleted from bcListeners after all coords closed")
		}
	})
}
