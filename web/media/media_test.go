package media_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/media"
)

// --- Deterministic test provider & mocks ---

type mockStreamBackend struct {
	mu        sync.Mutex
	id        string
	active    bool
	tracks    []media.TrackInfo
	stopCalls int
}

func (s *mockStreamBackend) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

func (s *mockStreamBackend) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *mockStreamBackend) Tracks() []media.TrackInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]media.TrackInfo, len(s.tracks))
	copy(out, s.tracks)
	return out
}

func (s *mockStreamBackend) SetTrackEnabled(kind string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tracks {
		if kind == "" || s.tracks[i].Kind == kind {
			s.tracks[i].Enabled = enabled
		}
	}
}

func (s *mockStreamBackend) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopCalls++
	s.active = false
	for i := range s.tracks {
		s.tracks[i].Enabled = false
	}
}

func (s *mockStreamBackend) StopCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopCalls
}

type mockRecorderBackend struct {
	mu            sync.Mutex
	state         media.RecorderState
	mimeType      string
	opts          media.RecorderOptions
	lastTimeslice time.Duration
	cb            media.RecorderCallbacks
	finalChunk    []byte
	asyncStop     bool
	hangStop      bool
	stopCalls     int
	closeCalls    int
}

func (r *mockRecorderBackend) Start(timeslice time.Duration) error {
	r.mu.Lock()
	r.state = media.RecorderRecording
	r.lastTimeslice = timeslice
	r.mu.Unlock()
	return nil
}

func (r *mockRecorderBackend) Stop() error {
	r.mu.Lock()
	r.stopCalls++
	r.state = media.RecorderInactive
	cb := r.cb
	final := append([]byte(nil), r.finalChunk...)
	async := r.asyncStop
	hang := r.hangStop
	r.mu.Unlock()

	if hang {
		return nil
	}
	finish := func() {
		if len(final) > 0 && cb.OnData != nil {
			cb.OnData(final)
		}
		if cb.OnStop != nil {
			cb.OnStop()
		}
	}
	if async {
		go func() {
			time.Sleep(15 * time.Millisecond)
			finish()
		}()
	} else {
		finish()
	}
	return nil
}

func (r *mockRecorderBackend) Pause() error {
	r.mu.Lock()
	r.state = media.RecorderPaused
	r.mu.Unlock()
	return nil
}

func (r *mockRecorderBackend) Resume() error {
	r.mu.Lock()
	r.state = media.RecorderRecording
	r.mu.Unlock()
	return nil
}

func (r *mockRecorderBackend) State() media.RecorderState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

func (r *mockRecorderBackend) MIMEType() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mimeType
}

func (r *mockRecorderBackend) Close() {
	r.mu.Lock()
	r.closeCalls++
	r.state = media.RecorderInactive
	r.mu.Unlock()
}

func (r *mockRecorderBackend) EmitData(chunk []byte) {
	r.mu.Lock()
	cb := r.cb
	r.mu.Unlock()
	if cb.OnData != nil {
		cb.OnData(chunk)
	}
}

func (r *mockRecorderBackend) EmitError(err error) {
	r.mu.Lock()
	cb := r.cb
	r.mu.Unlock()
	if cb.OnError != nil {
		cb.OnError(err)
	}
}

type mockProvider struct {
	mu sync.Mutex

	// GetUserMedia
	getUserMediaCalls int
	lastConstraints   media.MediaConstraints
	getUserMediaErr   error
	onGetUserMedia    func(ctx context.Context, c media.MediaConstraints)
	lastStream        *mockStreamBackend

	// MediaRecorder
	supportedTypes   map[string]bool
	newRecorderErr   error
	lastRecorder     *mockRecorderBackend
	lastRecorderOpts media.RecorderOptions
	nextFinalChunk   []byte
	nextAsyncStop    bool
	nextHangStop     bool

	// MediaSession
	sessionCalls     int
	sessionCleared   int
	lastMeta         media.MediaMetadata
	lastHandlers     media.MediaSessionHandlers
	activeSession    bool
	playbackStates   []media.MediaPlaybackState
	currentPlayState media.MediaPlaybackState
}

func newMockProvider() *mockProvider {
	return &mockProvider{
		supportedTypes: map[string]bool{
			"video/webm;codecs=vp9,opus": true,
			"audio/webm;codecs=opus":     true,
		},
	}
}

