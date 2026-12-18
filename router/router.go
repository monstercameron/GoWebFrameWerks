// Package router provides a stdlib-aligned Go 1.22+ ServeMux-precedence
// router with orthogonal nested layouts, route guards, safe redirects,
// blocking data loaders, KeepAlive, scroll restoration, and History/Hash modes.
package router

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

// Component is implemented by stateful page components constructed via Page
// or LoadedPage.
type Component interface {
	View(ctx context.Context) h.Node
}

// PageFunc renders a matched route page given the request/mount context and
// router Context.
type PageFunc func(ctx context.Context, rc *Context) h.Node

// LayoutFunc wraps a child outlet node in a shared layout shell.
type LayoutFunc func(ctx context.Context, rc *Context, outlet h.Node) h.Node

// LayoutErrorFunc renders an error fallback inside an enclosing layout when a
// child route's loader, guard, or render fails.
type LayoutErrorFunc func(ctx context.Context, err error) h.Node

// GuardFunc evaluates access or redirect policy before a layout or page mounts.
type GuardFunc func(ctx context.Context, rc *Context) GuardResult

// Location describes the current normalized router location.
type Location struct {
	Path     string
	RawQuery string
	Hash     string
	Pattern  string
	Params   map[string]string
}

func locationEqual(a, b Location) bool {
	if a.Path != b.Path || a.RawQuery != b.RawQuery || a.Hash != b.Hash || a.Pattern != b.Pattern {
		return false
	}
	if len(a.Params) != len(b.Params) {
		return false
	}
	for k, v := range a.Params {
		if bv, ok := b.Params[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func cloneLocation(loc Location) Location {
	if len(loc.Params) == 0 {
		loc.Params = nil
		return loc
	}
	cp := make(map[string]string, len(loc.Params))
	for k, v := range loc.Params {
		cp[k] = v
	}
	loc.Params = cp
	return loc
}

// GuardAction identifies the outcome of a GuardFunc.
type GuardAction uint8

const (
	// GuardAllow permits navigation to continue.
	GuardAllow GuardAction = iota
	// GuardRedirectLocal redirects to a validated same-origin path.
	GuardRedirectLocal
	// GuardRedirectExternal redirects to an external URL.
	GuardRedirectExternal
	// GuardDeny blocks navigation with an HTTP status and optional error.
	GuardDeny
)

// GuardResult represents the decision returned by a GuardFunc.
type GuardResult struct {
	Action GuardAction
	Target string
	Status int
	Err    error
}

// Allow permits navigation to proceed.
func Allow() GuardResult {
	return GuardResult{Action: GuardAllow}
}

// SafeLocalRedirect redirects to target if it is a safe relative path
// (starting with a single '/' and containing no '\\', control characters,
// or cross-origin scheme/authority), otherwise falling back to fallback (or "/").
func SafeLocalRedirect(target, fallback string, status int) GuardResult {
	if status < 300 || status > 399 {
		status = 302
	}
	dest := target
	if !isSafeLocalTarget(dest) {
		if isSafeLocalTarget(fallback) {
			dest = fallback
		} else {
			dest = "/"
		}
	}
	return GuardResult{
		Action: GuardRedirectLocal,
		Target: dest,
		Status: status,
	}
}

func isSafeLocalTarget(raw string) bool {
	if raw == "" || raw[0] != '/' {
		return false
	}
	if len(raw) >= 2 && (raw[1] == '/' || raw[1] == '\\') {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return false
		}
	}
	return true
}

// ExternalRedirect redirects to an external URL (sanitized to disallow
// javascript:/vbscript:/unsafe data: schemes).
func ExternalRedirect(rawURL string, status int) GuardResult {
	if status < 300 || status > 399 {
		status = 302
	}
	safe, ok := sanitize.URL(rawURL)
	if !ok || safe == "" {
		safe = "/"
	}
	return GuardResult{
		Action: GuardRedirectExternal,
		Target: safe,
		Status: status,
	}
}

// Deny blocks navigation with status 403 by default, or err.(interface{ HTTPStatus() int }).HTTPStatus()
// when err implements HTTPStatus() int.
func Deny(err error) GuardResult {
	status := 403
	if err != nil {
		if hs, ok := err.(interface{ HTTPStatus() int }); ok {
			if s := hs.HTTPStatus(); s > 0 {
				status = s
			}
		}
	}
	return GuardResult{
		Action: GuardDeny,
		Status: status,
		Err:    err,
	}
}

// MuxOption configures a Mux created via New.
type MuxOption interface {
	applyMux(*muxConfig)
}

type muxOptionFn func(*muxConfig)

func (f muxOptionFn) applyMux(c *muxConfig) { f(c) }

type muxConfig struct {
	hashMode            bool
	viewTransition      bool
	startViewTransition func(context.Context, func())
	a11yFocus           bool
	keepAliveCache      *keepAliveCacheOps
	keepAliveOps        *keepAliveRuntimeOps
}

// keepAliveCacheOps decouples Mux/Context from *KeepAliveCache methods via
// function fields so apps that never call WithKeepAliveCache can dead-code-
// eliminate KeepAliveCache and path.Match in Wasm builds.
type keepAliveCacheOps struct {
	matches      func(routePattern string) bool
	isExcluded   func(routePattern string) bool
	remove       func(ctx *Context, pattern string)
	pushInactive func(ctx *Context, pattern string) []string
	clearCtx     func(ctx *Context)
}

// WithHashMode enables CSR-only hash routing (/#/...). Mutually exclusive with SSR.
func WithHashMode() MuxOption {
	return muxOptionFn(func(c *muxConfig) { c.hashMode = true })
}

// WithViewTransition wraps client route commits in web/graphics.StartViewTransition.
func WithViewTransition() MuxOption {
	return muxOptionFn(func(c *muxConfig) {
		c.viewTransition = true
		c.startViewTransition = graphics.StartViewTransition
	})
}

// WithA11yFocus enables automatic focus management on client route transitions.
func WithA11yFocus() MuxOption {
	return muxOptionFn(func(c *muxConfig) { c.a11yFocus = true })
}

// RouteOption configures a route or layout group.
type RouteOption interface {
	applyRoute(*routeConfig)
}

type routeOptionFn func(*routeConfig)

func (f routeOptionFn) applyRoute(c *routeConfig) { f(c) }

type routeConfig struct {
	guards            []GuardFunc
	keepAlive         bool
	keepAliveOps      *keepAliveRuntimeOps
	revalidateOnQuery []string
	queryRevalCheck   func(oldRaw, newRaw string, watch []string) bool
	layoutError       LayoutErrorFunc
	safeRender        func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	prefetchBinary    string
	prefetchLoader    func(context.Context, *Context) (any, error)
	prefetchHooks     []func(context.Context, *Context) error
	appShell          LayoutFunc
	modalOps          *modalRouteOps
	loadingWrap       func(ctx context.Context, inner h.Node) h.Node
	errorSlot         LayoutErrorFunc
	errorWrap         func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node
	buildWrapRender   func(func(context.Context, h.Node) h.Node, func(context.Context, h.Node, LayoutErrorFunc) h.Node, LayoutFunc, []LayoutErrorFunc) func(context.Context, *Context, h.Node) h.Node
	notFoundSlot      func(ctx context.Context) h.Node
	notFoundOps       *notFoundSlotOps
}

// WithLayoutError attaches a per-layout error boundary view to a Layout (or route).
// When a child route's loader, guard, or render fails inside this layout, the
// nearest enclosing layout error view renders inside its layout chrome instead
// of replacing the entire application with the global ErrorPage.
func WithLayoutError(fn func(ctx context.Context, err error) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if fn != nil {
			c.layoutError = fn
			c.safeRender = renderPageSafe
		}
	})
}

