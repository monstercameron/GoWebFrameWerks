//go:build js && wasm

package device_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

const (
	printNever = time.Hour        // a wait the test must not reach
	printSoon  = time.Millisecond // a wait the test wants to run out
)

// fakePage is a window and document whose print function runs onPrint, a JS
// function body that gets the page as p. p.fire(name) sends an event.
func fakePage(t *testing.T, onPrint string) js.Value {
	t.Helper()
	page := js.Global().Get("Function").New(`
		const p = { calls: 0, titles: [], body: "old", seen: [], hiddenReads: 0, listeners: new Map() };
		const on = (type, fn) => { if (!p.listeners.has(type)) p.listeners.set(type, new Set()); p.listeners.get(type).add(fn); };
		const off = (type, fn) => { p.listeners.get(type)?.delete(fn); };
		p.active = () => [...p.listeners.values()].reduce((n, s) => n + s.size, 0);
		p.fire = (type) => { for (const fn of [...(p.listeners.get(type) || [])]) fn({ type }); };
		let title = "Invoices";
		p.doc = {
			readyState: "complete",
			addEventListener: on, removeEventListener: off,
			get visibilityState() { return p.hiddenReads-- > 0 ? "hidden" : "visible"; },
			get title() { return title; },
			set title(v) { title = String(v).trim().replace(/\s+/g, " "); },
		};
		p.on = on; p.off = off;
		p.print = () => { p.calls++; p.titles.push(title); p.seen.push(p.body); p.onPrint(p); };
		return p;
	`).Invoke()
	page.Set("onPrint", js.Global().Get("Function").New("p", onPrint))
	patchGlobalProp(t, "document", page.Get("doc"))
	patchGlobalProp(t, "addEventListener", page.Get("on"))
	patchGlobalProp(t, "removeEventListener", page.Get("off"))
	patchGlobalProp(t, "print", page.Get("print"))
	return page
}

// checkPageRestored checks what must hold after every print call.
func checkPageRestored(t *testing.T, page js.Value, wantTitle string) {
	t.Helper()
	if got := page.Get("doc").Get("title").String(); got != wantTitle {
		t.Errorf("document.title after Print = %q, want %q", got, wantTitle)
	}
	if n := page.Call("active").Int(); n != 0 {
		t.Errorf("listeners left after Print = %d, want 0", n)
	}
}

func TestPrintWaitsForWindow(t *testing.T) {
	tests := []struct {
		name    string
		onPrint string
		open    time.Duration
		closed  time.Duration
		wantErr error
	}{
		{name: "blocking browser", onPrint: `p.fire("beforeprint"); p.fire("afterprint");`, open: printNever, closed: printNever},
		{name: "blocking browser with only afterprint", onPrint: `p.fire("afterprint");`, open: printNever, closed: printNever},
		{name: "returns at once and afterprint later", onPrint: `p.fire("beforeprint"); setTimeout(() => p.fire("afterprint"), 0);`, open: printNever, closed: printNever},
		{name: "both events later", onPrint: `setTimeout(() => { p.fire("beforeprint"); setTimeout(() => p.fire("afterprint"), 0); }, 0);`, open: printNever, closed: printNever},
		{name: "no afterprint, focus comes back", onPrint: `p.fire("beforeprint"); setTimeout(() => p.fire("focus"), 0);`, open: printNever, closed: printNever},
		{name: "no afterprint, page is shown again", onPrint: `p.fire("beforeprint"); setTimeout(() => p.fire("visibilitychange"), 0);`, open: printNever, closed: printNever},
		{name: "no afterprint, user taps the page", onPrint: `p.fire("beforeprint"); setTimeout(() => p.fire("pointerdown"), 0);`, open: printNever, closed: printNever},
		{name: "no afterprint, user types", onPrint: `p.fire("beforeprint"); setTimeout(() => p.fire("keydown"), 0);`, open: printNever, closed: printNever},
		{name: "no afterprint and no sign of the user", onPrint: `p.fire("beforeprint");`, open: printNever, closed: printSoon},
		{name: "print ignored", onPrint: ``, open: printSoon, closed: printNever, wantErr: device.ErrUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := fakePage(t, tc.onPrint)
			err := device.PrintWithTiming(context.Background(), device.PrintOptions{Title: "  Invoice\n 7 "}, printNever, tc.open, tc.closed)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Print() = %v, want %v", err, tc.wantErr)
			}
			if got := page.Get("calls").Int(); got != 1 {
				t.Fatalf("window.print calls = %d, want 1", got)
			}
			if got := page.Get("titles").Index(0).String(); got != "Invoice 7" {
				t.Errorf("title while printing = %q, want %q", got, "Invoice 7")
			}
			checkPageRestored(t, page, "Invoices")
		})
	}
}

