//go:build js && wasm

package device

import (
	"syscall/js"
	"testing"
)

// A custom element can expose a files list of its own objects, which need not
// have every File property.
func TestFilesFromRawMissingProperties(t *testing.T) {
	list := js.Global().Get("JSON").Call("parse", `[{"name":"a.txt"},{"name":"b.txt","size":3}]`)
	got := filesFromRaw(list)
	if len(got) != 2 || got[0].Name != "a.txt" || got[0].Type != "" || got[0].Size != 0 || got[1].Size != 3 || got[1].LastModified != 0 {
		t.Fatalf("got %+v, want a.txt without a size and b.txt with size 3", got)
	}
}
