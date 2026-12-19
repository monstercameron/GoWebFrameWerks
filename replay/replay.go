// Package replay provides a deterministic record-and-replay bug-report engine
// for GoWebFrameWerks applications. Core recording types and the deterministic
// JSON codec are portable across native Go and WebAssembly with zero reflect,
// fmt, or encoding/json dependencies.
package replay

import (
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Version is the current replay session wire format version.
const Version = 1

// EventKind identifies a deterministic user or runtime event in a replay trace.
type EventKind string

const (
	// EventClick is a click event.
	EventClick EventKind = "click"
	// EventInput is an input event.
	EventInput EventKind = "input"
	// EventSubmit is a form submit event.
	EventSubmit EventKind = "submit"
	// EventNavigate is a navigation event.
	EventNavigate EventKind = "navigate"
	// EventTimerAdvance is a fake-clock advance.
	EventTimerAdvance EventKind = "timer_advance"
	// EventSignalSet is a signal write.
	EventSignalSet EventKind = "signal_set"
	// EventRPCResponse is an RPC response.
	EventRPCResponse EventKind = "rpc_response"
	// EventOnline is a connectivity change to online.
	EventOnline EventKind = "online"
	// EventReducedMotion is a reduced-motion preference change.
	EventReducedMotion EventKind = "reduced_motion"
)

// Step is a single recorded event in a deterministic replay session.
type Step struct {
	Seq      int               `json:"seq"`
	OffsetMs int64             `json:"offsetMs"`
	Kind     EventKind         `json:"kind"`
	Selector string            `json:"selector,omitempty"`
	Value    string            `json:"value,omitempty"`
	Target   string            `json:"target,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
}

// Session is a portable, deterministic bug-report replay recording.
type Session struct {
	FormatVersion   int    `json:"formatVersion"`
	AppVersion      string `json:"appVersion,omitempty"`
	InitialURL      string `json:"initialURL"`
	InitialLocale   string `json:"initialLocale,omitempty"`
	Seed            int64  `json:"seed,omitempty"`
	Steps           []Step `json:"steps"`
	ExpectedError   string `json:"expectedError,omitempty"`
	ExpectedDOMHash string `json:"expectedDOMHash,omitempty"`
}

// RecorderOption configures a Recorder created with NewRecorder.
type RecorderOption func(*Recorder)

// WithAppVersion sets the application version recorded in the session metadata.
func WithAppVersion(v string) RecorderOption {
	return func(r *Recorder) { r.appVersion = v }
}

// WithLocale sets the initial BCP-47 locale recorded in the session metadata.
func WithLocale(locale string) RecorderOption {
	return func(r *Recorder) { r.initialLocale = locale }
}

// WithSeed sets the deterministic PRNG seed recorded in the session metadata.
func WithSeed(seed int64) RecorderOption {
	return func(r *Recorder) { r.seed = seed }
}

// WithClock overrides the monotonic millisecond clock used to compute Step.OffsetMs.
func WithClock(nowMs func() int64) RecorderOption {
	return func(r *Recorder) {
		if nowMs != nil {
			r.nowMs = nowMs
		}
	}
}

// Recorder thread-safely captures an ordered stream of deterministic UI and
// runtime events into a portable Session snapshot.
type Recorder struct {
	mu              sync.Mutex
	appVersion      string
	initialURL      string
	initialLocale   string
	seed            int64
	startMs         int64
	nowMs           func() int64
	steps           []Step
	expectedError   string
	expectedDOMHash string
}

// NewRecorder creates a thread-safe Recorder rooted at initialURL.
func NewRecorder(initialURL string, opts ...RecorderOption) *Recorder {
	if initialURL == "" {
		initialURL = "/"
	}
	r := &Recorder{
		initialURL: initialURL,
		nowMs: func() int64 {
			return time.Now().UnixMilli()
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	r.startMs = r.nowMs()
	return r
}

// skipNumber consumes one number conforming strictly to RFC 8259 Section 6:
//
//	number = [ minus ] int [ frac ] [ exp ]
//	int    = zero / ( digit1-9 *DIGIT )
//	frac   = decimal-point 1*DIGIT
//	exp    = e [ minus / plus ] 1*DIGIT
func (p *jsonParser) skipNumber() error {
	p.consume('-')
	if p.pos >= len(p.data) {
		return replayErr("replay: invalid JSON number")
	}
	if p.data[p.pos] == '0' {
		p.pos++
	} else if p.data[p.pos] >= '1' && p.data[p.pos] <= '9' {
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return replayErr("replay: invalid JSON number")
	}
	if p.consume('.') {
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return replayErr("replay: invalid JSON number")
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return replayErr("replay: invalid JSON number")
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	return nil
}

// replayErr returns a decode error carrying the replay decode code.
func replayErr(msg string) error {
	return errcode.New(errcode.ReplayDecode, msg, nil)
}
