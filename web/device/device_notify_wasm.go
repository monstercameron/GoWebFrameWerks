//go:build js && wasm

package device

import (
	"context"
	"errors"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// RequestNotificationPermission requests permission via Notification.requestPermission.
func RequestNotificationPermission(ctx context.Context) (NotificationPermission, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return NotificationDefault, err
	}
	notif, err := safeGetJS(nil, "Notification")
	if err != nil {
		return NotificationDenied, err
	}
	if notif.IsUndefined() || notif.IsNull() || !hasJSFunction(notif, "requestPermission") {
		return NotificationDenied, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.RequestNotificationPermission")
	if jsutil.InEventDispatch(ctx) {
		return NotificationDefault, jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(notif, "requestPermission")
	if err != nil {
		return NotificationDefault, err
	}
	val, err := awaitPromise(ctx, p)
	if err != nil {
		return NotificationDefault, err
	}
	return NotificationPermission(val.String()), nil
}

// NotificationHandle represents an active browser notification that can be closed.
type NotificationHandle struct {
	mu          sync.Mutex
	closed      bool
	onClick     func()
	onClose     func()
	jsNotif     js.Value
	clickFn     js.Func
	hasClickFn  bool
	closeFn     js.Func
	hasCloseFn  bool
	releaseOnce sync.Once
	stopCleanup func()
}

// callbacks returns the caller's callbacks, or nil after dropCallbacks.
func (h *NotificationHandle) callbacks() (onClick, onClose func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.onClick, h.onClose
}

// dropCallbacks forgets the caller's callbacks and leaves the URL working.
func (h *NotificationHandle) dropCallbacks() {
	h.mu.Lock()
	h.onClick, h.onClose = nil, nil
	h.mu.Unlock()
}

func (h *NotificationHandle) releaseCallbacks() {
	if h == nil {
		return
	}
	h.releaseOnce.Do(func() {
		if !h.jsNotif.IsUndefined() && !h.jsNotif.IsNull() {
			if h.hasClickFn {
				_ = safeSetJS(h.jsNotif, "onclick", nil)
			}
			if h.hasCloseFn {
				_ = safeSetJS(h.jsNotif, "onclose", nil)
			}
		}
		if h.hasClickFn {
			h.clickFn.Release()
			h.hasClickFn = false
		}
		if h.hasCloseFn {
			h.closeFn.Release()
			h.hasCloseFn = false
		}
	})
}

// Close dismisses the notification and releases any attached JS callback resources.
func (h *NotificationHandle) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	notif := h.jsNotif
	stopCleanup := h.stopCleanup
	h.mu.Unlock()

	if !notif.IsUndefined() && !notif.IsNull() && hasJSFunction(notif, "close") {
		_, _ = safeCallDeviceJS(notif, "close")
	}
	if stopCleanup != nil {
		stopCleanup()
	}
	h.releaseCallbacks()
}

func notificationOptionsToJS(opts NotificationOptions, allowActions bool) (js.Value, error) {
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil {
		return js.Undefined(), err
	}
	if objCtor.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	jsOpts, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return js.Undefined(), err
	}
	if opts.Body != "" {
		_ = safeSetJS(jsOpts, "body", opts.Body)
	}
	if opts.Icon != "" {
		_ = safeSetJS(jsOpts, "icon", opts.Icon)
	}
	if opts.Badge != "" {
		_ = safeSetJS(jsOpts, "badge", opts.Badge)
	}
	if opts.Image != "" {
		_ = safeSetJS(jsOpts, "image", opts.Image)
	}
	if opts.Tag != "" {
		_ = safeSetJS(jsOpts, "tag", opts.Tag)
	}
	if opts.Lang != "" {
		_ = safeSetJS(jsOpts, "lang", opts.Lang)
	}
	if opts.Dir != "" {
		_ = safeSetJS(jsOpts, "dir", opts.Dir)
	}
	if opts.URL != "" {
		// The shape that the service worker of web/pwa reads on a press.
		if data, dErr := safeNewDeviceJS(objCtor); dErr == nil {
			_ = safeSetJS(data, "url", opts.URL)
			_ = safeSetJS(data, "data", opts.Data)
			_ = safeSetJS(jsOpts, "data", data)
		}
	} else if opts.Data != "" {
		_ = safeSetJS(jsOpts, "data", opts.Data)
	}
	if opts.Silent {
		_ = safeSetJS(jsOpts, "silent", true)
	}
	if opts.RequireInteraction {
		_ = safeSetJS(jsOpts, "requireInteraction", true)
	}
	if opts.Renotify {
		_ = safeSetJS(jsOpts, "renotify", true)
	}
	if allowActions && len(opts.Actions) > 0 {
		arrCtor, arrErr := safeGetJS(nil, "Array")
		if arrErr == nil && arrCtor.Type() == js.TypeFunction {
			if actionsArr, aErr := safeNewDeviceJS(arrCtor, len(opts.Actions)); aErr == nil {
				for i, act := range opts.Actions {
					if actObj, oErr := safeNewDeviceJS(objCtor); oErr == nil {
						_ = safeSetJS(actObj, "action", act.Action)
						_ = safeSetJS(actObj, "title", act.Title)
						if act.Icon != "" {
							_ = safeSetJS(actObj, "icon", act.Icon)
						}
						actionsArr.SetIndex(i, actObj)
					}
				}
				_ = safeSetJS(jsOpts, "actions", actionsArr)
			}
		}
	}
	return jsOpts, nil
}

