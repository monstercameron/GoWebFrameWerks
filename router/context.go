package router

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type routerContextKey struct{}

// lifecycleController decouples Context/MatchResult from *routeLifecycle so
// apps that never call OnActivate, OnDeactivate, Loaded, KeepAlive, or
// WithKeepAliveCache dead-code-eliminate routeLifecycle and its methods in Wasm.
type lifecycleController interface {
	activate()
	deactivate()
	clear()
	isKeepAlive() bool
	setKeepAlive(bool)
	getRevalidator() func(context.Context) error
}

type lifecycleHook struct {
	id uint64
	fn func()
}

type routeLifecycle struct {
	mu          sync.Mutex
	pageOwner   *rx.Owner
	nextID      uint64
	onActivate  []lifecycleHook
	onDeact     []lifecycleHook
	active      bool
	disposed    bool
	keepAlive   bool
	revalidator func(context.Context) error
}

func newRouteLifecycle(pageOwner *rx.Owner, keepAlive bool) *routeLifecycle {
	return &routeLifecycle{
		pageOwner: pageOwner,
		keepAlive: keepAlive,
	}
}

func ensureRouteLifecycle(ctx context.Context) *routeLifecycle {
	rc := From(ctx)
	if rc == nil {
		return nil
	}
	// If rc is currently rendering a route (either a per-request scope or a
	// direct Render call), attach lazily to rc.renderLC.
	rc.mu.Lock()
	if rc.rendering {
		if lc, ok := rc.renderLC.(*routeLifecycle); ok && lc != nil {
			rc.mu.Unlock()
			return lc
		}
		po := rc.renderOwner
		if po == nil {
			po, _ = rx.OwnerFromContext(ctx)
		}
		lc := newRouteLifecycle(po, rc.renderKeepAlive)
		rc.renderLC = lc
		rc.mu.Unlock()
		return lc
	}
	rc.mu.Unlock()

	live := rc.target()
	if live == nil {
		return nil
	}
	live.mu.Lock()
	if lc, ok := live.activeLifecycle.(*routeLifecycle); ok && lc != nil {
		live.mu.Unlock()
		return lc
	}
	if live.activePageOwner != nil && !live.activePageOwner.Disposed() {
		lc := newRouteLifecycle(live.activePageOwner, live.keepAlivePattern != "")
		lc.active = true
		live.activeLifecycle = lc
		po := live.activePageOwner
		live.mu.Unlock()
		po.OnCleanup(func() {
			lc.deactivate()
			lc.clear()
		})
		return lc
	}
	live.mu.Unlock()
	return nil
}

func (lc *routeLifecycle) setKeepAlive(v bool) {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	lc.keepAlive = v
	lc.mu.Unlock()
}

func (lc *routeLifecycle) isKeepAlive() bool {
	if lc == nil {
		return false
	}
	lc.mu.Lock()
	v := lc.keepAlive
	lc.mu.Unlock()
	return v
}

func (lc *routeLifecycle) setRevalidator(fn func(context.Context) error) {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	lc.revalidator = fn
	lc.mu.Unlock()
}

func (lc *routeLifecycle) getRevalidator() func(context.Context) error {
	if lc == nil {
		return nil
	}
	lc.mu.Lock()
	fn := lc.revalidator
	lc.mu.Unlock()
	return fn
}

func (lc *routeLifecycle) addActivate(fn func()) (id uint64, fireNow bool) {
	lc.mu.Lock()
	if lc.disposed {
		lc.mu.Unlock()
		return 0, false
	}
	lc.nextID++
	id = lc.nextID
	lc.onActivate = append(lc.onActivate, lifecycleHook{id: id, fn: fn})
	fireNow = lc.active
	lc.mu.Unlock()
	return id, fireNow
}

func (lc *routeLifecycle) removeActivate(id uint64) {
	if id == 0 {
		return
	}
	lc.mu.Lock()
	for i := range lc.onActivate {
		if lc.onActivate[i].id == id {
			copy(lc.onActivate[i:], lc.onActivate[i+1:])
			lc.onActivate[len(lc.onActivate)-1] = lifecycleHook{}
			lc.onActivate = lc.onActivate[:len(lc.onActivate)-1]
			break
		}
	}
	lc.mu.Unlock()
}

