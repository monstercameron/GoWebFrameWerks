//go:build !js || !wasm

package media

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type coverStreamBackend struct {
	mu      sync.Mutex
	id      string
	active  bool
	tracks  []TrackInfo
	stopped int
}

func (b *coverStreamBackend) ID() string { return b.id }
func (b *coverStreamBackend) Active() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active
}
func (b *coverStreamBackend) Tracks() []TrackInfo { return b.tracks }
func (b *coverStreamBackend) SetTrackEnabled(kind string, enabled bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.tracks {
		if kind == "" || b.tracks[i].Kind == kind {
			b.tracks[i].Enabled = enabled
		}
	}
}
func (b *coverStreamBackend) Stop() {
	b.mu.Lock()
	b.active = false
	b.stopped++
	b.mu.Unlock()
}

type coverRecorderBackend struct {
	mu        sync.Mutex
	state     RecorderState
	mime      string
	cb        RecorderCallbacks
	startErr  error
	stopErr   error
	pauseErr  error
	resumeErr error
	closed    int
	autoStop  bool
}

func (b *coverRecorderBackend) Start(_ time.Duration) error {
	if b.startErr != nil {
		return b.startErr
	}
	b.mu.Lock()
	b.state = RecorderRecording
	b.mu.Unlock()
	return nil
}
func (b *coverRecorderBackend) Stop() error {
	if b.stopErr != nil {
		return b.stopErr
	}
	b.mu.Lock()
	b.state = RecorderInactive
	auto := b.autoStop
	cb := b.cb
	b.mu.Unlock()
	if auto && cb.OnStop != nil {
		cb.OnStop()
	}
	return nil
}
func (b *coverRecorderBackend) Pause() error {
	if b.pauseErr != nil {
		return b.pauseErr
	}
	b.mu.Lock()
	b.state = RecorderPaused
	b.mu.Unlock()
	return nil
}
func (b *coverRecorderBackend) Resume() error {
	if b.resumeErr != nil {
		return b.resumeErr
	}
	b.mu.Lock()
	b.state = RecorderRecording
	b.mu.Unlock()
	return nil
}
func (b *coverRecorderBackend) State() RecorderState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}
func (b *coverRecorderBackend) MIMEType() string { return b.mime }
func (b *coverRecorderBackend) Close() {
	b.mu.Lock()
	b.closed++
	b.mu.Unlock()
}

type coverProvider struct {
	streamFn   func(context.Context, MediaConstraints) (StreamBackend, error)
	recFn      func(context.Context, *MediaStream, RecorderOptions, RecorderCallbacks) (RecorderBackend, error)
	typeFn     func(string) bool
	sessionFn  func(context.Context, MediaMetadata, MediaSessionHandlers) func()
	playbackFn func(MediaPlaybackState)
}

func (p *coverProvider) GetUserMedia(ctx context.Context, c MediaConstraints) (StreamBackend, error) {
	if p.streamFn != nil {
		return p.streamFn(ctx, c)
	}
	return nil, ErrUnavailable
}
func (p *coverProvider) NewRecorder(ctx context.Context, s *MediaStream, o RecorderOptions, cb RecorderCallbacks) (RecorderBackend, error) {
	if p.recFn != nil {
		return p.recFn(ctx, s, o, cb)
	}
	return nil, ErrUnavailable
}
func (p *coverProvider) IsTypeSupported(m string) bool {
	if p.typeFn != nil {
		return p.typeFn(m)
	}
	return false
}
func (p *coverProvider) SetMediaSession(ctx context.Context, meta MediaMetadata, h MediaSessionHandlers) func() {
	if p.sessionFn != nil {
		return p.sessionFn(ctx, meta, h)
	}
	return func() {}
}
func (p *coverProvider) SetPlaybackState(s MediaPlaybackState) {
	if p.playbackFn != nil {
		p.playbackFn(s)
	}
}

