// Package media provides zero-dependency Go wrappers for browser Media APIs
// (navigator.mediaDevices.getUserMedia, MediaRecorder, and
// navigator.mediaSession) with automatic rx.Owner and context lifecycle
// cleanup and injectable providers for deterministic headless tests.
package media

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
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

// MediaConstraints configures a GetUserMedia request.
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

// MediaStream represents an active camera/microphone capture stream.
// Tracks are automatically stopped when the owning rx.Owner is disposed or
// the acquiring context is cancelled.
type MediaStream struct {
	mu            sync.Mutex
	stopped       bool
	cancelCleanup func()
	backend       StreamBackend
}

// ID returns the stream's unique identifier.
func (s *MediaStream) ID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	b := s.backend
	s.mu.Unlock()
	if b == nil {
		return ""
	}
	return b.ID()
}

// Active reports whether the stream is currently active and unstopped.
func (s *MediaStream) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	if s.stopped || s.backend == nil {
		s.mu.Unlock()
		return false
	}
	b := s.backend
	s.mu.Unlock()
	return b.Active()
}

// Tracks returns a snapshot of all audio and video tracks in the stream.
func (s *MediaStream) Tracks() []TrackInfo {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	b := s.backend
	s.mu.Unlock()
	if b == nil {
		return nil
	}
	tracks := b.Tracks()
	if len(tracks) == 0 {
		return nil
	}
	out := make([]TrackInfo, len(tracks))
	copy(out, tracks)
	return out
}

// SetTrackEnabled enables or disables all tracks matching kind ("audio",
// "video", or "" for all tracks).
func (s *MediaStream) SetTrackEnabled(kind string, enabled bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.stopped || s.backend == nil {
		s.mu.Unlock()
		return
	}
	b := s.backend
	s.mu.Unlock()
	b.SetTrackEnabled(kind, enabled)
}

// Stop stops all tracks in the stream. Stop is idempotent and safe for
// concurrent use.
func (s *MediaStream) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	cancel := s.cancelCleanup
	s.cancelCleanup = nil
	b := s.backend
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if b != nil {
		b.Stop()
	}
}

func (s *MediaStream) getBackend() StreamBackend {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	b := s.backend
	s.mu.Unlock()
	return b
}

// RecorderState represents the lifecycle state of a MediaRecorder.
type RecorderState string

const (
	// RecorderInactive indicates recording is stopped or has not started.
	RecorderInactive RecorderState = "inactive"
	// RecorderRecording indicates recording is actively capturing data.
	RecorderRecording RecorderState = "recording"
	// RecorderPaused indicates recording is paused and can be resumed.
	RecorderPaused RecorderState = "paused"
)

// RecorderOptions configures NewRecorder.
type RecorderOptions struct {
	MIMEType           string
	AudioBitsPerSecond int
	VideoBitsPerSecond int
}

// RecorderCallbacks delivers asynchronous recorder events from a
// RecorderBackend into a Recorder.
type RecorderCallbacks struct {
	OnData  func(chunk []byte)
	OnError func(err error)
	OnStop  func()
}

// RecorderBackend is the platform or mock implementation backing a Recorder.
type RecorderBackend interface {
	Start(timeslice time.Duration) error
	Stop() error
	Pause() error
	Resume() error
	State() RecorderState
	MIMEType() string
	Close()
}