func (lc *routeLifecycle) addDeactivate(fn func()) uint64 {
	lc.mu.Lock()
	if lc.disposed {
		lc.mu.Unlock()
		return 0
	}
	lc.nextID++
	id := lc.nextID
	lc.onDeact = append(lc.onDeact, lifecycleHook{id: id, fn: fn})
	lc.mu.Unlock()
	return id
}

func (lc *routeLifecycle) removeDeactivate(id uint64) {
	if id == 0 {
		return
	}
	lc.mu.Lock()
	for i := range lc.onDeact {
		if lc.onDeact[i].id == id {
			copy(lc.onDeact[i:], lc.onDeact[i+1:])
			lc.onDeact[len(lc.onDeact)-1] = lifecycleHook{}
			lc.onDeact = lc.onDeact[:len(lc.onDeact)-1]
			break
		}
	}
	lc.mu.Unlock()
}

func (lc *routeLifecycle) activate() {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	if lc.disposed || lc.active {
		lc.mu.Unlock()
		return
	}
	lc.active = true
	snap := make([]lifecycleHook, len(lc.onActivate))
	copy(snap, lc.onActivate)
	lc.mu.Unlock()
	for _, h := range snap {
		if h.fn != nil {
			h.fn()
		}
	}
}

func (lc *routeLifecycle) deactivate() {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	if !lc.active {
		lc.mu.Unlock()
		return
	}
	lc.active = false
	snap := make([]lifecycleHook, len(lc.onDeact))
	copy(snap, lc.onDeact)
	lc.mu.Unlock()
	for _, h := range snap {
		if h.fn != nil {
			h.fn()
		}
	}
}

func (lc *routeLifecycle) clear() {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	lc.disposed = true
	lc.active = false
	lc.onActivate = nil
	lc.onDeact = nil
	lc.revalidator = nil
	lc.mu.Unlock()
}

type keepAliveEntry struct {
	pattern string
	owner   *rx.Owner
	node    h.Node
	lc      lifecycleController
}

// NavOption configures imperative navigation via Context.Navigate or Context.SetQuery.
type NavOption interface {
	applyNav(*navConfig)
}

type navOptionFn func(*navConfig)

func (f navOptionFn) applyNav(c *navConfig) { f(c) }

type navConfig struct {
	replace     bool
	scroll      bool
	hasScroll   bool
	fromHistory bool
	historyIdx  int
}

// WithReplace replaces the current history entry instead of pushing a new one.
func WithReplace() NavOption {
	return navOptionFn(func(c *navConfig) { c.replace = true })
}

// WithScroll controls whether navigation scrolls to the top (or saved scroll
// position) after committing.
func WithScroll(scroll bool) NavOption {
	return navOptionFn(func(c *navConfig) {
		c.scroll = scroll
		c.hasScroll = true
	})
}

type leaveGuardEntry struct {
	id uint64
	fn func(to Location) bool
}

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

// PeekQuery returns the first value for query parameter k (untracked).
func (c *Context) PeekQuery(k string) string {
	if c == nil || k == "" {
		return ""
	}
	if c.live != nil && c.committed.Load() {
		return c.live.PeekQuery(k)
	}
	vals := parseQuery(c.locSig.Peek().RawQuery)
	if len(vals[k]) == 0 {
		return ""
	}
	return vals[k][0]
}

