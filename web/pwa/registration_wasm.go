//go:build js && wasm

package pwa

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// unknownFailure is the reason when the worker did not say one, as a worker
// from another source or one that the browser stopped does not.
const unknownFailure = "the browser discarded the service worker while it was installing"

// Registration represents a browser ServiceWorkerRegistration.
type Registration struct {
	jsReg       js.Value
	container   js.Value // navigator.serviceWorker
	updateAvail *rx.Signal[bool]
	state       *rx.Signal[WorkerState]

	mu           sync.Mutex
	disposed     bool
	unregistered bool
	watched      []*watchedWorker
	failed       js.Value // the worker whose installation failed, or undefined
	reason       string
	reporter     js.Value // the worker that sent report, or undefined
	report       string
	detach       []func()
}

// watchedWorker is a worker whose statechange events a Registration follows.
type watchedWorker struct {
	worker     js.Value
	installing bool // the last state seen
	onState    js.Func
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

	r := &Registration{
		container:   sw,
		updateAvail: rx.New(false),
		state:       rx.New(WorkerState{}),
	}
	// Listen first: an installation can fail before register() is answered here.
	r.listen(sw, "message", r.onMessage)
	jsReg, err := awaitPromise(ctx, sw.Call("register", swURL))
	if err != nil {
		r.dispose()
		return nil, err
	}
	r.jsReg = jsReg
	r.listen(jsReg, "updatefound", func(js.Value) {
		r.mu.Lock()
		r.reporter, r.report = js.Undefined(), ""
		r.mu.Unlock()
		r.refresh()
	})
	r.listen(sw, "controllerchange", func(js.Value) { r.refresh() })
	if !hasWorker(jsReg, "installing") && !hasWorker(jsReg, "waiting") && !hasWorker(jsReg, "active") {
		r.mu.Lock()
		r.fail(js.Null())
		r.mu.Unlock()
	}
	r.refresh()
	registerCleanup(ctx, r.dispose)
	return r, nil
}

// listen calls fn for the events of target until the registration is disposed.
func (r *Registration) listen(target js.Value, event string, fn func(ev js.Value)) {
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			fn(args[0])
		}
		return nil
	})
	target.Call("addEventListener", event, cb)
	r.mu.Lock()
	r.detach = append(r.detach, func() {
		target.Call("removeEventListener", event, cb)
		cb.Release()
	})
	r.mu.Unlock()
}

func (r *Registration) dispose() {
	r.mu.Lock()
	r.disposed = true
	detach, watched := r.detach, r.watched
	r.detach, r.watched = nil, nil
	r.mu.Unlock()
	for _, fn := range detach {
		fn()
	}
	for _, w := range watched {
		w.release()
	}
}

func (w *watchedWorker) release() {
	w.worker.Call("removeEventListener", "statechange", w.onState)
	w.onState.Release()
}

// onMessage takes the reason that a worker from ServiceWorkerJS sends when its
// installation fails. It can arrive before or after the statechange event.
func (r *Registration) onMessage(ev js.Value) {
	data := ev.Get("data")
	if data.Type() != js.TypeObject {
		return
	}
	typ, reason := data.Get("type"), data.Get("reason")
	if typ.Type() != js.TypeString || typ.String() != "fw-sw-failed" || reason.Type() != js.TypeString {
		return
	}
	r.mu.Lock()
	r.reporter, r.report = ev.Get("source"), reason.String()
	if !r.failed.IsUndefined() {
		r.fail(r.failed)
	}
	r.mu.Unlock()
	r.refresh()
}

// fail records that worker, or an unknown one when it is null, did not install.
// The caller holds r.mu.
func (r *Registration) fail(worker js.Value) {
	r.failed, r.reason = worker, unknownFailure
	if r.report != "" && (worker.IsNull() || sameScript(worker, r.reporter)) {
		r.reason = r.report
	}
}

// sameScript reports whether two ServiceWorker objects run the same address. A
// message of another app's worker on the origin does not count.
func sameScript(a, b js.Value) bool {
	return a.Type() == js.TypeObject && b.Type() == js.TypeObject &&
		(a.Equal(b) || a.Get("scriptURL").Equal(b.Get("scriptURL")))
}

func hasWorker(reg js.Value, slot string) bool {
	return reg.Get(slot).Type() == js.TypeObject
}

// watch follows worker until it is redundant. The caller holds r.mu.
func (r *Registration) watch(worker js.Value) {
	for _, w := range r.watched {
		if w.worker.Equal(worker) {
			return
		}
	}
	w := &watchedWorker{worker: worker, installing: worker.Get("state").String() == "installing"}
	if w.installing {
		r.failed, r.reason = js.Undefined(), "" // a new attempt
	}
	w.onState = js.FuncOf(func(js.Value, []js.Value) any {
		r.workerChanged(w)
		return nil
	})
	worker.Call("addEventListener", "statechange", w.onState)
	r.watched = append(r.watched, w)
}

