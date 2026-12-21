//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/ratelimit"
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
	// UseResolvedClient keys Middleware by Call.ClientAddr, the client address
	// validated by app.ResolvePeer, when the handler was built with
	// WithResolvedPeer. A call without one keeps keying on Call.RemoteAddr. It
	// does not affect Wrap. Off by default.
	UseResolvedClient bool
	// RetryAfterSec overrides the Retry-After duration in seconds when > 0.
	// When 0, Retry-After is computed dynamically from the token deficit.
	RetryAfterSec int
}

// ClientIPKey extracts the client IP from r.RemoteAddr without trusting
// spoofable proxy headers such as X-Forwarded-For or X-Real-IP.
// IPv4 addresses are keyed by exact host IP; IPv6 addresses are grouped by /64
// prefix so a single client cannot bypass rate limits across a /64 block.
func ClientIPKey(r *http.Request) string {
	return ratelimit.ClientIPKey(r)
}

// TrustedProxyKeyFunc returns a rate-limit key extractor that trusts
// X-Forwarded-For ONLY when r.RemoteAddr falls inside one of trustedCIDRs.
// When r.RemoteAddr is a trusted proxy, X-Forwarded-For is walked right-to-left
// skipping trusted proxies and selecting the rightmost untrusted client IP,
// normalized by exact IPv4 host or IPv6 /64 prefix. When r.RemoteAddr is not
// trusted, X-Forwarded-For is ignored completely.
func TrustedProxyKeyFunc(trustedCIDRs ...string) func(*http.Request) string {
	return ratelimit.TrustedProxyKeyFunc(trustedCIDRs...)
}

// RateLimiter implements a thread-safe, bounded per-key token-bucket rate limiter
// with O(1) LRU eviction to prevent memory exhaustion under key-space DoS.
type RateLimiter struct {
	core        *ratelimit.Limiter
	keyFunc     func(*http.Request) string
	now         func() time.Time
	useResolved bool
}

// NewRateLimiter constructs a bounded token-bucket RateLimiter.
func NewRateLimiter(cfg RateLimitConfig) *RateLimiter {
	keyFunc := cfg.KeyFunc
	if keyFunc == nil {
		keyFunc = ClientIPKey
	}
	return &RateLimiter{
		core: ratelimit.New(ratelimit.Config{
			RatePerSec:    cfg.RatePerSec,
			Burst:         cfg.Burst,
			MaxKeys:       cfg.MaxKeys,
			RetryAfterSec: cfg.RetryAfterSec,
		}),
		keyFunc:     keyFunc,
		now:         time.Now,
		useResolved: cfg.UseResolvedClient,
	}
}

// Allow reports whether a request for key is permitted right now. When denied,
// retryAfter indicates how long the caller should wait before retrying.
func (rl *RateLimiter) Allow(key string) (allowed bool, retryAfter time.Duration) {
	if rl == nil || rl.core == nil {
		return true, 0
	}
	nowFn := rl.now
	if nowFn == nil {
		nowFn = time.Now
	}
	return rl.core.AllowAt(key, nowFn())
}

// Len returns the current number of tracked keys in the bounded bucket table.
func (rl *RateLimiter) Len() int {
	if rl == nil || rl.core == nil {
		return 0
	}
	return rl.core.Len()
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
			w.Header().Set("Retry-After", rl.core.RetryAfterHeader(retryAfter))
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
					RemoteAddr: rateLimitAddr(rl.useResolved, call),
				}
				key = rl.keyFunc(synReq)
			}
			allowed, retryAfter := rl.Allow(key)
			if !allowed {
				_ = ResponseHeader(ctx, "Retry-After", rl.core.RetryAfterHeader(retryAfter))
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
