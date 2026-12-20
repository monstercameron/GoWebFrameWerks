//go:build js && wasm

package pwa

import (
	"context"
	"errors"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// Controller is a no-op handle on js/wasm where browser APIs are used directly.
type Controller struct{}

// NewController returns a Controller handle for API parity with native builds.
func NewController() *Controller {
	return &Controller{}
}

// WithController returns ctx unchanged on js/wasm.
func WithController(ctx context.Context, _ *Controller) context.Context {
	return ctx
}

// Registration represents a browser ServiceWorkerRegistration.
type Registration struct {
	jsReg       js.Value
	updateAvail *rx.Signal[bool]
	waitingSW   js.Value
	mu          sync.Mutex
	disposed    bool
	nextID      uint64
	cleanups    map[uint64]func()
}

// Register registers the service worker at swURL without calling skipWaiting automatically.
func Register(ctx context.Context, swURL string) (*Registration, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateSWURL(swURL); err != nil {
		return nil, err
	}
	nav, ok := safeGetJS(nil, "navigator")
	if !ok {
		return nil, ErrUnavailable
	}
	sw, ok := safeGetJS(nav, "serviceWorker")
	if !ok {
		return nil, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "pwa.Register")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	jsReg, err := awaitPromise(ctx, sw.Call("register", swURL))
	if err != nil {
		return nil, err
	}

	r := &Registration{
		jsReg:       jsReg,
		updateAvail: rx.New(false),
		cleanups:    make(map[uint64]func()),
	}
	if w := jsReg.Get("waiting"); !w.IsUndefined() && !w.IsNull() {
		r.waitingSW = w
		r.updateAvail.Set(true)
	}

	var onUpdateFound js.Func
	var updateFoundOnce sync.Once
	onUpdateFound = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		r.mu.Lock()
		if r.disposed {
			r.mu.Unlock()
			return nil
		}
		r.mu.Unlock()

		installing := jsReg.Get("installing")
		if installing.IsUndefined() || installing.IsNull() {
			return nil
		}

		var onState js.Func
		var stateOnce sync.Once
		var stateID uint64
		detachState := func() {
			stateOnce.Do(func() {
				r.mu.Lock()
				if r.cleanups != nil {
					delete(r.cleanups, stateID)
				}
				r.mu.Unlock()
				installing.Call("removeEventListener", "statechange", onState)
				onState.Release()
			})
		}
		onState = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			state := installing.Get("state").String()
			if state == "installed" {
				if !sw.Get("controller").IsNull() {
					r.mu.Lock()
					r.waitingSW = installing
					r.mu.Unlock()
					r.updateAvail.Set(true)
				}
				detachState()
			} else if state == "redundant" {
				detachState()
			}
			return nil
		})

		r.mu.Lock()
		if r.disposed {
			r.mu.Unlock()
			onState.Release()
			return nil
		}
		r.nextID++
		stateID = r.nextID
		r.cleanups[stateID] = detachState
		installing.Call("addEventListener", "statechange", onState)
		r.mu.Unlock()
		return nil
	})
	detachUpdateFound := func() {
		updateFoundOnce.Do(func() {
			jsReg.Call("removeEventListener", "updatefound", onUpdateFound)
			onUpdateFound.Release()
		})
	}
	jsReg.Call("addEventListener", "updatefound", onUpdateFound)
	r.mu.Lock()
	r.nextID++
	r.cleanups[r.nextID] = detachUpdateFound
	r.mu.Unlock()

	registerCleanup(ctx, func() {
		r.mu.Lock()
		r.disposed = true
		cleanups := r.cleanups
		r.cleanups = nil
		r.mu.Unlock()
		for _, fn := range cleanups {
			fn()
		}
	})
	return r, nil
}

// IsUpdateAvailable reports reactively whether a waiting service worker update exists.
func (r *Registration) IsUpdateAvailable(t *rx.Track) bool {
	return r.updateAvail.Get(t)
}

// ApplyUpdate sends a SKIP_WAITING message to the waiting service worker.
func (r *Registration) ApplyUpdate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	w := r.waitingSW
	if w.IsUndefined() || w.IsNull() {
		w = r.jsReg.Get("waiting")
	}
	r.mu.Unlock()
	if w.IsUndefined() || w.IsNull() {
		return nil
	}
	msg := js.Global().Get("Object").New()
	msg.Set("type", "SKIP_WAITING")
	w.Call("postMessage", msg)
	r.updateAvail.Set(false)
	return nil
}

