//go:build fwdev

package devhook

import (
	"errors"
	"strings"
	"testing"
)

// goroutineRunner runs fn on its own goroutine, as a call from JavaScript does.
func goroutineRunner(_, _ string, fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	<-done
}

func boomForStack(err error) { panic(err) }

func TestRunTaskRaisesThePanicOnTheCaller(t *testing.T) {
	SetTaskRunner(goroutineRunner)
	t.Cleanup(func() { SetTaskRunner(nil); TakeTaskPanicStack() })
	want := errors.New("boom")
	got := func() (r any) {
		defer func() { r = recover() }()
		RunTask("event", "click", func() {
			RunTask("effect", "", func() { boomForStack(want) })
		})
		return nil
	}()
	if got != any(want) {
		t.Fatalf("recovered %v, want the original value", got)
	}
	if s := string(TakeTaskPanicStack()); !strings.Contains(s, "boomForStack") {
		t.Fatalf("the stack does not name the function that panicked:\n%s", s)
	}
	if s := TakeTaskPanicStack(); s != nil {
		t.Fatalf("the stack was reported twice:\n%s", s)
	}
}

func TestRunTaskRunsOnce(t *testing.T) {
	t.Cleanup(func() { SetTaskRunner(nil) })
	for name, r := range map[string]func(string, string, func()){
		"no runner": nil, "runner": goroutineRunner, "runner that skips fn": func(string, string, func()) {},
	} {
		SetTaskRunner(r)
		n := 0
		RunTask("effect", "", func() { n++ })
		if n != 1 {
			t.Errorf("%s: fn ran %d times, want 1", name, n)
		}
	}
}
