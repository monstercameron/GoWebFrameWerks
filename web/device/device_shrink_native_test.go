//go:build !js || !wasm

package device

import (
	"context"
	"errors"
	"testing"
)

func TestShrinkNativeIsUnavailable(t *testing.T) {
	for name, data := range map[string][]byte{"large": testPNG(t, 33, 44), "unknown": []byte("hello"), "empty": nil} {
		f := NewMemoryFile(name, "image/png", data)
		if _, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 20}); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: got error %v, want ErrUnavailable", name, err)
		}
	}
}
