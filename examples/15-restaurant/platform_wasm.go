//go:build js && wasm

package restaurant

import (
	"runtime/debug"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
)

// init lets the heap grow to nine times what is live before a collection runs.
// A Go wasm collection is one pause on the only thread: about 150 ms for a heap
// of a few megabytes in Chromium, and the evening simulation allocates enough
// to trigger one every second at x50, each a long task. The live heap stays
// under 25 MB, so the extra room is small, and the pause comes about a tenth as often.
func init() { debug.SetGCPercent(800) }

// domNodes counts the elements in the document.
func domNodes() int {
	return js.Global().Get("document").Call("getElementsByTagName", "*").Get("length").Int()
}

func ownerCount() int { return devtools.ActiveOwnerCount() }

// setDocTheme sets data-theme and color-scheme on the root element so dialogs
// and toasts rendered into the portal root pick up the same theme.
func setDocTheme(theme string) {
	root := js.Global().Get("document").Get("documentElement")
	root.Call("setAttribute", "data-theme", theme)
	scheme := theme
	if theme == "contrast" {
		scheme = "dark"
	}
	root.Get("style").Set("colorScheme", scheme)
}

// printPage opens the browser print dialog.
func printPage() { js.Global().Call("print") }

// setLocaleCookie remembers the language for the server, which negotiates it
// from the fw_locale cookie when it renders the next page.
func setLocaleCookie(locale string) {
	js.Global().Get("document").Set("cookie", "fw_locale="+locale+"; path=/; max-age=31536000; SameSite=Lax")
}

// onPageHide runs fn when the page is hidden or about to unload, which is the
// last moment a save can still reach storage. One listener per event serves
// the whole app, and it lives as long as the page does.
func onPageHide(fn func()) {
	cb := js.FuncOf(func(js.Value, []js.Value) any {
		fn()
		return nil
	})
	js.Global().Call("addEventListener", "pagehide", cb)
	js.Global().Get("document").Call("addEventListener", "visibilitychange", js.FuncOf(func(js.Value, []js.Value) any {
		if js.Global().Get("document").Get("visibilityState").String() == "hidden" {
			fn()
		}
		return nil
	}))
}

// reportCrash records a screen that failed to render in the browser console,
// where support staff and error collectors can find it. The error boundary
// has already shown the person a way back to the floor.
func reportCrash(err error) {
	js.Global().Get("console").Call("error", "brasa: screen failed: "+err.Error())
}

// markReturning leaves the cookie that tells the server this browser holds
// saved service state, so its next page load is not rendered on the server.
func markReturning() {
	js.Global().Get("document").Set("cookie", ReturningCookie+"=1; path=/; max-age=31536000; SameSite=Lax")
}

// docHidden reports whether the browser tab is in the background.
func docHidden() bool {
	return js.Global().Get("document").Get("visibilityState").String() == "hidden"
}

// dialogOpen reports whether a modal dialog is showing, so single-key
// shortcuts leave the dialog's own keys alone.
func dialogOpen() bool {
	return !js.Global().Get("document").Call("querySelector", `dialog[open], [role="dialog"]`).IsNull()
}

// focusByTestID moves focus to the input marked with the test id, or to the
// control itself when it is not a wrapper. It reports whether anything took focus.
func focusByTestID(id string) bool {
	el := js.Global().Get("document").Call("querySelector", `[data-testid="`+id+`"]`)
	if el.IsNull() {
		return false
	}
	if in := el.Call("querySelector", "input, textarea"); !in.IsNull() {
		el = in
	}
	el.Call("focus")
	return true
}
