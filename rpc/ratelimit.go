//go:build !js || !wasm

package rpc

import (
	"container/list"
	"context"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultRatePerSec = 10.0
	defaultMaxKeys    = 10000
)

// RateLimitConfig configures a token-bucket RateLimiter.
type RateLimitConfig struct {
	// RatePerSec is the steady-state token refill rate per key (default 10).
	RatePerSec float64
	// Burst is the maximum token burst per key (default ceil(RatePerSec), min 1).
	Burst int
	// MaxKeys bounds the in-memory key table using LRU eviction (default 10000).
	MaxKeys int
	// KeyFunc extracts the rate-limit key from an HTTP request (default ClientIPKey).
	KeyFunc func(*http.Request) string
	// RetryAfterSec overrides the Retry-After duration in seconds when > 0.
	// When 0, Retry-After is computed dynamically from the token deficit.
	RetryAfterSec int
}

// ClientIPKey extracts the client IP host from r.RemoteAddr without trusting
// spoofable proxy headers such as X-Forwarded-For or X-Real-IP.
func ClientIPKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	return extractRemoteHost(r.RemoteAddr)
}

func extractRemoteHost(remoteAddr string) string {
	addr := strings.TrimSpace(remoteAddr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

type tokenBucket struct {
	key    string
	tokens float64
	last   time.Time
}

// RateLimiter implements a thread-safe, bounded per-key token-bucket rate limiter
// with O(1) LRU eviction to prevent memory exhaustion under key-space DoS.
type RateLimiter struct {
	mu            sync.Mutex
	rate          float64
	burst         float64
	maxKeys       int
	keyFunc       func(*http.Request) string
	retryAfterSec int
	now           func() time.Time
	buckets       map[string]*list.Element
	lru           *list.List
}

// NewRateLimiter constructs a bounded token-bucket RateLimiter.
func NewRateLimiter(cfg RateLimitConfig) *RateLimiter {
	rate := cfg.RatePerSec
	if rate <= 0 {
		rate = defaultRatePerSec
	}
	burst := cfg.Burst
	if burst <= 0 {
		burst = int(math.Ceil(rate))
		if burst < 1 {
			burst = 1
		}
	}
	maxKeys := cfg.MaxKeys
	if maxKeys <= 0 {
		maxKeys = defaultMaxKeys
	}
	keyFunc := cfg.KeyFunc
	if keyFunc == nil {
		keyFunc = ClientIPKey
	}
	return &RateLimiter{
		rate:          rate,
		burst:         float64(burst),
		maxKeys:       maxKeys,
		keyFunc:       keyFunc,
		retryAfterSec: cfg.RetryAfterSec,
		now:           time.Now,
		buckets:       make(map[string]*list.Element),
		lru:           list.New(),
	}
}

// Allow reports whether a request for key is permitted right now. When denied,
// retryAfter indicates how long the caller should wait before retrying.
func (rl *RateLimiter) Allow(key string) (allowed bool, retryAfter time.Duration) {
	if rl == nil {
		return true, 0
	}
	now := rl.now()

	rl.mu.Lock()
	defer rl.mu.Unlock()

	var b *tokenBucket
	if elem, ok := rl.buckets[key]; ok {
		rl.lru.MoveToFront(elem)
		b = elem.Value.(*tokenBucket)
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens += elapsed * rl.rate
			if b.tokens > rl.burst {
				b.tokens = rl.burst
			}
			b.last = now
		}
	} else {
		for len(rl.buckets) >= rl.maxKeys && rl.lru.Len() > 0 {
			back := rl.lru.Back()
			stale := back.Value.(*tokenBucket)
			delete(rl.buckets, stale.key)
			rl.lru.Remove(back)
		}
		b = &tokenBucket{
			key:    key,
			tokens: rl.burst,
			last:   now,
		}
		elem := rl.lru.PushFront(b)
		rl.buckets[key] = elem
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	if rl.retryAfterSec > 0 {
		return false, time.Duration(rl.retryAfterSec) * time.Second
	}
	needed := 1.0 - b.tokens
	wait := time.Duration(math.Ceil((needed / rl.rate) * float64(time.Second)))
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return false, wait
}

// Len returns the current number of tracked keys in the bounded bucket table.
func (rl *RateLimiter) Len() int {
	if rl == nil {
		return 0
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.buckets)
}

func retryAfterHeaderSeconds(d time.Duration, configured int) string {
	if configured > 0 {
		return strconv.Itoa(configured)
	}
	sec := int(math.Ceil(d.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return strconv.Itoa(sec)
}

// Wrap wraps an http.Handler with token-bucket rate limiting, emitting HTTP 429
// Too Many Requests with a Retry-After header and JSON StatusError body.
func (rl *RateLimiter) Wrap(next http.Handler) http.Handler {
	if rl == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := rl.keyFunc(r)
		allowed, retryAfter := rl.Allow(key)
		if !allowed {
			w.Header().Set("Retry-After", retryAfterHeaderSeconds(retryAfter, rl.retryAfterSec))
			writeJSONError(w, http.StatusTooManyRequests, &StatusError{
				Status:  http.StatusTooManyRequests,
				Code:    "rate_limited",
				Message: "too many requests",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Middleware adapts the RateLimiter to rpc.Middleware for use with rpc.WithMiddleware,
// returning a *StatusError with Status 429 when a caller exceeds its limit.
func (rl *RateLimiter) Middleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if rl == nil {
				return next(ctx, call, in)
			}
			var key string
			if call != nil {
				hdrs := call.Headers
				if hdrs == nil {
					hdrs = make(http.Header)
				}
				synReq := &http.Request{
					Method:     http.MethodPost,
					URL:        &url.URL{Path: "/_fw/rpc/" + call.Name},
					Header:     hdrs,
					RemoteAddr: call.RemoteAddr,
				}
				key = rl.keyFunc(synReq)
			}
			allowed, retryAfter := rl.Allow(key)
			if !allowed {
				_ = ResponseHeader(ctx, "Retry-After", retryAfterHeaderSeconds(retryAfter, rl.retryAfterSec))
				return nil, &StatusError{
					Status:  http.StatusTooManyRequests,
					Code:    "rate_limited",
					Message: "too many requests",
				}
			}
			return next(ctx, call, in)
		}
	}
}
