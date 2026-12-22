//go:build !js || !wasm

package device

import (
	"context"
	"net/url"
	"strings"
	"sync"
)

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
	url         string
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

// validNotificationURL refuses what no browser would take as an address of the
// app. There is no origin here, so a full http(s) address passes; the browser
// compares its origin.
func validNotificationURL(raw string) bool {
	// Browsers drop tabs and line breaks and read a backslash as a slash.
	clean := strings.NewReplacer("\t", "", "\n", "", "\r", "", `\`, "/").Replace(strings.TrimSpace(raw))
	u, err := url.Parse(clean)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "":
		return !strings.HasPrefix(clean, "//")
	case "http", "https":
		return u.Host != ""
	}
	return false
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
	if !validNotificationURL(opts.URL) {
		m.mu.Unlock()
		return nil, ErrInvalidNotificationURL
	}
	handle := &NotificationHandle{
		onClick: opts.OnClick,
		onClose: opts.OnClose,
		url:     opts.URL,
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
