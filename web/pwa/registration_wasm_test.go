//go:build js && wasm

package pwa_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

// workerPage is a page with a stub navigator.serviceWorker, whose workers the
// test moves from state to state as a browser does.
type workerPage struct {
	t   *testing.T
	env js.Value
}

func newWorkerPage(t *testing.T) workerPage {
	t.Helper()
	env := js.Global().Get("Function").New(`
		let listeners = 0;
		class Target extends EventTarget {
			addEventListener(...a) { listeners++; super.addEventListener(...a); }
			removeEventListener(...a) { listeners--; super.removeEventListener(...a); }
		}
		const container = new Target();
		const reg = new Target();
		container.controller = null;
		Object.assign(reg, { installing: null, waiting: null, active: null, unregister: () => Promise.resolve(true) });
		const env = {
			container, reg, asked: 0, takeOver: "claim", onRegister: null,
			listeners: () => listeners,
			install() {
				const w = new Target();
				w.state = "installing"; w.scriptURL = "https://app.test/sw.js";
				w.postMessage = (m) => { if (m.type === "SKIP_WAITING") { env.asked++; setTimeout(() => env.taken(w), 5); } };
				reg.installing = w;
				reg.dispatchEvent(new Event("updatefound"));
				return w;
			},
			set(w, state) { w.state = state; w.dispatchEvent(new Event("statechange")); },
			installed(w) { reg.installing = null; if (reg.waiting) env.set(reg.waiting, "redundant"); reg.waiting = w; env.set(w, "installed"); },
			drop(w) { for (const s of ["installing", "waiting", "active"]) if (reg[s] === w) reg[s] = null; env.set(w, "redundant"); },
			activate(w) {
				const old = reg.active;
				reg.waiting = null; reg.active = w;
				if (old) env.set(old, "redundant");
				env.set(w, "activating");
			},
			claim(w) { container.controller = w; container.dispatchEvent(new Event("controllerchange")); env.set(w, "activated"); },
			taken(w) {
				if (env.takeOver === "never") return;
				if (env.takeOver === "drop") { env.drop(w); return; }
				env.activate(w);
				setTimeout(() => env.claim(w), 20);
			},
			report(source, reason) {
				const ev = new Event("message");
				ev.data = { type: "fw-sw-failed", reason }; ev.source = source;
				container.dispatchEvent(ev);
			},
		};
		container.register = async () => { if (env.onRegister) env.onRegister(); return reg; };
		return env;
	`).Invoke()
	nav := js.Global().Get("Object").New()
	nav.Set("serviceWorker", env.Get("container"))
	object := js.Global().Get("Object")
	old := object.Call("getOwnPropertyDescriptor", js.Global(), "navigator")
	desc := object.New()
	desc.Set("value", nav)
	desc.Set("configurable", true)
	object.Call("defineProperty", js.Global(), "navigator", desc)
	t.Cleanup(func() {
		if old.IsUndefined() {
			js.Global().Get("Reflect").Call("deleteProperty", js.Global(), "navigator")
			return
		}
		object.Call("defineProperty", js.Global(), "navigator", old)
	})
	return workerPage{t: t, env: env}
}

// running puts an activated worker in control of the page.
func (p workerPage) running() js.Value {
	w := p.env.Call("install")
	p.env.Call("installed", w)
	p.env.Call("activate", w)
	p.env.Call("claim", w)
	return w
}

func (p workerPage) register() (*pwa.Registration, *rx.Owner) {
	p.t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	p.t.Cleanup(owner.Dispose)
	reg, err := pwa.Register(ctx, "/sw.js")
	if err != nil {
		p.t.Fatalf("Register: %v", err)
	}
	return reg, owner
}

func wantState(t *testing.T, when string, reg *pwa.Registration, phase pwa.WorkerPhase, reason string, update bool) {
	t.Helper()
	want := pwa.WorkerState{Phase: phase, Reason: reason}
	if got := reg.State(rx.Untracked()); got != want {
		t.Errorf("%s: got state %v %q, want %v %q", when, got.Phase, got.Reason, want.Phase, want.Reason)
	}
	if got := reg.IsUpdateAvailable(rx.Untracked()); got != update {
		t.Errorf("%s: got update available %v, want %v", when, got, update)
	}
}