// Provider supplies media API implementations for deterministic headless unit
// tests via WithProvider or SetProvider.
type Provider interface {
	GetUserMedia(ctx context.Context, constraints MediaConstraints) (StreamBackend, error)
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

// Recorder wraps the browser MediaRecorder API with typed state transitions,
// chunk and error subscriptions, StopAndCollect aggregation, and automatic
// rx.Owner / context disposal cleanup.
type Recorder struct {
	mu             sync.Mutex
	closed         bool
	aborted        bool
	cancelCleanup  func()
	backend        RecorderBackend
	nextListenerID uint64
	dataListeners  []dataListener
	errorListeners []errorListener
	collected      []byte
	lastErr        error
	stopCh         chan struct{}
	stopClosed     bool
}

// Start begins recording. If timeslice > 0, data chunks are emitted
// periodically at approximately the requested interval.
func (r *Recorder) Start(timeslice time.Duration) error {
	if r == nil {
		return ErrUnavailable
	}
	r.mu.Lock()
	if r.closed || r.backend == nil {
		r.mu.Unlock()
		return ErrInvalidState
	}
	b := r.backend
	if b.State() != RecorderInactive {
		r.mu.Unlock()
		return ErrInvalidState
	}
	r.collected = nil
	r.lastErr = nil
	r.aborted = false
	r.stopCh = make(chan struct{})
	r.stopClosed = false
	r.mu.Unlock()

	if err := b.Start(timeslice); err != nil {
		r.mu.Lock()
		if r.stopCh != nil && !r.stopClosed {
			r.stopClosed = true
			close(r.stopCh)
		}
		r.mu.Unlock()
		return err
	}
	return nil
}

// Stop stops an active or paused recording, triggering a final dataavailable
// chunk and stop event.
func (r *Recorder) Stop() error {
	if r == nil {
		return ErrUnavailable
	}
	r.mu.Lock()
	if r.closed || r.backend == nil {
		r.mu.Unlock()
		return ErrInvalidState
	}
	b := r.backend
	r.mu.Unlock()

	if b.State() == RecorderInactive {
		return ErrInvalidState
	}
	return b.Stop()
}

// Pause pauses an active recording.
func (r *Recorder) Pause() error {
	if r == nil {
		return ErrUnavailable
	}
	r.mu.Lock()
	if r.closed || r.backend == nil {
		r.mu.Unlock()
		return ErrInvalidState
	}
	b := r.backend
	r.mu.Unlock()

	if b.State() != RecorderRecording {
		return ErrInvalidState
	}
	return b.Pause()
}

// Resume resumes a paused recording.
func (r *Recorder) Resume() error {
	if r == nil {
		return ErrUnavailable
	}
	r.mu.Lock()
	if r.closed || r.backend == nil {
		r.mu.Unlock()
		return ErrInvalidState
	}
	b := r.backend
	r.mu.Unlock()

	if b.State() != RecorderPaused {
		return ErrInvalidState
	}
	return b.Resume()
}

// State returns the current RecorderState.
func (r *Recorder) State() RecorderState {
	if r == nil {
		return RecorderInactive
	}
	r.mu.Lock()
	if r.closed || r.backend == nil {
		r.mu.Unlock()
		return RecorderInactive
	}
	b := r.backend
	r.mu.Unlock()
	return b.State()
}

// MIMEType returns the resolved MIME type used by the recorder.
func (r *Recorder) MIMEType() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	b := r.backend
	r.mu.Unlock()
	if b == nil {
		return ""
	}
	return b.MIMEType()
}

// OnData subscribes fn to receive each emitted recording chunk. The returned
// unsubscribe function is idempotent.
func (r *Recorder) OnData(fn func(chunk []byte)) (unsubscribe func()) {
	if r == nil || fn == nil {
		return func() {}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return func() {}
	}
	r.nextListenerID++
	id := r.nextListenerID
	r.dataListeners = append(r.dataListeners, dataListener{id: id, fn: fn})
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			for i, l := range r.dataListeners {
				if l.id == id {
					r.dataListeners = append(r.dataListeners[:i], r.dataListeners[i+1:]...)
					break
				}
			}
			r.mu.Unlock()
		})
	}
}

// OnError subscribes fn to receive asynchronous recording errors. The returned
// unsubscribe function is idempotent.
func (r *Recorder) OnError(fn func(error)) (unsubscribe func()) {
	if r == nil || fn == nil {
		return func() {}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return func() {}
	}
	r.nextListenerID++
	id := r.nextListenerID
	r.errorListeners = append(r.errorListeners, errorListener{id: id, fn: fn})
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			for i, l := range r.errorListeners {
				if l.id == id {
					r.errorListeners = append(r.errorListeners[:i], r.errorListeners[i+1:]...)
					break
				}
			}
			r.mu.Unlock()
		})
	}
}

