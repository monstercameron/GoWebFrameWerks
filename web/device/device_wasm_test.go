//go:build js && wasm

package device_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func patchGlobalProp(t *testing.T, name string, val any) {
	t.Helper()
	g := js.Global()
	obj := g.Get("Object")
	origDesc := obj.Call("getOwnPropertyDescriptor", g, name)
	hadProp := !origDesc.IsUndefined() && !origDesc.IsNull()

	desc := obj.New()
	desc.Set("value", val)
	desc.Set("configurable", true)
	desc.Set("writable", true)
	desc.Set("enumerable", true)
	obj.Call("defineProperty", g, name, desc)

	t.Cleanup(func() {
		if hadProp {
			obj.Call("defineProperty", g, name, origDesc)
		} else {
			g.Get("Reflect").Call("deleteProperty", g, name)
		}
	})
}

func patchGlobalThrowingGetter(t *testing.T, name string, jsBody string) {
	t.Helper()
	g := js.Global()
	obj := g.Get("Object")
	origDesc := obj.Call("getOwnPropertyDescriptor", g, name)
	hadProp := !origDesc.IsUndefined() && !origDesc.IsNull()

	desc := obj.New()
	desc.Set("get", g.Get("Function").New(jsBody))
	desc.Set("configurable", true)
	obj.Call("defineProperty", g, name, desc)

	t.Cleanup(func() {
		if hadProp {
			obj.Call("defineProperty", g, name, origDesc)
		} else {
			g.Get("Reflect").Call("deleteProperty", g, name)
		}
	})
}

func evalJS(expr string) js.Value {
	return js.Global().Get("Function").New("return (" + expr + ");").Invoke()
}

type mockJSElementHandle struct {
	val js.Value
}

func (mockJSElementHandle) Focus()                      {}
func (mockJSElementHandle) Blur()                       {}
func (mockJSElementHandle) ScrollIntoView(h.ScrollOpts) {}
func (mockJSElementHandle) ShowModal()                  {}
func (mockJSElementHandle) Close()                      {}
func (mockJSElementHandle) Select()                     {}
func (mockJSElementHandle) BoundingRect() h.Rect        { return h.Rect{} }
func (mockJSElementHandle) IsConnected() bool           { return true }
func (m mockJSElementHandle) RawJS() (any, bool)        { return m.val, true }

var _ view.ElementHandle = mockJSElementHandle{}

func TestShowNotificationWasmStrictPermissionAndSandboxed(t *testing.T) {
	ctx := context.Background()

	// "default" permission must return ErrPermissionDenied and NEVER construct a Notification.
	t.Run("default_permission_denied", func(t *testing.T) {
		state := evalJS(`(() => {
			let constructed = 0;
			function MockNotification(title, opts) { constructed++; }
			MockNotification.permission = "default";
			return { ctor: MockNotification, count: () => constructed };
		})()`)
		patchGlobalProp(t, "Notification", state.Get("ctor"))
		patchGlobalProp(t, "navigator", js.Global().Get("Object").New())

		if err := device.ShowNotification(ctx, "Hi", "Body"); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("ShowNotification(default) error = %v, want ErrPermissionDenied", err)
		}
		if state.Call("count").Int() != 0 {
			t.Fatalf("Notification constructor called %d times on default permission, want 0", state.Call("count").Int())
		}
	})

	// "denied" permission must return ErrPermissionDenied.
	t.Run("denied_permission", func(t *testing.T) {
		ctor := evalJS(`(() => {
			function MockNotification() {}
			MockNotification.permission = "denied";
			return MockNotification;
		})()`)
		patchGlobalProp(t, "Notification", ctor)
		patchGlobalProp(t, "navigator", js.Global().Get("Object").New())

		if err := device.ShowNotification(ctx, "Hi", "Body"); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("ShowNotification(denied) error = %v, want ErrPermissionDenied", err)
		}
	})

	// Sandboxed iframe throwing getter on globalThis.Notification must never panic Wasm.
	t.Run("throwing_notification_getter", func(t *testing.T) {
		patchGlobalThrowingGetter(t, "Notification", `const e = new Error("blocked"); e.name = "SecurityError"; throw e;`)
		if err := device.ShowNotification(ctx, "Hi", "Body"); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("ShowNotification(throwing SecurityError) error = %v, want ErrPermissionDenied", err)
		}
	})
}

