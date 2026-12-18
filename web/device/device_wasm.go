//go:build js && wasm

package device

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type filePlatform struct {
	jsVal js.Value
	isJS  bool
}

func (p filePlatform) hasJS() bool {
	return p.isJS && !p.jsVal.IsUndefined() && !p.jsVal.IsNull()
}

func (p filePlatform) readBytes(ctx context.Context) ([]byte, error) {
	if !p.hasJS() {
		return nil, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch("device.File.Bytes")
	if jsutil.InEventDispatch() {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	bufVal, err := awaitPromise(ctx, p.jsVal.Call("arrayBuffer"))
	if err != nil {
		return nil, err
	}
	u8 := js.Global().Get("Uint8Array").New(bufVal)
	out := make([]byte, u8.Get("byteLength").Int())
	if len(out) > 0 {
		js.CopyBytesToGo(out, u8)
	}
	return out, nil
}

func (p filePlatform) reader(f File) io.Reader {
	if p.hasJS() {
		return &jsFileReader{file: f}
	}
	return bytes.NewReader(f.data)
}

func (p filePlatform) jsBlob() (any, bool) {
	if !p.hasJS() {
		return nil, false
	}
	return p.jsVal, true
}

type jsFileReader struct {
	file File
	r    *bytes.Reader
	err  error
}

func (r *jsFileReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.r == nil {
		data, err := r.file.Bytes(context.Background())
		if err != nil {
			r.err = err
			return 0, err
		}
		r.r = bytes.NewReader(data)
	}
	return r.r.Read(p)
}

func filesFromRaw(raw any) []File {
	switch v := raw.(type) {
	case nil:
		return nil
	case []File:
		if len(v) == 0 {
			return nil
		}
		out := make([]File, len(v))
		copy(out, v)
		return out
	case js.Value:
		if v.IsUndefined() || v.IsNull() {
			return nil
		}
		lenVal := v.Get("length")
		if lenVal.Type() != js.TypeNumber {
			return nil
		}
		n := lenVal.Int()
		if n <= 0 {
			return nil
		}
		out := make([]File, 0, n)
		for i := 0; i < n; i++ {
			item := v.Index(i)
			if item.IsUndefined() || item.IsNull() {
				continue
			}
			out = append(out, File{
				Name:         item.Get("name").String(),
				Type:         item.Get("type").String(),
				Size:         int64(item.Get("size").Float()),
				LastModified: int64(item.Get("lastModified").Float()),
				native:       filePlatform{jsVal: item, isJS: true},
			})
		}
		return out
	default:
		return nil
	}
}

// Mock provides a thread-safe, context-injectable device platform mock for
// native builds and unit tests. On js/wasm, WithMock is a no-op pass-through.
type Mock struct {
	ClipboardText       string
	ClipboardErr        error
	ClipboardImage      []byte
	ClipboardImageMIME  string
	Position            GeoPosition
	PositionErr         error
	LastGeoOptions      GeoOptions
	NotificationPerm    NotificationPermission
	NotificationErr     error
	Notifications       []ShownNotification
	NotificationOptions []NotificationOptions
	ClosedNotifications int
	BadgeCount          int
	BadgeSet            bool
	BadgeErr            error
	BadgeCleared        int
	PointerLock         bool
	ShareSupported      bool
	ShareErr            error
	Shared              []ShareData
	Fullscreen          bool
	FullscreenErr       error
	WakeLockErr         error
	WakeLockReleased    bool
	Permissions         map[string]string
	PermissionErr       error
	GamepadList         []GamepadState
	Network             NetworkInfo
	NetworkErr          error
	Orientation         ScreenOrientationInfo
	OrientationErr      error
	Cores               int
	Languages           []string
	VibrateSupported    bool
	Vibrations          [][]int
	DownloadErr         error
	Downloads           []DownloadedBlob
}

// NewMock creates a new Mock handle for API parity with native builds.
func NewMock() *Mock {
	return &Mock{
		NotificationPerm: NotificationDefault,
		ShareSupported:   true,
		VibrateSupported: true,
		Permissions:      make(map[string]string),
	}
}

// EmitPosition is a no-op on js/wasm for API parity with native builds.
func (m *Mock) EmitPosition(_ GeoPosition) {}

// EmitPositionError is a no-op on js/wasm for API parity with native builds.
func (m *Mock) EmitPositionError(_ error) {}

// ActivePositionWatchers returns 0 on js/wasm for API parity with native builds.
func (m *Mock) ActivePositionWatchers() int { return 0 }

// SetPointerLocked is a no-op on js/wasm for API parity with native builds.
func (m *Mock) SetPointerLocked(_ bool) {}

// TriggerNotificationClick is a no-op on js/wasm for API parity with native builds.
func (m *Mock) TriggerNotificationClick(_ int) {}

// WithMock returns ctx unchanged on js/wasm where real browser APIs are used.
func WithMock(ctx context.Context, _ *Mock) context.Context {
	return ctx
}

func safeGetJS(target any, prop string) (val js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToDeviceError(r)
		}
	}()
	raw, getErr := interop.SafeGet(target, prop)
	if getErr != nil {
		return js.Undefined(), classifyInteropErr(getErr)
	}
	v, ok := raw.(js.Value)
	if !ok {
		return js.Undefined(), ErrUnavailable
	}
	return v, nil
}

