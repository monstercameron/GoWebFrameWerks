// Package device provides typed Go wrappers for browser device and platform
// APIs (File/FileList, Clipboard text & images, Geolocation get/watch,
// Notifications & Badging, PointerLock, Share, Fullscreen, WakeLock,
// Permissions, Gamepad, NetworkInfo, ScreenOrientation, HardwareConcurrency,
// PreferredLanguages, Vibrate, DownloadBlob, PreviewBytes, OpenBlob, and Print)
// with context-injectable native fallbacks.
package device

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	// ErrUnavailable indicates the requested browser device API is unavailable.
	ErrUnavailable = errors.New("device: browser API is unavailable")
	// ErrPermissionDenied indicates the user or platform denied permission.
	ErrPermissionDenied = errors.New("device: permission denied")
	// ErrEmptyPermission indicates an empty permission name was passed to QueryPermission.
	ErrEmptyPermission = errors.New("device: permission name must not be empty")
	// ErrUnsupportedShare indicates the provided ShareData is not supported.
	ErrUnsupportedShare = errors.New("device: share data is not supported")
	// ErrInvalidNotificationURL indicates that NotificationOptions.URL is not an address of the app's own origin.
	ErrInvalidNotificationURL = errors.New("device: notification URL must be an address of the same origin")
)

// File represents a browser File/Blob or an in-memory file for testing.
type File struct {
	Name         string
	Type         string
	Size         int64
	LastModified int64

	data   []byte
	native filePlatform
}

// NewMemoryFile constructs a File from bytes the app already holds. It has no
// browser Blob, so JSBlob reports false; PreviewURL still works for pictures.
func NewMemoryFile(name, contentType string, data []byte) File {
	var copied []byte
	if len(data) > 0 {
		copied = make([]byte, len(data))
		copy(copied, data)
	}
	return File{
		Name: name,
		Type: contentType,
		Size: int64(len(copied)),
		data: copied,
	}
}

// Bytes returns a copy of the file's contents.
func (f File) Bytes(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.native.hasJS() {
		return f.native.readBytes(ctx)
	}
	if len(f.data) == 0 {
		return []byte{}, nil
	}
	out := make([]byte, len(f.data))
	copy(out, f.data)
	return out, nil
}

// Reader returns an io.Reader over the file's contents.
func (f File) Reader() io.Reader {
	return f.native.reader(f)
}

// JSBlob returns the underlying js.Value Blob/File on js/wasm for zero-copy
// FormData uploads, or (nil, false) on native targets or memory files.
func (f File) JSBlob() (any, bool) {
	return f.native.jsBlob()
}

// BindFiles attaches a file-input change listener, converting the browser
// FileList (on js/wasm) or []File (on native/testkit) into []File.
func BindFiles(fn func([]File)) view.Item {
	if fn == nil {
		return view.BindFilesItem{}
	}
	return view.BindFilesItem{
		OnFiles: func(rawFileList any) {
			fn(filesFromRaw(rawFileList))
		},
	}
}

// FilesFromDrop returns the ordered files carried by a drop event's
// dataTransfer (or a paste event's clipboardData), so a handler on any element
// can read them. The result is nil when the event carries no files. On js/wasm
// it reads the DOM event's FileList; on native builds the RawVal given to
// h.NewEvent may be a []File fixture. The snapshot only keeps File references:
// no content is copied during dispatch, and bytes are read later through
// File.Bytes or File.Reader, which honour their context. Reading bytes inside
// the event handler itself is rejected on js/wasm, so read them after it returns.
func FilesFromDrop(ev h.Event) []File {
	return filesFromDropEvent(ev)
}

// GeoPosition represents a geographic coordinate snapshot from the Geolocation API.
type GeoPosition struct {
	Lat       float64
	Lng       float64
	Accuracy  float64
	Timestamp int64
}

// GeoOptions configures Geolocation API calls such as WatchPosition.
type GeoOptions struct {
	EnableHighAccuracy bool
	Timeout            time.Duration
	MaximumAge         time.Duration
}

// NotificationPermission represents the browser notification permission state.
type NotificationPermission string

const (
	// NotificationDefault indicates the user has not yet been asked.
	NotificationDefault NotificationPermission = "default"
	// NotificationGranted indicates the user granted notification permission.
	NotificationGranted NotificationPermission = "granted"
	// NotificationDenied indicates the user denied notification permission.
	NotificationDenied NotificationPermission = "denied"
)

// NotificationAction describes an interactive action button on a persistent notification.
type NotificationAction struct {
	Action string
	Title  string
	Icon   string
}