func TestShowNotificationWasmAndroidSWFallback(t *testing.T) {
	ctx := context.Background()

	// Android Chrome: `new Notification(...)` throws TypeError, while active
	// navigator.serviceWorker.getRegistration() supports reg.showNotification().
	t.Run("android_new_notification_throws_uses_sw", func(t *testing.T) {
		env := evalJS(`(() => {
			const calls = [];
			function AndroidNotification() {
				throw new TypeError("Failed to construct 'Notification': Illegal constructor. Use ServiceWorkerRegistration.showNotification() instead.");
			}
			AndroidNotification.permission = "granted";
			const nav = {
				serviceWorker: {
					getRegistration() {
						return Promise.resolve({
							active: { state: "activated" },
							showNotification(title, opts) {
								calls.push({ title, opts });
								return Promise.resolve();
							}
						});
					}
				}
			};
			return { ctor: AndroidNotification, nav, calls };
		})()`)
		patchGlobalProp(t, "Notification", env.Get("ctor"))
		patchGlobalProp(t, "navigator", env.Get("nav"))

		if err := device.ShowNotification(ctx, "Android Alert", "Via SW"); err != nil {
			t.Fatalf("ShowNotification(Android SW) error = %v", err)
		}
		calls := env.Get("calls")
		if calls.Length() != 1 {
			t.Fatalf("showNotification calls = %d, want 1", calls.Length())
		}
		first := calls.Index(0)
		if first.Get("title").String() != "Android Alert" || first.Get("opts").Get("body").String() != "Via SW" {
			t.Fatalf("showNotification call = (%q, %q), unexpected", first.Get("title").String(), first.Get("opts").Get("body").String())
		}

		// Even when OnClick is set, throwing `new Notification` must fall back to SW cleanly.
		if _, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
			Title:   "Click Fallback",
			Body:    "Fallback to SW",
			OnClick: func() {},
		}); err != nil {
			t.Fatalf("ShowNotificationWithOptions(Android fallback) error = %v", err)
		}
		if calls.Length() != 2 {
			t.Fatalf("showNotification calls after fallback = %d, want 2", calls.Length())
		}
	})

	// When no SW registration is available and `new Notification(...)` throws,
	// ShowNotification MUST convert the JS exception into a returned Go error.
	t.Run("constructor_throw_without_sw_returns_error", func(t *testing.T) {
		ctor := evalJS(`(() => {
			function ThrowingNotification() {
				throw new TypeError("Illegal constructor");
			}
			ThrowingNotification.permission = "granted";
			return ThrowingNotification;
		})()`)
		patchGlobalProp(t, "Notification", ctor)
		patchGlobalProp(t, "navigator", js.Global().Get("Object").New())

		err := device.ShowNotification(ctx, "Boom", "Body")
		if err == nil {
			t.Fatal("ShowNotification(throwing ctor, no SW) error = nil, want non-nil error")
		}
		if !strings.Contains(err.Error(), "Illegal constructor") {
			t.Fatalf("ShowNotification error = %q, want substring 'Illegal constructor'", err.Error())
		}
	})

	// Inactive SW registration (reg.active === null) must fall back to Notification constructor.
	t.Run("inactive_sw_falls_back_to_constructor", func(t *testing.T) {
		env := evalJS(`(() => {
			let ctorCalls = 0;
			let swCalls = 0;
			function MockNotification(title, opts) {
				ctorCalls++;
				this.title = title;
				this.opts = opts;
			}
			MockNotification.permission = "granted";
			const nav = {
				serviceWorker: {
					getRegistration() {
						return Promise.resolve({
							active: null,
							showNotification() {
								swCalls++;
								return Promise.resolve();
							}
						});
					}
				}
			};
			return { ctor: MockNotification, nav, counts: () => ({ ctorCalls, swCalls }) };
		})()`)
		patchGlobalProp(t, "Notification", env.Get("ctor"))
		patchGlobalProp(t, "navigator", env.Get("nav"))

		if err := device.ShowNotification(ctx, "Desktop", "Fallback"); err != nil {
			t.Fatalf("ShowNotification(inactive SW) error = %v", err)
		}
		counts := env.Call("counts")
		if counts.Get("ctorCalls").Int() != 1 || counts.Get("swCalls").Int() != 0 {
			t.Fatalf("counts = (ctor=%d, sw=%d), want (1, 0)", counts.Get("ctorCalls").Int(), counts.Get("swCalls").Int())
		}
	})
}

