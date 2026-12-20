package media

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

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
	if jsutil.InEventDispatch(ctx) {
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
