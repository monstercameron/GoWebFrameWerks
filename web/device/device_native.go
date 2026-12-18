//go:build !js || !wasm

package device

import (
	"bytes"
	"context"
	"io"
	"sync"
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

// Mock provides a thread-safe, context-injectable device platform mock for
// native builds and unit tests. On js/wasm, WithMock is a no-op pass-through.
type Mock struct {
	mu sync.RWMutex

	ClipboardText string
	ClipboardErr  error

	Position    GeoPosition
	PositionErr error

	NotificationPerm NotificationPermission
	NotificationErr  error
	Notifications    []ShownNotification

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
}

// NewMock creates a new Mock with sensible defaults for unit testing.
func NewMock() *Mock {
	return &Mock{
		NotificationPerm: NotificationDefault,
		ShareSupported:   true,
		Permissions:      make(map[string]string),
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

// ShowNotification displays a notification with the given title and body.
func ShowNotification(ctx context.Context, title, body string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.NotificationErr != nil {
		return m.NotificationErr
	}
	if m.NotificationPerm == NotificationDenied {
		return ErrPermissionDenied
	}
	m.Notifications = append(m.Notifications, ShownNotification{Title: title, Body: body})
	return nil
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