func TestShowNotificationWithOptionsWasmRichFieldsAndCallbacks(t *testing.T) {
	ctx := context.Background()

	// 1. Rich options + Actions via active ServiceWorker registration.
	t.Run("rich_options_via_sw", func(t *testing.T) {
		env := evalJS(`(() => {
			let lastTitle = "";
			let lastOpts = null;
			function MockNotification() {}
			MockNotification.permission = "granted";
			const nav = {
				serviceWorker: {
					getRegistration() {
						return Promise.resolve({
							active: { state: "activated" },
							showNotification(title, opts) {
								lastTitle = title;
								lastOpts = opts;
								return Promise.resolve();
							}
						});
					}
				}
			};
			return { ctor: MockNotification, nav, last: () => ({ title: lastTitle, opts: lastOpts }) };
		})()`)
		patchGlobalProp(t, "Notification", env.Get("ctor"))
		patchGlobalProp(t, "navigator", env.Get("nav"))

		_, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
			Title:              "Deploy Complete",
			Body:               "v2.0 is live",
			Icon:               "/icon.png",
			Badge:              "/badge.png",
			Image:              "/banner.png",
			Tag:                "deploy",
			Lang:               "en-US",
			Dir:                "ltr",
			Data:               "release-200",
			Silent:             true,
			RequireInteraction: true,
			Renotify:           true,
			Actions: []device.NotificationAction{
				{Action: "open", Title: "Open Dashboard", Icon: "/open.png"},
			},
		})
		if err != nil {
			t.Fatalf("ShowNotificationWithOptions() error = %v", err)
		}
		last := env.Call("last")
		o := last.Get("opts")
		if last.Get("title").String() != "Deploy Complete" ||
			o.Get("body").String() != "v2.0 is live" ||
			o.Get("icon").String() != "/icon.png" ||
			o.Get("badge").String() != "/badge.png" ||
			o.Get("image").String() != "/banner.png" ||
			o.Get("tag").String() != "deploy" ||
			o.Get("lang").String() != "en-US" ||
			o.Get("dir").String() != "ltr" ||
			o.Get("data").String() != "release-200" ||
			!o.Get("silent").Bool() ||
			!o.Get("requireInteraction").Bool() ||
			!o.Get("renotify").Bool() {
			t.Fatalf("notification options mismatch in JS")
		}
		actions := o.Get("actions")
		if actions.Length() != 1 ||
			actions.Index(0).Get("action").String() != "open" ||
			actions.Index(0).Get("title").String() != "Open Dashboard" ||
			actions.Index(0).Get("icon").String() != "/open.png" {
			t.Fatalf("actions mismatch in JS")
		}
	})

	// 2. Constructor path with OnClick, OnClose, handle.Close(), and Owner disposal cleanup.
	t.Run("callbacks_close_and_owner_cleanup", func(t *testing.T) {
		env := evalJS(`(() => {
			const instances = [];
			function MockNotification(title, opts) {
				this.title = title;
				this.opts = opts;
				this.onclick = null;
				this.onclose = null;
				this.closed = 0;
				this.close = () => {
					this.closed++;
					if (typeof this.onclose === "function") {
						this.onclose();
					}
				};
				instances.push(this);
			}
			MockNotification.permission = "granted";
			return { ctor: MockNotification, instances };
		})()`)
		patchGlobalProp(t, "Notification", env.Get("ctor"))
		patchGlobalProp(t, "navigator", js.Global().Get("Object").New())

		clicks := 0
		closes := 0
		handle, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
			Title:   "Interactive",
			Body:    "Click me",
			OnClick: func() { clicks++ },
			OnClose: func() { closes++ },
		})
		if err != nil {
			t.Fatalf("ShowNotificationWithOptions() error = %v", err)
		}

		inst0 := env.Get("instances").Index(0)
		if inst0.Get("onclick").Type() != js.TypeFunction || inst0.Get("onclose").Type() != js.TypeFunction {
			t.Fatal("expected onclick and onclose functions attached to Notification instance")
		}
		inst0.Call("onclick")
		if clicks != 1 {
			t.Fatalf("clicks = %d, want 1", clicks)
		}

		handle.Close()
		handle.Close() // idempotent
		if inst0.Get("closed").Int() != 1 || closes != 1 {
			t.Fatalf("closed=%d closes=%d, want 1 and 1", inst0.Get("closed").Int(), closes)
		}
		if !inst0.Get("onclick").IsNull() || !inst0.Get("onclose").IsNull() {
			t.Fatal("expected onclick and onclose cleared to null after handle.Close()")
		}

		// Owner disposal must clear onclick/onclose and release js.Funcs without panicking.
		rootCtx, owner := rx.NewRootContext(ctx)
		_, err = device.ShowNotificationWithOptions(rootCtx, device.NotificationOptions{
			Title:   "Owned",
			OnClick: func() { clicks++ },
			OnClose: func() { closes++ },
		})
		if err != nil {
			t.Fatalf("ShowNotificationWithOptions(owned) error = %v", err)
		}
		inst1 := env.Get("instances").Index(1)
		if inst1.Get("onclick").Type() != js.TypeFunction {
			t.Fatal("expected onclick attached before Owner.Dispose()")
		}
		owner.Dispose()
		if !inst1.Get("onclick").IsNull() || !inst1.Get("onclose").IsNull() {
			t.Fatal("expected onclick and onclose cleared to null on Owner.Dispose()")
		}
	})
}