// NotificationOptions configures ShowNotificationWithOptions.
type NotificationOptions struct {
	Title string
	Body  string
	Icon  string
	Badge string
	Image string
	Tag   string
	Lang  string
	Dir   string
	// Data is a string kept with the notification. When URL is set too, the
	// browser's Notification.data is the object {url, data}.
	Data string
	// URL is the address in the app that a press opens, such as
	// "/notifications?open=7". It works through the Notification constructor and
	// through the service worker of web/pwa, which also opens it when the page
	// has been closed since. An open window of the app is focused and taken there
	// by its router; a new window opens only when there is none.
	//
	// URL is resolved against the page's <base href>. With such a base path, a
	// root-relative address outside it is taken as a path under it. A hash-mode
	// app writes "#/notifications". An address of another origin is refused with
	// ErrInvalidNotificationURL.
	URL                string
	Actions            []NotificationAction
	Silent             bool
	RequireInteraction bool
	Renotify           bool
	// OnClick runs when the notification is pressed, before URL opens. Only the
	// Notification constructor can call it. A service worker cannot: it runs
	// without the page. The service worker shows the notification on Android
	// Chrome, which refuses the constructor, and whenever Actions are set. There
	// OnClick is never called and no error is returned, so set URL for a press
	// that must lead somewhere. Setting OnClick or OnClose makes a desktop browser
	// use the constructor, whose notification does not outlive the page; leave
	// both unset when a press must work after the page has been closed.
	OnClick func()
	// OnClose runs when the notification is closed. Like OnClick, it is never
	// called for a notification that the service worker shows.
	OnClose func()
}

// ShareData describes content passed to the Web Share API.
type ShareData struct {
	Title string
	Text  string
	URL   string
}

// GamepadState represents a snapshot of a connected gamepad's inputs.
type GamepadState struct {
	ID        string
	Index     int
	Connected bool
	Axes      []float64
	Buttons   []float64
}

// ShownNotification records a notification dispatched to ShowNotification on a Mock.
type ShownNotification struct {
	Title string
	Body  string
}

// NetworkInfo holds a snapshot from the browser Network Information API (navigator.connection).
type NetworkInfo struct {
	EffectiveType string
	DownlinkMbps  float64
	RTTMs         int
	SaveData      bool
}

// ScreenOrientationInfo holds a snapshot from screen.orientation.
type ScreenOrientationInfo struct {
	Type  string
	Angle int
}

// DownloadedBlob records a file download dispatched to DownloadBlob on a Mock.
type DownloadedBlob struct {
	Filename string
	MimeType string
	Data     []byte
}

func sanitizeDownloadFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "download"
	}
	// Keep only the final path segment across both POSIX and Windows separators.
	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '|', '?', '*', '/', '\\':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(strings.TrimLeft(b.String(), "."))
	if clean == "" {
		return "download"
	}
	return clean
}

func normalizeDownloadMimeType(mimeType string) string {
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" {
		return "application/octet-stream"
	}
	return mimeType
}

func normalizeClipboardImageMIME(mimeType string) string {
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" {
		return "image/png"
	}
	return mimeType
}

func cloneNotificationOptions(opts NotificationOptions) NotificationOptions {
	out := opts
	if len(opts.Actions) > 0 {
		out.Actions = make([]NotificationAction, len(opts.Actions))
		copy(out.Actions, opts.Actions)
	}
	return out
}

func scopeClosed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o.Disposed() {
		return true
	}
	return false
}

// bindCleanup ties fn to both ctx cancellation and rx.Owner disposal, returning
// an idempotent manual trigger that also unregisters the context hook.
func bindCleanup(ctx context.Context, fn func()) func() {
	var (
		mu        sync.Mutex
		done      bool
		stopAfter func() bool
	)
	cleanup := func() {
		mu.Lock()
		if done {
			mu.Unlock()
			return
		}
		done = true
		sa := stopAfter
		stopAfter = nil
		mu.Unlock()

		if sa != nil {
			sa()
		}
		if fn != nil {
			fn()
		}
	}
	if ctx != nil {
		if ctx.Done() != nil {
			mu.Lock()
			if !done {
				stopAfter = context.AfterFunc(ctx, cleanup)
			}
			mu.Unlock()
		}
		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(cleanup)
		}
	}
	return cleanup
}

// PreviewURL creates a short-lived preview URL of the file, owned by the
// rx.Owner in ctx and revoked when it is disposed. A memory file goes through
// PreviewBytes, so it needs one of the picture types listed there. The result
// is the zero value on native targets and for a file that cannot be shown. See
// h.PreviewURL.
func (f File) PreviewURL(ctx context.Context) h.PreviewURL {
	if f.native.hasJS() {
		return h.NewPreviewURL(ctx, f)
	}
	return PreviewBytes(ctx, f.Type, f.data)
}
