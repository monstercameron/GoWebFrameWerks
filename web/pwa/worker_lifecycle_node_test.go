//go:build !js || !wasm

package pwa

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// lifecycleHarness is a browser with one Cache Storage, one registration and a
// server, and runs the generated workers against it. The steps arrive on stdin;
// the result of each is printed as JSON.
const lifecycleHarness = `
const vm = require("vm");
const { steps } = JSON.parse(require("fs").readFileSync(0, "utf8"));
const origin = "https://app.test";
const stores = new Map();
const deleted = [];
const messages = [];
const registration = { scope: origin + "/", installing: null, waiting: null, active: null };
let server = {};
let offline = false;
let quota = Infinity;
let requests = [];
let dropAt = "";

const bytesOf = async (resp) => Buffer.from(await resp.arrayBuffer());
const hrefOf = (key) => typeof key === "string" ? new URL(key, origin).href : key.url;

class StubCache {
  constructor() { this.entries = new Map(); }
  async put(key, resp) {
    if ((resp.headers.get("vary") || "").includes("*")) throw new TypeError("Vary: *");
    const entry = { status: resp.status, headers: [...resp.headers], body: await bytesOf(resp) };
    if (entry.body.length > quota) throw new DOMException("Quota exceeded.", "QuotaExceededError");
    this.entries.set(hrefOf(key), entry);
  }
  async match(key) {
    const e = this.entries.get(hrefOf(key));
    return e && new Response(e.body, { status: e.status, headers: e.headers });
  }
  async addAll(urls) {
    for (const u of urls) {
      const resp = await fetch(u);
      if (!resp.ok) throw new TypeError("bad status");
      await this.put(u, resp);
    }
  }
}
const caches = {
  async open(name) { if (!stores.has(name)) stores.set(name, new StubCache()); return stores.get(name); },
  async has(name) { return stores.has(name); },
  async keys() { return [...stores.keys()]; },
  async delete(name) { deleted.push(name); return stores.delete(name); },
  async match(key, options = {}) {
    for (const [name, cache] of stores) {
      if (options.cacheName !== undefined && options.cacheName !== name) continue;
      const hit = await cache.match(key);
      if (hit) return hit;
    }
    return undefined;
  },
};
async function fetch(input) {
  const url = new URL(hrefOf(input));
  requests.push(url.pathname + url.search);
  if (url.pathname === dropAt) stores.clear();
  if (offline) throw new TypeError("Failed to fetch");
  const a = server[url.pathname + url.search] || { status: 404, body: "", type: "text/plain" };
  const headers = { ...(a.headers || {}) };
  if (a.type) headers["Content-Type"] = a.type;
  const resp = new Response(Buffer.from(a.body, "base64"), { status: a.status || 200, headers });
  Object.defineProperty(resp, "url", { value: a.redirect ? origin + a.redirect : url.href });
  Object.defineProperty(resp, "redirected", { value: !!a.redirect });
  const clone = resp.clone.bind(resp);
  resp.clone = () => { const c = clone(); Object.defineProperty(c, "redirected", { value: !!a.redirect }); return c; };
  return resp;
}
function start(script) {
  const handlers = {};
  const self = {
    location: { origin, protocol: "https:", href: origin + "/sw.js" },
    registration,
    clients: {
      claim: async () => undefined,
      matchAll: async () => ["/", "/deep"].map((p) => ({ url: origin + p, postMessage: (m) => messages.push(m) }))
        .concat([{ url: "https://app.testother/", postMessage: () => messages.push("other app") }]),
    },
    addEventListener(type, fn) { handlers[type] = fn; },
  };
  vm.runInNewContext(script, { self, caches, fetch, URL, Response, Headers, DecompressionStream, crypto, Uint8Array,
    MessageChannel, setTimeout, clearTimeout });
  return handlers;
}
const workers = {};
async function extend(handler, event) {
  const work = [];
  event.waitUntil = (p) => work.push(p);
  handler(event);
  for (let i = 0; i < work.length; i++) await work[i];
}
const run = {
  async server(s) { server = s.files; },
  async offline(s) { offline = s.on; },
  async quota(s) { quota = s.bytes; },
  // dropWhile deletes every store as soon as the server is asked for a file.
  async dropWhile(s) { dropAt = s.url; },
  async forget(s) { for (const cache of stores.values()) cache.entries.delete(origin + s.url); },
  async openCache(s) { await caches.open(s.name).then((c) => c.put("/", new Response(s.name, { headers: { "Content-Type": "text/html" } }))); },
  async install(s) {
    const w = workers[s.worker] = { handlers: start(s.script), name: s.worker };
    registration.installing = w;
    messages.length = 0;
    requests = [];
    let error = "";
    await extend(w.handlers.install, {}).catch((err) => { error = String(err.message || err); });
    registration.installing = null;
    if (!error) registration.waiting = w;
    return { error, messages: messages.slice(), caches: [...stores.keys()], requests };
  },
  async activate(s) {
    registration.active = workers[s.worker];
    if (registration.waiting === registration.active) registration.waiting = null;
    if (s.installing) registration.installing = {};
    deleted.length = 0;
    await extend(registration.active.handlers.activate, {});
    registration.installing = null;
    return { caches: [...stores.keys()], deleted: deleted.slice() };
  },
  async dropStores() { stores.clear(); },
  async fetch(s) {
    const request = { url: origin + s.url, method: s.method || "GET", mode: s.navigate ? "navigate" : "no-cors",
      headers: new Headers({ accept: s.navigate ? "text/html" : "*/*" }), clone() { return this; } };
    requests = [];
    let answer;
    await extend(workers[s.worker].handlers.fetch, { request, respondWith(p) { answer = { p }; } });
    if (!answer) return { untouched: true };
    const resp = await answer.p;
    await new Promise((r) => setTimeout(r, 5)); // stores made after the answer
    if (resp === undefined) return { undefinedAnswer: true };
    const out = { status: resp.status, type: resp.headers.get("content-type") || "", error: resp.type === "error",
      encoding: resp.headers.get("content-encoding") || "", length: resp.headers.get("content-length") || "",
      policy: resp.headers.get("content-security-policy") || "", body: String(await bytesOf(resp)), requests };
    return out;
  },
  async stored(s) {
    const out = {};
    for (const [name, cache] of stores) {
      for (const [href, e] of cache.entries) out[name + " " + href.slice(origin.length)] = e.body.toString("base64");
    }
    return { stored: out };
  },
};
(async () => {
  const results = [];
  for (const s of steps) results.push((await run[s.do](s)) || {});
  console.log(JSON.stringify(results));
})().catch((err) => { console.error(err); process.exit(1); });
`

