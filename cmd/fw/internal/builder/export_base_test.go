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

// writeBasePathDist writes a minimal manifest-backed dist directory for the
// github-pages export tests and returns its path.
func writeBasePathDist(t *testing.T) string {
	t.Helper()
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
			t.Fatalf("write %s: %v", name, err)
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "fw-manifest.json"), raw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return dist
}

func exportBasePathForTest(t *testing.T, base string, hashMode bool) (string, ExportResult) {
	t.Helper()
	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	cfg.Features.HashMode = hashMode
	out := t.TempDir()
	res, err := Export(ExportOptions{
		DistDir:  writeBasePathDist(t),
		OutDir:   out,
		Target:   "github-pages",
		Config:   cfg,
		BasePath: base,
	})
	if err != nil {
		t.Fatalf("Export(BasePath=%q) err = %v", base, err)
	}
	return out, res
}

// TestExportGitHubPagesBasePathWritesBaseAndRedirect checks that a project-site
// base path reaches both the exported index.html (base href) and the 404.html
// redirect, which must return to the base path rather than to "/".
func TestExportGitHubPagesBasePathWritesBaseAndRedirect(t *testing.T) {
	tests := []struct {
		name         string
		base         string
		wantBaseTag  string
		wantRedirect string
		wantRoot404  bool
	}{
		{name: "empty base is the domain root", base: "", wantRedirect: `var b="/";`, wantRoot404: true},
		{name: "slash base is the domain root", base: "/", wantRedirect: `var b="/";`, wantRoot404: true},
		{name: "project site base gets base href", base: "/repo/", wantBaseTag: `<base href="/repo/">`, wantRedirect: `var b="/repo/";`},
		{name: "missing trailing slash is added", base: "/repo", wantBaseTag: `<base href="/repo/">`, wantRedirect: `var b="/repo/";`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, _ := exportBasePathForTest(t, tc.base, false)
			index, err := os.ReadFile(filepath.Join(out, "index.html"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantBaseTag == "" && strings.Contains(string(index), "<base ") {
				t.Errorf("index.html has a base tag without a base path:\n%s", index)
			}
			if tc.wantBaseTag != "" && !strings.Contains(string(index), tc.wantBaseTag) {
				t.Errorf("index.html missing %s:\n%s", tc.wantBaseTag, index)
			}
			notFound, err := os.ReadFile(filepath.Join(out, "404.html"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(notFound), tc.wantRedirect) {
				t.Errorf("404.html missing %s:\n%s", tc.wantRedirect, notFound)
			}
			if strings.Contains(string(notFound), `location.replace("/")`) && tc.base != "" && tc.base != "/" {
				t.Errorf("404.html still redirects to the domain root:\n%s", notFound)
			}
		})
	}
}

// TestExportGitHubPagesBasePathServesUnderSubpath serves the export under
// /repo/ and checks that every asset referenced by index.html resolves inside
// the project site and loads.
func TestExportGitHubPagesBasePathServesUnderSubpath(t *testing.T) {
	const repo = "/repo/"
	out, _ := exportBasePathForTest(t, repo, false)
	index, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.StripPrefix("/repo", http.FileServer(http.Dir(out))))
	t.Cleanup(srv.Close)
	page, err := url.Parse(srv.URL + repo)
	if err != nil {
		t.Fatal(err)
	}

	refs := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(string(index), -1)
	var loaded int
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
		loaded++
	}
	if loaded == 0 {
		t.Fatalf("index.html references no loadable assets:\n%s", index)
	}
}

// TestExportBasePathRejectsUnsafeValues checks that a base path that could
// break out of the HTML attribute or the redirect script is refused.
func TestExportBasePathRejectsUnsafeValues(t *testing.T) {
	tests := []struct {
		name string
		base string
	}{
		{name: "no leading slash", base: "repo/"},
		{name: "quote breaks attribute", base: `/re"po/`},
		{name: "script breaks out", base: `/</script>/`},
		{name: "space", base: "/my repo/"},
		{name: "dot dot", base: "/a/../b/"},
		{name: "double slash", base: "/a//b/"},
		{name: "query", base: "/repo/?x=1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Features.SSRMode = "csr"
			_, err := Export(ExportOptions{
				DistDir:  writeBasePathDist(t),
				OutDir:   t.TempDir(),
				Target:   "github-pages",
				Config:   cfg,
				BasePath: tc.base,
			})
			if err == nil {
				t.Fatalf("Export(BasePath=%q) err = nil, want error", tc.base)
			}
		})
	}
}

// TestExportGitHubPagesHistoryModeWarns checks that a history-mode app exported
// to github-pages is told that deep links cannot resolve, and that hash-mode
// apps are not warned.
func TestExportGitHubPagesHistoryModeWarns(t *testing.T) {
	tests := []struct {
		name     string
		hashMode bool
		wantWarn bool
	}{
		{name: "history mode warns", hashMode: false, wantWarn: true},
		{name: "hash mode does not warn", hashMode: true, wantWarn: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, res := exportBasePathForTest(t, "/repo/", tc.hashMode)
			var got bool
			for _, w := range res.Warnings {
				if strings.Contains(w, "history") {
					got = true
				}
			}
			if got != tc.wantWarn {
				t.Errorf("history-mode warning = %v, want %v; warnings=%q", got, tc.wantWarn, res.Warnings)
			}
		})
	}
}