// Unregister unregisters the service worker registration.
func (r *Registration) Unregister(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	devhook.AssertNotInEventDispatch(ctx, "pwa.Unregister")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	_, err := awaitPromise(ctx, r.jsReg.Call("unregister"))
	return err
}

// InstallPrompt captures the browser beforeinstallprompt event.
type InstallPrompt struct {
	mu       sync.Mutex
	canSig   *rx.Signal[bool]
	deferred js.Value
}

// Install listens for beforeinstallprompt and exposes reactive install state.
func Install(ctx context.Context) *InstallPrompt {
	p := &InstallPrompt{
		canSig: rx.New(false),
	}
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return p
	}
	onPrompt := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			args[0].Call("preventDefault")
			p.mu.Lock()
			p.deferred = args[0]
			p.mu.Unlock()
			p.canSig.Set(true)
		}
		return nil
	})
	win.Call("addEventListener", "beforeinstallprompt", onPrompt)
	registerCleanup(ctx, func() {
		win.Call("removeEventListener", "beforeinstallprompt", onPrompt)
		onPrompt.Release()
	})
	return p
}

// CanInstall reports reactively whether an install prompt is available.
func (p *InstallPrompt) CanInstall(t *rx.Track) bool {
	return p.canSig.Get(t)
}

// Prompt shows the deferred install prompt and returns whether the user accepted.
func (p *InstallPrompt) Prompt(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	p.mu.Lock()
	ev := p.deferred
	p.mu.Unlock()
	if ev.IsUndefined() || ev.IsNull() {
		return false, ErrNoInstallPrompt
	}
	devhook.AssertNotInEventDispatch(ctx, "pwa.InstallPrompt.Prompt")
	if jsutil.InEventDispatch(ctx) {
		return false, jsutil.ErrBlockingInEventHandler
	}
	if _, err := awaitPromise(ctx, ev.Call("prompt")); err != nil {
		return false, err
	}
	choice, err := awaitPromise(ctx, ev.Get("userChoice"))
	if err != nil {
		return false, err
	}
	accepted := choice.Get("outcome").String() == "accepted"
	if accepted {
		p.mu.Lock()
		p.deferred = js.Undefined()
		p.mu.Unlock()
		p.canSig.Set(false)
	}
	return accepted, nil
}

// Online returns a getter tracking navigator.onLine.
func Online(ctx context.Context) rx.Getter[bool] {
	initial := true
	nav := js.Global().Get("navigator")
	if !nav.IsUndefined() && !nav.IsNull() {
		onLine := nav.Get("onLine")
		if onLine.Type() == js.TypeBoolean {
			initial = onLine.Bool()
		}
	}
	sig := rx.New(initial)
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return sig.Get
	}
	onOnline := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(true)
		return nil
	})
	onOffline := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sig.Set(false)
		return nil
	})
	win.Call("addEventListener", "online", onOnline)
	win.Call("addEventListener", "offline", onOffline)
	registerCleanup(ctx, func() {
		win.Call("removeEventListener", "online", onOnline)
		win.Call("removeEventListener", "offline", onOffline)
		onOnline.Release()
		onOffline.Release()
	})
	return sig.Get
}

type leaderCoord interface {
	withLock(ctx context.Context, fn func() error) error
	notify()
	close()
}

type wasmLeaderCoord struct {
	lockName string
	bc       js.Value
	onMsg    js.Func
}

func newLeaderCoord(ctx context.Context, name string, onBroadcast func()) leaderCoord {
	c := &wasmLeaderCoord{lockName: name}
	bcCtor := js.Global().Get("BroadcastChannel")
	if bcCtor.Type() == js.TypeFunction {
		c.bc = bcCtor.New(name)
		if onBroadcast != nil {
			c.onMsg = js.FuncOf(func(_ js.Value, _ []js.Value) any {
				onBroadcast()
				return nil
			})
			c.bc.Set("onmessage", c.onMsg)
		}
	}
	return c
}