// StopAndCollect stops the recording, waits for the final dataavailable chunk
// and stop event, and returns the full concatenated recording bytes.
func (r *Recorder) StopAndCollect(ctx context.Context) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrUnavailable
	}
	if jsutil.InEventDispatch() {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	r.mu.Lock()
	if r.closed || r.backend == nil {
		r.mu.Unlock()
		return nil, ErrInvalidState
	}
	b := r.backend
	stopCh := r.stopCh
	r.mu.Unlock()

	if b.State() == RecorderInactive {
		return nil, ErrInvalidState
	}
	if err := b.Stop(); err != nil {
		return nil, err
	}

	if stopCh != nil {
		select {
		case <-stopCh:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	r.mu.Lock()
	out := cloneBytes(r.collected)
	err := r.lastErr
	aborted := r.aborted
	r.mu.Unlock()

	if err != nil {
		return out, err
	}
	if aborted {
		return out, context.Canceled
	}
	return out, nil
}

func (r *Recorder) handleData(chunk []byte) {
	cp := cloneBytes(chunk)
	r.mu.Lock()
	if len(cp) > 0 {
		r.collected = append(r.collected, cp...)
	}
	listeners := make([]func([]byte), len(r.dataListeners))
	for i, l := range r.dataListeners {
		listeners[i] = l.fn
	}
	r.mu.Unlock()

	last := len(listeners) - 1
	for i, fn := range listeners {
		if i == last {
			fn(cp)
		} else {
			fn(cloneBytes(cp))
		}
	}
}

func (r *Recorder) handleError(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	if r.lastErr == nil {
		r.lastErr = err
	}
	listeners := make([]func(error), len(r.errorListeners))
	for i, l := range r.errorListeners {
		listeners[i] = l.fn
	}
	r.mu.Unlock()

	for _, fn := range listeners {
		fn(err)
	}
}

func (r *Recorder) handleStop() {
	r.mu.Lock()
	if r.stopCh != nil && !r.stopClosed {
		r.stopClosed = true
		close(r.stopCh)
	}
	r.mu.Unlock()
}

func (r *Recorder) dispose() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	cancel := r.cancelCleanup
	r.cancelCleanup = nil
	b := r.backend
	r.dataListeners = nil
	r.errorListeners = nil
	stopCh := r.stopCh
	shouldCloseStop := stopCh != nil && !r.stopClosed
	if shouldCloseStop {
		r.aborted = true
		r.stopClosed = true
	}
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if b != nil {
		if b.State() != RecorderInactive {
			_ = b.Stop()
		}
		b.Close()
	}
	if shouldCloseStop {
		close(stopCh)
	}
}

// MediaArtwork describes an artwork image entry in MediaMetadata.
type MediaArtwork struct {
	Src   string
	Sizes string
	Type  string
}

// MediaMetadata describes the currently playing media for OS and browser media
// controls.
type MediaMetadata struct {
	Title   string
	Artist  string
	Album   string
	Artwork []MediaArtwork
}

// MediaPlaybackState represents the playback state reported to
// navigator.mediaSession.
type MediaPlaybackState string

const (
	// PlaybackNone indicates no active media playback.
	PlaybackNone MediaPlaybackState = "none"
	// PlaybackPaused indicates media playback is paused.
	PlaybackPaused MediaPlaybackState = "paused"
	// PlaybackPlaying indicates media is actively playing.
	PlaybackPlaying MediaPlaybackState = "playing"
)

// MediaSessionHandlers registers callbacks for OS and hardware media control
// actions.
type MediaSessionHandlers struct {
	Play          func()
	Pause         func()
	Stop          func()
	SeekBackward  func()
	SeekForward   func()
	PreviousTrack func()
	NextTrack     func()
}

// GetUserMedia requests camera and/or microphone access matching constraints.
//
// The returned MediaStream automatically registers stream.Stop() with ctx's
// rx.Owner (if present) and ctx.Done() so cameras and microphones never stay
// active after component unmount or cancellation.
func GetUserMedia(ctx context.Context, constraints MediaConstraints) (*MediaStream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ownerDisposed(ctx) {
		return nil, context.Canceled
	}
	if !constraints.Audio && !constraints.Video {
		return nil, ErrInvalidConstraints
	}

	var backend StreamBackend
	var err error
	if p := resolveProvider(ctx); p != nil {
		backend, err = p.GetUserMedia(ctx, constraints)
	} else {
		backend, err = getUserMediaPlatform(ctx, constraints)
	}
	if err != nil {
		return nil, err
	}
	if backend == nil {
		return nil, ErrUnavailable
	}

	stream := &MediaStream{backend: backend}

	// Guard against disposal or cancellation racing with async acquisition.
	if err := ctx.Err(); err != nil {
		stream.Stop()
		return nil, err
	}
	if ownerDisposed(ctx) {
		stream.Stop()
		return nil, context.Canceled
	}

	cancel := registerCleanup(ctx, stream.Stop)
	stream.mu.Lock()
	if stream.stopped {
		stream.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return stream, nil
	}
	stream.cancelCleanup = cancel
	stream.mu.Unlock()

	return stream, nil
}

// NewRecorder creates a MediaRecorder bound to stream. Recording and event
// listeners are automatically stopped and released when ctx's rx.Owner is
// disposed or ctx is cancelled.
func NewRecorder(ctx context.Context, stream *MediaStream, opts RecorderOptions) (*Recorder, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ownerDisposed(ctx) {
		return nil, context.Canceled
	}
	if stream == nil {
		return nil, ErrNilStream
	}

	rec := &Recorder{}
	cb := RecorderCallbacks{
		OnData:  rec.handleData,
		OnError: rec.handleError,
		OnStop:  rec.handleStop,
	}

	var backend RecorderBackend
	var err error
	if p := resolveProvider(ctx); p != nil {
		backend, err = p.NewRecorder(ctx, stream, opts, cb)
	} else {
		backend, err = newRecorderPlatform(ctx, stream, opts, cb)
	}
	if err != nil {
		return nil, err
	}
	if backend == nil {
		return nil, ErrUnavailable
	}

	rec.mu.Lock()
	rec.backend = backend
	rec.mu.Unlock()

	if err := ctx.Err(); err != nil {
		rec.dispose()
		return nil, err
	}
	if ownerDisposed(ctx) {
		rec.dispose()
		return nil, context.Canceled
	}

	cancel := registerCleanup(ctx, rec.dispose)
	rec.mu.Lock()
	if rec.closed {
		rec.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return rec, nil
	}
	rec.cancelCleanup = cancel
	rec.mu.Unlock()

	return rec, nil
}

// IsTypeSupported reports whether the runtime MediaRecorder supports mimeType.
func IsTypeSupported(mimeType string) bool {
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" {
		return false
	}
	if p := defaultProvider(); p != nil {
		return p.IsTypeSupported(mimeType)
	}
	return isTypeSupportedPlatform(mimeType)
}

