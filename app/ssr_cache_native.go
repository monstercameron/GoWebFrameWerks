//go:build !js || !wasm

package app

import (
	"bytes"
	"container/list"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultRouteCacheMaxEntries   = 256
	defaultRouteCacheMaxBodyBytes = 2 << 20 // 2 MiB
	defaultRouteCacheTTL          = 60 * time.Second
)

// RouteCacheConfig configures an SSR route response cache with tag-based
// invalidation and single-flight stale-while-revalidate (SWR).
type RouteCacheConfig struct {
	// MaxEntries bounds the maximum number of cached route responses using LRU
	// eviction. Defaults to 256 when <= 0.
	MaxEntries int
	// MaxBodyBytes bounds the maximum cacheable response body size in bytes.
	// Defaults to 2 MiB when <= 0.
	MaxBodyBytes int
	// DefaultTTL controls how long a cached response remains fresh.
	// Defaults to 60s when <= 0.
	DefaultTTL time.Duration
	// StaleWhileRevalidate defines the grace window after DefaultTTL expires during
	// which a stale entry is served immediately (X-FW-Cache: STALE) while a single
	// background refresh updates the entry. Zero disables SWR.
	StaleWhileRevalidate time.Duration
	// KeyFunc derives a cache key from an incoming HTTP request. Returning ""
	// bypasses the cache for that request. When nil, defaults to path + sorted
	// query parameters, bypassing non-GET/HEAD requests and requests carrying
	// Cookie or Authorization headers unless AllowAuthenticated is true.
	KeyFunc func(*http.Request) string
	// AllowAuthenticated permits the default KeyFunc to cache requests carrying
	// Cookie or Authorization headers. Ignored when KeyFunc is set.
	AllowAuthenticated bool
	// Now provides the clock used for freshness and SWR expiration checks.
	// Defaults to time.Now when nil.
	Now func() time.Time
}

// RouteCacheStats reports operational counters for a RouteCache.
type RouteCacheStats struct {
	Hits      int64
	StaleHits int64
	Misses    int64
	Evictions int64
	Entries   int
}

type routeCacheTagsCtxKey struct{}

type routeCacheTagCollector struct {
	mu   sync.Mutex
	tags map[string]struct{}
}

func (tc *routeCacheTagCollector) add(tags ...string) {
	if tc == nil || len(tags) == 0 {
		return
	}
	tc.mu.Lock()
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if tc.tags == nil {
			tc.tags = make(map[string]struct{}, len(tags))
		}
		tc.tags[tag] = struct{}{}
	}
	tc.mu.Unlock()
}

func (tc *routeCacheTagCollector) snapshot() map[string]struct{} {
	if tc == nil {
		return nil
	}
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if len(tc.tags) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(tc.tags))
	for tag := range tc.tags {
		out[tag] = struct{}{}
	}
	return out
}

// TagRouteCache attaches invalidation tags to the current HTTP request's
// RouteCache response entry. Handlers and SSR loaders can call TagRouteCache
// multiple times; empty or duplicate tags are ignored. It is a safe no-op when
// r is nil or not wrapped by RouteCache.Middleware.
func TagRouteCache(r *http.Request, tags ...string) {
	if r == nil {
		return
	}
	TagRouteCacheContext(r.Context(), tags...)
}

// TagRouteCacheContext attaches invalidation tags using ctx (for example from
// an SSR loader that receives ctx rather than *http.Request). It is a safe
// no-op when ctx is nil or not wrapped by RouteCache.Middleware.
func TagRouteCacheContext(ctx context.Context, tags ...string) {
	if ctx == nil || len(tags) == 0 {
		return
	}
	if collector, ok := ctx.Value(routeCacheTagsCtxKey{}).(*routeCacheTagCollector); ok && collector != nil {
		collector.add(tags...)
	}
}

type varyHeaderSnapshot struct {
	name    string
	present bool
	values  []string
}