// answer is one answer of the stub server.
type answer struct {
	Status   int               `json:"status,omitempty"`
	Type     string            `json:"type,omitempty"`
	Body     []byte            `json:"body"`
	Headers  map[string]string `json:"headers,omitempty"`
	Redirect string            `json:"redirect,omitempty"`
}

type stepResult struct {
	Error     string            `json:"-"`
	Raw       json.RawMessage   `json:"error"`
	Messages  []json.RawMessage `json:"messages"`
	Caches    []string          `json:"caches"`
	Deleted   []string          `json:"deleted"`
	Requests  []string          `json:"requests"`
	Untouched bool              `json:"untouched"`
	Undefined bool              `json:"undefinedAnswer"`
	Status    int               `json:"status"`
	Type      string            `json:"type"`
	Encoding  string            `json:"encoding"`
	Length    string            `json:"length"`
	Policy    string            `json:"policy"`
	Body      string            `json:"body"`
	Stored    map[string]string `json:"stored"`
}

// networkError reports whether the page got the error of a failed request.
func (r stepResult) networkError() bool { return string(r.Raw) == "true" }

// lifecycle collects steps and runs them in one browser.
type lifecycle struct {
	t     *testing.T
	steps []map[string]any
}

func (l *lifecycle) do(name string, kv ...any) int {
	step := map[string]any{"do": name}
	for i := 0; i+1 < len(kv); i += 2 {
		step[kv[i].(string)] = kv[i+1]
	}
	l.steps = append(l.steps, step)
	return len(l.steps) - 1
}

func (l *lifecycle) serve(files map[string]answer) { l.do("server", "files", files) }

func (l *lifecycle) install(worker string, cfg ServerConfig) int {
	return l.do("install", "worker", worker, "script", string(ServiceWorkerJS(cfg)))
}

