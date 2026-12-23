//go:build !js || !wasm

package pwa

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type controllerCtxKey struct{}

// Controller provides injectable PWA state (online status, service worker
// lifecycle, install prompt, launch queue, and background sync) for isolated
// native and testkit unit tests.
type Controller struct {
	mu              sync.Mutex
	onlineSig       *rx.Signal[bool]
	updateSig       *rx.Signal[bool]
	stateSig        *rx.Signal[WorkerState]
	canInstSig      *rx.Signal[bool]
	acceptInst      bool
	applied         bool
	unreg           bool
	locks           map[string]*sync.Mutex
	nextBCID        uint64
	bcListeners     map[string]map[uint64]func()
	bgSyncSupported bool
	bgSyncTags      []string
	periodicSyncs   map[string]time.Duration
	nextSyncID      uint64
	bgSyncListeners map[string]map[uint64]func()
	nextLaunchID    uint64
	launchListeners map[uint64]func(LaunchParams)
	pendingLaunches []LaunchParams
}

var defaultController = NewController()

// NewController creates a new isolated PWA Controller defaulting to online=true.
func NewController() *Controller {
	return &Controller{
		onlineSig:       rx.New(true),
		updateSig:       rx.New(false),
		stateSig:        rx.New(WorkerState{}),
		canInstSig:      rx.New(false),
		locks:           make(map[string]*sync.Mutex),
		bcListeners:     make(map[string]map[uint64]func()),
		bgSyncSupported: true,
		periodicSyncs:   make(map[string]time.Duration),
		bgSyncListeners: make(map[string]map[uint64]func()),
		launchListeners: make(map[uint64]func(LaunchParams)),
	}
}

// WithController attaches c to ctx.
func WithController(ctx context.Context, c *Controller) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, controllerCtxKey{}, c)
}

func controllerFromContext(ctx context.Context) *Controller {
	if ctx != nil {
		if c, ok := ctx.Value(controllerCtxKey{}).(*Controller); ok && c != nil {
			return c
		}
	}
	return defaultController
}

// SetOnline updates the reactive Online signal (used by testkit.SetOnline).
func (c *Controller) SetOnline(online bool) {
	c.onlineSig.Set(online)
}

// TriggerUpdateAvailable simulates a waiting service worker update.
func (c *Controller) TriggerUpdateAvailable() {
	c.SetWorkerState(WorkerState{Phase: WorkerWaiting})
}

// SetWorkerState simulates what Registration.State reports, such as a failed
// installation. An update is available in the phase WorkerWaiting only.
func (c *Controller) SetWorkerState(s WorkerState) {
	c.stateSig.Set(s)
	c.updateSig.Set(s.Phase == WorkerWaiting)
}

// SetInstallable configures the simulated beforeinstallprompt state.
func (c *Controller) SetInstallable(canInstall, accepted bool) {
	c.mu.Lock()
	c.acceptInst = accepted
	c.mu.Unlock()
	c.canInstSig.Set(canInstall)
}

// UpdateApplied reports whether ApplyUpdate was called.
func (c *Controller) UpdateApplied() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.applied
}

// Unregistered reports whether Unregister was called.
func (c *Controller) Unregistered() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.unreg
}

// SetBackgroundSyncSupported controls whether RegisterBackgroundSync and
// RegisterPeriodicSync succeed or return ErrUnavailable on this Controller.
func (c *Controller) SetBackgroundSyncSupported(supported bool) {
	c.mu.Lock()
	c.bgSyncSupported = supported
	c.mu.Unlock()
}

// BackgroundSyncTags returns a copy of all registered background sync tags.
func (c *Controller) BackgroundSyncTags() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.bgSyncTags))
	copy(out, c.bgSyncTags)
	return out
}

// PeriodicSyncs returns a copy of registered periodic background sync tags and intervals.
func (c *Controller) PeriodicSyncs() map[string]time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]time.Duration, len(c.periodicSyncs))
	for k, v := range c.periodicSyncs {
		out[k] = v
	}
	return out
}

// TriggerBackgroundSync simulates a service worker "sync" event for tag,
// notifying any listeners (such as MutationQueue) registered for tag.
func (c *Controller) TriggerBackgroundSync(tag string) {
	c.mu.Lock()
	byID := c.bgSyncListeners[tag]
	listeners := make([]func(), 0, len(byID))
	for _, fn := range byID {
		listeners = append(listeners, fn)
	}
	c.mu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn()
		}
	}
}

