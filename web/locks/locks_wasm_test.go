//go:build js && wasm

package locks_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/locks"
)

func patchLocksNavigator(t *testing.T, val any) {
	t.Helper()
	g := js.Global()
	obj := g.Get("Object")
	origDesc := obj.Call("getOwnPropertyDescriptor", g, "navigator")
	hadProp := !origDesc.IsUndefined() && !origDesc.IsNull()

	desc := obj.New()
	desc.Set("value", val)
	desc.Set("configurable", true)
	desc.Set("writable", true)
	desc.Set("enumerable", true)
	obj.Call("defineProperty", g, "navigator", desc)

	t.Cleanup(func() {
		if hadProp {
			obj.Call("defineProperty", g, "navigator", origDesc)
		} else {
			g.Get("Reflect").Call("deleteProperty", g, "navigator")
		}
	})
}

func TestLocksWasmRejectsSyncEventDispatch(t *testing.T) {
	if devhook.Enabled {
		t.Skip("fwdev panics with FW-APP-BLOCKING-HANDLER before the production error is returned; see app/events_dispatch_scope_fwdev_wasm_test.go")
	}
	ctx := context.Background()

	env := js.Global().Get("Function").New(`return (() => {
		let reqCalls = 0;
		let queryCalls = 0;
		const nav = {
			locks: {
				request(name, opts, cb) {
					reqCalls++;
					return Promise.resolve().then(() => cb({ name, mode: opts.mode }));
				},
				query() {
					queryCalls++;
					return Promise.resolve({ held: [], pending: [] });
				}
			}
		};
		return { nav, counts: () => ({ reqCalls, queryCalls }) };
	})();`).Invoke()
	patchLocksNavigator(t, env.Get("nav"))

	func() {
		ctx, exitDispatch := jsutil.WithEventDispatch(ctx)
		defer exitDispatch()

		err := locks.Request(ctx, "sync-job", locks.Options{}, func(context.Context) error {
			return nil
		})
		if !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("locks.Request inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}

		if _, err := locks.Query(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("locks.Query inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
	}()

	counts := env.Call("counts")
	if counts.Get("reqCalls").Int() != 0 || counts.Get("queryCalls").Int() != 0 {
		t.Fatalf("navigator.locks called during event dispatch: req=%d query=%d, want 0, 0",
			counts.Get("reqCalls").Int(), counts.Get("queryCalls").Int())
	}

	// Outside event dispatch, Request and Query must succeed cleanly.
	done := make(chan error, 1)
	go func() {
		if err := locks.Request(ctx, "sync-job", locks.Options{}, func(context.Context) error { return nil }); err != nil {
			done <- err
			return
		}
		_, err := locks.Query(ctx)
		done <- err
	}()
	if err := <-done; err != nil {
		t.Fatalf("locks outside event dispatch error = %v", err)
	}
}
