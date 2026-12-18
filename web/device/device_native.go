//go:build !js || !wasm

package device

import (
	"bytes"
	"context"
	"io"
	"runtime"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type filePlatform struct{}

func (filePlatform) hasJS() bool { return false }

func (filePlatform) readBytes(_ context.Context) ([]byte, error) {
	return nil, ErrUnavailable
}

func (filePlatform) reader(f File) io.Reader {
	return bytes.NewReader(f.data)
}

func (filePlatform) jsBlob() (any, bool) {
	return nil, false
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
	case *[]File:
		if v == nil || len(*v) == 0 {
			return nil
		}
		out := make([]File, len(*v))
		copy(out, *v)
		return out
	case File:
		return []File{v}
	default:
		return nil
	}
}

type mockCtxKey struct{}

type mockGeoWatcher struct {
	onPos func(GeoPosition)
	onErr func(error)
}

// Mock provides a thread-safe, context-injectable device platform mock for
// native builds and unit tests. On js/wasm, WithMock is a no-op pass-through.
type Mock struct {
	mu sync.RWMutex

	ClipboardText      string
	ClipboardErr       error
	ClipboardImage     []byte
	ClipboardImageMIME string

	Position       GeoPosition
	PositionErr    error
	LastGeoOptions GeoOptions

	NotificationPerm    NotificationPermission
	NotificationErr     error
	Notifications       []ShownNotification
	NotificationOptions []NotificationOptions
	ClosedNotifications int

	BadgeCount   int
	BadgeSet     bool
	BadgeErr     error
	BadgeCleared int

	PointerLock bool

	ShareSupported bool
	ShareErr       error
	Shared         []ShareData

	Fullscreen    bool
	FullscreenErr error

	WakeLockErr      error
	WakeLockReleased bool

	Permissions   map[string]string
	PermissionErr error

	GamepadList []GamepadState

	Network    NetworkInfo
	NetworkErr error

	Orientation    ScreenOrientationInfo
	OrientationErr error

	Cores     int
	Languages []string

	VibrateSupported bool
	Vibrations       [][]int

	DownloadErr error
	Downloads   []DownloadedBlob

	nextGeoWatchID      uint64
	geoWatchers         map[uint64]mockGeoWatcher
	pointerLockSigs     []*rx.Signal[bool]
	notificationHandles []*NotificationHandle
}

// NewMock creates a new Mock with sensible defaults for unit testing.
func NewMock() *Mock {
	return &Mock{
		NotificationPerm: NotificationDefault,
		ShareSupported:   true,
		VibrateSupported: true,
		Permissions:      make(map[string]string),
		geoWatchers:      make(map[uint64]mockGeoWatcher),
	}
}

// EmitPosition updates m.Position and delivers pos to all active WatchPosition subscribers.
func (m *Mock) EmitPosition(pos GeoPosition) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.Position = pos
	watchers := make([]func(GeoPosition), 0, len(m.geoWatchers))
	for _, w := range m.geoWatchers {
		if w.onPos != nil {
			watchers = append(watchers, w.onPos)
		}
	}
	m.mu.Unlock()
	for _, fn := range watchers {
		fn(pos)
	}
}

// EmitPositionError delivers err to all active WatchPosition subscribers.
func (m *Mock) EmitPositionError(err error) {
	if m == nil || err == nil {
		return
	}
	m.mu.RLock()
	watchers := make([]func(error), 0, len(m.geoWatchers))
	for _, w := range m.geoWatchers {
		if w.onErr != nil {
			watchers = append(watchers, w.onErr)
		}
	}
	m.mu.RUnlock()
	for _, fn := range watchers {
		fn(err)
	}
}

// ActivePositionWatchers returns the number of active WatchPosition subscriptions on m.
func (m *Mock) ActivePositionWatchers() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	n := len(m.geoWatchers)
	m.mu.RUnlock()
	return n
}

// SetPointerLocked updates the simulated pointer lock state and notifies PointerLocked subscribers.
func (m *Mock) SetPointerLocked(locked bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.PointerLock = locked
	sigs := append([]*rx.Signal[bool](nil), m.pointerLockSigs...)
	m.mu.Unlock()
	for _, sig := range sigs {
		sig.Set(locked)
	}
}