func (l *lifecycle) start(worker string, cfg ServerConfig) int {
	i := l.install(worker, cfg)
	l.do("activate", "worker", worker)
	return i
}

func (l *lifecycle) open(worker, url string) int {
	return l.do("fetch", "worker", worker, "url", url, "navigate", true)
}

func (l *lifecycle) load(worker, url string) int {
	return l.do("fetch", "worker", worker, "url", url)
}

func (l *lifecycle) run() []stepResult {
	l.t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		l.t.Skip("node not installed; the worker script needs a JavaScript engine")
	}
	in, err := json.Marshal(map[string]any{"steps": l.steps})
	if err != nil {
		l.t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", lifecycleHarness)
	cmd.Stdin = bytes.NewReader(in)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		l.t.Fatalf("run the workers: %v\n%s", err, stderr.String())
	}
	var results []stepResult
	if err := json.Unmarshal(out, &results); err != nil {
		l.t.Fatalf("decode %q: %v", out, err)
	}
	for i := range results {
		_ = json.Unmarshal(results[i].Raw, &results[i].Error) // a boolean for a fetch
	}
	return results
}

func page(body string) answer { return answer{Type: "text/html; charset=utf-8", Body: []byte(body)} }

func program(body string) answer { return answer{Type: "application/wasm", Body: []byte(body)} }

