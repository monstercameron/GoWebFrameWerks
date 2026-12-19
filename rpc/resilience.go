package rpc

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrCircuitOpen is returned when a CircuitBreaker is open and rejecting requests.
var ErrCircuitOpen = errors.New("rpc: circuit breaker open")

// BreakerState represents the state of a CircuitBreaker.
type BreakerState uint8

const (
	// BreakerClosed allows requests normally while counting consecutive failures.
	BreakerClosed BreakerState = iota
	// BreakerOpen rejects requests until ResetTimeout elapses.
	BreakerOpen
	// BreakerHalfOpen admits bounded probe requests to test upstream recovery.
	BreakerHalfOpen
)

// String returns the human-readable state name.
func (s BreakerState) String() string {
	switch s {
	case BreakerClosed:
		return "closed"
	case BreakerOpen:
		return "open"
	case BreakerHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// BreakerConfig configures a CircuitBreaker.
type BreakerConfig struct {
	// FailureThreshold is the consecutive failure count that trips the breaker open (default 5).
	FailureThreshold int
	// ResetTimeout is how long an open breaker waits before probing in half-open state (default 30s).
	ResetTimeout time.Duration
	// HalfOpenMax is the maximum number of probe requests permitted in half-open state
	// and the consecutive successes needed to close the breaker (default 1).
	HalfOpenMax int
}

// CircuitBreaker protects clients and services against cascading failures by
// tripping open after repeated failures and probing recovery after ResetTimeout.
type CircuitBreaker struct {
	mu                sync.Mutex
	failureThreshold  int
	resetTimeout      time.Duration
	halfOpenMax       int
	now               func() time.Time
	state             BreakerState
	failures          int
	openedAt          time.Time
	halfOpenActive    int
	halfOpenSuccesses int
}

// NewCircuitBreaker creates a CircuitBreaker with the given configuration.
func NewCircuitBreaker(cfg BreakerConfig) *CircuitBreaker {
	threshold := cfg.FailureThreshold
	if threshold <= 0 {
		threshold = 5
	}
	resetTimeout := cfg.ResetTimeout
	if resetTimeout <= 0 {
		resetTimeout = 30 * time.Second
	}
	halfOpenMax := cfg.HalfOpenMax
	if halfOpenMax <= 0 {
		halfOpenMax = 1
	}
	return &CircuitBreaker{
		failureThreshold: threshold,
		resetTimeout:     resetTimeout,
		halfOpenMax:      halfOpenMax,
		now:              time.Now,
		state:            BreakerClosed,
	}
}

// Allow reports whether a request is permitted under the current breaker state.
func (cb *CircuitBreaker) Allow() bool {
	if cb == nil {
		return true
	}
	now := cb.now()

	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case BreakerClosed:
		return true
	case BreakerOpen:
		if now.Sub(cb.openedAt) >= cb.resetTimeout {
			cb.state = BreakerHalfOpen
			cb.halfOpenActive = 1
			cb.halfOpenSuccesses = 0
			return true
		}
		return false
	case BreakerHalfOpen:
		if cb.halfOpenActive+cb.halfOpenSuccesses < cb.halfOpenMax {
			cb.halfOpenActive++
			return true
		}
		return false
	default:
		return false
	}
}

// RecordSuccess records a successful request outcome.
func (cb *CircuitBreaker) RecordSuccess() {
	if cb == nil {
		return
	}
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case BreakerClosed:
		cb.failures = 0
	case BreakerHalfOpen:
		if cb.halfOpenActive > 0 {
			cb.halfOpenActive--
		}
		cb.halfOpenSuccesses++
		if cb.halfOpenSuccesses >= cb.halfOpenMax {
			cb.state = BreakerClosed
			cb.failures = 0
			cb.halfOpenActive = 0
			cb.halfOpenSuccesses = 0
		}
	}
}

// RecordFailure records a failed request outcome, tripping the breaker open when
// FailureThreshold is reached or immediately if a half-open probe fails.
func (cb *CircuitBreaker) RecordFailure() {
	if cb == nil {
		return
	}
	now := cb.now()

	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case BreakerClosed:
		cb.failures++
		if cb.failures >= cb.failureThreshold {
			cb.state = BreakerOpen
			cb.openedAt = now
		}
	case BreakerHalfOpen:
		cb.state = BreakerOpen
		cb.openedAt = now
		cb.halfOpenActive = 0
		cb.halfOpenSuccesses = 0
	case BreakerOpen:
		cb.openedAt = now
	}
}

// State returns the current effective BreakerState.
func (cb *CircuitBreaker) State() BreakerState {
	if cb == nil {
		return BreakerClosed
	}
	now := cb.now()

	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.state == BreakerOpen && now.Sub(cb.openedAt) >= cb.resetTimeout {
		return BreakerHalfOpen
	}
	return cb.state
}

