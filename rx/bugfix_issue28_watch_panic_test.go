package rx

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Issue #28 H-01: a panic in a reactive computation rerun is reported to the
// nearest error handler, keeps its message, and runs without rt.mu held.

func TestWatchSyncRerunPanicReportsMessage(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"string", "boom", "boom"},
		{"error", errors.New("boom"), "boom"},
		{"other type", 42, "non-error panic value"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := NewRootContext(context.Background())
			defer owner.Dispose()
			var got []error
			owner.SetErrorHandler(func(err error) bool {
				got = append(got, err)
				return true
			})
			src := New(0)
			WatchSync(ctx, func(track *Track) {
				if src.Get(track) == 1 {
					panic(tc.value)
				}
			})

			src.Set(1)

			if len(got) != 1 {
				t.Fatalf("got %d reported errors, want 1", len(got))
			}
			if code, _ := errcode.CodeOf(got[0]); code != errcode.ConcPanic {
				t.Fatalf("got code %q, want %q", code, errcode.ConcPanic)
			}
			if msg := got[0].Error(); !strings.Contains(msg, tc.want) {
				t.Fatalf("got error %q, want text containing %q", msg, tc.want)
			}
		})
	}
}

func TestWatchSyncRerunPanicUnhandledIsRaised(t *testing.T) {
	ctx, owner := NewRootContext(context.Background())
	defer owner.Dispose()
	src := New(0)
	WatchSync(ctx, func(track *Track) {
		if src.Get(track) == 1 {
			panic("nobody handles this")
		}
	})

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("got no panic, want the unhandled rerun panic re-raised")
		}
	}()
	src.Set(1)
}

// TestBoundaryFallbackMayUseSignalsDuringPanicReport proves the report runs without
// rt.mu held: the handler reads and writes a signal that a watcher depends on, and
// the write must flush instead of blocking on the runtime lock.
func TestBoundaryFallbackMayUseSignalsDuringPanicReport(t *testing.T) {
	ctx, owner := NewRootContext(context.Background())
	defer owner.Dispose()
	src := New(0)
	state := New(0)
	seen := 0
	WatchSync(ctx, func(track *Track) {
		if src.Get(track) == 1 {
			panic("boom")
		}
	})
	WatchSync(ctx, func(track *Track) {
		seen = state.Get(track)
	})
	owner.SetErrorHandler(func(err error) bool {
		state.Set(state.Get(Untracked()) + 1)
		return true
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		src.Set(1)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("got a hang reporting the panic, want the fallback to run without deadlock")
	}
	if seen != 1 {
		t.Fatalf("got state %d, want 1 after the fallback write", seen)
	}
}
