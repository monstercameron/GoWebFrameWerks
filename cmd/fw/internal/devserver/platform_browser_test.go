package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

const platformHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>platform fixture</title></head>
<body><script src="/_fw/dev/client.js"></script><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`

const platformBoot = `WebAssembly.compileStreaming(fetch("/main.wasm")).then(async (mod) => {
  window.__FW_LOADER__ = { spawnWorker() {
    const w = new Worker("/worker.js");
    w.postMessage({ type: "fw-init", module: mod, wasmExecURL: "/wasm_exec.js" });
    return w;
  } };
  const go = new Go();
  go.run(await WebAssembly.instantiate(mod, go.importObject));
});`

const platformWorker = `self.onmessage = async (ev) => {
  const m = ev.data;
  if (!m || m.type !== "fw-init") return;
  importScripts(m.wasmExecURL);
  const go = new Go();
  go.run(await WebAssembly.instantiate(m.module, go.importObject));
};`

const platformSW = `const V = "v%VERSION%";
self.addEventListener("install", (e) => e.waitUntil(caches.open("app-" + V)
  .then((c) => c.put("/asset", new Response('{"version":"' + V + '","token":"CACHESECRET"}', { headers: { "content-type": "application/json" } })))
  .then(() => self.skipWaiting())));
self.addEventListener("activate", (e) => e.waitUntil(caches.keys()
  .then((keys) => Promise.all(keys.filter((k) => k !== "app-" + V).map((k) => caches.delete(k))))
  .then(() => console.log("SW activated " + V))));`

// buildPlatformApp compiles testdata/platform_app against this checkout.
func buildPlatformApp(t *testing.T) (wasm, wasmExec []byte) {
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
	src, err := os.ReadFile(filepath.Join("testdata", "platform_app", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mod := "module platformapp\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\n" +
		"replace github.com/monstercameron/GoWebFrameWerks => " + strconv.Quote(filepath.ToSlash(repo)) + "\n"
	for name, data := range map[string][]byte{"go.mod": []byte(mod), "main.go": src} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(goBin, "build", "-o", filepath.Join(dir, "main.wasm"), ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the fixture app: %v\n%s", err, out)
	}
	if wasm, err = os.ReadFile(filepath.Join(dir, "main.wasm")); err != nil {
		t.Fatal(err)
	}
	return wasm, wasmExec
}

type platformServer struct {
	srv *httptest.Server
	// swVersion is what /sw.js installs; profile counts the answered queries.
	swVersion, profile atomic.Int64
}

func newPlatformServer(t *testing.T, wasm, wasmExec []byte) *platformServer {
	t.Helper()
	s := &platformServer{}
	s.swVersion.Store(1)
	mux := http.NewServeMux()
	static := func(path, contentType string, body func() []byte) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(body())
		})
	}
	fixed := func(b []byte) func() []byte { return func() []byte { return b } }
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "COOKIESECRET", Path: "/", HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: "theme", Value: "dark", Path: "/"})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(platformHTML))
	})
	static("/wasm_exec.js", "text/javascript", fixed(wasmExec))
	static("/boot.js", "text/javascript", fixed([]byte(platformBoot)))
	static("/worker.js", "text/javascript", fixed([]byte(platformWorker)))
	static("/sw.js", "text/javascript", func() []byte {
		return []byte(strings.ReplaceAll(platformSW, "%VERSION%", strconv.FormatInt(s.swVersion.Load(), 10)))
	})
	static("/main.wasm", "application/wasm", fixed(wasm))
	mux.HandleFunc("/_fw/rpc/profile", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":"answer ` + strconv.FormatInt(s.profile.Add(1), 10) + `"}`))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		s.srv.CloseClientConnections()
		s.srv.Close()
	})
	return s
}

// platform drives one managed session of the fixture.
type platform struct {
	t   *testing.T
	hub *AgentHub
	m   *BrowserManager
	ctx context.Context
}

func (p *platform) open(req mcpserver.BrowserOpenRequest) string {
	p.t.Helper()
	info, err := p.hub.OpenBrowser(p.ctx, req)
	if err != nil {
		p.t.Fatalf("open %+v: %v", req, err)
	}
	p.waitLog(info.SessionID, "APP ready")
	return info.SessionID
}

