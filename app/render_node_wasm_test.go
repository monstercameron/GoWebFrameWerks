//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestRenderNodeSSRWasmStubPanicsWithCode checks that the js/wasm stub fails with
// a coded error, so a call from the wrong build is found at once.
func TestRenderNodeSSRWasmStubPanicsWithCode(t *testing.T) {
	var got any
	func() {
		defer func() { got = recover() }()
		RenderNodeSSR(context.Background(), nil, nil, nil, nil)
	}()
	err, ok := got.(error)
	if !ok {
		t.Fatalf("panic value = %T, want error", got)
	}
	code, ok := errcode.CodeOf(err)
	if !ok || code != errcode.AppInvalidConfig {
		t.Fatalf("code = %q (found %v), want %q", code, ok, errcode.AppInvalidConfig)
	}
}
