//go:build !js || !wasm

package pwa

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type controllerCtxKey struct{}

// Controller provides injectable PWA state (online status, service worker
// lifecycle, install prompt) for isolated native and testkit unit tests.
type Controller struct {
	mu          sync.Mutex
	onlineSig   *rx.Signal[bool]
	updateSig   *rx.Signal[bool]
	canInstSig  *rx.Signal[bool]
	acceptInst  bool
	applied     bool
	unreg       bool
	locks       map[string]*sync.Mutex
	nextBCID    uint64
	bcListeners map[string]map[uint64]func()
}

var defaultController = NewController()

// NewController creates a new isolated PWA Controller defaulting to online=true.
func NewController() *Controller {
	return &Controller{
		onlineSig:   rx.New(true),
		updateSig:   rx.New(false),
		canInstSig:  rx.New(false),
		locks:       make(map[string]*sync.Mutex),
		bcListeners: make(map[string]map[uint64]func()),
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
	c.updateSig.Set(true)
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
	if swURL == "" {
		return nil, ErrInvalidURL
	}
	return &Registration{
		swURL: swURL,
		ctrl:  controllerFromContext(ctx),
	}, nil
}

// UpdateAvailable reports reactively whether a waiting service worker update exists.
func (r *Registration) UpdateAvailable() rx.Read[bool] {
	return r.ctrl.updateSig
}

// ApplyUpdate activates the waiting service worker (simulating SKIP_WAITING).
func (r *Registration) ApplyUpdate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.ctrl.mu.Lock()
	r.ctrl.applied = true
	r.ctrl.mu.Unlock()
	r.ctrl.updateSig.Set(false)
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
func (p *InstallPrompt) CanInstall() rx.Read[bool] {
	return p.ctrl.canInstSig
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

// Online returns a reactive rx.Read[bool] reflecting network connectivity.
func Online(ctx context.Context) rx.Read[bool] {
	return controllerFromContext(ctx).onlineSig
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