func (p *mockProvider) GetUserMedia(ctx context.Context, c media.MediaConstraints) (media.StreamBackend, error) {
	p.mu.Lock()
	p.getUserMediaCalls++
	p.lastConstraints = c
	hook := p.onGetUserMedia
	err := p.getUserMediaErr
	p.mu.Unlock()

	if hook != nil {
		hook(ctx, c)
	}
	if err != nil {
		return nil, err
	}

	var tracks []media.TrackInfo
	if c.Audio {
		tracks = append(tracks, media.TrackInfo{
			ID:      "audio-1",
			Kind:    "audio",
			Label:   "Built-in Microphone",
			Enabled: true,
		})
	}
	if c.Video {
		tracks = append(tracks, media.TrackInfo{
			ID:      "video-1",
			Kind:    "video",
			Label:   "Front Camera",
			Enabled: true,
		})
	}
	sb := &mockStreamBackend{
		id:     "stream-1",
		active: true,
		tracks: tracks,
	}
	p.mu.Lock()
	p.lastStream = sb
	p.mu.Unlock()
	return sb, nil
}

func (p *mockProvider) NewRecorder(_ context.Context, _ *media.MediaStream, opts media.RecorderOptions, cb media.RecorderCallbacks) (media.RecorderBackend, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastRecorderOpts = opts
	if p.newRecorderErr != nil {
		return nil, p.newRecorderErr
	}
	if opts.MIMEType != "" && !p.supportedTypes[opts.MIMEType] {
		return nil, media.ErrUnsupportedType
	}
	mime := opts.MIMEType
	if mime == "" {
		mime = "video/webm;codecs=vp9,opus"
	}
	rb := &mockRecorderBackend{
		state:      media.RecorderInactive,
		mimeType:   mime,
		opts:       opts,
		cb:         cb,
		finalChunk: append([]byte(nil), p.nextFinalChunk...),
		asyncStop:  p.nextAsyncStop,
		hangStop:   p.nextHangStop,
	}
	p.lastRecorder = rb
	return rb, nil
}

func (p *mockProvider) IsTypeSupported(mimeType string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.supportedTypes[mimeType]
}

func (p *mockProvider) SetMediaSession(_ context.Context, meta media.MediaMetadata, handlers media.MediaSessionHandlers) func() {
	p.mu.Lock()
	p.sessionCalls++
	p.lastMeta = meta
	p.lastHandlers = handlers
	p.activeSession = true
	p.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			p.sessionCleared++
			p.activeSession = false
			p.lastHandlers = media.MediaSessionHandlers{}
			p.mu.Unlock()
		})
	}
}

func (p *mockProvider) SetPlaybackState(state media.MediaPlaybackState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.currentPlayState = state
	p.playbackStates = append(p.playbackStates, state)
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

// --- Native Fallback & Zero-Value Safety Tests ---

func TestNativeUnavailableWithoutProvider(t *testing.T) {
	ctx := context.Background()

	if _, err := media.GetUserMedia(ctx, media.MediaConstraints{}); !errors.Is(err, media.ErrInvalidConstraints) {
		t.Fatalf("GetUserMedia(empty) error = %v, want ErrInvalidConstraints", err)
	}
	if _, err := media.GetUserMedia(ctx, media.MediaConstraints{Audio: true}); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("GetUserMedia(unmocked) error = %v, want ErrUnavailable", err)
	}
	if _, err := media.GetUserMedia(nil, media.MediaConstraints{Video: true}); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("GetUserMedia(nil ctx) error = %v, want ErrUnavailable", err)
	}
	if _, err := media.NewRecorder(ctx, nil, media.RecorderOptions{}); !errors.Is(err, media.ErrNilStream) {
		t.Fatalf("NewRecorder(nil stream) error = %v, want ErrNilStream", err)
	}
	if media.IsTypeSupported("video/webm") {
		t.Fatal("IsTypeSupported() without provider = true, want false")
	}

	clear := media.SetMediaSession(ctx, media.MediaMetadata{Title: "Track"}, media.MediaSessionHandlers{})
	if clear == nil {
		t.Fatal("SetMediaSession returned nil clear func")
	}
	clear()
	clear()

	media.SetPlaybackState(media.PlaybackPlaying)
}

