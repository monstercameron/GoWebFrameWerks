//go:build !js || !wasm

package testkit

import (
	"fmt"
	"strings"
	"testing"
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
