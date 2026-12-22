package builder

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestPruneNeverTouchesSymlinksOrDirectories guards issue #174: pruning deletes
// only regular files that match the hashed bundle names. A symlink named like a
// stale bundle must survive, and so must the file it points at.
func TestPruneNeverTouchesSymlinksOrDirectories(t *testing.T) {
	outDir := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "elsewhere.wasm")
	if err := os.WriteFile(target, []byte("not ours"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(outDir, "app.dddddddddddd.wasm")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dirName := filepath.Join(outDir, "app.eeeeeeeeeeee.wasm")
	if err := os.Mkdir(dirName, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(outDir, "app.ffffffffffff.wasm")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := pruneStaleBuilds(outDir, config.Manifest{}, config.Manifest{}); err != nil {
		t.Fatalf("pruneStaleBuilds() err = %v", err)
	}

	if _, err := os.Lstat(link); err != nil {
		t.Errorf("symlink was removed: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "not ours" {
		t.Errorf("symlink target changed: data %q, err %v", data, err)
	}
	if _, err := os.Stat(dirName); err != nil {
		t.Errorf("directory was removed: %v", err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("unreferenced regular bundle survived: err %v", err)
	}
}

// TestReportReleaseTotalsAndWarnsOutsideManifest guards the fw release report:
// it totals the embedded files, lists the ones the manifest does not reference
// with a warning each, and reports a symlink without following it.
func TestReportReleaseTotalsAndWarnsOutsideManifest(t *testing.T) {
	outDir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(outDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.aaaaaaaaaaaa.wasm", "0123456789")
	write("app.aaaaaaaaaaaa.wasm.br", "abc")
	write("loader.aaaaaaaaaaaa.js", "loader")
	write("wasm_exec.aaaaaaaaaaaa.js", "exec")
	write("app.raw.wasm", "intermediate")
	write("app.bbbbbbbbbbbb.wasm", "old build")
	if err := os.Symlink(filepath.Join(t.TempDir(), "x"), filepath.Join(outDir, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	manifest := config.Manifest{Assets: config.ManifestAssets{
		Wasm:     "app.aaaaaaaaaaaa.wasm",
		WasmExec: "wasm_exec.aaaaaaaaaaaa.js",
		Loader:   "loader.aaaaaaaaaaaa.js",
	}}
	if err := config.EmitManifest(outDir, manifest); err != nil {
		t.Fatal(err)
	}

	rep, warnings, err := ReportRelease(outDir)
	if err != nil {
		t.Fatalf("ReportRelease() err = %v", err)
	}
	wantUnreferenced := []string{"app.bbbbbbbbbbbb.wasm", "app.raw.wasm"}
	if !slices.Equal(rep.Unreferenced, wantUnreferenced) {
		t.Errorf("Unreferenced = %v, want %v", rep.Unreferenced, wantUnreferenced)
	}
	// Files counted: 6 regular files plus fw-manifest.json; the symlink is not counted.
	if rep.Files != 7 {
		t.Errorf("Files = %d, want 7", rep.Files)
	}
	if rep.Bytes <= 0 {
		t.Errorf("Bytes = %d, want the embedded total", rep.Bytes)
	}
	var unref, symlink int
	for _, w := range warnings {
		switch {
		case strings.Contains(w, "is not referenced by fw-manifest.json"):
			unref++
		case strings.Contains(w, "symlink"):
			symlink++
		}
	}
	if unref != len(wantUnreferenced) || symlink != 1 {
		t.Errorf("warnings = %q, want %d unreferenced and 1 symlink", warnings, len(wantUnreferenced))
	}
}

// TestReportReleaseWithoutManifestWarns checks that an output with no manifest
// reports every file as unreferenced instead of passing for a clean release.
func TestReportReleaseWithoutManifestWarns(t *testing.T) {
	outDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outDir, "app.aaaaaaaaaaaa.wasm"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, warnings, err := ReportRelease(outDir)
	if err != nil {
		t.Fatalf("ReportRelease() err = %v", err)
	}
	if len(rep.Unreferenced) != 1 || len(warnings) < 2 {
		t.Errorf("got unreferenced %v and warnings %q; want the file unreferenced and a missing-manifest warning", rep.Unreferenced, warnings)
	}
}

// TestDevOutDirIsSeparateFromAppOutDir guards issue #174: fw dev writes under
// .fw/dev, so it cannot overwrite the dist directory a release build fills.
func TestDevOutDirIsSeparateFromAppOutDir(t *testing.T) {
	got := DevOutDir("/proj")
	want := filepath.Join("/proj", ".fw", "dev")
	if got != want {
		t.Fatalf("DevOutDir() = %q, want %q", got, want)
	}
	if strings.Contains(got, "dist") {
		t.Errorf("DevOutDir() = %q names the release directory", got)
	}
}
