package router

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type routerContextKey struct{}

// Context holds the active router location, reactive param/query signals,
// navigation methods, and loader/lifecycle state.
type Context struct {
	mu sync.Mutex

	mux           *Mux
	locSig        *rx.Signal[Location]
	navigatingSig *rx.Signal[bool]

	pathSignals     map[string]*rx.Signal[string]
	querySignals    map[string]*rx.Signal[string]
	queryAllSignals map[string]*rx.Signal[[]string]
	syncSignals     func(c *Context, old, next Location)

	leaveGuards []leaveGuardEntry
	nextLeaveID uint64
	checkLeave  func(c *Context, to Location) bool

	history           *historyController
	navID             uint64
	navCancel         context.CancelFunc
	disposed          bool
	activePageOwner   *rx.Owner
	activeLifecycle   lifecycleController
	activeNode        h.Node
	keepAlivePattern  string
	keepAliveCache    any
	revalidator       func(context.Context) error
	revalidatorID     uint64
	loadErr           error
	notFoundTriggered atomic.Bool

	rendering       bool
	renderOwner     *rx.Owner
	renderKeepAlive bool
	renderLC        lifecycleController

	navTiming     any
	rawNavs       []rawNavEntry
	onNavRecord   func()
	dataLoadNanos atomic.Int64
	prefetchHit   atomic.Bool
	inNavigate    atomic.Bool

	modal          modalController
	reqModalActive bool
	reqModalBgPath string

	bootCodec    rx.Codec
	bootData     map[string][]byte
	recordedBoot map[string][]byte

	live      *Context
	committed atomic.Bool
}

func (c *Context) target() *Context {
	if c != nil && c.live != nil {
		return c.live
	}
	return c
}

func (c *Context) newRequestScope(loc Location) *Context {
	root := c.target()
	return &Context{
		mux:           root.mux,
		locSig:        rx.NewEqual(cloneLocation(loc), locationEqual),
		navigatingSig: root.navigatingSig,
		live:          root,
	}
}

func (c *Context) markCommitted() {
	if c != nil {
		c.committed.Store(true)
	}
}

// CommitMatch commits a resolved MatchResult onto this Context, updating its
// live Location, active page owner, and route lifecycle hooks.
func (c *Context) CommitMatch(res *MatchResult) {
	if c == nil || res == nil {
		return
	}
	c = c.target()
	if res.Context != nil && res.Context != c {
		res.Context.markCommitted()
		res.Context = c
	}
	po := res.PageOwner()
	lc := res.lifecycle
	var kaOps keepAliveHandler
	if c.mux != nil && c.mux.root != nil {
		kaOps = c.mux.root.keepAliveOps
	}
	if kaOps != nil {
		kaOps.commitMatch(c, res, po, lc)
		lc = res.lifecycle
	} else if po != nil || lc != nil {
		c.mu.Lock()
		prevOwner := c.activePageOwner
		prevLC := c.activeLifecycle
		if po != nil {
			c.activePageOwner = po
		}
		if lc != nil {
			c.activeLifecycle = lc
		}
		c.mu.Unlock()
		if prevLC != nil && prevLC != lc {
			prevLC.deactivate()
			prevLC.clear()
		}
		if prevOwner != nil && prevOwner != po {
			prevOwner.Dispose()
		}
	}
	// Also preserve activeNode if CommitMatch is called for modal backgrounds.
	if res.node != nil {
		c.mu.Lock()
		c.activeNode = res.node
		c.mu.Unlock()
	}
	c.setLocation(res.Location)
	if lc != nil {
		lc.activate()
	}
}

// NewContext creates a new router *Context bound to mux and initial Location.
func NewContext(mux *Mux, initial Location) *Context {
	if initial.Path == "" {
		initial.Path = "/"
	} else {
		initial.Path = normalizePath(initial.Path)
	}
	return &Context{
		mux:           mux,
		locSig:        rx.NewEqual(cloneLocation(initial), locationEqual),
		navigatingSig: rx.New(false),
	}
}