type routeCacheEntry struct {
	key               string
	path              string
	requestURI        string
	header            http.Header
	body              []byte
	hasBody           bool
	noncePlaceholders []string
	varyHeaders       []varyHeaderSnapshot
	tags              map[string]struct{}
	freshUntil        time.Time
	staleUntil        time.Time
	elem              *list.Element
}

// RouteCache caches 200 OK GET/HEAD HTML responses with LRU eviction, tag-based
// invalidation, and single-flight stale-while-revalidate background refreshes.
type RouteCache struct {
	maxEntries         int
	maxBodyBytes       int
	defaultTTL         time.Duration
	swr                time.Duration
	keyFunc            func(*http.Request) string
	allowAuthenticated bool
	now                func() time.Time

	mu         sync.Mutex
	entries    map[string]*routeCacheEntry
	order      *list.List
	tagIndex   map[string]map[string]struct{}
	refreshing map[string]struct{}

	hits      int64
	staleHits int64
	misses    int64
	evictions int64
}

// NewRouteCache creates a RouteCache with normalized configuration defaults.
func NewRouteCache(cfg RouteCacheConfig) *RouteCache {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultRouteCacheMaxEntries
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultRouteCacheMaxBodyBytes
	}
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = defaultRouteCacheTTL
	}
	if cfg.StaleWhileRevalidate < 0 {
		cfg.StaleWhileRevalidate = 0
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &RouteCache{
		maxEntries:         cfg.MaxEntries,
		maxBodyBytes:       cfg.MaxBodyBytes,
		defaultTTL:         cfg.DefaultTTL,
		swr:                cfg.StaleWhileRevalidate,
		keyFunc:            cfg.KeyFunc,
		allowAuthenticated: cfg.AllowAuthenticated,
		now:                cfg.Now,
		entries:            make(map[string]*routeCacheEntry),
		order:              list.New(),
		tagIndex:           make(map[string]map[string]struct{}),
		refreshing:         make(map[string]struct{}),
	}
}

// Middleware returns an http.Handler that caches 200 GET/HEAD HTML responses,
// emits X-FW-Cache: HIT|STALE|MISS, and performs single-flight background
// refreshes during the StaleWhileRevalidate window.
func (c *RouteCache) Middleware(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}

		key := c.deriveKey(r)
		if key == "" {
			next.ServeHTTP(w, r)
			return
		}

		entry, state, shouldRefresh := c.lookup(key, r.Method == http.MethodHead, r.Header)
		switch state {
		case routeCacheHit:
			hdr, body := materializeRouteCacheEntry(r, entry)
			writeRouteCacheResponse(w, r.Method == http.MethodHead, hdr, body, "HIT")
			return
		case routeCacheStale:
			if shouldRefresh {
				c.startBackgroundRefresh(next, r, key, entry)
			}
			hdr, body := materializeRouteCacheEntry(r, entry)
			writeRouteCacheResponse(w, r.Method == http.MethodHead, hdr, body, "STALE")
			return
		}

		collector := &routeCacheTagCollector{}
		reqWithTags := r.WithContext(context.WithValue(r.Context(), routeCacheTagsCtxKey{}, collector))
		cw := &routeCacheCaptureWriter{
			w:            w,
			status:       http.StatusOK,
			maxBodyBytes: c.maxBodyBytes,
		}
		w.Header().Set(headerFWCache, "MISS")
		next.ServeHTTP(cw, reqWithTags)

		if cw.status != http.StatusOK || cw.overflow {
			return
		}
		if hasUncacheableResponseHeaders(w.Header()) {
			return
		}

		body := cw.bytes()
		clonedHeaders := w.Header().Clone()
		clonedHeaders.Del(headerFWCache)
		if !isCacheableHTMLResponse(clonedHeaders, body) {
			return
		}
		body = stripCacheableRequestID(clonedHeaders, body)
		placeholders, preparedBody, ok := prepareCacheableCSPNonces(clonedHeaders, body)
		if !ok {
			return
		}

		c.store(
			key,
			canonicalRoutePath(r),
			canonicalRouteURI(r),
			clonedHeaders,
			preparedBody,
			r.Method != http.MethodHead,
			placeholders,
			captureVarySnapshot(clonedHeaders, r.Header),
			collector.snapshot(),
		)
	})
}