func safeSetJS(target any, prop string, value any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicValToDeviceError(r)
		}
	}()
	if setErr := interop.SafeSet(target, prop, value); setErr != nil {
		return classifyInteropErr(setErr)
	}
	return nil
}

func safeCallDeviceJS(target js.Value, method string, args ...any) (val js.Value, err error) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	fn, getErr := safeGetJS(target, method)
	if getErr != nil {
		return js.Undefined(), getErr
	}
	if fn.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToDeviceError(r)
		}
	}()
	return target.Call(method, args...), nil
}

func safeNewDeviceJS(ctor js.Value, args ...any) (val js.Value, err error) {
	if ctor.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToDeviceError(r)
		}
	}()
	return ctor.New(args...), nil
}

func suppressUnhandledPromise(p js.Value) {
	if p.IsUndefined() || p.IsNull() || !hasJSFunction(p, "then") {
		return
	}
	var once sync.Once
	var okFn, errFn js.Func
	release := func() {
		once.Do(func() {
			okFn.Release()
			errFn.Release()
		})
	}
	okFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		release()
		return nil
	})
	errFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		release()
		return nil
	})
	if _, err := safeCallDeviceJS(p, "then", okFn, errFn); err != nil {
		release()
	}
}

func navigatorGlobalSafe() (js.Value, error) {
	nav, err := safeGetJS(nil, "navigator")
	if err != nil {
		return js.Undefined(), err
	}
	if nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	return nav, nil
}

func documentGlobalSafe() (js.Value, error) {
	doc, err := safeGetJS(nil, "document")
	if err != nil {
		return js.Undefined(), err
	}
	if doc.IsUndefined() || doc.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	return doc, nil
}

func navigatorGlobal() (js.Value, bool) {
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return js.Undefined(), false
	}
	return nav, true
}

// ClipboardWriteText writes text to the browser clipboard via navigator.clipboard.writeText.
func ClipboardWriteText(ctx context.Context, text string) error {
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
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch("device.ClipboardWriteText")
	if jsutil.InEventDispatch() {
		return jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(cb, "writeText", text)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, p)
	return err
}

// ClipboardReadText reads text from the browser clipboard via navigator.clipboard.readText.
func ClipboardReadText(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return "", err
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return "", err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return "", ErrUnavailable
	}
	devhook.AssertNotInEventDispatch("device.ClipboardReadText")
	if jsutil.InEventDispatch() {
		return "", jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(cb, "readText")
	if err != nil {
		return "", err
	}
	val, err := awaitPromise(ctx, p)
	if err != nil {
		return "", err
	}
	return val.String(), nil
}