func TestAppBadgingWasm(t *testing.T) {
	ctx := context.Background()

	env := evalJS(`(() => {
		const log = [];
		const nav = {
			setAppBadge(n) {
				log.push({ op: "set", n });
				return Promise.resolve();
			},
			clearAppBadge() {
				log.push({ op: "clear" });
				return Promise.resolve();
			}
		};
		return { nav, log };
	})()`)
	patchGlobalProp(t, "navigator", env.Get("nav"))

	if err := device.SetAppBadge(ctx, 5); err != nil {
		t.Fatalf("SetAppBadge(5) error = %v", err)
	}
	if err := device.SetAppBadge(ctx, 0); err != nil {
		t.Fatalf("SetAppBadge(0) error = %v", err)
	}
	if err := device.SetAppBadge(ctx, -3); err != nil {
		t.Fatalf("SetAppBadge(-3) error = %v", err)
	}
	if err := device.ClearAppBadge(ctx); err != nil {
		t.Fatalf("ClearAppBadge() error = %v", err)
	}

	log := env.Get("log")
	if log.Length() != 4 {
		t.Fatalf("badge log length = %d, want 4", log.Length())
	}
	if log.Index(0).Get("op").String() != "set" || log.Index(0).Get("n").Int() != 5 {
		t.Fatalf("log[0] = (%s, %d), want (set, 5)", log.Index(0).Get("op").String(), log.Index(0).Get("n").Int())
	}
	for i := 1; i < 4; i++ {
		if log.Index(i).Get("op").String() != "clear" {
			t.Fatalf("log[%d].op = %q, want clear", i, log.Index(i).Get("op").String())
		}
	}

	// Throwing setAppBadge getter must never panic Wasm.
	t.Run("throwing_badge_getter", func(t *testing.T) {
		nav := evalJS(`(() => {
			const o = {};
			Object.defineProperty(o, "setAppBadge", {
				get() { const e = new Error("blocked"); e.name = "SecurityError"; throw e; }
			});
			return o;
		})()`)
		patchGlobalProp(t, "navigator", nav)
		if err := device.SetAppBadge(ctx, 1); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("SetAppBadge(throwing SecurityError) error = %v, want ErrPermissionDenied", err)
		}
	})
}