// TestPrintHiddenPageKeepsWaiting checks that the last-resort limit does not
// end the call while a full-screen print window hides the page.
func TestPrintHiddenPageKeepsWaiting(t *testing.T) {
	page := fakePage(t, `p.hiddenReads = 3; p.fire("beforeprint");`)
	if err := device.PrintWithTiming(context.Background(), device.PrintOptions{}, printNever, printNever, printSoon); err != nil {
		t.Fatalf("Print() = %v, want nil", err)
	}
	if left := page.Get("hiddenReads").Int(); left != -1 {
		t.Fatalf("hidden reads left = %d, want -1: the call must wait until the page is visible", left)
	}
	checkPageRestored(t, page, "Invoices")
}

func TestPrintErrorRestoresTitle(t *testing.T) {
	page := fakePage(t, `const e = new Error("blocked"); e.name = "SecurityError"; throw e;`)
	if err := device.PrintWithOptions(context.Background(), device.PrintOptions{Title: "Invoice 7"}); err == nil {
		t.Fatal("Print() = nil, want the error window.print threw")
	}
	if got := page.Get("titles").Index(0).String(); got != "Invoice 7" {
		t.Errorf("title while printing = %q, want %q", got, "Invoice 7")
	}
	checkPageRestored(t, page, "Invoices")
}

func TestPrintCancelRestoresTitle(t *testing.T) {
	page := fakePage(t, `p.fire("beforeprint"); p.opened();`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened := js.FuncOf(func(js.Value, []js.Value) any { cancel(); return nil })
	defer opened.Release()
	page.Set("opened", opened)

	err := device.PrintWithTiming(ctx, device.PrintOptions{Title: "Invoice 7"}, printNever, printNever, printNever)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Print() = %v, want context.Canceled", err)
	}
	checkPageRestored(t, page, "Invoices")

	// The next call must not be blocked by the cancelled one.
	page.Set("onPrint", js.Global().Get("Function").New("p", `p.fire("afterprint")`))
	if err := device.Print(context.Background()); err != nil {
		t.Fatalf("Print() after a cancelled call = %v, want nil", err)
	}
	if got := page.Get("titles").Index(1).String(); got != "Invoices" {
		t.Errorf("title without the option = %q, want the page's own", got)
	}
}

// TestPrintKeepsTitleThePageSet checks that a title the page writes while
// printing, for example after a navigation, is not overwritten.
func TestPrintKeepsTitleThePageSet(t *testing.T) {
	page := fakePage(t, `p.doc.title = "Customers"; p.fire("afterprint");`)
	if err := device.PrintWithOptions(context.Background(), device.PrintOptions{Title: "Invoice 7"}); err != nil {
		t.Fatal(err)
	}
	checkPageRestored(t, page, "Customers")
}

