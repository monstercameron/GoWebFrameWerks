//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxInFlight  = 64
	defaultQueueTimeout = 5 * time.Second
)

// ConcurrencyConfig configures a ConcurrencyLimiter for in-flight bounding and
// 503 load shedding.
type ConcurrencyConfig struct {
	// MaxInFlight is the maximum number of concurrently executing requests (default 64).
	MaxInFlight int
	// MaxQueue is the maximum number of callers allowed to wait for a slot (0 = shed immediately).
	MaxQueue int
	// QueueTimeout bounds how long a queued caller waits before receiving 503 (default 5s when MaxQueue > 0).
	QueueTimeout time.Duration
	// RetryAfterSec sets the Retry-After header seconds on 503 responses (default 1).
	RetryAfterSec int
}

// ConcurrencyLimiter bounds concurrent in-flight execution and sheds excess load
// with HTTP 503 Service Unavailable once the optional bounded queue saturates or times out.
type ConcurrencyLimiter struct {
	sem           chan struct{}
	queueSem      chan struct{}
	maxQueue      int
	queueTimeout  time.Duration
	retryAfterSec int
	inFlight      atomic.Int64
}

// NewConcurrencyLimiter creates a ConcurrencyLimiter from cfg.
func NewConcurrencyLimiter(cfg ConcurrencyConfig) *ConcurrencyLimiter {
	maxInFlight := cfg.MaxInFlight
	if maxInFlight <= 0 {
		maxInFlight = defaultMaxInFlight
	}
	maxQueue := cfg.MaxQueue
	if maxQueue < 0 {
		maxQueue = 0
	}
	queueTimeout := cfg.QueueTimeout
	if maxQueue > 0 && queueTimeout <= 0 {
		queueTimeout = defaultQueueTimeout
	}
	retryAfter := cfg.RetryAfterSec
	if retryAfter <= 0 {
		retryAfter = 1
	}
	var qSem chan struct{}
	if maxQueue > 0 {
		qSem = make(chan struct{}, maxQueue)
	}
	return &ConcurrencyLimiter{
		sem:           make(chan struct{}, maxInFlight),
		queueSem:      qSem,
		maxQueue:      maxQueue,
		queueTimeout:  queueTimeout,
		retryAfterSec: retryAfter,
	}
}

func (l *ConcurrencyLimiter) overloadError() *StatusError {
	return &StatusError{
		Status:  http.StatusServiceUnavailable,
		Code:    "service_unavailable",
		Message: "server overloaded",
	}
}

func (l *ConcurrencyLimiter) makeRelease() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			l.inFlight.Add(-1)
			<-l.sem
		})
	}
}

// Acquire claims an execution slot, waiting up to QueueTimeout when a queue slot
// is available, or returning a *StatusError with Status 503 when overloaded.
func (l *ConcurrencyLimiter) Acquire(ctx context.Context) (release func(), err error) {
	if l == nil {
		return func() {}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Fast path: claim an execution slot without queuing.
	select {
	case l.sem <- struct{}{}:
		l.inFlight.Add(1)
		return l.makeRelease(), nil
	default:
	}

	if l.maxQueue == 0 {
		return nil, l.overloadError()
	}

	// Bounded wait queue: shed immediately if queue is full.
	select {
	case l.queueSem <- struct{}{}:
		defer func() { <-l.queueSem }()
	default:
		return nil, l.overloadError()
	}

	timer := time.NewTimer(l.queueTimeout)
	defer timer.Stop()

	select {
	case l.sem <- struct{}{}:
		l.inFlight.Add(1)
		return l.makeRelease(), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, l.overloadError()
	}
}

// InFlight returns the number of currently acquired execution slots.
func (l *ConcurrencyLimiter) InFlight() int {
	if l == nil {
		return 0
	}
	return int(l.inFlight.Load())
}

// Wrap wraps an http.Handler with concurrency limiting and 503 load shedding,
// emitting a Retry-After header when overloaded.
func (l *ConcurrencyLimiter) Wrap(next http.Handler) http.Handler {
	if l == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		release, err := l.Acquire(r.Context())
		if err != nil {
			var se *StatusError
			if errors.As(err, &se) && se != nil {
				w.Header().Set("Retry-After", strconv.Itoa(l.retryAfterSec))
				writeJSONError(w, se.Status, se)
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				w.Header().Set("Retry-After", strconv.Itoa(l.retryAfterSec))
				writeJSONError(w, http.StatusServiceUnavailable, l.overloadError())
				return
			}
			writeJSONError(w, http.StatusRequestTimeout, &StatusError{
				Status:  http.StatusRequestTimeout,
				Code:    "request_canceled",
				Message: "request canceled",
			})
			return
		}
		defer release()
		next.ServeHTTP(w, r)
	})
}

// Middleware adapts the ConcurrencyLimiter to rpc.Middleware for use with
// rpc.WithMiddleware, returning a *StatusError with Status 503 when overloaded.
func (l *ConcurrencyLimiter) Middleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if l == nil {
				return next(ctx, call, in)
			}
			release, err := l.Acquire(ctx)
			if err != nil {
				var se *StatusError
				if errors.As(err, &se) && se != nil {
					_ = ResponseHeader(ctx, "Retry-After", strconv.Itoa(l.retryAfterSec))
				}
				return nil, err
			}
			defer release()
			return next(ctx, call, in)
		}
	}
}