// queryRead returns a reactive read-only signal for the first value of query parameter k.
func (c *Context) queryRead(k string) rx.Read[string] {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.querySignals == nil {
		c.querySignals = make(map[string]*rx.Signal[string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.querySignals[k]; ok {
		return sig
	}
	vals := parseQuery(c.locSig.Peek().RawQuery)
	var cur string
	if len(vals[k]) > 0 {
		cur = vals[k][0]
	}
	sig := rx.New(cur)
	c.querySignals[k] = sig
	return sig
}

// Query returns the first value of query parameter k.
func (c *Context) Query(t *rx.Track, k string) string {
	r := c.queryRead(k)
	if r == nil {
		return ""
	}
	return r.Get(t)
}

// queryAllRead returns a reactive read-only signal for all values of query parameter k.
func (c *Context) queryAllRead(k string) rx.Read[[]string] {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.queryAllSignals == nil {
		c.queryAllSignals = make(map[string]*rx.Signal[[]string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.queryAllSignals[k]; ok {
		return sig
	}
	vals := parseQuery(c.locSig.Peek().RawQuery)
	cur := copyStrings(vals[k])
	sig := rx.NewEqual(cur, stringsEqual)
	c.queryAllSignals[k] = sig
	return sig
}

// QueryAll returns all values of query parameter k.
func (c *Context) QueryAll(t *rx.Track, k string) []string {
	r := c.queryAllRead(k)
	if r == nil {
		return nil
	}
	return r.Get(t)
}

// Navigate navigates imperatively to to using the bound Mux/history controller.
func (c *Context) Navigate(to string, opts ...NavOption) {
	c = c.target()
	if c == nil {
		return
	}
	var cfg navConfig
	cfg.scroll = true
	for _, opt := range opts {
		if opt != nil {
			opt.applyNav(&cfg)
		}
	}
	c.navigateWithConfig(to, cfg)
}

// SetQuery updates query parameter k to v (or removes k when v == "") and navigates
// to the resulting URL.
func (c *Context) SetQuery(k, v string, opts ...NavOption) {
	c = c.target()
	if c == nil || k == "" {
		return
	}
	cur := c.locSig.Peek()
	nextQuery := setQueryParam(cur.RawQuery, k, v)
	target := formatURL(cur.Path, nextQuery, cur.Hash)
	c.Navigate(target, opts...)
}

// Back navigates one step backward in session history.
func (c *Context) Back() {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	hc := c.history
	c.mu.Unlock()
	if hc == nil {
		return
	}
	hc.back()
}

// Forward navigates one step forward in session history.
func (c *Context) Forward() {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	hc := c.history
	c.mu.Unlock()
	if hc == nil {
		return
	}
	hc.forward()
}

// SetCodec configures the rx.Codec used for SSR loader boot serialization.
func (c *Context) SetCodec(codec rx.Codec) {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	c.bootCodec = codec
	c.mu.Unlock()
}

// SetBootData injects serialized loader payloads for SSR hydration (0 client refetch).
func (c *Context) SetBootData(data map[string][]byte) {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	if len(data) == 0 {
		c.bootData = nil
	} else {
		cp := make(map[string][]byte, len(data))
		for k, v := range data {
			b := make([]byte, len(v))
			copy(b, v)
			cp[k] = b
		}
		c.bootData = cp
	}
	c.mu.Unlock()
}

// DrainBootData returns and clears all loader payloads recorded during SSR.
func (c *Context) DrainBootData() map[string][]byte {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	out := c.recordedBoot
	c.recordedBoot = nil
	c.mu.Unlock()
	return out
}

func (c *Context) loaderKey() string {
	if c.live != nil && c.committed.Load() {
		return c.live.loaderKey()
	}
	loc := c.locSig.Peek()
	if loc.Pattern != "" {
		return "route:" + loc.Pattern + ":" + loc.Path
	}
	return "route:" + loc.Path
}

func (c *Context) takeLoaderBoot(key string) ([]byte, rx.Codec, bool) {
	c = c.target()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bootData == nil {
		return nil, nil, false
	}
	raw, ok := c.bootData[key]
	if ok {
		delete(c.bootData, key)
	}
	return raw, c.bootCodec, ok
}

// recordLoaderResult stores a loader result for SSR hydration. A codec failure is
// returned, not dropped: hydration needs the record, and without it the client
// re-runs the loader and can disagree with the server markup.
func (c *Context) recordLoaderResult(key string, val any) error {
	c = c.target()
	c.mu.Lock()
	codec := c.bootCodec
	c.mu.Unlock()
	if codec == nil {
		return nil
	}
	raw, err := codec.Marshal(val)
	if err != nil {
		return errcode.New(errcode.RouterLoaderEncode, "encode loader result "+key, err)
	}
	c.mu.Lock()
	if c.recordedBoot == nil {
		c.recordedBoot = make(map[string][]byte)
	}
	c.recordedBoot[key] = raw
	c.mu.Unlock()
	return nil
}

func (c *Context) setLoadError(err error) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.loadErr = err
	c.mu.Unlock()
}

func (c *Context) takeLoadError() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	err := c.loadErr
	c.loadErr = nil
	c.mu.Unlock()
	return err
}

func (c *Context) registerRevalidator(ctx context.Context, fn func(context.Context) error) {
	if lc := ensureRouteLifecycle(ctx); lc != nil {
		lc.setRevalidator(fn)
	}
	c = c.target()
	c.mu.Lock()
	c.revalidatorID++
	myID := c.revalidatorID
	c.revalidator = fn
	c.mu.Unlock()
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			c.mu.Lock()
			if c.revalidatorID == myID {
				c.revalidator = nil
			}
			c.mu.Unlock()
		})
	}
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

func (c *Context) addLeaveGuard(fn func(to Location) bool) uint64 {
	c = c.target()
	c.mu.Lock()
	c.nextLeaveID++
	id := c.nextLeaveID
	c.leaveGuards = append(c.leaveGuards, leaveGuardEntry{id: id, fn: fn})
	c.checkLeave = checkLeaveGuards
	c.mu.Unlock()
	return id
}

func (c *Context) removeLeaveGuard(id uint64) {
	c = c.target()
	c.mu.Lock()
	for i := range c.leaveGuards {
		if c.leaveGuards[i].id == id {
			copy(c.leaveGuards[i:], c.leaveGuards[i+1:])
			c.leaveGuards[len(c.leaveGuards)-1] = leaveGuardEntry{}
			c.leaveGuards = c.leaveGuards[:len(c.leaveGuards)-1]
			break
		}
	}
	c.mu.Unlock()
}

func checkLeaveGuards(c *Context, to Location) bool {
	c = c.target()
	c.mu.Lock()
	if len(c.leaveGuards) == 0 {
		c.mu.Unlock()
		return true
	}
	snap := make([]leaveGuardEntry, len(c.leaveGuards))
	copy(snap, c.leaveGuards)
	c.mu.Unlock()

	for _, g := range snap {
		if g.fn != nil && !g.fn(cloneLocation(to)) {
			return false
		}
	}
	return true
}

// OnBeforeLeave registers a navigation guard that is invoked before leaving the
// current route. It is automatically removed when ctx's rx.Owner is disposed.
func OnBeforeLeave(ctx context.Context, guard func(to Location) bool) {
	if guard == nil {
		return
	}
	rc := From(ctx)
	if rc == nil {
		return
	}
	id := rc.addLeaveGuard(guard)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			rc.removeLeaveGuard(id)
		})
	}
}