// settling reports whether a worker has left the installing slot while its
// statechange event, which says how the installation ended, is still to come. A
// browser does the two in different tasks. The caller holds r.mu.
func (r *Registration) settling() bool {
	for _, w := range r.watched {
		if w.installing {
			return true
		}
	}
	return false
}

func (r *Registration) workerChanged(w *watchedWorker) {
	state := w.worker.Get("state").String()
	r.mu.Lock()
	if r.disposed {
		r.mu.Unlock()
		return
	}
	switch state {
	case "redundant":
		if w.installing && !r.unregistered {
			r.fail(w.worker)
		}
		for i := range r.watched {
			if r.watched[i] == w {
				r.watched = append(r.watched[:i], r.watched[i+1:]...)
				break
			}
		}
		w.release()
	case "activating", "activated":
		r.failed, r.reason = js.Undefined(), ""
	}
	w.installing = state == "installing"
	r.mu.Unlock()
	r.refresh()
}

// refresh reads the workers of the registration and updates the signals.
func (r *Registration) refresh() {
	r.mu.Lock()
	if r.disposed || r.jsReg.IsUndefined() {
		r.mu.Unlock()
		return
	}
	for _, slot := range [...]string{"installing", "waiting", "active"} {
		if hasWorker(r.jsReg, slot) {
			r.watch(r.jsReg.Get(slot))
		}
	}
	active, waiting := hasWorker(r.jsReg, "active"), hasWorker(r.jsReg, "waiting")
	var s WorkerState
	switch {
	case r.unregistered:
	case hasWorker(r.jsReg, "installing") || r.settling():
		s.Phase = WorkerInstalling
	case !r.failed.IsUndefined():
		s = WorkerState{Phase: WorkerFailed, Reason: r.reason}
	case waiting && active:
		s.Phase = WorkerWaiting
	case waiting:
		s.Phase = WorkerInstalling // the first version activates by itself
	case active:
		s.Phase = WorkerActive
	}
	update := waiting && active && !r.unregistered
	r.mu.Unlock()
	r.state.Set(s)
	r.updateAvail.Set(update)
}

// IsUpdateAvailable reports reactively whether a waiting service worker update exists.
func (r *Registration) IsUpdateAvailable(t *rx.Track) bool {
	return r.updateAvail.Get(t)
}

// State returns reactively the phase of the newest service worker, with the
// reason when its installation failed.
func (r *Registration) State(t *rx.Track) WorkerState {
	return r.state.Get(t)
}

// ApplyUpdate lets the waiting service worker take over and returns nil when it
// controls this page, which is the moment to reload. It returns nil at once when
// no worker waits. It returns ErrUpdateReplaced if the worker is discarded
// first, and the error of ctx if that ends first; give ctx a deadline, because a
// page outside the worker's scope is never controlled.
//
// It blocks, so call it in app.Go or rx.Action. Called directly in an event
// handler, it asks the worker to take over and returns an error, because it
// cannot wait there.
func (r *Registration) ApplyUpdate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	worker := r.jsReg.Get("waiting")
	ask := worker.Type() == js.TypeObject
	if !ask {
		// Another tab may have asked already.
		worker = r.jsReg.Get("active")
		if worker.Type() != js.TypeObject || worker.Get("state").String() != "activating" {
			return nil
		}
	}
	before := r.container.Get("controller")
	changed := make(chan struct{}, 1)
	onChange := js.FuncOf(func(js.Value, []js.Value) any {
		select {
		case changed <- struct{}{}:
		default:
		}
		return nil
	})
	r.container.Call("addEventListener", "controllerchange", onChange)
	worker.Call("addEventListener", "statechange", onChange)
	defer func() {
		r.container.Call("removeEventListener", "controllerchange", onChange)
		worker.Call("removeEventListener", "statechange", onChange)
		onChange.Release()
	}()

	if ask {
		msg := js.Global().Get("Object").New()
		msg.Set("type", "SKIP_WAITING")
		if _, err := safeCallJS(worker, "postMessage", msg); err != nil {
			return err
		}
	}
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	for {
		controller := r.container.Get("controller")
		if controller.Equal(worker) {
			r.refresh()
			return nil
		}
		if worker.Get("state").String() == "redundant" {
			if controller.Type() == js.TypeObject && !controller.Equal(before) {
				r.refresh()
				return nil // a still newer version took over
			}
			return ErrUpdateReplaced
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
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
	r.setUnregistered(true) // a worker that goes away now has not failed
	if _, err := awaitPromise(ctx, r.jsReg.Call("unregister")); err != nil {
		r.setUnregistered(false)
		return err
	}
	return nil
}

func (r *Registration) setUnregistered(v bool) {
	r.mu.Lock()
	r.unregistered = v
	r.mu.Unlock()
	r.refresh()
}
