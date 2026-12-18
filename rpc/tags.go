package rpc

import (
	"context"
	"strings"
)

func dedupNonEmptyStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// WithTags attaches one or more cache invalidation tags to a QueryDef.
// When the query executes or mounts as a Resource against a QueryCache, its tags
// are registered so QueryCache.InvalidateTag / InvalidateTags (and cross-tab
// invalidation when enabled) evict all matching queries together.
func WithTags(tags ...string) QueryOption {
	return queryOptFn(func(c *procConfig) {
		for _, tag := range tags {
			if s := strings.TrimSpace(tag); s != "" {
				c.tags = append(c.tags, s)
			}
		}
	})
}

// Tags returns a copy of the cache invalidation tags declared on q.
func (q *QueryDef[In, Out]) Tags() []string {
	if q == nil || q.m == nil || len(q.m.tags) == 0 {
		return nil
	}
	out := make([]string, len(q.m.tags))
	copy(out, q.m.tags)
	return out
}

// RegisterTags associates proc with one or more cache invalidation tags in c.
func (c *QueryCache) RegisterTags(proc string, tags ...string) {
	if c == nil || proc == "" || len(tags) == 0 {
		return
	}
	c.registerProcTags(proc, tags)
}

func (c *QueryCache) registerProcTags(proc string, tags []string) {
	if c == nil || proc == "" || len(tags) == 0 {
		return
	}
	c.mu.Lock()
	c.registerProcTagsLocked(proc, tags)
	c.mu.Unlock()
}

func (c *QueryCache) registerProcTagsLocked(proc string, tags []string) {
	if proc == "" || len(tags) == 0 {
		return
	}
	if c.tagProcs == nil {
		c.tagProcs = make(map[string]map[string]struct{})
	}
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		procs := c.tagProcs[tag]
		if procs == nil {
			procs = make(map[string]struct{})
			c.tagProcs[tag] = procs
		}
		procs[proc] = struct{}{}
	}
}

// InvalidateTag evicts all cached query entries associated with tag, triggers
// active Resources to refetch, and broadcasts the tag invalidation across tabs
// when EnableCrossTabInvalidation is configured on c.
func (c *QueryCache) InvalidateTag(tag string) {
	c.InvalidateTags(tag)
}

// InvalidateTags evicts all cached query entries associated with any of tags,
// triggers active Resources to refetch (at most once per procedure), and
// broadcasts the tag invalidation across tabs when EnableCrossTabInvalidation
// is configured on c.
func (c *QueryCache) InvalidateTags(tags ...string) {
	if c == nil {
		return
	}
	cleanTags := dedupNonEmptyStrings(tags)
	if len(cleanTags) == 0 {
		return
	}
	procs := c.invalidateTagsAndTargetsLocal(cleanTags, nil)
	broadcastTagInvalidation(c, cleanTags, procs)
}

// invalidateTagsAndTargetsLocal evicts all cached entries for every procedure
// associated with any of tags (plus any explicit target proc names) and notifies
// each matching procedure's invalidation listeners once.
func (c *QueryCache) invalidateTagsAndTargetsLocal(tags []string, targets []string) []string {
	if c == nil {
		return nil
	}
	procSet := make(map[string]struct{})
	var listeners []invalidationListener

	c.mu.Lock()
	for _, rawTag := range tags {
		tag := strings.TrimSpace(rawTag)
		if tag == "" {
			continue
		}
		for proc := range c.tagProcs[tag] {
			procSet[proc] = struct{}{}
		}
	}
	for _, target := range targets {
		if target == "" {
			continue
		}
		if proc, _, hasSep := strings.Cut(target, crossTabKeySep); hasSep {
			if proc != "" {
				procSet[proc] = struct{}{}
			}
		} else {
			procSet[target] = struct{}{}
		}
	}

	if len(procSet) > 0 {
		for k := range c.entries {
			if _, ok := procSet[k.proc]; ok {
				delete(c.entries, k)
			}
		}
		for proc := range procSet {
			if list := c.listeners[proc]; len(list) > 0 {
				listeners = append(listeners, list...)
			}
		}
	}
	c.mu.Unlock()

	for _, l := range listeners {
		if l.fn != nil {
			l.fn("")
		}
	}

	if len(procSet) == 0 {
		return nil
	}
	procs := make([]string, 0, len(procSet))
	for proc := range procSet {
		procs = append(procs, proc)
	}
	return procs
}

// InvalidateTag evicts all cached queries carrying tag in ctx's *QueryCache
// (and broadcasts across tabs if EnableCrossTabInvalidation is active).
func InvalidateTag(ctx context.Context, tag string) {
	if cache, ok := QueryCacheFromContext(ctx); ok && cache != nil {
		cache.InvalidateTag(tag)
	}
}

// InvalidateTags evicts all cached queries carrying any of tags in ctx's
// *QueryCache (and broadcasts across tabs if EnableCrossTabInvalidation is active).
func InvalidateTags(ctx context.Context, tags ...string) {
	if cache, ok := QueryCacheFromContext(ctx); ok && cache != nil {
		cache.InvalidateTags(tags...)
	}
}
