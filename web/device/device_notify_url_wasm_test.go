//go:build js && wasm

package device_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// notifyPage is a page at https://app.test with a stub Notification.
type notifyPage struct{ env js.Value }

// installNotifyPage patches the page's globals. baseHref is the <base href> of
// the page or "". A worker registration is active when withWorker is set. The
// stub constructor throws when noConstructor is set, as on Android Chrome.
func installNotifyPage(t *testing.T, baseHref string, withWorker, noConstructor bool) notifyPage {
	t.Helper()
	env := js.Global().Get("Function").New("baseHref", "withWorker", "noConstructor", `
		const log = [];
		const shown = [];
		function MockNotification(title, opts) {
			if (noConstructor) throw new TypeError("Illegal constructor");
			this.opts = opts;
			this.close = () => { log.push("close"); if (this.onclose) this.onclose(); };
			shown.push(this);
		}
		MockNotification.permission = "granted";
		const reg = { active: {}, showNotification(title, opts) { shown.push({ opts, worker: true }); return Promise.resolve(); } };
		const base = baseHref ? { href: baseHref } : null;
		return {
			log, shown, taken: false,
			Notification: MockNotification,
			navigator: withWorker ? { serviceWorker: { getRegistration: () => Promise.resolve(reg) } } : {},
			location: {
				href: "https://app.test/repo/home?x=1", origin: "https://app.test", protocol: "https:",
				assign(url) { log.push("assign " + url); },
			},
			document: { querySelector: (sel) => (sel === "base[href]" ? base : null) },
			focus() { log.push("focus"); },
			dispatchEvent(ev) {
				log.push(ev.type + " " + ev.detail.url);
				if (this.taken) ev.preventDefault();
				return !ev.defaultPrevented;
			},
		};
	`).Invoke(baseHref, withWorker, noConstructor)
	p := notifyPage{env: env}
	for _, name := range []string{"Notification", "navigator", "location", "document", "focus"} {
		patchGlobalProp(t, name, env.Get(name))
	}
	patchGlobalProp(t, "dispatchEvent", env.Get("dispatchEvent").Call("bind", env))
	return p
}

func (p notifyPage) log() string { return p.env.Get("log").Call("join", "; ").String() }

func (p notifyPage) last(t *testing.T) js.Value {
	t.Helper()
	n := p.env.Get("shown").Length()
	if n == 0 {
		t.Fatal("no notification was shown")
	}
	return p.env.Get("shown").Index(n - 1)
}

func TestNotificationURLResolvesInPageWasm(t *testing.T) {
	const at = "https://app.test"
	tests := []struct {
		name, base, url, want string
	}{
		{name: "root-relative", url: "/n?open=7#top", want: at + "/n?open=7#top"},
		{name: "relative to the page", url: "n", want: at + "/repo/n"},
		{name: "absolute", url: at + "/n", want: at + "/n"},
		{name: "base path is added", base: at + "/repo/", url: "/n", want: at + "/repo/n"},
		{name: "base path is not added twice", base: at + "/repo/", url: "/repo/n", want: at + "/repo/n"},
		{name: "hash route under a base path", base: at + "/repo/", url: "#/n?open=7", want: at + "/repo/#/n?open=7"},
		{name: "base on another host is ignored", base: "https://cdn.test/a/", url: "/n", want: at + "/n"},
		{name: "credentials are dropped", url: "https://a:b@app.test/n", want: at + "/n"},
		{name: "other origin", url: "https://evil.test/n"},
		{name: "other port", url: at + ":8443/n"},
		{name: "scheme-relative", url: "//evil.test/n"},
		{name: "backslash", url: `/\evil.test/n`},
		{name: "javascript", url: "javascript:alert(1)"},
		{name: "blob of the same origin", url: "blob:" + at + "/1-2-3"},
		{name: "unparsable", url: "https://"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := installNotifyPage(t, tc.base, true, false)
			_, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{Title: "T", URL: tc.url, Data: "d"})
			if tc.want == "" {
				if !errors.Is(err, device.ErrInvalidNotificationURL) {
					t.Fatalf("error = %v, want ErrInvalidNotificationURL", err)
				}
				if n := page.env.Get("shown").Length(); n != 0 {
					t.Fatalf("%d notifications shown, want 0", n)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data := page.last(t).Get("opts").Get("data")
			if got := data.Get("url").String(); got != tc.want {
				t.Errorf("data.url = %q, want %q", got, tc.want)
			}
			if got := data.Get("data").String(); got != "d" {
				t.Errorf("data.data = %q, want d", got)
			}
		})
	}
}

