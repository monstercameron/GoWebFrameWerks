//go:build js && wasm

package push

import (
	"context"
	"errors"
	"math"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// ClientController is a no-op handle on js/wasm where browser PushManager APIs
// are used directly.
type ClientController struct{}

// NewClientController returns a ClientController handle for API parity with
// native builds.
func NewClientController() *ClientController {
	return &ClientController{}
}

// WithClientController returns ctx unchanged on js/wasm.
func WithClientController(ctx context.Context, _ *ClientController) context.Context {
	return ctx
}

func safeGetJS(target any, prop string) (js.Value, bool) {
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func safeCallJS(target js.Value, method string, args ...any) (res js.Value, err error) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), ErrPushUnsupported
	}
	fn, ok := safeGetJS(target, method)
	if !ok || fn.Type() != js.TypeFunction {
		return js.Undefined(), ErrPushUnsupported
	}
	defer func() {
		if r := recover(); r != nil {
			res = js.Undefined()
			err = panicToError(r)
		}
	}()
	return target.Call(method, args...), nil
}

func panicToError(r any) error {
	switch v := r.(type) {
	case error:
		return classifyPushError(v.Error())
	case js.Value:
		return classifyJSError(v)
	case string:
		return classifyPushError(v)
	default:
		return errors.New("push: browser call failed")
	}
}

func classifyJSError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("push: promise rejected")
	}
	if name, ok := safeGetJS(v, "name"); ok && name.Type() == js.TypeString {
		switch name.String() {
		case "NotAllowedError":
			return ErrPushDenied
		case "InvalidAccessError", "InvalidCharacterError", "DataError":
			return ErrPushInvalidKey
		}
	}
	if msg, ok := safeGetJS(v, "message"); ok && msg.Type() == js.TypeString && msg.String() != "" {
		return classifyPushError(msg.String())
	}
	return classifyPushError(v.String())
}

func classifyPushError(msg string) error {
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "permission") || strings.Contains(lower, "denied") || strings.Contains(lower, "notallowederror") {
		return ErrPushDenied
	}
	if strings.Contains(lower, "applicationserverkey") || strings.Contains(lower, "invalidaccesserror") {
		return ErrPushInvalidKey
	}
	return errors.New("push: " + msg)
}

func serviceWorkerContainer() (js.Value, bool) {
	nav, ok := safeGetJS(nil, "navigator")
	if !ok {
		return js.Undefined(), false
	}
	return safeGetJS(nav, "serviceWorker")
}

// Supported reports whether the current browser environment exposes both
// PushManager and navigator.serviceWorker.
func Supported() (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			ok = false
		}
	}()
	if _, hasPM := safeGetJS(nil, "PushManager"); !hasPM {
		return false
	}
	_, hasSW := serviceWorkerContainer()
	return hasSW
}

func readyPushManager(ctx context.Context) (js.Value, error) {
	if !Supported() {
		return js.Undefined(), ErrPushUnsupported
	}
	sw, ok := serviceWorkerContainer()
	if !ok {
		return js.Undefined(), ErrPushUnsupported
	}
	readyPromise, ok := safeGetJS(sw, "ready")
	if !ok {
		return js.Undefined(), ErrPushUnsupported
	}
	devhook.AssertNotInEventDispatch(ctx, "push.readyPushManager")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	reg, err := awaitPromise(ctx, readyPromise)
	if err != nil {
		return js.Undefined(), err
	}
	pm, ok := safeGetJS(reg, "pushManager")
	if !ok {
		return js.Undefined(), ErrPushUnsupported
	}
	return pm, nil
}

// Subscribe creates or retrieves a browser Web Push subscription for the active
// service worker registration using the given base64url VAPID public key.
func Subscribe(ctx context.Context, vapidPublicKeyBase64URL string) (*PushSubscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	keyBytes, err := decodeVAPIDPublicKey(vapidPublicKeyBase64URL)
	if err != nil {
		return nil, err
	}
	pm, err := readyPushManager(ctx)
	if err != nil {
		return nil, err
	}

	u8Ctor, ok := safeGetJS(nil, "Uint8Array")
	if !ok || u8Ctor.Type() != js.TypeFunction {
		return nil, ErrPushUnsupported
	}
	objCtor, ok := safeGetJS(nil, "Object")
	if !ok || objCtor.Type() != js.TypeFunction {
		return nil, ErrPushUnsupported
	}

	appServerKey := u8Ctor.New(len(keyBytes))
	js.CopyBytesToJS(appServerKey, keyBytes)

	opts := objCtor.New()
	opts.Set("userVisibleOnly", true)
	opts.Set("applicationServerKey", appServerKey)

	promise, err := safeCallJS(pm, "subscribe", opts)
	if err != nil {
		return nil, err
	}
	jsSub, err := awaitPromise(ctx, promise)
	if err != nil {
		return nil, err
	}
	return extractSubscription(jsSub)
}

