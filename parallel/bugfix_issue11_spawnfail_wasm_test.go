//go:build js && wasm

package parallel

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// fakeWorkers scripts the Web Worker global for one test. Every callback runs
// synchronously in the test's goroutine, and every wait is on a channel, so the
// tests need no sleeps.
type fakeWorkers struct {
	spawned chan js.Value // one entry per Worker object the pool constructs
	posted  chan js.Value // one entry per fw-run message posted to a worker
	warns   atomic.Int32  // console.warn calls naming FW-PARALLEL-FALLBACK
}

// installFakeWorkers installs a Worker stub and a loader config for the pool,
// and restores the previous globals when the test ends. When ctorThrows is
// set, Worker is a non-constructor, so `new Worker(url)` throws.
func installFakeWorkers(t *testing.T, ctorThrows bool) *fakeWorkers {
	t.Helper()
	global := js.Global()
	f := &fakeWorkers{
		spawned: make(chan js.Value, 16),
		posted:  make(chan js.Value, 16),
	}

	origWorker := global.Get("Worker")
	origLoader := global.Get("__FW_LOADER__")
	console := global.Get("console")
	origWarn := console.Get("warn")

	var ctor js.Value
	var ctorFunc js.Func
	if ctorThrows {
		ctor = global.Get("Object").New()
	} else {
		ctorFunc = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			w := global.Get("Object").New()
			w.Set("postMessage", js.FuncOf(func(_ js.Value, args []js.Value) any {
				if len(args) > 0 && args[0].Get("type").String() == "fw-run" {
					f.posted <- w
				}
				return nil
			}))
			w.Set("terminate", js.FuncOf(func(_ js.Value, _ []js.Value) any { return nil }))
			f.spawned <- w
			return w
		})
		ctor = ctorFunc.Value
	}

	warn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && strings.Contains(args[0].String(), string(errcode.ParallelFallback)) {
			f.warns.Add(1)
		}
		return nil
	})

	loader := global.Get("Object").New()
	loader.Set("workerURL", "fw-worker.js")
	loader.Set("wasmExecURL", "wasm_exec.js")
	loader.Set("wasmModule", global.Get("Object").New())

	global.Set("Worker", ctor)
	global.Set("__FW_LOADER__", loader)
	console.Set("warn", warn)

	t.Cleanup(func() {
		global.Set("Worker", origWorker)
		global.Set("__FW_LOADER__", origLoader)
		console.Set("warn", origWarn)
		warn.Release()
		if !ctorThrows {
			ctorFunc.Release()
		}
	})
	return f
}

// workerMessage builds the message a worker posts to report readiness.
func workerMessage(fields map[string]any) js.Value {
	msg := js.Global().Get("Object").New()
	for k, v := range fields {
		msg.Set(k, v)
	}
	ev := js.Global().Get("Object").New()
	ev.Set("data", msg)
	return ev
}

type issue11Outcome struct {
	in  int
	out int
	err error
}

func TestSpawnFailureFallsBackExactlyOnce(t *testing.T) {
	const tasks = 3
	cases := []struct {
		name       string
		ctorThrows bool
		fail       func(w js.Value)
	}{
		{
			name:       "constructor throws",
			ctorThrows: true,
		},
		{
			name: "onerror before ready (script blocked, 404, CSP)",
			fail: func(w js.Value) { w.Get("onerror").Invoke() },
		},
		{
			name: "worker reports ready false (init failed)",
			fail: func(w js.Value) {
				w.Get("onmessage").Invoke(workerMessage(map[string]any{
					"ready": false,
					"code":  string(errcode.ParallelWorkerDied),
				}))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := installFakeWorkers(t, tc.ctorThrows)
			reg := NewRegistry()
			var runs atomic.Int32
			task := Define(reg, "math.double", func(_ context.Context, n int) (int, error) {
				runs.Add(1)
				return n * 2, nil
			})
			pool := NewPool(reg, WithMaxWorkers(1))
			t.Cleanup(func() { _ = pool.Close() })
			ctx := pool.BindRuntime(context.Background())

			// Several tasks queue on the single worker; each must come back once,
			// from the main thread, with the same result the worker path gives.
			done := make(chan issue11Outcome, tasks)
			for i := 1; i <= tasks; i++ {
				go func(in int) {
					out, err := task.Run(ctx, in)
					done <- issue11Outcome{in: in, out: out, err: err}
				}(i)
			}
			if !tc.ctorThrows {
				tc.fail(<-f.spawned)
			}

			for range tasks {
				o := <-done
				if o.err != nil {
					t.Fatalf("task(%d) err = %v, want nil", o.in, o.err)
				}
				if want := o.in * 2; o.out != want {
					t.Fatalf("task(%d) = %d, want %d", o.in, o.out, want)
				}
			}
			if got := runs.Load(); got != tasks {
				t.Fatalf("main-thread runs = %d, want %d (each task once)", got, tasks)
			}
			if got := f.warns.Load(); got != 1 {
				t.Fatalf("FW-PARALLEL-FALLBACK warnings = %d, want 1", got)
			}
			if got := pool.FallbackReason(); got != "spawn_failed" {
				t.Fatalf("FallbackReason() = %q, want %q", got, "spawn_failed")
			}
		})
	}
}

