//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/ratelimit"
)

const (
	defaultGateMaxInFlight   = 64
	defaultGateQueueTimeout  = 5 * time.Second
	defaultGateRetryAfterSec = 1

	defaultMicroCacheTTL          = 5 * time.Second
	defaultMicroCacheMaxEntries   = 256
	defaultMicroCacheMaxBodyBytes = 512 << 10 // 512 KiB

	defaultGzipMinBytes = 512

	headerFWCache = "X-FW-Cache"
)

// ConcurrencyGateConfig configures an SSR/HTTP concurrency cap and load shedder.
type ConcurrencyGateConfig struct {
	// MaxInFlight is the maximum number of requests executing concurrently.
	// Defaults to 64 when <= 0.
	MaxInFlight int
	// MaxQueue is the maximum number of excess requests allowed to wait for an
	// execution slot before shedding immediately with 503 Service Unavailable.
	// Zero disables queueing and sheds immediately once MaxInFlight is reached.
	MaxQueue int
	// QueueTimeout bounds how long a queued request waits for an execution slot.
	// Defaults to 5s when <= 0.
	QueueTimeout time.Duration
	// RetryAfterSec is the integer Retry-After header value emitted on 503 responses.
	// Defaults to 1 when <= 0.
	RetryAfterSec int
}

type gateWaiter struct {
	ch      chan struct{}
	granted bool
}

// ConcurrencyGate bounds concurrent HTTP handler execution, queues bounded
// bursts up to QueueTimeout while honoring request cancellation, and sheds
// excess load with 503 Service Unavailable and Retry-After.
type ConcurrencyGate struct {
	maxInFlight   int
	maxQueue      int
	queueTimeout  time.Duration
	retryAfterSec int

	mu        sync.Mutex
	inFlight  int
	waiters   []*gateWaiter
	shedCount int64
}

// NewConcurrencyGate creates a ConcurrencyGate with normalized configuration defaults.
func NewConcurrencyGate(cfg ConcurrencyGateConfig) *ConcurrencyGate {
	if cfg.MaxInFlight <= 0 {
		cfg.MaxInFlight = defaultGateMaxInFlight
	}
	if cfg.MaxQueue < 0 {
		cfg.MaxQueue = 0
	}
	if cfg.QueueTimeout <= 0 {
		cfg.QueueTimeout = defaultGateQueueTimeout
	}
	if cfg.RetryAfterSec <= 0 {
		cfg.RetryAfterSec = defaultGateRetryAfterSec
	}
	return &ConcurrencyGate{
		maxInFlight:   cfg.MaxInFlight,
		maxQueue:      cfg.MaxQueue,
		queueTimeout:  cfg.QueueTimeout,
		retryAfterSec: cfg.RetryAfterSec,
	}
}

// InFlight returns the current number of active in-flight requests.
func (g *ConcurrencyGate) InFlight() int {
	g.mu.Lock()
	n := g.inFlight
	g.mu.Unlock()
	return n
}

// ShedCount returns the total number of requests shed due to capacity or queue timeout.
func (g *ConcurrencyGate) ShedCount() int64 {
	g.mu.Lock()
	n := g.shedCount
	g.mu.Unlock()
	return n
}

// Wrap returns an http.Handler protected by the ConcurrencyGate.
func (g *ConcurrencyGate) Wrap(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acquired, cancelled := g.acquire(r.Context())
		if !acquired {
			if !cancelled {
				w.Header().Set("Retry-After", strconv.Itoa(g.retryAfterSec))
			}
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		defer g.release()
		next.ServeHTTP(w, r)
	})
}