// Subscription returns the active PushSubscription if one exists, or (nil, nil)
// if the user is not currently subscribed.
func Subscription(ctx context.Context) (*PushSubscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pm, err := readyPushManager(ctx)
	if err != nil {
		return nil, err
	}
	promise, err := safeCallJS(pm, "getSubscription")
	if err != nil {
		return nil, err
	}
	jsSub, err := awaitPromise(ctx, promise)
	if err != nil {
		return nil, err
	}
	if jsSub.IsUndefined() || jsSub.IsNull() {
		return nil, nil
	}
	return extractSubscription(jsSub)
}

// Unsubscribe cancels the current PushSubscription if one exists and reports
// whether an active subscription was unsubscribed.
func Unsubscribe(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	pm, err := readyPushManager(ctx)
	if err != nil {
		return false, err
	}
	getPromise, err := safeCallJS(pm, "getSubscription")
	if err != nil {
		return false, err
	}
	jsSub, err := awaitPromise(ctx, getPromise)
	if err != nil {
		return false, err
	}
	if jsSub.IsUndefined() || jsSub.IsNull() {
		return false, nil
	}
	unsubPromise, err := safeCallJS(jsSub, "unsubscribe")
	if err != nil {
		return false, err
	}
	res, err := awaitPromise(ctx, unsubPromise)
	if err != nil {
		return false, err
	}
	return res.Type() == js.TypeBoolean && res.Bool(), nil
}

func extractSubscription(jsSub js.Value) (*PushSubscription, error) {
	if jsSub.IsUndefined() || jsSub.IsNull() {
		return nil, ErrPushInvalidSubscription
	}
	epVal, ok := safeGetJS(jsSub, "endpoint")
	if !ok || epVal.Type() != js.TypeString || epVal.String() == "" {
		return nil, ErrPushInvalidSubscription
	}

	var expTime int64
	if expVal, ok := safeGetJS(jsSub, "expirationTime"); ok && expVal.Type() == js.TypeNumber {
		f := expVal.Float()
		if !math.IsNaN(f) && !math.IsInf(f, 0) {
			expTime = int64(f)
		}
	}

	p256dh := extractKeyBase64URL(jsSub, "p256dh")
	auth := extractKeyBase64URL(jsSub, "auth")
	if p256dh == "" || auth == "" {
		if jsonObj, err := safeCallJS(jsSub, "toJSON"); err == nil && !jsonObj.IsUndefined() && !jsonObj.IsNull() {
			if keysObj, ok := safeGetJS(jsonObj, "keys"); ok {
				if p256dh == "" {
					if v, ok := safeGetJS(keysObj, "p256dh"); ok && v.Type() == js.TypeString {
						p256dh = v.String()
					}
				}
				if auth == "" {
					if v, ok := safeGetJS(keysObj, "auth"); ok && v.Type() == js.TypeString {
						auth = v.String()
					}
				}
			}
		}
	}
	if p256dh == "" || auth == "" {
		return nil, ErrPushInvalidSubscription
	}

	return &PushSubscription{
		Endpoint:       epVal.String(),
		P256DH:         p256dh,
		Auth:           auth,
		ExpirationTime: expTime,
	}, nil
}

func extractKeyBase64URL(jsSub js.Value, name string) string {
	ab, err := safeCallJS(jsSub, "getKey", name)
	if err != nil || ab.IsUndefined() || ab.IsNull() {
		return ""
	}
	u8Ctor, ok := safeGetJS(nil, "Uint8Array")
	if !ok || u8Ctor.Type() != js.TypeFunction {
		return ""
	}
	u8 := u8Ctor.New(ab)
	length := u8.Get("byteLength").Int()
	if length <= 0 {
		return ""
	}
	buf := make([]byte, length)
	js.CopyBytesToGo(buf, u8)
	return encodeBase64URL(buf)
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "push.awaitPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	if p.IsUndefined() || p.IsNull() {
		return js.Undefined(), ErrPushUnsupported
	}
	thenProp, ok := safeGetJS(p, "then")
	if !ok || thenProp.Type() != js.TypeFunction {
		return p, nil
	}

	ch := make(chan promiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- promiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- promiseResult{err: classifyJSError(reason)}
		return nil
	})
	if _, err := safeCallJS(p, "then", thenFn, catchFn); err != nil {
		thenFn.Release()
		catchFn.Release()
		return js.Undefined(), err
	}

	select {
	case res := <-ch:
		thenFn.Release()
		catchFn.Release()
		return res.val, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), ctx.Err()
	}
}
