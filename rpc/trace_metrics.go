package rpc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

const (
	// TraceparentHeader is the W3C Trace Context traceparent HTTP header name.
	TraceparentHeader = "traceparent"
	// TracestateHeader is the W3C Trace Context tracestate HTTP header name.
	TracestateHeader = "tracestate"
	// DeadlineHeader carries the client's remaining RPC deadline budget in milliseconds.
	DeadlineHeader = "X-FW-Deadline-Ms"
)

// TraceContext holds a W3C Trace Context identifier pair and sampling flag.
type TraceContext struct {
	TraceID    string
	SpanID     string
	TraceState string
	Sampled    bool
}

func randomHexNonZero(numBytes int) string {
	buf := make([]byte, numBytes)
	for {
		_, _ = rand.Read(buf)
		allZero := true
		for _, b := range buf {
			if b != 0 {
				allZero = false
				break
			}
		}
		if !allZero {
			return hex.EncodeToString(buf)
		}
	}
}

func isValidLowerHexNonZero(s string, expectedLen int) bool {
	if len(s) != expectedLen {
		return false
	}
	allZero := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return false
		}
		if c != '0' {
			allZero = false
		}
	}
	return !allZero
}

func isValidLowerHex(s string, expectedLen int) bool {
	if len(s) != expectedLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Valid reports whether tc contains a well-formed, non-zero W3C TraceID and SpanID.
func (tc TraceContext) Valid() bool {
	return isValidLowerHexNonZero(tc.TraceID, 32) && isValidLowerHexNonZero(tc.SpanID, 16)
}

// NewTraceContext generates a fresh W3C TraceContext with cryptographically
// random 128-bit TraceID and 64-bit SpanID (sampled by default).
func NewTraceContext() TraceContext {
	return TraceContext{
		TraceID: randomHexNonZero(16),
		SpanID:  randomHexNonZero(8),
		Sampled: true,
	}
}

// ChildSpan derives a child TraceContext that preserves TraceID, TraceState, and
// Sampled while allocating a new cryptographically random SpanID. If tc does
// not have a valid TraceID, a new TraceContext is created.
func (tc TraceContext) ChildSpan() TraceContext {
	if !isValidLowerHexNonZero(tc.TraceID, 32) {
		return NewTraceContext()
	}
	return TraceContext{
		TraceID:    tc.TraceID,
		SpanID:     randomHexNonZero(8),
		TraceState: tc.TraceState,
		Sampled:    tc.Sampled,
	}
}

// ParseTraceparent parses a W3C traceparent header (`00-<32hex>-<16hex>-<2hex>`).
func ParseTraceparent(h string) (TraceContext, bool) {
	s := strings.TrimSpace(h)
	parts := strings.Split(s, "-")
	if len(parts) < 4 {
		return TraceContext{}, false
	}
	version, traceID, spanID, flags := parts[0], parts[1], parts[2], parts[3]
	if !isValidLowerHex(version, 2) || version == "ff" {
		return TraceContext{}, false
	}
	if version == "00" && len(parts) != 4 {
		return TraceContext{}, false
	}
	if !isValidLowerHexNonZero(traceID, 32) || !isValidLowerHexNonZero(spanID, 16) {
		return TraceContext{}, false
	}
	if !isValidLowerHex(flags, 2) {
		return TraceContext{}, false
	}
	flagBytes, err := hex.DecodeString(flags)
	if err != nil || len(flagBytes) != 1 {
		return TraceContext{}, false
	}
	return TraceContext{
		TraceID: traceID,
		SpanID:  spanID,
		Sampled: (flagBytes[0] & 0x01) != 0,
	}, true
}

// FormatTraceparent formats tc as a W3C traceparent version-00 header value.
// Returns "" if tc is invalid.
func FormatTraceparent(tc TraceContext) string {
	if !tc.Valid() {
		return ""
	}
	flags := "00"
	if tc.Sampled {
		flags = "01"
	}
	return "00-" + tc.TraceID + "-" + tc.SpanID + "-" + flags
}

type traceContextKey struct{}

// WithTraceContext attaches tc to ctx.
func WithTraceContext(ctx context.Context, tc TraceContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, traceContextKey{}, tc)
}

// TraceFromContext retrieves the TraceContext stored on ctx, if any.
func TraceFromContext(ctx context.Context) (TraceContext, bool) {
	if ctx == nil {
		return TraceContext{}, false
	}
	tc, ok := ctx.Value(traceContextKey{}).(TraceContext)
	return tc, ok && tc.Valid()
}

// DeadlineRemaining returns the remaining duration until ctx's deadline, or
// (0, false) if ctx has no deadline. Expired deadlines clamp to 0.
func DeadlineRemaining(ctx context.Context) (time.Duration, bool) {
	if ctx == nil {
		return 0, false
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return 0, false
	}
	rem := time.Until(dl)
	if rem < 0 {
		rem = 0
	}
	return rem, true
}