func gzipped(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func wantBody(t *testing.T, what string, got stepResult, status int, body string) {
	t.Helper()
	if got.Untouched || got.Undefined || got.Status != status || got.Body != body {
		t.Errorf("%s: got %+v, want status %d and body %q", what, got, status, body)
	}
}

func wantOffline(t *testing.T, what string, got stepResult) {
	t.Helper()
	if got.Undefined || got.Status != 503 || !strings.HasPrefix(got.Type, "text/html") || !strings.Contains(got.Body, "offline") {
		t.Errorf("%s: got %+v, want the offline page with status 503", what, got)
	}
}

func shellConfig(build string) ServerConfig {
	return ServerConfig{
		Shell:     "/index.html",
		Network:   []string{"/api/", "/console/"},
		Files:     []File{{URL: "/app.wasm"}, {URL: "/manual.pdf"}},
		CacheName: "myapp-",
		BuildHash: build,
	}
}

func shellServer(build string) map[string]answer {
	return map[string]answer{
		"/index.html": {Type: "text/html", Body: []byte("shell " + build), Headers: map[string]string{"Content-Security-Policy": "script-src 'nonce-1'", "Vary": "*"}},
		"/app.wasm":   program("program " + build),
		"/manual.pdf": {Type: "application/pdf", Body: []byte("manual " + build)},
		"/deep/link":  page("server page " + build),
		"/api/export": page("export " + build),
	}
}

func TestWorkerWithShellKeepsOneVersionInNode(t *testing.T) {
	t.Parallel()
	l := &lifecycle{t: t}
	l.serve(shellServer("v1"))
	l.do("openCache", "name", "fw-precache-other")
	l.do("openCache", "name", "myapp-images")
	l.start("v1", shellConfig("v1"))
	l.serve(shellServer("v2"))
	deep := l.open("v1", "/deep/link?a=1")
	policy := deep
	wasm := l.load("v1", "/app.wasm")
	pdf := l.open("v1", "/manual.pdf")
	api := l.open("v1", "/api/export")
	apiFile := l.load("v1", "/api/data.json")
	stream := l.open("v1", "/_fw/rpc/download")
	post := l.do("fetch", "worker", "v1", "url", "/deep/link", "navigate", true, "method", "POST")
	waiting := l.install("v2", shellConfig("v2"))
	still := l.open("v1", "/")
	stillWasm := l.load("v1", "/app.wasm")
	activated := l.do("activate", "worker", "v2")
	l.do("offline", "on", true)
	next := l.open("v2", "/never/visited")
	nextWasm := l.load("v2", "/app.wasm")
	l.do("dropStores")
	lost := l.open("v2", "/")
	got := l.run()

	wantBody(t, "deep link after the deploy", got[deep], 200, "shell v1")
	if got[policy].Policy != "script-src 'nonce-1'" {
		t.Errorf("Content-Security-Policy of the shell: got %q", got[policy].Policy)
	}
	wantBody(t, "program after the deploy", got[wasm], 200, "program v1")
	wantBody(t, "navigation to a listed file", got[pdf], 200, "manual v1")
	if !got[api].Untouched || !got[apiFile].Untouched {
		t.Errorf("Network prefix: got %+v and %+v, want both untouched", got[api], got[apiFile])
	}
	if got[stream].Body == "shell v1" {
		t.Error("an address under /_fw/ got the shell")
	}
	if !got[post].Untouched {
		t.Errorf("POST: got %+v, want untouched", got[post])
	}
	if got[waiting].Error != "" || len(got[waiting].Caches) != 4 {
		t.Errorf("install of v2: got error %q and caches %q", got[waiting].Error, got[waiting].Caches)
	}
	wantBody(t, "old worker while v2 waits", got[still], 200, "shell v1")
	wantBody(t, "old program while v2 waits", got[stillWasm], 200, "program v1")
	if d := got[activated].Deleted; len(d) != 1 || !strings.HasPrefix(d[0], "myapp-fw-precache-v1-") {
		t.Errorf("activation deleted %q, want only the v1 cache of this app", d)
	}
	wantBody(t, "unvisited address offline", got[next], 200, "shell v2")
	wantBody(t, "program offline", got[nextWasm], 200, "program v2")
	wantOffline(t, "store lost and offline", got[lost])
}

func TestWorkerSameBuildHashInNode(t *testing.T) {
	t.Parallel()
	// A changed worker under an unchanged BuildHash must not write into the
	// cache that the running worker answers from.
	l := &lifecycle{t: t}
	l.serve(shellServer("v1"))
	l.start("old", shellConfig("dev"))
	l.serve(shellServer("v2"))
	cfg := shellConfig("dev")
	cfg.Files = cfg.Files[:1]
	l.install("new", cfg)
	old := l.open("old", "/")
	got := l.run()
	wantBody(t, "running worker", got[old], 200, "shell v1")
}

func TestWorkerWithoutShellInNode(t *testing.T) {
	t.Parallel()
	server := func(build string) map[string]answer {
		hashed := map[string]string{"Cache-Control": "public, max-age=31536000, immutable"}
		return map[string]answer{
			"/":                                page("home " + build),
			"/me":                              page("orders of Ada"),
			"/_fw/assets/app.wasm":             program("program " + build),
			"/_fw/assets/app.0123456789ab.css": {Type: "text/css", Body: []byte("css")},
			"/_fw/assets/app.dev.css":          {Type: "text/css", Body: []byte("dev css"), Headers: hashed},
			"/data.gz":                         {Type: "application/gzip", Body: gzipped(t, "data "+build)},
			"/logo.png":                        {Type: "image/png", Body: []byte("logo " + build)},
		}
	}
	cfg := ServerConfig{
		BuildHash:    "v1",
		PrecacheURLs: []string{"/", "/_fw/assets/app.wasm", "", "/"},
		Files:        []File{{URL: "/data.bin", From: "/data.gz"}},
	}
	l := &lifecycle{t: t}
	l.do("openCache", "name", "aaa-of-another-app")
	l.serve(server("v1"))
	installed := l.start("v1", cfg)
	l.serve(server("v2"))
	home := l.open("v1", "/")
	personal := l.open("v1", "/me")
	wasm := l.load("v1", "/_fw/assets/app.wasm")
	l.load("v1", "/_fw/assets/app.0123456789ab.css")
	l.load("v1", "/_fw/assets/app.dev.css")
	hit := l.load("v1", "/_fw/assets/app.0123456789ab.css")
	logo := l.load("v1", "/logo.png")
	fromOnly := l.load("v1", "/data.bin")
	stored := l.do("stored")
	l.do("offline", "on", true)
	homeOff := l.open("v1", "/")
	personalOff := l.open("v1", "/me")
	cssOff := l.load("v1", "/_fw/assets/app.dev.css")
	missing := l.load("v1", "/_fw/assets/app.ffffffffffff.css")
	got := l.run()

	if got[installed].Error != "" {
		t.Fatalf("install: %s", got[installed].Error)
	}
	wantBody(t, "page after the deploy", got[home], 200, "home v2")
	wantBody(t, "program after the deploy", got[wasm], 200, "program v2")
	wantBody(t, "personal page", got[personal], 200, "orders of Ada")
	wantBody(t, "hashed file", got[hit], 200, "css")
	if len(got[hit].Requests) != 0 {
		t.Errorf("hashed file was asked again: %q", got[hit].Requests)
	}
	if !got[logo].Untouched {
		t.Errorf("file that is not stored: got %+v, want untouched", got[logo])
	}
	wantBody(t, "file that the server has only at From", got[fromOnly], 200, "data v1")
	var own []string
	for key, body := range got[stored].Stored {
		raw, _ := base64.StdEncoding.DecodeString(body)
		if strings.Contains(string(raw), "v2") || strings.Contains(string(raw), "Ada") {
			t.Errorf("the v1 store got %s = %q", key, raw)
		}
		if strings.HasPrefix(key, "fw-precache-") {
			own = append(own, key)
		}
	}
	if len(own) != 6 {
		t.Errorf("the store holds %q, want 3 installed files, 2 hashed ones and the mark", own)
	}
	wantBody(t, "precached page offline", got[homeOff], 200, "home v1")
	wantOffline(t, "visited page offline", got[personalOff])
	wantBody(t, "immutable file offline", got[cssOff], 200, "dev css")
	if got[missing].Undefined || !got[missing].networkError() {
		t.Errorf("missing file offline: got %+v, want a network error", got[missing])
	}
}

func TestWorkerInstallsAllOrNoneInNode(t *testing.T) {
	t.Parallel()
	wasm := []byte("\x00asm program")
	packed := gzipped(t, string(wasm))
	login := page("<form>log in</form>")
	private := page("orders of Ada")
	private.Headers = map[string]string{"Cache-Control": "private, no-cache"}
	redirected := program("program")
	redirected.Redirect = "/login"
	encoded := program(string(wasm))
	encoded.Headers = map[string]string{"Content-Encoding": "gzip"}
	tests := []struct {
		name  string
		cfg   ServerConfig
		serve map[string]answer
		quota int
		want  string // part of the reason, or "" when the installation succeeds
	}{
		{"digest fits", ServerConfig{Files: []File{{URL: "/app.wasm", SHA256: strings.ToUpper(digest(wasm))}}}, map[string]answer{"/app.wasm": program(string(wasm))}, 0, ""},
		{"digest of the compressed file fits", ServerConfig{Files: []File{{URL: "/app.wasm", From: "/a.gz", SHA256: digest(packed)}}}, map[string]answer{"/a.gz": {Type: "application/gzip", Body: packed}}, 0, ""},
		{"wrong digest", ServerConfig{Files: []File{{URL: "/app.wasm", SHA256: digest([]byte("other"))}}}, map[string]answer{"/app.wasm": program(string(wasm))}, 0, "SHA-256 is " + digest(wasm)},
		{"malformed digest", ServerConfig{Files: []File{{URL: "/app.wasm", SHA256: "…"}}}, map[string]answer{"/app.wasm": program(string(wasm))}, 0, "want …"},
		{"login page as the program", ServerConfig{Files: []File{{URL: "/app.wasm"}}}, map[string]answer{"/app.wasm": login}, 0, "HTML page"},
		{"login page as the compressed program", ServerConfig{Files: []File{{URL: "/app.wasm", From: "/a.gz"}}}, map[string]answer{"/a.gz": login}, 0, "HTML page"},
		{"login page as a file of unknown type", ServerConfig{Files: []File{{URL: "/level.map7"}}}, map[string]answer{"/level.map7": login}, 0, "HTML page"},
		{"login page as a precached script", ServerConfig{PrecacheURLs: []string{"/app.js"}}, map[string]answer{"/app.js": login}, 0, "HTML page"},
		{"JSON error as the program", ServerConfig{Files: []File{{URL: "/app.wasm"}}}, map[string]answer{"/app.wasm": {Type: "application/json", Body: []byte("{}")}}, 0, "application/json in place of application/wasm"},
		{"redirect", ServerConfig{Files: []File{{URL: "/app.wasm"}}}, map[string]answer{"/app.wasm": redirected}, 0, "redirected to https://app.test/login"},
		{"shell that is no page", ServerConfig{Shell: "/start"}, map[string]answer{"/start": {Type: "application/json", Body: []byte("{}")}}, 0, "in place of an HTML page"},
		{"personal shell", ServerConfig{Shell: "/"}, map[string]answer{"/": private}, 0, "may be personal"},
		{"page with a digest is not personal", ServerConfig{Shell: "/", Files: []File{{URL: "/", SHA256: digest(private.Body)}}}, map[string]answer{"/": private}, 0, ""},
		{"page with another extension", ServerConfig{PrecacheURLs: []string{"/about.php"}}, map[string]answer{"/about.php": page("about")}, 0, ""},
		{"missing file", ServerConfig{PrecacheURLs: []string{"/a.css"}}, nil, 0, "answered 404"},
		{"server unpacked the program", ServerConfig{Files: []File{{URL: "/app.wasm", From: "/a.gz"}}}, map[string]answer{"/a.gz": encoded}, 0, "without Content-Encoding"},
		{"brotli", ServerConfig{Files: []File{{URL: "/app.wasm", From: "/a.wasm.br"}}}, nil, 0, "cannot unpack"},
		{"no address", ServerConfig{Files: []File{{From: "/a.wasm"}}}, nil, 0, "has no URL"},
		{"full disk", ServerConfig{Files: []File{{URL: "/app.wasm"}}}, map[string]answer{"/app.wasm": program(string(wasm))}, 4, "QuotaExceededError: Quota exceeded."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.cfg.PrecacheURLs = append([]string{"/ok"}, tc.cfg.PrecacheURLs...)
			serve := map[string]answer{"/ok": page("ok")}
			for k, v := range tc.serve {
				serve[k] = v
			}
			l := &lifecycle{t: t}
			l.serve(serve)
			if tc.quota > 0 {
				l.do("quota", "bytes", tc.quota)
			}
			i := l.install("v1", tc.cfg)
			got := l.run()[i]
			if tc.want == "" {
				if got.Error != "" || len(got.Caches) != 1 || len(got.Messages) != 0 {
					t.Fatalf("install: got error %q, caches %q, messages %s", got.Error, got.Caches, got.Messages)
				}
				return
			}
			if !strings.Contains(got.Error, tc.want) {
				t.Errorf("install error: got %q, want %q in it", got.Error, tc.want)
			}
			if len(got.Caches) != 0 {
				t.Errorf("a failed installation left %q", got.Caches)
			}
			if len(got.Messages) != 2 {
				t.Fatalf("messages: got %s, want one for each of the two pages", got.Messages)
			}
			var msg struct{ Type, Reason string }
			if err := json.Unmarshal(got.Messages[0], &msg); err != nil {
				t.Fatal(err)
			}
			if msg.Type != "fw-sw-failed" || !strings.Contains(msg.Reason, tc.want) {
				t.Errorf("message: got %+v, want the reason %q", msg, tc.want)
			}
		})
	}
}

