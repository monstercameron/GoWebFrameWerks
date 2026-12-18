//go:build !js || !wasm

package interop_test

import (
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func TestSafeGetAndSafeSetNativeStubs(t *testing.T) {
	if interop.IsBrowser() {
		t.Skip("native stub behavior test skipped in browser runtime")
	}

	val, err := interop.SafeGet(nil, "localStorage")
	if val != nil {
		t.Fatalf("SafeGet(nil, localStorage) val = %v, want nil", val)
	}
	if !errors.Is(err, interop.ErrUnavailable) {
		t.Fatalf("SafeGet(nil, localStorage) err = %v, want ErrUnavailable", err)
	}

	val, err = interop.SafeGet(map[string]any{"a": 1}, "a")
	if val != nil {
		t.Fatalf("SafeGet(map, a) val = %v, want nil", val)
	}
	if !errors.Is(err, interop.ErrUnavailable) {
		t.Fatalf("SafeGet(map, a) err = %v, want ErrUnavailable", err)
	}

	if err := interop.SafeSet(nil, "document", "x"); !errors.Is(err, interop.ErrUnavailable) {
		t.Fatalf("SafeSet(nil, document, x) err = %v, want ErrUnavailable", err)
	}
	if err := interop.SafeSet(struct{}{}, "prop", 42); !errors.Is(err, interop.ErrUnavailable) {
		t.Fatalf("SafeSet(struct, prop, 42) err = %v, want ErrUnavailable", err)
	}
}