func (l *wasmLeaderCoord) withLock(ctx context.Context, fn func() error) error {
	devhook.AssertNotInEventDispatch(ctx, "pwa.withLock")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return fn()
	}
	locks := nav.Get("locks")
	if locks.IsUndefined() || locks.IsNull() || locks.Get("request").Type() != js.TypeFunction {
		return fn()
	}

	var (
		fnErr   error
		cb      js.Func
		execFn  js.Func
		hasExec bool
		mu      sync.Mutex
	)
	promiseCtor := js.Global().Get("Promise")
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		var pExec js.Func
		pExec = js.FuncOf(func(_ js.Value, args []js.Value) any {
			resolve := args[0]
			go func() {
				defer resolve.Invoke()
				fnErr = fn()
			}()
			return nil
		})
		mu.Lock()
		execFn = pExec
		hasExec = true
		mu.Unlock()
		return promiseCtor.New(pExec)
	})
	p := locks.Call("request", l.lockName, cb)

	ch := make(chan error, 1)
	var onResolve, onReject js.Func
	var once sync.Once
	releaseAll := func() {
		once.Do(func() {
			cb.Release()
			mu.Lock()
			has := hasExec
			ef := execFn
			mu.Unlock()
			if has {
				ef.Release()
			}
			onResolve.Release()
			onReject.Release()
		})
	}
	onResolve = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		releaseAll()
		ch <- fnErr
		return nil
	})
	onReject = js.FuncOf(func(_ js.Value, args []js.Value) any {
		releaseAll()
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- jsPromiseErr(reason)
		return nil
	})
	p.Call("then", onResolve, onReject)

	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *wasmLeaderCoord) notify() {
	if !l.bc.IsUndefined() && !l.bc.IsNull() {
		l.bc.Call("postMessage", "sync")
	}
}

func (l *wasmLeaderCoord) close() {
	if !l.bc.IsUndefined() && !l.bc.IsNull() {
		l.bc.Call("close")
	}
	if l.onMsg.Truthy() {
		l.onMsg.Release()
	}
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "pwa.awaitPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	ch := make(chan promiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- promiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- promiseResult{err: jsPromiseErr(reason)}
		return nil
	})
	p.Call("then", thenFn, catchFn)

	select {
	case res := <-ch:
		thenFn.Release()
		catchFn.Release()
		return res.val, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), ctx.Err()
	}
}

func jsPromiseErr(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("pwa: promise rejected")
	}
	msg := v.Get("message")
	if msg.Type() == js.TypeString && msg.String() != "" {
		return errors.New("pwa: " + msg.String())
	}
	return errors.New("pwa: " + v.String())
}

func safeGetJS(target any, prop string) (js.Value, bool) {
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func safeCallJS(target js.Value, method string, args ...any) (res js.Value, err error) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	fn, ok := safeGetJS(target, method)
	if !ok || fn.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			res = js.Undefined()
			err = ErrUnavailable
		}
	}()
	return target.Call(method, args...), nil
}

var (
	noopLaunchOnce sync.Once
	noopLaunchFn   js.Func
)

func getNoopLaunchConsumer() js.Func {
	noopLaunchOnce.Do(func() {
		noopLaunchFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			return nil
		})
	})
	return noopLaunchFn
}

// OnLaunchQueue registers a consumer with window.launchQueue.setConsumer when
// supported by the installed PWA runtime.
func OnLaunchQueue(ctx context.Context, fn func(LaunchParams)) {
	if fn == nil || (ctx != nil && ctx.Err() != nil) {
		return
	}
	defer func() {
		_ = recover()
	}()
	lq, ok := safeGetJS(nil, "launchQueue")
	if !ok {
		return
	}
	setConsumer, ok := safeGetJS(lq, "setConsumer")
	if !ok || setConsumer.Type() != js.TypeFunction {
		return
	}

	var mu sync.Mutex
	disposed := false
	consumer := js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer func() {
			_ = recover()
		}()
		mu.Lock()
		if disposed {
			mu.Unlock()
			return nil
		}
		mu.Unlock()

		var params LaunchParams
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			lp := args[0]
			if targetURL, ok := safeGetJS(lp, "targetURL"); ok && targetURL.Type() == js.TypeString {
				params.TargetURL = targetURL.String()
			}
			if files, ok := safeGetJS(lp, "files"); ok {
				if lenVal, ok := safeGetJS(files, "length"); ok && lenVal.Type() == js.TypeNumber {
					n := lenVal.Int()
					if n > 0 {
						params.FileNames = make([]string, 0, n)
						for i := 0; i < n; i++ {
							f := files.Index(i)
							if nameVal, ok := safeGetJS(f, "name"); ok && nameVal.Type() == js.TypeString {
								params.FileNames = append(params.FileNames, nameVal.String())
							}
						}
					}
				}
			}
		}
		fn(params)
		return nil
	})

	if _, err := safeCallJS(lq, "setConsumer", consumer); err != nil {
		consumer.Release()
		return
	}

	registerCleanup(ctx, func() {
		mu.Lock()
		disposed = true
		mu.Unlock()
		_, _ = safeCallJS(lq, "setConsumer", getNoopLaunchConsumer())
		consumer.Release()
	})
}