func TestWorkerCompressedFileInNode(t *testing.T) {
	t.Parallel()
	packed := gzipped(t, "\x00asm big program")
	l := &lifecycle{t: t}
	l.serve(map[string]answer{
		"/dl/app.wasm.gz": {Type: "application/gzip", Body: packed, Headers: map[string]string{"Content-Length": "99", "Content-Disposition": "attachment"}},
		"/octet.wasm":     {Type: "application/octet-stream", Body: []byte("octet")},
		"/index.html.gz":  {Type: "application/x-gzip", Body: gzipped(t, "shell")},
	})
	installed := l.start("v1", ServerConfig{
		Shell: "/",
		Files: []File{{URL: "/app.wasm", From: "/dl/app.wasm.gz", SHA256: digest(packed)}, {URL: "/", From: "/index.html.gz"}, {URL: "/octet.wasm"}},
	})
	l.do("offline", "on", true)
	stored := l.do("stored")
	wasm := l.load("v1", "/app.wasm")
	shell := l.open("v1", "/any")
	octet := l.load("v1", "/octet.wasm")
	got := l.run()
	if got[installed].Error != "" {
		t.Fatalf("install: %s", got[installed].Error)
	}
	found := false
	for key, body := range got[stored].Stored {
		if strings.HasSuffix(key, " /app.wasm") {
			found = true
			if body != base64.StdEncoding.EncodeToString(packed) {
				t.Error("the program is not stored compressed")
			}
		}
	}
	if !found {
		t.Errorf("the program is not stored: %v", got[stored].Stored)
	}
	wantBody(t, "program", got[wasm], 200, "\x00asm big program")
	if g := got[wasm]; g.Type != "application/wasm" || g.Encoding != "" || g.Length != "" {
		t.Errorf("headers: got type %q, encoding %q, length %q; want application/wasm and none", g.Type, g.Encoding, g.Length)
	}
	wantBody(t, "program without a type", got[octet], 200, "octet")
	if got[octet].Type != "application/wasm" {
		t.Errorf("type of a program sent as bytes: got %q", got[octet].Type)
	}
	wantBody(t, "compressed shell", got[shell], 200, "shell")
	if !strings.HasPrefix(got[shell].Type, "text/html") {
		t.Errorf("type of the shell: got %q", got[shell].Type)
	}
}

