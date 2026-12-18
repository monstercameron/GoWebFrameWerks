//go:build js && wasm

package device

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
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
	ClipboardText    string
	ClipboardErr     error
	Position         GeoPosition
	PositionErr      error
	NotificationPerm NotificationPermission
	NotificationErr  error
	Notifications    []ShownNotification
	ShareSupported   bool
	ShareErr         error
	Shared           []ShareData
	Fullscreen       bool
	FullscreenErr    error
	WakeLockErr      error
	WakeLockReleased bool
	Permissions      map[string]string
	PermissionErr    error
	GamepadList      []GamepadState
	Network          NetworkInfo
	NetworkErr       error
	Orientation      ScreenOrientationInfo
	OrientationErr   error
	Cores            int
	Languages        []string
	VibrateSupported bool
	Vibrations       [][]int
	DownloadErr      error
	Downloads        []DownloadedBlob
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

// WithMock returns ctx unchanged on js/wasm where real browser APIs are used.
func WithMock(ctx context.Context, _ *Mock) context.Context {
	return ctx
}

func navigatorGlobal() (js.Value, bool) {
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), false
	}
	return nav, true
}

// ClipboardWriteText writes text to the browser clipboard via navigator.clipboard.writeText.
func ClipboardWriteText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return ErrUnavailable
	}
	cb, panicVal := jsutil.SafeGet(nav, "clipboard")
	if panicVal != nil || cb.IsUndefined() || cb.IsNull() || cb.Get("writeText").Type() != js.TypeFunction {
		return ErrUnavailable
	}
	_, err := awaitPromise(ctx, cb.Call("writeText", text))
	return err
}

// ClipboardReadText reads text from the browser clipboard via navigator.clipboard.readText.
func ClipboardReadText(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return "", ErrUnavailable
	}
	cb, panicVal := jsutil.SafeGet(nav, "clipboard")
	if panicVal != nil || cb.IsUndefined() || cb.IsNull() || cb.Get("readText").Type() != js.TypeFunction {
		return "", ErrUnavailable
	}
	val, err := awaitPromise(ctx, cb.Call("readText"))
	if err != nil {
		return "", err
	}
	return val.String(), nil
}

type geoResult struct {
	pos GeoPosition
	err error
}

// GetCurrentPosition requests the current position via navigator.geolocation.getCurrentPosition.
func GetCurrentPosition(ctx context.Context) (GeoPosition, error) {
	devhook.AssertNotInEventDispatch("device.GetCurrentPosition")
	if err := ctx.Err(); err != nil {
		return GeoPosition{}, err
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return GeoPosition{}, ErrUnavailable
	}
	geo, panicVal := jsutil.SafeGet(nav, "geolocation")
	if panicVal != nil || geo.IsUndefined() || geo.IsNull() || geo.Get("getCurrentPosition").Type() != js.TypeFunction {
		return GeoPosition{}, ErrUnavailable
	}

	ch := make(chan geoResult, 1)
	var successFn, errFn js.Func
	successFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var pos GeoPosition
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			coords := args[0].Get("coords")
			if !coords.IsUndefined() && !coords.IsNull() {
				pos.Lat = coords.Get("latitude").Float()
				pos.Lng = coords.Get("longitude").Float()
				pos.Accuracy = coords.Get("accuracy").Float()
			}
			pos.Timestamp = int64(args[0].Get("timestamp").Float())
		}
		ch <- geoResult{pos: pos}
		return nil
	})
	errFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var err error = ErrUnavailable
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			if args[0].Get("code").Int() == 1 {
				err = ErrPermissionDenied
			} else {
				err = jsValueError(args[0])
			}
		}
		ch <- geoResult{err: err}
		return nil
	})

	geo.Call("getCurrentPosition", successFn, errFn)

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

// RequestNotificationPermission requests permission via Notification.requestPermission.
func RequestNotificationPermission(ctx context.Context) (NotificationPermission, error) {
	if err := ctx.Err(); err != nil {
		return NotificationDefault, err
	}
	notif := js.Global().Get("Notification")
	if notif.IsUndefined() || notif.IsNull() || notif.Get("requestPermission").Type() != js.TypeFunction {
		return NotificationDenied, ErrUnavailable
	}
	val, err := awaitPromise(ctx, notif.Call("requestPermission"))
	if err != nil {
		return NotificationDefault, err
	}
	return NotificationPermission(val.String()), nil
}

// ShowNotification displays a browser notification using the Notification constructor.
func ShowNotification(ctx context.Context, title, body string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	notif := js.Global().Get("Notification")
	if notif.IsUndefined() || notif.IsNull() {
		return ErrUnavailable
	}
	if notif.Get("permission").String() == string(NotificationDenied) {
		return ErrPermissionDenied
	}
	opts := js.Global().Get("Object").New()
	if body != "" {
		opts.Set("body", body)
	}
	notif.New(title, opts)
	return nil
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
	if p.IsUndefined() || p.IsNull() || (p.Type() != js.TypeObject && p.Type() != js.TypeFunction) || p.Get("then").Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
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
		ch <- promiseResult{err: jsValueError(reason)}
		return nil
	})
	p.Call("then", thenFn, catchFn)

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
	msg := v.Get("message")
	if msg.Type() == js.TypeString && msg.String() != "" {
		return errors.New("device: " + msg.String())
	}
	return errors.New("device: " + v.String())
}
