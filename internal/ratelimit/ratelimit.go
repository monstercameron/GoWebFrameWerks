package ratelimit

import (
	"container/list"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultRatePerSec = 10.0
	defaultMaxKeys    = 10000
	ipv6GroupBits     = 64
)

// Config configures a bounded, per-key token-bucket Limiter.
type Config struct {
	// RatePerSec is the steady-state token refill rate per key (default 10).
	RatePerSec float64
	// Burst is the maximum token burst per key (default ceil(RatePerSec), min 1).
	Burst int
	// MaxKeys bounds the in-memory key table using O(1) LRU eviction (default 10000).
	MaxKeys int
	// RetryAfterSec overrides the computed Retry-After duration in seconds when > 0.
	RetryAfterSec int
}

type bucket struct {
	key    string
	tokens float64
	last   time.Time
}

// Limiter implements a thread-safe, bounded per-key token-bucket rate limiter
// with O(1) LRU eviction to prevent memory exhaustion under key-space DoS.
type Limiter struct {
	mu            sync.Mutex
	rate          float64
	burst         float64
	maxKeys       int
	retryAfterSec int
	buckets       map[string]*list.Element
	lru           *list.List
}

// New constructs a bounded token-bucket Limiter with normalized defaults.
func New(cfg Config) *Limiter {
	rate := cfg.RatePerSec
	// NaN fails every comparison, so it must be rejected explicitly: a NaN rate
	// would otherwise deny a key forever. Infinity cannot size a burst.
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 {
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
	return &Limiter{
		rate:          rate,
		burst:         float64(burst),
		maxKeys:       maxKeys,
		retryAfterSec: cfg.RetryAfterSec,
		buckets:       make(map[string]*list.Element),
		lru:           list.New(),
	}
}

// Allow reports whether a request for key is permitted at time.Now().
func (l *Limiter) Allow(key string) (allowed bool, retryAfter time.Duration) {
	return l.AllowAt(key, time.Now())
}

// AllowAt reports whether a request for key is permitted at timestamp now.
// When denied, retryAfter indicates how long the caller should wait before retrying.
func (l *Limiter) AllowAt(key string, now time.Time) (allowed bool, retryAfter time.Duration) {
	if l == nil {
		return true, 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	var b *bucket
	if elem, ok := l.buckets[key]; ok {
		l.lru.MoveToFront(elem)
		b = elem.Value.(*bucket)
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens += elapsed * l.rate
			if b.tokens > l.burst {
				b.tokens = l.burst
			}
			b.last = now
		}
	} else {
		for len(l.buckets) >= l.maxKeys && l.lru.Len() > 0 {
			back := l.lru.Back()
			stale := back.Value.(*bucket)
			delete(l.buckets, stale.key)
			l.lru.Remove(back)
		}
		b = &bucket{
			key:    key,
			tokens: l.burst,
			last:   now,
		}
		elem := l.lru.PushFront(b)
		l.buckets[key] = elem
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	if l.retryAfterSec > 0 {
		return false, time.Duration(l.retryAfterSec) * time.Second
	}
	needed := 1.0 - b.tokens
	wait := time.Duration(math.Ceil((needed / l.rate) * float64(time.Second)))
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return false, wait
}

// Len returns the current number of tracked keys in the bounded bucket table.
func (l *Limiter) Len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// RetryAfterHeader formats a positive integer Retry-After header value in seconds.
func (l *Limiter) RetryAfterHeader(d time.Duration) string {
	if l != nil && l.retryAfterSec > 0 {
		return strconv.Itoa(l.retryAfterSec)
	}
	sec := int(math.Ceil(d.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return strconv.Itoa(sec)
}

// ClientIPKey extracts the client IP from r.RemoteAddr without trusting
// spoofable proxy headers such as X-Forwarded-For or X-Real-IP.
// IPv4 addresses are keyed by exact host IP; IPv6 addresses are grouped by /64
// prefix so a single client cannot evade rate limits across a /64 allocation.
func ClientIPKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	return NormalizeIPKey(r.RemoteAddr)
}

// TrustedProxyKeyFunc returns a rate-limit key extractor that trusts
// X-Forwarded-For ONLY when r.RemoteAddr falls within one of trustedCIDRs
// (CIDR ranges such as "10.0.0.0/8", "2001:db8::/32" or bare proxy IPs such as
// "127.0.0.1", "::1").
//
// When r.RemoteAddr is a trusted proxy, X-Forwarded-For is walked right-to-left,
// skipping trusted proxy hops and selecting the rightmost untrusted client IP.
// When r.RemoteAddr is NOT a trusted proxy, X-Forwarded-For is ignored completely.
// All extracted IPs are normalized with IPv4 exact-host and IPv6 /64 grouping.
func TrustedProxyKeyFunc(trustedCIDRs ...string) func(*http.Request) string {
	prefixes := parseTrustedPrefixes(trustedCIDRs)
	return func(r *http.Request) string {
		if r == nil {
			return ""
		}
		peerAddr, ok := parseIPAddr(r.RemoteAddr)
		if !ok {
			return NormalizeIPKey(r.RemoteAddr)
		}
		if len(prefixes) == 0 || !matchesAnyPrefix(peerAddr, prefixes) {
			return normalizeAddr(peerAddr)
		}

		// Peer is a trusted proxy: walk X-Forwarded-For right-to-left, skipping
		// trusted proxies and taking the rightmost untrusted hop.
		var hops []string
		for _, hdr := range r.Header.Values("X-Forwarded-For") {
			for _, part := range strings.Split(hdr, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					hops = append(hops, trimmed)
				}
			}
		}
		if len(hops) == 0 {
			return normalizeAddr(peerAddr)
		}

		var leftmostValid netip.Addr
		hasValid := false
		for i := len(hops) - 1; i >= 0; i-- {
			hopAddr, valid := parseIPAddr(hops[i])
			if !valid {
				// Stop walking on malformed hop so spoofed entries further left cannot be trusted.
				if hasValid {
					return normalizeAddr(leftmostValid)
				}
				return normalizeAddr(peerAddr)
			}
			leftmostValid = hopAddr
			hasValid = true
			if !matchesAnyPrefix(hopAddr, prefixes) {
				return normalizeAddr(hopAddr)
			}
		}
		if hasValid {
			return normalizeAddr(leftmostValid)
		}
		return normalizeAddr(peerAddr)
	}
}

// NormalizeIPKey normalizes an IP or host:port string into a canonical rate-limit
// key: IPv4 addresses (including IPv4-mapped IPv6 addresses) map to their exact
// IPv4 string, and IPv6 addresses map to their /64 CIDR prefix.
func NormalizeIPKey(raw string) string {
	host := extractHost(raw)
	if host == "" {
		return ""
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return normalizeAddr(addr)
	}
	return host
}

func extractHost(raw string) string {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		return host
	}
	if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") && len(addr) > 2 {
		return addr[1 : len(addr)-1]
	}
	return addr
}

func parseIPAddr(raw string) (netip.Addr, bool) {
	host := extractHost(raw)
	if host == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap().WithZone(""), true
}

func normalizeAddr(addr netip.Addr) string {
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	if addr.Is6() {
		return netip.PrefixFrom(addr, ipv6GroupBits).Masked().String()
	}
	return addr.String()
}

func parseTrustedPrefixes(cidrs []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, raw := range cidrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			a := p.Addr()
			if a.Is4In6() {
				bits := p.Bits() - 96
				if bits < 0 {
					bits = 0
				}
				p = netip.PrefixFrom(a.Unmap(), bits)
			} else {
				p = netip.PrefixFrom(a.WithZone(""), p.Bits())
			}
			out = append(out, p.Masked())
			continue
		}
		if a, err := netip.ParseAddr(s); err == nil {
			a = a.Unmap().WithZone("")
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out
}

func matchesAnyPrefix(addr netip.Addr, prefixes []netip.Prefix) bool {
	addr = addr.Unmap().WithZone("")
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
