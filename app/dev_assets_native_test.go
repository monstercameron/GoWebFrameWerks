//go:build !js || !wasm

package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// FW_DEV_ASSETS_DIR replaces the asset files in fwdev builds only, so the
// variable cannot redirect a production server.
func TestWithAssetsDevDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "which"), []byte("dev"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := fstest.MapFS{"which": {Data: []byte("release")}}
	read := func() string {
		var c handlerConfig
		WithAssets(release).(handlerOptFn)(&c)
		b, err := fs.ReadFile(c.assets, "which")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Setenv("FW_DEV_ASSETS_DIR", "")
	if got := read(); got != "release" {
		t.Errorf("without the variable: got %q, want release", got)
	}
	t.Setenv("FW_DEV_ASSETS_DIR", dir)
	want := "release"
	if devAssetsEnabled {
		want = "dev"
	}
	if got := read(); got != want {
		t.Errorf("with the variable: got %q, want %q", got, want)
	}
}