// SetMediaSession configures navigator.mediaSession metadata and action
// handlers. The returned clear function removes handlers and releases any
// browser callbacks, and is also invoked automatically when ctx's rx.Owner is
// disposed or ctx is cancelled.
func SetMediaSession(ctx context.Context, meta MediaMetadata, handlers MediaSessionHandlers) (clear func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	if scopeClosed(ctx) {
		return func() {}
	}
	metaCopy := cloneMetadata(meta)

	var rawClear func()
	if p := resolveProvider(ctx); p != nil {
		rawClear = p.SetMediaSession(ctx, metaCopy, handlers)
	} else {
		rawClear = setMediaSessionPlatform(ctx, metaCopy, handlers)
	}

	var once sync.Once
	var mu sync.Mutex
	var cancelCleanup func()

	clearFn := func() {
		once.Do(func() {
			mu.Lock()
			c := cancelCleanup
			cancelCleanup = nil
			mu.Unlock()
			if c != nil {
				c()
			}
			if rawClear != nil {
				rawClear()
			}
		})
	}

	if scopeClosed(ctx) {
		clearFn()
		return func() {}
	}

	c := registerCleanup(ctx, clearFn)
	mu.Lock()
	cancelCleanup = c
	mu.Unlock()

	return clearFn
}

// SetPlaybackState updates navigator.mediaSession.playbackState.
func SetPlaybackState(state MediaPlaybackState) {
	state = normalizePlaybackState(state)
	if p := defaultProvider(); p != nil {
		p.SetPlaybackState(state)
		return
	}
	setPlaybackStatePlatform(state)
}

func normalizePlaybackState(state MediaPlaybackState) MediaPlaybackState {
	switch state {
	case PlaybackPlaying, PlaybackPaused, PlaybackNone:
		return state
	default:
		return PlaybackNone
	}
}

func ownerDisposed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o.Disposed() {
		return true
	}
	return false
}

func scopeClosed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	return ctx.Err() != nil || ownerDisposed(ctx)
}

func registerCleanup(ctx context.Context, fn func()) (cancel func()) {
	if fn == nil || ctx == nil {
		return func() {}
	}
	var once sync.Once
	run := func() {
		once.Do(fn)
	}
	var stopAfter func() bool
	if ctx.Done() != nil {
		stopAfter = context.AfterFunc(ctx, run)
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			if stopAfter != nil {
				stopAfter()
			}
			run()
		})
	}
	return func() {
		if stopAfter != nil {
			stopAfter()
		}
	}
}

func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		if b != nil {
			return []byte{}
		}
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func cloneMetadata(meta MediaMetadata) MediaMetadata {
	if len(meta.Artwork) > 0 {
		art := make([]MediaArtwork, len(meta.Artwork))
		copy(art, meta.Artwork)
		meta.Artwork = art
	}
	return meta
}
