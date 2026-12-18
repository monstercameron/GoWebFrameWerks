//go:build js && wasm

package storage

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestLocalSignalFallbackWhenLocalStorageGetterThrows(t *testing.T) {
	global := js.Global()
	obj := global.Get("Object")
	origDesc := obj.Call("getOwnPropertyDescriptor", global, "localStorage")
	defer func() {
		if origDesc.IsUndefined() || origDesc.IsNull() {
			global.Get("Reflect").Call("deleteProperty", global, "localStorage")
		} else {
			obj.Call("defineProperty", global, "localStorage", origDesc)
		}
	}()

	throwingGetter := global.Get("Function").New(`throw new Error("SecurityError: blocked");`)
	desc := obj.New()
	desc.Set("get", throwingGetter)
	desc.Set("configurable", true)
	obj.Call("defineProperty", global, "localStorage", desc)

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sig := LocalSignal(ctx, "wasm_throwing_theme", "light")
	if got := sig.Peek(); got != "light" {
		t.Fatalf("initial Peek got %q, want %q", got, "light")
	}
	if err := sig.Err(rx.Untracked()); !errors.Is(err, ErrSecurity) {
		t.Fatalf("initial Err got %v, want ErrSecurity", err)
	}

	var observedVal string
	var observedErr error
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedVal = sig.Get(tr)
		observedErr = sig.Err(tr)
	})

	// Set must preserve the updated value in memory and report ErrSecurity without crashing.
	sig.Set("dark")
	if got := sig.Peek(); got != "dark" {
		t.Fatalf("Peek after Set got %q, want %q", got, "dark")
	}
	if observedVal != "dark" {
		t.Fatalf("reactive value got %q, want %q", observedVal, "dark")
	}
	if !errors.Is(observedErr, ErrSecurity) {
		t.Fatalf("reactive Err got %v, want ErrSecurity", observedErr)
	}
}