func (g *ConcurrencyGate) acquire(ctx context.Context) (acquired bool, cancelled bool) {
	if ctx != nil && ctx.Err() != nil {
		return false, true
	}

	g.mu.Lock()
	if g.inFlight < g.maxInFlight && len(g.waiters) == 0 {
		g.inFlight++
		g.mu.Unlock()
		return true, false
	}
	if len(g.waiters) >= g.maxQueue {
		g.shedCount++
		g.mu.Unlock()
		return false, false
	}
	waiter := &gateWaiter{ch: make(chan struct{})}
	g.waiters = append(g.waiters, waiter)
	g.mu.Unlock()

	timer := time.NewTimer(g.queueTimeout)
	defer timer.Stop()

	var done <-chan struct{}
	if ctx != nil {
		done = ctx.Done()
	}

	select {
	case <-waiter.ch:
		if ctx != nil && ctx.Err() != nil {
			g.release()
			return false, true
		}
		return true, false
	case <-done:
		g.mu.Lock()
		if waiter.granted {
			g.releaseLocked()
			g.mu.Unlock()
			return false, true
		}
		g.removeWaiterLocked(waiter)
		g.mu.Unlock()
		return false, true
	case <-timer.C:
		g.mu.Lock()
		if waiter.granted {
			if ctx != nil && ctx.Err() != nil {
				g.releaseLocked()
				g.mu.Unlock()
				return false, true
			}
			g.mu.Unlock()
			return true, false
		}
		g.removeWaiterLocked(waiter)
		g.shedCount++
		g.mu.Unlock()
		return false, false
	}
}

func (g *ConcurrencyGate) release() {
	g.mu.Lock()
	g.releaseLocked()
	g.mu.Unlock()
}

func (g *ConcurrencyGate) releaseLocked() {
	if len(g.waiters) > 0 {
		nextWaiter := g.waiters[0]
		g.waiters[0] = nil
		g.waiters = g.waiters[1:]
		if len(g.waiters) == 0 && cap(g.waiters) > 64 {
			g.waiters = nil
		}
		nextWaiter.granted = true
		close(nextWaiter.ch)
		return
	}
	if g.inFlight > 0 {
		g.inFlight--
	}
}

func (g *ConcurrencyGate) removeWaiterLocked(target *gateWaiter) {
	for i, w := range g.waiters {
		if w == target {
			copy(g.waiters[i:], g.waiters[i+1:])
			g.waiters[len(g.waiters)-1] = nil
			g.waiters = g.waiters[:len(g.waiters)-1]
			if len(g.waiters) == 0 && cap(g.waiters) > 64 {
				g.waiters = nil
			}
			return
		}
	}
}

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

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// NewGzipMiddleware returns an HTTP middleware that dynamically gzip-compresses
// responses at least minBytes long (default 512) when the client accepts gzip.
// It always sets Vary: Accept-Encoding, strips Content-Length when compressing,
// pools gzip.Writer instances, preserves http.Flusher, and skips HEAD, 204/304,
// already-encoded responses, and text/event-stream (SSE).
func NewGzipMiddleware(minBytes int) func(http.Handler) http.Handler {
	if minBytes <= 0 {
		minBytes = defaultGzipMinBytes
	}
	return func(next http.Handler) http.Handler {
		if next == nil {
			next = http.NotFoundHandler()
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			appendVaryHeader(w.Header(), "Accept-Encoding")
			if r.Method == http.MethodHead || !acceptsGzip(r.Header.Values("Accept-Encoding")) {
				next.ServeHTTP(w, r)
				return
			}

			gw := &gzipResponseWriter{
				w:        w,
				minBytes: minBytes,
				status:   http.StatusOK,
			}
			defer gw.close()
			next.ServeHTTP(gw, r)
		})
	}
}

func appendVaryHeader(h http.Header, token string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

func acceptsGzip(values []string) bool {
	// RFC 9110 §12.5.3: evaluate all Accept-Encoding entries (last explicit
	// entry wins so a later gzip;q=0 overrides an earlier gzip;q=1), honor
	// wildcard *, and decline gzip when identity has a strictly higher q-value.
	qMap, wildcardQ, hasWildcard := parseAcceptEncodingValues(values)
	var gzipQ float64
	if q, ok := qMap["gzip"]; ok {
		gzipQ = q
	} else if hasWildcard {
		gzipQ = wildcardQ
	}
	if gzipQ <= 0 {
		return false
	}
	if idQ, ok := qMap["identity"]; ok && idQ > gzipQ {
		return false
	}
	return true
}

func isEventStreamContentType(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return strings.EqualFold(strings.TrimSpace(strings.Split(contentType, ";")[0]), "text/event-stream")
	}
	return strings.EqualFold(mediaType, "text/event-stream")
}

func isUncompressibleStatus(code int) bool {
	return (code >= 100 && code < 200) || code == http.StatusNoContent || code == http.StatusNotModified
}

type gzipResponseWriter struct {
	w           http.ResponseWriter
	minBytes    int
	status      int
	wroteHeader bool
	decided     bool
	compressing bool
	buf         []byte
	gz          *gzip.Writer
}

