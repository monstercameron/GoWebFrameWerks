//go:build !js || !wasm

package pwa

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// TestBugfixIssue10EnqueueReportsStorageFailure covers #10 item 5: a failed
// storage write must be returned to the caller and the item must not stay
// queued in memory.
func TestBugfixIssue10EnqueueReportsStorageFailure(t *testing.T) {
	ctx, _, st, _ := testPWACtx(t)
	q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
		Name: "bugfix-issue10-enqueue",
		Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
			return MutationSendResult{Status: 200}
		},
	})
	if err != nil {
		t.Fatalf("NewMutationQueue: %v", err)
	}

	st.SetError(storage.AreaLocal, storage.ErrQuotaExceeded)
	if err := q.Enqueue(ctx, "edit-1"); !errors.Is(err, storage.ErrQuotaExceeded) {
		t.Fatalf("Enqueue error got %v, want %v", err, storage.ErrQuotaExceeded)
	}
	if n := q.PendingCount(rx.Untracked()); n != 0 {
		t.Fatalf("PendingCount got %d, want 0 after failed persist", n)
	}

	st.SetError(storage.AreaLocal, nil)
	if err := q.Enqueue(ctx, "edit-2"); err != nil {
		t.Fatalf("Enqueue after recovery: %v", err)
	}
	if n := q.PendingCount(rx.Untracked()); n != 1 {
		t.Fatalf("PendingCount got %d, want 1 after recovery", n)
	}
}

// TestBugfixIssue10PausedFlushSendsNothing covers #10 item 7: a flush that
// reaches the leader lock after the queue was paused must not send.
func TestBugfixIssue10PausedFlushSendsNothing(t *testing.T) {
	ctx, _, _, _ := testPWACtx(t)
	sent := 0
	q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
		Name: "bugfix-issue10-paused",
		Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
			sent++
			return MutationSendResult{Status: 200}
		},
	})
	if err != nil {
		t.Fatalf("NewMutationQueue: %v", err)
	}
	if err := q.Enqueue(ctx, "edit-1"); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	q.pausedSig.Set(true)

	if err := q.flushLocked(ctx); !errors.Is(err, ErrQueuePaused) {
		t.Fatalf("flushLocked error got %v, want %v", err, ErrQueuePaused)
	}
	if sent != 0 {
		t.Fatalf("Send calls got %d, want 0 while paused", sent)
	}
}

// TestBugfixIssue10ConflictRetryKeepsKey pins the documented behaviour: a retry
// after a resolved 409 keeps the QueuedMutation Idempotency-Key stable (#10 item 8
// is a decision, not a fix: rotating the key is an owner call).
func TestBugfixIssue10ConflictRetryKeepsKey(t *testing.T) {
	ctx, _, _, _ := testPWACtx(t)
	var keys []string
	q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
		Name: "bugfix-issue10-conflict",
		Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
			keys = append(keys, m.IdempotencyKey)
			if len(keys) == 1 {
				return MutationSendResult{Status: 409}
			}
			return MutationSendResult{Status: 200}
		},
		OnConflict: func(_ context.Context, local string, _ []byte) (string, bool, error) {
			return local, true, nil
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatalf("NewMutationQueue: %v", err)
	}
	if err := q.Enqueue(ctx, "edit-1"); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("Send calls got %d, want 2", len(keys))
	}
	if keys[0] != keys[1] {
		t.Fatalf("retry changed Idempotency-Key from %q to %q, want it stable", keys[0], keys[1])
	}
}