type routeCacheLookupState int

const (
	routeCacheMiss routeCacheLookupState = iota
	routeCacheHit
	routeCacheStale
)

func (c *RouteCache) lookup(key string, isHead bool, reqHeader http.Header) (entry *routeCacheEntry, state routeCacheLookupState, shouldRefresh bool) {
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()

	existing, ok := c.entries[key]
	if !ok {
		c.misses++
		return nil, routeCacheMiss, false
	}

	if !isHead && !existing.hasBody {
		c.misses++
		return nil, routeCacheMiss, false
	}

	// RFC 9111 §4.1: never serve a cached response (fresh or stale) when any
	// selecting header named in its Vary response header does not match.
	if !matchesVarySnapshot(existing.varyHeaders, reqHeader) {
		c.misses++
		return nil, routeCacheMiss, false
	}

	if now.Before(existing.freshUntil) {
		c.order.MoveToFront(existing.elem)
		c.hits++
		return existing, routeCacheHit, false
	}

	if c.swr > 0 && now.Before(existing.staleUntil) {
		c.order.MoveToFront(existing.elem)
		c.staleHits++
		if _, busy := c.refreshing[key]; !busy {
			c.refreshing[key] = struct{}{}
			shouldRefresh = true
		}
		return existing, routeCacheStale, shouldRefresh
	}

	c.removeEntryLocked(existing)
	c.misses++
	return nil, routeCacheMiss, false
}

func (c *RouteCache) startBackgroundRefresh(next http.Handler, origReq *http.Request, key string, staleEntry *routeCacheEntry) {
	collector := &routeCacheTagCollector{}
	bgCtx := context.WithValue(context.Background(), routeCacheTagsCtxKey{}, collector)
	bgReq := origReq.Clone(bgCtx)
	if staleEntry.hasBody {
		bgReq.Method = http.MethodGet
	}
	path := canonicalRoutePath(origReq)
	uri := canonicalRouteURI(origReq)

	go func() {
		defer func() {
			_ = recover()
			c.mu.Lock()
			delete(c.refreshing, key)
			c.mu.Unlock()
		}()

		bw := &routeCacheBackgroundWriter{
			header:       make(http.Header),
			status:       http.StatusOK,
			maxBodyBytes: c.maxBodyBytes,
		}
		next.ServeHTTP(bw, bgReq)

		if bw.status != http.StatusOK || bw.overflow {
			return
		}
		if hasUncacheableResponseHeaders(bw.header) {
			return
		}
		body := bw.bytes()
		clonedHeaders := bw.header.Clone()
		clonedHeaders.Del(headerFWCache)
		if !isCacheableHTMLResponse(clonedHeaders, body) {
			return
		}
		body = stripCacheableRequestID(clonedHeaders, body)
		placeholders, preparedBody, ok := prepareCacheableCSPNonces(clonedHeaders, body)
		if !ok {
			return
		}

		c.storeIfStillMatching(
			staleEntry,
			key,
			path,
			uri,
			clonedHeaders,
			preparedBody,
			bgReq.Method != http.MethodHead,
			placeholders,
			captureVarySnapshot(clonedHeaders, bgReq.Header),
			collector.snapshot(),
		)
	}()
}