// eval runs a JavaScript expression in the session's page.
func (p *platform) eval(sid, expr string) string {
	p.t.Helper()
	mb, ok := p.m.BySession(sid)
	if !ok {
		p.t.Fatalf("no managed browser for %s", sid)
	}
	var out any
	if err := evaluateState(p.ctx, mb.page, "Promise.resolve("+expr+").then((v) => v === undefined ? null : v)", &out); err != nil {
		p.t.Fatalf("eval %s: %v", expr, err)
	}
	raw, _ := json.Marshal(out)
	return strings.Trim(string(raw), `"`)
}

func (p *platform) waitLog(sid, contains string) telemetry.ConsoleEntry {
	p.t.Helper()
	res, err := p.hub.WaitFor(p.ctx, sid, telemetry.WaitRequest{Condition: telemetry.WaitConsoleMatch, Contains: contains, Level: "debug", TimeoutMs: 20000})
	if err != nil {
		con, _ := p.hub.Console(p.ctx, sid, telemetry.ConsoleQuery{})
		raw, _ := json.Marshal(con.Entries)
		p.t.Fatalf("waiting for %q: %v\nconsole: %s", contains, err, raw)
	}
	return *res.Entry
}

func (p *platform) storage(sid string, req mcpserver.StorageRequest) (mcpserver.StorageResult, string) {
	p.t.Helper()
	res, err := p.hub.Storage(p.ctx, sid, req)
	if err != nil {
		p.t.Fatalf("fw_storage %+v: %v", req, err)
	}
	raw, _ := json.Marshal(res)
	return res, string(raw)
}

