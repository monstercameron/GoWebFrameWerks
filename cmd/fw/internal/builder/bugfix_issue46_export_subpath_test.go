package builder

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestExportGitHubPagesLoadsUnderProjectSubpath guards issue #46: a GitHub
// Pages project site is served under /<repo>/, so the exported index.html must
// reference its assets relative to its own location and load when the export
// is served from that subpath.
func TestExportGitHubPagesLoadsUnderProjectSubpath(t *testing.T) {
	dist := t.TempDir()
	m := config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "0123456789ab",
		Assets: config.ManifestAssets{
			Wasm:     "app.0123456789ab.wasm",
			WasmExec: "wasm_exec.0123456789ab.js",
			Loader:   "loader.0123456789ab.js",
		},
	}
	for _, name := range []string{m.Assets.Wasm, m.Assets.WasmExec, m.Assets.Loader} {
		if err := os.WriteFile(filepath.Join(dist, name), []byte("// "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "fw-manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	out := t.TempDir()
	if _, err := Export(ExportOptions{DistDir: dist, OutDir: out, Target: "github-pages", Config: cfg}); err != nil {
		t.Fatalf("Export() err = %v", err)
	}
	index, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(index), `"/_fw/assets/`) {
		t.Fatalf("index.html has root-absolute asset URLs; want relative to the page:\n%s", index)
	}

	const repo = "/repo/"
	srv := httptest.NewServer(http.StripPrefix(strings.TrimSuffix(repo, "/"), http.FileServer(http.Dir(out))))
	defer srv.Close()

	page, err := url.Parse(srv.URL + repo)
	if err != nil {
		t.Fatal(err)
	}
	refs := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(string(index), -1)
	if len(refs) == 0 {
		t.Fatalf("index.html references no assets:\n%s", index)
	}
	for _, ref := range refs {
		if strings.HasPrefix(ref[1], "http") {
			continue
		}
		assetURL := page.ResolveReference(&url.URL{Path: ref[1]})
		if !strings.HasPrefix(assetURL.Path, repo) {
			t.Errorf("asset %q resolves to %q, outside %q", ref[1], assetURL.Path, repo)
			continue
		}
		resp, err := http.Get(assetURL.String())
		if err != nil {
			t.Fatalf("GET %s: %v", assetURL, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", assetURL, resp.StatusCode)
		}
	}
}