// BudgetConfig configures a sliding-window RetryBudget.
type BudgetConfig struct {
	// Window is the sliding time window over which requests and retries are counted (default 10s).
	Window time.Duration
	// MinRetriesPerSec is the minimum baseline retry rate allowed regardless of request volume.
	// When both MinRetriesPerSec and RetryRatio are 0, defaults to 10.
	MinRetriesPerSec float64
	// RetryRatio is the maximum ratio of retries to normal requests in the window (default 0.2).
	RetryRatio float64
}

type budgetBucket struct {
	slot     int64
	requests int64
	retries  int64
}

// RetryBudget prevents retry storms during outages by bounding retries to a
// fraction of normal traffic plus a low-volume minimum floor over a sliding window.
type RetryBudget struct {
	mu               sync.Mutex
	window           time.Duration
	bucketDur        time.Duration
	numBuckets       int
	minRetriesPerSec float64
	retryRatio       float64
	now              func() time.Time
	buckets          []budgetBucket
}

// NewRetryBudget constructs a sliding-window RetryBudget.
func NewRetryBudget(cfg BudgetConfig) *RetryBudget {
	window := cfg.Window
	if window <= 0 {
		window = 10 * time.Second
	}
	minPerSec := cfg.MinRetriesPerSec
	ratio := cfg.RetryRatio
	if minPerSec == 0 && ratio == 0 {
		minPerSec = 10
		ratio = 0.2
	}
	if minPerSec < 0 {
		minPerSec = 0
	}
	if ratio <= 0 {
		ratio = 0.2
	}

	const targetBuckets = 10
	numBuckets := targetBuckets
	bucketDur := window / time.Duration(numBuckets)
	if bucketDur < time.Millisecond {
		bucketDur = time.Millisecond
		numBuckets = int(window / bucketDur)
		if numBuckets < 1 {
			numBuckets = 1
		}
	}

	buckets := make([]budgetBucket, numBuckets)
	for i := range buckets {
		buckets[i].slot = -1
	}

	return &RetryBudget{
		window:           window,
		bucketDur:        bucketDur,
		numBuckets:       numBuckets,
		minRetriesPerSec: minPerSec,
		retryRatio:       ratio,
		now:              time.Now,
		buckets:          buckets,
	}
}

func (b *RetryBudget) currentBucket(now time.Time) (*budgetBucket, int64) {
	slot := now.UnixNano() / int64(b.bucketDur)
	idx := int(slot % int64(b.numBuckets))
	if idx < 0 {
		idx += b.numBuckets
	}
	bucket := &b.buckets[idx]
	if bucket.slot != slot {
		bucket.slot = slot
		bucket.requests = 0
		bucket.retries = 0
	}
	return bucket, slot
}

// RecordRequest records an original (non-retry) request in the sliding window.
func (b *RetryBudget) RecordRequest() {
	if b == nil {
		return
	}
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	bucket, _ := b.currentBucket(now)
	bucket.requests++
}

// AllowRetry consumes one retry token from the budget if within limits, returning
// false when retrying would exceed the configured retry budget.
func (b *RetryBudget) AllowRetry() bool {
	if b == nil {
		return true
	}
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()

	bucket, curSlot := b.currentBucket(now)
	minValidSlot := curSlot - int64(b.numBuckets) + 1

	var totalReqs, totalRetries int64
	for i := range b.buckets {
		if b.buckets[i].slot >= minValidSlot && b.buckets[i].slot <= curSlot {
			totalReqs += b.buckets[i].requests
			totalRetries += b.buckets[i].retries
		}
	}

	minAllowed := b.minRetriesPerSec * b.window.Seconds()
	ratioAllowed := float64(totalReqs) * b.retryRatio
	limit := ratioAllowed
	if minAllowed > limit {
		limit = minAllowed
	}

	if float64(totalRetries) < limit {
		bucket.retries++
		return true
	}
	return false
}

// httpDateFormats enumerates RFC 9110 HTTP-date layouts without importing net/http.
var httpDateFormats = []string{
	"Mon, 02 Jan 2006 15:04:05 GMT", // http.TimeFormat (IMF-fixdate)
	time.RFC1123,
	time.RFC850,
	time.ANSIC,
}

const maxRetryAfterSeconds = math.MaxInt64 / int64(time.Second)

// ParseRetryAfter parses an HTTP Retry-After header value (either non-negative
// delta-seconds or an HTTP-date) relative to now.
func ParseRetryAfter(headerVal string, now time.Time) (time.Duration, bool) {
	s := strings.TrimSpace(headerVal)
	if s == "" {
		return 0, false
	}
	secs, err := strconv.ParseInt(s, 10, 64)
	if err == nil || errors.Is(err, strconv.ErrRange) {
		if secs < 0 {
			return 0, false
		}
		// Clamp values exceeding time.Duration range instead of overflowing
		// into negative durations (which would disable retry backoff).
		if errors.Is(err, strconv.ErrRange) || secs > maxRetryAfterSeconds {
			return time.Duration(math.MaxInt64), true
		}
		return time.Duration(secs) * time.Second, true
	}
	for _, layout := range httpDateFormats {
		if t, err := time.Parse(layout, s); err == nil {
			d := t.Sub(now)
			if d < 0 {
				d = 0
			}
			return d, true
		}
	}
	return 0, false
}