// WithGuard attaches a GuardFunc to run before the guarded layout or page mounts.
func WithGuard(fn GuardFunc) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if fn != nil {
			c.guards = append(c.guards, fn)
		}
	})
}

// KeepAlive preserves the mounted page state across route parameter changes.
func KeepAlive() RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		c.keepAlive = true
		c.keepAliveOps = defaultKeepAliveRuntimeOps()
	})
}

// RevalidateOnQuery refreshes Loaded/LoadedPage data in place when any of keys
// change in the URL query string.
func RevalidateOnQuery(keys ...string) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		for _, k := range keys {
			if k != "" {
				c.revalidateOnQuery = append(c.revalidateOnQuery, k)
			}
		}
		if len(c.revalidateOnQuery) > 0 {
			c.queryRevalCheck = shouldRevalidateQuery
		}
	})
}

// Mux is a Go 1.22+ ServeMux-precedence router supporting orthogonal nested
// layouts, route groups, guards, and blocking loaders.
type Mux struct {
	root              *muxRoot
	prefix            string
	layouts           []LayoutFunc
	layoutErrors      []LayoutErrorFunc
	safeRender        func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	notFoundSlots     []func(ctx context.Context) h.Node
	notFoundOps       *notFoundSlotOps
	loadingWrap       func(ctx context.Context, inner h.Node) h.Node
	appShell          LayoutFunc
	buildWrapRender   func(func(context.Context, h.Node) h.Node, func(context.Context, h.Node, LayoutErrorFunc) h.Node, LayoutFunc, []LayoutErrorFunc) func(context.Context, *Context, h.Node) h.Node
	guards            []GuardFunc
	guardDepths       []int
	keepAlive         bool
	revalidateOnQuery []string
}

