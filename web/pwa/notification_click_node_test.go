//go:build !js || !wasm

package pwa

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// clickHarness runs the generated worker against stub clients and prints what
// one push or press did, as JSON. The scenario and the script arrive on stdin.
const clickHarness = `
const vm = require("vm");
const { script, scenario: sc } = JSON.parse(require("fs").readFileSync(0, "utf8"));
const origin = "https://app.test";
const log = [];
const handlers = {};
const windows = (sc.windows || []).map((w, i) => ({
  id: "w" + i, url: w.url, focused: !!w.focused,
  visibilityState: w.visible ? "visible" : "hidden",
  frameType: w.nested ? "nested" : "top-level",
  controlled: !w.uncontrolled,
  focus() {
    if (w.focusFails) return Promise.reject(new Error("not allowed"));
    log.push("focus " + this.id);
    return Promise.resolve(this);
  },
  navigate(url) {
    if (w.uncontrolled) return Promise.reject(new TypeError("not controlled"));
    log.push("navigate " + this.id + " " + url);
    return Promise.resolve(this);
  },
  postMessage(msg, ports) {
    log.push("message " + this.id + " " + msg.type + " " + msg.url);
    if (w.answer !== undefined) ports[0].postMessage({ ok: w.answer });
  },
}));
const self = {
  location: { origin, protocol: "https:" },
  registration: {
    scope: origin + (sc.scope || "/"),
    showNotification(title, options) { log.push("show " + JSON.stringify(options.data)); return Promise.resolve(); },
  },
  clients: {
    matchAll: (o) => Promise.resolve(windows.filter((w) => w.controlled || o.includeUncontrolled)),
    openWindow(url) { log.push("open " + url); return Promise.resolve(null); },
  },
  addEventListener(type, fn) { handlers[type] = fn; },
};
// Timers fire at once, so a page that never answers costs no real time.
const setTimeout = (fn) => setImmediate(() => setImmediate(() => setImmediate(fn)));
class MessageChannel {
  constructor() {
    this.port1 = { onmessage: null, close() {} };
    this.port2 = { postMessage: (data) => queueMicrotask(() => this.port1.onmessage && this.port1.onmessage({ data })) };
  }
}
vm.runInNewContext(script, { self, URL, MessageChannel, setTimeout, clearTimeout: clearImmediate, Promise });
let work;
const event = { waitUntil(p) { work = p; } };
if ("push" in sc) {
  event.data = { json: () => sc.push };
  handlers.push(event);
} else {
  event.notification = { data: sc.data, close() { log.push("close"); } };
  handlers.notificationclick(event);
}
Promise.resolve(work).then(() => console.log(JSON.stringify(log)));
`

type clickWindow struct {
	URL          string `json:"url"`
	Focused      bool   `json:"focused"`
	Visible      bool   `json:"visible"`
	Nested       bool   `json:"nested"`
	Uncontrolled bool   `json:"uncontrolled"`
	FocusFails   bool   `json:"focusFails"`
	Answer       *bool  `json:"answer,omitempty"` // nil: a page that never answers
}

func runWorkerScenario(t *testing.T, scenario map[string]any) []string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; the worker script needs a JavaScript engine")
	}
	in, err := json.Marshal(map[string]any{
		"script":   string(ServiceWorkerJS(ServerConfig{Name: "Click App", BuildHash: "v1"})),
		"scenario": scenario,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", clickHarness)
	cmd.Stdin = bytes.NewReader(in)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run the worker: %v\n%s", err, stderr.String())
	}
	var log []string
	if err := json.Unmarshal(out, &log); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	return log
}