// TriggerNotificationClick invokes the OnClick callback of the index-th notification
// created via ShowNotificationWithOptions if still open and attached.
func (m *Mock) TriggerNotificationClick(index int) {
	if m == nil || index < 0 {
		return
	}
	m.mu.RLock()
	var handle *NotificationHandle
	if index < len(m.notificationHandles) {
		handle = m.notificationHandles[index]
	}
	m.mu.RUnlock()
	if handle == nil {
		return
	}
	handle.mu.Lock()
	var fn func()
	if !handle.closed {
		fn = handle.onClick
	}
	handle.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// WithMock attaches m to ctx so device calls in native builds use m.
func WithMock(ctx context.Context, m *Mock) context.Context {
	return context.WithValue(ctx, mockCtxKey{}, m)
}

func mockFromContext(ctx context.Context) (*Mock, bool) {
	if ctx == nil {
		return nil, false
	}
	m, ok := ctx.Value(mockCtxKey{}).(*Mock)
	return m, ok && m != nil
}

// ClipboardWriteText writes text to the system clipboard (or the Mock in ctx).
func ClipboardWriteText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ClipboardErr != nil {
		return m.ClipboardErr
	}
	m.ClipboardText = text
	return nil
}

// ClipboardReadText reads text from the system clipboard (or the Mock in ctx).
func ClipboardReadText(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return "", ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ClipboardErr != nil {
		return "", m.ClipboardErr
	}
	return m.ClipboardText, nil
}

// ReadClipboardImage reads image bytes and MIME type from the clipboard (or the Mock in ctx).
func ReadClipboardImage(ctx context.Context) (data []byte, mimeType string, err error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil, "", ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ClipboardErr != nil {
		return nil, "", m.ClipboardErr
	}
	if len(m.ClipboardImage) == 0 && m.ClipboardImageMIME == "" {
		return nil, "", ErrUnavailable
	}
	var copied []byte
	if len(m.ClipboardImage) > 0 {
		copied = make([]byte, len(m.ClipboardImage))
		copy(copied, m.ClipboardImage)
	} else {
		copied = []byte{}
	}
	return copied, normalizeClipboardImageMIME(m.ClipboardImageMIME), nil
}

// WriteClipboardImage writes an image blob with the given MIME type to the clipboard (or the Mock in ctx).
func WriteClipboardImage(ctx context.Context, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	var copied []byte
	if len(data) > 0 {
		copied = make([]byte, len(data))
		copy(copied, data)
	} else {
		copied = []byte{}
	}
	mime := normalizeClipboardImageMIME(mimeType)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ClipboardErr != nil {
		return m.ClipboardErr
	}
	m.ClipboardImage = copied
	m.ClipboardImageMIME = mime
	return nil
}

// GetCurrentPosition returns the current geographic position from the browser
// Geolocation API (or the Mock in ctx).
func GetCurrentPosition(ctx context.Context) (GeoPosition, error) {
	if err := ctx.Err(); err != nil {
		return GeoPosition{}, err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return GeoPosition{}, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.PositionErr != nil {
		return GeoPosition{}, m.PositionErr
	}
	return m.Position, nil
}

// WatchPosition watches geographic position updates until stop is called,
// ctx is canceled, or its owning rx.Owner is disposed.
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
	m, ok := mockFromContext(ctx)
	if !ok {
		if onErr != nil {
			onErr(ErrUnavailable)
		}
		return func() {}
	}
	m.mu.Lock()
	if m.geoWatchers == nil {
		m.geoWatchers = make(map[uint64]mockGeoWatcher)
	}
	m.LastGeoOptions = opts
	initErr := m.PositionErr
	m.nextGeoWatchID++
	id := m.nextGeoWatchID
	m.geoWatchers[id] = mockGeoWatcher{onPos: onPos, onErr: onErr}
	m.mu.Unlock()

	if initErr != nil && onErr != nil {
		onErr(initErr)
	}

	return bindCleanup(ctx, func() {
		m.mu.Lock()
		delete(m.geoWatchers, id)
		m.mu.Unlock()
	})
}

// RequestNotificationPermission requests permission to display notifications.
func RequestNotificationPermission(ctx context.Context) (NotificationPermission, error) {
	if err := ctx.Err(); err != nil {
		return NotificationDefault, err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return NotificationDenied, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.NotificationErr != nil {
		return NotificationDefault, m.NotificationErr
	}
	if m.NotificationPerm == "" {
		return NotificationDefault, nil
	}
	return m.NotificationPerm, nil
}

// NotificationHandle represents an active notification that can be dismissed.
type NotificationHandle struct {
	mu          sync.Mutex
	closed      bool
	onClick     func()
	onClose     func()
	mock        *Mock
	stopCleanup func()
}

func (h *NotificationHandle) detachCallbacks() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onClick = nil
	h.onClose = nil
	h.mu.Unlock()
}