type routeExtra struct {
	layoutErrors   []LayoutErrorFunc
	safeRender     func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	notFoundSlots  []func(ctx context.Context) h.Node
	notFoundOps    *notFoundSlotOps
	wrapRender     func(ctx context.Context, rc *Context, node h.Node) h.Node
	appShell       LayoutFunc
	modalOps       *modalRouteOps
	guardDepths    []int
	prefetchBinary string
	prefetchLoader func(context.Context, *Context) (any, error)
	prefetchHooks  []func(context.Context, *Context) error
}

type muxRoot struct {
	cfg             muxConfig
	routes          []*compiledRoute
	routeMeta       map[*compiledRoute]*routeExtra
	keepAliveOps    *keepAliveRuntimeOps
	queryRevalCheck func(oldRaw, newRaw string, watch []string) bool
	notFound        PageFunc
	errPage         func(ctx context.Context, rc *Context, err error) h.Node

	prefetchMu       sync.Mutex
	prefetchInFlight map[string]struct{}
	prefetchCache    map[string]any
	prefetchOrder    []string
}

func (r *muxRoot) extraFor(route *compiledRoute) *routeExtra {
	if r == nil || route == nil || r.routeMeta == nil {
		return nil
	}
	return r.routeMeta[route]
}

// New creates a new Mux configured with opts.
func New(opts ...MuxOption) *Mux {
	var cfg muxConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyMux(&cfg)
		}
	}
	return &Mux{
		root: &muxRoot{
			cfg:          cfg,
			keepAliveOps: cfg.keepAliveOps,
		},
	}
}

// HashMode reports whether WithHashMode was enabled.
func (m *Mux) HashMode() bool {
	return m != nil && m.root != nil && m.root.cfg.hashMode
}

// ViewTransition reports whether WithViewTransition was enabled.
func (m *Mux) ViewTransition() bool {
	return m != nil && m.root != nil && m.root.cfg.viewTransition
}

// A11yFocus reports whether WithA11yFocus was enabled.
func (m *Mux) A11yFocus() bool {
	return m != nil && m.root != nil && m.root.cfg.a11yFocus
}

// Handle registers a route pattern with page and optional RouteOptions.
func (m *Mux) Handle(pattern string, page PageFunc, opts ...RouteOption) {
	if m == nil || m.root == nil {
		return
	}
	fullPattern := joinPattern(m.prefix, pattern)
	m.register(fullPattern, page, opts)
}

// HandleIndex registers the canonical root page for the current Prefix group
// without causing a trailing-slash redirect loop.
func (m *Mux) HandleIndex(page PageFunc, opts ...RouteOption) {
	if m == nil || m.root == nil {
		return
	}
	if m.prefix == "" {
		m.register("/{$}", page, opts)
		return
	}
	m.register(m.prefix, page, opts)
}