func TestSpawnFailureStreamFallsBackOnce(t *testing.T) {
	f := installFakeWorkers(t, false)
	reg := NewRegistry()
	var runs atomic.Int32
	// The stream reports only non-nil errors, so completion is signalled from
	// inside the body, after its last emit.
	finished := make(chan struct{}, 1)
	stream := DefineStream(reg, "count.up", func(_ context.Context, n int, emit func(int) error) error {
		runs.Add(1)
		defer func() { finished <- struct{}{} }()
		for i := 1; i <= n; i++ {
			if err := emit(i); err != nil {
				return err
			}
		}
		return nil
	})
	pool := NewPool(reg, WithMaxWorkers(1))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	msgs := make(chan int, 8)
	ends := make(chan error, 2)
	stream.Subscribe(ctx, 3, func(v int) { msgs <- v }, func(err error) { ends <- err })

	(<-f.spawned).Get("onerror").Invoke()

	var got []int
	for range 3 {
		got = append(got, <-msgs)
	}
	for i, v := range got {
		if v != i+1 {
			t.Fatalf("stream message %d = %d, want %d", i, v, i+1)
		}
	}
	<-finished
	select {
	case err := <-ends:
		t.Fatalf("stream err = %v, want none", err)
	default:
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("main-thread stream runs = %d, want 1", n)
	}
	if n := f.warns.Load(); n != 1 {
		t.Fatalf("FW-PARALLEL-FALLBACK warnings = %d, want 1", n)
	}
}

func TestWorkerDeathAfterReadyIsWorkerDied(t *testing.T) {
	f := installFakeWorkers(t, false)
	reg := NewRegistry()
	var runs atomic.Int32
	task := Define(reg, "math.double", func(_ context.Context, n int) (int, error) {
		runs.Add(1)
		return n * 2, nil
	})
	pool := NewPool(reg, WithMaxWorkers(1))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	done := make(chan issue11Outcome, 1)
	go func() {
		out, err := task.Run(ctx, 5)
		done <- issue11Outcome{in: 5, out: out, err: err}
	}()

	w := <-f.spawned
	w.Get("onmessage").Invoke(workerMessage(map[string]any{"ready": true}))
	<-f.posted // the task is in flight on the worker
	w.Get("onerror").Invoke()

	o := <-done
	if !errors.Is(o.err, ErrWorkerDied) {
		t.Fatalf("in-flight task err = %v, want %v", o.err, ErrWorkerDied)
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("main-thread runs = %d, want 0 (post-ready death does not fall back)", n)
	}
	if n := f.warns.Load(); n != 0 {
		t.Fatalf("FW-PARALLEL-FALLBACK warnings = %d, want 0", n)
	}
	if got := pool.FallbackReason(); got != "" {
		t.Fatalf("FallbackReason() = %q, want empty (still worker mode)", got)
	}

	// The dead worker is replaced after its backoff.
	replacement := <-f.spawned
	if replacement.Equal(w) {
		t.Fatalf("replacement worker is the dead worker, want a new one")
	}
}