func TestWatchPositionWasm(t *testing.T) {
	ctx := context.Background()

	env := evalJS(`(() => {
		let nextID = 10;
		const watchers = new Map();
		const cleared = [];
		let lastOpts = null;
		const nav = {
			geolocation: {
				watchPosition(onPos, onErr, opts) {
					const id = nextID++;
					lastOpts = opts;
					watchers.set(id, { onPos, onErr });
					return id;
				},
				clearWatch(id) {
					cleared.push(id);
					watchers.delete(id);
				}
			}
		};
		return {
			nav,
			cleared,
			lastOpts: () => lastOpts,
			emitPos: (id, lat, lng, acc, ts) => {
				const w = watchers.get(id);
				if (w) w.onPos({ coords: { latitude: lat, longitude: lng, accuracy: acc }, timestamp: ts });
			},
			emitErr: (id, code, message) => {
				const w = watchers.get(id);
				if (w) w.onErr({ code, message });
			},
			activeCount: () => watchers.size
		};
	})()`)
	patchGlobalProp(t, "navigator", env.Get("nav"))

	var gotPos []device.GeoPosition
	var gotErrs []error
	stop := device.WatchPosition(ctx, device.GeoOptions{
		EnableHighAccuracy: true,
		Timeout:            4 * time.Second,
		MaximumAge:         1500 * time.Millisecond,
	}, func(pos device.GeoPosition) {
		gotPos = append(gotPos, pos)
	}, func(err error) {
		gotErrs = append(gotErrs, err)
	})

	lastOpts := env.Call("lastOpts")
	if !lastOpts.Get("enableHighAccuracy").Bool() ||
		lastOpts.Get("timeout").Int() != 4000 ||
		lastOpts.Get("maximumAge").Int() != 1500 {
		t.Fatalf("watchPosition JS opts mismatch: highAcc=%v timeout=%v maxAge=%v",
			lastOpts.Get("enableHighAccuracy"), lastOpts.Get("timeout"), lastOpts.Get("maximumAge"))
	}

	env.Call("emitPos", 10, 40.7128, -74.0060, 12.5, 1700000100)
	env.Call("emitErr", 10, 1, "User denied Geolocation")
	env.Call("emitErr", 10, 2, "Position unavailable")

	if len(gotPos) != 1 || gotPos[0].Lat != 40.7128 || gotPos[0].Lng != -74.0060 || gotPos[0].Accuracy != 12.5 || gotPos[0].Timestamp != 1700000100 {
		t.Fatalf("gotPos = %+v, unexpected", gotPos)
	}
	if len(gotErrs) != 2 || !errors.Is(gotErrs[0], device.ErrPermissionDenied) || !strings.Contains(gotErrs[1].Error(), "Position unavailable") {
		t.Fatalf("gotErrs = %+v, unexpected", gotErrs)
	}

	stop()
	stop() // idempotent
	if env.Call("activeCount").Int() != 0 || env.Get("cleared").Length() != 1 || env.Get("cleared").Index(0).Int() != 10 {
		t.Fatalf("clearWatch not called properly: active=%d clearedLen=%d", env.Call("activeCount").Int(), env.Get("cleared").Length())
	}

	// Owner disposal must automatically call clearWatch.
	rootCtx, owner := rx.NewRootContext(ctx)
	_ = device.WatchPosition(rootCtx, device.GeoOptions{}, func(device.GeoPosition) {}, nil)
	if env.Call("activeCount").Int() != 1 {
		t.Fatalf("activeCount with owner = %d, want 1", env.Call("activeCount").Int())
	}
	owner.Dispose()
	if env.Call("activeCount").Int() != 0 || env.Get("cleared").Length() != 2 || env.Get("cleared").Index(1).Int() != 11 {
		t.Fatalf("Owner.Dispose() did not call clearWatch: active=%d clearedLen=%d", env.Call("activeCount").Int(), env.Get("cleared").Length())
	}

	// Throwing geolocation getter must report error without panicking.
	t.Run("throwing_geolocation_getter", func(t *testing.T) {
		nav := evalJS(`(() => {
			const o = {};
			Object.defineProperty(o, "geolocation", {
				get() { const e = new Error("sandbox"); e.name = "SecurityError"; throw e; }
			});
			return o;
		})()`)
		patchGlobalProp(t, "navigator", nav)
		var gotErr error
		s := device.WatchPosition(ctx, device.GeoOptions{}, nil, func(err error) { gotErr = err })
		s()
		if !errors.Is(gotErr, device.ErrPermissionDenied) {
			t.Fatalf("WatchPosition(throwing SecurityError) error = %v, want ErrPermissionDenied", gotErr)
		}
	})
}