// Prefix groups routes under a shared URL path prefix. Prefix is orthogonal
// to Layout and may be nested arbitrarily.
func (m *Mux) Prefix(prefix string, fn func(r *Mux)) {
	if m == nil || m.root == nil || fn == nil {
		return
	}
	if strings.ContainsAny(prefix, " \t") || (prefix != "" && prefix[0] != '/') {
		panic(errcode.New(errcode.RouterConflict, "invalid route prefix: "+prefix, nil))
	}
	child := &Mux{
		root:              m.root,
		prefix:            joinPrefix(m.prefix, prefix),
		layouts:           m.layouts,
		layoutErrors:      m.layoutErrors,
		safeRender:        m.safeRender,
		notFoundSlots:     m.notFoundSlots,
		notFoundOps:       m.notFoundOps,
		loadingWrap:       m.loadingWrap,
		appShell:          m.appShell,
		buildWrapRender:   m.buildWrapRender,
		guards:            m.guards,
		guardDepths:       m.guardDepths,
		keepAlive:         m.keepAlive,
		revalidateOnQuery: m.revalidateOnQuery,
	}
	fn(child)
}

// Layout wraps all routes registered inside fn with layout and optional RouteOptions
// (such as WithGuard or WithLayoutError). Layout is orthogonal to Prefix.
func (m *Mux) Layout(layout LayoutFunc, fn func(r *Mux), opts ...RouteOption) {
	if m == nil || m.root == nil || fn == nil {
		return
	}
	var cfg routeConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyRoute(&cfg)
		}
	}
	parentDepth := len(m.layouts)
	errFn := cfg.layoutError
	if cfg.errorSlot != nil {
		errFn = cfg.errorSlot
	}
	addLayer := layout != nil || errFn != nil || cfg.notFoundSlot != nil
	layouts := make([]LayoutFunc, len(m.layouts), len(m.layouts)+1)
	copy(layouts, m.layouts)
	layoutErrors := make([]LayoutErrorFunc, len(m.layoutErrors), len(m.layoutErrors)+1)
	copy(layoutErrors, m.layoutErrors)
	notFoundSlots := make([]func(ctx context.Context) h.Node, len(m.notFoundSlots), len(m.notFoundSlots)+1)
	copy(notFoundSlots, m.notFoundSlots)
	if addLayer {
		layouts = append(layouts, layout)
		layoutErrors = append(layoutErrors, errFn)
		notFoundSlots = append(notFoundSlots, cfg.notFoundSlot)
	}
	notFoundOps := m.notFoundOps
	if cfg.notFoundOps != nil {
		notFoundOps = cfg.notFoundOps
	}
	loadingWrap := m.loadingWrap
	if cfg.loadingWrap != nil {
		loadingWrap = cfg.loadingWrap
	}
	appShell := m.appShell
	if cfg.appShell != nil {
		appShell = cfg.appShell
	}
	safeRender := m.safeRender
	if cfg.safeRender != nil {
		safeRender = cfg.safeRender
	}
	buildWrapRender := m.buildWrapRender
	if cfg.buildWrapRender != nil {
		buildWrapRender = cfg.buildWrapRender
	}
	guards := make([]GuardFunc, len(m.guards)+len(cfg.guards))
	copy(guards, m.guards)
	copy(guards[len(m.guards):], cfg.guards)

	guardDepths := make([]int, len(m.guardDepths)+len(cfg.guards))
	copy(guardDepths, m.guardDepths)
	for i := len(m.guardDepths); i < len(guardDepths); i++ {
		guardDepths[i] = parentDepth
	}

	reval := make([]string, len(m.revalidateOnQuery)+len(cfg.revalidateOnQuery))
	copy(reval, m.revalidateOnQuery)
	copy(reval[len(m.revalidateOnQuery):], cfg.revalidateOnQuery)

	if cfg.keepAliveOps != nil {
		m.root.keepAliveOps = cfg.keepAliveOps
	}
	if cfg.queryRevalCheck != nil {
		m.root.queryRevalCheck = cfg.queryRevalCheck
	}

	child := &Mux{
		root:              m.root,
		prefix:            m.prefix,
		layouts:           layouts,
		layoutErrors:      layoutErrors,
		safeRender:        safeRender,
		notFoundSlots:     notFoundSlots,
		notFoundOps:       notFoundOps,
		loadingWrap:       loadingWrap,
		appShell:          appShell,
		buildWrapRender:   buildWrapRender,
		guards:            guards,
		guardDepths:       guardDepths,
		keepAlive:         m.keepAlive || cfg.keepAlive,
		revalidateOnQuery: reval,
	}
	fn(child)
}