func (c *RouteCache) store(
	key, path, requestURI string,
	header http.Header,
	body []byte,
	hasBody bool,
	noncePlaceholders []string,
	varyHeaders []varyHeaderSnapshot,
	tags map[string]struct{},
) {
	now := c.now()
	freshUntil := now.Add(c.defaultTTL)
	staleUntil := freshUntil.Add(c.swr)

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.entries[key]; ok {
		c.removeEntryLocked(existing)
	}

	c.ensureCapacityLocked(now)

	entry := &routeCacheEntry{
		key:               key,
		path:              path,
		requestURI:        requestURI,
		header:            header,
		body:              body,
		hasBody:           hasBody,
		noncePlaceholders: noncePlaceholders,
		varyHeaders:       varyHeaders,
		tags:              tags,
		freshUntil:        freshUntil,
		staleUntil:        staleUntil,
	}
	entry.elem = c.order.PushFront(entry)
	c.entries[key] = entry
	c.indexTagsLocked(entry)
}

func (c *RouteCache) storeIfStillMatching(
	expected *routeCacheEntry,
	key, path, requestURI string,
	header http.Header,
	body []byte,
	hasBody bool,
	noncePlaceholders []string,
	varyHeaders []varyHeaderSnapshot,
	tags map[string]struct{},
) {
	now := c.now()
	freshUntil := now.Add(c.defaultTTL)
	staleUntil := freshUntil.Add(c.swr)

	c.mu.Lock()
	defer c.mu.Unlock()

	// Do not resurrect an entry that was invalidated or replaced while refreshing.
	if current, ok := c.entries[key]; !ok || current != expected {
		return
	}

	c.removeEntryLocked(expected)
	c.ensureCapacityLocked(now)

	entry := &routeCacheEntry{
		key:               key,
		path:              path,
		requestURI:        requestURI,
		header:            header,
		body:              body,
		hasBody:           hasBody,
		noncePlaceholders: noncePlaceholders,
		varyHeaders:       varyHeaders,
		tags:              tags,
		freshUntil:        freshUntil,
		staleUntil:        staleUntil,
	}
	entry.elem = c.order.PushFront(entry)
	c.entries[key] = entry
	c.indexTagsLocked(entry)
}

func (c *RouteCache) ensureCapacityLocked(now time.Time) {
	if len(c.entries) < c.maxEntries {
		return
	}
	// Evict entries past their full lifetime (fresh + SWR) before evicting live LRU entries.
	for elem := c.order.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*routeCacheEntry)
		if !now.Before(entry.staleUntil) {
			c.removeEntryLocked(entry)
		}
		elem = prev
	}
	for len(c.entries) >= c.maxEntries {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*routeCacheEntry)
		c.removeEntryLocked(entry)
		c.evictions++
	}
}

func (c *RouteCache) indexTagsLocked(entry *routeCacheEntry) {
	for tag := range entry.tags {
		keys := c.tagIndex[tag]
		if keys == nil {
			keys = make(map[string]struct{}, 4)
			c.tagIndex[tag] = keys
		}
		keys[entry.key] = struct{}{}
	}
}

func (c *RouteCache) removeEntryLocked(entry *routeCacheEntry) {
	if entry == nil {
		return
	}
	if entry.elem != nil {
		c.order.Remove(entry.elem)
		entry.elem = nil
	}
	delete(c.entries, entry.key)
	for tag := range entry.tags {
		if keys, ok := c.tagIndex[tag]; ok {
			delete(keys, entry.key)
			if len(keys) == 0 {
				delete(c.tagIndex, tag)
			}
		}
	}
}

// InvalidateTag removes all cached entries associated with tag and returns the
// number of entries removed.
func (c *RouteCache) InvalidateTag(tag string) int {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.invalidateTagLocked(tag)
}

// InvalidateTags removes all cached entries associated with any of tags and
// returns the total number of distinct entries removed.
func (c *RouteCache) InvalidateTags(tags ...string) int {
	if len(tags) == 0 {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		removed += c.invalidateTagLocked(tag)
	}
	return removed
}

func (c *RouteCache) invalidateTagLocked(tag string) int {
	keys := c.tagIndex[tag]
	if len(keys) == 0 {
		return 0
	}
	toRemove := make([]string, 0, len(keys))
	for k := range keys {
		toRemove = append(toRemove, k)
	}
	removed := 0
	for _, k := range toRemove {
		if entry, ok := c.entries[k]; ok {
			c.removeEntryLocked(entry)
			removed++
		}
	}
	return removed
}

