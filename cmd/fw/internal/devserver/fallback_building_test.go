package devserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
)

// serveFallbackWith serves "/" from the dev fallback for a project whose dev
// build lives in .fw/dev, the directory appProxy passes in, and returns the body.
func serveFallbackWith(t *testing.T, projectDir string, status buildStatusFunc) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	serveLocalDevFallback(rec, req, projectDir, "", builder.DevOutDir(projectDir), "tok", "localhost", true, false, "", status)
	want := http.StatusOK
	if state, _ := status(); state == "error" {
		want = http.StatusInternalServerError
	}
	if rec.Code != want {
		t.Fatalf("status %d, want %d", rec.Code, want)
	}
	return rec.Body.String()
}

func buildingStatus(state, message string) buildStatusFunc {
	return func() (string, string) { return state, message }
}

// TestDevFallbackBeforeTheFirstBuildNamesNoMissingAsset covers the page a browser
// gets while fw dev has not built yet. The page must not name any file that does
// not exist yet: a script that 404s is refused under strict MIME checking.
func TestDevFallbackBeforeTheFirstBuildNamesNoMissingAsset(t *testing.T) {
	body := serveFallbackWith(t, t.TempDir(), buildingStatus("building", ""))
	for _, banned := range []string{"/_fw/assets/", "loader.js", "wasm_exec", "<link rel=\"preload\""} {
		if strings.Contains(body, banned) {
			t.Errorf("building page names %q, which does not exist before the first build", banned)
		}
	}
	if scripts := strings.Count(body, "<script"); scripts != 1 || !strings.Contains(body, `<script src="/_fw/dev/client.js"`) {
		t.Errorf("building page scripts: %d, want only the dev client", scripts)
	}
	if !strings.Contains(body, "building") {
		t.Errorf("building page does not say the app is building:\n%s", body)
	}
	if !strings.Contains(body, `http-equiv="refresh"`) {
		t.Errorf("building page does not reload itself, so it would stay on the building state after the build")
	}
}

// TestDevFallbackShowsTheBuildFailure covers a failed build before any build
// succeeded: the page shows the message, escaped, and keeps reloading.
func TestDevFallbackShowsTheBuildFailure(t *testing.T) {
	body := serveFallbackWith(t, t.TempDir(), buildingStatus("error", "<bad> expected ';'"))
	if !strings.Contains(body, "&lt;bad&gt; expected &#39;;&#39;") && !strings.Contains(body, "&lt;bad&gt; expected ';'") {
		t.Errorf("failed build page does not show the escaped message:\n%s", body)
	}
	if strings.Contains(body, "<bad>") {
		t.Errorf("failed build page echoes the message unescaped")
	}
	if !strings.Contains(strings.ToLower(body), "build failed") {
		t.Errorf("failed build page does not say the build failed")
	}
	if strings.Count(body, "<script") != 1 || !strings.Contains(body, `<script src="/_fw/dev/client.js"`) {
		t.Errorf("failed build page should load only the dev client, which shows the error overlay")
	}
}

// TestDevFallbackReadsTheDevBuildManifest covers which manifest the fallback
// trusts. fw dev builds into .fw/dev and the app server embeds .fw/dev through
// the overlay (#174), so the fallback reads .fw/dev and never dist.
func TestDevFallbackReadsTheDevBuildManifest(t *testing.T) {
	projectDir := t.TempDir()
	write := func(dir string, assets map[string]string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{"schemaVersion": 1, "assets": assets}
		raw, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(dir, "fw-manifest.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(builder.DevOutDir(projectDir), map[string]string{"loader": "loader.dev1.js", "wasmExec": "wasm_exec.dev1.js", "wasm": "app.dev1.wasm"})
	write(filepath.Join(projectDir, "dist"), map[string]string{"loader": "loader.dist9.js", "wasmExec": "wasm_exec.dist9.js", "wasm": "app.dist9.wasm"})

	body := serveFallbackWith(t, projectDir, buildingStatus("ready", ""))
	if !strings.Contains(body, "loader.dev1.js") || !strings.Contains(body, "wasm_exec.dev1.js") {
		t.Errorf("fallback does not use the .fw/dev build:\n%s", body)
	}
	if strings.Contains(body, "dist9") {
		t.Errorf("fallback uses the release dist manifest")
	}
	if strings.Contains(body, `http-equiv="refresh"`) {
		t.Errorf("a ready build must not keep the page reloading")
	}
}
