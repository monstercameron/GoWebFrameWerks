package devserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestServeAssetsReadsDevOutputNotRelease guards issue #174: the dev server
// serves its own build from .fw/dev, so a release build in dist is never what a
// dev page loads, and a dev rebuild never replaces it.
func TestServeAssetsReadsDevOutputNotRelease(t *testing.T) {
	proj := t.TempDir()
	const name = "app.aaaaaaaaaaaa.wasm"
	for dir, body := range map[string]string{
		filepath.Join(proj, ".fw", "dev"): "dev build",
		filepath.Join(proj, "dist"):       "release build",
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s := &Server{opts: Options{ProjectDir: proj}}
	rec := httptest.NewRecorder()
	s.serveAssets(rec, httptest.NewRequest(http.MethodGet, "/_fw/assets/"+name, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != "dev build" {
		t.Errorf("served %q, want the dev build from .fw/dev", got)
	}
}
