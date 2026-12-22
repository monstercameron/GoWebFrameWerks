package devserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

const stylesHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>styles fixture</title><style data-fw-css nonce="stylesfixture"></style></head>
<body><div id="app"></div><script src="/_fw/dev/client.js"></script><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`

// startStylesApp serves testdata/styles_app, the page the cascade tests inspect.
func startStylesApp(t *testing.T) (*startedServer, map[string]string) {
	t.Helper()
	return startFwdevFixture(t, "styles_app")
}

// startFwdevFixture builds testdata/<name> with -tags fwdev in a project of its
// own, serves it behind a dev server and returns the server and the source lines
// by their marks.
func startFwdevFixture(t *testing.T, name string) (*startedServer, map[string]string) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found: cannot build the Wasm fixture")
	}
	_, wasmExec := buildGoFixture(t)
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join("testdata", name, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]string{}
	for i, line := range strings.Split(string(src), "\n") {
		if _, mark, ok := strings.Cut(line, "// mark:"); ok {
			lines[strings.TrimSpace(mark)] = "main.go:" + strconv.Itoa(i+1)
		}
	}
	dir := t.TempDir()
	mod := "module stylesapp\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\n" +
		"replace github.com/monstercameron/GoWebFrameWerks => " + strconv.Quote(filepath.ToSlash(repo)) + "\n"
	for name, data := range map[string][]byte{"go.mod": []byte(mod), "main.go": src} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(goBin, "build", "-tags", "fwdev", "-o", filepath.Join(dir, "main.wasm"), ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the fixture app: %v\n%s", err, out)
	}
	wasm, err := os.ReadFile(filepath.Join(dir, "main.wasm"))
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	static := func(path, contentType string, body []byte) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(body)
		})
	}
	// The framework takes its style nonce from the page, as app.Handler gives it one.
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'nonce-stylesfixture'; object-src 'none'; base-uri 'self'")
		_, _ = io.WriteString(w, stylesHTML)
	})
	static("/wasm_exec.js", "text/javascript", wasmExec)
	static("/boot.js", "text/javascript", []byte(`const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`))
	static("/main.wasm", "application/wasm", wasm)
	app := httptest.NewServer(mux)
	t.Cleanup(app.Close)

	ss := startFixtureDevServer(t, app.URL)
	ss.srv.hub.projectDir = dir
	return ss, lines
}

// stylesCall runs a tool and decodes its data into T.
func stylesCall[T any](t *testing.T, ss *startedServer, name string, args map[string]any) T {
	t.Helper()
	raw, err := json.Marshal(dataOf(t, ss.tool(t, name, args)))
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, raw)
	}
	return out
}

func propertyOf(t *testing.T, r mcpserver.StylesReport, name string) mcpserver.StyleProperty {
	t.Helper()
	for _, p := range r.Properties {
		if p.Property == name {
			return p
		}
	}
	t.Fatalf("no property %q in %+v", name, r.Properties)
	return mcpserver.StyleProperty{}
}

func TestStylesInManagedBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss, lines := startStylesApp(t)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "styles-test", "reason": "test", "ttlSec": 300}))
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": lease["leaseId"], "colorScheme": "dark"}))
	sid, _ := open["sessionId"].(string)
	t.Cleanup(func() {
		ss.tool(t, "fw_browser_close", map[string]any{"leaseId": lease["leaseId"], "sessionId": sid})
	})
	dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "#save", "timeoutMs": 60000}))

	styles := func(t *testing.T, args map[string]any) mcpserver.StylesReport {
		t.Helper()
		args["sessionId"] = sid
		return stylesCall[mcpserver.StylesReport](t, ss, "fw_styles", args)
	}

	t.Run("a dark mode token ends at its Go line", func(t *testing.T) {
		r := styles(t, map[string]any{"selector": "#save", "properties": []string{"background-color"}})
		p := propertyOf(t, r, "background-color")
		if r.ColorScheme != "dark" || p.Computed != "rgb(128, 128, 128)" {
			t.Errorf("got scheme %q and computed %q, want dark and grey", r.ColorScheme, p.Computed)
		}
		if p.Source != lines["button"] || p.Name != "button" || p.Layer != "fw-base" {
			t.Errorf("got rule source %q name %q layer %q, want %q button fw-base", p.Source, p.Name, p.Layer, lines["button"])
		}
		if len(p.Vars) != 1 {
			t.Fatalf("got vars %+v, want the token", p.Vars)
		}
		v := p.Vars[0]
		if v.Name != "--app-button-bg" || v.Value != "#808080" || v.Source != lines["dark"] || v.Layer != "fw-tokens" || !strings.Contains(v.Media, "dark") {
			t.Errorf("got token %+v, want #808080 from %s in fw-tokens under the dark media query", v, lines["dark"])
		}
		// The light declaration is listed as overridden by the dark one.
		i := slices.IndexFunc(r.Rules, func(rule mcpserver.StyleRule) bool { return rule.Source == lines["token"] })
		if i < 0 || len(r.Rules[i].Declarations) != 1 {
			t.Fatalf("got rules %+v, want the light token rule at %s", r.Rules, lines["token"])
		}
		if d := r.Rules[i].Declarations[0]; d.Status != "overridden" || d.OverriddenBy != v.Rule {
			t.Errorf("got light token %+v, want overridden by rule %d", d, v.Rule)
		}
	})

	t.Run("a later layer wins and says what it overrode", func(t *testing.T) {
		r := styles(t, map[string]any{"selector": "#save", "properties": []string{"color"}})
		p := propertyOf(t, r, "color")
		if p.Computed != "rgb(200, 0, 0)" || !strings.HasPrefix(p.Layer, "fw-when") || p.Source != lines["when"] {
			t.Errorf("got computed %q layer %q source %q, want rgb(200, 0, 0) from fw-when at %s", p.Computed, p.Layer, p.Source, lines["when"])
		}
		if len(p.Overrode) != 1 {
			t.Fatalf("got overrode %v, want the base rule", p.Overrode)
		}
		for _, rule := range r.Rules {
			if rule.ID != p.Overrode[0] {
				continue
			}
			if rule.Layer != "fw-base" || rule.Source != lines["button"] || len(rule.Classes) != 1 {
				t.Errorf("got overridden rule %+v, want the fw-base class rule at %s", rule, lines["button"])
			}
			if len(rule.Declarations) != 1 || rule.Declarations[0].Status != "overridden" || rule.Declarations[0].OverriddenBy != p.Rule {
				t.Errorf("got declarations %+v, want color overridden by rule %d", rule.Declarations, p.Rule)
			}
		}
	})

	t.Run("forcing focus-visible changes the result", func(t *testing.T) {
		args := func() map[string]any {
			return map[string]any{"selector": "#save", "properties": []string{"outline-style", "outline-color"}}
		}
		if p := propertyOf(t, styles(t, args()), "outline-style"); p.Computed != "none" {
			t.Errorf("got outline-style %q before forcing, want none", p.Computed)
		}
		forced := args()
		forced["pseudo"] = []string{":focus-visible"}
		r := styles(t, forced)
		p := propertyOf(t, r, "outline-style")
		if p.Computed != "solid" || p.Unforced != "none" || p.Layer != "fw-base-state" || p.Source != lines["button"] {
			t.Errorf("got %+v, want solid (was none) from fw-base-state at %s", p, lines["button"])
		}
		if got := propertyOf(t, r, "outline-color").Computed; got != "rgb(0, 128, 0)" {
			t.Errorf("got outline-color %q, want rgb(0, 128, 0)", got)
		}
		if p := propertyOf(t, styles(t, args()), "outline-style"); p.Computed != "none" {
			t.Errorf("got outline-style %q after the call, want the forced state gone", p.Computed)
		}
	})

	t.Run("refs, owner IDs and default properties", func(t *testing.T) {
		snap := stylesCall[mcpserver.DOMSnapshot](t, ss, "fw_snapshot", map[string]any{"sessionId": sid})
		var ref string
		for _, n := range snapshotNodes(snap.Nodes) {
			if n.Role == "button" {
				ref = n.Ref
			}
		}
		r := styles(t, map[string]any{"ref": ref})
		if !strings.HasPrefix(r.Element, "button#save") || propertyOf(t, r, "background").Computed == "" {
			t.Errorf("got element %q and properties %+v, want the button with its declared background", r.Element, r.Properties)
		}
		mb, _ := ss.srv.Browsers().BySession(sid)
		ev, err := mb.CDP().Evaluate(context.Background(), `Number(document.querySelector("[data-fw-owner]").getAttribute("data-fw-owner"))`, false)
		if err != nil {
			t.Fatal(err)
		}
		var owner int
		if err := json.Unmarshal(ev.Value, &owner); err != nil {
			t.Fatal(err)
		}
		if r := styles(t, map[string]any{"ownerId": owner}); r.Element == "" {
			t.Errorf("fw_styles by ownerId %d returned no element", owner)
		}
		if env := ss.tool(t, "fw_styles", map[string]any{"sessionId": sid, "selector": "#nothing"}); env["ok"] != false {
			t.Errorf("got %v for a missing element, want a failure", env)
		}
	})

	t.Run("coverage lists exactly the unused style", func(t *testing.T) {
		unused := func(r mcpserver.CSSCoverageReport) []string {
			var out []string
			for _, u := range r.Unused {
				out = append(out, u.Name+" "+u.Source)
			}
			slices.Sort(out)
			return out
		}
		here := stylesCall[mcpserver.CSSCoverageReport](t, ss, "fw_css_coverage", map[string]any{"sessionId": sid})
		want := []string{"aboutText " + lines["about"], "deadStyle " + lines["dead"]}
		if got := unused(here); !slices.Equal(got, want) {
			t.Errorf("current page: got unused %v, want %v\n%+v", got, want, here)
		}
		// In dark mode both token rules apply, so neither is waiting.
		if len(here.NeverApplied) != 0 {
			t.Errorf("got neverApplied %+v, want none", here.NeverApplied)
		}
		all := stylesCall[mcpserver.CSSCoverageReport](t, ss, "fw_css_coverage",
			map[string]any{"sessionId": sid, "leaseId": lease["leaseId"], "routes": []string{"/about"}})
		if got, want := unused(all), []string{"deadStyle " + lines["dead"]}; !slices.Equal(got, want) {
			t.Errorf("with /about: got unused %v, want %v\n%+v", got, want, all)
		}
		if !slices.Equal(all.Routes, []string{"/about"}) || all.Used < 1 || all.Total <= all.Used {
			t.Errorf("got routes %v used %d total %d, want /about and some unused", all.Routes, all.Used, all.Total)
		}
		dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "#save"}))
	})
}

func TestStylesNeedManagedBrowser(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:3000", 3000, 1)
	hub.RegisterSession(mcpserver.SessionInfo{ID: "tab-1"})
	ctx := context.Background()
	_, err := hub.Styles(ctx, "tab-1", mcpserver.StylesRequest{Selector: "body"})
	if codeOf(err) != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("Styles on a manual tab: got %v, want FW-BROWSER-NOT-MANAGED", err)
	}
	_, err = hub.CSSCoverage(ctx, "tab-1", mcpserver.CSSCoverageRequest{})
	if codeOf(err) != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("CSSCoverage on a manual tab: got %v, want FW-BROWSER-NOT-MANAGED", err)
	}
}