func TestClipboardImageWasm(t *testing.T) {
	ctx := context.Background()

	env := evalJS(`(() => {
		let stored = [];
		class MockBlob {
			constructor(parts, opts) {
				this.type = (opts && opts.type) || "";
				const chunk = parts && parts[0] ? new Uint8Array(parts[0]) : new Uint8Array(0);
				this._bytes = chunk;
			}
			arrayBuffer() {
				return Promise.resolve(this._bytes.buffer.slice(this._bytes.byteOffset, this._bytes.byteOffset + this._bytes.byteLength));
			}
		}
		class MockClipboardItem {
			constructor(map) {
				this._map = map;
				this.types = Object.keys(map);
			}
			getType(type) {
				return Promise.resolve(this._map[type]);
			}
		}
		const nav = {
			clipboard: {
				write(items) {
					stored = Array.from(items);
					return Promise.resolve();
				},
				read() {
					return Promise.resolve(stored);
				}
			}
		};
		return { nav, MockBlob, MockClipboardItem, setStored: (items) => { stored = items; } };
	})()`)
	patchGlobalProp(t, "navigator", env.Get("nav"))
	patchGlobalProp(t, "Blob", env.Get("MockBlob"))
	patchGlobalProp(t, "ClipboardItem", env.Get("MockClipboardItem"))

	payload := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	if err := device.WriteClipboardImage(ctx, "image/png", payload); err != nil {
		t.Fatalf("WriteClipboardImage() error = %v", err)
	}
	got, mime, err := device.ReadClipboardImage(ctx)
	if err != nil {
		t.Fatalf("ReadClipboardImage() error = %v", err)
	}
	if mime != "image/png" || !bytes.Equal(got, payload) {
		t.Fatalf("ReadClipboardImage() = (%x, %q), want (%x, image/png)", got, mime, payload)
	}

	// Non-image clipboard item returns ErrUnavailable.
	textItem := evalJS(`[{ types: ["text/plain"], getType() { return Promise.resolve(null); } }]`)
	env.Call("setStored", textItem)
	if _, _, err := device.ReadClipboardImage(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("ReadClipboardImage(text only) error = %v, want ErrUnavailable", err)
	}

	// NotAllowedError rejection maps to ErrPermissionDenied.
	t.Run("clipboard_permission_denied", func(t *testing.T) {
		deniedNav := evalJS(`({
			clipboard: {
				read() {
					const e = new Error("denied");
					e.name = "NotAllowedError";
					return Promise.reject(e);
				},
				write() {
					const e = new Error("denied");
					e.name = "NotAllowedError";
					return Promise.reject(e);
				}
			}
		})`)
		patchGlobalProp(t, "navigator", deniedNav)
		if _, _, err := device.ReadClipboardImage(ctx); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("ReadClipboardImage(NotAllowedError) = %v, want ErrPermissionDenied", err)
		}
		if err := device.WriteClipboardImage(ctx, "image/png", []byte{1}); !errors.Is(err, device.ErrPermissionDenied) {
			t.Fatalf("WriteClipboardImage(NotAllowedError) = %v, want ErrPermissionDenied", err)
		}
	})
}

