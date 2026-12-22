package builder

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

const prerenderFixtureClient = `//go:build js && wasm

package main

import (
	"os"

	"prerenderfixture/ui"
)

func main() {
	if err := ui.NewApp().Mount("#app"); err != nil {
		os.Exit(1)
	}
}
`

const prerenderFixtureServer = `package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"

	"prerenderfixture/ui"
)

func main() {
	opts := []app.HandlerOption{app.WithAssets(os.DirFS("dist"))}
	if dir := os.Getenv("FIXTURE_EXPORT"); dir != "" {
		opts = append(opts, app.WithPrerendered(os.DirFS(dir)))
	}
	log.Fatal(app.ListenAndServe(os.Getenv("ADDR"), ui.NewApp().Handler(opts...)))
}
`

// The fixture is example 05 plus one page with a pre-paint script, which is an
// executable inline script the export has to allow by hash.
const prerenderFixtureUI = `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	routingsample "github.com/monstercameron/GoWebFrameWerks/examples/05-router-layouts-guards"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func NewApp() *app.App {
	a := routingsample.NewApp()
	a.Mux().Handle("/prepaint", func(context.Context, *router.Context) h.Node {
		return h.Div(
			head.PrePaint("data-fixture-theme", head.WithPrePaintValues("night"), head.WithPrePaintFallback("night")),
			h.H1(h.T("Pre-paint")),
		)
	})
	return a
}
`

func writePrerenderFixture(t *testing.T) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod": "module prerenderfixture\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.0.0\n\n" +
			"replace github.com/monstercameron/GoWebFrameWerks => " + repo + "\n",
		"ui/app.go":          prerenderFixtureUI,
		"cmd/client/main.go": prerenderFixtureClient,
		"cmd/server/main.go": prerenderFixtureServer,
		"public/robots.txt":  "User-agent: *\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// serveExport replays an export the way a static host does: the manifest's