func TestNilReceiverSafety(t *testing.T) {
	var s *media.MediaStream
	if s.ID() != "" || s.Active() || s.Tracks() != nil {
		t.Fatal("nil MediaStream getters returned unexpected non-zero values")
	}
	if jsVal, ok := s.JSStream(); jsVal != nil || ok {
		t.Fatal("nil MediaStream.JSStream() returned non-empty")
	}
	s.SetTrackEnabled("audio", false)
	s.Stop()

	var r *media.Recorder
	if r.State() != media.RecorderInactive || r.MIMEType() != "" {
		t.Fatal("nil Recorder getters returned unexpected non-zero values")
	}
	if err := r.Start(0); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("nil Recorder.Start() = %v, want ErrUnavailable", err)
	}
	if err := r.Pause(); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("nil Recorder.Pause() = %v, want ErrUnavailable", err)
	}
	if err := r.Resume(); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("nil Recorder.Resume() = %v, want ErrUnavailable", err)
	}
	if err := r.Stop(); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("nil Recorder.Stop() = %v, want ErrUnavailable", err)
	}
	if _, err := r.StopAndCollect(context.Background()); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("nil Recorder.StopAndCollect() = %v, want ErrUnavailable", err)
	}
	unsubData := r.OnData(func([]byte) {})
	unsubErr := r.OnError(func(error) {})
	unsubData()
	unsubErr()
}

// --- Deliverable 1: GetUserMedia Tests ---

func TestGetUserMediaConstraintsAndTrackControls(t *testing.T) {
	p := newMockProvider()
	ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))
	defer owner.Dispose()

	wantConstraints := media.MediaConstraints{
		Audio:      true,
		Video:      true,
		FacingMode: "environment",
		Width:      1280,
		Height:     720,
		FrameRate:  30,
	}

	stream, err := media.GetUserMedia(ctx, wantConstraints)
	if err != nil {
		t.Fatalf("GetUserMedia failed: %v", err)
	}
	if p.lastConstraints != wantConstraints {
		t.Fatalf("constraints = %+v, want %+v", p.lastConstraints, wantConstraints)
	}
	if stream.ID() != "stream-1" {
		t.Fatalf("stream.ID() = %q, want %q", stream.ID(), "stream-1")
	}
	if !stream.Active() {
		t.Fatal("stream.Active() = false, want true")
	}

	tracks := stream.Tracks()
	if len(tracks) != 2 {
		t.Fatalf("len(Tracks()) = %d, want 2", len(tracks))
	}
	// Mutating returned slice must not mutate underlying tracks.
	tracks[0].Enabled = false
	if !stream.Tracks()[0].Enabled {
		t.Fatal("mutating Tracks() snapshot mutated internal state")
	}

	stream.SetTrackEnabled("audio", false)
	for _, tr := range stream.Tracks() {
		if tr.Kind == "audio" && tr.Enabled {
			t.Fatal("audio track still enabled after SetTrackEnabled(\"audio\", false)")
		}
		if tr.Kind == "video" && !tr.Enabled {
			t.Fatal("video track disabled when only audio was toggled")
		}
	}

	stream.SetTrackEnabled("video", false)
	for _, tr := range stream.Tracks() {
		if tr.Enabled {
			t.Fatalf("track %q still enabled", tr.Kind)
		}
	}

	stream.SetTrackEnabled("", true)
	for _, tr := range stream.Tracks() {
		if !tr.Enabled {
			t.Fatalf("track %q not re-enabled by SetTrackEnabled(\"\", true)", tr.Kind)
		}
	}

	// Stop is idempotent.
	stream.Stop()
	stream.Stop()
	if stream.Active() {
		t.Fatal("stream.Active() = true after Stop()")
	}
	if got := p.lastStream.StopCalls(); got != 1 {
		t.Fatalf("backend Stop() called %d times, want 1", got)
	}
}

func TestGetUserMediaAutoStopOnOwnerDisposal(t *testing.T) {
	p := newMockProvider()
	ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))

	stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Audio: true, Video: true})
	if err != nil {
		t.Fatalf("GetUserMedia failed: %v", err)
	}
	if !stream.Active() {
		t.Fatal("stream expected active before owner disposal")
	}

	// Disposing rx.Owner must synchronously stop all camera/mic tracks.
	owner.Dispose()

	if stream.Active() {
		t.Fatal("stream still active after rx.Owner.Dispose()")
	}
	if got := p.lastStream.StopCalls(); got != 1 {
		t.Fatalf("backend Stop() calls = %d, want 1", got)
	}

	// Calling GetUserMedia on an already-disposed owner must fail without opening hardware.
	beforeCalls := p.getUserMediaCalls
	if _, err := media.GetUserMedia(ctx, media.MediaConstraints{Video: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetUserMedia on disposed owner error = %v, want context.Canceled", err)
	}
	if p.getUserMediaCalls != beforeCalls {
		t.Fatal("GetUserMedia invoked provider even though owner was already disposed")
	}
}

