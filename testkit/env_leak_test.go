//go:build !js || !wasm

package testkit

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type leakFatalSentinel struct{}

type leakFatalTB struct {
	testing.TB
	message string
}

func (t *leakFatalTB) Helper() {}

func (t *leakFatalTB) Fatalf(format string, args ...any) {
	t.message = fmt.Sprintf(format, args...)
	panic(leakFatalSentinel{})
}

func (t *leakFatalTB) Logf(string, ...any) {}

func TestAssertNoLeaksDetectsLiveChildOwner(t *testing.T) {
	spy := &leakFatalTB{TB: t}
	env := New(spy)
	env.rootOwner.NewChild()

	var caught bool
	func() {
		defer func() {
			if _, ok := recover().(leakFatalSentinel); ok {
				caught = true
			}
		}()
		env.AssertNoLeaks()
	}()
	if !caught || !strings.Contains(spy.message, "leaked 1 live rx.Owner") {
		t.Fatalf("AssertNoLeaks result = caught %v, message %q; want owner leak failure", caught, spy.message)
	}
}

func TestCheckGoroutineBaselineIgnoresGoroutineExitingAfterDisposal(t *testing.T) {
	spy := &leakFatalTB{TB: t}
	env := New(spy)

	release := make(chan struct{})
	exited := make(chan struct{})
	env.rootOwner.OnCleanup(func() { close(release) })
	go func() {
		defer close(exited)
		<-release
	}()

	env.disposeResources()
	env.checkGoroutineBaseline()
	<-exited

	if spy.message != "" {
		t.Fatalf("checkGoroutineBaseline reported a goroutine that was exiting after disposal: %q", spy.message)
	}
}

func TestCheckGoroutineBaselineReportsBlockedGoroutine(t *testing.T) {
	spy := &leakFatalTB{TB: t}
	env := New(spy)

	// The goroutine must be parked before the check, and the check must not
	// need the full production grace period to give up on it.
	env.settleTimeout = 50 * time.Millisecond
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	go func() {
		<-block
	}()

	var caught bool
	func() {
		defer func() {
			if _, ok := recover().(leakFatalSentinel); ok {
				caught = true
			}
		}()
		env.checkGoroutineBaseline()
	}()
	if !caught {
		t.Fatalf("checkGoroutineBaseline did not report a goroutine blocked forever")
	}
	if !strings.Contains(spy.message, "still running") {
		t.Fatalf("message %q, want it to say the goroutine is still running", spy.message)
	}
	if !strings.Contains(spy.message, "TestCheckGoroutineBaselineReportsBlockedGoroutine.func") {
		t.Fatalf("message lacks the blocked goroutine's stack; got %q", spy.message)
	}
}

// TestCheckGoroutineBaselineNotMaskedByExitingGoroutine covers a goroutine that
// was alive when the baseline was taken and exits afterwards: it must not hide
// a new goroutine that is blocked forever.
func TestCheckGoroutineBaselineNotMaskedByExitingGoroutine(t *testing.T) {
	spy := &leakFatalTB{TB: t}
	gate := make(chan struct{})
	done := make(chan struct{})
	go func() {
		<-gate
		close(done)
	}()
	env := New(spy)
	env.settleTimeout = 50 * time.Millisecond
	close(gate)
	<-done

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	go func() {
		<-block
	}()

	var caught bool
	func() {
		defer func() {
			if _, ok := recover().(leakFatalSentinel); ok {
				caught = true
			}
		}()
		env.checkGoroutineBaseline()
	}()
	if !caught {
		t.Fatalf("checkGoroutineBaseline missed a blocked goroutine while a baseline goroutine was exiting")
	}
}