func TestWorkerActivationKeepsTheStoreOfANewerOneInNode(t *testing.T) {
	t.Parallel()
	l := &lifecycle{t: t}
	l.serve(shellServer("v1"))
	l.start("v1", shellConfig("v1"))
	l.install("v2", shellConfig("v2"))
	l.install("v3", shellConfig("v3"))
	early := l.do("activate", "worker", "v2")
	last := l.do("activate", "worker", "v3")
	got := l.run()
	if len(got[early].Deleted) != 0 {
		t.Errorf("v2 deleted %q while v3 waited", got[early].Deleted)
	}
	if c := got[last].Caches; len(c) != 1 || !strings.HasPrefix(c[0], "myapp-fw-precache-v3-") {
		t.Errorf("caches after v3: got %q, want its own only", c)
	}
}

func TestWorkerReusesOnlyACompleteStoreInNode(t *testing.T) {
	t.Parallel()
	l := &lifecycle{t: t}
	l.serve(shellServer("v1"))
	l.start("v1", shellConfig("v1"))
	l.serve(nil)
	again := l.install("again", shellConfig("v1"))
	running := l.open("v1", "/")
	l.do("forget", "url", "/_fw/store-complete")
	l.serve(shellServer("late"))
	stopped := l.install("stopped", shellConfig("v1"))
	l.do("dropWhile", "url", "/manual.pdf")
	dropped := l.install("dropped", shellConfig("v2"))
	got := l.run()
	if got[again].Error != "" || len(got[again].Requests) != 0 {
		t.Errorf("same worker again: got error %q and requests %q, want the store as it is", got[again].Error, got[again].Requests)
	}
	wantBody(t, "page meanwhile", got[running], 200, "shell v1")
	if got[stopped].Error != "" || len(got[stopped].Requests) != 3 {
		t.Errorf("store without the mark: got error %q and requests %q, want every file again", got[stopped].Error, got[stopped].Requests)
	}
	if !strings.Contains(got[dropped].Error, "store was deleted") {
		t.Errorf("store deleted during the installation: got error %q", got[dropped].Error)
	}
}

