//go:build fwdev

package devhook

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// goroutineRunner runs fn on its own goroutine, as a call from JavaScript does. The handle
// is the kind, so tests can see which task ran.
func goroutineRunner(t *testing.T) (func(kind, name string) any, func(any, func())) {
	create := func(kind, name string) any { return kind }
	run := func(_ any, fn func()) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			fn()
		}()
		<-done
	}
	return create, run
}

func install(t *testing.T, create func(kind, name string) any, run func(any, func())) {
	SetTaskRunner(create, run)
	t.Cleanup(func() { SetTaskRunner(nil, nil); TakeTaskPanicStack() })
}

func installGoroutine(t *testing.T) {
	create, run := goroutineRunner(t)
	install(t, create, run)
}

func boomForStack(err error) { panic(err) }

func TestRunTaskRaisesThePanicOnTheCaller(t *testing.T) {
	installGoroutine(t)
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
	create, run := goroutineRunner(t)
	cases := map[string][2]any{
		"no runner":            {nil, nil},
		"runner":               {create, run},
		"runner that skips fn": {create, func(any, func()) {}},
	}
	for name, c := range cases {
		if c[0] == nil {
			SetTaskRunner(nil, nil)
		} else {
			SetTaskRunner(c[0].(func(string, string) any), c[1].(func(any, func())))
		}
		n := 0
		RunTask("effect", "", func() { n++ })
		if n != 1 {
			t.Errorf("%s: fn ran %d times, want 1", name, n)
		}
	}
	SetTaskRunner(nil, nil)
}

// A scheduled task is created when the work is scheduled and run only when it fires.
func TestScheduleCreatesThenRunsWhenItFires(t *testing.T) {
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	install(t, func(kind, _ string) any { note("create " + kind); return kind }, func(_ any, fn func()) {
		note("run")
		fn()
	})
	fired := make(chan struct{})
	task := Schedule("timer", "debounce")
	note("scheduled")
	task.Run(func() { note("fn"); close(fired) })
	<-fired
	mu.Lock()
	defer mu.Unlock()
	want := []string{"create timer", "scheduled", "run", "fn"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order %v, want %v", order, want)
	}
}

// A timer's callback runs as a task, and the callback's panic reaches the caller's recover
// on the timer goroutine, as it would without the task.
func TestAfterFuncPanicStaysOnTheTimerGoroutine(t *testing.T) {
	installGoroutine(t)
	got := make(chan any, 1)
	AfterFunc(0, "timer", "t", func() {
		defer func() { got <- recover() }()
		panic("timer boom")
	})
	select {
	case v := <-got:
		if v != "timer boom" {
			t.Fatalf("recovered %v", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timer callback never recovered its panic")
	}
}

// Goexit inside a task ends only the goroutine that called Run, as it does without a task.
func TestRunGoexitEndsTheCallersGoroutine(t *testing.T) {
	installGoroutine(t)
	done := make(chan bool, 1)
	go func() {
		completed := false
		defer func() { done <- completed }()
		Schedule("rpc", "awaitPromise").Run(func() { runtime.Goexit() })
		completed = true
	}()
	select {
	case completed := <-done:
		if completed {
			t.Fatal("Goexit did not end the goroutine")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("goroutine did not exit")
	}
}
