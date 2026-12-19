package i18n

import (
	"context"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type lazyError string

func (e lazyError) Error() string { return string(e) }

const (
	errNilLazyCatalog   lazyError = "i18n: lazy catalog is nil"
	errEmptyLocale      lazyError = "i18n: locale must not be empty"
	errEmptyRoutePrefix lazyError = "i18n: route prefix must not be empty"
	errNoBundleLoader   lazyError = "i18n: no bundle loader registered for locale"
	errNoRouteLoader    lazyError = "i18n: no route loader registered for locale"
)

// BundleLoader asynchronously loads a Catalog of message and plural templates
// for a locale (or for a route-scoped namespace within a locale).
type BundleLoader func(ctx context.Context, locale string) (Catalog, error)

type flightKind uint8

const (
	flightLocale flightKind = iota
	flightRoute
)

type flightKey struct {
	kind   flightKind
	prefix string
	locale string
}

type routeKey struct {
	prefix string
	locale string
}

type inflightCall struct {
	done      chan struct{}
	cancel    context.CancelFunc
	err       error
	waiters   int
	abandoned bool
	counted   bool
}

// LazyCatalog coordinates single-flight async loading of per-locale and
// per-route Catalog bundles on top of a reactive Bundle and locale signal.
type LazyCatalog struct {
	baseCtx    context.Context
	bundle     *Bundle
	localeSig  *rx.Signal[string]
	loadingSig *rx.Signal[bool]
	errSig     *rx.Signal[error]
	versionSig *rx.Signal[uint64]

	pubMu sync.Mutex // serializes reactive signal batch publications; never acquire lc.mu inside rx.Batch
	mu    sync.RWMutex

	loaders      map[string]BundleLoader
	routeLoaders map[routeKey]BundleLoader
	loaded       map[string]bool
	routeLoaded  map[routeKey]bool
	inflight     map[flightKey]*inflightCall
	activeLoads  int
	lastErr      error
	catalogVer   uint64
}

// NewLazyCatalog creates a LazyCatalog backed by a Bundle initialized with
// defaultLocale and pre-populated with initial per-locale Catalog entries.
// If ctx already carries a reactive locale signal (via WithLocale), LazyCatalog
// reuses it; otherwise it allocates a new locale signal initialized to defaultLocale.
func NewLazyCatalog(ctx context.Context, defaultLocale string, initial map[string]Catalog) *LazyCatalog {
	if ctx == nil {
		ctx = context.Background()
	}
	defTag := strings.TrimSpace(defaultLocale)
	if defTag == "" {
		defTag = "en"
	}

	var locSig *rx.Signal[string]
	if existing := localeSignalFrom(ctx); existing != nil {
		locSig = existing
	} else {
		locSig = rx.New(defTag)
	}

	b := NewBundle(defTag)
	loaded := make(map[string]bool, len(initial))
	for loc, cat := range initial {
		norm := normalizeTag(loc)
		if norm == "" {
			continue
		}
		b.AddCatalog(norm, cat)
		loaded[norm] = true
	}

	return &LazyCatalog{
		baseCtx:      ctx,
		bundle:       b,
		localeSig:    locSig,
		loadingSig:   rx.New(false),
		errSig:       rx.NewEqual[error](nil, errorEqual),
		versionSig:   rx.New(uint64(0)),
		loaders:      make(map[string]BundleLoader),
		routeLoaders: make(map[routeKey]BundleLoader),
		loaded:       loaded,
		routeLoaded:  make(map[routeKey]bool),
		inflight:     make(map[flightKey]*inflightCall),
	}
}

func errorEqual(a, b error) bool {
	return a == nil && b == nil
}

// Bundle returns the underlying multi-locale Bundle populated by this LazyCatalog.
func (lc *LazyCatalog) Bundle() *Bundle {
	if lc == nil {
		return nil
	}
	return lc.bundle
}

// Context binds the LazyCatalog's Bundle and reactive locale signal onto ctx
// so package-level helpers (T, BindT, Plural, BindPlural, BindDir, Locale)
// resolve against this LazyCatalog.
func (lc *LazyCatalog) Context(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if lc == nil {
		return ctx
	}
	ctx = WithBundle(ctx, lc.bundle)
	ctx = withLocaleSignal(ctx, lc.localeSig)
	return ctx
}

// Locale returns the reactive Read[string] for the active locale.
func (lc *LazyCatalog) Locale() rx.Read[string] {
	if lc == nil {
		return rx.Const("en")
	}
	return lc.localeSig
}

// Loading returns a reactive getter reporting whether any locale or route
// bundle load is currently in flight.
func (lc *LazyCatalog) Loading() rx.Getter[bool] {
	return func(t *rx.Track) bool {
		if lc == nil {
			return false
		}
		return lc.loadingSig.Get(t)
	}
}

// Error returns a reactive getter reporting the latest bundle loading error, or
// nil when idle or after a subsequent load succeeds.
func (lc *LazyCatalog) Error() rx.Getter[error] {
	return func(t *rx.Track) error {
		if lc == nil {
			return nil
		}
		return lc.errSig.Get(t)
	}
}

// Loaded reports whether the base bundle for locale has been loaded.
func (lc *LazyCatalog) Loaded(locale string) bool {
	if lc == nil {
		return false
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return false
	}
	lc.mu.RLock()
	defer lc.mu.RUnlock()
	return lc.loaded[norm]
}

// RouteLoaded reports whether the route-scoped bundle for routePrefix and
// locale has been loaded.
func (lc *LazyCatalog) RouteLoaded(routePrefix, locale string) bool {
	if lc == nil {
		return false
	}
	prefix := normalizeRoutePrefix(routePrefix)
	norm := normalizeTag(locale)
	if prefix == "" || norm == "" {
		return false
	}
	lc.mu.RLock()
	defer lc.mu.RUnlock()
	if lc.routeLoaded[routeKey{prefix: prefix, locale: norm}] {
		return true
	}
	if matched, _, ok := lc.matchRouteLoaderLocked(prefix, norm); ok {
		return lc.routeLoaded[routeKey{prefix: matched, locale: norm}]
	}
	return false
}

// RegisterLoader registers an async loader for the base bundle of locale.
func (lc *LazyCatalog) RegisterLoader(locale string, loader BundleLoader) {
	if lc == nil || loader == nil {
		return
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return
	}
	lc.mu.Lock()
	lc.loaders[norm] = loader
	lc.mu.Unlock()
}

// RegisterRouteLoader registers an async loader for a route-scoped message
// namespace under routePrefix for locale.
func (lc *LazyCatalog) RegisterRouteLoader(routePrefix, locale string, loader BundleLoader) {
	if lc == nil || loader == nil {
		return
	}
	prefix := normalizeRoutePrefix(routePrefix)
	norm := normalizeTag(locale)
	if prefix == "" || norm == "" {
		return
	}
	lc.mu.Lock()
	lc.routeLoaders[routeKey{prefix: prefix, locale: norm}] = loader
	lc.mu.Unlock()
}

// Load ensures the base bundle for locale is loaded and merged into the
// underlying Bundle. Concurrent calls for the same locale coalesce onto a
// single loader invocation.
func (lc *LazyCatalog) Load(ctx context.Context, locale string) error {
	if lc == nil {
		return errNilLazyCatalog
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tag := strings.TrimSpace(locale)
	norm := normalizeTag(tag)
	if norm == "" {
		return errEmptyLocale
	}

	return lc.loadSingleFlight(ctx, tag, norm, func() (flightKey, bool, BundleLoader, error) {
		key := flightKey{kind: flightLocale, locale: norm}
		if lc.loaded[norm] {
			return key, true, nil, nil
		}
		loader := lc.loaders[norm]
		if loader == nil {
			return key, false, nil, errNoBundleLoader
		}
		return key, false, loader, nil
	}, func(flightKey) {
		lc.loaded[norm] = true
	})
}

// LoadRoute ensures the route-scoped bundle for routePrefix and locale is
// loaded and merged into the underlying Bundle. Once loaded it is idempotent,
// and concurrent calls coalesce onto a single loader invocation.
func (lc *LazyCatalog) LoadRoute(ctx context.Context, routePrefix, locale string) error {
	if lc == nil {
		return errNilLazyCatalog
	}
	if ctx == nil {
		ctx = context.Background()
	}
	prefix := normalizeRoutePrefix(routePrefix)
	if prefix == "" {
		return errEmptyRoutePrefix
	}
	tag := strings.TrimSpace(locale)
	norm := normalizeTag(tag)
	if norm == "" {
		return errEmptyLocale
	}

	return lc.loadSingleFlight(ctx, tag, norm, func() (flightKey, bool, BundleLoader, error) {
		if matched, loader, ok := lc.matchRouteLoaderLocked(prefix, norm); ok {
			key := flightKey{kind: flightRoute, prefix: matched, locale: norm}
			if lc.routeLoaded[routeKey{prefix: matched, locale: norm}] {
				return key, true, nil, nil
			}
			return key, false, loader, nil
		}
		key := flightKey{kind: flightRoute, prefix: prefix, locale: norm}
		if lc.routeLoaded[routeKey{prefix: prefix, locale: norm}] {
			return key, true, nil, nil
		}
		return key, false, nil, errNoRouteLoader
	}, func(key flightKey) {
		lc.routeLoaded[routeKey{prefix: key.prefix, locale: norm}] = true
	})
}

// SwitchLocale ensures locale is loaded before atomically updating the reactive
// locale signal, preventing missing-key flashes during async transitions.
func (lc *LazyCatalog) SwitchLocale(ctx context.Context, locale string) error {
	if lc == nil {
		return errNilLazyCatalog
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tag := strings.TrimSpace(locale)
	if normalizeTag(tag) == "" {
		return errEmptyLocale
	}
	if err := lc.Load(ctx, tag); err != nil {
		return err
	}

	lc.pubMu.Lock()
	defer lc.pubMu.Unlock()

	rx.Batch(lc.batchContext(ctx), func() {
		lc.localeSig.Set(tag)
		if sig := localeSignalFrom(ctx); sig != nil && sig != lc.localeSig {
			sig.Set(tag)
		}
	})
	return nil
}

// BindT returns a reactive getter that resolves key for the current locale and
// re-evaluates whenever the active locale or loaded bundle contents change.
func (lc *LazyCatalog) BindT(ctx context.Context, key string, args ...Arg) rx.Getter[string] {
	return func(t *rx.Track) string {
		if lc == nil {
			return resolveMessage(ctx, Locale(ctx).Get(t), key, args)
		}
		_ = lc.versionSig.Get(t)
		loc := lc.localeSig.Get(t)
		tmpl := key
		ruleLocale := loc
		if resolved, matchedLoc, found := lc.bundle.lookupMessage(loc, key); found {
			tmpl = resolved
			ruleLocale = matchedLoc
		}
		return formatMessage(ruleLocale, loc, tmpl, args, Arg{}, false)
	}
}

func (lc *LazyCatalog) loadSingleFlight(
	ctx context.Context,
	argLocale string,
	normLocale string,
	resolveLocked func() (key flightKey, alreadyLoaded bool, loader BundleLoader, err error),
	markLoadedLocked func(key flightKey),
) error {
	lc.mu.Lock()
	key, alreadyLoaded, loader, resolveErr := resolveLocked()
	if alreadyLoaded {
		lc.mu.Unlock()
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		lc.mu.Unlock()
		return ctxErr
	}

	call := lc.inflight[key]
	var loaderCtx context.Context
	startLoader := false
	if call == nil {
		if resolveErr != nil {
			lc.lastErr = resolveErr
			lc.mu.Unlock()
			lc.publishState(ctx)
			return resolveErr
		}
		var cancelLoader context.CancelFunc
		loaderCtx, cancelLoader = context.WithCancel(context.WithoutCancel(ctx))
		call = &inflightCall{
			done:    make(chan struct{}),
			cancel:  cancelLoader,
			counted: true,
		}
		lc.inflight[key] = call
		lc.activeLoads++
		lc.lastErr = nil
		startLoader = true
	}
	call.waiters++
	lc.mu.Unlock()

	if startLoader {
		lc.publishState(ctx)
		go func() {
			defer call.cancel()
			cat, err := loader(loaderCtx, argLocale)

			lc.mu.Lock()
			abandoned := call.abandoned
			if !abandoned {
				if err == nil {
					lc.bundle.AddCatalog(normLocale, cat)
					markLoadedLocked(key)
					lc.catalogVer++
					lc.lastErr = nil
				} else {
					lc.lastErr = err
				}
				if lc.inflight[key] == call {
					delete(lc.inflight, key)
				}
				if call.counted {
					lc.activeLoads--
					call.counted = false
				}
			}
			lc.mu.Unlock()

			if !abandoned {
				lc.publishState(ctx)
			}
			call.err = err
			close(call.done)
		}()
	}

	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		abandon := false
		lc.mu.Lock()
		call.waiters--
		if call.waiters == 0 && !call.abandoned && lc.inflight[key] == call {
			delete(lc.inflight, key)
			call.abandoned = true
			if call.counted {
				lc.activeLoads--
				call.counted = false
			}
			lc.lastErr = ctx.Err()
			abandon = true
		}
		lc.mu.Unlock()
		if abandon {
			call.cancel()
			lc.publishState(ctx)
		}
		return ctx.Err()
	}
}

func (lc *LazyCatalog) matchRouteLoaderLocked(prefix, normLocale string) (string, BundleLoader, bool) {
	if l, ok := lc.routeLoaders[routeKey{prefix: prefix, locale: normLocale}]; ok {
		return prefix, l, true
	}
	bestPrefix := ""
	var bestLoader BundleLoader
	for rk, l := range lc.routeLoaders {
		if rk.locale != normLocale {
			continue
		}
		if hasRoutePrefix(prefix, rk.prefix) && len(rk.prefix) > len(bestPrefix) {
			bestPrefix = rk.prefix
			bestLoader = l
		}
	}
	if bestLoader != nil {
		return bestPrefix, bestLoader, true
	}
	return "", nil, false
}

func (lc *LazyCatalog) publishState(ctx context.Context) {
	lc.pubMu.Lock()
	defer lc.pubMu.Unlock()

	lc.mu.Lock()
	isLoading := lc.activeLoads > 0
	lastErr := lc.lastErr
	ver := lc.catalogVer
	lc.mu.Unlock()

	rx.Batch(lc.batchContext(ctx), func() {
		lc.loadingSig.Set(isLoading)
		lc.errSig.Set(lastErr)
		lc.versionSig.Set(ver)
	})
}

func (lc *LazyCatalog) batchContext(ctx context.Context) context.Context {
	if ctx != nil {
		if rt, ok := rx.RuntimeFromContext(ctx); ok && rt != nil {
			return ctx
		}
	}
	return lc.baseCtx
}

func normalizeRoutePrefix(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
		if p == "" {
			return "/"
		}
	}
	return p
}

func hasRoutePrefix(path, prefix string) bool {
	if prefix == "/" {
		return strings.HasPrefix(path, "/")
	}
	if path == prefix {
		return true
	}
	return len(path) > len(prefix) && strings.HasPrefix(path, prefix) && path[len(prefix)] == '/'
}