// eventually retries until ok is true; for browser state that changes with no
// event the test can subscribe to.
func (p *platform) eventually(what string, ok func() bool) {
	p.t.Helper()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(20 * time.Second)
	for !ok() {
		select {
		case <-deadline:
			p.t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

// TestPlatformToolsInBrowser proves fw_targets, second tabs, fw_storage,
// fw_permissions and fw_webauthn against a real framework app. It needs an
// installed Chrome, Chromium or Edge and skips without one.
func TestPlatformToolsInBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Wasm app and drives a browser")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	wasm, wasmExec := buildPlatformApp(t)
	app := newPlatformServer(t, wasm, wasmExec)
	root := t.TempDir()

	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ss := startServer(t, Options{ProjectDir: t.TempDir(), Config: cfg, BrowserProfileRoot: root, UpstreamAddr: app.srv.URL})
	p := &platform{t: t, hub: ss.srv.Hub(), m: ss.srv.Browsers(), ctx: ctx}
	// Passkeys need a domain name, not an IP address.
	local := "http://localhost:" + strconv.Itoa(ss.info.Port) + "/"
	sid := p.open(mcpserver.BrowserOpenRequest{URL: local})

	t.Run("workers", func(t *testing.T) {
		p.t = t
		if got := p.eval(sid, "fx.hello()"); got != "hello tools" {
			t.Fatalf("hello: got %q, want %q", got, "hello tools")
		}
		entry := p.waitLog(sid, "WORKER says tools")
		if !strings.HasPrefix(entry.Target, "worker-") {
			t.Errorf("worker log target: got %q, want worker-N", entry.Target)
		}
		targets, err := p.hub.Targets(ctx, sid)
		if err != nil {
			t.Fatalf("fw_targets: %v", err)
		}
		var page, worker bool
		for _, x := range targets.Targets {
			page = page || (x.Type == "page" && x.SessionID == sid)
			worker = worker || (x.Type == "worker" && x.Label == entry.Target)
		}
		if !page || !worker {
			t.Errorf("fw_targets: got %+v, want the page and %s", targets.Targets, entry.Target)
		}
		if got := p.eval(sid, "fx.boom()"); got != "failed" {
			t.Errorf("boom: got %q, want failed", got)
		}
		panicked := p.waitLog(sid, "panic: WORKER boom")
		if panicked.Target != entry.Target {
			t.Errorf("panic target: got %q, want %q", panicked.Target, entry.Target)
		}
		net, err := p.hub.Network(ctx, sid, telemetry.NetworkQuery{Filter: "main.wasm"})
		if err != nil || len(net.Entries) != 1 || net.Entries[0].Target != "" {
			t.Errorf("main.wasm requests: got %+v, %v; want one, from the page", net.Entries, err)
		}
	})

	t.Run("tabs", func(t *testing.T) {
		p.t = t
		first := p.eval(sid, "fx.profile()")
		if again := p.eval(sid, "fx.profile()"); again != first {
			t.Fatalf("cached profile: got %q, want %q", again, first)
		}
		p.eval(sid, `localStorage.setItem("shared", "from-first")`)
		other := p.open(mcpserver.BrowserOpenRequest{URL: local, SameContext: sid})
		if got := p.eval(other, `localStorage.getItem("shared")`); got != "from-first" {
			t.Errorf("second tab localStorage: got %q, want from-first", got)
		}
		if got := p.eval(other, "fx.invalidate()"); got != "sent" {
			t.Fatalf("invalidate: got %q", got)
		}
		p.eventually("the first tab's query to refetch", func() bool { return p.eval(sid, "fx.profile()") != first })
		list := p.m.List()
		if len(list) != 2 || list[0].PID != list[1].PID {
			t.Errorf("list: got %+v, want two tabs of one browser", list)
		}
		if err := p.hub.CloseBrowser(ctx, other); err != nil {
			t.Fatalf("close the second tab: %v", err)
		}
		targets, err := p.hub.Targets(ctx, sid)
		if err != nil {
			t.Fatalf("fw_targets after closing the tab: %v", err)
		}
		for _, x := range targets.Targets {
			if x.SessionID == other {
				t.Errorf("closed tab still listed: %+v", x)
			}
		}
		if got := p.eval(sid, "fx.invalidate()"); got != "sent" {
			t.Errorf("invalidate after the other tab closed: got %q, want sent", got)
		}
	})

	t.Run("storage", func(t *testing.T) {
		p.t = t
		p.eval(sid, `(async () => {
  localStorage.setItem("authToken", "LOCALSECRET");
  localStorage.setItem("prefs", '{"theme":"dark","password":"NESTEDSECRET"}');
  sessionStorage.setItem("draft", "hello");
  const db = await new Promise((ok) => { const r = indexedDB.open("notes", 2); r.onupgradeneeded = () => r.result.createObjectStore("items"); r.onsuccess = () => ok(r.result); });
  await new Promise((ok) => { const tx = db.transaction("items", "readwrite"); tx.objectStore("items").put({ title: "a", apiKey: "IDBSECRET" }, "one"); tx.oncomplete = ok; });
  db.close();
  return "seeded";
})()`)
		var all []string
		read := func(req mcpserver.StorageRequest) (mcpserver.StorageResult, string) {
			res, raw := p.storage(sid, req)
			all = append(all, raw)
			return res, raw
		}
		_, raw := read(mcpserver.StorageRequest{Op: "get", Area: mcpserver.AreaLocalStorage})
		for _, want := range []string{"authToken", `theme`, "dark", "from-first"} {
			if !strings.Contains(raw, want) {
				t.Errorf("localStorage get: got %s, want %q", raw, want)
			}
		}
		if _, raw = read(mcpserver.StorageRequest{Op: "get", Area: mcpserver.AreaSessionStorage, Key: "draft"}); !strings.Contains(raw, "hello") {
			t.Errorf("sessionStorage get: got %s", raw)
		}
		res, raw := read(mcpserver.StorageRequest{Op: "list", Area: mcpserver.AreaIndexedDB})
		if len(res.Databases) != 1 || len(res.Databases[0].Stores) != 1 || res.Databases[0].Stores[0].Count != 1 {
			t.Errorf("indexedDB list: got %s, want notes/items with one record", raw)
		}
		if _, raw = read(mcpserver.StorageRequest{Op: "get", Area: mcpserver.AreaIndexedDB, Database: "notes", Store: "items", Key: "one"}); !strings.Contains(raw, "title") {
			t.Errorf("indexedDB get: got %s", raw)
		}
		res, raw = read(mcpserver.StorageRequest{Op: "list", Area: mcpserver.AreaCookies})
		if len(res.Entries) != 2 || strings.Contains(raw, "dark") {
			t.Errorf("cookie list: got %s, want two names and no values", raw)
		}
		if _, raw = read(mcpserver.StorageRequest{Op: "get", Area: mcpserver.AreaCookies, IncludeValues: true}); !strings.Contains(raw, "dark") {
			t.Errorf("cookie get: got %s, want the theme value", raw)
		}
		for _, secret := range []string{"LOCALSECRET", "NESTEDSECRET", "IDBSECRET", "COOKIESECRET"} {
			if strings.Contains(strings.Join(all, "\n"), secret) {
				t.Errorf("fw_storage returned the secret %s", secret)
			}
		}
		for _, area := range []string{mcpserver.AreaLocalStorage, mcpserver.AreaSessionStorage, mcpserver.AreaIndexedDB, mcpserver.AreaCookies} {
			if res, raw := p.storage(sid, mcpserver.StorageRequest{Op: "clear", Area: area}); res.Cleared == 0 {
				t.Errorf("clear %s: got %s, want something cleared", area, raw)
			}
			res, raw := p.storage(sid, mcpserver.StorageRequest{Op: "list", Area: area})
			for _, e := range res.Entries {
				if !strings.HasPrefix(e.Key, "fw_") {
					t.Errorf("%s after clear: got %s", area, raw)
				}
			}
			if len(res.Databases) != 0 {
				t.Errorf("%s after clear: got %s", area, raw)
			}
		}
	})

	t.Run("serviceWorker", func(t *testing.T) {
		p.t = t
		if got := p.eval(sid, "fx.pwa()"); got != "registered" {
			t.Fatalf("pwa.Register: got %q", got)
		}
		cache := func() string {
			_, raw := p.storage(sid, mcpserver.StorageRequest{Op: "list", Area: mcpserver.AreaCacheStorage})
			return raw
		}
		p.eventually("the v1 cache", func() bool { return strings.Contains(cache(), "app-v1") })
		entry := p.waitLog(sid, "SW activated v1")
		if !strings.HasPrefix(entry.Target, "service_worker-") {
			t.Errorf("service worker log target: got %q", entry.Target)
		}
		res, raw := p.storage(sid, mcpserver.StorageRequest{Op: "list", Area: mcpserver.AreaServiceWorkers})
		if len(res.ServiceWorkers) != 1 || !strings.HasSuffix(res.ServiceWorkers[0].Active+res.ServiceWorkers[0].Waiting+res.ServiceWorkers[0].Installing, "/sw.js") {
			t.Errorf("serviceWorkers list: got %s", raw)
		}
		targets, err := p.hub.Targets(ctx, sid)
		found := false
		for _, x := range targets.Targets {
			found = found || x.Type == "service_worker"
		}
		if err != nil || !found {
			t.Errorf("fw_targets: got %+v, %v; want a service worker", targets.Targets, err)
		}
		app.swVersion.Store(2)
		p.eval(sid, `navigator.serviceWorker.getRegistration().then((r) => r.update()).then(() => "updated")`)
		p.eventually("the cache switch", func() bool {
			c := cache()
			return strings.Contains(c, "app-v2") && !strings.Contains(c, "app-v1")
		})
		_, raw = p.storage(sid, mcpserver.StorageRequest{Op: "get", Area: mcpserver.AreaCacheStorage, Cache: "app-v2", Key: "/asset"})
		if !strings.Contains(raw, "v2") || strings.Contains(raw, "CACHESECRET") {
			t.Errorf("cache get: got %s, want version v2 with the token redacted", raw)
		}
		for _, area := range []string{mcpserver.AreaCacheStorage, mcpserver.AreaServiceWorkers} {
			if res, raw := p.storage(sid, mcpserver.StorageRequest{Op: "clear", Area: area}); res.Cleared == 0 {
				t.Errorf("clear %s: got %s", area, raw)
			}
		}
	})

	t.Run("permissions", func(t *testing.T) {
		p.t = t
		set := func(req mcpserver.PermissionsRequest) mcpserver.PermissionsResult {
			res, err := p.hub.Permissions(ctx, sid, req)
			if err != nil {
				t.Fatalf("fw_permissions %+v: %v", req, err)
			}
			return res
		}
		state := func(name string) string {
			return p.eval(sid, `navigator.permissions.query({name: "`+name+`"}).then((s) => s.state)`)
		}
		set(mcpserver.PermissionsRequest{Deny: []string{"clipboard"}})
		if got := p.eval(sid, "fx.clipboard()"); got != "denied" {
			t.Errorf("clipboard read when denied: got %q, want the typed denial", got)
		}
		set(mcpserver.PermissionsRequest{Grant: []string{"clipboard", "geolocation"},
			Geolocation: &mcpserver.GeoPosition{Latitude: 52.5, Longitude: 13.4}})
		if got := p.eval(sid, "fx.clipboard()"); got != "ok" {
			t.Errorf("clipboard read when granted: got %q, want ok", got)
		}
		if got := p.eval(sid, `new Promise((ok, no) => navigator.geolocation.getCurrentPosition((p) => ok(p.coords.latitude), (e) => ok(e.message)))`); got != "52.5" {
			t.Errorf("geolocation: got %q, want 52.5", got)
		}
		if res := set(mcpserver.PermissionsRequest{Reset: true}); len(res.Permissions) != 0 {
			t.Errorf("reset: got %v, want nothing set", res.Permissions)
		}
		if got := state("geolocation"); got != "prompt" {
			t.Errorf("geolocation after reset: got %q, want prompt", got)
		}
		// The emulated orientation reaches the page's deviceorientation listeners.
		set(mcpserver.PermissionsRequest{Orientation: &mcpserver.Orientation{Alpha: 10, Beta: 20, Gamma: 30}})
		if got := p.eval(sid, `new Promise((ok) => { const f = (e) => { removeEventListener("deviceorientation", f); ok([e.alpha, e.beta, e.gamma].join(",")); }; addEventListener("deviceorientation", f); })`); got != "10,20,30" {
			t.Errorf("deviceorientation: got %q, want 10,20,30", got)
		}
		set(mcpserver.PermissionsRequest{Reset: true})
		// A second tab's grant is undone when its session closes.
		other := p.open(mcpserver.BrowserOpenRequest{URL: local, SameContext: sid})
		if _, err := p.hub.Permissions(ctx, other, mcpserver.PermissionsRequest{Grant: []string{"notifications"}}); err != nil {
			t.Fatalf("grant in the second tab: %v", err)
		}
		if got := state("notifications"); got != "granted" {
			t.Errorf("notifications while the tab is open: got %q, want granted", got)
		}
		if err := p.hub.CloseBrowser(ctx, other); err != nil {
			t.Fatalf("close the second tab: %v", err)
		}
		if got := state("notifications"); got != "prompt" {
			t.Errorf("notifications after closing the tab: got %q, want prompt", got)
		}
	})

	t.Run("passkeys", func(t *testing.T) {
		p.t = t
		call := func(req mcpserver.WebAuthnRequest) mcpserver.WebAuthnResult {
			res, err := p.hub.WebAuthn(ctx, sid, req)
			if err != nil {
				t.Fatalf("fw_webauthn %+v: %v", req, err)
			}
			return res
		}
		id := call(mcpserver.WebAuthnRequest{Op: "add"}).AuthenticatorID
		if got := p.eval(sid, "fx.register()"); got != "ok" {
			t.Fatalf("passkey registration: got %q, want ok", got)
		}
		creds := call(mcpserver.WebAuthnRequest{Op: "list"}).Credentials
		if len(creds) != 1 || creds[0].RPID != "localhost" || !creds[0].Resident {
			t.Errorf("credentials: got %+v, want one resident credential for localhost", creds)
		}
		if got := p.eval(sid, "fx.login()"); got != "ok" {
			t.Errorf("passkey sign-in: got %q, want ok", got)
		}
		no := false
		call(mcpserver.WebAuthnRequest{Op: "setUserVerified", UserVerified: &no})
		if got := p.eval(sid, "fx.login()"); got != "passkey cancelled" {
			t.Errorf("sign-in with failing verification: got %q, want the typed cancel", got)
		}
		if left := call(mcpserver.WebAuthnRequest{Op: "remove", AuthenticatorID: id}).Authenticators; len(left) != 0 {
			t.Errorf("after remove: got %v, want none", left)
		}
	})

	// The three kinds of authenticator of issue #222.
	t.Run("passkey prf", func(t *testing.T) {
		for _, tc := range []struct{ prf, want string }{
			{"", `{"enabled":false,"created":false,"signedIn":false,"sameAsCreated":false,"stable":false,"saltMatters":false,"byCredential":false,"unasked":false,"leaked":false}`},
			{mcpserver.PRFSignIn, `{"enabled":true,"created":false,"signedIn":true,"sameAsCreated":false,"stable":true,"saltMatters":true,"byCredential":true,"unasked":false,"leaked":false}`},
			{mcpserver.PRFCreate, `{"enabled":true,"created":true,"signedIn":true,"sameAsCreated":true,"stable":true,"saltMatters":true,"byCredential":true,"unasked":false,"leaked":false}`},
		} {
			t.Run("authenticator "+tc.prf, func(t *testing.T) {
				p.t = t
				added, err := p.hub.WebAuthn(ctx, sid, mcpserver.WebAuthnRequest{Op: "add", PRF: tc.prf})
				if err != nil {
					t.Fatalf("fw_webauthn add: %v", err)
				}
				if got := p.eval(sid, "fx.passkeyPRF().then((s) => s.replaceAll('\"', ''))"); got != strings.ReplaceAll(tc.want, `"`, "") {
					t.Errorf("got  %s\nwant %s", got, tc.want)
				}
				if _, err := p.hub.WebAuthn(ctx, sid, mcpserver.WebAuthnRequest{Op: "remove", AuthenticatorID: added.AuthenticatorID}); err != nil {
					t.Fatalf("fw_webauthn remove: %v", err)
				}
			})
		}
		for _, req := range []mcpserver.WebAuthnRequest{
			{Op: "add", PRF: "always"},
			{Op: "add", PRF: mcpserver.PRFSignIn, Protocol: "u2f"},
		} {
			if res, err := p.hub.WebAuthn(ctx, sid, req); err == nil || len(res.Authenticators) != 0 {
				t.Errorf("fw_webauthn %+v: got %+v, %v; want an error", req, res, err)
			}
		}
	})

	p.t = t
	// Closing the first session takes its tabs and the profile with it, and a
	// manual tab has no protocol connection.
	second := p.open(mcpserver.BrowserOpenRequest{URL: local, SameContext: sid})
	pid := p.m.List()[0].PID
	if err := p.hub.CloseBrowser(ctx, sid); err != nil {
		t.Fatalf("close: %v", err)
	}
	if list := p.m.List(); len(list) != 0 {
		t.Errorf("after closing the first session: got %+v, want no sessions (%s was its tab)", list, second)
	}
	requireNoLeftovers(t, root, pid)
	// Nothing persists between sessions: a new browser starts from an empty profile.
	fresh := p.open(mcpserver.BrowserOpenRequest{URL: local})
	if got := p.eval(fresh, `localStorage.getItem("shared") === null && localStorage.getItem("authToken") === null ? "fresh" : "kept"`); got != "fresh" {
		t.Errorf("localStorage in a new session: got %q, want fresh", got)
	}
	if res, raw := p.storage(fresh, mcpserver.StorageRequest{Op: "list", Area: mcpserver.AreaIndexedDB}); len(res.Databases) != 0 {
		t.Errorf("indexedDB in a new session: got %s, want none", raw)
	}
	p.hub.RegisterSession(mcpserver.SessionInfo{ID: "manual-tab"})
	_, err := p.hub.Storage(ctx, "manual-tab", mcpserver.StorageRequest{Op: "list", Area: mcpserver.AreaCookies})
	var coded interface{ FWCode() string }
	if err == nil || !errors.As(err, &coded) || coded.FWCode() != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("storage of a manual tab: got %v, want FW-BROWSER-NOT-MANAGED", err)
	}
}