// LayoutWithError wraps all routes registered inside fn with layout and a
// per-layout error boundary view errView.
func (m *Mux) LayoutWithError(layout LayoutFunc, errView func(ctx context.Context, err error) h.Node, fn func(r *Mux), opts ...RouteOption) {
	if errView == nil {
		m.Layout(layout, fn, opts...)
		return
	}
	allOpts := make([]RouteOption, 0, len(opts)+1)
	allOpts = append(allOpts, WithLayoutError(errView))
	allOpts = append(allOpts, opts...)
	m.Layout(layout, fn, allOpts...)
}

// NotFound registers the fallback page rendered when no route matches.
func (m *Mux) NotFound(page PageFunc) {
	if m == nil || m.root == nil {
		return
	}
	m.root.notFound = page
}

// ErrorPage registers the error page rendered when a loader fails or a route is denied.
func (m *Mux) ErrorPage(fn func(ctx context.Context, rc *Context, err error) h.Node) {
	if m == nil || m.root == nil {
		return
	}
	m.root.errPage = fn
}

func (m *Mux) register(pattern string, page PageFunc, opts []RouteOption) {
	var cfg routeConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyRoute(&cfg)
		}
	}
	parsed := parsePattern(pattern)
	for _, existing := range m.root.routes {
		if patternsConflict(parsed, existing.pattern) {
			panic(errcode.New(errcode.RouterConflict, "conflicting route patterns: "+parsed.raw+" vs "+existing.pattern.raw, nil))
		}
	}
	guards := make([]GuardFunc, len(m.guards)+len(cfg.guards))
	copy(guards, m.guards)
	copy(guards[len(m.guards):], cfg.guards)

	guardDepths := make([]int, len(m.guardDepths)+len(cfg.guards))
	copy(guardDepths, m.guardDepths)
	routeDepth := len(m.layouts)
	for i := len(m.guardDepths); i < len(guardDepths); i++ {
		guardDepths[i] = routeDepth
	}

	layouts := make([]LayoutFunc, len(m.layouts), len(m.layouts)+1)
	copy(layouts, m.layouts)
	layoutErrors := make([]LayoutErrorFunc, len(m.layoutErrors), len(m.layoutErrors)+1)
	copy(layoutErrors, m.layoutErrors)
	notFoundSlots := make([]func(ctx context.Context) h.Node, len(m.notFoundSlots), len(m.notFoundSlots)+1)
	copy(notFoundSlots, m.notFoundSlots)
	errFn := cfg.layoutError
	if cfg.errorSlot != nil {
		errFn = cfg.errorSlot
	}
	if errFn != nil || cfg.notFoundSlot != nil {
		layouts = append(layouts, nil)
		layoutErrors = append(layoutErrors, errFn)
		notFoundSlots = append(notFoundSlots, cfg.notFoundSlot)
	}
	notFoundOps := m.notFoundOps
	if cfg.notFoundOps != nil {
		notFoundOps = cfg.notFoundOps
	}
	loadingWrap := m.loadingWrap
	if cfg.loadingWrap != nil {
		loadingWrap = cfg.loadingWrap
	}
	appShell := m.appShell
	if cfg.appShell != nil {
		appShell = cfg.appShell
	}
	safeRender := m.safeRender
	if cfg.safeRender != nil {
		safeRender = cfg.safeRender
	}
	buildWrapRender := m.buildWrapRender
	if cfg.buildWrapRender != nil {
		buildWrapRender = cfg.buildWrapRender
	}
	var wrapRender func(ctx context.Context, rc *Context, node h.Node) h.Node
	if buildWrapRender != nil {
		wrapRender = buildWrapRender(loadingWrap, cfg.errorWrap, appShell, layoutErrors)
	}

	reval := make([]string, len(m.revalidateOnQuery)+len(cfg.revalidateOnQuery))
	copy(reval, m.revalidateOnQuery)
	copy(reval[len(m.revalidateOnQuery):], cfg.revalidateOnQuery)

	if cfg.keepAliveOps != nil {
		m.root.keepAliveOps = cfg.keepAliveOps
	}
	if cfg.queryRevalCheck != nil {
		m.root.queryRevalCheck = cfg.queryRevalCheck
	}

	compiled := &compiledRoute{
		pattern:           parsed,
		page:              page,
		layouts:           layouts,
		guards:            guards,
		keepAlive:         m.keepAlive || cfg.keepAlive,
		revalidateOnQuery: reval,
	}
	m.root.routes = append(m.root.routes, compiled)

	hasExtra := len(layoutErrors) > 0 || safeRender != nil || len(notFoundSlots) > 0 || notFoundOps != nil || wrapRender != nil || appShell != nil || cfg.modalOps != nil || len(guardDepths) > 0 || cfg.prefetchBinary != "" || cfg.prefetchLoader != nil || len(cfg.prefetchHooks) > 0
	if hasExtra {
		if m.root.routeMeta == nil {
			m.root.routeMeta = make(map[*compiledRoute]*routeExtra)
		}
		var hooks []func(context.Context, *Context) error
		if len(cfg.prefetchHooks) > 0 {
			hooks = make([]func(context.Context, *Context) error, len(cfg.prefetchHooks))
			copy(hooks, cfg.prefetchHooks)
		}
		m.root.routeMeta[compiled] = &routeExtra{
			layoutErrors:   layoutErrors,
			safeRender:     safeRender,
			notFoundSlots:  notFoundSlots,
			notFoundOps:    notFoundOps,
			wrapRender:     wrapRender,
			appShell:       appShell,
			modalOps:       cfg.modalOps,
			guardDepths:    guardDepths,
			prefetchBinary: cfg.prefetchBinary,
			prefetchLoader: cfg.prefetchLoader,
			prefetchHooks:  hooks,
		}
	}
}

