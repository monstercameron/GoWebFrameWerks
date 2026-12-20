//go:build js && wasm

package app

import "testing"

func TestIssue25HTMLBufPoolIsRuntimeScoped(t *testing.T) {
	first := &wasmRuntime{}
	second := &wasmRuntime{}

	buf := first.getHTMLBuf()
	buf.writeString("first runtime")
	first.putHTMLBuf(buf)

	secondBuf := second.getHTMLBuf()
	if secondBuf == buf {
		t.Fatal("second runtime reused first runtime's buffer")
	}
	second.putHTMLBuf(secondBuf)

	reused := first.getHTMLBuf()
	if reused != buf {
		t.Fatal("first runtime did not reuse its own buffer")
	}
	if got := string(reused.buf); got != "" {
		t.Fatalf("got %q, want empty buffer", got)
	}
}
