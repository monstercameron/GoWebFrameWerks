package jsutil

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestEventGuardScopes(t *testing.T) {
	base := WithDispatchScope(context.Background())

	t.Run("idle scope", func(t *testing.T) {
		if InEventDispatch(base) {
			t.Fatal("InEventDispatch() = true on an idle scope, want false")
		}
	})

	t.Run("no scope or nil context", func(t *testing.T) {
		if InEventDispatch(nil) { //nolint:staticcheck
			t.Fatal("InEventDispatch(nil) = true, want false")
		}
		bare := context.Background()
		exit := EnterEventDispatch(bare)
		defer exit()
		if InEventDispatch(bare) {
			t.Fatal("a context without a scope reported a handler")
		}
		if got := WithoutEventDispatch(bare); got != bare {
			t.Fatal("WithoutEventDispatch changed a context without a scope")
		}
	})

	t.Run("enter and exit nest", func(t *testing.T) {
		exit1 := EnterEventDispatch(base)
		exit2 := EnterEventDispatch(base)
		if !InEventDispatch(base) {
			t.Fatal("InEventDispatch() = false inside a handler, want true")
		}
		exit2()
		if !InEventDispatch(base) {
			t.Fatal("InEventDispatch() = false with one handler left, want true")
		}
		exit1()
		if InEventDispatch(base) {
			t.Fatal("InEventDispatch() = true after both handlers exited, want false")
		}
		// An extra exit must clamp at zero instead of underflowing.
		exit1()
		if InEventDispatch(base) {
			t.Fatal("InEventDispatch() = true after a stray exit, want false")
		}
	})

	t.Run("exit runs on panic", func(t *testing.T) {
		func() {
			defer func() { _ = recover() }()
			defer EnterEventDispatch(base)()
			panic("boom")
		}()
		if InEventDispatch(base) {
			t.Fatal("InEventDispatch() = true after a recovered panic, want false")
		}
	})

	t.Run("WithEventDispatch", func(t *testing.T) {
		ctx, release := WithEventDispatch(context.Background())
		if !InEventDispatch(ctx) {
			t.Fatal("InEventDispatch() = false on WithEventDispatch, want true")
		}
		release()
		if InEventDispatch(ctx) {
			t.Fatal("InEventDispatch() = true after release, want false")
		}
	})

	t.Run("WithDispatchScope keeps an existing scope", func(t *testing.T) {
		if got := WithDispatchScope(base); got != base {
			t.Fatal("WithDispatchScope replaced an existing scope")
		}
	})
}

// TestWithoutEventDispatchStripsOnlyDerivedWork is the regression test for the
// program-wide counter: a handler that is still running must mark its own
// context, and not the context handed to work the framework starts from it.
func TestWithoutEventDispatchStripsOnlyDerivedWork(t *testing.T) {
	base := WithDispatchScope(context.Background())
	exit := EnterEventDispatch(base)
	defer exit()

	child, cancel := context.WithCancel(base)
	defer cancel()
	if !InEventDispatch(child) {
		t.Fatal("a context derived from the handler's must report the handler")
	}

	stripped := WithoutEventDispatch(child)
	if InEventDispatch(stripped) {
		t.Fatal("WithoutEventDispatch context reports a handler, want false")
	}
	if !InEventDispatch(child) {
		t.Fatal("stripping must not clear the handler's own context")
	}

	// A handler entered on the stripped context does not mark the original.
	exitInner := EnterEventDispatch(stripped)
	if !InEventDispatch(stripped) {
		t.Fatal("handler on the stripped scope not reported")
	}
	exitInner()
	if !InEventDispatch(child) {
		t.Fatal("exit of the stripped scope cleared the outer handler")
	}

	// Cancellation still flows through the stripped context.
	cancel()
	if stripped.Err() == nil {
		t.Fatal("stripped context lost cancellation")
	}
}

func TestErrBlockingInEventHandlerMessage(t *testing.T) {
	if ErrBlockingInEventHandler == nil {
		t.Fatal("ErrBlockingInEventHandler is nil")
	}
	if !strings.Contains(ErrBlockingInEventHandler.Error(), "app.Go") {
		t.Fatalf("ErrBlockingInEventHandler = %q, want guidance referencing app.Go", ErrBlockingInEventHandler.Error())
	}
}

func TestEventGuardConcurrentSafety(t *testing.T) {
	base := WithDispatchScope(context.Background())

	const goroutines = 16
	const iterations = 200

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				exit := EnterEventDispatch(base)
				if !InEventDispatch(base) {
					t.Error("InEventDispatch() = false while active in goroutine")
				}
				exit()
			}
		}()
	}
	wg.Wait()

	if InEventDispatch(base) {
		t.Fatal("InEventDispatch() = true after all concurrent goroutines exited, want false")
	}
}
