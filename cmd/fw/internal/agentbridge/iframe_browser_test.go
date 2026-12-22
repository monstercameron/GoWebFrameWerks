package agentbridge_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// iframeFixture is the fixture the IFrame proof serves from testdata/iframe.
var iframeFixture = filepath.Join("testdata", "iframe")

// freeLoopbackPort returns a 127.0.0.1 port nothing listens on, for the dev
// server. The fixture needs the port before the build, because the frame's
// origin is an Origins entry checked at build time.
func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// writeIFrameApp scaffolds an app with `fw new`, replaces its sources with the
// IFrame fixture and pins the dev server to port, so the frame it serves from
// its public directory is on the origin the page names.
func writeIFrameApp(port int) func(t *testing.T, fw, work string) string {
	return func(t *testing.T, fw, work string) string {
		t.Helper()
		repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		run(t, work, fw, "new", "app")
		appDir := filepath.Join(work, "app")
		for from, to := range map[string]string{
			"ui/app.go":          "ui/app.go",
			"ui/frame_wasm.go":   "ui/frame_wasm.go",
			"ui/frame_native.go": "ui/frame_native.go",
			"server/main.go":     "cmd/server/main.go",
			"public/frame.html":  "public/frame.html",
			"public/dot.svg":     "public/dot.svg",
		} {
			raw, err := os.ReadFile(filepath.Join(iframeFixture, filepath.FromSlash(from)))
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(appDir, filepath.FromSlash(to))
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(out, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		origin := fmt.Sprintf("http://127.0.0.1:%d", port)
		originSrc := "package ui\n\n// frameOrigin is the origin the dev server serves the frame from.\nconst frameOrigin = " + fmt.Sprintf("%q", origin) + "\n"
		if err := os.WriteFile(filepath.Join(appDir, "ui", "origin.go"), []byte(originSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		run(t, appDir, "go", "mod", "edit", "-replace=github.com/monstercameron/GoWebFrameWerks="+repo)
		run(t, appDir, "go", "mod", "tidy")
		pinDevAddr(t, filepath.Join(appDir, "fw.json"), fmt.Sprintf("127.0.0.1:%d", port))
		return appDir
	}
}

// pinDevAddr sets dev.addr in an fw.json file, keeping the other settings.
func pinDevAddr(t *testing.T, cfgPath, addr string) {
	t.Helper()
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	dev, _ := cfg["dev"].(map[string]any)
	if dev == nil {
		dev = map[string]any{}
		cfg["dev"] = dev
	}
	dev["addr"] = addr
	if raw, err = json.MarshalIndent(cfg, "", "  "); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestIFrameInManagedBrowser runs the IFrame fixture under `fw dev` in a managed
// browser. It proves that h.IFrame keeps its attributes (sandbox="" included)
// in the server-rendered HTML and after hydration, that h.Ref resolves to the
// connected frame on the hydrated page, that a frame the client mounts on a
// click keeps its attributes, and that h.On("load") runs once for an image and
// a frame that loaded before hydration (through the boot replay), for a lazy
// frame that loads after it and for a client-mounted frame. Hydration is judged
// by fw_console: no FW-HYDRATE, FW-IFRAME or FW-SEC entry may appear.
func TestIFrameInManagedBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs an app in a browser; skipped with -short")
	}
	browser := cdp.FindBrowser()
	if browser == "" {
		if os.Getenv("FW_REQUIRE_BROWSER") == "1" {
			t.Fatal("FW_REQUIRE_BROWSER=1 but no Chrome, Chromium or Edge was found (set FW_CHROME)")
		}
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	port := freeLoopbackPort(t)
	f := startDevFixtureWith(t, browser, writeIFrameApp(port))

	// The server-rendered HTML carries the frame's attributes before any Wasm runs.
	page := fetchText(t, "http://"+f.info.Addr+"/")
	for _, want := range []string{
		`<iframe`,
		`src="http://127.0.0.1:` + fmt.Sprint(port) + `/frame.html"`,
		`title="Hydrated frame"`,
		`sandbox=""`,
		`referrerpolicy="strict-origin-when-cross-origin"`,
		`loading="lazy"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("server-rendered page lacks %s", want)
		}
	}

	f.info.MCPURL = "http://" + f.info.Addr + "/_fw/mcp"
	client := &httpClient{info: f.info}
	s := &session{c: client, calls: map[string]int{}}
	var lease struct {
		LeaseID string `json:"leaseId"`
	}
	s.ok(t, "fw_lease_acquire", map[string]any{"holder": "iframe-proof", "reason": "test", "ttlSec": 300}, &lease)
	s.lease = lease.LeaseID
	defer s.call(t, "fw_lease_release", nil)
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"viewport": map[string]any{"width": 800, "height": 600}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})

	// After hydration the ref resolves to the frame, which keeps sandbox="".
	s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": "hydratedState", "value": "sandbox= connected=true"}, nil)

	// waitLoads waits for the handler that key counts to have run exactly once.
	waitLoads := func(key string) {
		t.Helper()
		s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": key, "value": 1}, nil)
	}
	// The image and the first frame loaded before Wasm booted: the boot replay
	// hands each of them its load event.
	waitLoads("imageLoads")
	waitLoads("hydratedLoads")
	// The far frame is lazy, so it loads only once it is scrolled into view,
	// after hydration attached its handler.
	s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": "farLoads", "value": 0}, nil)
	s.drive(t, map[string]any{"type": "scroll", "selector": "#far"})
	waitLoads("farLoads")

	// The frame the client mounts on a click gets its own attributes.
	const late = "sandbox=allow-scripts allow=fullscreen connected=true"
	s.drive(t, map[string]any{"type": "click", "selector": "#show"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": "lateState", "value": late}, nil)
	s.drive(t, map[string]any{"type": "scroll", "selector": "#late"})
	waitLoads("lateLoads")
	// No load was delivered twice.
	for _, key := range []string{"imageLoads", "hydratedLoads", "farLoads"} {
		waitLoads(key)
	}

	for _, e := range s.console(t, map[string]any{}).Entries {
		if strings.HasPrefix(e.Code, "FW-HYDRATE") || strings.HasPrefix(e.Code, "FW-IFRAME") || strings.HasPrefix(e.Code, "FW-SEC") {
			t.Errorf("fw_console reports %s: %s", e.Code, e.Text)
		}
	}
}

// fetchText GETs url and returns the body, failing the test on any error.
func fetchText(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
