//go:build !js || !wasm

package app

import (
	"bytes"
	"container/list"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MicroCacheConfig configures the anonymous HTTP page micro-cache.
type MicroCacheConfig struct {
	// TTL is the duration cached entries remain fresh. Defaults to 5s when <= 0.
	TTL time.Duration
	// MaxEntries bounds the number of cached entries. Defaults to 256 when <= 0.
	MaxEntries int
	// MaxBodyBytes bounds the maximum cacheable response body size.
	// Defaults to 512 KiB when <= 0.
	MaxBodyBytes int
	// VaryHeaders lists request header names included in the cache key.
	VaryHeaders []string
}

type microCacheEntry struct {
	key               string
	path              string
	requestURI        string
	header            http.Header
	body              []byte
	noncePlaceholders []string
	expiresAt         time.Time
	elem              *list.Element
}

// MicroCache caches anonymous, cacheable 200 OK GET/HEAD responses for a short TTL.
// Authenticated requests (with Cookie or Authorization) and private or cookie-setting
// responses are never cached or served from cache.
type MicroCache struct {
	ttl          time.Duration
	maxEntries   int
	maxBodyBytes int
	varyHeaders  []string
	now          func() time.Time

	mu      sync.Mutex
	entries map[string]*microCacheEntry
	order   *list.List
}

// NewMicroCache creates a MicroCache with normalized configuration defaults.
func NewMicroCache(cfg MicroCacheConfig) *MicroCache {
	if cfg.TTL <= 0 {
		cfg.TTL = defaultMicroCacheTTL
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultMicroCacheMaxEntries
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultMicroCacheMaxBodyBytes
	}

	var vary []string
	if len(cfg.VaryHeaders) > 0 {
		seen := make(map[string]struct{}, len(cfg.VaryHeaders))
		for _, h := range cfg.VaryHeaders {
			trimmed := strings.TrimSpace(h)
			if trimmed == "" {
				continue
			}
			canon := http.CanonicalHeaderKey(trimmed)
			if _, ok := seen[canon]; ok {
				continue
			}
			seen[canon] = struct{}{}
			vary = append(vary, canon)
		}
	}

	return &MicroCache{
		ttl:          cfg.TTL,
		maxEntries:   cfg.MaxEntries,
		maxBodyBytes: cfg.MaxBodyBytes,
		varyHeaders:  vary,
		now:          time.Now,
		entries:      make(map[string]*microCacheEntry),
		order:        list.New(),
	}
}

// Invalidate removes all cached entries matching path (either URL path or path+query).
func (c *MicroCache) Invalidate(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, entry := range c.entries {
		if entry.path == path || entry.requestURI == path {
			c.order.Remove(entry.elem)
			delete(c.entries, k)
		}
	}
}

// Clear removes all cached entries.
func (c *MicroCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*microCacheEntry)
	c.order.Init()
}

// Wrap returns an http.Handler wrapped with anonymous page micro-caching.
func (c *MicroCache) Wrap(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMicroCacheableRequest(r) {
			next.ServeHTTP(w, r)
			return
		}

		key := c.cacheKey(r)
		if entry, ok := c.get(key); ok {
			hdr, body := materializeCachedCSPNonces(entry.header, entry.body, r.Method != http.MethodHead, entry.noncePlaceholders)
			dst := w.Header()
			for k, vals := range hdr {
				cp := make([]string, len(vals))
				copy(cp, vals)
				dst[k] = cp
			}
			dst.Set(headerFWCache, "HIT")
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead && len(body) > 0 {
				_, _ = w.Write(body)
			}
			return
		}

		rec := &microCacheCaptureWriter{
			w:            w,
			status:       http.StatusOK,
			maxBodyBytes: c.maxBodyBytes,
		}
		w.Header().Set(headerFWCache, "MISS")
		next.ServeHTTP(rec, r)

		if rec.status != http.StatusOK || rec.overflow {
			return
		}
		if hasUncacheableResponseHeaders(w.Header()) || hasUncoveredVaryHeaders(w.Header(), c.varyHeaders) {
			return
		}

		clonedHeaders := w.Header().Clone()
		clonedHeaders.Del(headerFWCache)
		body := rec.bytes()
		if clonedHeaders.Get("Content-Type") == "" && len(body) > 0 {
			clonedHeaders.Set("Content-Type", http.DetectContentType(body))
		}
		placeholders, preparedBody, ok := prepareCacheableCSPNonces(clonedHeaders, body)
		if !ok {
			return
		}
		c.set(key, r.URL.Path, r.URL.RequestURI(), clonedHeaders, preparedBody, placeholders)
	})
}

func isMicroCacheableRequest(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if len(r.Header.Values("Cookie")) > 0 || len(r.Header.Values("Authorization")) > 0 {
		return false
	}
	return true
}

func hasUncacheableResponseHeaders(h http.Header) bool {
	if len(h.Values("Set-Cookie")) > 0 {
		return true
	}
	for _, cc := range h.Values("Cache-Control") {
		for _, directive := range strings.Split(cc, ",") {
			d := strings.ToLower(strings.TrimSpace(directive))
			if d == "no-store" || d == "private" {
				return true
			}
			if k, _, ok := strings.Cut(d, "="); ok && strings.TrimSpace(k) == "private" {
				return true
			}
		}
	}
	_, hasStar := parseVaryHeaders(h)
	return hasStar
}

