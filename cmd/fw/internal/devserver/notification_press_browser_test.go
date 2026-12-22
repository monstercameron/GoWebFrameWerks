package devserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// The test tells one document from the next by performance.timeOrigin, so a full
// load shows as another value.
const notifyHTML = `<!doctype html><html><head><meta charset="utf-8"><title>notify fixture</title></head>
<body><div id="app"></div><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`

const notifyBoot = `const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`

// notifyPress runs the worker's own notificationclick listener on the newest
// notification that the browser holds. DevTools has no command for a press, and
// the browser refuses waitUntil on an event made by a script, so the test keeps
// the promise itself. The browser also refuses focus and openWindow without a
// press; openWindow is replaced to record its address.
const notifyPress = `(async () => {
  const shown = await self.registration.getNotifications();
  if (shown.length !== 1) return "shown " + shown.length;
  const opened = [];
  Object.defineProperty(self.clients, "openWindow", { configurable: true, value: async (url) => { opened.push(url); return null; } });
  const event = new NotificationEvent("notificationclick", { notification: shown[0] });
  let work;
  Object.defineProperty(event, "waitUntil", { value: (p) => { work = p; } });
  self.dispatchEvent(event);
  await work;
  const left = await self.registration.getNotifications();
  return JSON.stringify({ data: shown[0].data, opened, left: left.length });
})()`

// buildNotifyApp compiles testdata/notify_app against this checkout and returns
// it with Go's loader and the service worker that pwa.ServiceWorkerJS makes.
func buildNotifyApp(t *testing.T) (wasm, wasmExec, worker []byte) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found: cannot build the Wasm fixture")
	}
	_, wasmExec = buildGoFixture(t)
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string][]byte{
		"go.mod": []byte("module notifyapp\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\n" +
			"replace github.com/monstercameron/GoWebFrameWerks => " + strconv.Quote(filepath.ToSlash(repo)) + "\n"),
	}
	for _, name := range []string{"main.go", "sw_native.go"} {
		if files[name], err = os.ReadFile(filepath.Join("testdata", "notify_app", name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	goCmd := func(env []string, args ...string) []byte {
		cmd := exec.Command(goBin, args...)
		cmd.Dir = dir
		cmd.Env = append(append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off"), env...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
		}
		return out
	}
	goCmd([]string{"GOOS=js", "GOARCH=wasm"}, "build", "-o", filepath.Join(dir, "main.wasm"), ".")
	worker = goCmd(nil, "run", ".")
	if wasm, err = os.ReadFile(filepath.Join(dir, "main.wasm")); err != nil {
		t.Fatal(err)
	}
	return wasm, wasmExec, worker
}

// notifyBrowser is a browser with the fixture's origin allowed to notify.
type notifyBrowser struct {
	t      *testing.T
	ctx    context.Context
	b      *cdp.Browser
	origin string
}

// eval returns the JSON value of a promise or expression in s.
func (n *notifyBrowser) eval(s *cdp.Session, expr string) string {
	n.t.Helper()
	res, err := s.Evaluate(n.ctx, expr, true)
	if err != nil || res.Exception != "" {
		n.t.Fatalf("evaluate %s: %v %s", expr, err, res.Exception)
	}
	return string(res.Value)
}

// until waits for expr to be true in the page. A navigation drops the page's
// JavaScript context, so an error only means another try.
func (n *notifyBrowser) until(s *cdp.Session, expr string) {
	n.t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		res, err := s.Evaluate(n.ctx, expr, true)
		if err == nil && string(res.Value) == "true" {
			return
		}
		select {
		case <-n.ctx.Done():
			n.t.Fatalf("page never reached %s: got %s %s, %v", expr, res.Value, res.Exception, err)
		case <-tick.C:
		}
	}
}

// openPage opens url in a new tab and waits until the app runs.
func (n *notifyBrowser) openPage(path string) (*cdp.Session, string) {
	n.t.Helper()
	id, err := n.b.Client().CreateTarget(n.ctx, n.origin+path, false)
	if err != nil {
		n.t.Fatal(err)
	}
	s, err := n.b.Client().Attach(n.ctx, id)
	if err != nil {
		n.t.Fatal(err)
	}
	n.until(s, `!!window.fx && !!document.getElementById("page")`)
	return s, id
}

// targets returns the ids of the fixture's targets of one type.
func (n *notifyBrowser) targets(typ string) []string {
	n.t.Helper()
	all, err := n.b.Client().Targets(n.ctx)
	if err != nil {
		n.t.Fatal(err)
	}
	var ids []string
	for _, info := range all {
		if info.Type == typ && strings.HasPrefix(info.URL, n.origin) {
			ids = append(ids, info.TargetID)
		}
	}
	return ids
}

type pressResult struct {
	Data struct {
		URL  string `json:"url"`
		Data string `json:"data"`
	} `json:"data"`
	Opened []string `json:"opened"`
	Left   int      `json:"left"`
}

// press runs notifyPress in the service worker.
func (n *notifyBrowser) press() pressResult {
	n.t.Helper()
	ids := n.targets("service_worker")
	if len(ids) != 1 {
		n.t.Fatalf("%d service workers, want 1", len(ids))
	}
	worker, err := n.b.Client().Attach(n.ctx, ids[0])
	if err != nil {
		n.t.Fatal(err)
	}
	var text string
	raw := n.eval(worker, notifyPress)
	if err := json.Unmarshal([]byte(raw), &text); err != nil {
		n.t.Fatalf("press returned %s: %v", raw, err)
	}
	var res pressResult
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		n.t.Fatalf("press returned %q: %v", text, err)
	}
	if res.Left != 0 {
		n.t.Errorf("%d notifications left after the press, want 0", res.Left)
	}
	return res
}