// InvalidatePath removes all cached entries matching path (by URL path,
// canonical path+query, or exact cache key) and reports whether any entry was
// removed.
func (c *RouteCache) InvalidatePath(path string) bool {
	if path == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := false
	for _, entry := range c.entries {
		if entry.path == path || entry.requestURI == path || entry.key == path {
			c.removeEntryLocked(entry)
			removed = true
		}
	}
	return removed
}

// Purge removes all cached entries and clears the tag index.
func (c *RouteCache) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*routeCacheEntry)
	c.order.Init()
	c.tagIndex = make(map[string]map[string]struct{})
}

// Stats returns a snapshot of the RouteCache's counters and current entry count.
func (c *RouteCache) Stats() RouteCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return RouteCacheStats{
		Hits:      c.hits,
		StaleHits: c.staleHits,
		Misses:    c.misses,
		Evictions: c.evictions,
		Entries:   len(c.entries),
	}
}

func (c *RouteCache) deriveKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	if c.keyFunc != nil {
		return c.keyFunc(r)
	}
	cookies := r.Header.Values("Cookie")
	auths := r.Header.Values("Authorization")
	hasAuth := len(cookies) > 0 || len(auths) > 0
	if !c.allowAuthenticated && hasAuth {
		return ""
	}
	// Scope the default cache key by normalized Host, canonical URI, and a
	// SHA-256 digest of Cookie/Authorization when AllowAuthenticated is enabled
	// so distinct users, anonymous callers, and hosts never share cached HTML.
	var b strings.Builder
	writeFramedCacheKeyPart(&b, strings.ToLower(r.Host))
	writeFramedCacheKeyPart(&b, canonicalRouteURI(r))
	if hasAuth {
		b.WriteString("auth:")
		b.WriteString(hashAuthHeaders(cookies, auths))
	} else {
		b.WriteString("anon")
	}
	return b.String()
}

func hashAuthHeaders(cookies, auths []string) string {
	h := sha256.New()
	writeHashedSlice(h, "cookie", cookies)
	writeHashedSlice(h, "auth", auths)
	return hex.EncodeToString(h.Sum(nil))
}

func writeHashedSlice(h interface{ Write([]byte) (int, error) }, label string, vals []string) {
	_, _ = h.Write([]byte(label))
	_, _ = h.Write([]byte("="))
	_, _ = h.Write([]byte(strconv.Itoa(len(vals))))
	_, _ = h.Write([]byte(":"))
	for _, v := range vals {
		_, _ = h.Write([]byte(strconv.Itoa(len(v))))
		_, _ = h.Write([]byte(":"))
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte(";"))
	}
	_, _ = h.Write([]byte("|"))
}

func captureVarySnapshot(respHeader, reqHeader http.Header) []varyHeaderSnapshot {
	fields, _ := parseVaryHeaders(respHeader)
	if len(fields) == 0 {
		return nil
	}
	snap := make([]varyHeaderSnapshot, len(fields))
	for i, name := range fields {
		vals, present := reqHeader[name]
		var cp []string
		if len(vals) > 0 {
			cp = make([]string, len(vals))
			copy(cp, vals)
		}
		snap[i] = varyHeaderSnapshot{
			name:    name,
			present: present,
			values:  cp,
		}
	}
	return snap
}

func matchesVarySnapshot(snapshot []varyHeaderSnapshot, reqHeader http.Header) bool {
	for _, vh := range snapshot {
		vals, present := reqHeader[vh.name]
		if present != vh.present || !slices.Equal(vals, vh.values) {
			return false
		}
	}
	return true
}

func canonicalRoutePath(r *http.Request) string {
	if r == nil || r.URL == nil || r.URL.Path == "" {
		return "/"
	}
	return r.URL.Path
}