func TestPointerLockWasm(t *testing.T) {
	ctx := context.Background()

	env := evalJS(`(() => {
		const listeners = new Map();
		let exitCalls = 0;
		let reqCalls = 0;
		const el = {
			requestPointerLock() {
				reqCalls++;
				return Promise.resolve();
			}
		};
		const doc = {
			pointerLockElement: null,
			addEventListener(type, fn) {
				if (!listeners.has(type)) listeners.set(type, new Set());
				listeners.get(type).add(fn);
			},
			removeEventListener(type, fn) {
				if (listeners.has(type)) listeners.get(type).delete(fn);
			},
			exitPointerLock() {
				exitCalls++;
				doc.pointerLockElement = null;
			}
		};
		return {
			doc,
			el,
			reqCalls: () => reqCalls,
			exitCalls: () => exitCalls,
			listenerCount: () => (listeners.get("pointerlockchange") || new Set()).size,
			fireChange: () => {
				for (const fn of (listeners.get("pointerlockchange") || new Set())) {
					fn();
				}
			}
		};
	})()`)
	patchGlobalProp(t, "document", env.Get("doc"))

	var ref h.ElRef
	ref.Bind(mockJSElementHandle{val: env.Get("el")})

	rootCtx, owner := rx.NewRootContext(ctx)
	locked := device.PointerLocked(rootCtx)
	if locked(rx.Untracked()) {
		t.Fatal("initial PointerLocked = true, want false")
	}
	if env.Call("listenerCount").Int() != 1 {
		t.Fatalf("pointerlockchange listener count = %d, want 1", env.Call("listenerCount").Int())
	}

	if err := device.RequestPointerLock(&ref); err != nil {
		t.Fatalf("RequestPointerLock() error = %v", err)
	}
	if env.Call("reqCalls").Int() != 1 {
		t.Fatalf("requestPointerLock calls = %d, want 1", env.Call("reqCalls").Int())
	}

	// Simulate browser locking pointer and firing pointerlockchange.
	env.Get("doc").Set("pointerLockElement", env.Get("el"))
	env.Call("fireChange")
	if !locked(rx.Untracked()) {
		t.Fatal("PointerLocked after lock = false, want true")
	}

	if err := device.ExitPointerLock(); err != nil {
		t.Fatalf("ExitPointerLock() error = %v", err)
	}
	if env.Call("exitCalls").Int() != 1 {
		t.Fatalf("exitPointerLock calls = %d, want 1", env.Call("exitCalls").Int())
	}
	env.Call("fireChange")
	if locked(rx.Untracked()) {
		t.Fatal("PointerLocked after exit = true, want false")
	}

	// Owner disposal removes pointerlockchange listener cleanly.
	owner.Dispose()
	if env.Call("listenerCount").Int() != 0 {
		t.Fatalf("pointerlockchange listener count after Owner.Dispose() = %d, want 0", env.Call("listenerCount").Int())
	}

	// Throwing document.pointerLockElement getter must not panic Wasm.
	t.Run("throwing_pointer_lock_element_getter", func(t *testing.T) {
		doc := evalJS(`(() => {
			const o = {};
			Object.defineProperty(o, "pointerLockElement", {
				get() { const e = new Error("blocked"); e.name = "SecurityError"; throw e; }
			});
			return o;
		})()`)
		patchGlobalProp(t, "document", doc)
		if device.PointerLocked(ctx)(rx.Untracked()) {
			t.Fatal("PointerLocked(throwing getter) = true, want false")
		}
	})
}

