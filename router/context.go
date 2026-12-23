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
	activeDOMOwner    *rx.Owner
	activeLifecycle   lifecycleController
	activeNode        h.Node
	activeRootNode    h.Node
	persistLayouts    bool
	activeLayouts     []layoutFrame
	onReuseFocus      func()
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

	// live is the app's Context when this one is a request scope, nil otherwise.
	// A request scope holds the location of a navigation that is still being
	// resolved and rendered, while live still holds the previous one.
	live      *Context
	committed atomic.Bool
	// arrival is the Arrival of the page plus one, or zero when it is not known.
	arrival atomic.Int32
	// scopeOwner owns the page rendered with this request scope.
	scopeOwner *rx.Owner
	// followers are the committed request scopes of pages that are still alive.
	// setLocation passes every new location on to them.
	followers []*Context
	// released wakes the build-time readers that outlive the page, such as those
	// of an app-level store the page created. They then subscribe to live.
	released *rx.Signal[bool]
	// held are the navigations of a request scope that wait for its page to be on
	// screen; see holdNavigation.
	held []func()
	// pendingHeld holds a committed page's held navigations on the live Context
	// until AfterCommit runs them (or another page clears them).
	pendingHeld      []func()
	pendingHeldPath  string
	pendingHeldOwner *rx.Owner
}

func (c *Context) target() *Context {
	if c != nil && c.live != nil {
		return c.live
	}
	return c
}

// reader returns the Context that reads go to. An uncommitted request scope
// answers for itself: its location is the one being rendered, and live still has
// the previous one. Readers subscribe to the scope's own signals, not to live's,
// because the commit changes live and would run each of them a second time for
// the location they already read.
func (c *Context) reader(t *rx.Track) *Context {
	if c == nil || c.live == nil {
		return c
	}
	if c.committed.Load() {
		return c.live
	}
	_ = c.released.Get(t)
	return c
}

func (c *Context) newRequestScope(loc Location) *Context {
	root := c.target()
	return &Context{
		mux:           root.mux,
		locSig:        rx.NewEqual(cloneLocation(loc), locationEqual),
		navigatingSig: root.navigatingSig,
		live:          root,
		released:      rx.New(false),
	}
}

func (c *Context) removeFollower(scope *Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, f := range c.followers {
		if f == scope {
			// Copy: setLocation may be walking the old slice.
			next := make([]*Context, 0, len(c.followers)-1)
			next = append(next, c.followers[:i]...)
			c.followers = append(next, c.followers[i+1:]...)
			return
		}
	}
}

// CommitMatch commits a resolved MatchResult onto this Context, updating its
// live Location, active page owner, and route lifecycle hooks.
func (c *Context) CommitMatch(res *MatchResult) {
	if c == nil || res == nil {
		return
	}
	c = c.target()
	scope := res.Context
	po := res.PageOwner()
	lc := res.lifecycle
	if po != nil {
		// Always allocate a fresh mountOwner for this commit (never reuse a
		// disposed one from a failed hydration attempt).
		res.mountOwner = nil
	}
	if res.hasResolveNavID && scope != c {
		c.mu.Lock()
		stale := c.disposed || c.navID != res.resolveNavID
		c.mu.Unlock()
		if stale {
			if lc != nil {
				lc.clear()
			}
			if po != nil {
				po.Dispose()
			}
			return
		}
	}
	if scope != nil {
		res.Context = c
	}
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
	c.mu.Lock()
	var prevDOMOwner *rx.Owner
	if po != nil {
		prevDOMOwner = c.activeDOMOwner
	}
	if res.node != nil {
		c.activeNode = res.node
		if res.sharedLayoutDepth == 0 {
			c.activeRootNode = res.node
		}
	}
	divergingLayouts := res.preparePersistentLayoutCommitLocked(c)
	if po != nil && c.persistLayouts && res.sharedLayoutDepth == 0 && len(res.newLayoutFrames) == 0 {
		if res.mountOwner == nil {
			res.mountOwner = po.NewChild()
		}
		c.activeDOMOwner = res.mountOwner
	} else if res.sharedLayoutDepth > 0 || len(res.newLayoutFrames) > 0 {
		c.activeDOMOwner = nil
	}
	commitNavID := c.navID
	c.mu.Unlock()
	if prevDOMOwner != nil && prevDOMOwner != res.mountOwner {
		prevDOMOwner.Dispose()
	}
	disposeLayoutFrames(divergingLayouts)
	heldOwner := c.arrive(scope, res.Location, nil, po)
	if c.supersededAfterCommit(commitNavID, res.Location.Path, po) {
		if scope != nil {
			res.Context = scope
		}
		return
	}
	if lc != nil {
		lc.activate()
	}
	if c.supersededAfterCommit(commitNavID, res.Location.Path, po) {
		if scope != nil {
			res.Context = scope
		}
		return
	}
	c.releaseNavigations(po, heldOwner)
}

