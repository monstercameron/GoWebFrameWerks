package jsutil

import (
	"strings"
	"sync"
	"testing"
)

func resetEventDispatchForTest() {
	for InEventDispatch() {
		ExitEventDispatch()
	}
}

func TestEventGuardNestedAndUnderflow(t *testing.T) {
	resetEventDispatchForTest()
	t.Cleanup(resetEventDispatchForTest)

	if InEventDispatch() {
		t.Fatal("InEventDispatch() = true initially, want false")
	}

	// Underflow protection: exiting at depth 0 must stay clamped at 0.
	ExitEventDispatch()
	ExitEventDispatch()
	if InEventDispatch() {
		t.Fatal("InEventDispatch() = true after underflow ExitEventDispatch, want false")
	}

	// Single enter/exit cycle verifies depth was not negative after underflow.
	EnterEventDispatch()
	if !InEventDispatch() {
		t.Fatal("InEventDispatch() = false after EnterEventDispatch, want true")
	}
	ExitEventDispatch()
	if InEventDispatch() {
		t.Fatal("InEventDispatch() = true after matching ExitEventDispatch, want false")
	}

	// Nested enter/exit must remain active until the outermost exit completes.
	EnterEventDispatch()
	EnterEventDispatch()
	EnterEventDispatch()
	if !InEventDispatch() {
		t.Fatal("InEventDispatch() = false at depth 3, want true")
	}
	ExitEventDispatch()
	if !InEventDispatch() {
		t.Fatal("InEventDispatch() = false at depth 2, want true")
	}
	ExitEventDispatch()
	if !InEventDispatch() {
		t.Fatal("InEventDispatch() = false at depth 1, want true")
	}
	ExitEventDispatch()
	if InEventDispatch() {
		t.Fatal("InEventDispatch() = true at depth 0, want false")
	}

	// Panic safety via defer ExitEventDispatch().
	func() {
		defer func() { _ = recover() }()
		EnterEventDispatch()
		defer ExitEventDispatch()
		if !InEventDispatch() {
			t.Error("InEventDispatch() = false inside panicking handler, want true")
		}
		panic("boom")
	}()
	if InEventDispatch() {
		t.Fatal("InEventDispatch() = true after recovered panic, want false")
	}

	if ErrBlockingInEventHandler == nil {
		t.Fatal("ErrBlockingInEventHandler is nil")
	}
	if !strings.Contains(ErrBlockingInEventHandler.Error(), "app.Go") {
		t.Fatalf("ErrBlockingInEventHandler = %q, want guidance referencing app.Go", ErrBlockingInEventHandler.Error())
	}
}

func TestEventGuardConcurrentSafety(t *testing.T) {
	resetEventDispatchForTest()
	t.Cleanup(resetEventDispatchForTest)

	const goroutines = 16
	const iterations = 200

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				EnterEventDispatch()
				if !InEventDispatch() {
					t.Error("InEventDispatch() = false while active in goroutine")
				}
				ExitEventDispatch()
			}
		}()
	}
	wg.Wait()

	if InEventDispatch() {
		t.Fatal("InEventDispatch() = true after all concurrent goroutines exited, want false")
	}
}