// ReadClipboardImage reads image bytes and MIME type via navigator.clipboard.read().
func ReadClipboardImage(ctx context.Context) (data []byte, mimeType string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return nil, "", err
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return nil, "", err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return nil, "", ErrUnavailable
	}
	devhook.AssertNotInEventDispatch("device.ReadClipboardImage")
	if jsutil.InEventDispatch() {
		return nil, "", jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(cb, "read")
	if err != nil {
		return nil, "", err
	}
	items, err := awaitPromise(ctx, p)
	if err != nil {
		return nil, "", err
	}
	if items.IsUndefined() || items.IsNull() {
		return nil, "", ErrUnavailable
	}
	lenVal, err := safeGetJS(items, "length")
	if err != nil {
		return nil, "", err
	}
	if lenVal.Type() != js.TypeNumber || lenVal.Int() <= 0 {
		return nil, "", ErrUnavailable
	}
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil {
		return nil, "", err
	}
	if u8Ctor.Type() != js.TypeFunction {
		return nil, "", ErrUnavailable
	}

	n := lenVal.Int()
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		item := items.Index(i)
		if item.IsUndefined() || item.IsNull() {
			continue
		}
		typesVal, tErr := safeGetJS(item, "types")
		if tErr != nil || typesVal.IsUndefined() || typesVal.IsNull() {
			continue
		}
		tLenVal, tlErr := safeGetJS(typesVal, "length")
		if tlErr != nil || tLenVal.Type() != js.TypeNumber {
			continue
		}
		var imgMime string
		for j := 0; j < tLenVal.Int(); j++ {
			t := typesVal.Index(j)
			if t.Type() == js.TypeString && strings.HasPrefix(strings.ToLower(t.String()), "image/") {
				imgMime = t.String()
				break
			}
		}
		if imgMime == "" {
			continue
		}
		blobP, err := safeCallDeviceJS(item, "getType", imgMime)
		if err != nil {
			return nil, "", err
		}
		blob, err := awaitPromise(ctx, blobP)
		if err != nil {
			return nil, "", err
		}
		if blob.IsUndefined() || blob.IsNull() {
			return nil, "", ErrUnavailable
		}
		bufP, err := safeCallDeviceJS(blob, "arrayBuffer")
		if err != nil {
			return nil, "", err
		}
		buf, err := awaitPromise(ctx, bufP)
		if err != nil {
			return nil, "", err
		}
		u8, err := safeNewDeviceJS(u8Ctor, buf)
		if err != nil {
			return nil, "", err
		}
		byteLenVal, err := safeGetJS(u8, "byteLength")
		if err != nil {
			return nil, "", err
		}
		byteLen := byteLenVal.Int()
		out := make([]byte, byteLen)
		if byteLen > 0 {
			js.CopyBytesToGo(out, u8)
		}
		return out, imgMime, nil
	}
	return nil, "", ErrUnavailable
}

// WriteClipboardImage writes an image blob via navigator.clipboard.write([new ClipboardItem({[mimeType]: blob})]).
func WriteClipboardImage(ctx context.Context, mimeType string, data []byte) error {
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
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return ErrUnavailable
	}
	writeFn, err := safeGetJS(cb, "write")
	if err != nil {
		return err
	}
	if writeFn.Type() != js.TypeFunction {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch("device.WriteClipboardImage")
	if jsutil.InEventDispatch() {
		return jsutil.ErrBlockingInEventHandler
	}

	clipItemCtor, err := safeGetJS(nil, "ClipboardItem")
	if err != nil {
		return err
	}
	blobCtor, err := safeGetJS(nil, "Blob")
	if err != nil {
		return err
	}
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil {
		return err
	}
	arrCtor, err := safeGetJS(nil, "Array")
	if err != nil {
		return err
	}
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil {
		return err
	}
	if clipItemCtor.Type() != js.TypeFunction ||
		blobCtor.Type() != js.TypeFunction ||
		u8Ctor.Type() != js.TypeFunction ||
		arrCtor.Type() != js.TypeFunction ||
		objCtor.Type() != js.TypeFunction {
		return ErrUnavailable
	}

	mime := normalizeClipboardImageMIME(mimeType)
	u8, err := safeNewDeviceJS(u8Ctor, len(data))
	if err != nil {
		return err
	}
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	parts, err := safeNewDeviceJS(arrCtor, 1)
	if err != nil {
		return err
	}
	parts.SetIndex(0, u8)
	blobOpts, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return err
	}
	if err := safeSetJS(blobOpts, "type", mime); err != nil {
		return err
	}
	blob, err := safeNewDeviceJS(blobCtor, parts, blobOpts)
	if err != nil {
		return err
	}

	itemMap, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return err
	}
	if err := safeSetJS(itemMap, mime, blob); err != nil {
		return err
	}
	clipItem, err := safeNewDeviceJS(clipItemCtor, itemMap)
	if err != nil {
		return err
	}
	items, err := safeNewDeviceJS(arrCtor, 1)
	if err != nil {
		return err
	}
	items.SetIndex(0, clipItem)

	p, err := safeCallDeviceJS(cb, "write", items)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, p)
	return err
}

