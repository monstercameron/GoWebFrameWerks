//go:build js && wasm

package h

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// createPreviewURL calls URL.createObjectURL once for a Blob or File and
// registers URL.revokeObjectURL on the owner in ctx. It returns "" for any
// other value, and without an owner, so no object URL is ever left unrevoked.
func createPreviewURL(ctx context.Context, blob any) string {
	v, ok := blob.(js.Value)
	if !ok || v.Type() != js.TypeObject {
		return ""
	}
	owner, ok := rx.OwnerFromContext(ctx)
	if !ok {
		return ""
	}
	if b := js.Global().Get("Blob"); b.Type() != js.TypeFunction || !v.InstanceOf(b) {
		return ""
	}
	urlAPI := js.Global().Get("URL")
	u := urlAPI.Call("createObjectURL", v).String()
	owner.OnCleanup(func() { urlAPI.Call("revokeObjectURL", u) })
	return u
}
