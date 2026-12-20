//go:build js && wasm

package device_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// fakeClipboardWrite installs navigator.clipboard.writeText whose promise the
// test settles by hand. It returns a function that reports how many times
// writeText was called, and the resolve and reject functions of the last call.
func fakeClipboardWrite(t *testing.T) (calls func() int, resolve, reject func(js.Value)) {
	t.Helper()
	var (
		n        int
		resolveV js.Value
		rejectV  js.Value
		execs    []js.Func
	)
	promiseCtor := js.Global().Get("Promise")
	writeText := js.FuncOf(func(js.Value, []js.Value) any {
		n++
		exec := js.FuncOf(func(_ js.Value, args []js.Value) any {
			resolveV, rejectV = args[0], args[1]
			return nil
		})
		execs = append(execs, exec)
		return promiseCtor.New(exec)
	})
	t.Cleanup(func() {
		writeText.Release()
		for _, f := range execs {
			f.Release()
		}
	})
	clipboard := js.Global().Get("Object").New()
	clipboard.Set("writeText", writeText)
	nav := js.Global().Get("Object").New()
	nav.Set("clipboard", clipboard)
	patchGlobalProp(t, "navigator", nav)

	calls = func() int { return n }
	resolve = func(v js.Value) { resolveV.Invoke(v) }
	reject = func(v js.Value) { rejectV.Invoke(v) }
	return calls, resolve, reject
}

// awaitClipboardDone waits for the asynchronous done callback. The deadline
// only guards against a hung test; it does not pace the code under test.
func awaitClipboardDone(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("done was not called after the promise settled")
		return nil
	}
}

// TestClipboardWriteTextAsyncStartsInsideDispatch checks the purpose of the
// async entry point: writeText starts synchronously inside an event handler,
// done waits for the promise, and the handler is not blocked.
func TestClipboardWriteTextAsyncStartsInsideDispatch(t *testing.T) {
	calls, resolve, _ := fakeClipboardWrite(t)
	done := make(chan error, 2)

	handlerCtx, exitDispatch := jsutil.WithEventDispatch(context.Background())
	device.ClipboardWriteTextAsync(handlerCtx, "copied", func(err error) { done <- err })
	exitDispatch()

	if got := calls(); got != 1 {
		t.Fatalf("writeText calls = %d before settle, want 1", got)
	}
	select {
	case err := <-done:
		t.Fatalf("done ran before the promise settled: %v", err)
	default:
	}

	resolve(js.Undefined())
	if err := awaitClipboardDone(t, done); err != nil {
		t.Fatalf("done error = %v, want nil", err)
	}
}

// TestClipboardWriteTextAsyncReportsRejection maps a denied permission to
// ErrPermissionDenied, and a missing clipboard to ErrUnavailable without
// starting a write.
func TestClipboardWriteTextAsyncReportsRejection(t *testing.T) {
	t.Run("denied permission", func(t *testing.T) {
		calls, _, reject := fakeClipboardWrite(t)
		done := make(chan error, 2)
		device.ClipboardWriteTextAsync(context.Background(), "x", func(err error) { done <- err })
		if calls() != 1 {
			t.Fatalf("writeText calls = %d, want 1", calls())
		}
		denied := js.Global().Get("Error").New("denied")
		denied.Set("name", "NotAllowedError")
		reject(denied)
		if err := awaitClipboardDone(t, done); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("done error = %v, want ErrPermissionDenied", err)
		}
	})

	t.Run("missing clipboard", func(t *testing.T) {
		patchGlobalProp(t, "navigator", js.Global().Get("Object").New())
		var got error
		var calls int
		device.ClipboardWriteTextAsync(context.Background(), "x", func(err error) {
			calls++
			got = err
		})
		if calls != 1 || !errors.Is(got, device.ErrUnavailable) {
			t.Fatalf("done calls = %d, error = %v; want one call with ErrUnavailable", calls, got)
		}
	})
}

// TestClipboardWriteTextAsyncCancelStopsWait checks that ending ctx while the
// write is pending completes done with the context error, and that the browser
// promise settling later still lets the wait goroutine finish cleanly.
func TestClipboardWriteTextAsyncCancelStopsWait(t *testing.T) {
	calls, resolve, _ := fakeClipboardWrite(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)
	device.ClipboardWriteTextAsync(ctx, "x", func(err error) { done <- err })
	if calls() != 1 {
		t.Fatalf("writeText calls = %d, want 1", calls())
	}
	cancel()
	if err := awaitClipboardDone(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("done error = %v, want context.Canceled", err)
	}
	// The promise settling now only releases the JS callbacks; done is not
	// called again because the goroutine forwards only the first outcome.
	resolve(js.Undefined())
}