// TriggerLaunch simulates a browser window.launchQueue event. If no consumer
// is currently registered, params is buffered until OnLaunchQueue is called.
func (c *Controller) TriggerLaunch(params LaunchParams) {
	cp := LaunchParams{
		TargetURL: params.TargetURL,
		FileNames: append([]string(nil), params.FileNames...),
	}
	c.mu.Lock()
	if len(c.launchListeners) == 0 {
		c.pendingLaunches = append(c.pendingLaunches, cp)
		c.mu.Unlock()
		return
	}
	listeners := make([]func(LaunchParams), 0, len(c.launchListeners))
	for _, fn := range c.launchListeners {
		listeners = append(listeners, fn)
	}
	c.mu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn(cp)
		}
	}
}

// OnLaunchQueue registers a consumer for Web Launch Handler API events
// (window.launchQueue). Buffered launches on ctx's Controller are delivered
// immediately, and the consumer is detached when ctx or its rx.Owner ends.
func OnLaunchQueue(ctx context.Context, fn func(LaunchParams)) {
	if fn == nil || (ctx != nil && ctx.Err() != nil) {
		return
	}
	ctrl := controllerFromContext(ctx)
	ctrl.mu.Lock()
	ctrl.nextLaunchID++
	id := ctrl.nextLaunchID
	ctrl.launchListeners[id] = fn
	pending := ctrl.pendingLaunches
	ctrl.pendingLaunches = nil
	ctrl.mu.Unlock()

	for _, lp := range pending {
		fn(lp)
	}

	registerCleanup(ctx, func() {
		ctrl.mu.Lock()
		delete(ctrl.launchListeners, id)
		ctrl.mu.Unlock()
	})
}

// RegisterBackgroundSync registers a one-shot Background Sync tag on ctx's Controller.
func RegisterBackgroundSync(ctx context.Context, tag string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if tag == "" {
		return ErrInvalidSyncTag
	}
	ctrl := controllerFromContext(ctx)
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if !ctrl.bgSyncSupported {
		return ErrUnavailable
	}
	ctrl.bgSyncTags = append(ctrl.bgSyncTags, tag)
	return nil
}

// RegisterPeriodicSync registers a Periodic Background Sync tag and minimum
// interval on ctx's Controller.
func RegisterPeriodicSync(ctx context.Context, tag string, minInterval time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if tag == "" {
		return ErrInvalidSyncTag
	}
	if minInterval <= 0 {
		return ErrInvalidSyncInterval
	}
	ctrl := controllerFromContext(ctx)
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if !ctrl.bgSyncSupported {
		return ErrUnavailable
	}
	ctrl.periodicSyncs[tag] = minInterval
	return nil
}

func registerBackgroundSyncBestEffort(ctx context.Context, tag string) {
	if ctx == nil || ctx.Err() != nil || tag == "" {
		return
	}
	_ = RegisterBackgroundSync(ctx, tag)
}

func onBackgroundSync(ctx context.Context, tag string, fn func()) {
	if fn == nil || tag == "" || (ctx != nil && ctx.Err() != nil) {
		return
	}
	ctrl := controllerFromContext(ctx)
	ctrl.mu.Lock()
	ctrl.nextSyncID++
	id := ctrl.nextSyncID
	if ctrl.bgSyncListeners[tag] == nil {
		ctrl.bgSyncListeners[tag] = make(map[uint64]func())
	}
	ctrl.bgSyncListeners[tag][id] = fn
	ctrl.mu.Unlock()

	registerCleanup(ctx, func() {
		ctrl.mu.Lock()
		if byID := ctrl.bgSyncListeners[tag]; byID != nil {
			delete(byID, id)
			if len(byID) == 0 {
				delete(ctrl.bgSyncListeners, tag)
			}
		}
		ctrl.mu.Unlock()
	})
}

// Registration represents a registered service worker.
type Registration struct {
	swURL string
	ctrl  *Controller
}

// Register registers the service worker at swURL without auto-skipWaiting.
func Register(ctx context.Context, swURL string) (*Registration, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateSWURL(swURL); err != nil {
		return nil, err
	}
	ctrl := controllerFromContext(ctx)
	if ctrl.stateSig.Peek().Phase == WorkerNone {
		ctrl.stateSig.Set(WorkerState{Phase: WorkerActive})
	}
	return &Registration{swURL: swURL, ctrl: ctrl}, nil
}