// Close dismisses the notification and releases any attached callbacks.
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
	onClose := h.onClose
	h.onClick = nil
	h.onClose = nil
	m := h.mock
	stopCleanup := h.stopCleanup
	h.mu.Unlock()

	if m != nil {
		m.mu.Lock()
		m.ClosedNotifications++
		m.mu.Unlock()
	}
	if onClose != nil {
		onClose()
	}
	if stopCleanup != nil {
		stopCleanup()
	}
}

// ShowNotification displays a notification with the given title and body.
// Permission must be NotificationGranted; otherwise ErrPermissionDenied is returned.
func ShowNotification(ctx context.Context, title, body string) error {
	_, err := ShowNotificationWithOptions(ctx, NotificationOptions{
		Title: title,
		Body:  body,
	})
	return err
}

// ShowNotificationWithOptions displays a rich notification and returns a handle
// that can close it and release attached click/close callbacks.
func ShowNotificationWithOptions(ctx context.Context, opts NotificationOptions) (*NotificationHandle, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil, ErrUnavailable
	}
	m.mu.Lock()
	if m.NotificationErr != nil {
		err := m.NotificationErr
		m.mu.Unlock()
		return nil, err
	}
	if m.NotificationPerm != NotificationGranted {
		m.mu.Unlock()
		return nil, ErrPermissionDenied
	}
	handle := &NotificationHandle{
		onClick: opts.OnClick,
		onClose: opts.OnClose,
		mock:    m,
	}
	m.Notifications = append(m.Notifications, ShownNotification{Title: opts.Title, Body: opts.Body})
	m.NotificationOptions = append(m.NotificationOptions, cloneNotificationOptions(opts))
	m.notificationHandles = append(m.notificationHandles, handle)
	m.mu.Unlock()

	if opts.OnClick != nil || opts.OnClose != nil {
		handle.stopCleanup = bindCleanup(ctx, handle.detachCallbacks)
	}
	return handle, nil
}

// SetAppBadge sets the application badge count via navigator.setAppBadge.
// If count <= 0, ClearAppBadge is called instead.
func SetAppBadge(ctx context.Context, count int) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if count <= 0 {
		return ClearAppBadge(ctx)
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.BadgeErr != nil {
		return m.BadgeErr
	}
	m.BadgeCount = count
	m.BadgeSet = true
	return nil
}

// ClearAppBadge clears the application badge via navigator.clearAppBadge.
func ClearAppBadge(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.BadgeErr != nil {
		return m.BadgeErr
	}
	m.BadgeCount = 0
	m.BadgeSet = false
	m.BadgeCleared++
	return nil
}

// RequestPointerLock requests pointer lock on the mounted element referenced by el.
func RequestPointerLock(_ *h.ElRef) error {
	return ErrUnavailable
}

// ExitPointerLock exits pointer lock on the document.
func ExitPointerLock() error {
	return ErrUnavailable
}

