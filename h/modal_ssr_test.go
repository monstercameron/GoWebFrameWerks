//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestModalDialogServerRenderClosedWithoutBody(t *testing.T) {
	open := rx.New(false)
	out := app.RenderNodeSSR(context.Background(), h.ModalDialog(open,
		h.ID("dlg"),
		h.ModalBody(open, func(context.Context) h.Node { return h.P(h.T("secret body")) }),
	), nil, nil, nil)
	if !strings.Contains(out, `<dialog`) || !strings.Contains(out, `id="dlg"`) {
		t.Fatalf("SSR output lacks the dialog:\n%s", out)
	}
	if strings.Contains(out, " open") {
		t.Fatalf("SSR output opens the dialog:\n%s", out)
	}
	if strings.Contains(out, "secret body") {
		t.Fatalf("SSR output renders the body of a closed dialog:\n%s", out)
	}
}

func TestModalDialogNilSignalIsPlainDialog(t *testing.T) {
	out := app.RenderNodeSSR(context.Background(), h.ModalDialog(nil, h.ID("dlg"), h.T("x")), nil, nil, nil)
	if !strings.Contains(out, `<dialog`) || !strings.Contains(out, ">x</dialog>") {
		t.Fatalf("SSR output for a nil signal:\n%s", out)
	}
}
