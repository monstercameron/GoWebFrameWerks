//go:build !js || !wasm

package app

import (
	"net/http"
	"strings"
	"time"
)

func (c *RouteCache) store(
	key, path, requestURI string,
	header http.Header,
	body []byte,
	hasBody bool,
	noncePlaceholders []string,
	varyHeaders []varyHeaderSnapshot,
	tags map[string]struct{},
	policy encodingPolicy,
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
		policy:            policy,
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
	policy encodingPolicy,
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
		policy:            policy,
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