// PointerLocked returns a reactive rx.Getter[bool] reporting whether pointer lock
// is currently active, cleaning up listeners when ctx or its rx.Owner ends.
func PointerLocked(ctx context.Context) rx.Getter[bool] {
	m, ok := mockFromContext(ctx)
	if !ok {
		return rx.New(false).Get
	}
	m.mu.Lock()
	initial := m.PointerLock
	sig := rx.New(initial)
	if scopeClosed(ctx) {
		m.mu.Unlock()
		return sig.Get
	}
	m.pointerLockSigs = append(m.pointerLockSigs, sig)
	m.mu.Unlock()

	bindCleanup(ctx, func() {
		m.mu.Lock()
		for i, s := range m.pointerLockSigs {
			if s == sig {
				m.pointerLockSigs = append(m.pointerLockSigs[:i], m.pointerLockSigs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// CanShare reports whether the browser supports sharing data via the Web Share API.
func CanShare(_ ShareData) bool {
	return false
}

// Share invokes the browser Web Share API (or records the share on the Mock in ctx).
func Share(ctx context.Context, data ShareData) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ShareErr != nil {
		return m.ShareErr
	}
	if !m.ShareSupported {
		return ErrUnsupportedShare
	}
	m.Shared = append(m.Shared, data)
	return nil
}

// IsFullscreen reports whether the document is currently in fullscreen mode.
func IsFullscreen() bool {
	return false
}

// RequestFullscreen requests fullscreen mode on the document element.
func RequestFullscreen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FullscreenErr != nil {
		return m.FullscreenErr
	}
	m.Fullscreen = true
	return nil
}

// ExitFullscreen exits fullscreen mode if active.
func ExitFullscreen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FullscreenErr != nil {
		return m.FullscreenErr
	}
	m.Fullscreen = false
	return nil
}

// WakeLockSentinel represents an active screen wake lock that can be released.
type WakeLockSentinel struct {
	mu       sync.Mutex
	released bool
	mock     *Mock
}

// Release releases the wake lock sentinel.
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
	m := w.mock
	w.mu.Unlock()

	if m != nil {
		m.mu.Lock()
		m.WakeLockReleased = true
		err := m.WakeLockErr
		m.mu.Unlock()
		return err
	}
	return nil
}

// RequestWakeLock requests a screen wake lock sentinel.
func RequestWakeLock(ctx context.Context) (*WakeLockSentinel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil, ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.WakeLockErr != nil {
		return nil, m.WakeLockErr
	}
	m.WakeLockReleased = false
	return &WakeLockSentinel{mock: m}, nil
}

// QueryPermission queries the state of a named browser permission.
func QueryPermission(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if name == "" {
		return "", ErrEmptyPermission
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return "", ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.PermissionErr != nil {
		return "", m.PermissionErr
	}
	if state, exists := m.Permissions[name]; exists {
		return state, nil
	}
	return string(NotificationDefault), nil
}

// Gamepads returns a snapshot of currently connected gamepads.
func Gamepads() []GamepadState {
	return nil
}

// GetNetworkInfo returns a snapshot from the Network Information API (or the Mock in ctx).
func GetNetworkInfo(ctx context.Context) (NetworkInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return NetworkInfo{}, err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return NetworkInfo{}, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.NetworkErr != nil {
		return NetworkInfo{}, m.NetworkErr
	}
	return m.Network, nil
}

// ScreenOrientation returns a snapshot from screen.orientation (or the Mock in ctx).
func ScreenOrientation(ctx context.Context) (ScreenOrientationInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return ScreenOrientationInfo{}, err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ScreenOrientationInfo{}, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.OrientationErr != nil {
		return ScreenOrientationInfo{}, m.OrientationErr
	}
	return m.Orientation, nil
}

// HardwareConcurrency returns the logical CPU count from the Mock in ctx,
// falling back to runtime.NumCPU() on native targets.
func HardwareConcurrency(ctx context.Context) int {
	if m, ok := mockFromContext(ctx); ok {
		m.mu.RLock()
		cores := m.Cores
		m.mu.RUnlock()
		if cores > 0 {
			return cores
		}
	}
	if n := runtime.NumCPU(); n > 0 {
		return n
	}
	return 1
}

// PreferredLanguages returns a copy of the preferred BCP-47 language tags from the Mock in ctx.
func PreferredLanguages(ctx context.Context) []string {
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.Languages) == 0 {
		return nil
	}
	out := make([]string, len(m.Languages))
	copy(out, m.Languages)
	return out
}

// Vibrate triggers device vibration (recorded on the Mock in ctx on native builds).
func Vibrate(ctx context.Context, patternMs ...int) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.VibrateSupported {
		return false
	}
	cp := make([]int, len(patternMs))
	for i, ms := range patternMs {
		if ms > 0 {
			cp[i] = ms
		}
	}
	m.Vibrations = append(m.Vibrations, cp)
	return true
}

// DownloadBlob triggers a Strict-CSP-safe browser file download (or records a sanitized
// DownloadedBlob on the Mock in ctx on native builds).
func DownloadBlob(ctx context.Context, filename, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	safeName := sanitizeDownloadFilename(filename)
	mime := normalizeDownloadMimeType(mimeType)
	var copied []byte
	if len(data) > 0 {
		copied = make([]byte, len(data))
		copy(copied, data)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.DownloadErr != nil {
		return m.DownloadErr
	}
	m.Downloads = append(m.Downloads, DownloadedBlob{
		Filename: safeName,
		MimeType: mime,
		Data:     copied,
	})
	return nil
}