func canonicalRouteURI(r *http.Request) string {
	path := canonicalRoutePath(r)
	if r == nil || r.URL == nil || r.URL.RawQuery == "" {
		return path
	}
	// Parse explicitly instead of r.URL.Query() so malformed queries (such as
	// /?%zz=1 or semicolon separators) preserve RawQuery and never collapse onto
	// the clean path or a different valid query's cache key.
	vals, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return path + "?" + r.URL.RawQuery
	}
	// url.Values.Encode sorts query parameter keys lexicographically.
	encoded := vals.Encode()
	if encoded == "" {
		return path + "?" + r.URL.RawQuery
	}
	return path + "?" + encoded
}

func isCacheableHTMLResponse(h http.Header, body []byte) bool {
	ct := h.Get("Content-Type")
	if ct == "" {
		if len(body) == 0 {
			return false
		}
		ct = http.DetectContentType(body)
		h.Set("Content-Type", ct)
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = strings.TrimSpace(strings.Split(ct, ";")[0])
	}
	return strings.EqualFold(mediaType, "text/html") || strings.EqualFold(mediaType, "application/xhtml+xml")
}

func writeRouteCacheResponse(w http.ResponseWriter, isHead bool, header http.Header, body []byte, cacheStatus string) {
	dst := w.Header()
	for k, vals := range header {
		cp := make([]string, len(vals))
		copy(cp, vals)
		dst[k] = cp
	}
	dst.Set(headerFWCache, cacheStatus)
	w.WriteHeader(http.StatusOK)
	if !isHead && len(body) > 0 {
		_, _ = w.Write(body)
	}
}

var cspNonceHeaderNames = [...]string{
	"Content-Security-Policy",
	"Content-Security-Policy-Report-Only",
}

func indexFoldNoncePrefix(s string) int {
	const prefixLen = 7 // len("'nonce-")
	for i := 0; i+prefixLen <= len(s); i++ {
		if s[i] == '\'' && equalFoldASCII(s[i+1:i+prefixLen], "nonce-") {
			return i
		}
	}
	return -1
}

// extractCSPNonces extracts unique non-empty nonce values from CSP headers.
func extractCSPNonces(h http.Header) []string {
	var nonces []string
	var seen map[string]struct{}
	for _, hdrName := range cspNonceHeaderNames {
		for _, raw := range h.Values(hdrName) {
			s := raw
			for len(s) > 0 {
				idx := indexFoldNoncePrefix(s)
				if idx < 0 {
					break
				}
				rest := s[idx+7:]
				end := strings.IndexByte(rest, '\'')
				if end < 0 {
					break
				}
				val := rest[:end]
				if val != "" {
					if seen == nil {
						seen = make(map[string]struct{}, 2)
					}
					if _, dup := seen[val]; !dup {
						seen[val] = struct{}{}
						nonces = append(nonces, val)
					}
				}
				s = rest[end+1:]
			}
		}
	}
	if len(nonces) > 1 {
		// Replace longer nonces first to prevent partial substring collisions.
		slices.SortFunc(nonces, func(a, b string) int {
			if len(a) != len(b) {
				return len(b) - len(a)
			}
			return strings.Compare(a, b)
		})
	}
	return nonces
}

func newCSPNoncePlaceholder(h http.Header, body []byte) string {
	var b [16]byte
	for {
		_, _ = rand.Read(b[:])
		ph := "__FW_CSP_NONCE_" + hex.EncodeToString(b[:]) + "__"
		if bytes.Contains(body, []byte(ph)) {
			continue
		}
		collided := false
		for _, hdrName := range cspNonceHeaderNames {
			for _, v := range h.Values(hdrName) {
				if strings.Contains(v, ph) {
					collided = true
					break
				}
			}
			if collided {
				break
			}
		}
		if !collided {
			return ph
		}
	}
}

