//go:build !js || !wasm

package tw

import (
	"io"
	"os"
	"testing"
)

func TestDefaultWarnDroppedTokenWritesStderr(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	orig := os.Stderr
	os.Stderr = w
	t.Cleanup(func() {
		os.Stderr = orig
		_ = r.Close()
		_ = w.Close()
	})

	defaultWarnDroppedToken("fw/tw: dropped unknown utility token: demo")
	if err := w.Close(); err != nil {
		t.Fatalf("close write pipe: %v", err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	const want = "fw/tw: dropped unknown utility token: demo\n"
	if string(data) != want {
		t.Fatalf("defaultWarnDroppedToken: got %q, want %q", string(data), want)
	}
}