// TestNotificationPressInBrowser presses notifications of a real app in Chrome:
// the worker that pwa.ServiceWorkerJS makes, device.NotificationOptions.URL and
// the router's listener work together.
func TestNotificationPressInBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs an app in a browser; skipped with -short")
	}
	exe := cdp.FindBrowser()
	if exe == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	wasm, wasmExec, worker := buildNotifyApp(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, contentType := []byte(notifyHTML), "text/html; charset=utf-8"
		switch r.URL.Path {
		case "/wasm_exec.js":
			body, contentType = wasmExec, "text/javascript"
		case "/boot.js":
			body, contentType = []byte(notifyBoot), "text/javascript"
		case "/sw.js":
			body, contentType = worker, "text/javascript"
		case "/main.wasm":
			body, contentType = wasm, "application/wasm"
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}))
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	b, err := cdp.Launch(ctx, cdp.LaunchOptions{Executable: exe, ProfileRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if err := b.Client().Browser().Call(ctx, "Browser.grantPermissions", map[string]any{
		"origin": srv.URL, "permissions": []string{"notifications"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	n := &notifyBrowser{t: t, ctx: ctx, b: b, origin: srv.URL}

	page, pageID := n.openPage("/home")
	if got := n.eval(page, `fx.register()`); got != `"ok"` {
		t.Fatalf("register: %s", got)
	}
	n.until(page, `!!navigator.serviceWorker.controller`)
	if got := n.eval(page, `fx.show("https://evil.test/")`); !strings.Contains(got, "same origin") {
		t.Fatalf("show of another origin = %s, want an error", got)
	}

	show := func(url string) {
		t.Helper()
		if got := n.eval(page, `fx.show(`+strconv.Quote(url)+`)`); got != `"ok"` {
			t.Fatalf("show %s: %s", url, got)
		}
	}
	document := n.eval(page, `performance.timeOrigin`)

	// The router takes the open window there without loading it again.
	show("/notifications?open=7")
	res := n.press()
	if want := srv.URL + "/notifications?open=7"; res.Data.URL != want || res.Data.Data != "d" {
		t.Errorf("notification data = %+v, want url %s and data d", res.Data, want)
	}
	n.until(page, `location.pathname + location.search === "/notifications?open=7" && document.getElementById("page").textContent === "notifications"`)
	if got := n.eval(page, `performance.timeOrigin`); got != document {
		t.Error("the press loaded the page again; the router should have opened the address")
	}

	// The router has no such route, so the worker loads it in the same window.
	show("/files/report.html")
	if res = n.press(); len(res.Opened) != 0 {
		t.Errorf("the press opened %q, want the open window reused", res.Opened)
	}
	n.until(page, `location.pathname === "/files/report.html" && performance.timeOrigin !== `+document+` && !!window.fx`)
	if pages := n.targets("page"); len(pages) != 1 {
		t.Errorf("%d windows of the app, want 1", len(pages))
	}

	// The constructor path, chosen because of the callback.
	if _, err := page.Navigate(ctx, srv.URL+"/home"); err != nil {
		t.Fatal(err)
	}
	n.until(page, `location.pathname === "/home" && !!window.fx && !!document.getElementById("page")`)
	document = n.eval(page, `performance.timeOrigin`)
	n.eval(page, `(() => { const N = Notification; window.Notification = class extends N { constructor(t, o) { super(t, o); window.last = this; } }; })()`)
	if got := n.eval(page, `fx.showWithCallback("/notifications?open=8")`); got != `"ok"` {
		t.Fatalf("show with a callback: %s", got)
	}
	n.eval(page, `void last.dispatchEvent(new Event("click"))`)
	n.until(page, `window.clicked === true && location.pathname + location.search === "/notifications?open=8"`)
	if got := n.eval(page, `performance.timeOrigin`); got != document {
		t.Error("the press on a constructed notification loaded the page again")
	}

	// The page is closed before the press.
	show("/notifications?open=9")
	if err := b.Client().CloseTarget(ctx, pageID); err != nil {
		t.Fatal(err)
	}
	for len(n.targets("page")) != 0 {
		if ctx.Err() != nil {
			t.Fatal("the page did not close")
		}
	}
	res = n.press()
	if want := srv.URL + "/notifications?open=9"; len(res.Opened) != 1 || res.Opened[0] != want {
		t.Errorf("the press opened %q, want %s", res.Opened, want)
	}
}