func readyServiceWorkerRegistration(ctx context.Context) (js.Value, error) {
	nav, ok := safeGetJS(nil, "navigator")
	if !ok {
		return js.Undefined(), ErrUnavailable
	}
	sw, ok := safeGetJS(nav, "serviceWorker")
	if !ok {
		return js.Undefined(), ErrUnavailable
	}
	readyPromise, ok := safeGetJS(sw, "ready")
	if !ok {
		return js.Undefined(), ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "pwa.readyServiceWorkerRegistration")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	return awaitPromise(ctx, readyPromise)
}

// RegisterBackgroundSync registers a one-shot Background Sync tag on the active
// service worker registration via reg.sync.register(tag).
func RegisterBackgroundSync(ctx context.Context, tag string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if tag == "" {
		return ErrInvalidSyncTag
	}
	reg, err := readyServiceWorkerRegistration(ctx)
	if err != nil {
		return err
	}
	syncMgr, ok := safeGetJS(reg, "sync")
	if !ok {
		return ErrUnavailable
	}
	p, err := safeCallJS(syncMgr, "register", tag)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, p)
	return err
}

// RegisterPeriodicSync registers a Periodic Background Sync tag and minimum
// interval on the active service worker registration via reg.periodicSync.register.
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
	reg, err := readyServiceWorkerRegistration(ctx)
	if err != nil {
		return err
	}
	periodicMgr, ok := safeGetJS(reg, "periodicSync")
	if !ok {
		return ErrUnavailable
	}
	objCtor, ok := safeGetJS(nil, "Object")
	if !ok || objCtor.Type() != js.TypeFunction {
		return ErrUnavailable
	}
	opts := objCtor.New()
	opts.Set("minInterval", minInterval.Milliseconds())

	p, err := safeCallJS(periodicMgr, "register", tag, opts)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, p)
	return err
}

func registerBackgroundSyncBestEffort(ctx context.Context, tag string) {
	if ctx == nil || ctx.Err() != nil || tag == "" {
		return
	}
	go func() {
		defer func() {
			_ = recover()
		}()
		_ = RegisterBackgroundSync(context.WithoutCancel(ctx), tag)
	}()
}

func onBackgroundSync(ctx context.Context, tag string, fn func()) {
	if fn == nil || tag == "" || (ctx != nil && ctx.Err() != nil) {
		return
	}
	defer func() {
		_ = recover()
	}()
	nav, ok := safeGetJS(nil, "navigator")
	if !ok {
		return
	}
	sw, ok := safeGetJS(nav, "serviceWorker")
	if !ok {
		return
	}
	onMsg := js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer func() {
			_ = recover()
		}()
		if len(args) == 0 || args[0].IsUndefined() || args[0].IsNull() {
			return nil
		}
		data, ok := safeGetJS(args[0], "data")
		if !ok {
			return nil
		}
		msgType, ok := safeGetJS(data, "type")
		if !ok || msgType.Type() != js.TypeString || msgType.String() != "fw-bg-sync" {
			return nil
		}
		msgTag, ok := safeGetJS(data, "tag")
		if !ok || msgTag.Type() != js.TypeString || msgTag.String() != tag {
			return nil
		}
		go fn()
		return nil
	})
	if _, err := safeCallJS(sw, "addEventListener", "message", onMsg); err != nil {
		onMsg.Release()
		return
	}
	registerCleanup(ctx, func() {
		_, _ = safeCallJS(sw, "removeEventListener", "message", onMsg)
		onMsg.Release()
	})
}