func TestGetUserMediaAutoStopOnContextCancel(t *testing.T) {
	p := newMockProvider()
	ctx, cancel := context.WithCancel(media.WithProvider(context.Background(), p))

	stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Video: true, FacingMode: "user"})
	if err != nil {
		t.Fatalf("GetUserMedia failed: %v", err)
	}
	if !stream.Active() {
		t.Fatal("stream expected active before context cancel")
	}

	cancel()

	waitUntil(t, time.Second, func() bool {
		return !stream.Active() && p.lastStream.StopCalls() == 1
	}, "stream was not automatically stopped after ctx.Done()")
}

func TestGetUserMediaStopsStreamIfOwnerDisposedDuringAcquisition(t *testing.T) {
	p := newMockProvider()
	ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))

	p.onGetUserMedia = func(_ context.Context, _ media.MediaConstraints) {
		// Simulate component unmount racing with browser permission prompt.
		owner.Dispose()
	}

	stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Video: true})
	if !errors.Is(err, context.Canceled) || stream != nil {
		t.Fatalf("GetUserMedia during owner disposal = (%v, %v), want (nil, context.Canceled)", stream, err)
	}
	if p.lastStream == nil || p.lastStream.StopCalls() != 1 {
		t.Fatalf("raced stream was not immediately stopped (stopCalls=%v)", p.lastStream)
	}
}

func TestGetUserMediaErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"permission_denied", media.ErrPermissionDenied, media.ErrPermissionDenied},
		{"device_not_found", media.ErrDeviceNotFound, media.ErrDeviceNotFound},
		{"unavailable", media.ErrUnavailable, media.ErrUnavailable},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newMockProvider()
			p.getUserMediaErr = tc.err
			ctx := media.WithProvider(context.Background(), p)
			_, err := media.GetUserMedia(ctx, media.MediaConstraints{Video: true})
			if !errors.Is(err, tc.want) {
				t.Fatalf("GetUserMedia error = %v, want %v", err, tc.want)
			}
		})
	}
}

// --- Deliverable 2: MediaRecorder Tests ---

func TestIsTypeSupportedWithDefaultProvider(t *testing.T) {
	p := newMockProvider()
	restore := media.SetProvider(p)
	defer restore()

	if !media.IsTypeSupported("video/webm;codecs=vp9,opus") {
		t.Fatal("expected video/webm;codecs=vp9,opus to be supported")
	}
	if media.IsTypeSupported("video/x-unsupported") {
		t.Fatal("expected video/x-unsupported to be unsupported")
	}
	if media.IsTypeSupported("   ") {
		t.Fatal("expected blank MIME type to be unsupported")
	}
}

