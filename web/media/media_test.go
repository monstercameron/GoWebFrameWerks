package media_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/media"
)

// --- Native Fallback & Zero-Value Safety Tests ---

func TestNativeUnavailableWithoutProvider(t *testing.T) {
	ctx := context.Background()

	if _, err := media.UserMedia(ctx, media.MediaConstraints{}); !errors.Is(err, media.ErrInvalidConstraints) {
		t.Fatalf("UserMedia(empty) error = %v, want ErrInvalidConstraints", err)
	}
	if _, err := media.UserMedia(ctx, media.MediaConstraints{Audio: true}); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("UserMedia(unmocked) error = %v, want ErrUnavailable", err)
	}
	if _, err := media.UserMedia(nil, media.MediaConstraints{Video: true}); !errors.Is(err, media.ErrUnavailable) {
		t.Fatalf("UserMedia(nil ctx) error = %v, want ErrUnavailable", err)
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
