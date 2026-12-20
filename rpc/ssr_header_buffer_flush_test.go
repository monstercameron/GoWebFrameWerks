//go:build !js || !wasm

package rpc

import (
	"net/http"
	"testing"
)

func TestSSRHeaderBufferFlushToSetsCacheControlOnce(t *testing.T) {
	buf := NewSSRHeaderBuffer()
	buf.headers["Cache-Control"] = []string{"no-cache", "private, max-age=60"}
	dst := make(http.Header)

	buf.FlushTo(dst)

	want := []string{"private, max-age=60"}
	if got := dst.Values("Cache-Control"); len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("Cache-Control values got %q, want %q", got, want)
	}
}
