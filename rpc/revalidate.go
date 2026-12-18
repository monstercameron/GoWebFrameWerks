package rpc

import (
	"context"
	"strings"
	"sync"
)

// HeaderRevalidateTags is the HTTP response header emitted when a server RPC
// handler or form action calls Revalidate(ctx, tags...).
const HeaderRevalidateTags = "X-FW-Revalidate"

const maxRevalidateTagLen = 128

func sanitizeRevalidateTag(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRevalidateTagLen {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		isAlphaNum := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
		if !isAlphaNum && b != '.' && b != '_' && b != ':' && b != '-' {
			return "", false
		}
	}
	return s, true
}

func mergeSanitizedTags(groups ...[]string) []string {
	var total int
	for _, g := range groups {
		total += len(g)
	}
	if total == 0 {
		return nil
	}
	seen := make(map[string]struct{}, total)
	out := make([]string, 0, total)
	for _, g := range groups {
		for _, raw := range g {
			tag, ok := sanitizeRevalidateTag(raw)
			if !ok {
				continue
			}
			if _, dup := seen[tag]; dup {
				continue
			}
			seen[tag] = struct{}{}
			out = append(out, tag)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseRevalidateTagsHeader(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	return mergeSanitizedTags(parts)
}

type revalidateCollector struct {
	mu   sync.Mutex
	tags []string
	seen map[string]struct{}
}

func newRevalidateCollector() *revalidateCollector {
	return &revalidateCollector{
		seen: make(map[string]struct{}),
	}
}

func (c *revalidateCollector) add(raw []string) []string {
	if c == nil || len(raw) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = make(map[string]struct{})
	}
	for _, r := range raw {
		tag, ok := sanitizeRevalidateTag(r)
		if !ok {
			continue
		}
		if _, dup := c.seen[tag]; dup {
			continue
		}
		c.seen[tag] = struct{}{}
		c.tags = append(c.tags, tag)
	}
	if len(c.tags) == 0 {
		return nil
	}
	out := make([]string, len(c.tags))
	copy(out, c.tags)
	return out
}

func (c *revalidateCollector) list() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.tags) == 0 {
		return nil
	}
	out := make([]string, len(c.tags))
	copy(out, c.tags)
	return out
}

type revalidateCollectorKey struct{}

// WithRevalidateCollector attaches a mutable revalidation tag collector to ctx
// if one is not already present. Registry HTTP handlers and HandleForm handlers
// also emit collected tags automatically in the X-FW-Revalidate response header.
func WithRevalidateCollector(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(revalidateCollectorKey{}).(*revalidateCollector); ok {
		return ctx
	}
	return context.WithValue(ctx, revalidateCollectorKey{}, newRevalidateCollector())
}

// Revalidate records one or more cache invalidation tags on ctx so the RPC or
// form HTTP response emits X-FW-Revalidate: tag1,tag2 and connected clients
// automatically invalidate matching QueryCache entries.
//
// Invalid tags (outside [a-zA-Z0-9._:-]+) and duplicates are dropped silently.
func Revalidate(ctx context.Context, tags ...string) {
	if ctx == nil || len(tags) == 0 {
		return
	}
	clean := mergeSanitizedTags(tags)
	if len(clean) == 0 {
		return
	}
	if col, ok := ctx.Value(revalidateCollectorKey{}).(*revalidateCollector); ok && col != nil {
		clean = col.add(clean)
	}
	syncRevalidateHeader(ctx, clean)
}

// RevalidateTagsFromContext returns the deduplicated, sanitized list of tags
// recorded via Revalidate on ctx.
func RevalidateTagsFromContext(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	var fromCol []string
	if col, ok := ctx.Value(revalidateCollectorKey{}).(*revalidateCollector); ok && col != nil {
		fromCol = col.list()
	}
	fromSSR := readSSRRevalidateTags(ctx)
	return mergeSanitizedTags(fromCol, fromSSR)
}

// WithClientCache attaches cache to a Client so any RPC response carrying the
// X-FW-Revalidate header automatically calls cache.InvalidateTags(tags...).
func WithClientCache(cache *QueryCache) ClientOption {
	return func(c *clientConfig) {
		c.cache = cache
	}
}

func applyRevalidateHeader(ctx context.Context, raw string) {
	tags := parseRevalidateTagsHeader(raw)
	if len(tags) == 0 {
		return
	}
	var clientCache *QueryCache
	if c := clientFromCtx(ctx); c != nil {
		clientCache = c.cfg.cache
	}
	var ctxCache *QueryCache
	if cc, ok := QueryCacheFromContext(ctx); ok {
		ctxCache = cc
	}
	if clientCache != nil {
		clientCache.InvalidateTags(tags...)
	}
	if ctxCache != nil && ctxCache != clientCache {
		ctxCache.InvalidateTags(tags...)
	}
}