func TestShowNotificationWasmInEventDispatchGuard(t *testing.T) {
	if devhook.Enabled {
		t.Skip("fwdev panics with FW-APP-BLOCKING-HANDLER before the production error is returned; see app/events_dispatch_scope_fwdev_wasm_test.go")
	}
	ctx := context.Background()

	// Simulate Android Chrome: `new Notification(...)` throws TypeError and
	// `navigator.serviceWorker.getRegistration()` returns a Promise resolving
	// to an active registration with `showNotification()`.
	env := evalJS(`(() => {
		const calls = [];
		let getRegCalls = 0;
		function AndroidNotification() {
			throw new TypeError("Failed to construct 'Notification': Illegal constructor. Use ServiceWorkerRegistration.showNotification() instead.");
		}
		AndroidNotification.permission = "granted";
		AndroidNotification.requestPermission = () => Promise.resolve("granted");
		const nav = {
			serviceWorker: {
				getRegistration() {
					getRegCalls++;
					return Promise.resolve({
						active: { state: "activated" },
						showNotification(title, opts) {
							calls.push({ title, opts });
							return Promise.resolve();
						}
					});
				}
			},
			clipboard: {
				readText() { return Promise.resolve("copied"); },
				writeText() { return Promise.resolve(); }
			},
			setAppBadge() { return Promise.resolve(); },
			clearAppBadge() { return Promise.resolve(); },
			geolocation: {
				getCurrentPosition(ok) { ok({ coords: { latitude: 1, longitude: 2, accuracy: 3 }, timestamp: 4 }); }
			}
		};
		return { ctor: AndroidNotification, nav, calls, getRegCalls: () => getRegCalls };
	})()`)
	patchGlobalProp(t, "Notification", env.Get("ctor"))
	patchGlobalProp(t, "navigator", env.Get("nav"))

	// Simulate synchronous DOM click handler dispatch in a production build
	// (jsutil.EnterEventDispatch is always active, even when devhook is disabled).
	func() {
		ctx, exitDispatch := jsutil.WithEventDispatch(ctx)
		defer exitDispatch()

		if err := device.ShowNotification(ctx, "Hi", "Body"); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("ShowNotification inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if _, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
			Title:   "Hi Options",
			Body:    "Body Options",
			OnClick: func() {},
		}); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("ShowNotificationWithOptions inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if _, err := device.RequestNotificationPermission(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("RequestNotificationPermission inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if _, err := device.ClipboardReadText(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("ClipboardReadText inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if err := device.ClipboardWriteText(ctx, "x"); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("ClipboardWriteText inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if err := device.SetAppBadge(ctx, 2); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("SetAppBadge inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if err := device.ClearAppBadge(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("ClearAppBadge inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if _, err := device.CurrentPosition(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("CurrentPosition inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
	}()

	if env.Call("getRegCalls").Int() != 0 {
		t.Fatalf("getRegistration called %d times during event dispatch, want 0", env.Call("getRegCalls").Int())
	}

	// After exiting event dispatch, running inside a goroutine must succeed cleanly.
	done := make(chan error, 1)
	go func() {
		if err := device.ShowNotification(ctx, "Hi", "Body"); err != nil {
			done <- err
			return
		}
		_, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
			Title:   "Hi Options",
			Body:    "Body Options",
			OnClick: func() {},
		})
		done <- err
	}()
	if err := <-done; err != nil {
		t.Fatalf("ShowNotification outside event dispatch (goroutine) error = %v", err)
	}
	if env.Get("calls").Length() != 2 {
		t.Fatalf("showNotification calls after goroutine = %d, want 2", env.Get("calls").Length())
	}
}

func TestFilesFromDropWasm(t *testing.T) {
	ctx := context.Background()
	events := evalJS(`(() => {
		const files = [
			new File(["hello"], "a.txt", { type: "text/plain" }),
			new File([], "empty.bin"),
			new File(["x"], "résumé 日本.pdf"),
			new File(["y"], "a.txt", { type: "text/plain" }),
		];
		return {
			drop: { dataTransfer: { files } },
			paste: { clipboardData: { files: [files[0]] } },
			none: { dataTransfer: { files: [] } },
			bare: {},
		};
	})()`)

	t.Run("drop_order_and_metadata", func(t *testing.T) {
		got := device.FilesFromDrop(h.NewEvent(view.EventData{RawVal: events.Get("drop")}))
		wantNames := []string{"a.txt", "empty.bin", "résumé 日本.pdf", "a.txt"}
		wantSizes := []int64{5, 0, 1, 1}
		if len(got) != len(wantNames) {
			t.Fatalf("len(got) = %d, want %d", len(got), len(wantNames))
		}
		for i := range wantNames {
			if got[i].Name != wantNames[i] || got[i].Size != wantSizes[i] {
				t.Fatalf("got[%d] = (%q, %d), want (%q, %d)", i, got[i].Name, got[i].Size, wantNames[i], wantSizes[i])
			}
		}
		if got[1].Type != "" {
			t.Fatalf("missing MIME type = %q, want empty", got[1].Type)
		}
		data, err := got[0].Bytes(ctx)
		if err != nil || string(data) != "hello" {
			t.Fatalf("got[0].Bytes() = (%q, %v), want (%q, nil)", data, err, "hello")
		}
		empty, err := got[1].Bytes(ctx)
		if err != nil || len(empty) != 0 {
			t.Fatalf("got[1].Bytes() = (%q, %v), want empty and nil", empty, err)
		}
	})

	t.Run("paste_falls_back_to_clipboard", func(t *testing.T) {
		got := device.FilesFromDrop(h.NewEvent(view.EventData{RawVal: events.Get("paste")}))
		if len(got) != 1 || got[0].Name != "a.txt" {
			t.Fatalf("paste files = %+v, want one a.txt", got)
		}
	})

	t.Run("empty_or_missing_transfer", func(t *testing.T) {
		for _, key := range []string{"none", "bare"} {
			if got := device.FilesFromDrop(h.NewEvent(view.EventData{RawVal: events.Get(key)})); len(got) != 0 {
				t.Fatalf("%s files = %d, want 0", key, len(got))
			}
		}
		if got := device.FilesFromDrop(h.NewEvent(view.EventData{})); got != nil {
			t.Fatalf("nil payload files = %v, want nil", got)
		}
	})

	t.Run("canceled_read_returns_error", func(t *testing.T) {
		got := device.FilesFromDrop(h.NewEvent(view.EventData{RawVal: events.Get("drop")}))
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := got[0].Bytes(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("Bytes(canceled) error = %v, want context.Canceled", err)
		}
	})
}
