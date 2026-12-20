package builder

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestExportCopiesPublicAssets covers issue #58: app.publicDir files must reach
// the static export at their relative paths, while hidden, debug and reserved
// files stay out of the output.
func TestExportCopiesPublicAssets(t *testing.T) {
	public := t.TempDir()
	writeIssue58File(t, filepath.Join(public, "base.css"), "@font-face{src:url(fonts/inter.woff2)}")
	writeIssue58File(t, filepath.Join(public, "fonts", "inter.woff2"), "wOF2-bytes")
	writeIssue58File(t, filepath.Join(public, ".env"), "SECRET=1")
	writeIssue58File(t, filepath.Join(public, "app.js.map"), "MAPDATA")
	writeIssue58File(t, filepath.Join(public, "index.html"), "PUBLIC-INDEX")

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	out := t.TempDir()
	res, err := Export(ExportOptions{PublicDir: public, OutDir: out, Target: "s3", Config: cfg})
	if err != nil {
		t.Fatalf("Export() err = %v", err)
	}

	wantFiles := map[string]string{
		"base.css":          "@font-face{src:url(fonts/inter.woff2)}",
		"fonts/inter.woff2": "wOF2-bytes",
	}
	for rel, want := range wantFiles {
		got, readErr := os.ReadFile(filepath.Join(out, filepath.FromSlash(rel)))
		if readErr != nil {
			t.Errorf("%s: %v", rel, readErr)
			continue
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Errorf("%s: got %q, want %q", rel, got, want)
		}
	}
	for _, rel := range []string{".env", "app.js.map"} {
		if _, statErr := os.Stat(filepath.Join(out, rel)); statErr == nil {
			t.Errorf("%s exported; want excluded", rel)
		}
	}
	index, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(index), "PUBLIC-INDEX") {
		t.Errorf("public index.html replaced the generated document root")
	}
	if !containsSubstring(res.Warnings, "public index.html was not exported") {
		t.Errorf("warnings %v, want public index.html notice", res.Warnings)
	}
}

func TestExportRejectsReservedPublicPath(t *testing.T) {
	public := t.TempDir()
	writeIssue58File(t, filepath.Join(public, "_fw", "assets", "evil.js"), "x")
	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	_, err := Export(ExportOptions{PublicDir: public, OutDir: t.TempDir(), Target: "s3", Config: cfg})
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("Export() err = %v, want reserved framework path error", err)
	}
}

func TestExportMissingPublicDirIsNoop(t *testing.T) {
	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	missing := filepath.Join(t.TempDir(), "public")
	if _, err := Export(ExportOptions{PublicDir: missing, OutDir: t.TempDir(), Target: "s3", Config: cfg}); err != nil {
		t.Fatalf("Export() err = %v, want nil for an absent default public directory", err)
	}
}

func writeIssue58File(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func containsSubstring(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