func activeServiceWorkerRegistration(ctx context.Context) (js.Value, bool, error) {
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return js.Undefined(), false, nil
	}
	sw, err := safeGetJS(nav, "serviceWorker")
	if err != nil || sw.IsUndefined() || sw.IsNull() || !hasJSFunction(sw, "getRegistration") {
		return js.Undefined(), false, nil
	}
	devhook.AssertNotInEventDispatch(ctx, "device.ShowNotification")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), false, jsutil.ErrBlockingInEventHandler
	}
	regP, err := safeCallDeviceJS(sw, "getRegistration")
	if err != nil {
		return js.Undefined(), false, nil
	}
	reg, err := awaitPromise(ctx, regP)
	if err != nil {
		if errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			return js.Undefined(), false, err
		}
		if ctx != nil && ctx.Err() != nil {
			return js.Undefined(), false, ctx.Err()
		}
		return js.Undefined(), false, nil
	}
	if reg.IsUndefined() || reg.IsNull() || !hasJSFunction(reg, "showNotification") {
		return js.Undefined(), false, nil
	}
	// If the registration explicitly reports active === null, no active worker
	// can display notifications yet.
	if activeVal, aErr := safeGetJS(reg, "active"); aErr == nil && activeVal.IsNull() {
		return js.Undefined(), false, nil
	}
	return reg, true, nil
}

func showNotificationViaServiceWorker(ctx context.Context, opts NotificationOptions) (*NotificationHandle, bool, error) {
	reg, ok, ctxErr := activeServiceWorkerRegistration(ctx)
	if ctxErr != nil {
		return nil, true, ctxErr
	}
	if !ok {
		return nil, false, nil
	}
	jsOpts, err := notificationOptionsToJS(opts, true)
	if err != nil {
		return nil, true, err
	}
	p, err := safeCallDeviceJS(reg, "showNotification", opts.Title, jsOpts)
	if err != nil {
		return nil, true, err
	}
	if hasJSFunction(p, "then") {
		if _, err := awaitPromise(ctx, p); err != nil {
			return nil, true, err
		}
	}
	return &NotificationHandle{}, true, nil
}