type geoResult struct {
	pos GeoPosition
	err error
}

func parseGeoPositionJS(arg js.Value) GeoPosition {
	var pos GeoPosition
	if arg.IsUndefined() || arg.IsNull() {
		return pos
	}
	if coords, err := safeGetJS(arg, "coords"); err == nil && !coords.IsUndefined() && !coords.IsNull() {
		if v, err := safeGetJS(coords, "latitude"); err == nil && v.Type() == js.TypeNumber {
			pos.Lat = v.Float()
		}
		if v, err := safeGetJS(coords, "longitude"); err == nil && v.Type() == js.TypeNumber {
			pos.Lng = v.Float()
		}
		if v, err := safeGetJS(coords, "accuracy"); err == nil && v.Type() == js.TypeNumber {
			pos.Accuracy = v.Float()
		}
	}
	if ts, err := safeGetJS(arg, "timestamp"); err == nil && ts.Type() == js.TypeNumber {
		pos.Timestamp = int64(ts.Float())
	}
	return pos
}

func parseGeoErrorJS(arg js.Value) error {
	if arg.IsUndefined() || arg.IsNull() {
		return ErrUnavailable
	}
	if code, err := safeGetJS(arg, "code"); err == nil && code.Type() == js.TypeNumber && code.Int() == 1 {
		return ErrPermissionDenied
	}
	return jsValueError(arg)
}

func geoOptionsToJS(opts GeoOptions) (js.Value, bool) {
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil || objCtor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	jsOpts, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return js.Undefined(), false
	}
	if opts.EnableHighAccuracy {
		_ = safeSetJS(jsOpts, "enableHighAccuracy", true)
	}
	if opts.Timeout > 0 {
		_ = safeSetJS(jsOpts, "timeout", opts.Timeout.Milliseconds())
	}
	if opts.MaximumAge > 0 {
		_ = safeSetJS(jsOpts, "maximumAge", opts.MaximumAge.Milliseconds())
	}
	return jsOpts, true
}

// GetCurrentPosition requests the current position via navigator.geolocation.getCurrentPosition.
func GetCurrentPosition(ctx context.Context) (GeoPosition, error) {
	devhook.AssertNotInEventDispatch("device.GetCurrentPosition")
	if jsutil.InEventDispatch() {
		return GeoPosition{}, jsutil.ErrBlockingInEventHandler
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return GeoPosition{}, err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return GeoPosition{}, err
	}
	geo, err := safeGetJS(nav, "geolocation")
	if err != nil {
		return GeoPosition{}, err
	}
	if geo.IsUndefined() || geo.IsNull() || !hasJSFunction(geo, "getCurrentPosition") {
		return GeoPosition{}, ErrUnavailable
	}

	ch := make(chan geoResult, 1)
	var sendOnce sync.Once
	send := func(res geoResult) {
		sendOnce.Do(func() {
			ch <- res
		})
	}
	var successFn, errFn js.Func
	successFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		send(geoResult{pos: parseGeoPositionJS(arg)})
		return nil
	})
	errFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		send(geoResult{err: parseGeoErrorJS(arg)})
		return nil
	})

	if _, callErr := safeCallDeviceJS(geo, "getCurrentPosition", successFn, errFn); callErr != nil {
		successFn.Release()
		errFn.Release()
		return GeoPosition{}, callErr
	}

	select {
	case res := <-ch:
		successFn.Release()
		errFn.Release()
		return res.pos, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			successFn.Release()
			errFn.Release()
		}()
		return GeoPosition{}, ctx.Err()
	}
}

