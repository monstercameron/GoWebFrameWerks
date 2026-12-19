// Package realtime provides resilient browser realtime transport primitives:
// WebSocketClient (with exponential backoff and jitter reconnect), EventSourceClient
// (Server-Sent Events with LastEventID tracking), and BroadcastBus (cross-tab
// BroadcastChannel pub/sub).
package realtime

import (
	"errors"
	"math"
	"time"
)

// ErrClosed indicates an operation was attempted on a closed client or channel.
var ErrClosed = errors.New("realtime: connection or channel is closed")

// ErrNotOpen indicates a send was attempted while the WebSocket is not in the Open state.
var ErrNotOpen = errors.New("realtime: connection is not open")

// ErrUnsupported indicates the requested browser API is unavailable.
var ErrUnsupported = errors.New("realtime: unsupported in current environment")

// ErrInvalidURL indicates an empty or disallowed endpoint URL.
var ErrInvalidURL = errors.New("realtime: invalid URL")

// ErrInvalidChannel indicates an empty BroadcastChannel name.
var ErrInvalidChannel = errors.New("realtime: invalid channel name")

// ConnState represents the lifecycle state of a WebSocketClient.
type ConnState uint8

const (
	// Connecting indicates an initial connection attempt is in progress.
	Connecting ConnState = iota
	// Open indicates the connection is established and ready to send/receive.
	Open
	// Reconnecting indicates the connection dropped and a backoff retry is scheduled.
	Reconnecting
	// Closed indicates the connection was permanently closed.
	Closed
)

// String returns the human-readable name of the ConnState.
func (s ConnState) String() string {
	switch s {
	case Connecting:
		return "Connecting"
	case Open:
		return "Open"
	case Reconnecting:
		return "Reconnecting"
	case Closed:
		return "Closed"
	default:
		return "Unknown"
	}
}

// WebSocketOptions configures WebSocketClient connection and reconnect behavior.
type WebSocketOptions struct {
	// InitialBackoff is the base delay before the first reconnect attempt.
	// Defaults to 250ms when <= 0.
	InitialBackoff time.Duration
	// MaxBackoff caps the exponential reconnect delay. Defaults to 30s when <= 0.
	MaxBackoff time.Duration
	// MaxRetries limits consecutive reconnect attempts (0 means unlimited).
	MaxRetries int
	// JitterFactor controls random jitter in [0, 1] around the backoff delay.
	// Defaults to 0.2 when <= 0.
	JitterFactor float64
	// Protocols specifies optional WebSocket subprotocols.
	Protocols []string
}

func normalizeWSOptions(opts WebSocketOptions) WebSocketOptions {
	if opts.InitialBackoff <= 0 {
		opts.InitialBackoff = 250 * time.Millisecond
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = 30 * time.Second
	}
	if opts.MaxBackoff < opts.InitialBackoff {
		opts.MaxBackoff = opts.InitialBackoff
	}
	if opts.JitterFactor <= 0 {
		opts.JitterFactor = 0.2
	} else if opts.JitterFactor > 1 {
		opts.JitterFactor = 1
	}
	return opts
}

// BackoffDelay computes an exponential backoff duration for attempt (>= 1)
// with symmetric jitter using randUnit in [0, 1].
func BackoffDelay(attempt int, initial, maxDelay time.Duration, jitterFactor, randUnit float64) time.Duration {
	if attempt <= 0 || initial <= 0 {
		return 0
	}
	if maxDelay < initial {
		maxDelay = initial
	}
	delay := initial
	for i := 1; i < attempt; i++ {
		if delay > maxDelay/2 {
			delay = maxDelay
			break
		}
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}

	if math.IsNaN(jitterFactor) || jitterFactor <= 0 {
		return delay
	}
	if jitterFactor > 1 {
		jitterFactor = 1
	}
	if math.IsNaN(randUnit) {
		randUnit = 0.5
	} else if randUnit < 0 {
		randUnit = 0
	} else if randUnit > 1 {
		randUnit = 1
	}

	scale := 1.0 - jitterFactor + 2.0*jitterFactor*randUnit
	if scale == 1.0 {
		return delay
	}
	scaled := float64(delay) * scale
	if scaled <= 0 {
		return 0
	}
	// float64(math.MaxInt64) rounds up to 2^63, which overflows int64 on conversion;
	// clamp before converting to time.Duration so large delays never wrap negative.
	if scaled >= float64(math.MaxInt64) {
		return maxDelay
	}
	jittered := time.Duration(scaled)
	if jittered > maxDelay {
		return maxDelay
	}
	return jittered
}

// Event represents a single Server-Sent Event delivered by EventSourceClient.
type Event struct {
	Type string
	Data string
	ID   string
}

// EventSourceOptions configures an EventSourceClient.
type EventSourceOptions struct {
	WithCredentials bool
}

func validateURL(raw string) error {
	// Normalize per WHATWG URL §4.3 before scheme inspection: trim leading/trailing
	// C0 controls and ASCII space, strip embedded tab/LF/CR, and reject control/space
	// bytes in the scheme so browser-normalized dangerous schemes cannot bypass checks.
	start := 0
	end := len(raw)
	for start < end && (raw[start] <= 0x20 || raw[start] == 0x7f) {
		start++
	}
	for end > start && (raw[end-1] <= 0x20 || raw[end-1] == 0x7f) {
		end--
	}
	if start >= end {
		return ErrInvalidURL
	}

	var scheme [16]byte
	schemeLen := 0
	badSchemeChar := false
	for i := start; i < end; i++ {
		c := raw[i]
		if c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if c == ':' {
			if schemeLen == 0 || badSchemeChar {
				return ErrInvalidURL
			}
			if schemeLen <= len(scheme) {
				s := string(scheme[:schemeLen])
				if s == "javascript" || s == "vbscript" || s == "data" {
					return ErrInvalidURL
				}
			}
			return nil
		}
		if c == '/' || c == '?' || c == '#' {
			return nil
		}
		if c <= 0x20 || c == 0x7f {
			badSchemeChar = true
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if schemeLen < len(scheme) {
			scheme[schemeLen] = c
		}
		schemeLen++
	}
	return nil
}