func replaceCSPHeaderNonce(raw, orig, replacement string) string {
	var out strings.Builder
	s := raw
	for len(s) > 0 {
		idx := indexFoldNoncePrefix(s)
		if idx < 0 {
			if out.Len() == 0 {
				return raw
			}
			out.WriteString(s)
			return out.String()
		}
		rest := s[idx+7:]
		end := strings.IndexByte(rest, '\'')
		if end < 0 {
			if out.Len() == 0 {
				return raw
			}
			out.WriteString(s)
			return out.String()
		}
		val := rest[:end]
		if val == orig {
			out.WriteString(s[:idx+7])
			out.WriteString(replacement)
			out.WriteByte('\'')
		} else {
			out.WriteString(s[:idx+7+end+1])
		}
		s = rest[end+1:]
	}
	if out.Len() == 0 {
		return raw
	}
	return out.String()
}

// prepareCacheableCSPNonces strips per-request CSP nonces from cached headers
// and body, replacing each unique nonce with a high-entropy internal sentinel
// placeholder so every cache hit can mint a fresh cryptographic nonce.
// Returns ok=false if the response carries a CSP nonce alongside Content-Encoding
// (cannot safely rotate nonces inside precompressed bytes).
func prepareCacheableCSPNonces(header http.Header, body []byte) (placeholders []string, preparedBody []byte, ok bool) {
	nonces := extractCSPNonces(header)
	if len(nonces) == 0 {
		return nil, body, true
	}
	if hasNonEmptyHeaderValue(header, "Content-Encoding") {
		return nil, nil, false
	}

	// ETag computed over a previous nonce-bearing body would be stale after rotation.
	header.Del("ETag")

	outBody := body
	placeholders = make([]string, 0, len(nonces))
	for _, orig := range nonces {
		ph := newCSPNoncePlaceholder(header, outBody)
		for _, hdrName := range cspNonceHeaderNames {
			vals := header.Values(hdrName)
			if len(vals) == 0 {
				continue
			}
			updated := make([]string, len(vals))
			for i, v := range vals {
				updated[i] = replaceCSPHeaderNonce(v, orig, ph)
			}
			header[http.CanonicalHeaderKey(hdrName)] = updated
		}
		if len(outBody) > 0 {
			outBody = bytes.ReplaceAll(outBody, []byte(orig), []byte(ph))
		}
		placeholders = append(placeholders, ph)
	}
	return placeholders, outBody, true
}

// materializeCachedCSPNonces replaces every stored CSP nonce placeholder with a
// fresh cryptographically random 128-bit nonce in both headers and body copy.
func materializeCachedCSPNonces(header http.Header, body []byte, hasBody bool, placeholders []string) (http.Header, []byte) {
	if len(placeholders) == 0 {
		return header, body
	}
	outHeader := header.Clone()
	outBody := body
	for _, ph := range placeholders {
		fresh := defaultCSPNonce(nil)
		for _, hdrName := range cspNonceHeaderNames {
			vals := outHeader.Values(hdrName)
			if len(vals) == 0 {
				continue
			}
			updated := make([]string, len(vals))
			for i, v := range vals {
				updated[i] = strings.ReplaceAll(v, ph, fresh)
			}
			outHeader[http.CanonicalHeaderKey(hdrName)] = updated
		}
		if len(outBody) > 0 {
			outBody = bytes.ReplaceAll(outBody, []byte(ph), []byte(fresh))
		}
	}
	if outHeader.Get("Content-Length") != "" {
		if hasBody {
			outHeader.Set("Content-Length", strconv.Itoa(len(outBody)))
		} else {
			outHeader.Del("Content-Length")
		}
	}
	return outHeader, outBody
}

// routeCacheRequestIDSentinel stands in for the stored request's correlation id
// inside cached bodies, so each HIT or STALE response can carry its own id.
const routeCacheRequestIDSentinel = "__fw_cache_request_id__"