// WatchPosition watches geographic position updates via navigator.geolocation.watchPosition,
// calling clearWatch and releasing JS callbacks on stop(), ctx.Done(), or rx.Owner disposal.
func WatchPosition(ctx context.Context, opts GeoOptions, onPos func(GeoPosition), onErr func(error)) (stop func()) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			if onErr != nil {
				onErr(err)
			}
			return func() {}
		}
	}
	if scopeClosed(ctx) {
		return func() {}
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		return func() {}
	}
	geo, err := safeGetJS(nav, "geolocation")
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		return func() {}
	}
	if geo.IsUndefined() || geo.IsNull() || !hasJSFunction(geo, "watchPosition") {
		if onErr != nil {
			onErr(ErrUnavailable)
		}
		return func() {}
	}

	var stopped atomic.Bool
	successFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if stopped.Load() || onPos == nil {
			return nil
		}
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		onPos(parseGeoPositionJS(arg))
		return nil
	})
	errFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if stopped.Load() || onErr == nil {
			return nil
		}
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		onErr(parseGeoErrorJS(arg))
		return nil
	})

	var watchID js.Value
	var callErr error
	if jsOpts, ok := geoOptionsToJS(opts); ok {
		watchID, callErr = safeCallDeviceJS(geo, "watchPosition", successFn, errFn, jsOpts)
	} else {
		watchID, callErr = safeCallDeviceJS(geo, "watchPosition", successFn, errFn)
	}
	if callErr != nil {
		stopped.Store(true)
		successFn.Release()
		errFn.Release()
		if onErr != nil {
			onErr(callErr)
		}
		return func() {}
	}

	return bindCleanup(ctx, func() {
		stopped.Store(true)
		if hasJSFunction(geo, "clearWatch") {
			_, _ = safeCallDeviceJS(geo, "clearWatch", watchID)
		}
		successFn.Release()
		errFn.Release()
	})
}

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
	devhook.AssertNotInEventDispatch("device.RequestNotificationPermission")
	if jsutil.InEventDispatch() {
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
	jsNotif     js.Value
	clickFn     js.Func
	hasClickFn  bool
	closeFn     js.Func
	hasCloseFn  bool
	releaseOnce sync.Once
	stopCleanup func()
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
	} else {
		h.releaseCallbacks()
	}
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
	if opts.Data != "" {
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
	devhook.AssertNotInEventDispatch("device.ShowNotification")
	if jsutil.InEventDispatch() {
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
	if opts.OnClick != nil {
		onClick := opts.OnClick
		handle.clickFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			onClick()
			return nil
		})
		handle.hasClickFn = true
		_ = safeSetJS(instance, "onclick", handle.clickFn)
	}
	if opts.OnClose != nil || opts.OnClick != nil {
		onClose := opts.OnClose
		handle.closeFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			if onClose != nil {
				onClose()
			}
			handle.mu.Lock()
			handle.closed = true
			stopCleanup := handle.stopCleanup
			handle.mu.Unlock()
			if stopCleanup != nil {
				stopCleanup()
			} else {
				handle.releaseCallbacks()
			}
			return nil
		})
		handle.hasCloseFn = true
		_ = safeSetJS(instance, "onclose", handle.closeFn)
		handle.stopCleanup = bindCleanup(ctx, handle.releaseCallbacks)
	}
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
	devhook.AssertNotInEventDispatch("device.SetAppBadge")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.ClearAppBadge")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.Share")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.RequestFullscreen")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.ExitFullscreen")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.WakeLockSentinel.Release")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.RequestWakeLock")
	if jsutil.InEventDispatch() {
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
	devhook.AssertNotInEventDispatch("device.QueryPermission")
	if jsutil.InEventDispatch() {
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

// Gamepads returns a snapshot of connected gamepads from navigator.getGamepads().
func Gamepads() []GamepadState {
	nav, ok := navigatorGlobal()
	if !ok || nav.Get("getGamepads").Type() != js.TypeFunction {
		return nil
	}
	list := nav.Call("getGamepads")
	if list.IsUndefined() || list.IsNull() {
		return nil
	}
	n := list.Length()
	if n <= 0 {
		return nil
	}
	out := make([]GamepadState, 0, n)
	for i := 0; i < n; i++ {
		gp := list.Index(i)
		if gp.IsUndefined() || gp.IsNull() {
			continue
		}
		axesVal := gp.Get("axes")
		var axes []float64
		if !axesVal.IsUndefined() && !axesVal.IsNull() {
			an := axesVal.Length()
			axes = make([]float64, an)
			for j := 0; j < an; j++ {
				axes[j] = axesVal.Index(j).Float()
			}
		}
		btnVal := gp.Get("buttons")
		var buttons []float64
		if !btnVal.IsUndefined() && !btnVal.IsNull() {
			bn := btnVal.Length()
			buttons = make([]float64, bn)
			for j := 0; j < bn; j++ {
				b := btnVal.Index(j)
				if !b.IsUndefined() && !b.IsNull() {
					buttons[j] = b.Get("value").Float()
				}
			}
		}
		out = append(out, GamepadState{
			ID:        gp.Get("id").String(),
			Index:     gp.Get("index").Int(),
			Connected: gp.Get("connected").Bool(),
			Axes:      axes,
			Buttons:   buttons,
		})
	}
	return out
}

// GetNetworkInfo reads a snapshot from navigator.connection.
func GetNetworkInfo(ctx context.Context) (NetworkInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return NetworkInfo{}, err
		}
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return NetworkInfo{}, ErrUnavailable
	}
	conn := nav.Get("connection")
	if conn.IsUndefined() || conn.IsNull() {
		return NetworkInfo{}, ErrUnavailable
	}
	var info NetworkInfo
	if v := conn.Get("effectiveType"); v.Type() == js.TypeString {
		info.EffectiveType = v.String()
	}
	if v := conn.Get("downlink"); v.Type() == js.TypeNumber {
		info.DownlinkMbps = v.Float()
	}
	if v := conn.Get("rtt"); v.Type() == js.TypeNumber {
		info.RTTMs = v.Int()
	}
	if v := conn.Get("saveData"); v.Type() == js.TypeBoolean {
		info.SaveData = v.Bool()
	}
	return info, nil
}