func TestCoverMediaStreamAndRecorderNilAndStateGuards(t *testing.T) {
	t.Run("nil_stream_and_getBackend", func(t *testing.T) {
		var s *MediaStream
		if s.ID() != "" || s.Active() || s.Tracks() != nil || s.getBackend() != nil {
			t.Fatal("nil MediaStream getters must return zero values")
		}
		s.SetTrackEnabled("audio", false)
		s.Stop()
		if v, ok := s.JSStream(); v != nil || ok {
			t.Fatalf("JSStream got (%v, %v), want (nil, false)", v, ok)
		}

		empty := &MediaStream{}
		if empty.ID() != "" || empty.Active() || empty.Tracks() != nil || empty.getBackend() != nil {
			t.Fatal("zero MediaStream getters must return zero values")
		}
		empty.SetTrackEnabled("", true)
	})

	t.Run("nil_and_closed_recorder_guards", func(t *testing.T) {
		var r *Recorder
		if !errors.Is(r.Start(0), ErrUnavailable) ||
			!errors.Is(r.Stop(), ErrUnavailable) ||
			!errors.Is(r.Pause(), ErrUnavailable) ||
			!errors.Is(r.Resume(), ErrUnavailable) {
			t.Fatal("nil Recorder lifecycle methods must return ErrUnavailable")
		}
		if r.State() != RecorderInactive || r.MIMEType() != "" {
			t.Fatalf("nil Recorder state/mime got %q/%q", r.State(), r.MIMEType())
		}
		r.OnData(func([]byte) {})()
		r.OnError(func(error) {})()
		//nolint:staticcheck // intentionally testing nil ctx guard
		if _, err := r.StopAndCollect(nil); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("nil StopAndCollect got %v, want ErrUnavailable", err)
		}
		r.dispose()

		zero := &Recorder{}
		if !errors.Is(zero.Start(0), ErrInvalidState) ||
			!errors.Is(zero.Stop(), ErrInvalidState) ||
			!errors.Is(zero.Pause(), ErrInvalidState) ||
			!errors.Is(zero.Resume(), ErrInvalidState) {
			t.Fatal("zero Recorder lifecycle methods must return ErrInvalidState")
		}
		if _, err := zero.StopAndCollect(context.Background()); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("zero StopAndCollect got %v, want ErrInvalidState", err)
		}
	})
}