func showNotificationViaConstructor(ctx context.Context, notifCtor js.Value, opts NotificationOptions) (*NotificationHandle, error) {
	jsOpts, err := notificationOptionsToJS(opts, false)
	if err != nil {
		return nil, err
	}
	instance, err := safeNewDeviceJS(notifCtor, opts.Title, jsOpts)
	if err != nil {
		return nil, err
	}
	handle := &NotificationHandle{jsNotif: instance}
	if opts.URL == "" && opts.OnClick == nil && opts.OnClose == nil {
		return handle, nil
	}
	handle.onClick, handle.onClose = opts.OnClick, opts.OnClose
	if opts.URL != "" || opts.OnClick != nil {
		url := opts.URL
		handle.clickFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			if onClick, _ := handle.callbacks(); onClick != nil {
				onClick()
			}
			if url != "" {
				openNotificationURL(url)
				// The service worker closes a pressed notification too. The close
				// event then runs OnClose and releases the handlers.
				_, _ = safeCallDeviceJS(instance, "close")
			}
			return nil
		})
		handle.hasClickFn = true
		_ = safeSetJS(instance, "onclick", handle.clickFn)
	}
	handle.closeFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if _, onClose := handle.callbacks(); onClose != nil {
			onClose()
		}
		handle.mu.Lock()
		handle.closed = true
		stopCleanup := handle.stopCleanup
		handle.mu.Unlock()
		if stopCleanup != nil {
			stopCleanup()
		}
		handle.releaseCallbacks()
		return nil
	})
	handle.hasCloseFn = true
	_ = safeSetJS(instance, "onclose", handle.closeFn)
	cleanup := handle.releaseCallbacks
	if opts.URL != "" {
		// The address must still open after the component that showed the
		// notification is gone, so only the callbacks end with its scope.
		cleanup = handle.dropCallbacks
	}
	handle.stopCleanup = bindCleanup(ctx, cleanup)
	return handle, nil
}

// ShowNotification displays a browser notification with strict permission validation,
// preferring an active ServiceWorker registration (required on Android Chrome) and
// falling back safely to the Notification constructor.
func ShowNotification(ctx context.Context, title, body string) error {
	_, err := ShowNotificationWithOptions(ctx, NotificationOptions{
		Title: title,
		Body:  body,
	})
	return err
}

// ShowNotificationWithOptions displays a rich browser notification and returns a
// handle for closing it and cleaning up attached click/close callbacks.
func ShowNotificationWithOptions(ctx context.Context, opts NotificationOptions) (*NotificationHandle, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	notifCtor, err := safeGetJS(nil, "Notification")
	if err != nil {
		return nil, err
	}
	if notifCtor.IsUndefined() || notifCtor.IsNull() {
		return nil, ErrUnavailable
	}
	permVal, err := safeGetJS(notifCtor, "permission")
	if err != nil {
		return nil, err
	}
	if permVal.Type() != js.TypeString || permVal.String() != string(NotificationGranted) {
		return nil, ErrPermissionDenied
	}

	if opts.URL != "" {
		if opts.URL, err = resolveNotificationURL(opts.URL); err != nil {
			return nil, err
		}
	}

	// Prefer active ServiceWorkerRegistration.showNotification when callbacks
	// aren't needed or persistent actions are supplied (works on Android Chrome
	// where `new Notification(...)` throws TypeError).
	if (opts.OnClick == nil && opts.OnClose == nil) || len(opts.Actions) > 0 {
		if handle, usedSW, swErr := showNotificationViaServiceWorker(ctx, opts); usedSW {
			return handle, swErr
		}
		return showNotificationViaConstructor(ctx, notifCtor, opts)
	}

	// When click/close callbacks are requested, try the Notification constructor
	// first so interactive handlers can be wired, and fall back to an active
	// ServiceWorker registration if `new Notification(...)` throws (Android Chrome).
	handle, ctorErr := showNotificationViaConstructor(ctx, notifCtor, opts)
	if ctorErr == nil {
		return handle, nil
	}
	if swHandle, usedSW, swErr := showNotificationViaServiceWorker(ctx, opts); usedSW {
		return swHandle, swErr
	}
	return nil, ctorErr
}

// SetAppBadge sets the application badge count via navigator.setAppBadge.
// If count <= 0, ClearAppBadge is called instead.
func SetAppBadge(ctx context.Context, count int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if count <= 0 {
		return ClearAppBadge(ctx)
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return err
	}
	devhook.AssertNotInEventDispatch(ctx, "device.SetAppBadge")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(nav, "setAppBadge", count)
	if err != nil {
		return err
	}
	if hasJSFunction(p, "then") {
		_, err = awaitPromise(ctx, p)
		return err
	}
	return nil
}

// ClearAppBadge clears the application badge via navigator.clearAppBadge.
func ClearAppBadge(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return err
	}
	devhook.AssertNotInEventDispatch(ctx, "device.ClearAppBadge")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(nav, "clearAppBadge")
	if err != nil {
		return err
	}
	if hasJSFunction(p, "then") {
		_, err = awaitPromise(ctx, p)
		return err
	}
	return nil
}
