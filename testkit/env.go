//go:build !js || !wasm

package testkit

import (
	"bytes"
	"context"
	"net/http"
	"runtime"
	"runtime/pprof"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// Option configures an Env created with New.
type Option interface {
	applyEnv(*envConfig)
}

type envOptionFn func(*envConfig)

func (f envOptionFn) applyEnv(c *envConfig) { f(c) }

type envConfig struct {
	app        *app.App
	initialURL string
	locale     string
	localeSet  bool
	headers    http.Header
}

// WithApp attaches an *app.App to the test environment for MountApp, SSR and
// hydration tests.
func WithApp(a *app.App) Option {
	return envOptionFn(func(c *envConfig) {
		c.app = a
	})
}

// InitialURL sets the initial URL path for the test environment (default "/").
func InitialURL(url string) Option {
	return envOptionFn(func(c *envConfig) {
		c.initialURL = url
	})
}

// WithLocale sets the initial BCP-47 locale for SSR and client context (default
// "en"). Without it, MountApp starts in the app's own default locale
// (app.WithI18n), as a browser does.
func WithLocale(tag string) Option {
	return envOptionFn(func(c *envConfig) {
		c.locale = tag
		c.localeSet = tag != ""
	})
}

// WithHeaders sets default HTTP request headers sent during RenderSSR and HydrateSSR.
func WithHeaders(h http.Header) Option {
	return envOptionFn(func(c *envConfig) {
		if h != nil {
			c.headers = h.Clone()
		}
	})
}

// Env is an isolated full-stack test environment owning a reactive Runtime,
// Root Owner, deterministic fakes (RPC, parallel, clock, storage, PWA,
// observers, reduced motion), and leak tracking.
type Env struct {
	t          testing.TB
	app        *app.App
	initialURL string
	locale     string
	localeSet  bool
	headers    http.Header

	ctx        context.Context
	rootOwner  *rx.Owner
	rt         *rx.Runtime
	storage    *storage.Storage
	pwaCtrl    *pwa.Controller
	obsMocks   *observers.Mocks
	reducedSig *rx.Signal[bool]
	frameSched *graphics.FrameScheduler
	clock      *FakeClock

	gate drawGate

	mu              sync.Mutex
	rpcMocks        map[string]rpcMockHandler
	taskMocks       map[string]taskMockHandler
	doms            []*TestDOM
	disposed        bool
	leakAssert      bool
	startGoroutines map[uint64]struct{}
	settleTimeout   time.Duration
}

// New creates an isolated test Env and registers automatic cleanup via t.Cleanup.
func New(t testing.TB, opts ...Option) *Env {
	t.Helper()

	cfg := envConfig{
		initialURL: "/",
		locale:     "en",
	}
	for _, opt := range opts {
		if opt != nil {
			opt.applyEnv(&cfg)
		}
	}
	if cfg.initialURL == "" {
		cfg.initialURL = "/"
	}
	if cfg.locale == "" {
		cfg.locale = "en"
	}

	ctx, rootOwner := rx.NewRootContext(context.Background())
	rt := rootOwner.Runtime()

	st := storage.NewMemoryStorage()
	pwaCtrl := pwa.NewController()
	obsMocks := observers.NewMocks()
	reducedSig := rx.New(false)
	frameSched := graphics.NewFrameScheduler()

	e := &Env{
		t:               t,
		app:             cfg.app,
		initialURL:      cfg.initialURL,
		locale:          cfg.locale,
		localeSet:       cfg.localeSet,
		headers:         cfg.headers,
		rootOwner:       rootOwner,
		startGoroutines: snapshotGoroutineIDs(),
		rt:              rt,
		storage:         st,
		pwaCtrl:         pwaCtrl,
		obsMocks:        obsMocks,
		reducedSig:      reducedSig,
		frameSched:      frameSched,
		rpcMocks:        make(map[string]rpcMockHandler),
		taskMocks:       make(map[string]taskMockHandler),
	}
	rxinternal.SetFlushWatch(rt, e.gate.flushChanged)
	e.clock = &FakeClock{
		now:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		sched: frameSched,
		rt:    rt,
	}

	ctx = i18n.WithLocale(ctx, cfg.locale)
	ctx = rpc.WithQueryCache(ctx)
	ctx = rpc.WithTransport(ctx, e.dispatchRPC)
	ctx = storage.WithStorage(ctx, st)
	ctx = pwa.WithController(ctx, pwaCtrl)
	ctx = observers.WithMocks(ctx, obsMocks)
	ctx = anim.WithReducedMotion(ctx, reducedSig)
	ctx = anim.WithFrameScheduler(ctx, frameSched)
	ctx = parallel.WithTaskInterceptor(ctx, e.interceptTask)
	e.ctx = ctx

	t.Cleanup(func() {
		e.dispose()
	})

	return e
}

// Ctx returns the environment's root reactive context carrying all fakes and
// isolated runtime services.
func (e *Env) Ctx() context.Context {
	return e.ctx
}

// Flush synchronously drains all pending reactive computations in the environment.
//
// When another goroutine is drawing the page, as when an answer arrives, Flush
// waits for it, because in a browser a drawing is over before a test can go on.
// The queries and actions of TestDOM and TestEl do the same. A drawing that
// itself waits for the test is given up on after two seconds.
func (e *Env) Flush() {
	e.flushWithin(drawWaitLimit)
}

// flushWithin is Flush that waits at most limit for another goroutine's drawing.
func (e *Env) flushWithin(limit time.Duration) {
	if e == nil || e.rt == nil {
		return
	}
	runtime.Gosched()
	e.gate.wait(limit)
	e.rt.Flush()
	// The flush above does nothing when another goroutine got there first.
	e.gate.wait(limit)
}

// Clock returns the deterministic FakeClock bound to this environment.
func (e *Env) Clock() *FakeClock {
	return e.clock
}

// SetOnline updates the simulated network connectivity state for pwa.Online.
func (e *Env) SetOnline(online bool) {
	if e == nil || e.pwaCtrl == nil {
		return
	}
	e.pwaCtrl.SetOnline(online)
	e.Flush()
}

// SetReducedMotion updates the simulated prefers-reduced-motion state for
// anim.MotionPreference and observers.MediaQuery.
func (e *Env) SetReducedMotion(reduced bool) {
	if e == nil {
		return
	}
	if e.reducedSig != nil {
		e.reducedSig.Set(reduced)
	}
	if e.obsMocks != nil {
		e.obsMocks.SetReducedMotion(reduced)
	}
	e.Flush()
}

// Storage returns the isolated in-memory storage backend for this environment.
func (e *Env) Storage() *storage.Storage {
	return e.storage
}

// PWAController returns the isolated PWA controller for this environment.
func (e *Env) PWAController() *pwa.Controller {
	return e.pwaCtrl
}

// Observers returns the isolated observer mocks controller for this environment.
func (e *Env) Observers() *observers.Mocks {
	return e.obsMocks
}

func (e *Env) registerDOM(dom *TestDOM) {
	if e == nil || dom == nil {
		return
	}
	e.mu.Lock()
	e.doms = append(e.doms, dom)
	e.mu.Unlock()
}

// disposeResources tears down the DOMs and the root owner. It returns the number
// of rx.Owner children still attached to the root after the DOMs are gone, which
// is zero unless user code created an owner it never disposed.
func (e *Env) disposeResources() (liveOwners int) {
	e.mu.Lock()
	if e.disposed {
		e.mu.Unlock()
		return 0
	}
	e.disposed = true
	doms := append([]*TestDOM(nil), e.doms...)
	e.doms = nil
	e.mu.Unlock()

	for _, dom := range doms {
		dom.dispose()
	}
	if e.rootOwner == nil {
		return 0
	}
	liveOwners = e.rootOwner.LiveChildCount()
	e.rootOwner.Dispose()
	return liveOwners
}

func (e *Env) dispose() {
	e.disposeResources()
	if e.frameSched != nil {
		e.frameSched.Close()
	}
}

// AssertNoLeaks disposes all reactive owners and attached resources in the
// environment and verifies zero leaked owners, frame subscribers, or goroutines
// (including pprof.Lookup("goroutineleak") when enabled).
func (e *Env) AssertNoLeaks() {
	if e == nil {
		return
	}
	if e.t != nil {
		e.t.Helper()
	}

	liveOwners := e.disposeResources()
	runtime.Gosched()

	var leakedFrames int
	if e.frameSched != nil {
		leakedFrames = e.frameSched.ActiveCount()
		e.frameSched.Close()
	}

	if liveOwners != 0 {
		e.t.Fatalf("testkit: leaked %d live rx.Owner(s)", liveOwners)
	}
	if leakedFrames != 0 {
		e.t.Fatalf("testkit: leaked %d active frame scheduler subscriber(s)", leakedFrames)
	}

	prof := pprof.Lookup("goroutineleak")
	if prof == nil {
		e.t.Logf("testkit: goroutineleak profile unavailable in %s; goroutine leak check uses a settled runtime.NumGoroutine comparison", runtime.Version())
		e.checkGoroutineBaseline()
		return
	}
	var buf bytes.Buffer
	// WriteTo triggers runtime_goroutineLeakGC(); prof.Count() alone does not.
	// debug=1 writes only leaked goroutine stacks (debug=2 dumps all goroutines).
	if err := prof.WriteTo(&buf, 1); err == nil {
		if count := parseGoroutineLeakTotal(buf.Bytes()); count > 0 {
			e.t.Fatalf("testkit: detected %d leaked goroutine(s):\n%s", count, buf.String())
		}
	}
}

// goroutineSettleTimeout bounds how long AssertNoLeaks waits for goroutines
// that are exiting after disposal before it reports them as leaked.
const goroutineSettleTimeout = 2 * time.Second

// maxLeakStackBytes caps the stack dump included in a goroutine leak failure.
const maxLeakStackBytes = 16 << 10

// checkGoroutineBaseline is the fallback goroutine check used when the
// goroutineleak profile is unavailable (Go 1.25). Goroutines that are still
// winding down after disposal are given goroutineSettleTimeout to exit; only
// goroutines still above the baseline recorded in New are reported, with their
// stacks.
func (e *Env) checkGoroutineBaseline() {
	if e.t != nil {
		e.t.Helper()
	}
	timeout := goroutineSettleTimeout
	if e.settleTimeout > 0 {
		timeout = e.settleTimeout
	}
	extra, stacks := awaitNewGoroutinesExit(e.startGoroutines, timeout)
	if extra > 0 {
		e.t.Fatalf("testkit: detected %d additional goroutine(s) still running %v after disposal (goroutineleak profile unavailable in %s):\n%s", extra, timeout, runtime.Version(), stacks)
	}
}

func parseGoroutineLeakTotal(b []byte) int {
	const prefix = "goroutineleak profile: total "
	if !bytes.HasPrefix(b, []byte(prefix)) {
		return 0
	}
	n := 0
	for _, c := range b[len(prefix):] {
		if c == '\n' || c == '\r' || c == ' ' {
			break
		}
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
