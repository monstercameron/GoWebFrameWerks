//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

const defaultISRRevalidate = 60 * time.Second

type isrConfig struct {
	revalidate   time.Duration
	swr          time.Duration
	tags         []string
	allowCookies bool
}

// ISROption configures an Incremental Static Regeneration route registered on
// an ISRRegistry.
type ISROption func(*isrConfig)

// ISRRevalidate sets how long a generated HTML entry remains fresh before it
// becomes stale or eligible for regeneration. Non-positive values default to 60s.
func ISRRevalidate(d time.Duration) ISROption {
	return func(cfg *isrConfig) {
		if d > 0 {
			cfg.revalidate = d
		}
	}
}

// ISRTags attaches invalidation tags to the route's cached HTML entries.
func ISRTags(tags ...string) ISROption {
	return func(cfg *isrConfig) {
		for _, raw := range tags {
			tag := strings.TrimSpace(raw)
			if tag != "" {
				cfg.tags = append(cfg.tags, tag)
			}
		}
	}
}

// ISRStaleWhileRevalidate configures the grace window after ISRRevalidate
// expires during which stale HTML is served immediately (X-FW-Cache: STALE)
// while a single-flight background rebuild refreshes the entry.
func ISRStaleWhileRevalidate(d time.Duration) ISROption {
	return func(cfg *isrConfig) {
		if d >= 0 {
			cfg.swr = d
		}
	}
}

// ISRAllowCookies opts a route into caching requests that carry Cookie or
// Authorization headers. Defaults to false (SEC-5 safe: bypasses cache with
// X-FW-Cache: BYPASS so personalized data never leaks across users).
func ISRAllowCookies(allow bool) ISROption {
	return func(cfg *isrConfig) {
		cfg.allowCookies = allow
	}
}

type isrEntry struct {
	key        string
	path       string
	pattern    string
	body       []byte
	tags       map[string]struct{}
	freshUntil time.Time
	staleUntil time.Time
}

type isrRoute struct {
	pattern string
	render  func(context.Context, *http.Request) (h.Node, error)
	cfg     isrConfig
}

// ISRRegistry manages Incrementally Statically Regenerated routes with
// fresh/stale/miss semantics, single-flight background regeneration, tag/path
// invalidation, and SEC-5 safe auth/cookie bypass by default.
type ISRRegistry struct {
	mux *http.ServeMux
	now func() time.Time

	mu         sync.Mutex
	entries    map[string]*isrEntry
	tagIndex   map[string]map[string]struct{}
	refreshing map[string]struct{}
}

// NewISRRegistry creates a new ISRRegistry.
func NewISRRegistry() *ISRRegistry {
	return &ISRRegistry{
		mux:        http.NewServeMux(),
		now:        time.Now,
		entries:    make(map[string]*isrEntry),
		tagIndex:   make(map[string]map[string]struct{}),
		refreshing: make(map[string]struct{}),
	}
}

// Static registers an ISR-managed route pattern backed by render.
func (reg *ISRRegistry) Static(pattern string, render func(context.Context, *http.Request) (h.Node, error), opts ...ISROption) {
	if reg == nil || pattern == "" || render == nil {
		return
	}
	cfg := isrConfig{
		revalidate: defaultISRRevalidate,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	route := &isrRoute{
		pattern: pattern,
		render:  render,
		cfg:     cfg,
	}
	reg.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		reg.serveRoute(w, r, route)
	})
}

// RevalidateTag removes all cached ISR entries carrying any of tags and returns
// the total number of distinct entries removed.
func (reg *ISRRegistry) RevalidateTag(tags ...string) int {
	if reg == nil || len(tags) == 0 {
		return 0
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	removed := 0
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		keys := reg.tagIndex[tag]
		if len(keys) == 0 {
			continue
		}
		toRemove := make([]string, 0, len(keys))
		for k := range keys {
			toRemove = append(toRemove, k)
		}
		for _, k := range toRemove {
			if entry, ok := reg.entries[k]; ok {
				reg.removeEntryLocked(entry)
				removed++
			}
		}
	}
	return removed
}