// stripCacheableRequestID removes the correlation id of the request that produced
// a response before it is cached: the X-FW-Request-ID header is dropped and the
// fw-request-id meta content is replaced with a sentinel. Only the exact meta
// tag is rewritten, so short ids cannot match unrelated body text.
func stripCacheableRequestID(header http.Header, body []byte) []byte {
	id := header.Get(HeaderFWRequestID)
	header.Del(HeaderFWRequestID)
	if id == "" {
		return body
	}
	from := []byte(`<meta name="fw-request-id" content="` + id + `">`)
	to := []byte(`<meta name="fw-request-id" content="` + routeCacheRequestIDSentinel + `">`)
	out := bytes.ReplaceAll(body, from, to)
	if header.Get("Content-Length") != "" {
		header.Set("Content-Length", strconv.Itoa(len(out)))
	}
	return out
}

// materializeRouteCacheEntry returns the headers and body to replay for a cached
// entry. Each replay carries the id of the current request (or a fresh one when
// the client sent none) instead of the id of the request that filled the cache.
func materializeRouteCacheEntry(r *http.Request, entry *routeCacheEntry) (http.Header, []byte) {
	hdr, body := materializeCachedCSPNonces(entry.header, entry.body, entry.hasBody, entry.noncePlaceholders)
	reqID := resolveRequestID(r)
	hdr = hdr.Clone()
	hdr.Set(HeaderFWRequestID, reqID)
	if entry.hasBody {
		from := []byte(`<meta name="fw-request-id" content="` + routeCacheRequestIDSentinel + `">`)
		to := []byte(`<meta name="fw-request-id" content="` + reqID + `">`)
		body = bytes.ReplaceAll(body, from, to)
		if hdr.Get("Content-Length") != "" {
			hdr.Set("Content-Length", strconv.Itoa(len(body)))
		}
	}
	return hdr, body
}

type routeCacheCaptureWriter struct {
	w            http.ResponseWriter
	status       int
	wroteHeader  bool
	maxBodyBytes int
	buf          bytes.Buffer
	overflow     bool
}

func (cw *routeCacheCaptureWriter) Header() http.Header {
	return cw.w.Header()
}

func (cw *routeCacheCaptureWriter) WriteHeader(code int) {
	if cw.wroteHeader {
		return
	}
	cw.wroteHeader = true
	cw.status = code
	cw.w.WriteHeader(code)
}

func (cw *routeCacheCaptureWriter) Write(p []byte) (int, error) {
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

func (cw *routeCacheCaptureWriter) Flush() {
	if fl, ok := cw.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func (cw *routeCacheCaptureWriter) Unwrap() http.ResponseWriter {
	return cw.w
}

func (cw *routeCacheCaptureWriter) bytes() []byte {
	if cw.buf.Len() == 0 {
		return nil
	}
	out := make([]byte, cw.buf.Len())
	copy(out, cw.buf.Bytes())
	return out
}

type routeCacheBackgroundWriter struct {
	header       http.Header
	status       int
	wroteHeader  bool
	maxBodyBytes int
	buf          bytes.Buffer
	overflow     bool
}

func (bw *routeCacheBackgroundWriter) Header() http.Header {
	return bw.header
}

func (bw *routeCacheBackgroundWriter) WriteHeader(code int) {
	if bw.wroteHeader {
		return
	}
	bw.wroteHeader = true
	bw.status = code
}

func (bw *routeCacheBackgroundWriter) Write(p []byte) (int, error) {
	if !bw.wroteHeader {
		bw.WriteHeader(http.StatusOK)
	}
	if !bw.overflow && bw.status == http.StatusOK {
		if bw.buf.Len()+len(p) > bw.maxBodyBytes {
			bw.overflow = true
			bw.buf.Reset()
		} else {
			_, _ = bw.buf.Write(p)
		}
	}
	return len(p), nil
}

func (bw *routeCacheBackgroundWriter) Flush() {}

func (bw *routeCacheBackgroundWriter) bytes() []byte {
	if bw.buf.Len() == 0 {
		return nil
	}
	out := make([]byte, bw.buf.Len())
	copy(out, bw.buf.Bytes())
	return out
}