// WithContext returns a derived context carrying rc for From(ctx).
func WithContext(ctx context.Context, rc *Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, routerContextKey{}, rc)
}

// From retrieves the active *router.Context from ctx, or nil if none is bound.
func From(ctx context.Context) *Context {
	if ctx == nil {
		return nil
	}
	rc, _ := ctx.Value(routerContextKey{}).(*Context)
	return rc
}

// Location returns the current Location, tracking reactive dependencies when t != nil.
func (c *Context) Location(t *rx.Track) Location {
	if c == nil {
		return Location{Path: "/"}
	}
	if c.live != nil {
		if c.committed.Load() {
			return c.live.Location(t)
		}
		return cloneLocation(c.locSig.Peek())
	}
	return cloneLocation(c.locSig.Get(t))
}

// Path returns the current normalized URL path, tracking reactive dependencies when t != nil.
func (c *Context) Path(t *rx.Track) string {
	if c == nil {
		return "/"
	}
	if c.live != nil {
		if c.committed.Load() {
			return c.live.Path(t)
		}
		return c.locSig.Peek().Path
	}
	return c.locSig.Get(t).Path
}

// IsNavigating reports whether an asynchronous navigation/loader is currently in flight.
func (c *Context) IsNavigating(t *rx.Track) bool {
	c = c.target()
	if c == nil {
		return false
	}
	return c.navigatingSig.Get(t)
}

// PeekPathValue returns the current value of route parameter k (untracked).
func (c *Context) PeekPathValue(k string) string {
	if c == nil || k == "" {
		return ""
	}
	if c.live != nil && c.committed.Load() {
		return c.live.PeekPathValue(k)
	}
	loc := c.locSig.Peek()
	if loc.Params == nil {
		return ""
	}
	return loc.Params[k]
}

// pathValueRead returns a reactive read-only signal for route parameter k.
func (c *Context) pathValueRead(k string) rx.Read[string] {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pathSignals == nil {
		c.pathSignals = make(map[string]*rx.Signal[string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.pathSignals[k]; ok {
		return sig
	}
	cur := c.locSig.Peek().Params[k]
	sig := rx.New(cur)
	c.pathSignals[k] = sig
	return sig
}

// PathValue returns route parameter k.
func (c *Context) PathValue(t *rx.Track, k string) string {
	r := c.pathValueRead(k)
	if r == nil {
		return ""
	}
	return r.Get(t)
}

func (c *Context) setLocation(loc Location) {
	next := cloneLocation(loc)
	old := c.locSig.Peek()
	c.locSig.Set(next)

	c.mu.Lock()
	syncFn := c.syncSignals
	c.mu.Unlock()
	if syncFn != nil {
		syncFn(c, old, next)
	}
}

func syncLocationSignals(c *Context, old, next Location) {
	c.mu.Lock()
	pathSigs := make(map[string]*rx.Signal[string], len(c.pathSignals))
	for k, s := range c.pathSignals {
		pathSigs[k] = s
	}
	querySigs := make(map[string]*rx.Signal[string], len(c.querySignals))
	for k, s := range c.querySignals {
		querySigs[k] = s
	}
	queryAllSigs := make(map[string]*rx.Signal[[]string], len(c.queryAllSignals))
	for k, s := range c.queryAllSignals {
		queryAllSigs[k] = s
	}
	c.mu.Unlock()

	for k, s := range pathSigs {
		s.Set(next.Params[k])
	}
	if old.RawQuery != next.RawQuery || len(querySigs) > 0 || len(queryAllSigs) > 0 {
		qvals := parseQuery(next.RawQuery)
		for k, s := range querySigs {
			var v string
			if len(qvals[k]) > 0 {
				v = qvals[k][0]
			}
			s.Set(v)
		}
		for k, s := range queryAllSigs {
			s.Set(copyStrings(qvals[k]))
		}
	}
}