func TestRecorderLifecyclePauseResumeChunksAndCollect(t *testing.T) {
	p := newMockProvider()
	p.nextFinalChunk = []byte("-final")
	p.nextAsyncStop = true

	ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))
	defer owner.Dispose()

	stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Audio: true, Video: true})
	if err != nil {
		t.Fatalf("GetUserMedia failed: %v", err)
	}

	opts := media.RecorderOptions{
		MIMEType:           "video/webm;codecs=vp9,opus",
		AudioBitsPerSecond: 128000,
		VideoBitsPerSecond: 2500000,
	}
	rec, err := media.NewRecorder(ctx, stream, opts)
	if err != nil {
		t.Fatalf("NewRecorder failed: %v", err)
	}
	if p.lastRecorderOpts != opts {
		t.Fatalf("recorder options = %+v, want %+v", p.lastRecorderOpts, opts)
	}
	if rec.MIMEType() != opts.MIMEType {
		t.Fatalf("MIMEType() = %q, want %q", rec.MIMEType(), opts.MIMEType)
	}
	if rec.State() != media.RecorderInactive {
		t.Fatalf("initial State() = %q, want inactive", rec.State())
	}

	// Invalid transitions while inactive.
	if err := rec.Pause(); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("Pause() while inactive = %v, want ErrInvalidState", err)
	}
	if err := rec.Resume(); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("Resume() while inactive = %v, want ErrInvalidState", err)
	}
	if err := rec.Stop(); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("Stop() while inactive = %v, want ErrInvalidState", err)
	}
	if _, err := rec.StopAndCollect(ctx); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("StopAndCollect() while inactive = %v, want ErrInvalidState", err)
	}

	var mu sync.Mutex
	var gotSub1 [][]byte
	var gotSub2 [][]byte

	unsub1 := rec.OnData(func(chunk []byte) {
		mu.Lock()
		gotSub1 = append(gotSub1, append([]byte(nil), chunk...))
		mu.Unlock()
		// Mutate received slice to ensure isolation across listeners and collector.
		if len(chunk) > 0 {
			chunk[0] = 'X'
		}
	})
	unsub2 := rec.OnData(func(chunk []byte) {
		mu.Lock()
		gotSub2 = append(gotSub2, append([]byte(nil), chunk...))
		mu.Unlock()
	})
	defer unsub1()

	if err := rec.Start(250 * time.Millisecond); err != nil {
		t.Fatalf("Start() failed: %v", err)
	}
	if rec.State() != media.RecorderRecording {
		t.Fatalf("State() after Start = %q, want recording", rec.State())
	}
	if p.lastRecorder.lastTimeslice != 250*time.Millisecond {
		t.Fatalf("timeslice = %v, want 250ms", p.lastRecorder.lastTimeslice)
	}
	if err := rec.Start(0); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("second Start() while recording = %v, want ErrInvalidState", err)
	}
	if err := rec.Resume(); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("Resume() while recording = %v, want ErrInvalidState", err)
	}

	p.lastRecorder.EmitData([]byte("chunk1"))

	if err := rec.Pause(); err != nil {
		t.Fatalf("Pause() failed: %v", err)
	}
	if rec.State() != media.RecorderPaused {
		t.Fatalf("State() after Pause = %q, want paused", rec.State())
	}
	if err := rec.Pause(); !errors.Is(err, media.ErrInvalidState) {
		t.Fatalf("Pause() while paused = %v, want ErrInvalidState", err)
	}

	if err := rec.Resume(); err != nil {
		t.Fatalf("Resume() failed: %v", err)
	}
	if rec.State() != media.RecorderRecording {
		t.Fatalf("State() after Resume = %q, want recording", rec.State())
	}

	// Unsubscribe listener 2 before chunk2.
	unsub2()
	unsub2() // idempotent

	p.lastRecorder.EmitData([]byte("-chunk2"))

	full, err := rec.StopAndCollect(ctx)
	if err != nil {
		t.Fatalf("StopAndCollect() failed: %v", err)
	}
	wantFull := []byte("chunk1-chunk2-final")
	if !bytes.Equal(full, wantFull) {
		t.Fatalf("StopAndCollect() = %q, want %q", full, wantFull)
	}
	if rec.State() != media.RecorderInactive {
		t.Fatalf("State() after StopAndCollect = %q, want inactive", rec.State())
	}

	mu.Lock()
	if len(gotSub1) != 3 {
		t.Fatalf("sub1 got %d chunks, want 3", len(gotSub1))
	}
	if !bytes.Equal(gotSub1[0], []byte("chunk1")) || !bytes.Equal(gotSub1[1], []byte("-chunk2")) || !bytes.Equal(gotSub1[2], []byte("-final")) {
		t.Fatalf("sub1 chunks = %q, unexpected", gotSub1)
	}
	if len(gotSub2) != 1 || !bytes.Equal(gotSub2[0], []byte("chunk1")) {
		t.Fatalf("sub2 chunks = %q, want only [chunk1]", gotSub2)
	}
	mu.Unlock()

	// Starting a second session resets the collected buffer.
	p.lastRecorder.mu.Lock()
	p.lastRecorder.finalChunk = []byte("session2")
	p.lastRecorder.asyncStop = false
	p.lastRecorder.mu.Unlock()

	if err := rec.Start(0); err != nil {
		t.Fatalf("second session Start() failed: %v", err)
	}
	secondFull, err := rec.StopAndCollect(ctx)
	if err != nil {
		t.Fatalf("second session StopAndCollect() failed: %v", err)
	}
	if !bytes.Equal(secondFull, []byte("session2")) {
		t.Fatalf("second session collected = %q, want %q", secondFull, "session2")
	}
}

