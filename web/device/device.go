// Package device provides typed Go wrappers for browser device and platform
// APIs (File/FileList, Clipboard, Geolocation, Notifications, Share, Fullscreen,
// WakeLock, Permissions, Gamepad, NetworkInfo, ScreenOrientation,
// HardwareConcurrency, PreferredLanguages, Vibrate, and DownloadBlob) with
// context-injectable native fallbacks.
package device

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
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

// NewMemoryFile constructs an in-memory File for native tests and SSR fixtures.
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

// GeoPosition represents a geographic coordinate snapshot from the Geolocation API.
type GeoPosition struct {
	Lat       float64
	Lng       float64
	Accuracy  float64
	Timestamp int64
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
