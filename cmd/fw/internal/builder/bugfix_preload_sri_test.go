package builder

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestBugfixExportPreloadHasNoIntegrity covers the exported index.html. The wasm
// preload must not carry integrity: when it differs from the fetch the browser
// warns and downloads the module twice. The SRI value moves to the
// fw-wasm-sri meta that the loader reads.
func TestBugfixExportPreloadHasNoIntegrity(t *testing.T) {
	const wasm = "app.wasm"
	const sri = "sha384-abc"
	m := config.Manifest{
		Assets: config.ManifestAssets{Wasm: wasm, WasmExec: "wasm_exec.js", Loader: "loader.js"},
		SRI:    map[string]string{wasm: sri},
	}
	html := string(buildExportIndexHTML(m, "/_fw/assets/"))
	for _, line := range strings.Split(html, "\n") {
		if strings.Contains(line, `rel="preload"`) && strings.Contains(line, "integrity=") {
			t.Fatalf("wasm preload carries integrity: %q", line)
		}
	}
	if !strings.Contains(html, `<link rel="preload" as="fetch" href="/_fw/assets/app.wasm" crossorigin="anonymous">`) {
		t.Fatalf("wasm preload missing or changed; head:\n%s", html)
	}
	if !strings.Contains(html, `<meta name="fw-wasm-sri" content="`+sri+`">`) {
		t.Fatalf("missing fw-wasm-sri meta; head:\n%s", html)
	}
}
