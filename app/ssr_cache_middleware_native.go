//go:build !js || !wasm

package app

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/internal/reqdep"
)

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
			writeCachedResponse(w, r, entry, hdr, body, "HIT")
			return
		case routeCacheStale:
			if shouldRefresh {
				c.startBackgroundRefresh(next, r, key, entry)
			}
			hdr, body := materializeRouteCacheEntry(r, entry)
			writeCachedResponse(w, r, entry, hdr, body, "STALE")
			return
		}

		collector := &routeCacheTagCollector{}
		rec := &reqdep.Recorder{}
		reqWithTags := r.WithContext(reqdep.WithRecorder(context.WithValue(r.Context(), routeCacheTagsCtxKey{}, collector), rec))
		cw := &routeCacheCaptureWriter{
			w:            w,
			status:       http.StatusOK,
			maxBodyBytes: c.maxBodyBytes,
		}
		w.Header().Set(headerFWCache, "MISS")
		next.ServeHTTP(cw, reqWithTags)
		cw.finish()

		// The output read the request's cookies or headers, so it belongs to
		// this visitor alone and must not be stored under the URL key.
		if rec.Read() {
			return
		}
		if cw.status != http.StatusOK || cw.overflow {
			return
		}
		if hasUncacheableResponseHeaders(cw.headers()) {
			return
		}

		body := cw.bytes()
		clonedHeaders := cw.headers().Clone()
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
			cw.policy,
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
	rec := &reqdep.Recorder{}
	bgCtx := reqdep.WithRecorder(context.WithValue(context.Background(), routeCacheTagsCtxKey{}, collector), rec)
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

		if rec.Read() {
			return
		}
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
			bw.policy,
		)
	}()
}
