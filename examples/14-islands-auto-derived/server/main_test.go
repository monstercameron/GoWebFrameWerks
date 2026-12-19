//go:build !js || !wasm

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	catalog "github.com/monstercameron/GoWebFrameWerks/examples/14-islands-auto-derived"
)

func writeFakeDist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"app.test123.wasm":     "fake-wasm-bytes",
		"wasm_exec.test123.js": "// fake wasm_exec",
		"loader.test123.js":    "// fake loader",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write fake asset %s: %v", name, err)
		}
	}
	manifest := map[string]any{
		"schemaVersion": 1,
		"buildHash":     "test123",
		"assets": map[string]string{
			"wasm":     "app.test123.wasm",
			"wasmExec": "wasm_exec.test123.js",
			"loader":   "loader.test123.js",
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal fake manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fw-manifest.json"), raw, 0o644); err != nil {
		t.Fatalf("write fake manifest: %v", err)
	}
	return dir
}

func extractCSPNonce(t *testing.T, csp string) string {
	t.Helper()
	const prefix = "'nonce-"
	idx := strings.Index(csp, prefix)
	if idx < 0 {
		t.Fatalf("CSP header missing nonce directive: %q", csp)
	}
	rest := csp[idx+len(prefix):]
	end := strings.IndexByte(rest, '\'')
	if end <= 0 {
		t.Fatalf("CSP header has malformed nonce directive: %q", csp)
	}
	return rest[:end]
}

func TestServerServesLoaderWasmAndNoncedAutoBridge(t *testing.T) {
	distDir := writeFakeDist(t)
	handler := newServerHandler(os.DirFS(distDir))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://app.example/", nil)
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want %d", rec.Code, http.StatusOK)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	nonce := extractCSPNonce(t, csp)
	body := rec.Body.String()

	for _, want := range []string{
		`href="/_fw/assets/app.test123.wasm"`,
		`src="/_fw/assets/wasm_exec.test123.js"`,
		`src="/_fw/assets/loader.test123.js"`,
		`src="` + app.AutoBridgePath + `"`,
		`nonce="` + nonce + `"`,
		`data-fw-mode="auto"`,
		`data-fw-component="catalogue"`,
		`data-fw-static="1"`,
		`data-fw-island="cart-counter"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / HTML missing %q", want)
		}
	}

	// Verify every referenced asset route and the Auto bridge script return 200 OK.
	for _, assetPath := range []string{
		"/_fw/assets/app.test123.wasm",
		"/_fw/assets/wasm_exec.test123.js",
		"/_fw/assets/loader.test123.js",
		app.AutoBridgePath,
	} {
		assetRec := httptest.NewRecorder()
		assetReq := httptest.NewRequest(http.MethodGet, "http://app.example"+assetPath, nil)
		handler.ServeHTTP(assetRec, assetReq)
		if assetRec.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want %d", assetPath, assetRec.Code, http.StatusOK)
		}
	}
}

func TestServerAutoActionFiltersCatalogue(t *testing.T) {
	handler := newServerHandler(nil)
	items := catalog.GenerateProducts(catalog.ProductCount)

	t.Run("filter_and_sort", func(t *testing.T) {
		payload := `{"component":"catalogue","action":"filter","formData":{"q":"Lighting","sort":"price-desc"}}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://app.example"+app.AutoEndpointPath, strings.NewReader(payload))
		req.Host = "app.example"
		req.Header.Set("Origin", "http://app.example")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s status = %d, want %d (body=%s)", app.AutoEndpointPath, rec.Code, http.StatusOK, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("Content-Type = %q, want text/html; charset=utf-8", ct)
		}

		want := catalog.ReferenceFilterSort(items, "Lighting", catalog.SortPriceDesc)
		body := rec.Body.String()
		if strings.Contains(body, "Server handled action") {
			t.Fatalf("Auto handler returned placeholder text instead of catalogue markup")
		}
		for _, needle := range []string{
			strconv.Itoa(len(want)) + " items",
			`value="Lighting"`,
			`value="price-desc" selected`,
			`data-testid="catalog-list"`,
			want[0].Name,
		} {
			if !strings.Contains(body, needle) {
				t.Errorf("Auto response HTML missing %q", needle)
			}
		}
	})

	t.Run("reset", func(t *testing.T) {
		payload := `{"component":"catalogue","action":"reset","formData":{}}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://app.example"+app.AutoEndpointPath, strings.NewReader(payload))
		req.Host = "app.example"
		req.Header.Set("Origin", "http://app.example")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s reset status = %d, want %d", app.AutoEndpointPath, rec.Code, http.StatusOK)
		}
		if !strings.Contains(rec.Body.String(), "2000 items") {
			t.Errorf("Auto reset response missing full count 2000 items")
		}
	})
}