func (gw *gzipResponseWriter) Header() http.Header {
	return gw.w.Header()
}

func (gw *gzipResponseWriter) WriteHeader(code int) {
	if gw.wroteHeader {
		return
	}
	gw.wroteHeader = true
	gw.status = code

	if gw.shouldSkipCompression() {
		gw.decided = true
		gw.compressing = false
		gw.w.WriteHeader(code)
	}
}

func (gw *gzipResponseWriter) Write(p []byte) (int, error) {
	if !gw.wroteHeader {
		gw.WriteHeader(http.StatusOK)
	}
	if gw.decided {
		if gw.compressing {
			return gw.gz.Write(p)
		}
		return gw.w.Write(p)
	}
	if gw.shouldSkipCompression() {
		if err := gw.startRaw(); err != nil {
			return 0, err
		}
		return gw.w.Write(p)
	}
	if len(gw.buf)+len(p) < gw.minBytes {
		gw.buf = append(gw.buf, p...)
		return len(p), nil
	}

	if err := gw.startGzip(p); err != nil {
		return 0, err
	}
	if gw.compressing {
		return gw.gz.Write(p)
	}
	return gw.w.Write(p)
}

func (gw *gzipResponseWriter) Flush() {
	if !gw.decided {
		if !gw.wroteHeader {
			gw.wroteHeader = true
			gw.status = http.StatusOK
		}
		if len(gw.buf) >= gw.minBytes && !gw.shouldSkipCompression() {
			_ = gw.startGzip(nil)
		} else {
			_ = gw.startRaw()
		}
	}
	if gw.compressing && gw.gz != nil {
		_ = gw.gz.Flush()
	}
	if fl, ok := gw.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func (gw *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return gw.w
}

func (gw *gzipResponseWriter) shouldSkipCompression() bool {
	if isUncompressibleStatus(gw.status) {
		return true
	}
	h := gw.w.Header()
	if hasNonEmptyHeaderValue(h, "Content-Encoding") {
		return true
	}
	if isEventStreamContentType(h.Get("Content-Type")) {
		return true
	}
	return false
}

func (gw *gzipResponseWriter) startRaw() error {
	gw.decided = true
	gw.compressing = false
	gw.w.WriteHeader(gw.status)
	if len(gw.buf) > 0 {
		buf := gw.buf
		gw.buf = nil
		_, err := gw.w.Write(buf)
		return err
	}
	return nil
}

func (gw *gzipResponseWriter) startGzip(nextChunk []byte) error {
	h := gw.w.Header()
	if h.Get("Content-Type") == "" {
		sample := sniffSample(gw.buf, nextChunk)
		if len(sample) > 0 {
			h.Set("Content-Type", http.DetectContentType(sample))
		}
	}
	if isEventStreamContentType(h.Get("Content-Type")) {
		return gw.startRaw()
	}

	gw.decided = true
	gw.compressing = true
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	appendVaryHeader(h, "Accept-Encoding")
	gw.w.WriteHeader(gw.status)

	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(gw.w)
	gw.gz = gz

	if len(gw.buf) > 0 {
		buf := gw.buf
		gw.buf = nil
		if _, err := gw.gz.Write(buf); err != nil {
			return err
		}
	}
	return nil
}

func sniffSample(a, b []byte) []byte {
	const maxSniff = 512
	if len(a) >= maxSniff {
		return a[:maxSniff]
	}
	if len(a) == 0 {
		if len(b) > maxSniff {
			return b[:maxSniff]
		}
		return b
	}
	need := maxSniff - len(a)
	if need > len(b) {
		need = len(b)
	}
	sample := make([]byte, len(a)+need)
	copy(sample, a)
	copy(sample[len(a):], b[:need])
	return sample
}

func (gw *gzipResponseWriter) close() {
	if gw.compressing && gw.gz != nil {
		_ = gw.gz.Close()
		gw.gz.Reset(io.Discard)
		gzipWriterPool.Put(gw.gz)
		gw.gz = nil
		return
	}
	if !gw.decided {
		if len(gw.buf) > 0 {
			_ = gw.startRaw()
		} else if gw.wroteHeader {
			gw.decided = true
			gw.w.WriteHeader(gw.status)
		}
	}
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