// OnActivate registers fn to run when the current route becomes active:
// after initial mount, and again each time a cached KeepAlive() route is
// re-shown after navigating back to it. If registered after the route is
// already active, fn runs immediately. Hooks registered in a child rx.Owner
// scope are automatically removed when that child scope disposes; route-level
// hooks are cleared when the route is finally disposed or evicted.
func OnActivate(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	lc := ensureRouteLifecycle(ctx)
	if lc == nil {
		return
	}
	id, fireNow := lc.addActivate(fn)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o != lc.pageOwner {
		o.OnCleanup(func() {
			lc.removeActivate(id)
		})
	}
	if fireNow {
		fn()
	}
}

// OnDeactivate registers fn to run when the current route becomes inactive:
// when navigating away from a KeepAlive() route (before hiding it, without
// disposing its owner), or before unmount when leaving/disposing a
// non-KeepAlive route or evicting a cached KeepAlive() route. Hooks registered
// in a child rx.Owner scope are automatically removed when that child scope
// disposes; route-level hooks are cleared when the route is finally disposed
// or evicted.
func OnDeactivate(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	lc := ensureRouteLifecycle(ctx)
	if lc == nil {
		return
	}
	id := lc.addDeactivate(fn)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o != lc.pageOwner {
		o.OnCleanup(func() {
			lc.removeDeactivate(id)
		})
	}
}

