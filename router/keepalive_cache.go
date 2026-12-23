package router

import (
	"context"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const defaultKeepAliveMax = 5

// KeepAliveCacheConfig configures cross-route KeepAlive view caching and LRU eviction.
type KeepAliveCacheConfig struct {
	Include []string
	Exclude []string
	Max     int
}

// KeepAliveCacheOption configures a KeepAliveCache.
type KeepAliveCacheOption func(*KeepAliveCacheConfig)

// KeepAliveInclude restricts cross-route caching to route patterns matching any
// of patterns. Supports exact route patterns, segment-boundary prefixes, and
// glob wildcards (*, **, ?).
func KeepAliveInclude(patterns ...string) KeepAliveCacheOption {
	return func(c *KeepAliveCacheConfig) {
		for _, p := range patterns {
			if p = strings.TrimSpace(p); p != "" {
				c.Include = append(c.Include, p)
			}
		}
	}
}

// KeepAliveExclude prevents route patterns matching any of patterns from being
// cached. Exclude always takes precedence over Include and per-route KeepAlive().
func KeepAliveExclude(patterns ...string) KeepAliveCacheOption {
	return func(c *KeepAliveCacheConfig) {
		for _, p := range patterns {
			if p = strings.TrimSpace(p); p != "" {
				c.Exclude = append(c.Exclude, p)
			}
		}
	}
}

// KeepAliveMax sets the maximum number of inactive routes retained in the LRU
// cache before evicting and disposing the least-recently-used route's *rx.Owner.
// Values <= 0 fall back to the default (5).
func KeepAliveMax(n int) KeepAliveCacheOption {
	return func(c *KeepAliveCacheConfig) {
		c.Max = n
	}
}

// KeepAliveCache holds cross-route KeepAlive matching rules and tracks per-Context
// LRU recency order for inactive cached route entries.
type KeepAliveCache struct {
	mu    sync.Mutex
	cfg   KeepAliveCacheConfig
	byCtx map[*Context][]string // LRU (index 0) -> MRU (len-1) of inactive patterns
}

// NewKeepAliveCache constructs a KeepAliveCache configured with opts.
func NewKeepAliveCache(opts ...KeepAliveCacheOption) *KeepAliveCache {
	cfg := KeepAliveCacheConfig{
		Max: defaultKeepAliveMax,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.Max <= 0 {
		cfg.Max = defaultKeepAliveMax
	}
	return &KeepAliveCache{
		cfg: cfg,
	}
}

// keepAliveHandler decouples Mux/Context from KeepAliveCache, keepAliveEntry,
// and path.Match so apps that never call KeepAlive or WithKeepAliveCache
// dead-code-eliminate all KeepAlive code and type descriptors in Wasm builds.
type keepAliveHandler interface {
	shouldKeepAlive(m *Mux, route *compiledRoute) bool
	tryReuse(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, myID uint64, activeKeepAlivePattern string, navCtx context.Context, navStart time.Time) bool
	commitNavLocked(c *Context, res *MatchResult, pageOwner *rx.Owner, lc lifecycleController, node h.Node, renderErr error, prevOwner *rx.Owner, prevLC lifecycleController, layoutsDiverged bool) (bool, func())
	commitMatch(c *Context, res *MatchResult, po *rx.Owner, lc lifecycleController)
	disposeLocked(c *Context, activeOwner *rx.Owner, activeLC lifecycleController) func()
}

type keepAliveRuntime struct{}

func defaultKeepAliveHandler() keepAliveHandler {
	return keepAliveRuntime{}
}

func (keepAliveRuntime) shouldKeepAlive(m *Mux, route *compiledRoute) bool {
	return m.shouldKeepAlive(route)
}

func (keepAliveRuntime) tryReuse(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, myID uint64, activeKeepAlivePattern string, navCtx context.Context, navStart time.Time) bool {
	return kaTryReuse(c, targetPath, targetQuery, targetHash, cfg, myID, activeKeepAlivePattern, navCtx, navStart)
}

func (keepAliveRuntime) commitNavLocked(c *Context, res *MatchResult, pageOwner *rx.Owner, lc lifecycleController, node h.Node, renderErr error, prevOwner *rx.Owner, prevLC lifecycleController, layoutsDiverged bool) (bool, func()) {
	return kaCommitNavLocked(c, res, pageOwner, lc, node, renderErr, prevOwner, prevLC, layoutsDiverged)
}

func (keepAliveRuntime) commitMatch(c *Context, res *MatchResult, po *rx.Owner, lc lifecycleController) {
	kaCommitMatch(c, res, po, lc)
}

func (keepAliveRuntime) disposeLocked(c *Context, activeOwner *rx.Owner, activeLC lifecycleController) func() {
	return kaDisposeLocked(c, activeOwner, activeLC)
}

func (c *Context) kaEntriesLocked() map[string]*keepAliveEntry {
	m, _ := c.keepAliveCache.(map[string]*keepAliveEntry)
	return m
}

func (c *Context) ensureKAEntriesLocked() map[string]*keepAliveEntry {
	m, ok := c.keepAliveCache.(map[string]*keepAliveEntry)
	if !ok || m == nil {
		m = make(map[string]*keepAliveEntry)
		c.keepAliveCache = m
	}
	return m
}

// WithKeepAliveCache enables cross-route KeepAlive view caching with LRU eviction
// on a Mux. Matched routes are deactivated (without disposing their *rx.Owner)
// when navigated away from, restored without re-running their page constructor
// when revisited, and evicted/disposed in LRU order once inactive entries exceed Max.
// With no KeepAliveInclude, parameterised routes are cached only when registered with
// KeepAlive(); name them in KeepAliveInclude to cache them by pattern.
func WithKeepAliveCache(opts ...KeepAliveCacheOption) MuxOption {
	cache := NewKeepAliveCache(opts...)
	return muxOptionFn(func(c *muxConfig) {
		c.keepAliveCache = cache
		c.keepAliveOps = defaultKeepAliveHandler()
	})
}

func kaDisposeLocked(c *Context, activeOwner *rx.Owner, activeLC lifecycleController) func() {
	c.keepAlivePattern = ""
	cache := c.kaEntriesLocked()
	c.keepAliveCache = nil
	kaCache := c.mux.keepAliveCache()
	if kaCache == nil && len(cache) == 0 {
		return nil
	}
	return func() {
		if kaCache != nil {
			kaCache.clearCtx(c)
		}
		for _, entry := range cache {
			if entry == nil {
				continue
			}
			if entry.lc != nil && entry.lc != activeLC {
				entry.lc.deactivate()
				entry.lc.clear()
			}
			if entry.owner != nil && entry.owner != activeOwner {
				entry.owner.Dispose()
			}
		}
	}
}

func kaCommitMatch(c *Context, res *MatchResult, po *rx.Owner, lc lifecycleController) {
	if po != nil || lc != nil {
		if lc == nil && res.KeepAlive && !res.Denied && !res.NotFound && po != nil {
			lc = newRouteLifecycle(po, true)
			res.lifecycle = lc
		}
		c.mu.Lock()
		prevOwner := c.activePageOwner
		prevLC := c.activeLifecycle
		prevPattern := c.keepAlivePattern
		var prevKeepAlive bool
		if prevLC != nil && prevLC.isKeepAlive() && prevPattern != "" && prevOwner != nil && !prevOwner.Disposed() {
			if e := c.kaEntriesLocked()[prevPattern]; e != nil && e.owner == prevOwner {
				prevKeepAlive = true
			}
		}
		if po != nil {
			c.activePageOwner = po
		}
		if lc != nil {
			c.activeLifecycle = lc
		}
		if res.KeepAlive && !res.Denied && !res.NotFound && res.Location.Pattern != "" {
			c.keepAlivePattern = res.Location.Pattern
			if lc != nil {
				lc.setKeepAlive(true)
			}
			if po != nil {
				entryNode := res.node
				if res.innerNode != nil {
					entryNode = res.innerNode
				} else if res.slotNode != nil {
					entryNode = res.slotNode
				}
				var domOwner *rx.Owner
				if len(res.layoutIDs) == 0 {
					if res.mountOwner != nil {
						domOwner = res.mountOwner
					} else {
						domOwner = po.NewChild()
						res.mountOwner = domOwner
					}
				}
				c.ensureKAEntriesLocked()[res.Location.Pattern] = &keepAliveEntry{
					pattern:   res.Location.Pattern,
					owner:     po,
					domOwner:  domOwner,
					node:      entryNode,
					layoutIDs: res.layoutIDs,
					lc:        lc,
				}
			}
		} else {
			c.keepAlivePattern = ""
			if lc != nil {
				lc.setKeepAlive(false)
			}
		}
		c.mu.Unlock()
		if prevLC != nil && prevLC != lc {
			prevLC.deactivate()
			if !prevKeepAlive {
				prevLC.clear()
			}
		}
		if prevOwner != nil && prevOwner != po && !prevKeepAlive {
			prevOwner.Dispose()
		}
		return
	}
	c.mu.Lock()
	if res.KeepAlive && !res.Denied && !res.NotFound {
		c.keepAlivePattern = res.Location.Pattern
	} else {
		c.keepAlivePattern = ""
	}
	c.mu.Unlock()
}

func kaCommitNavLocked(c *Context, res *MatchResult, pageOwner *rx.Owner, lc lifecycleController, node h.Node, renderErr error, prevOwner *rx.Owner, prevLC lifecycleController, layoutsDiverged bool) (bool, func()) {
	kaCache := c.mux.keepAliveCache()
	prevPattern := c.keepAlivePattern
	var prevKeepAlive bool
	var prevKADomOwner *rx.Owner
	if prevLC != nil && prevLC.isKeepAlive() && prevPattern != "" && prevOwner != nil && !prevOwner.Disposed() {
		if e := c.kaEntriesLocked()[prevPattern]; e != nil && e.owner == prevOwner {
			prevKeepAlive = true
			if layoutsDiverged && c.persistLayouts && len(e.layoutIDs) > 0 && commonLayoutPrefix(c.activeLayouts, e.layoutIDs) < len(e.layoutIDs) {
				prevKeepAlive = false
				delete(c.kaEntriesLocked(), prevPattern)
				if kaCache != nil {
					kaCache.remove(c, prevPattern)
				}
			} else if e.domOwner != nil {
				prevKADomOwner = e.domOwner
				e.domOwner = nil
			}
		}
	}
	if res.KeepAlive && !res.Denied && !res.NotFound && renderErr == nil && res.Location.Pattern != "" {
		if lc == nil {
			lc = newRouteLifecycle(pageOwner, true)
			c.activeLifecycle = lc
			res.lifecycle = lc
		} else {
			lc.setKeepAlive(true)
		}
		c.keepAlivePattern = res.Location.Pattern
		// Always cache the unwrapped leaf page node so reusing it inside an
		// active layout outlet never double-wraps the layout shell.
		entryNode := node
		if res.innerNode != nil {
			entryNode = res.innerNode
		} else if res.slotNode != nil {
			entryNode = res.slotNode
		}
		var domOwner *rx.Owner
		if len(res.layoutIDs) == 0 && pageOwner != nil {
			if res.mountOwner != nil {
				domOwner = res.mountOwner
			} else {
				domOwner = pageOwner.NewChild()
				res.mountOwner = domOwner
			}
		}
		c.ensureKAEntriesLocked()[res.Location.Pattern] = &keepAliveEntry{
			pattern:   res.Location.Pattern,
			owner:     pageOwner,
			domOwner:  domOwner,
			node:      entryNode,
			layoutIDs: res.layoutIDs,
			lc:        lc,
		}
		if kaCache != nil {
			kaCache.remove(c, res.Location.Pattern)
		}
	} else {
		if lc != nil {
			lc.setKeepAlive(false)
		}
		c.keepAlivePattern = ""
	}
	var evictedEntries []*keepAliveEntry
	if layoutsDiverged && c.persistLayouts {
		entries := c.kaEntriesLocked()
		for pat, ee := range entries {
			if ee == nil || ee.owner == pageOwner || (ee.owner == prevOwner && prevKeepAlive) {
				continue
			}
			if len(ee.layoutIDs) > 0 && commonLayoutPrefix(c.activeLayouts, ee.layoutIDs) < len(ee.layoutIDs) {
				evictedEntries = append(evictedEntries, ee)
				delete(entries, pat)
				if kaCache != nil {
					kaCache.remove(c, pat)
				}
			}
		}
	}
	if kaCache != nil && prevKeepAlive && prevPattern != c.keepAlivePattern {
		entries := c.kaEntriesLocked()
		for _, ep := range kaCache.pushInactive(c, prevPattern) {
			if ee := entries[ep]; ee != nil && ee.owner != pageOwner && ee.owner != prevOwner {
				evictedEntries = append(evictedEntries, ee)
				delete(entries, ep)
			}
		}
	}
	if len(evictedEntries) == 0 && prevKADomOwner == nil {
		return prevKeepAlive, nil
	}
	return prevKeepAlive, func() {
		if prevKADomOwner != nil {
			prevKADomOwner.Dispose()
		}
		for _, ee := range evictedEntries {
			if ee.lc != nil {
				ee.lc.deactivate()
				ee.lc.clear()
			}
			if ee.owner != nil {
				ee.owner.Dispose()
			}
		}
	}
}

func kaTryReuse(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, myID uint64, activeKeepAlivePattern string, navCtx context.Context, navStart time.Time) bool {
	kaCache := c.mux.keepAliveCache()
	route, params := c.mux.root.match(targetPath)
	var cachedEntry *keepAliveEntry
	if route != nil && c.mux.shouldKeepAlive(route) && route.pattern.raw != "" {
		c.mu.Lock()
		if e := c.kaEntriesLocked()[route.pattern.raw]; e != nil && e.owner != nil && !e.owner.Disposed() {
			cachedEntry = e
		}
		c.mu.Unlock()
	}
	if cachedEntry == nil {
		return false
	}
	nextLoc := Location{
		Path:     targetPath,
		RawQuery: targetQuery,
		Hash:     targetHash,
		Pattern:  route.pattern.raw,
		Params:   params,
	}
	keepAliveAllowed := true
	if len(route.guards) > 0 {
		guardRC := c.newRequestScope(nextLoc)
		guardRC.setArrival(cfg.arrival())
		guardCtx := WithContext(navCtx, guardRC)
		for _, g := range route.guards {
			if g == nil {
				continue
			}
			if g(guardCtx, guardRC).Action != GuardAllow {
				keepAliveAllowed = false
				break
			}
		}
	}
	if !keepAliveAllowed {
		var evictNow bool
		c.mu.Lock()
		entries := c.kaEntriesLocked()
		if curCached := entries[route.pattern.raw]; curCached == cachedEntry {
			delete(entries, route.pattern.raw)
		}
		evictNow = c.activePageOwner != cachedEntry.owner
		c.mu.Unlock()
		if kaCache != nil {
			kaCache.remove(c, route.pattern.raw)
		}
		if evictNow {
			if cachedEntry.lc != nil {
				cachedEntry.lc.deactivate()
				cachedEntry.lc.clear()
			}
			cachedEntry.owner.Dispose()
		}
		return false
	}
	var staleLayout bool
	c.mu.Lock()
	if len(cachedEntry.layoutIDs) > 0 && c.persistLayouts {
		if commonLayoutPrefix(c.activeLayouts, cachedEntry.layoutIDs) < len(cachedEntry.layoutIDs) {
			staleLayout = true
			if curCached := c.kaEntriesLocked()[route.pattern.raw]; curCached == cachedEntry {
				delete(c.kaEntriesLocked(), route.pattern.raw)
			}
		}
	}
	c.mu.Unlock()
	if staleLayout {
		if kaCache != nil {
			kaCache.remove(c, route.pattern.raw)
		}
		if cachedEntry.lc != nil {
			cachedEntry.lc.deactivate()
			cachedEntry.lc.clear()
		}
		cachedEntry.owner.Dispose()
		return false
	}

	c.mu.Lock()
	stale := c.disposed || c.navID != myID || navCtx.Err() != nil
	if stale {
		c.mu.Unlock()
		return true
	}
	prevOwner := c.activePageOwner
	prevDOMOwner := c.activeDOMOwner
	prevLC := c.activeLifecycle
	prevPattern := c.keepAlivePattern
	isSamePattern := (prevLC == cachedEntry.lc) || (activeKeepAlivePattern == route.pattern.raw && prevOwner == cachedEntry.owner)
	entries := c.kaEntriesLocked()
	var modalCleanup, modalSignals func()
	if !isSamePattern && c.modal != nil {
		modalCleanup, modalSignals = c.modal.leaveLocked(c, cachedEntry.owner, cachedEntry.lc, prevOwner, prevLC)
	}
	var slotFrame *layoutFrame
	var sharedDepth int
	var divergingLayouts []layoutFrame
	if !isSamePattern && c.persistLayouts {
		sharedDepth = commonLayoutPrefix(c.activeLayouts, cachedEntry.layoutIDs)
		if sharedDepth < len(c.activeLayouts) {
			divergingLayouts = append([]layoutFrame(nil), c.activeLayouts[sharedDepth:]...)
			if sharedDepth == 0 {
				c.activeLayouts = nil
			} else {
				c.activeLayouts = c.activeLayouts[:sharedDepth]
			}
		}
		if sharedDepth > 0 && sharedDepth <= len(c.activeLayouts) {
			slotFrame = &c.activeLayouts[sharedDepth-1]
		}
	}
	var prevKeepAlive bool
	var prevKADomOwner *rx.Owner
	if !isSamePattern && prevLC != nil && prevLC.isKeepAlive() && prevPattern != "" && prevOwner != nil && !prevOwner.Disposed() {
		if e := entries[prevPattern]; e != nil && e.owner == prevOwner {
			prevKeepAlive = true
			if len(divergingLayouts) > 0 && c.persistLayouts && len(e.layoutIDs) > 0 && commonLayoutPrefix(c.activeLayouts, e.layoutIDs) < len(e.layoutIDs) {
				prevKeepAlive = false
				delete(entries, prevPattern)
				if kaCache != nil {
					kaCache.remove(c, prevPattern)
				}
			} else if e.domOwner != nil {
				prevKADomOwner = e.domOwner
				e.domOwner = nil
			}
		}
	}
	var nextKADomOwner *rx.Owner
	if !isSamePattern && len(cachedEntry.layoutIDs) == 0 && cachedEntry.owner != nil && !cachedEntry.owner.Disposed() {
		if cachedEntry.domOwner != nil {
			if prevKADomOwner == nil {
				prevKADomOwner = cachedEntry.domOwner
			}
		}
		nextKADomOwner = cachedEntry.owner.NewChild()
		cachedEntry.domOwner = nextKADomOwner
	}
	c.activePageOwner = cachedEntry.owner
	if !isSamePattern {
		c.activeDOMOwner = nextKADomOwner
	}
	c.activeLifecycle = cachedEntry.lc
	c.activeNode = cachedEntry.node
	if sharedDepth == 0 && !isSamePattern {
		c.activeRootNode = cachedEntry.node
	}
	c.keepAlivePattern = cachedEntry.pattern
	c.pendingHeld = nil
	c.pendingHeldPath = ""
	c.pendingHeldOwner = nil
	reval := c.revalidator
	if cachedEntry.lc != nil && !isSamePattern {
		reval = cachedEntry.lc.getRevalidator()
		c.revalidator = reval
	}
	var evictedEntries []*keepAliveEntry
	if len(divergingLayouts) > 0 && c.persistLayouts {
		for pat, ee := range entries {
			if ee == nil || ee.owner == cachedEntry.owner || (ee.owner == prevOwner && prevKeepAlive) {
				continue
			}
			if len(ee.layoutIDs) > 0 && commonLayoutPrefix(c.activeLayouts, ee.layoutIDs) < len(ee.layoutIDs) {
				evictedEntries = append(evictedEntries, ee)
				delete(entries, pat)
				if kaCache != nil {
					kaCache.remove(c, pat)
				}
			}
		}
	}
	if kaCache != nil {
		if !isSamePattern {
			kaCache.remove(c, cachedEntry.pattern)
			if prevKeepAlive && prevPattern != cachedEntry.pattern {
				for _, ep := range kaCache.pushInactive(c, prevPattern) {
					if ee := entries[ep]; ee != nil && ee.owner != cachedEntry.owner && ee.owner != prevOwner {
						evictedEntries = append(evictedEntries, ee)
						delete(entries, ep)
					}
				}
			}
		}
	}
	hc := c.history
	c.mu.Unlock()

	c.navigatingSig.Set(false)
	if !isSamePattern {
		if modalCleanup != nil {
			modalCleanup()
		}
		if prevKADomOwner != nil {
			prevKADomOwner.Dispose()
		}
		if prevDOMOwner != nil && prevDOMOwner != prevKADomOwner && prevDOMOwner != nextKADomOwner {
			prevDOMOwner.Dispose()
		}
		if prevLC != nil && prevLC != cachedEntry.lc {
			prevLC.deactivate()
			if !prevKeepAlive {
				prevLC.clear()
			}
		}
		if !prevKeepAlive && prevOwner != nil && prevOwner != cachedEntry.owner {
			prevOwner.Dispose()
		}
		disposeLayoutFrames(divergingLayouts)
	}
	for _, ee := range evictedEntries {
		if ee.lc != nil {
			ee.lc.deactivate()
			ee.lc.clear()
		}
		if ee.owner != nil {
			ee.owner.Dispose()
		}
	}
	// Save scroll BEFORE arrive/setLocation so a synchronous h.Key outlet swap on a
	// KeepAlive route cannot replace the old page DOM before scrollY is read.
	if hc != nil && !cfg.fromHistory {
		hc.saveScrollBeforeSwap()
		cfg.scrollSaved = true
	}
	c.setArrival(cfg.arrival())
	c.arrive(nil, nextLoc, modalSignals, cachedEntry.owner)
	if hc != nil {
		var commitNode h.Node
		if !isSamePattern {
			commitNode = cachedEntry.node
		}
		kaRes := &MatchResult{
			Location:          nextLoc,
			Page:              route.page,
			Layouts:           route.layouts,
			layoutIDs:         route.layoutIDs,
			sharedLayoutDepth: sharedDepth,
			slotFrame:         slotFrame,
			KeepAlive:         true,
			Status:            200,
			Context:           c,
			pageOwner:         cachedEntry.owner,
			mountOwner:        nextKADomOwner,
			lifecycle:         cachedEntry.lc,
		}
		if slotFrame != nil && !isSamePattern {
			kaRes.slotNode = cachedEntry.node
		}
		hc.commit(nextLoc, kaRes, commitNode, cfg)
	}
	if !isSamePattern && cachedEntry.lc != nil {
		cachedEntry.lc.activate()
	}
	if reval != nil {
		_ = reval(WithContext(navCtx, c))
	}
	c.mu.Lock()
	if c.navID == myID {
		c.navCancel = nil
	}
	c.mu.Unlock()
	c.recordRawNav(targetPath, int64(time.Now().Sub(navStart)), 0, 0, true, true)
	return true
}

// Max returns the maximum number of inactive cached routes retained before LRU eviction.
func (k *KeepAliveCache) Max() int {
	if k == nil || k.cfg.Max <= 0 {
		return defaultKeepAliveMax
	}
	return k.cfg.Max
}

// Matches reports whether routePattern should be cached according to Exclude and Include rules.
// Exclude always takes precedence over Include. When Include is empty, all non-excluded
// static route patterns match; parameterised patterns match only when Include names them
// (or the route is registered with KeepAlive), because their page reads params once per
// mount and a cached page would show the first param value for every later one.
func (k *KeepAliveCache) Matches(routePattern string) bool {
	if k == nil || routePattern == "" {
		return false
	}
	if k.isExcluded(routePattern) {
		return false
	}
	if len(k.cfg.Include) == 0 {
		// "{$}" marks the exact root, not a parameter.
		return !strings.ContainsRune(strings.TrimSuffix(routePattern, "{$}"), '{')
	}
	for _, pat := range k.cfg.Include {
		if matchKeepAlivePattern(pat, routePattern) {
			return true
		}
	}
	return false
}

func (k *KeepAliveCache) isExcluded(routePattern string) bool {
	if k == nil || routePattern == "" {
		return false
	}
	for _, pat := range k.cfg.Exclude {
		if matchKeepAlivePattern(pat, routePattern) {
			return true
		}
	}
	return false
}

func (k *KeepAliveCache) remove(ctx *Context, pattern string) {
	if k == nil || ctx == nil || pattern == "" {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	list := k.byCtx[ctx]
	for i, p := range list {
		if p == pattern {
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(k.byCtx, ctx)
			} else {
				k.byCtx[ctx] = list
			}
			return
		}
	}
}

func (k *KeepAliveCache) pushInactive(ctx *Context, pattern string) []string {
	if k == nil || ctx == nil || pattern == "" {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.byCtx == nil {
		k.byCtx = make(map[*Context][]string)
	}
	list := k.byCtx[ctx]
	for i, p := range list {
		if p == pattern {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	list = append(list, pattern)

	maxN := k.Max()
	var evicted []string
	if len(list) > maxN {
		overflow := len(list) - maxN
		evicted = make([]string, overflow)
		copy(evicted, list[:overflow])
		list = append([]string(nil), list[overflow:]...)
	}
	k.byCtx[ctx] = list
	return evicted
}

func (k *KeepAliveCache) clearCtx(ctx *Context) {
	if k == nil || ctx == nil {
		return
	}
	k.mu.Lock()
	delete(k.byCtx, ctx)
	k.mu.Unlock()
}

func (m *Mux) keepAliveCache() *KeepAliveCache {
	if m == nil || m.root == nil {
		return nil
	}
	kc, _ := m.root.cfg.keepAliveCache.(*KeepAliveCache)
	return kc
}

func (m *Mux) shouldKeepAlive(route *compiledRoute) bool {
	if route == nil || route.pattern.raw == "" {
		return false
	}
	if cache := m.keepAliveCache(); cache != nil {
		if cache.isExcluded(route.pattern.raw) {
			return false
		}
		if cache.Matches(route.pattern.raw) {
			return true
		}
	}
	return route.keepAlive
}

func normalizeKeepAlivePattern(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" || p == "/{$}" {
		return p
	}
	if strings.HasSuffix(p, "/**") || strings.HasSuffix(p, "/*") || strings.HasSuffix(p, "/") {
		return p
	}
	return trimTrailingSlashes(p)
}

func matchKeepAlivePattern(pat, routePattern string) bool {
	pat = normalizeKeepAlivePattern(pat)
	routePattern = normalizeKeepAlivePattern(routePattern)
	if pat == "" || routePattern == "" {
		return false
	}
	if pat == routePattern {
		return true
	}
	if pat == "/" {
		return routePattern == "/{$}"
	}
	if pat == "/{$}" {
		return routePattern == "/"
	}
	if strings.HasSuffix(pat, "/**") {
		base := trimTrailingSlashes(strings.TrimSuffix(pat, "/**"))
		if base == "" || base == "/" {
			return true
		}
		return routePattern == base || strings.HasPrefix(routePattern, base+"/")
	}
	if strings.HasSuffix(pat, "/*") {
		base := trimTrailingSlashes(strings.TrimSuffix(pat, "/*"))
		if base == "" || base == "/" {
			return true
		}
		return routePattern == base || strings.HasPrefix(routePattern, base+"/")
	}
	if strings.HasSuffix(pat, "/") {
		base := trimTrailingSlashes(pat)
		if base == "" || base == "/" {
			return true
		}
		return routePattern == base || strings.HasPrefix(routePattern, base+"/")
	}
	if strings.ContainsAny(pat, "*?[") {
		return matchGlob(pat, routePattern)
	}
	return routePattern == pat || strings.HasPrefix(routePattern, pat+"/")
}

func matchGlob(pat, str string) bool {
	if strings.Contains(pat, "**") {
		return matchDoubleStar(pat, str)
	}
	ok, err := path.Match(pat, str)
	return err == nil && ok
}

func matchDoubleStar(pat, str string) bool {
	if pat == "**" {
		return true
	}
	idx := strings.Index(pat, "**")
	if idx < 0 {
		ok, err := path.Match(pat, str)
		return err == nil && ok
	}
	prefix := pat[:idx]
	rest := pat[idx+2:]
	if prefix != "" && !strings.HasPrefix(str, prefix) {
		return false
	}
	rem := str[len(prefix):]
	if rest == "" {
		return true
	}
	if strings.HasPrefix(rest, "/") && strings.HasSuffix(prefix, "/") {
		rest = rest[1:]
		if matchDoubleStar(rest, rem) {
			return true
		}
	}
	for i := 0; i <= len(rem); i++ {
		if matchDoubleStar(rest, rem[i:]) {
			return true
		}
	}
	return false
}