// ScreenOrientation reads a snapshot from screen.orientation.
func ScreenOrientation(ctx context.Context) (ScreenOrientationInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return ScreenOrientationInfo{}, err
		}
	}
	scr := js.Global().Get("screen")
	if scr.IsUndefined() || scr.IsNull() {
		return ScreenOrientationInfo{}, ErrUnavailable
	}
	orient := scr.Get("orientation")
	if orient.IsUndefined() || orient.IsNull() {
		return ScreenOrientationInfo{}, ErrUnavailable
	}
	var info ScreenOrientationInfo
	if v := orient.Get("type"); v.Type() == js.TypeString {
		info.Type = v.String()
	}
	if v := orient.Get("angle"); v.Type() == js.TypeNumber {
		info.Angle = v.Int()
	}
	return info, nil
}

// HardwareConcurrency returns navigator.hardwareConcurrency (or 1 if unavailable).
func HardwareConcurrency(_ context.Context) int {
	nav, ok := navigatorGlobal()
	if !ok {
		return 1
	}
	if v := nav.Get("hardwareConcurrency"); v.Type() == js.TypeNumber {
		if n := v.Int(); n > 0 {
			return n
		}
	}
	return 1
}

// PreferredLanguages returns navigator.languages (falling back to navigator.language).
func PreferredLanguages(_ context.Context) []string {
	nav, ok := navigatorGlobal()
	if !ok {
		return nil
	}
	langs := nav.Get("languages")
	if !langs.IsUndefined() && !langs.IsNull() {
		if lenVal := langs.Get("length"); lenVal.Type() == js.TypeNumber {
			n := lenVal.Int()
			if n > 0 {
				out := make([]string, 0, n)
				for i := 0; i < n; i++ {
					item := langs.Index(i)
					if item.Type() == js.TypeString && item.String() != "" {
						out = append(out, item.String())
					}
				}
				if len(out) > 0 {
					return out
				}
			}
		}
	}
	if lang := nav.Get("language"); lang.Type() == js.TypeString && lang.String() != "" {
		return []string{lang.String()}
	}
	return nil
}

// Vibrate invokes navigator.vibrate with patternMs.
func Vibrate(ctx context.Context, patternMs ...int) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	nav, ok := navigatorGlobal()
	if !ok || nav.Get("vibrate").Type() != js.TypeFunction {
		return false
	}
	if len(patternMs) == 0 {
		return nav.Call("vibrate", 0).Bool()
	}
	if len(patternMs) == 1 {
		ms := patternMs[0]
		if ms < 0 {
			ms = 0
		}
		return nav.Call("vibrate", ms).Bool()
	}
	arr := js.Global().Get("Array").New(len(patternMs))
	for i, ms := range patternMs {
		if ms < 0 {
			ms = 0
		}
		arr.SetIndex(i, ms)
	}
	return nav.Call("vibrate", arr).Bool()
}