// status and headers, and 404.html for everything else.
func serveExport(t *testing.T, dir string) *httptest.Server {
	t.Helper()
	var m prerenderManifest
	raw, err := os.ReadFile(filepath.Join(dir, prerenderManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if _, isFile := m.Files[name]; isFile && !strings.HasSuffix(name, ".html") {
			http.ServeFile(w, r, filepath.Join(dir, filepath.FromSlash(name)))
			return
		}
		entry, ok := m.Pages[r.URL.Path]
		if !ok {
			entry = m.Pages["404.html"]
		}
		for k, v := range entry.Headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(entry.Status)
		if entry.File != "" {
			body, _ := os.ReadFile(filepath.Join(dir, entry.File))
			_, _ = w.Write(body)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type consoleWatch struct {
	page    *cdp.Session
	console *cdp.Subscription
	logs    *cdp.Subscription
}

func (c consoleWatch) problems() []string {
	var out []string
	for {
		select {
		case ev := <-c.console.C:
			var p struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(ev.Params, &p)
			if p.Type == "error" || p.Type == "warning" || p.Type == "assert" {
				out = append(out, string(ev.Params))
			}
		case ev := <-c.logs.C:
			var p struct {
				Entry struct {
					Level, Text, URL string
				} `json:"entry"`
			}
			_ = json.Unmarshal(ev.Params, &p)
			// The 404 document itself is logged as a failed resource.
			if (p.Entry.Level == "error" || p.Entry.Level == "warning") && !strings.Contains(p.Entry.Text, "status of 404") {
				out = append(out, p.Entry.Text+" "+p.Entry.URL)
			}
		default:
			return out
		}
	}
}

// TestSSRExportInChrome prerenders example 05, serves the export both through
// app.WithPrerendered and as a plain static host, and drives it in Chrome.
func TestSSRExportInChrome(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app and starts a browser")
	}
	exe := cdp.FindBrowser()
	if exe == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	project := writePrerenderFixture(t)
	cfg := config.Default()
	if _, err := BuildWasm(ctx, BuildOptions{ProjectDir: project, Config: cfg, OutDir: filepath.Join(project, "dist")}); err != nil {
		t.Fatalf("BuildWasm: %v", err)
	}
	export := func(out string) ExportResult {
		res, err := Export(ExportOptions{Target: "static", SSR: true, ProjectDir: project, OutDir: out,
			PublicDir: filepath.Join(project, "public"), Config: cfg})
		if err != nil {
			t.Fatalf("Export: %v", err)
		}
		return res
	}
	out, again := t.TempDir(), t.TempDir()
	res := export(out)
	export(again)
	warnings := strings.Join(res.Warnings, "\n")
	for _, want := range []string{"skipped /items/{id}: dynamic route", "404.html: the 404 page depends on the requested path"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("got warnings %q, want %q", warnings, want)
		}
	}
	first, second := readTree(t, out), readTree(t, again)
	if len(first) != len(second) {
		t.Errorf("got %d and %d files from two exports", len(first), len(second))
	}
	for name, body := range first {
		if second[name] != body {
			t.Errorf("%s differs between two exports", name)
		}
	}
	for _, name := range []string{"index.html", "index.html.br", "index.html.gz", "editor/index.html", "404.html", "robots.txt.br", "fw-prerender.json"} {
		if _, ok := first[name]; !ok {
			t.Errorf("export lacks %s", name)
		}
	}
	for name, body := range first {
		if strings.HasSuffix(name, ".html") && (strings.Contains(body, "fw-request-id") || strings.Contains(body, "fwnotfound")) {
			t.Errorf("%s holds per-request or probe data", name)
		}
	}

	bin := filepath.Join(t.TempDir(), "server")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", "-tags=production", "-o", bin, "./cmd/server")
	build.Dir = project
	if o, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, o)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	server := exec.CommandContext(ctx, bin)
	server.Dir = project
	server.Env = append(os.Environ(), "ADDR="+addr, "FIXTURE_EXPORT="+out)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	live := "http://" + addr
	retry := time.NewTicker(20 * time.Millisecond)
	defer retry.Stop()
	for {
		resp, err := http.Get(live + "/")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if string(body) != first["index.html"] {
				t.Errorf("WithPrerendered did not serve the exported index.html")
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("server did not start")
		case <-retry.C:
		}
	}

	for _, host := range []struct{ name, url string }{{"WithPrerendered", live}, {"static host", serveExport(t, out).URL}} {
		t.Run(host.name, func(t *testing.T) {
			browser, err := cdp.Launch(ctx, cdp.LaunchOptions{Executable: exe, ProfileRoot: t.TempDir()})
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			t.Cleanup(func() { _ = browser.Stop() })
			page, err := browser.AttachFirstPage(ctx)
			if err != nil {
				t.Fatal(err)
			}
			watch := consoleWatch{page: page, console: page.Subscribe("Runtime.consoleAPICalled", 256), logs: page.Subscribe("Log.entryAdded", 256)}
			for _, domain := range []string{"Page", "Runtime", "Log"} {
				if err := page.Enable(ctx, domain); err != nil {
					t.Fatal(err)
				}
			}
			if err := page.AddScriptOnNewDocument(ctx, `window.__violations=[];
document.addEventListener("securitypolicyviolation",e=>window.__violations.push(e.violatedDirective+" "+e.blockedURI+" "+e.sample));
document.addEventListener("DOMContentLoaded",()=>{window.__ssrHeading=document.querySelector("#app h1")});`); err != nil {
				t.Fatal(err)
			}
			eval := func(expr string) string {
				res, err := page.Evaluate(ctx, "String("+expr+")", false)
				if err != nil {
					return "error: " + err.Error()
				}
				var out string
				_ = json.Unmarshal(res.Value, &out)
				return out
			}
			wait := func(what, expr string) {
				t.Helper()
				deadline := time.After(90 * time.Second)
				tick := time.NewTicker(50 * time.Millisecond)
				defer tick.Stop()
				for !strings.Contains(eval(expr), "true") {
					select {
					case <-deadline:
						t.Fatalf("timed out waiting for %s; body %q; violations %s; console %v", what, eval("document.body.innerText"), eval("window.__violations"), watch.problems())
					case <-tick.C:
					}
				}
			}
			clean := func(when string) {
				t.Helper()
				if got := eval("window.__violations.join('; ')"); got != "" {
					t.Errorf("%s: CSP violations: %s", when, got)
				}
				if got := watch.problems(); len(got) != 0 {
					t.Errorf("%s: console problems: %v", when, got)
				}
			}
			open := func(path string) {
				t.Helper()
				if _, err := page.Navigate(ctx, host.url+path); err != nil {
					t.Fatal(err)
				}
				wait("the client on "+path, "location.pathname==="+fmt.Sprintf("%q", path)+" && window.__FW_WASM_READY__===true")
			}
			button := `[...document.querySelectorAll("button")].find(b=>b.textContent==="Toggle Dirty")`

			open("/")
			wait("hydration to keep the server DOM", `window.__ssrHeading && window.__ssrHeading.isConnected`)
			eval(`window.__sameDocument=1`)
			eval(`[...document.querySelectorAll("nav a")].find(a=>a.textContent==="Editor").click()`)
			wait("client navigation", `location.pathname==="/editor" && !!`+button+` && window.__sameDocument===1`)
			before := eval(`getComputedStyle(` + button + `).backgroundColor`)
			eval(button + `.click()`)
			wait("a style added at run time", `getComputedStyle(`+button+`).backgroundColor.includes("220, 38, 38")`)
			if strings.Contains(before, "220, 38, 38") {
				t.Errorf("button was already red: %s", before)
			}
			clean("index, navigation and runtime style")

			open("/editor")
			clean("direct load of /editor")

			open("/prepaint")
			wait("the hashed inline script", `document.documentElement.getAttribute("data-fixture-theme")==="night"`)
			clean("pre-paint script")

			open("/no/such/page")
			wait("the 404 page to show the real path", `document.body.innerText.includes("No route matched /no/such/page")`)
			clean("404")
		})
	}
}