// Active returns a reactive getter reporting whether path matches the current
// router path (exact or prefix match).
func Active(ctx context.Context, path string, exact bool) rx.Getter[bool] {
	rc := From(ctx)
	if rc == nil {
		return func(*rx.Track) bool { return false }
	}
	target, _, _ := parseRawURL(path)
	return func(t *rx.Track) bool {
		return isPathActive(rc.Path(t), target, exact)
	}
}

func isPathActive(cur, target string, exact bool) bool {
	cur = normalizePath(cur)
	target = normalizePath(target)
	if exact {
		return cur == target
	}
	if target == "/" {
		return strings.HasPrefix(cur, "/")
	}
	return cur == target || strings.HasPrefix(cur, target+"/")
}

func scanLinkAttrs(items []h.Item, hasBlankTarget, hasDownload *bool) {
	for _, it := range items {
		if it == nil {
			continue
		}
		switch v := it.(type) {
		case view.ItemGroup:
			scanLinkAttrs(v.Items, hasBlankTarget, hasDownload)
		case view.Attr:
			if strings.EqualFold(v.Name, "target") && v.Value != "" && !strings.EqualFold(v.Value, "_self") {
				*hasBlankTarget = true
			}
			if strings.EqualFold(v.Name, "download") && v.Set {
				*hasDownload = true
			}
		}
	}
}

// Link renders an <a> element that automatically sets aria-current="page"
// when active and intercepts local left-clicks (without Ctrl/Cmd/Shift/Alt,
// target="_blank", or download) to call rc.Navigate(href).
func Link(href string, items ...h.Item) h.Node {
	var hasBlankTarget, hasDownload bool
	scanLinkAttrs(items, &hasBlankTarget, &hasDownload)
	targetPath, _, _ := parseRawURL(href)
	external := isExternalHref(href)

	return &view.CondNode{
		When: func(view.TrackToken) bool { return true },
		Then: func(ctx context.Context) view.Node {
			rc := From(ctx)
			aItems := make([]h.Item, 0, len(items)+3)
			aItems = append(aItems, h.Href(linkHref(rc, href, external)))
			if rc != nil && !external {
				aItems = append(aItems, h.BindAttr("aria-current", func(t *rx.Track) string {
					if isPathActive(rc.Path(t), targetPath, true) {
						return "page"
					}
					return ""
				}))
				if !hasBlankTarget && !hasDownload {
					aItems = append(aItems, h.On("click", func(ev h.Event) {
						if ev.DefaultPrevented() || ev.CtrlKey() || ev.MetaKey() || ev.ShiftKey() || ev.AltKey() || ev.Button() != 0 {
							return
						}
						ev.PreventDefault()
						dispatchNav(func() {
							rc.Navigate(href)
						})
					}))
				}
			}
			aItems = append(aItems, items...)
			return h.A(aItems...)
		},
	}
}

// linkHref returns the href a Link renders. In hash mode a root-relative path
// is written as #/path, so that a new tab or a copied link stays in the app.
// The click handler still navigates to the plain path.
func linkHref(rc *Context, href string, external bool) string {
	if rc == nil || external || !strings.HasPrefix(href, "/") || !rc.mux.HashMode() {
		return href
	}
	return "#" + href
}

type rawNavEntry struct {
	_           [0]func() // non-comparable: avoids emitting type_.eq helper in Wasm
	path        string
	totalNs     int64
	dataNs      int64
	renderNs    int64
	prefetchHit bool
	instantHint bool
}

func (c *Context) recordRawNav(path string, totalNs, dataNs, renderNs int64, prefetchHit, instantHint bool) {
	if c == nil {
		return
	}
	c = c.target()
	if c == nil {
		return
	}
	entry := rawNavEntry{
		path:        path,
		totalNs:     totalNs,
		dataNs:      dataNs,
		renderNs:    renderNs,
		prefetchHit: prefetchHit,
		instantHint: instantHint,
	}
	c.mu.Lock()
	if len(c.rawNavs) >= maxNavHistory {
		copy(c.rawNavs, c.rawNavs[1:])
		c.rawNavs[len(c.rawNavs)-1] = entry
	} else {
		c.rawNavs = append(c.rawNavs, entry)
	}
	cb := c.onNavRecord
	c.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func copyStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func stringsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
