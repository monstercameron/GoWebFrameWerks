package agentbridge_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// releaseDist is what a release build left in dist/ before `fw dev` started.
// The dev server builds into .fw/dev and the server embeds that build through
// an overlay, so none of these bytes may change (issue #174).
var releaseDist = map[string]string{
	"app.aaaaaaaaaaaa.wasm": "release wasm, not the dev build",
	"fw-manifest.json":      `{"schemaVersion":1,"buildHash":"aaaaaaaaaaaa","assets":{"wasm":"app.aaaaaaaaaaaa.wasm"}}`,
}

// writeDefaultTemplateApp scaffolds the default template with no changes, apart
// from the framework replace and the pinned dev port, and puts a release build
// in dist/.
func writeDefaultTemplateApp(t *testing.T, fw, work string) string {
	t.Helper()
	appDir := scaffoldFixture(t, fw, work, "")
	dist := filepath.Join(appDir, "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range releaseDist {
		if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return appDir
}

// TestDefaultTemplateUnderDevLeavesReleaseDistAlone runs the unmodified default
// template under `fw dev` with a release build in dist/. The page hydrates in a
// managed browser and a click updates it. A source edit then loads a new build,
// and dist/ still holds exactly the bytes it had.
func TestDefaultTemplateUnderDevLeavesReleaseDistAlone(t *testing.T) {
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
	f := startDevFixtureWith(t, browser, writeDefaultTemplateApp)

	s := &session{c: &httpClient{info: f.info}, calls: map[string]int{}}
	var lease struct {
		LeaseID string `json:"leaseId"`
	}
	s.ok(t, "fw_lease_acquire", map[string]any{"holder": "default-template-proof", "reason": "test", "ttlSec": 300}, &lease)
	s.lease = lease.LeaseID
	defer s.call(t, "fw_lease_release", nil)
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"viewport": map[string]any{"width": 800, "height": 600}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})

	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "GoWebFrameWerks", "timeoutMs": 60000}, nil)
	s.drive(t, map[string]any{"type": "click", "selector": "main button"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "Count: 1", "timeoutMs": 60000}, nil)

	// An edit makes the watcher rebuild the Wasm and the server, which then
	// embeds the new dev build.
	src := filepath.Join(f.appDir, "ui", "app.go")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `h.T("GoWebFrameWerks")`, `h.T("Edited by test")`, 1)
	if edited == string(raw) {
		t.Fatal("the template heading moved; update the edit in this test")
	}
	if err := os.WriteFile(src, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "Edited by test", "timeoutMs": 100000}, nil)

	for name, want := range releaseDist {
		got, err := os.ReadFile(filepath.Join(f.appDir, "dist", name))
		if err != nil {
			t.Fatalf("release file %s: %v", name, err)
		}
		if string(got) != want {
			t.Errorf("dist/%s changed under fw dev", name)
		}
	}
	entries, err := os.ReadDir(filepath.Join(f.appDir, "dist"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := releaseDist[e.Name()]; !ok && e.Name() != ".gitkeep" {
			t.Errorf("fw dev wrote dist/%s", e.Name())
		}
	}
}

// TestScaffoldedTemplatesStartUnderDev runs the crud, local-first and feed
// templates, unmodified, under `fw dev`: each must build, start its server and
// answer its page.
func TestScaffoldedTemplatesStartUnderDev(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs apps; skipped with -short")
	}
	browser := cdp.FindBrowser()
	if browser == "" {
		if os.Getenv("FW_REQUIRE_BROWSER") == "1" {
			t.Fatal("FW_REQUIRE_BROWSER=1 but no Chrome, Chromium or Edge was found (set FW_CHROME)")
		}
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	for _, tc := range []struct {
		name string
		args []string
		// want is the status of the page: the feed template is signed-in only,
		// so its public page answers 401 once its server is up.
		want int
	}{
		{"crud", []string{"--template=crud", "--table=products"}, http.StatusOK},
		{"local-first", []string{"--template=local-first"}, http.StatusOK},
		{"feed", []string{"--template=feed"}, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write := func(t *testing.T, fw, work string) string {
				t.Helper()
				run(t, work, fw, append([]string{"new", "app"}, tc.args...)...)
				return finishScaffold(t, work)
			}
			f := startDevFixtureWith(t, browser, write)
			status, body := fetchStatus(t, "http://"+f.info.Addr+"/")
			if status != tc.want || body == "" {
				t.Errorf("GET / = %d with %d bytes, want %d with a body", status, len(body), tc.want)
			}
		})
	}
}

// finishScaffold points a scaffolded app at this framework checkout, tidies it
// and pins the dev address, as scaffoldFixture does for the default template.
func finishScaffold(t *testing.T, work string) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(work, "app")
	run(t, appDir, "go", "mod", "edit", "-replace=github.com/monstercameron/GoWebFrameWerks="+repo)
	run(t, appDir, "go", "mod", "tidy")
	pinDevAddr(t, filepath.Join(appDir, "fw.json"), "127.0.0.1:0")
	return appDir
}

// fetchStatus GETs url and returns the status and body.
func fetchStatus(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}
