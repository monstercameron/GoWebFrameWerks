//go:build js && wasm

package router

import (
	"context"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const openOrigin = "https://app.test"

// bindOpenRequestApp binds mux at initial in a mock window of openOrigin and
// returns navigator.serviceWorker as a real EventTarget.
func bindOpenRequestApp(t *testing.T, m *Mux, initial, hash string) (*Context, *mockBrowserEnv, js.Value, *rx.Owner) {
	t.Helper()
	env := installMockWindow(t, hash)
	loc := js.Global().Get("window").Get("location")
	loc.Set("origin", openOrigin)
	loc.Set("protocol", "https:")

	object := js.Global().Get("Object")
	prev := object.Call("getOwnPropertyDescriptor", js.Global(), "navigator")
	workers := js.Global().Get("EventTarget").New()
	js.Global().Get("Function").New("workers", `Object.defineProperty(globalThis, "navigator",
		{ value: { serviceWorker: workers }, configurable: true, writable: true });`).Invoke(workers)
	t.Cleanup(func() {
		if prev.IsUndefined() {
			js.Global().Delete("navigator")
			return
		}
		object.Call("defineProperty", js.Global(), "navigator", prev)
	})

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	return m.Bind(ctx, initial, nil), env, workers, owner
}

// postOpenRequest sends what the service worker sends and returns its answer:
// "true", "false" or "none".
func postOpenRequest(workers js.Value, typ, url string) string {
	return js.Global().Get("Function").New("workers", "type", "url", `
		let answer = "none";
		const ev = new Event("message");
		ev.data = { type, url };
		ev.ports = [{ postMessage: (m) => { answer = String(m.ok); } }];
		workers.dispatchEvent(ev);
		return answer;
	`).Invoke(workers, typ, url).String()
}

func openRequestMux(opts ...MuxOption) *Mux {
	m := New(opts...)
	page := func(context.Context, *Context) h.Node { return h.T("page") }
	m.HandleIndex(page)
	m.Handle("/home", page)
	m.Handle("/notifications", page)
	return m
}

func TestWasmOpenRequestFromServiceWorker(t *testing.T) {
	tests := []struct {
		name    string
		typ     string
		url     string
		answer  string
		wantURL string
	}{
		{"route", openRequestType, openOrigin + "/notifications?open=7#top", "true", "/notifications?open=7#top"},
		{"address that is open", openRequestType, openOrigin + "/home", "true", ""},
		{"no route", openRequestType, openOrigin + "/report.pdf", "false", ""},
		{"other origin", openRequestType, "https://evil.test/notifications", "false", ""},
		{"blob of the same origin", openRequestType, "blob:" + openOrigin + "/notifications", "false", ""},
		{"path that reads as another site", openRequestType, openOrigin + "//evil.test/x", "false", ""},
		{"not an address", openRequestType, "https://", "false", ""},
		{"other message", "fw-bg-sync", openOrigin + "/notifications", "none", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rc, env, workers, _ := bindOpenRequestApp(t, openRequestMux(), "/home", "")
			if got := postOpenRequest(workers, tc.typ, tc.url); got != tc.answer {
				t.Fatalf("answer = %s, want %s", got, tc.answer)
			}
			pushes := func() []string {
				env.mu.Lock()
				defer env.mu.Unlock()
				var urls []string
				for _, c := range env.pushCalls {
					urls = append(urls, c.url)
				}
				return urls
			}
			if tc.wantURL == "" {
				if !holdsFor(20*time.Millisecond, time.Millisecond, func() bool { return len(pushes()) == 0 }) {
					t.Fatalf("pushed %q, want no navigation", pushes())
				}
				return
			}
			if !pollUntil(10*time.Second, time.Millisecond, func() bool { return len(pushes()) == 1 }) {
				t.Fatalf("pushed %q, want one entry", pushes())
			}
			if got := pushes()[0]; got != tc.wantURL {
				t.Errorf("pushed %q, want %q", got, tc.wantURL)
			}
			if got := rc.Path(rx.Untracked()); got != "/notifications" {
				t.Errorf("path = %q, want /notifications", got)
			}
		})
	}
}

func TestWasmOpenRequestInHashMode(t *testing.T) {
	tests := []struct {
		name, url, answer, want string
	}{
		{"route in the fragment", openOrigin + "/repo/#/notifications?open=7", "true", "/notifications"},
		{"another document", openOrigin + "/notifications", "false", "/home"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rc, _, workers, _ := bindOpenRequestApp(t, openRequestMux(WithHashMode()), "/home", "#/home")
			js.Global().Get("window").Get("location").Set("pathname", "/repo/")
			if got := postOpenRequest(workers, openRequestType, tc.url); got != tc.answer {
				t.Fatalf("answer = %s, want %s", got, tc.answer)
			}
			if !pollUntil(10*time.Second, time.Millisecond, func() bool { return rc.Path(rx.Untracked()) == tc.want }) {
				t.Errorf("path = %q, want %q", rc.Path(rx.Untracked()), tc.want)
			}
		})
	}
}

// web/device sends the request as a cancelable event on window.
func TestWasmOpenRequestEvent(t *testing.T) {
	rc, env, _, _ := bindOpenRequestApp(t, openRequestMux(), "/home", "")
	send := func(url string) (taken bool) {
		ev := js.Global().Get("Function").New("type", "url",
			`return new CustomEvent(type, { detail: { url }, cancelable: true });`).Invoke(openRequestType, url)
		env.mu.Lock()
		fn := env.listeners[openRequestType]
		env.mu.Unlock()
		fn.Invoke(ev)
		return ev.Get("defaultPrevented").Bool()
	}
	if send(openOrigin + "/report.pdf") {
		t.Error("the router took an address it has no route for")
	}
	if !send(openOrigin + "/notifications") {
		t.Error("the router did not take its own route")
	}
	if !pollUntil(10*time.Second, time.Millisecond, func() bool { return rc.Path(rx.Untracked()) == "/notifications" }) {
		t.Errorf("path = %q, want /notifications", rc.Path(rx.Untracked()))
	}
}

func TestWasmOpenRequestStopsAfterDispose(t *testing.T) {
	_, env, workers, owner := bindOpenRequestApp(t, openRequestMux(), "/home", "")
	owner.Dispose()
	if got := postOpenRequest(workers, openRequestType, openOrigin+"/notifications"); got != "none" {
		t.Errorf("answer after dispose = %s, want none", got)
	}
	env.mu.Lock()
	defer env.mu.Unlock()
	if _, ok := env.listeners[openRequestType]; ok {
		t.Error("the window listener is still attached after dispose")
	}
}
