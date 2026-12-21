//go:build !js || !wasm

package app

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/ratelimit"
)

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

// ResolvedPeerKeyFunc returns a rate-limit key extractor that uses the client
// address stored by ResolvePeer. Requests without a resolved Peer use the
// existing socket-address key, so enabling this function does not trust
// forwarding headers unless ResolvePeer has already validated them.
func ResolvedPeerKeyFunc() func(*http.Request) string {
	return func(r *http.Request) string {
		if peer, ok := PeerFrom(r.Context()); ok && peer.Client.IsValid() {
			a := peer.Client.Unmap()
			if a.Is6() {
				return netip.PrefixFrom(a, 64).Masked().String()
			}
			return a.String()
		}
		return defaultRateLimitKey(r)
	}
}

// HTTPRateLimitConfig configures an in-memory per-IP / keyed token-bucket rate limiter.
type HTTPRateLimitConfig struct {
	// RatePerSec is the steady-state token refill rate per key. Defaults to 10 when <= 0.
	RatePerSec float64
	// Burst is the maximum burst capacity per key. Defaults to ceil(RatePerSec) when <= 0.
	Burst int
	// MaxKeys bounds the number of tracked keys via LRU eviction. Defaults to 10000 when <= 0.
	MaxKeys int
	// KeyFunc extracts the rate-limit key from a request. Defaults to ClientIPKey
	// (exact IPv4 host / IPv6 /64 prefix from r.RemoteAddr; ignores X-Forwarded-For
	// unless configured via TrustedProxyKeyFunc).
	KeyFunc func(*http.Request) string
}

// HTTPRateLimiter enforces per-key token-bucket HTTP rate limits with bounded memory.
type HTTPRateLimiter struct {
	core    *ratelimit.Limiter
	keyFunc func(*http.Request) string
	now     func() time.Time
}

// NewHTTPRateLimiter creates an HTTPRateLimiter with normalized defaults.
func NewHTTPRateLimiter(cfg HTTPRateLimitConfig) *HTTPRateLimiter {
	keyFunc := cfg.KeyFunc
	if keyFunc == nil {
		keyFunc = defaultRateLimitKey
	}
	return &HTTPRateLimiter{
		core: ratelimit.New(ratelimit.Config{
			RatePerSec: cfg.RatePerSec,
			Burst:      cfg.Burst,
			MaxKeys:    cfg.MaxKeys,
		}),
		keyFunc: keyFunc,
		now:     time.Now,
	}
}

// Keys returns the number of currently tracked rate-limit keys.
func (l *HTTPRateLimiter) Keys() int {
	if l == nil || l.core == nil {
		return 0
	}
	return l.core.Len()
}

// Allow consumes one token for key if available, or returns false and the
// estimated wait duration until a token becomes available.
func (l *HTTPRateLimiter) Allow(key string) (bool, time.Duration) {
	if l == nil || l.core == nil {
		return true, 0
	}
	nowFn := l.now
	if nowFn == nil {
		nowFn = time.Now
	}
	return l.core.AllowAt(key, nowFn())
}

// Wrap returns an http.Handler protected by the HTTPRateLimiter.
func (l *HTTPRateLimiter) Wrap(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := l.keyFunc(r)
		if key == "" {
			key = "unknown"
		}
		allowed, retryAfter := l.Allow(key)
		if !allowed {
			w.Header().Set("Retry-After", l.core.RetryAfterHeader(retryAfter))
			http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func defaultRateLimitKey(r *http.Request) string {
	if key := ratelimit.ClientIPKey(r); key != "" {
		return key
	}
	return "unknown"
}
