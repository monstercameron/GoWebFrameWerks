//go:build js && wasm

package h

import (
	"context"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue28DeferReports returns a context owned by a root rx.Owner whose
// error handler records every reported error. The handler reports as handled
// so the test observes the error without any further escalation.
func bugfixIssue28DeferReports(t *testing.T) (context.Context, *[]error) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	var got []error
	owner.SetErrorHandler(func(err error) bool {
		got = append(got, err)
		return true
	})
	return ctx, &got
}

// bugfixIssue28CheckReported asserts that exactly one FW-CONC-PANIC error was
// reported and that it names h.Defer, so the panic is not silently dropped.
func bugfixIssue28CheckReported(t *testing.T, got []error) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("reported errors = got %d, want %d", len(got), 1)
	}
	code, ok := errcode.CodeOf(got[0])
	if !ok || code != errcode.ConcPanic {
		t.Fatalf("reported code = got %q (ok=%v), want %q", code, ok, errcode.ConcPanic)
	}
	if msg := got[0].Error(); !strings.Contains(msg, "h.Defer") {
		t.Fatalf("reported message = got %q, want it to name h.Defer", msg)
	}
}

func TestBugfixIssue28DeferViewportCallbackPanicReported(t *testing.T) {
	bugfixH2SaveGlobal(t, "IntersectionObserver")
	bugfixH2SaveGlobal(t, "__bugfixIssue28Cb")
	js.Global().Set("IntersectionObserver", js.Global().Get("Function").New("cb", `
		globalThis.__bugfixIssue28Cb = cb;
		this.observe = function() {};
		this.disconnect = function() {};
	`))

	el := newElRef(wasmel.New(js.Global().Get("Object").New()))
	ctx, got := bugfixIssue28DeferReports(t)
	observeDeferViewport(ctx, el, func() { panic("boom viewport") })

	entry := js.Global().Get("Object").New()
	entry.Set("isIntersecting", true)
	entries := js.Global().Get("Array").New(1)
	entries.SetIndex(0, entry)
	js.Global().Get("__bugfixIssue28Cb").Invoke(entries)

	bugfixIssue28CheckReported(t, *got)
}

func TestBugfixIssue28DeferViewportFallbackPanicReported(t *testing.T) {
	bugfixH2SaveGlobal(t, "IntersectionObserver")
	js.Global().Set("IntersectionObserver", js.Global().Get("Function").New("throw new Error('blocked')"))

	el := newElRef(wasmel.New(js.Global().Get("Object").New()))
	ctx, got := bugfixIssue28DeferReports(t)
	observeDeferViewport(ctx, el, func() { panic("boom viewport fallback") })

	bugfixIssue28CheckReported(t, *got)
}

func TestBugfixIssue28DeferIdleCallbackPanicReported(t *testing.T) {
	bugfixH2SaveGlobal(t, "requestIdleCallback")
	bugfixH2SaveGlobal(t, "setTimeout")
	bugfixH2SaveGlobal(t, "clearTimeout")
	bugfixH2SaveGlobal(t, "__bugfixIssue28Timer")
	js.Global().Set("requestIdleCallback", js.Global().Get("Function").New(`throw new Error("blocked")`))
	js.Global().Set("setTimeout", js.Global().Get("Function").New("cb", "globalThis.__bugfixIssue28Timer = cb; return 1;"))
	js.Global().Set("clearTimeout", js.Global().Get("Function").New("id", ""))

	ctx, got := bugfixIssue28DeferReports(t)
	scheduleDeferIdle(ctx, func() { panic("boom idle") })
	js.Global().Get("__bugfixIssue28Timer").Invoke()

	bugfixIssue28CheckReported(t, *got)
}