func TestServiceWorkerNotificationClickInNode(t *testing.T) {
	const at = "https://app.test"
	yes, no := true, false
	link := func(url string) map[string]any { return map[string]any{"url": url, "data": "d"} }
	tests := []struct {
		name    string
		scope   string
		data    any
		windows []clickWindow
		want    []string
	}{
		{
			name: "page closed opens the address",
			data: link(at + "/notifications?open=7"),
			want: []string{"open " + at + "/notifications?open=7"},
		},
		{
			name: "relative address of an older push",
			data: link("/notifications?open=7"),
			want: []string{"open " + at + "/notifications?open=7"},
		},
		{
			name:    "open window goes there through the router",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/home", Answer: &yes}},
			want:    []string{"focus w0", "message w0 fw-navigate " + at + "/inbox"},
		},
		{
			name:    "page that never answers is loaded at the address",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/home"}},
			want:    []string{"focus w0", "message w0 fw-navigate " + at + "/inbox", "navigate w0 " + at + "/inbox"},
		},
		{
			name:    "router declines the address",
			data:    link("/report.pdf"),
			windows: []clickWindow{{URL: at + "/home", Answer: &no}},
			want:    []string{"focus w0", "message w0 fw-navigate " + at + "/report.pdf", "navigate w0 " + at + "/report.pdf"},
		},
		{
			name:    "silent page already at the address is not reloaded",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/home"}, {URL: at + "/inbox"}},
			want:    []string{"focus w1", "message w1 fw-navigate " + at + "/inbox"},
		},
		{
			name:    "focused window wins over a visible one",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/a", Answer: &yes}, {URL: at + "/b", Visible: true, Answer: &yes}, {URL: at + "/c", Visible: true, Focused: true, Answer: &yes}},
			want:    []string{"focus w2", "message w2 fw-navigate " + at + "/inbox"},
		},
		{
			name:    "refused focus still navigates",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/home", FocusFails: true, Answer: &yes}},
			want:    []string{"message w0 fw-navigate " + at + "/inbox"},
		},
		{
			// Focus uses up the press, so openWindow would be refused after it.
			name:    "silent uncontrolled window is not focused before a new one opens",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/home", Uncontrolled: true}},
			want:    []string{"message w0 fw-navigate " + at + "/inbox", "open " + at + "/inbox"},
		},
		{
			name:    "uncontrolled window that answers is reused",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/home", Uncontrolled: true, Answer: &yes}},
			want:    []string{"message w0 fw-navigate " + at + "/inbox", "focus w0"},
		},
		{
			name:    "frames are not windows of the app",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/widget", Nested: true, Answer: &yes}},
			want:    []string{"open " + at + "/inbox"},
		},
		{
			name: "string data of an older page opens the start page",
			data: "order-7",
			want: []string{"open " + at + "/"},
		},
		{
			name:    "string data only focuses an open window",
			data:    "order-7",
			windows: []clickWindow{{URL: at + "/home", Answer: &yes}},
			want:    []string{"focus w0"},
		},
		{name: "no data", data: nil, want: []string{"open " + at + "/"}},
		{name: "url of another type", data: map[string]any{"url": 7}, want: []string{"open " + at + "/"}},
		{name: "other origin", data: link("https://evil.test/x"), want: []string{"open " + at + "/"}},
		{name: "scheme-relative origin", data: link("//evil.test/x"), want: []string{"open " + at + "/"}},
		{name: "backslash origin", data: link(`/\evil.test/x`), want: []string{"open " + at + "/"}},
		{name: "tab in a scheme-relative origin", data: link("/\t/evil.test/x"), want: []string{"open " + at + "/"}},
		{name: "javascript address", data: link("javascript:alert(1)"), want: []string{"open " + at + "/"}},
		{name: "blob address of the same origin", data: link("blob:" + at + "/1-2-3"), want: []string{"open " + at + "/"}},
		{name: "credentials are dropped", data: link("https://a:b@app.test/x"), want: []string{"open " + at + "/x"}},
		{
			name:    "other origin leaves an open window where it is",
			data:    link("https://evil.test/x"),
			windows: []clickWindow{{URL: at + "/home", Answer: &yes}},
			want:    []string{"focus w0"},
		},
		{name: "base path is added", scope: "/repo/", data: link("/inbox?a=1#b"), want: []string{"open " + at + "/repo/inbox?a=1#b"}},
		{name: "base path is not added twice", scope: "/repo/", data: link("/repo/inbox"), want: []string{"open " + at + "/repo/inbox"}},
		{name: "base path itself", scope: "/repo/", data: link("/repo"), want: []string{"open " + at + "/repo"}},
		{name: "base path and hash route", scope: "/repo/", data: link("#/inbox"), want: []string{"open " + at + "/repo/#/inbox"}},
		{name: "start page under a base path", scope: "/repo/", data: link("/"), want: []string{"open " + at + "/repo/"}},
		{
			name:    "window of another app on the origin is left alone",
			scope:   "/repo/",
			data:    link("/inbox"),
			windows: []clickWindow{{URL: at + "/other/", Uncontrolled: true, Answer: &yes}},
			want:    []string{"open " + at + "/repo/inbox"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := runWorkerScenario(t, map[string]any{"scope": tc.scope, "data": tc.data, "windows": tc.windows})
			want := append([]string{"close"}, tc.want...)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("press did\n%q\nwant\n%q", got, want)
			}
		})
	}
}

func TestServiceWorkerPushDataInNode(t *testing.T) {
	tests := []struct {
		name string
		push map[string]any
		want string
	}{
		{"address", map[string]any{"url": "/inbox", "data": "d"}, `show {"url":"/inbox","data":"d"}`},
		{"no address", map[string]any{"title": "x"}, `show {"url":"","data":""}`},
		{"other origin", map[string]any{"url": "https://evil.test/"}, `show {"url":"","data":""}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := runWorkerScenario(t, map[string]any{"push": tc.push})
			if len(got) != 1 || got[0] != tc.want {
				t.Errorf("push showed %q, want %q", got, tc.want)
			}
		})
	}
}
