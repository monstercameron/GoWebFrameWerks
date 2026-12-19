package media

import (
	"context"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// UserMedia requests camera and/or microphone access matching constraints.
//
// The returned MediaStream automatically registers stream.Stop() with ctx's
// rx.Owner (if present) and ctx.Done() so cameras and microphones never stay
// active after component unmount or cancellation.
func UserMedia(ctx context.Context, constraints MediaConstraints) (*MediaStream, error) {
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
		backend, err = p.UserMedia(ctx, constraints)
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
