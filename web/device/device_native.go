//go:build !js || !wasm

package device

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
	// OpenedURLs lists the NotificationOptions.URL of each pressed notification.
	OpenedURLs []string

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

	// OpenErr is what OpenBlob returns. OpenedBlobs records its calls.
	OpenErr     error
	OpenedBlobs []OpenedBlob

	DownloadErr error
	Downloads   []DownloadedBlob

	// PrintErr is returned by Print. Prints records the options of every call
	// that succeeded. OnPrint runs during each of them, when pending updates
	// have been applied, so a test can check what the page held.
	PrintErr error
	Prints   []PrintOptions
	OnPrint  func(PrintOptions)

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
// created via ShowNotificationWithOptions if still open and attached, and records
// its URL in OpenedURLs.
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
	var url string
	if !handle.closed {
		fn = handle.onClick
		url = handle.url
	}
	handle.mu.Unlock()
	if fn != nil {
		fn()
	}
	if url != "" {
		m.mu.Lock()
		m.OpenedURLs = append(m.OpenedURLs, url)
		m.mu.Unlock()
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