// TestPrintAfterPendingRenders checks what the page held when window.print ran.
func TestPrintAfterPendingRenders(t *testing.T) {
	tests := []struct {
		name  string
		write func(ctx context.Context, set func())
	}{
		{"microtask", func(ctx context.Context, set func()) { rx.BatchMicrotask(ctx, set) }},
		{"transition", func(ctx context.Context, set func()) { rx.Transition(ctx, set) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := fakePage(t, `p.fire("afterprint");`)
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			body := rx.New("screen")
			rx.WatchSync(ctx, func(tr *rx.Track) { page.Set("body", body.Get(tr)) })

			tc.write(ctx, func() { body.Set("paper") })
			if got := page.Get("body").String(); got != "screen" {
				t.Fatalf("body before Print = %q, want the update to be pending", got)
			}
			if err := device.Print(ctx); err != nil {
				t.Fatal(err)
			}
			if got := page.Get("seen").Index(0).String(); got != "paper" {
				t.Fatalf("body when window.print ran = %q, want %q", got, "paper")
			}
		})
	}

	t.Run("deferred value", func(t *testing.T) {
		page := fakePage(t, `p.fire("afterprint");`)
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		src := rx.New("screen")
		body := rx.Deferred(ctx, src.Get, rx.DeferredOptions{MaxDelay: 20 * time.Millisecond})
		rx.WatchSync(ctx, func(tr *rx.Track) { page.Set("body", body(tr)) })
		src.Set("paper")
		if err := device.Print(ctx); err != nil {
			t.Fatal(err)
		}
		if got := page.Get("seen").Index(0).String(); got != "paper" {
			t.Fatalf("body when window.print ran = %q, want %q", got, "paper")
		}
	})

	t.Run("open batch", func(t *testing.T) {
		page := fakePage(t, `p.fire("afterprint");`)
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		body := rx.New("screen")
		rx.WatchSync(ctx, func(tr *rx.Track) { page.Set("body", body.Get(tr)) })
		done := make(chan error, 1)
		turn := make(chan struct{})
		rx.Batch(ctx, func() {
			body.Set("paper")
			go func() { done <- device.Print(ctx) }()
			// Give Print a turn while the batch is still open.
			time.AfterFunc(0, func() { close(turn) })
			<-turn
			if got := page.Get("calls").Int(); got != 0 {
				t.Errorf("window.print calls inside the batch = %d, want 0", got)
			}
		})
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := page.Get("seen").Index(0).String(); got != "paper" {
			t.Fatalf("body when window.print ran = %q, want %q", got, "paper")
		}
	})
}

func TestPrintWaitsForPageLoad(t *testing.T) {
	page := fakePage(t, `p.fire("afterprint");`)
	page.Get("doc").Set("readyState", "interactive")
	// Print registers its load listener before it reads the state.
	js.Global().Call("setTimeout", js.Global().Get("Function").New("p", `p.callsAtLoad = p.calls; p.doc.readyState = "complete"; p.fire("load");`), 0, page)
	if err := device.Print(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := page.Get("callsAtLoad").Int(); got != 0 {
		t.Fatalf("window.print calls before load = %d, want 0", got)
	}
	checkPageRestored(t, page, "Invoices")
}

// TestPrintCallsTakeTurns checks that two calls with titles do not mix them up.
func TestPrintCallsTakeTurns(t *testing.T) {
	page := fakePage(t, `p.fire("beforeprint"); setTimeout(() => p.fire("afterprint"), 0);`)
	done := make(chan error, 2)
	for _, title := range []string{"A", "B"} {
		go func() { done <- device.PrintWithOptions(context.Background(), device.PrintOptions{Title: title}) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	titles := page.Get("titles")
	if a, b := titles.Index(0).String(), titles.Index(1).String(); a == b || a == "Invoices" || b == "Invoices" {
		t.Fatalf("titles while printing = %q, %q; want A and B", a, b)
	}
	checkPageRestored(t, page, "Invoices")
}

func TestPrintRefusesToBlockThePage(t *testing.T) {
	page := fakePage(t, `p.fire("afterprint");`)

	handlerCtx, exit := jsutil.WithEventDispatch(context.Background())
	err := device.Print(handlerCtx)
	exit()
	if !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
		t.Errorf("Print() in an event handler = %v, want ErrBlockingInEventHandler", err)
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rx.WatchSync(ctx, func(*rx.Track) {
		err = device.PrintWithTiming(ctx, device.PrintOptions{}, printSoon, printNever, printNever)
	})
	if !errors.Is(err, device.ErrPrintWhileRendering) {
		t.Errorf("Print() during a render = %v, want ErrPrintWhileRendering", err)
	}
	if got := page.Get("calls").Int(); got != 0 {
		t.Errorf("window.print calls = %d, want 0", got)
	}
	checkPageRestored(t, page, "Invoices")
}

func TestPrintUnavailable(t *testing.T) {
	// Node has no window.print, like a Web Worker.
	if err := device.Print(context.Background()); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("Print() without window.print = %v, want ErrUnavailable", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	page := fakePage(t, ``)
	if err := device.Print(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Print(canceled) = %v, want context.Canceled", err)
	}
	if got := page.Get("calls").Int(); got != 0 {
		t.Fatalf("window.print calls = %d, want 0", got)
	}
}
