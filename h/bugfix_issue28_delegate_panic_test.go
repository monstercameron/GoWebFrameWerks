package h

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Issue #28 RX2-12: a delegated listener's panic goes to the owner's error
// boundary, its writes flush once, and the runtime keeps working.

func TestBugfixIssue28DelegatedPanicReachesBoundary(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	var got []error
	owner.SetErrorHandler(func(err error) bool {
		got = append(got, err)
		return true
	})

	runDelegated(ctx, func() { panic("listener boom") })

	if len(got) != 1 {
		t.Fatalf("boundary got %d errors, want 1", len(got))
	}
	if code, _ := errcode.CodeOf(got[0]); code != errcode.ConcPanic {
		t.Fatalf("boundary got code %q, want %q", code, errcode.ConcPanic)
	}

	// A later dispatch on the same owner still runs.
	ran := false
	runDelegated(ctx, func() { ran = true })
	if !ran {
		t.Fatal("listener after a panic did not run")
	}
}

func TestBugfixIssue28DelegatedPanicUnhandledIsRaised(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("unhandled delegated panic was dropped, want it re-raised")
		}
	}()
	runDelegated(ctx, func() { panic("nobody handles this") })
}

func TestBugfixIssue28DelegatedWritesFlushOnce(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	sig := rx.New(0)
	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = sig.Get(tr)
		runs++
	})

	runDelegated(ctx, func() {
		sig.Set(1)
		sig.Set(2)
	})

	if runs != 2 {
		t.Fatalf("watcher ran %d times, want 2 (initial run plus one flush for the batch)", runs)
	}
}

func TestDelegatedPanicKeepsMessage(t *testing.T) {
	cause := errors.New("typed boom")
	tests := []struct {
		name    string
		value   any
		wantMsg string
	}{
		{"string", "listener boom", "listener boom"},
		{"error", cause, "typed boom"},
		{"other type", 42, "non-error panic value"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := delegatedPanicError(tc.value)
			if code, _ := errcode.CodeOf(err); code != errcode.ConcPanic {
				t.Fatalf("code = %q, want %q", code, errcode.ConcPanic)
			}
			if got := errors.Unwrap(err); got == nil || !strings.Contains(got.Error(), tc.wantMsg) {
				t.Fatalf("cause = %v, want message containing %q", got, tc.wantMsg)
			}
			if tc.name == "error" && !errors.Is(err, cause) {
				t.Fatal("error panic value is not the unwrapped cause")
			}

			// An unhandled panic is re-raised with the same message.
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				runDelegated(ctx, func() { panic(tc.value) })
			}()
			re, ok := recovered.(error)
			if !ok || errors.Unwrap(re) == nil || !strings.Contains(errors.Unwrap(re).Error(), tc.wantMsg) {
				t.Fatalf("re-raised panic = %v, want cause message %q", recovered, tc.wantMsg)
			}
		})
	}
}