func deadline(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestRegistrationStateFollowsTheWorkers(t *testing.T) {
	p := newWorkerPage(t)
	p.env.Call("install")
	first := p.env.Get("reg").Get("installing")
	reg, owner := p.register()
	seen := []pwa.WorkerPhase{}
	ctx, watcher := rx.NewRootContext(context.Background())
	defer watcher.Dispose()
	rx.WatchSync(ctx, func(tr *rx.Track) { seen = append(seen, reg.State(tr).Phase) })

	wantState(t, "first installation", reg, pwa.WorkerInstalling, "", false)
	p.env.Call("installed", first)
	wantState(t, "first version before it starts", reg, pwa.WorkerInstalling, "", false)
	p.env.Call("activate", first)
	p.env.Call("claim", first)
	wantState(t, "first version", reg, pwa.WorkerActive, "", false)

	second := p.env.Call("install")
	wantState(t, "update", reg, pwa.WorkerInstalling, "", false)
	p.env.Call("installed", second)
	wantState(t, "update stored", reg, pwa.WorkerWaiting, "", true)

	third := p.env.Call("install")
	// Browsers empty the slot and deliver messages before the statechange event.
	p.env.Get("reg").Set("installing", js.Null())
	p.env.Call("report", third, "QuotaExceededError: full")
	wantState(t, "update about to fail", reg, pwa.WorkerInstalling, "", true)
	p.env.Call("drop", third)
	wantState(t, "reason before the end", reg, pwa.WorkerFailed, "QuotaExceededError: full", true)

	fourth := p.env.Call("install")
	wantState(t, "next attempt", reg, pwa.WorkerInstalling, "", true)
	p.env.Call("drop", fourth)
	if got := reg.State(rx.Untracked()); got.Phase != pwa.WorkerFailed || got.Reason == "" || got.Reason == "QuotaExceededError: full" {
		t.Errorf("failure without a message: got %+v, want a reason of its own", got)
	}
	other := js.Global().Get("Object").New()
	other.Set("scriptURL", "https://app.test/other/sw.js")
	p.env.Call("report", other, "of another app")
	if got := reg.State(rx.Untracked()); got.Reason == "of another app" {
		t.Error("took the reason of another app's worker")
	}
	p.env.Call("report", fourth, "wrong SHA-256")
	wantState(t, "reason after the end", reg, pwa.WorkerFailed, "wrong SHA-256", true)

	// A replaced waiting worker has not failed.
	fifth := p.env.Call("install")
	p.env.Call("installed", fifth)
	wantState(t, "newer update", reg, pwa.WorkerWaiting, "", true)

	if err := reg.Unregister(deadline(t, 5*time.Second)); err != nil {
		t.Fatalf("Unregister: %v", err)
	}
	wantState(t, "unregistered", reg, pwa.WorkerNone, "", false)
	if len(seen) < 8 {
		t.Errorf("State is not reactive: a watcher saw only %v", seen)
	}

	owner.Dispose()
	if n := p.env.Call("listeners").Int(); n != 0 {
		t.Errorf("%d listeners left after disposal, want 0", n)
	}
}

func TestRegistrationFailsBeforeRegisterReturns(t *testing.T) {
	p := newWorkerPage(t)
	onRegister := js.FuncOf(func(js.Value, []js.Value) any {
		w := p.env.Call("install")
		p.env.Call("report", w, "the server answered 500")
		p.env.Call("drop", w)
		return nil
	})
	defer onRegister.Release()
	p.env.Set("onRegister", onRegister)
	reg, _ := p.register()
	wantState(t, "failed at once", reg, pwa.WorkerFailed, "the server answered 500", false)
}

func TestApplyUpdateWaitsForControl(t *testing.T) {
	p := newWorkerPage(t)
	p.running()
	reg, _ := p.register()
	if err := reg.ApplyUpdate(deadline(t, 5*time.Second)); err != nil {
		t.Fatalf("without an update: %v", err)
	}
	next := p.env.Call("install")
	p.env.Call("installed", next)
	before := p.env.Call("listeners").Int()
	if err := reg.ApplyUpdate(deadline(t, 5*time.Second)); err != nil {
		t.Fatalf("ApplyUpdate: %v", err)
	}
	if !p.env.Get("container").Get("controller").Equal(next) {
		t.Error("ApplyUpdate returned before the new worker controlled the page")
	}
	wantState(t, "after the update", reg, pwa.WorkerActive, "", false)
	// The old worker is gone, and with it its listener.
	if n := p.env.Call("listeners").Int(); n != before-1 {
		t.Errorf("got %d listeners after ApplyUpdate, want %d", n, before-1)
	}

	// Another tab asked first: the worker is activating and must not be asked again.
	third := p.env.Call("install")
	p.env.Call("installed", third)
	p.env.Call("taken", third)
	if err := reg.ApplyUpdate(deadline(t, 5*time.Second)); err != nil {
		t.Fatalf("ApplyUpdate of an activating worker: %v", err)
	}
	if !p.env.Get("container").Get("controller").Equal(third) || p.env.Get("asked").Int() != 1 {
		t.Errorf("activating worker: controls %v, asked %d times", p.env.Get("container").Get("controller").Equal(third), p.env.Get("asked").Int())
	}
}

func TestApplyUpdateEndsWithoutControl(t *testing.T) {
	tests := []struct {
		name, takeOver string
		timeout        time.Duration
		want           error
	}{
		{"context ends", "never", 30 * time.Millisecond, context.DeadlineExceeded},
		{"worker is discarded", "drop", 5 * time.Second, pwa.ErrUpdateReplaced},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := newWorkerPage(t)
			p.running()
			reg, _ := p.register()
			p.env.Set("takeOver", tc.takeOver)
			p.env.Call("installed", p.env.Call("install"))
			if err := reg.ApplyUpdate(deadline(t, tc.timeout)); !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
			if tc.takeOver == "never" {
				wantState(t, "still waiting", reg, pwa.WorkerWaiting, "", true)
			}
		})
	}
}

func TestApplyUpdateInEventHandlerAsksWithoutWaiting(t *testing.T) {
	p := newWorkerPage(t)
	p.running()
	reg, _ := p.register()
	p.env.Call("installed", p.env.Call("install"))
	ctx, exit := jsutil.WithEventDispatch(context.Background())
	defer exit()
	if err := reg.ApplyUpdate(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
		t.Errorf("got %v, want ErrBlockingInEventHandler", err)
	}
	if n := p.env.Get("asked").Int(); n != 1 {
		t.Errorf("the worker was asked %d times, want 1", n)
	}
}
