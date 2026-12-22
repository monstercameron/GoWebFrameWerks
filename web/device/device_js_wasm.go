//go:build js && wasm

package device

import (
	"context"

	"sync"

	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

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
	OpenedURLs          []string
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
	OpenErr             error
	OpenedBlobs         []OpenedBlob
	DownloadErr         error
	Downloads           []DownloadedBlob

	// PrintErr is returned by Print. Prints records the options of every call
	// that succeeded. OnPrint runs during each of them, when pending updates
	// have been applied, so a test can check what the page held.
	PrintErr error
	Prints   []PrintOptions
	OnPrint  func(PrintOptions)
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