// DownloadBlob initiates a Strict-CSP-safe browser file download using Blob,
// URL.createObjectURL, an anchor element with the download attribute, and
// URL.revokeObjectURL.
func DownloadBlob(ctx context.Context, filename, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() || doc.Get("createElement").Type() != js.TypeFunction {
		return ErrUnavailable
	}
	blobCtor := js.Global().Get("Blob")
	if blobCtor.Type() != js.TypeFunction {
		return ErrUnavailable
	}
	urlAPI := js.Global().Get("URL")
	if urlAPI.IsUndefined() || urlAPI.IsNull() ||
		urlAPI.Get("createObjectURL").Type() != js.TypeFunction ||
		urlAPI.Get("revokeObjectURL").Type() != js.TypeFunction {
		return ErrUnavailable
	}

	safeName := sanitizeDownloadFilename(filename)
	mime := normalizeDownloadMimeType(mimeType)

	u8 := js.Global().Get("Uint8Array").New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	parts := js.Global().Get("Array").New(1)
	parts.SetIndex(0, u8)
	opts := js.Global().Get("Object").New()
	opts.Set("type", mime)

	blob := blobCtor.New(parts, opts)
	objURL := urlAPI.Call("createObjectURL", blob)
	defer func() {
		setTimeout := js.Global().Get("setTimeout")
		if setTimeout.Type() == js.TypeFunction {
			var revokeFn js.Func
			revokeFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
				defer revokeFn.Release()
				urlAPI.Call("revokeObjectURL", objURL)
				return nil
			})
			setTimeout.Invoke(revokeFn, 1000)
		} else {
			urlAPI.Call("revokeObjectURL", objURL)
		}
	}()

	a := doc.Call("createElement", "a")
	a.Set("href", objURL)
	a.Set("download", safeName)
	a.Set("rel", "noopener")
	a.Set("hidden", true)

	body := doc.Get("body")
	attached := !body.IsUndefined() && !body.IsNull() && body.Get("appendChild").Type() == js.TypeFunction
	if attached {
		body.Call("appendChild", a)
	}
	a.Call("click")
	if attached && body.Get("removeChild").Type() == js.TypeFunction {
		body.Call("removeChild", a)
	}
	return nil
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch("device.awaitPromise")
	if jsutil.InEventDispatch() {
		suppressUnhandledPromise(p)
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	if p.IsUndefined() || p.IsNull() || (p.Type() != js.TypeObject && p.Type() != js.TypeFunction) || !hasJSFunction(p, "then") {
		return js.Undefined(), ErrUnavailable
	}
	ch := make(chan promiseResult, 1)
	var sendOnce sync.Once
	send := func(res promiseResult) {
		sendOnce.Do(func() {
			ch <- res
		})
	}
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		send(promiseResult{val: v})
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		send(promiseResult{err: jsValueError(reason)})
		return nil
	})
	if _, callErr := safeCallDeviceJS(p, "then", thenFn, catchFn); callErr != nil {
		thenFn.Release()
		catchFn.Release()
		return js.Undefined(), callErr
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

func jsValueError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("device: promise rejected")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if nameVal, err := safeGetJS(v, "name"); err == nil && nameVal.Type() == js.TypeString {
			switch nameVal.String() {
			case "NotAllowedError", "SecurityError":
				return ErrPermissionDenied
			}
		}
		if msgVal, err := safeGetJS(v, "message"); err == nil && msgVal.Type() == js.TypeString && msgVal.String() != "" {
			return classifyDeviceErrorMessage(msgVal.String())
		}
	}
	return classifyDeviceErrorMessage(v.String())
}

func classifyDeviceErrorMessage(msg string) error {
	if strings.Contains(msg, "NotAllowedError") || strings.Contains(msg, "SecurityError") {
		return ErrPermissionDenied
	}
	if msg == "" {
		return errors.New("device: browser API error")
	}
	return errors.New("device: " + msg)
}

func classifyInteropErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, interop.ErrUnavailable) {
		return ErrUnavailable
	}
	var jsErr js.Error
	if errors.As(err, &jsErr) {
		return jsValueError(jsErr.Value)
	}
	return classifyDeviceErrorMessage(err.Error())
}

func panicValToDeviceError(r any) error {
	if r == nil {
		return nil
	}
	switch v := r.(type) {
	case js.Error:
		return jsValueError(v.Value)
	case js.Value:
		return jsValueError(v)
	case error:
		return classifyInteropErr(v)
	case string:
		return classifyDeviceErrorMessage(v)
	default:
		return errors.New("device: browser API invocation failed")
	}
}
