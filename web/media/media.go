// Package media provides zero-dependency Go wrappers for browser Media APIs
// (navigator.mediaDevices.getUserMedia, MediaRecorder, and
// navigator.mediaSession) with automatic rx.Owner and context lifecycle
// cleanup and injectable providers for deterministic headless tests.
package media

import (
	"context"
	"errors"
)

var (
	// ErrUnavailable indicates the requested browser media API is unavailable.
	ErrUnavailable = errors.New("media: browser API is unavailable")
	// ErrPermissionDenied indicates the user or browser denied media permission.
	ErrPermissionDenied = errors.New("media: permission denied")
	// ErrDeviceNotFound indicates no matching audio or video capture device was found.
	ErrDeviceNotFound = errors.New("media: requested media device not found")
	// ErrInvalidConstraints indicates neither audio nor video was requested.
	ErrInvalidConstraints = errors.New("media: at least one of audio or video must be requested")
	// ErrInvalidState indicates a MediaRecorder operation is invalid in its current state.
	ErrInvalidState = errors.New("media: invalid recorder state")
	// ErrNilStream indicates a nil MediaStream was passed to NewRecorder.
	ErrNilStream = errors.New("media: media stream must not be nil")
	// ErrUnsupportedType indicates the requested recording MIME type is not supported.
	ErrUnsupportedType = errors.New("media: MIME type is not supported")
)

// MediaConstraints configures a UserMedia request.
type MediaConstraints struct {
	Audio      bool
	Video      bool
	FacingMode string // e.g. "user", "environment"
	Width      int
	Height     int
	FrameRate  int
}

// TrackInfo describes a single audio or video MediaStreamTrack snapshot.
type TrackInfo struct {
	ID      string
	Kind    string // "audio" or "video"
	Label   string
	Enabled bool
	Muted   bool
}

// StreamBackend is the platform or mock implementation backing a MediaStream.
type StreamBackend interface {
	ID() string
	Active() bool
	Tracks() []TrackInfo
	SetTrackEnabled(kind string, enabled bool)
	Stop()
}

// Provider supplies media API implementations for deterministic headless unit
// tests via WithProvider or SetProvider.
type Provider interface {
	UserMedia(ctx context.Context, constraints MediaConstraints) (StreamBackend, error)
	NewRecorder(ctx context.Context, stream *MediaStream, opts RecorderOptions, cb RecorderCallbacks) (RecorderBackend, error)
	IsTypeSupported(mimeType string) bool
	SetMediaSession(ctx context.Context, meta MediaMetadata, handlers MediaSessionHandlers) (clear func())
	SetPlaybackState(state MediaPlaybackState)
}

type dataListener struct {
	id uint64
	fn func(chunk []byte)
}

type errorListener struct {
	id uint64
	fn func(error)
}
