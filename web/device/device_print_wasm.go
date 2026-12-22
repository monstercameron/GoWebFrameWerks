//go:build js && wasm

package device

import (
	"context"
	"errors"
	"strings"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// errPrintWhileRendering is returned when the render that Print waits for does
// not finish, which is what happens when that render is waiting for Print.
var errPrintWhileRendering = errors.New("device: the page did not finish rendering; call Print from app.Go, not from an effect or a render")

// printTiming holds the waits of one print call. Tests shorten them.
type printTiming struct {
	// render bounds the wait for pending renders.
	render time.Duration
	// open is how long after window.print returned a beforeprint event may
	// still arrive. Without one by then, no window opened.
	open time.Duration
	// closed bounds the wait for a window that opened but never reported that
	// it closed. It does not run out while the page is hidden.
	closed time.Duration
}

var defaultPrintTiming = printTiming{render: 10 * time.Second, open: 2 * time.Second, closed: 2 * time.Minute}

// printSlot admits one print call at a time. A page has one print window and
// one document.title, so this belongs to the page and not to a Runtime.
var printSlot = make(chan struct{}, 1)

// PrintWithOptions opens the browser's print window for the page, once pending
// renders are on it, and returns when the window has closed. Signal writes made
// before the call are in the printed page. ctx must come from a component, so
// that the call can find its renders. A page that is still loading is printed
// after its load event, as browsers do themselves.
//
// It blocks, so call it from app.Go and not directly in an event handler or an
// effect. In an event handler it returns an error that says so. Calls made
// while another one is printing wait for their turn.
//
// Desktop browsers stop the page until the window closes. Mobile browsers
// return at once, so there the call waits for the afterprint event. Some of
// them send afterprint early or never. Without the event the call returns when
// the user is back on the page, and after two minutes on a visible page at the
// latest.
//
// It returns ErrUnavailable when there is no window.print, or when the browser
// ignores it, as sandboxed frames and some in-app browsers do. Cancelling ctx
// ends the wait with ctx's error, but cannot close the print window. The result
// does not say whether the user printed: browsers do not report that.
func PrintWithOptions(ctx context.Context, opts PrintOptions) error {
	return printPage(ctx, opts, defaultPrintTiming)
}

func printPage(ctx context.Context, opts PrintOptions, timing printTiming) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	win := js.Global()
	if !hasJSFunction(win, "print") || !hasJSFunction(win, "addEventListener") {
		return ErrUnavailable
	}
	doc, err := documentGlobalSafe()
	if err != nil {
		return err
	}
	devhook.AssertNotInEventDispatch(ctx, "device.Print")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}

	select {
	case printSlot <- struct{}{}:
		defer func() { <-printSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := awaitPageLoad(ctx, win, doc); err != nil {
		return err
	}
	if err := awaitRenders(ctx, timing.render); err != nil {
		return err
	}
	restore, err := overrideTitle(doc, opts.Title)
	if err != nil {
		return err
	}
	defer restore()
	return openPrintWindow(ctx, win, doc, timing)
}

// awaitPageLoad waits for the load event of a page that is still loading.
// Browsers put off window.print until then, with no way to see that they did.
func awaitPageLoad(ctx context.Context, win, doc js.Value) error {
	loaded := make(chan struct{}, 1)
	stop, err := listenJS(win, func(string) { signalPrint(loaded) }, "load")
	if err != nil {
		return err
	}
	defer stop()
	state, err := safeGetJS(doc, "readyState")
	if err != nil {
		return err
	}
	if state.Type() != js.TypeString || state.String() == "complete" {
		return nil
	}
	select {
	case <-loaded:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// awaitRenders returns once the updates pending in ctx's Runtime are in the
// DOM, including queued transitions and deferred values. A page whose deferred
// values never settle is printed as it is when limit runs out.
func awaitRenders(ctx context.Context, limit time.Duration) error {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	pending := rx.TransitionPending(ctx)
	for {
		rx.FlushMicrotasks(ctx)
		committed := make(chan struct{}, 1)
		rx.AfterCommit(ctx, func() { signalPrint(committed) })
		select {
		case <-committed:
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errPrintWhileRendering
		}
		if !pending(rx.Untracked()) {
			return ctx.Err()
		}
		turn := time.NewTimer(time.Millisecond)
		select {
		case <-turn.C:
		case <-ctx.Done():
			turn.Stop()
			return ctx.Err()
		case <-deadline.C:
			turn.Stop()
			return nil
		}
	}
}

// overrideTitle sets document.title and returns the function that puts the old
// one back. A title the page itself wrote in the meantime is left alone.
func overrideTitle(doc js.Value, title string) (restore func(), err error) {
	if strings.TrimSpace(title) == "" {
		return func() {}, nil
	}
	old, err := safeGetJS(doc, "title")
	if err != nil {
		return nil, err
	}
	if err := safeSetJS(doc, "title", title); err != nil {
		return nil, err
	}
	// The browser collapses white space, so compare with what it made of title.
	printed, err := safeGetJS(doc, "title")
	return func() {
		if now, nowErr := safeGetJS(doc, "title"); err == nil && nowErr == nil && !now.Equal(printed) {
			return
		}
		// Nothing useful can be done if the document refuses its own old title.
		_ = safeSetJS(doc, "title", old)
	}, nil
}

// openPrintWindow calls window.print and waits until its window has closed.
func openPrintWindow(ctx context.Context, win, doc js.Value, timing printTiming) error {
	opened := make(chan struct{}, 1)
	closed := make(chan struct{}, 1)
	stop, err := listenJS(win, func(event string) {
		if event == "beforeprint" {
			signalPrint(opened)
			return
		}
		signalPrint(closed)
	}, "beforeprint", "afterprint")
	if err != nil {
		return err
	}
	defer stop()

	if _, err := safeCallDeviceJS(win, "print"); err != nil {
		return err
	}
	select {
	case <-closed:
		return nil
	default:
	}

	// The browser returned with the window still open, or without opening one.
	back := make(chan struct{}, 1)
	onBack := func(event string) {
		if event != "visibilitychange" || !pageHidden(doc) {
			signalPrint(back)
		}
	}
	// The print window covers the page, so input to the page or focus on it
	// means that the window is gone.
	stopWin, err := listenJS(win, onBack, "focus", "pointerdown", "keydown")
	if err != nil {
		return err
	}
	defer stopWin()
	stopDoc, err := listenJS(doc, onBack, "visibilitychange")
	if err != nil {
		return err
	}
	defer stopDoc()

	noWindow := time.NewTimer(timing.open)
	defer noWindow.Stop()
	select {
	case <-closed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-opened:
	case <-noWindow.C:
		return ErrUnavailable
	}

	for {
		limit := time.NewTimer(timing.closed)
		select {
		case <-closed:
		case <-back:
		case <-ctx.Done():
			limit.Stop()
			return ctx.Err()
		case <-limit.C:
			if pageHidden(doc) {
				continue
			}
		}
		limit.Stop()
		return nil
	}
}

func pageHidden(doc js.Value) bool {
	state, err := safeGetJS(doc, "visibilityState")
	return err == nil && state.Type() == js.TypeString && state.String() == "hidden"
}

// signalPrint marks ch without blocking the JS callback that calls it.
func signalPrint(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// listenJS calls fn with the event's type for every named event on target,
// until stop is called.
func listenJS(target js.Value, fn func(event string), events ...string) (stop func(), err error) {
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			if name, err := safeGetJS(args[0], "type"); err == nil && name.Type() == js.TypeString {
				fn(name.String())
			}
		}
		return nil
	})
	stop = func() {
		for _, event := range events {
			// A target that is going away has nothing left to unregister.
			_, _ = safeCallDeviceJS(target, "removeEventListener", event, cb)
		}
		cb.Release()
	}
	for _, event := range events {
		if _, err := safeCallDeviceJS(target, "addEventListener", event, cb); err != nil {
			stop()
			return nil, err
		}
	}
	return stop, nil
}
