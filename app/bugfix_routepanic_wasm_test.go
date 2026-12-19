//go:build js && wasm

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestBugfixWasmMountRoutePanicReachesOnError covers the client mount path: a
// route page that panics on first render must reach app.WithOnError (the error
// used to be discarded and the page went blank with no observer call), and the
// mount must keep running instead of crashing the Wasm runtime.
func TestBugfixWasmMountRoutePanicReachesOnError(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	env.body.appendChild(rootEl)

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		panic("bugfix mount boom")
	})

	reported := make(chan error, 1)
	a := New(mux, WithOnError(func(_ context.Context, err error) {
		select {
		case reported <- err:
		default:
		}
	}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- a.MountContext(ctx, "#app")
	}()

	var got error
	select {
	case got = <-reported:
	case err := <-errCh:
		t.Fatalf("MountContext returned %v before the route panic was reported", err)
	}
	var fc interface{ FWCode() string }
	if !errors.As(got, &fc) || fc.FWCode() != "FW-CONC-PANIC" {
		t.Fatalf("reported error: got %v, want code FW-CONC-PANIC", got)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("MountContext returned %v, want nil", err)
	}
}