func TestServiceWorkerJSEscapesConfig(t *testing.T) {
	const evil = "\"};self.pwned=1;//</script>\u2028`${1}\\"
	cfg := ServerConfig{
		Shell: "/" + evil, Network: []string{evil}, CacheName: evil, BuildHash: evil, PrecacheURLs: []string{"/a" + evil},
		Files: []File{{URL: "/b" + evil, From: "/c" + evil, SHA256: evil}},
	}
	src := string(ServiceWorkerJS(cfg))
	line, _, _ := strings.Cut(src[strings.Index(src, "const FW_SW_CONFIG = ")+len("const FW_SW_CONFIG = "):], ";\n\n")
	var got workerConfig
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("the configuration is not one JSON value: %v", err)
	}
	if got.Shell != cfg.Shell || got.Network[0] != evil || got.Files[0].From != "/c"+evil || !strings.HasPrefix(got.CacheName, evil+"fw-precache-"+evil) {
		t.Errorf("configuration did not survive: %+v", got)
	}
	if strings.Contains(src, "</script") || strings.Contains(src, "\u2028") {
		t.Error("the script holds an unescaped </script> or line separator")
	}
}

func TestServerConfigManifestOmitsWorkerFields(t *testing.T) {
	got := string(ManifestJSON(shellConfig("v1")))
	for _, field := range []string{"shell", "network", "files", "cache_name", "myapp"} {
		if strings.Contains(got, field) {
			t.Errorf("manifest holds %q: %s", field, got)
		}
	}
}
