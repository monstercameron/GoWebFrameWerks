//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// Cookie returns the value of the named cookie from document.cookie. Cookies
// marked HttpOnly are not visible to the browser, so they report false here.
func Cookie(_ context.Context, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return "", false
	}
	raw, panicVal := jsutil.SafeGet(doc, "cookie")
	if panicVal != nil || raw.Type() != js.TypeString {
		return "", false
	}
	for _, part := range strings.Split(raw.String(), ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && k == name {
			return v, true
		}
	}
	return "", false
}

// Header reports false in the browser: request headers exist only during SSR,
// where the render context carries them. It is present on both builds so
// shared components compile unchanged.
func Header(_ context.Context, _ string) (string, bool) {
	return "", false
}
