package media

import (
	"context"
	"sync"
)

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