func TestCoverMediaAcquisitionErrorsAndLifecycle(t *testing.T) {
	t.Run("GetUserMedia_and_NewRecorder_guards", func(t *testing.T) {
		// Nil ctx falls back to background and hits native ErrUnavailable.
		//nolint:staticcheck // intentionally testing nil ctx guard
		if _, err := GetUserMedia(nil, MediaConstraints{Audio: true}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("GetUserMedia(nil) got %v, want ErrUnavailable", err)
		}

		// WithProvider(nil, p) creates background ctx.
		p := &coverProvider{
			streamFn: func(context.Context, MediaConstraints) (StreamBackend, error) {
				return nil, nil // triggers ErrUnavailable
			},
			recFn: func(context.Context, *MediaStream, RecorderOptions, RecorderCallbacks) (RecorderBackend, error) {
				return nil, nil // triggers ErrUnavailable
			},
		}
		//nolint:staticcheck // intentionally testing nil ctx guard
		ctx := WithProvider(nil, p)
		if _, err := GetUserMedia(ctx, MediaConstraints{Audio: true}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("nil backend GetUserMedia got %v, want ErrUnavailable", err)
		}
		if _, err := GetUserMedia(ctx, MediaConstraints{}); !errors.Is(err, ErrInvalidConstraints) {
			t.Fatalf("empty constraints got %v, want ErrInvalidConstraints", err)
		}

		// Disposed owner.
		dctx, owner := rx.NewRootContext(ctx)
		owner.Dispose()
		if _, err := GetUserMedia(dctx, MediaConstraints{Video: true}); !errors.Is(err, context.Canceled) {
			t.Fatalf("disposed GetUserMedia got %v, want context.Canceled", err)
		}
		if _, err := NewRecorder(dctx, &MediaStream{}, RecorderOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("disposed NewRecorder got %v, want context.Canceled", err)
		}

		// Nil backend & native platform NewRecorder.
		if _, err := NewRecorder(ctx, &MediaStream{}, RecorderOptions{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("nil backend NewRecorder got %v, want ErrUnavailable", err)
		}
		//nolint:staticcheck // intentionally testing nil ctx guard
		if _, err := NewRecorder(nil, &MediaStream{}, RecorderOptions{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("native NewRecorder got %v, want ErrUnavailable", err)
		}
		if _, err := NewRecorder(context.Background(), nil, RecorderOptions{}); !errors.Is(err, ErrNilStream) {
			t.Fatalf("nil stream NewRecorder got %v, want ErrNilStream", err)
		}
	})

	t.Run("recorder_start_error_multiple_listeners_and_abort", func(t *testing.T) {
		sb := &coverStreamBackend{id: "s1", active: true}
		rb := &coverRecorderBackend{state: RecorderInactive, mime: "audio/webm", autoStop: true}
		rb.startErr = errors.New("start boom")

		p := &coverProvider{
			streamFn: func(context.Context, MediaConstraints) (StreamBackend, error) { return sb, nil },
			recFn: func(_ context.Context, _ *MediaStream, _ RecorderOptions, cb RecorderCallbacks) (RecorderBackend, error) {
				rb.cb = cb
				return rb, nil
			},
		}
		ctx, owner := rx.NewRootContext(WithProvider(context.Background(), p))
		stream, err := GetUserMedia(ctx, MediaConstraints{Audio: true})
		if err != nil {
			t.Fatalf("GetUserMedia failed: %v", err)
		}
		if stream.getBackend() != sb || stream.Tracks() != nil {
			t.Fatalf("unexpected stream backend/tracks: %v / %v", stream.getBackend(), stream.Tracks())
		}
		rec, err := NewRecorder(ctx, stream, RecorderOptions{})
		if err != nil {
			t.Fatalf("NewRecorder failed: %v", err)
		}
		if err := rec.Start(0); err == nil {
			t.Fatal("expected Start error")
		}
		rb.startErr = nil
		if err := rec.Start(0); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		if !errors.Is(rec.Start(0), ErrInvalidState) {
			t.Fatal("double Start must return ErrInvalidState")
		}

		// Multiple data listeners must receive isolated byte clones.
		var got1, got2 []byte
		unsub1 := rec.OnData(func(c []byte) {
			got1 = append([]byte(nil), c...)
			c[0] = 'X'
		})
		rec.OnData(func(c []byte) {
			got2 = append([]byte(nil), c...)
		})
		rb.cb.OnData([]byte("ab"))
		if !bytes.Equal(got1, []byte("ab")) || !bytes.Equal(got2, []byte("ab")) {
			t.Fatalf("listener isolation failed: got1=%q got2=%q", got1, got2)
		}
		unsub1()
		unsub1() // idempotent

		// Error handler ignores nil and preserves first error.
		var errs []error
		unsubErr := rec.OnError(func(err error) { errs = append(errs, err) })
		rb.cb.OnError(nil)
		firstErr := errors.New("first")
		secondErr := errors.New("second")
		rb.cb.OnError(firstErr)
		rb.cb.OnError(secondErr)
		if len(errs) != 2 {
			t.Fatalf("got %d errors, want 2", len(errs))
		}
		unsubErr()

		// Blocking inside event dispatch is rejected.
		jsutil.EnterEventDispatch()
		_, dispErr := rec.StopAndCollect(context.Background())
		jsutil.ExitEventDispatch()
		if !errors.Is(dispErr, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("StopAndCollect in event dispatch got %v, want ErrBlockingInEventHandler", dispErr)
		}

		// Pause/Resume state checks.
		if err := rec.Resume(); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("Resume while recording got %v, want ErrInvalidState", err)
		}
		if err := rec.Pause(); err != nil {
			t.Fatalf("Pause failed: %v", err)
		}
		if err := rec.Pause(); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("double Pause got %v, want ErrInvalidState", err)
		}
		if err := rec.Resume(); err != nil {
			t.Fatalf("Resume failed: %v", err)
		}

		// StopAndCollect returns collected bytes alongside firstErr.
		collected, err := rec.StopAndCollect(context.Background())
		if !errors.Is(err, firstErr) || !bytes.Equal(collected, []byte("ab")) {
			t.Fatalf("StopAndCollect got (%q, %v), want (ab, %v)", collected, err, firstErr)
		}

		// Owner disposal closes recorder and stops stream.
		owner.Dispose()
		if rb.closed != 1 || sb.stopped != 1 {
			t.Fatalf("dispose counts got closed=%d stopped=%d, want 1/1", rb.closed, sb.stopped)
		}
		// Post-close OnData/OnError are no-ops.
		rec.OnData(func([]byte) {})()
		rec.OnError(func(error) {})()
	})

	t.Run("media_session_playback_and_cloneBytes", func(t *testing.T) {
		var gotState MediaPlaybackState
		restore := SetProvider(&coverProvider{
			playbackFn: func(s MediaPlaybackState) { gotState = s },
		})
		SetPlaybackState(MediaPlaybackState("invalid"))
		if gotState != PlaybackNone {
			t.Fatalf("invalid playback state got %q, want %q", gotState, PlaybackNone)
		}
		restore()
		// Exercise native no-op platform fallback.
		SetPlaybackState(PlaybackPlaying)

		// cloneBytes empty non-nil vs nil.
		if got := cloneBytes(nil); got != nil {
			t.Fatalf("cloneBytes(nil) got %#v, want nil", got)
		}
		if got := cloneBytes([]byte{}); got == nil || len(got) != 0 {
			t.Fatalf("cloneBytes(empty) got %#v, want non-nil empty", got)
		}

		// SetMediaSession with nil ctx and artwork clone + owner disposal.
		var cleared int
		p := &coverProvider{
			sessionFn: func(_ context.Context, meta MediaMetadata, _ MediaSessionHandlers) func() {
				if len(meta.Artwork) != 1 || meta.Artwork[0].Src != "/art.png" {
					t.Fatalf("unexpected metadata artwork: %+v", meta.Artwork)
				}
				return func() { cleared++ }
			},
		}
		//nolint:staticcheck // intentionally testing nil ctx guard
		sctx := WithProvider(nil, p)
		art := []MediaArtwork{{Src: "/art.png", Sizes: "96x96"}}
		clearFn := SetMediaSession(sctx, MediaMetadata{Title: "Song", Artwork: art}, MediaSessionHandlers{})
		art[0].Src = "/mutated.png"
		clearFn()
		clearFn() // idempotent
		if cleared != 1 {
			t.Fatalf("clear called %d times, want 1", cleared)
		}
		// Disposed scope returns no-op clear.
		dctx, owner := rx.NewRootContext(sctx)
		owner.Dispose()
		SetMediaSession(dctx, MediaMetadata{Title: "Skipped"}, MediaSessionHandlers{})()
	})
}