// parseVaryHeaders returns the deduplicated canonicalized header names listed
// in all Vary response headers and reports whether Vary contains "*".
func parseVaryHeaders(h http.Header) (fields []string, hasStar bool) {
	var seen map[string]struct{}
	for _, vary := range h.Values("Vary") {
		for _, tok := range strings.Split(vary, ",") {
			t := strings.TrimSpace(tok)
			if t == "" {
				continue
			}
			if t == "*" {
				hasStar = true
				continue
			}
			canon := http.CanonicalHeaderKey(t)
			if seen == nil {
				seen = make(map[string]struct{}, 4)
			}
			if _, dup := seen[canon]; dup {
				continue
			}
			seen[canon] = struct{}{}
			fields = append(fields, canon)
		}
	}
	return fields, hasStar
}

// hasUncoveredVaryHeaders reports whether h's Vary header depends on any
// request header not included in MicroCacheConfig.VaryHeaders. Per RFC 9111
// §4.1, caching such a response under an unkeyed entry would serve one variant
// to clients with different header values (cache poisoning).
func hasUncoveredVaryHeaders(h http.Header, covered []string) bool {
	fields, hasStar := parseVaryHeaders(h)
	if hasStar {
		return true
	}
	for _, field := range fields {
		found := false
		for _, allowed := range covered {
			if allowed == field {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func hasNonEmptyHeaderValue(h http.Header, name string) bool {
	for _, v := range h.Values(name) {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func writeFramedCacheKeyPart(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
	b.WriteByte('|')
}

func (c *MicroCache) cacheKey(r *http.Request) string {
	// Length-frame every key component and distinguish absent vs empty Vary
	// headers so crafted header values cannot collide across key boundaries.
	var b strings.Builder
	writeFramedCacheKeyPart(&b, r.Method)
	writeFramedCacheKeyPart(&b, strings.ToLower(r.Host))
	writeFramedCacheKeyPart(&b, r.URL.RequestURI())
	for _, h := range c.varyHeaders {
		writeFramedCacheKeyPart(&b, h)
		vals, present := r.Header[h]
		if !present {
			b.WriteString("-|")
			continue
		}
		b.WriteString(strconv.Itoa(len(vals)))
		b.WriteByte('=')
		for _, v := range vals {
			writeFramedCacheKeyPart(&b, v)
		}
	}
	return b.String()
}

func (c *MicroCache) get(key string) (*microCacheEntry, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		c.order.Remove(entry.elem)
		delete(c.entries, key)
		return nil, false
	}
	return entry, true
}

func (c *MicroCache) set(key, path, requestURI string, header http.Header, body []byte, noncePlaceholders []string) {
	now := c.now()
	expiresAt := now.Add(c.ttl)

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.entries[key]; ok {
		existing.path = path
		existing.requestURI = requestURI
		existing.header = header
		existing.body = body
		existing.noncePlaceholders = noncePlaceholders
		existing.expiresAt = expiresAt
		c.order.MoveToFront(existing.elem)
		return
	}

	if len(c.entries) >= c.maxEntries {
		c.evictExpiredLocked(now)
	}
	for len(c.entries) >= c.maxEntries {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*microCacheEntry)
		c.order.Remove(oldest)
		delete(c.entries, entry.key)
	}

	entry := &microCacheEntry{
		key:               key,
		path:              path,
		requestURI:        requestURI,
		header:            header,
		body:              body,
		noncePlaceholders: noncePlaceholders,
		expiresAt:         expiresAt,
	}
	entry.elem = c.order.PushFront(entry)
	c.entries[key] = entry
}

func (c *MicroCache) evictExpiredLocked(now time.Time) {
	for elem := c.order.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*microCacheEntry)
		if !now.Before(entry.expiresAt) {
			c.order.Remove(elem)
			delete(c.entries, entry.key)
		}
		elem = prev
	}
}

type microCacheCaptureWriter struct {
	w            http.ResponseWriter
	status       int
	wroteHeader  bool
	maxBodyBytes int
	buf          bytes.Buffer
	overflow     bool
}

func (cw *microCacheCaptureWriter) Header() http.Header {
	return cw.w.Header()
}

func (cw *microCacheCaptureWriter) WriteHeader(code int) {
	if isInformational(code) {
		cw.w.WriteHeader(code)
		return
	}
	if cw.wroteHeader {
		return
	}
	cw.wroteHeader = true
	cw.status = code
	cw.w.WriteHeader(code)
}

func (cw *microCacheCaptureWriter) Write(p []byte) (int, error) {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	if !cw.overflow && cw.status == http.StatusOK {
		if cw.buf.Len()+len(p) > cw.maxBodyBytes {
			cw.overflow = true
			cw.buf.Reset()
		} else {
			_, _ = cw.buf.Write(p)
		}
	}
	return cw.w.Write(p)
}

func (cw *microCacheCaptureWriter) Flush() {
	if fl, ok := cw.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func (cw *microCacheCaptureWriter) Unwrap() http.ResponseWriter {
	return cw.w
}

func (cw *microCacheCaptureWriter) bytes() []byte {
	if cw.buf.Len() == 0 {
		return nil
	}
	out := make([]byte, cw.buf.Len())
	copy(out, cw.buf.Bytes())
	return out
}
