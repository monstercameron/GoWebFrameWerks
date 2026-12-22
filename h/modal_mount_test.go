//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// modalBody is the dialog content used by the mount tests.
func modalBody(open *rx.Signal[bool]) h.Node {
	return h.ModalDialog(open, h.ID("dlg"),
		h.ModalBody(open, func(context.Context) h.Node { return h.P(h.T("body text")) }),
	)
}

func TestModalDialogOpensAfterMountWhenSignalTrue(t *testing.T) {
	open := rx.New(true)
	dom := testkit.Mount(t, func(context.Context) h.Node { return modalBody(open) })
	dlg := dom.ByTestID("dlg")
	if !dlg.Exists() {
		dlg = dom.QueryAll("dialog")[0]
	}
	if _, ok := dlg.Attr("open"); !ok {
		t.Fatal("dialog that starts open has no open attribute after mount")
	}
	if got := dom.Text(); !strings.Contains(got, "body text") {
		t.Fatalf("open dialog text %q, want the body", got)
	}
}

func TestModalDialogStartsClosedWithoutBody(t *testing.T) {
	open := rx.New(false)
	dom := testkit.Mount(t, func(context.Context) h.Node { return modalBody(open) })
	dialogs := dom.QueryAll("dialog")
	if len(dialogs) != 1 {
		t.Fatalf("dialogs = %d, want 1", len(dialogs))
	}
	if _, ok := dialogs[0].Attr("open"); ok {
		t.Fatal("closed dialog has an open attribute")
	}
	if got := dom.Text(); strings.Contains(got, "body text") {
		t.Fatalf("closed dialog renders its body: %q", got)
	}
}

func TestModalDialogSignalTrueShowsDialog(t *testing.T) {
	open := rx.New(false)
	dom := testkit.Mount(t, func(context.Context) h.Node { return modalBody(open) })
	open.Set(true)
	dom.Flush()
	dialogs := dom.QueryAll("dialog")
	if _, ok := dialogs[0].Attr("open"); !ok {
		t.Fatal("setting the signal to true did not open the dialog")
	}
	if got := dom.Text(); !strings.Contains(got, "body text") {
		t.Fatalf("opened dialog text %q, want the body", got)
	}
}

func TestModalDialogCancelAndCloseWriteFalse(t *testing.T) {
	for _, event := range []string{"cancel", "close"} {
		t.Run(event, func(t *testing.T) {
			open := rx.New(true)
			dom := testkit.Mount(t, func(context.Context) h.Node { return modalBody(open) })
			dom.QueryAll("dialog")[0].DispatchEvent(event, view.EventData{})
			if open.Peek() {
				t.Fatalf("%s event left the signal true", event)
			}
			if got := dom.Text(); strings.Contains(got, "body text") {
				t.Fatalf("body still rendered after %s: %q", event, got)
			}
		})
	}
}

func TestModalDialogCloseWhileSignalFalseIsIgnored(t *testing.T) {
	open := rx.New(false)
	dom := testkit.Mount(t, func(context.Context) h.Node { return modalBody(open) })
	dom.QueryAll("dialog")[0].DispatchEvent("close", view.EventData{})
	dom.QueryAll("dialog")[0].DispatchEvent("cancel", view.EventData{})
	if open.Peek() {
		t.Fatal("close or cancel on a closed dialog turned the signal true")
	}
}

// TestModalDialogUnmountClearsSignal checks that a dialog removed while open
// sets its signal to false, so mounting it again does not reopen it.
func TestModalDialogUnmountClearsSignal(t *testing.T) {
	show := rx.New(true)
	open := rx.New(true)
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.If(show.Get, func(context.Context) h.Node { return modalBody(open) })
	})
	if len(dom.QueryAll("dialog")) != 1 {
		t.Fatal("dialog did not mount")
	}
	show.Set(false)
	dom.Flush()
	if open.Peek() {
		t.Fatal("unmounting an open dialog left the signal true")
	}
	show.Set(true)
	dom.Flush()
	dialogs := dom.QueryAll("dialog")
	if len(dialogs) != 1 {
		t.Fatalf("dialogs after remount = %d, want 1", len(dialogs))
	}
	if _, ok := dialogs[0].Attr("open"); ok {
		t.Fatal("remounted dialog reopened although its signal is false")
	}
}

func TestModalBodyNilInputsRenderNothing(t *testing.T) {
	open := rx.New(true)
	empty := app.RenderNodeSSR(context.Background(), h.Div(), nil, nil, nil)
	out := app.RenderNodeSSR(context.Background(), h.Div(
		h.ModalBody(nil, func(context.Context) h.Node { return h.T("nil signal") }),
		h.ModalBody(open, nil),
	), nil, nil, nil)
	if strings.Contains(out, "nil signal") {
		t.Fatalf("ModalBody with a nil signal rendered its callback: %s", out)
	}
	if out != empty {
		t.Fatalf("nil ModalBody inputs rendered %q, want the same as an empty div %q", out, empty)
	}
}

func TestModalDialogServerRenderOpenEscapesBody(t *testing.T) {
	open := rx.New(true)
	out := app.RenderNodeSSR(context.Background(), h.ModalDialog(open,
		h.ModalBody(open, func(context.Context) h.Node { return h.P(h.T(`<img src=x onerror="alert(1)">`)) }),
	), nil, nil, nil)
	if !strings.Contains(out, "&lt;img") {
		t.Fatalf("hostile body text was not escaped: %s", out)
	}
	if strings.Contains(out, "<img") {
		t.Fatalf("hostile body text produced an element: %s", out)
	}
}