// arrive makes loc the location of c when a page was swapped. scope is the
// request scope the page was built with, and modal sets the modal signals when
// they change with the page; both may be nil. It is one batch, so a computation
// sees the state before the navigation or the one after it. It runs after the
// previous page is gone, so that page's last hooks still see where they are.
func (c *Context) arrive(scope *Context, loc Location, modal func(), po *rx.Owner) *rx.Owner {
	var heldOwner *rx.Owner
	c.runtime().Batch(func() {
		if scope != nil && scope != c {
			heldOwner = scope.commitScope(loc.Path, po)
		} else {
			c.mu.Lock()
			if len(c.pendingHeld) > 0 && (c.pendingHeldPath != loc.Path || (po != nil && c.pendingHeldOwner != po)) {
				c.pendingHeld = nil
				c.pendingHeldPath = ""
				c.pendingHeldOwner = nil
			}
			c.mu.Unlock()
		}
		if modal != nil {
			modal()
		}
		c.publishLocation(loc)
	})
	return heldOwner
}

// runtime returns the reactive runtime c navigates in. It is nil, on which Batch
// just runs its function, for a Context that no app or page owns.
func (c *Context) runtime() *rx.Runtime {
	c.mu.Lock()
	hc, owner := c.history, c.activePageOwner
	c.mu.Unlock()
	if hc != nil {
		if rt, ok := rx.RuntimeFromContext(hc.ctx); ok {
			return rt
		}
	}
	return owner.Runtime()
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
//
// While a page is being built, it returns the location the page is built for.
// A computation that reads it there runs again when the location changes later;
// the commit of the page itself does not run it again.
func (c *Context) Location(t *rx.Track) Location {
	c = c.reader(t)
	if c == nil {
		return Location{Path: "/"}
	}
	return cloneLocation(c.locSig.Get(t))
}

// Path returns the current normalized URL path, tracking reactive dependencies
// when t != nil. It follows the same rules as Location while a page is being built.
func (c *Context) Path(t *rx.Track) string {
	c = c.reader(t)
	if c == nil {
		return "/"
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
	c = c.reader(rx.Untracked())
	if c == nil || k == "" {
		return ""
	}
	loc := c.locSig.Peek()
	if loc.Params == nil {
		return ""
	}
	return loc.Params[k]
}

// pathSignal returns the signal that wakes the readers of route parameter k.
func (c *Context) pathSignal(k string) *rx.Signal[string] {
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
	c = c.reader(t)
	if c == nil {
		return ""
	}
	_ = c.pathSignal(k).Get(t)
	return c.locSig.Peek().Params[k]
}

// setLocation moves c and the pages that follow it to loc in one batch.
func (c *Context) setLocation(loc Location) {
	c.runtime().Batch(func() { c.publishLocation(loc) })
}

// publishLocation sets the location of c, wakes the readers of the parameters and
// query keys that changed, and passes loc on to the followers.
//
// The location is one signal and is set first. PathValue, Query and QueryAll
// subscribe to a signal per name, which only wakes them, and take the value from
// the location. So no reader combines an old and a new value, not even one that
// runs before the batch ends: a computation of another runtime, or one that a
// Flush on another goroutine runs.
func (c *Context) publishLocation(loc Location) {
	next := cloneLocation(loc)
	old := c.locSig.Peek()
	c.locSig.Set(next)

	c.mu.Lock()
	syncFn := c.syncSignals
	followers := c.followers
	c.mu.Unlock()
	if syncFn != nil {
		syncFn(c, old, next)
	}
	// Last, so that a woken computation reads only updated state from c.
	for _, f := range followers {
		f.follow(c, next)
	}
}

// follow brings the signals of request scope c up to date with live, whose
// location is now next. Signals whose value did not change wake nobody.
func (c *Context) follow(live *Context, next Location) {
	c.publishLocation(next)
	c.mu.Lock()
	modal := c.modal
	c.mu.Unlock()
	if modal != nil {
		modal.follow(live)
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