// RevalidatePath removes all cached ISR entries matching path (by URL path,
// canonical path+query key, or registered route pattern) and reports whether
// any entry was removed.
func (reg *ISRRegistry) RevalidatePath(path string) bool {
	if reg == nil || path == "" {
		return false
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	removed := false
	for _, entry := range reg.entries {
		if entry.path == path || entry.key == path || entry.pattern == path {
			reg.removeEntryLocked(entry)
			removed = true
		}
	}
	return removed
}

// Handler returns an http.Handler serving all registered ISR routes.
func (reg *ISRRegistry) Handler() http.Handler {
	if reg == nil {
		return http.NotFoundHandler()
	}
	return reg.mux
}

func (reg *ISRRegistry) clockNow() time.Time {
	if reg.now != nil {
		return reg.now()
	}
	return time.Now()
}

func (reg *ISRRegistry) serveRoute(w http.ResponseWriter, r *http.Request, route *isrRoute) {
	isHead := r.Method == http.MethodHead
	if r.Method != http.MethodGet && !isHead {
		reg.serveBypass(w, r, route, isHead)
		return
	}
	if !route.cfg.allowCookies && hasAuthOrCookieHeaders(r) {
		reg.serveBypass(w, r, route, isHead)
		return
	}

	key := canonicalRouteURI(r)
	entry, state, shouldRefresh := reg.lookup(key, route.cfg.swr)
	switch state {
	case routeCacheHit:
		writeISRResponse(w, isHead, "HIT", entry.body)
		return
	case routeCacheStale:
		if shouldRefresh {
			reg.startBackgroundRebuild(r, key, route, entry)
		}
		writeISRResponse(w, isHead, "STALE", entry.body)
		return
	}

	body, err := renderISRHTML(r.Context(), r, route.render)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	reg.store(key, canonicalRoutePath(r), route.pattern, body, route.cfg)
	writeISRResponse(w, isHead, "MISS", body)
}

func (reg *ISRRegistry) serveBypass(w http.ResponseWriter, r *http.Request, route *isrRoute, isHead bool) {
	body, err := renderISRHTML(r.Context(), r, route.render)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeISRResponse(w, isHead, "BYPASS", body)
}

func (reg *ISRRegistry) lookup(key string, swr time.Duration) (entry *isrEntry, state routeCacheLookupState, shouldRefresh bool) {
	now := reg.clockNow()
	reg.mu.Lock()
	defer reg.mu.Unlock()

	existing, ok := reg.entries[key]
	if !ok {
		return nil, routeCacheMiss, false
	}
	if now.Before(existing.freshUntil) {
		return existing, routeCacheHit, false
	}
	if swr > 0 && now.Before(existing.staleUntil) {
		if _, busy := reg.refreshing[key]; !busy {
			reg.refreshing[key] = struct{}{}
			shouldRefresh = true
		}
		return existing, routeCacheStale, shouldRefresh
	}
	reg.removeEntryLocked(existing)
	return nil, routeCacheMiss, false
}

func (reg *ISRRegistry) startBackgroundRebuild(origReq *http.Request, key string, route *isrRoute, staleEntry *isrEntry) {
	bgReq := origReq.Clone(context.Background())
	bgReq.Method = http.MethodGet
	path := canonicalRoutePath(origReq)

	go func() {
		defer func() {
			_ = recover()
			reg.mu.Lock()
			delete(reg.refreshing, key)
			reg.mu.Unlock()
		}()

		body, err := renderISRHTML(bgReq.Context(), bgReq, route.render)
		if err != nil {
			return
		}
		reg.storeIfStillMatching(staleEntry, key, path, route.pattern, body, route.cfg)
	}()
}

func (reg *ISRRegistry) store(key, path, pattern string, body []byte, cfg isrConfig) {
	now := reg.clockNow()
	entry := newISREntry(key, path, pattern, body, cfg, now)

	reg.mu.Lock()
	defer reg.mu.Unlock()
	if existing, ok := reg.entries[key]; ok {
		reg.removeEntryLocked(existing)
	}
	reg.insertEntryLocked(entry)
}

func (reg *ISRRegistry) storeIfStillMatching(expected *isrEntry, key, path, pattern string, body []byte, cfg isrConfig) {
	now := reg.clockNow()
	entry := newISREntry(key, path, pattern, body, cfg, now)

	reg.mu.Lock()
	defer reg.mu.Unlock()
	// Do not resurrect an entry invalidated or replaced while rebuilding.
	if current, ok := reg.entries[key]; !ok || current != expected {
		return
	}
	reg.removeEntryLocked(expected)
	reg.insertEntryLocked(entry)
}

func newISREntry(key, path, pattern string, body []byte, cfg isrConfig, now time.Time) *isrEntry {
	ttl := cfg.revalidate
	if ttl <= 0 {
		ttl = defaultISRRevalidate
	}
	freshUntil := now.Add(ttl)
	staleUntil := freshUntil
	if cfg.swr > 0 {
		staleUntil = freshUntil.Add(cfg.swr)
	}
	var tagSet map[string]struct{}
	if len(cfg.tags) > 0 {
		tagSet = make(map[string]struct{}, len(cfg.tags))
		for _, t := range cfg.tags {
			tagSet[t] = struct{}{}
		}
	}
	return &isrEntry{
		key:        key,
		path:       path,
		pattern:    pattern,
		body:       body,
		tags:       tagSet,
		freshUntil: freshUntil,
		staleUntil: staleUntil,
	}
}

func (reg *ISRRegistry) insertEntryLocked(entry *isrEntry) {
	reg.entries[entry.key] = entry
	for tag := range entry.tags {
		keys := reg.tagIndex[tag]
		if keys == nil {
			keys = make(map[string]struct{}, 4)
			reg.tagIndex[tag] = keys
		}
		keys[entry.key] = struct{}{}
	}
}

func (reg *ISRRegistry) removeEntryLocked(entry *isrEntry) {
	if entry == nil {
		return
	}
	delete(reg.entries, entry.key)
	for tag := range entry.tags {
		if keys, ok := reg.tagIndex[tag]; ok {
			delete(keys, entry.key)
			if len(keys) == 0 {
				delete(reg.tagIndex, tag)
			}
		}
	}
}

func hasAuthOrCookieHeaders(r *http.Request) bool {
	return len(r.Header.Values("Authorization")) > 0 || len(r.Header.Values("Cookie")) > 0
}

func renderISRHTML(ctx context.Context, r *http.Request, render func(context.Context, *http.Request) (h.Node, error)) ([]byte, error) {
	node, err := render(ctx, r)
	if err != nil {
		return nil, err
	}
	htmlOut := RenderNodeSSR(ctx, node, nil, nil, nil)
	return []byte(htmlOut), nil
}

func writeISRResponse(w http.ResponseWriter, isHead bool, status string, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set(headerFWCache, status)
	w.WriteHeader(http.StatusOK)
	if !isHead && len(body) > 0 {
		_, _ = w.Write(body)
	}
}