// IsUpdateAvailable reports reactively whether a waiting service worker update exists.
func (r *Registration) IsUpdateAvailable(t *rx.Track) bool {
	return r.ctrl.updateSig.Get(t)
}

// State returns reactively the phase of the newest service worker, with the
// reason when its installation failed.
func (r *Registration) State(t *rx.Track) WorkerState {
	return r.ctrl.stateSig.Get(t)
}

// ApplyUpdate lets the waiting service worker take over and returns nil when it
// controls the page. In a browser it blocks until then, so call it in app.Go or
// rx.Action; here the simulated worker takes over at once.
func (r *Registration) ApplyUpdate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.ctrl.mu.Lock()
	r.ctrl.applied = true
	r.ctrl.mu.Unlock()
	r.ctrl.updateSig.Set(false)
	if r.ctrl.stateSig.Peek().Phase == WorkerWaiting {
		r.ctrl.stateSig.Set(WorkerState{Phase: WorkerActive})
	}
	return nil
}

// Unregister unregisters the service worker.
func (r *Registration) Unregister(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.ctrl.mu.Lock()
	r.ctrl.unreg = true
	r.ctrl.mu.Unlock()
	r.ctrl.SetWorkerState(WorkerState{})
	return nil
}

// InstallPrompt exposes reactive PWA install availability and prompt triggering.
type InstallPrompt struct {
	ctrl *Controller
}

// Install returns an InstallPrompt bound to ctx's Controller.
func Install(ctx context.Context) *InstallPrompt {
	return &InstallPrompt{ctrl: controllerFromContext(ctx)}
}

// CanInstall reports reactively whether the app can be installed.
func (p *InstallPrompt) CanInstall(t *rx.Track) bool {
	return p.ctrl.canInstSig.Get(t)
}

// Prompt displays the simulated install prompt and returns whether it was accepted.
func (p *InstallPrompt) Prompt(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !p.ctrl.canInstSig.Peek() {
		return false, ErrNoInstallPrompt
	}
	p.ctrl.mu.Lock()
	accepted := p.ctrl.acceptInst
	p.ctrl.mu.Unlock()
	if accepted {
		p.ctrl.canInstSig.Set(false)
	}
	return accepted, nil
}

// Online returns a getter reflecting network connectivity.
func Online(ctx context.Context) rx.Getter[bool] {
	return controllerFromContext(ctx).onlineSig.Get
}

type leaderCoord interface {
	withLock(ctx context.Context, fn func() error) error
	notify()
	close()
}

type nativeLeaderCoord struct {
	ctrl   *Controller
	name   string
	mu     *sync.Mutex
	bcID   uint64
	hasBC  bool
	closed bool
}

func newLeaderCoord(ctx context.Context, name string, onBroadcast func()) leaderCoord {
	c := controllerFromContext(ctx)
	c.mu.Lock()
	m, ok := c.locks[name]
	if !ok {
		m = &sync.Mutex{}
		c.locks[name] = m
	}
	var bcID uint64
	hasBC := false
	if onBroadcast != nil {
		c.nextBCID++
		bcID = c.nextBCID
		if c.bcListeners[name] == nil {
			c.bcListeners[name] = make(map[uint64]func())
		}
		c.bcListeners[name][bcID] = onBroadcast
		hasBC = true
	}
	c.mu.Unlock()
	return &nativeLeaderCoord{
		ctrl:  c,
		name:  name,
		mu:    m,
		bcID:  bcID,
		hasBC: hasBC,
	}
}

func (l *nativeLeaderCoord) withLock(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return fn()
}

func (l *nativeLeaderCoord) notify() {
	l.ctrl.mu.Lock()
	byID := l.ctrl.bcListeners[l.name]
	listeners := make([]func(), 0, len(byID))
	for _, fn := range byID {
		listeners = append(listeners, fn)
	}
	l.ctrl.mu.Unlock()
	for _, fn := range listeners {
		if fn != nil {
			fn()
		}
	}
}

func (l *nativeLeaderCoord) close() {
	if l == nil || l.ctrl == nil {
		return
	}
	l.ctrl.mu.Lock()
	if !l.closed && l.hasBC {
		l.closed = true
		if byID := l.ctrl.bcListeners[l.name]; byID != nil {
			delete(byID, l.bcID)
			if len(byID) == 0 {
				delete(l.ctrl.bcListeners, l.name)
			}
		}
	}
	l.ctrl.mu.Unlock()
}
