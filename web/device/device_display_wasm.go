//go:build js && wasm

package device

import (
	"context"

	"sync"

	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// RequestPointerLock requests pointer lock on the mounted DOM element referenced by el.
func RequestPointerLock(el *h.ElRef) error {
	if el == nil {
		return ErrUnavailable
	}
	jsEl, ok := el.JS()
	if !ok || jsEl.IsUndefined() || jsEl.IsNull() {
		return ErrUnavailable
	}
	res, err := safeCallDeviceJS(jsEl, "requestPointerLock")
	if err != nil {
		return err
	}
	suppressUnhandledPromise(res)
	return nil
}

// ExitPointerLock exits pointer lock via document.exitPointerLock().
func ExitPointerLock() error {
	doc, err := documentGlobalSafe()
	if err != nil {
		return err
	}
	res, err := safeCallDeviceJS(doc, "exitPointerLock")
	if err != nil {
		return err
	}
	suppressUnhandledPromise(res)
	return nil
}

func readPointerLockedJS() bool {
	doc, err := documentGlobalSafe()
	if err != nil {
		return false
	}
	ple, err := safeGetJS(doc, "pointerLockElement")
	if err != nil {
		return false
	}
	return !ple.IsUndefined() && !ple.IsNull()
}

// PointerLocked returns a reactive rx.Getter[bool] tracking document.pointerLockElement
// via pointerlockchange events, releasing its listener on ctx.Done() or rx.Owner disposal.
func PointerLocked(ctx context.Context) rx.Getter[bool] {
	sig := rx.New(readPointerLockedJS())
	if scopeClosed(ctx) {
		return sig.Get
	}
	doc, err := documentGlobalSafe()
	if err != nil || !hasJSFunction(doc, "addEventListener") {
		return sig.Get
	}
	onChange := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(readPointerLockedJS())
		return nil
	})
	if _, err := safeCallDeviceJS(doc, "addEventListener", "pointerlockchange", onChange); err != nil {
		onChange.Release()
		return sig.Get
	}
	bindCleanup(ctx, func() {
		if hasJSFunction(doc, "removeEventListener") {
			_, _ = safeCallDeviceJS(doc, "removeEventListener", "pointerlockchange", onChange)
		}
		onChange.Release()
	})
	return sig.Get
}

func shareDataToJS(data ShareData) js.Value {
	obj := js.Global().Get("Object").New()
	if data.Title != "" {
		obj.Set("title", data.Title)
	}
	if data.Text != "" {
		obj.Set("text", data.Text)
	}
	if data.URL != "" {
		obj.Set("url", data.URL)
	}
	return obj
}

// CanShare reports whether navigator.canShare accepts data.
func CanShare(data ShareData) bool {
	nav, ok := navigatorGlobal()
	if !ok {
		return false
	}
	if nav.Get("canShare").Type() != js.TypeFunction {
		return false
	}
	return nav.Call("canShare", shareDataToJS(data)).Bool()
}

// Share invokes navigator.share with the provided ShareData.
func Share(ctx context.Context, data ShareData) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	nav, ok := navigatorGlobal()
	if !ok || nav.Get("share").Type() != js.TypeFunction {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.Share")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	_, err := awaitPromise(ctx, nav.Call("share", shareDataToJS(data)))
	return err
}

// IsFullscreen reports whether document.fullscreenElement is non-null.
func IsFullscreen() bool {
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return false
	}
	el := doc.Get("fullscreenElement")
	return !el.IsUndefined() && !el.IsNull()
}

// RequestFullscreen calls document.documentElement.requestFullscreen().
func RequestFullscreen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return ErrUnavailable
	}
	root := doc.Get("documentElement")
	if root.IsUndefined() || root.IsNull() || root.Get("requestFullscreen").Type() != js.TypeFunction {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.RequestFullscreen")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	_, err := awaitPromise(ctx, root.Call("requestFullscreen"))
	return err
}

// ExitFullscreen calls document.exitFullscreen().
func ExitFullscreen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() || doc.Get("exitFullscreen").Type() != js.TypeFunction {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.ExitFullscreen")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	_, err := awaitPromise(ctx, doc.Call("exitFullscreen"))
	return err
}

// WakeLockSentinel represents an active browser WakeLockSentinel.
type WakeLockSentinel struct {
	mu         sync.Mutex
	released   bool
	jsSentinel js.Value
}

// Release releases the screen wake lock.
func (w *WakeLockSentinel) Release(ctx context.Context) error {
	if w == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	devhook.AssertNotInEventDispatch(ctx, "device.WakeLockSentinel.Release")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	w.mu.Lock()
	if w.released {
		w.mu.Unlock()
		return nil
	}
	w.released = true
	s := w.jsSentinel
	w.mu.Unlock()

	if s.IsUndefined() || s.IsNull() || s.Get("release").Type() != js.TypeFunction {
		return nil
	}
	_, err := awaitPromise(ctx, s.Call("release"))
	return err
}

// RequestWakeLock requests a screen wake lock via navigator.wakeLock.request("screen").
func RequestWakeLock(ctx context.Context) (*WakeLockSentinel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return nil, ErrUnavailable
	}
	wl := nav.Get("wakeLock")
	if wl.IsUndefined() || wl.IsNull() || wl.Get("request").Type() != js.TypeFunction {
		return nil, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.RequestWakeLock")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	val, err := awaitPromise(ctx, wl.Call("request", "screen"))
	if err != nil {
		return nil, err
	}
	return &WakeLockSentinel{jsSentinel: val}, nil
}

// QueryPermission queries navigator.permissions.query for the named permission.
func QueryPermission(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if name == "" {
		return "", ErrEmptyPermission
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return "", ErrUnavailable
	}
	perms := nav.Get("permissions")
	if perms.IsUndefined() || perms.IsNull() || perms.Get("query").Type() != js.TypeFunction {
		return "", ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.QueryPermission")
	if jsutil.InEventDispatch(ctx) {
		return "", jsutil.ErrBlockingInEventHandler
	}
	desc := js.Global().Get("Object").New()
	desc.Set("name", name)
	status, err := awaitPromise(ctx, perms.Call("query", desc))
	if err != nil {
		return "", err
	}
	return status.Get("state").String(), nil
}