// Page adapts a Component constructor into a PageFunc.
func Page(ctor func(context.Context, *Context) Component) PageFunc {
	if ctor == nil {
		return nil
	}
	return func(ctx context.Context, rc *Context) h.Node {
		comp := ctor(ctx, rc)
		if comp == nil {
			return h.None()
		}
		return comp.View(ctx)
	}
}

// Loaded wraps a blocking data loader and reactive page renderer into a PageFunc.
// When RevalidateOnQuery or KeepAlive triggers an in-place refresh, the loader
// re-runs and updates the rx.Read[T] signal without remounting the page.
func Loaded[T any](
	loader func(context.Context, *Context) (T, error),
	page func(context.Context, *Context, rx.Read[T]) h.Node,
) PageFunc {
	if page == nil {
		return nil
	}
	return func(ctx context.Context, rc *Context) h.Node {
		var val T
		if loader != nil {
			var err error
			val, err = loadWithBoot(ctx, rc, loader)
			if err != nil {
				if rc != nil {
					rc.setLoadError(err)
				}
				return nil
			}
		}
		sig := rx.NewEqual(val, func(_, _ T) bool { return false })
		if rc != nil && loader != nil {
			rc.registerRevalidator(ctx, func(rCtx context.Context) error {
				next, err := loader(rCtx, rc)
				if err != nil {
					return err
				}
				sig.Set(next)
				return nil
			})
		}
		return page(ctx, rc, sig)
	}
}

// LoadedPage wraps a blocking data loader and a reactive Component constructor into a PageFunc.
func LoadedPage[T any](
	loader func(context.Context, *Context) (T, error),
	ctor func(context.Context, *Context, rx.Read[T]) Component,
) PageFunc {
	if ctor == nil {
		return nil
	}
	return Loaded(loader, func(ctx context.Context, rc *Context, data rx.Read[T]) h.Node {
		comp := ctor(ctx, rc, data)
		if comp == nil {
			return h.None()
		}
		return comp.View(ctx)
	})
}

func loadWithBoot[T any](ctx context.Context, rc *Context, loader func(context.Context, *Context) (T, error)) (T, error) {
	if rc != nil {
		if raw, codec, ok := rc.takeLoaderBoot(rc.loaderKey()); ok && codec != nil {
			var dst T
			if err := codec.Unmarshal(raw, &dst); err == nil {
				return dst, nil
			}
		}
		if prefetched, ok := takePrefetched[T](rc); ok {
			rc.markPrefetchHit()
			return prefetched, nil
		}
	}
	loadStart := time.Now()
	val, err := loader(ctx, rc)
	if rc != nil {
		rc.addDataLoadDuration(time.Since(loadStart))
	}
	if err != nil {
		var zero T
		return zero, err
	}
	if rc != nil {
		rc.recordLoaderResult(rc.loaderKey(), val)
	}
	return val, nil
}
