package media

import (
	"sync"
)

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