// Without a URL the data stays the plain string that readers of it know.
func TestNotificationDataWithoutURLStaysStringWasm(t *testing.T) {
	page := installNotifyPage(t, "", true, false)
	if _, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{Title: "T", Data: "d"}); err != nil {
		t.Fatal(err)
	}
	if data := page.last(t).Get("opts").Get("data"); data.Type() != js.TypeString || data.String() != "d" {
		t.Errorf("data = %v, want the string d", data)
	}
}

// Android Chrome refuses the constructor, so the worker shows the notification
// and gets the address even though the callback is lost.
func TestNotificationURLSurvivesConstructorRefusalWasm(t *testing.T) {
	page := installNotifyPage(t, "", true, true)
	if _, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{
		Title: "T", URL: "/n", OnClick: func() { t.Error("OnClick ran without a constructor") },
	}); err != nil {
		t.Fatal(err)
	}
	last := page.last(t)
	if !last.Get("worker").Truthy() || last.Get("opts").Get("data").Get("url").String() != "https://app.test/n" {
		t.Error("the service worker did not get the address")
	}
}

func TestNotificationURLPressThroughConstructorWasm(t *testing.T) {
	const url = "https://app.test/n"
	tests := []struct {
		name  string
		taken bool
		url   string
		want  string
	}{
		{"router takes it", true, "/n", "focus; fw-navigate " + url + "; close"},
		{"full load without a router", false, "/n", "focus; fw-navigate " + url + "; assign " + url + "; close"},
		{"page is already there", false, "/repo/home?x=1", "focus; fw-navigate https://app.test/repo/home?x=1; close"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := installNotifyPage(t, "", false, false)
			page.env.Set("taken", tc.taken)
			if _, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{Title: "T", URL: tc.url}); err != nil {
				t.Fatal(err)
			}
			n := page.last(t)
			n.Call("onclick")
			if got := page.log(); got != tc.want {
				t.Errorf("press did %q, want %q", got, tc.want)
			}
			if !n.Get("onclick").IsNull() || !n.Get("onclose").IsNull() {
				t.Error("the handlers are still attached after the press closed the notification")
			}
		})
	}

	t.Run("callbacks run too", func(t *testing.T) {
		page := installNotifyPage(t, "", false, false)
		clicks, closes := 0, 0
		if _, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{
			Title: "T", URL: "/n", OnClick: func() { clicks++ }, OnClose: func() { closes++ },
		}); err != nil {
			t.Fatal(err)
		}
		page.last(t).Call("onclick")
		if clicks != 1 || closes != 1 {
			t.Errorf("clicks = %d, closes = %d, want 1 and 1", clicks, closes)
		}
	})

	// The component that showed the notification may be gone by the press.
	t.Run("address outlives the owner, callbacks do not", func(t *testing.T) {
		page := installNotifyPage(t, "", false, false)
		ctx, owner := rx.NewRootContext(context.Background())
		if _, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
			Title: "T", URL: "/n",
			OnClick: func() { t.Error("OnClick ran after its owner was disposed") },
			OnClose: func() { t.Error("OnClose ran after its owner was disposed") },
		}); err != nil {
			t.Fatal(err)
		}
		owner.Dispose()
		page.last(t).Call("onclick")
		if got, want := page.log(), "focus; fw-navigate "+url+"; assign "+url+"; close"; got != want {
			t.Errorf("press did %q, want %q", got, want)
		}
	})

	t.Run("closed handle releases its handlers", func(t *testing.T) {
		page := installNotifyPage(t, "", false, false)
		handle, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{Title: "T", URL: "/n"})
		if err != nil {
			t.Fatal(err)
		}
		handle.Close()
		if n := page.last(t); !n.Get("onclick").IsNull() || !n.Get("onclose").IsNull() {
			t.Error("the handlers are still attached after Close")
		}
	})
}