func TestRecorderOnErrorAndUnsupportedMIMEType(t *testing.T) {
	p := newMockProvider()
	ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))
	defer owner.Dispose()

	stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Audio: true})
	if err != nil {
		t.Fatalf("GetUserMedia failed: %v", err)
	}

	if _, err := media.NewRecorder(ctx, stream, media.RecorderOptions{MIMEType: "audio/unsupported"}); !errors.Is(err, media.ErrUnsupportedType) {
		t.Fatalf("NewRecorder(unsupported) = %v, want ErrUnsupportedType", err)
	}

	rec, err := media.NewRecorder(ctx, stream, media.RecorderOptions{MIMEType: "audio/webm;codecs=opus"})
	if err != nil {
		t.Fatalf("NewRecorder failed: %v", err)
	}

	var gotErrs []error
	unsub := rec.OnError(func(err error) {
		gotErrs = append(gotErrs, err)
	})

	if err := rec.Start(0); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	boom := errors.New("encoder failure")
	p.lastRecorder.EmitError(boom)
	unsub()
	p.lastRecorder.EmitError(errors.New("ignored after unsub"))

	if len(gotErrs) != 1 || !errors.Is(gotErrs[0], boom) {
		t.Fatalf("OnError received %v, want [%v]", gotErrs, boom)
	}

	_, err = rec.StopAndCollect(ctx)
	if !errors.Is(err, boom) {
		t.Fatalf("StopAndCollect error = %v, want %v", err, boom)
	}
}

func TestRecorderStopAndCollectRespectsContextAndOwnerDisposal(t *testing.T) {
	t.Run("context_timeout", func(t *testing.T) {
		p := newMockProvider()
		p.nextHangStop = true
		ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))
		defer owner.Dispose()

		stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Audio: true})
		if err != nil {
			t.Fatalf("GetUserMedia failed: %v", err)
		}
		rec, err := media.NewRecorder(ctx, stream, media.RecorderOptions{})
		if err != nil {
			t.Fatalf("NewRecorder failed: %v", err)
		}
		if err := rec.Start(0); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		collectCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		if _, err := rec.StopAndCollect(collectCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("StopAndCollect timeout error = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("owner_disposal_stops_and_closes_recorder", func(t *testing.T) {
		p := newMockProvider()
		ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))

		stream, err := media.GetUserMedia(ctx, media.MediaConstraints{Audio: true})
		if err != nil {
			t.Fatalf("GetUserMedia failed: %v", err)
		}
		rec, err := media.NewRecorder(ctx, stream, media.RecorderOptions{})
		if err != nil {
			t.Fatalf("NewRecorder failed: %v", err)
		}
		if err := rec.Start(0); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		owner.Dispose()

		if rec.State() != media.RecorderInactive {
			t.Fatalf("State() after owner disposal = %q, want inactive", rec.State())
		}
		p.lastRecorder.mu.Lock()
		stopCalls := p.lastRecorder.stopCalls
		closeCalls := p.lastRecorder.closeCalls
		p.lastRecorder.mu.Unlock()
		if stopCalls == 0 || closeCalls != 1 {
			t.Fatalf("recorder cleanup on disposal: stopCalls=%d, closeCalls=%d", stopCalls, closeCalls)
		}
	})
}

// --- Deliverable 3: MediaSession Tests ---

func TestSetMediaSessionHandlersPlaybackStateAndCleanup(t *testing.T) {
	p := newMockProvider()
	restore := media.SetProvider(p)
	defer restore()

	ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))

	var counts [7]atomic.Int32
	meta := media.MediaMetadata{
		Title:  "Midnight City",
		Artist: "M83",
		Album:  "Hurry Up, We're Dreaming",
		Artwork: []media.MediaArtwork{
			{Src: "https://example.com/art-512.png", Sizes: "512x512", Type: "image/png"},
		},
	}
	handlers := media.MediaSessionHandlers{
		Play:          func() { counts[0].Add(1) },
		Pause:         func() { counts[1].Add(1) },
		Stop:          func() { counts[2].Add(1) },
		SeekBackward:  func() { counts[3].Add(1) },
		SeekForward:   func() { counts[4].Add(1) },
		PreviousTrack: func() { counts[5].Add(1) },
		NextTrack:     func() { counts[6].Add(1) },
	}

	clear := media.SetMediaSession(ctx, meta, handlers)
	// Mutating caller's artwork slice must not affect stored metadata.
	meta.Artwork[0].Src = "mutated"

	p.mu.Lock()
	if !p.activeSession || p.sessionCalls != 1 {
		t.Fatalf("expected active session (calls=%d)", p.sessionCalls)
	}
	if p.lastMeta.Title != "Midnight City" || p.lastMeta.Artist != "M83" || p.lastMeta.Album != "Hurry Up, We're Dreaming" {
		t.Fatalf("unexpected metadata: %+v", p.lastMeta)
	}
	if len(p.lastMeta.Artwork) != 1 || p.lastMeta.Artwork[0].Src != "https://example.com/art-512.png" {
		t.Fatalf("unexpected artwork: %+v", p.lastMeta.Artwork)
	}
	h := p.lastHandlers
	p.mu.Unlock()

	h.Play()
	h.Pause()
	h.Stop()
	h.SeekBackward()
	h.SeekForward()
	h.PreviousTrack()
	h.NextTrack()

	for i := range counts {
		if counts[i].Load() != 1 {
			t.Fatalf("handler %d count = %d, want 1", i, counts[i].Load())
		}
	}

	media.SetPlaybackState(media.PlaybackPlaying)
	media.SetPlaybackState(media.PlaybackPaused)
	media.SetPlaybackState(media.PlaybackNone)
	media.SetPlaybackState(media.MediaPlaybackState("invalid"))

	p.mu.Lock()
	wantStates := []media.MediaPlaybackState{
		media.PlaybackPlaying,
		media.PlaybackPaused,
		media.PlaybackNone,
		media.PlaybackNone,
	}
	if len(p.playbackStates) != len(wantStates) {
		t.Fatalf("playbackStates = %v, want %v", p.playbackStates, wantStates)
	}
	for i := range wantStates {
		if p.playbackStates[i] != wantStates[i] {
			t.Fatalf("playbackStates[%d] = %q, want %q", i, p.playbackStates[i], wantStates[i])
		}
	}
	p.mu.Unlock()

	// Manual clear is idempotent and owner disposal afterwards must not double-clear.
	clear()
	clear()
	owner.Dispose()

	p.mu.Lock()
	cleared := p.sessionCleared
	active := p.activeSession
	p.mu.Unlock()
	if active || cleared != 1 {
		t.Fatalf("after clear+dispose: active=%v, cleared=%d, want active=false, cleared=1", active, cleared)
	}
}

func TestSetMediaSessionAutoCleanupOnOwnerDisposalAndContextCancel(t *testing.T) {
	t.Run("owner_disposal", func(t *testing.T) {
		p := newMockProvider()
		ctx, owner := rx.NewRootContext(media.WithProvider(context.Background(), p))

		_ = media.SetMediaSession(ctx, media.MediaMetadata{Title: "Episode 1"}, media.MediaSessionHandlers{
			Play: func() {},
		})
		if !p.activeSession {
			t.Fatal("expected active media session before owner disposal")
		}

		owner.Dispose()

		if p.activeSession || p.sessionCleared != 1 {
			t.Fatalf("expected automatic clear on owner disposal: active=%v cleared=%d", p.activeSession, p.sessionCleared)
		}

		// Calling SetMediaSession on disposed owner is a safe no-op.
		noop := media.SetMediaSession(ctx, media.MediaMetadata{Title: "Ignored"}, media.MediaSessionHandlers{})
		noop()
		if p.sessionCalls != 1 {
			t.Fatalf("sessionCalls = %d, want 1 (disposed owner should skip setup)", p.sessionCalls)
		}
	})

	t.Run("context_cancel", func(t *testing.T) {
		p := newMockProvider()
		ctx, cancel := context.WithCancel(media.WithProvider(context.Background(), p))

		_ = media.SetMediaSession(ctx, media.MediaMetadata{Title: "Track"}, media.MediaSessionHandlers{
			Pause: func() {},
		})
		cancel()

		waitUntil(t, time.Second, func() bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			return !p.activeSession && p.sessionCleared == 1
		}, "SetMediaSession was not automatically cleared on ctx.Done()")
	})
}
