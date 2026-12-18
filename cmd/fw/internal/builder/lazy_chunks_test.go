package builder

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanLazyDeclsAndManifest(t *testing.T) {
	root := t.TempDir()

	writeTestFile(t, filepath.Join(root, "ui", "admin.go"), `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

//fw:lazy chunk=admin
func AdminDashboard() h.Node { return nil }

//fw:lazy chunk=admin
func AdminSettings() h.Node { return nil }

//fw:lazy
func ChartModal() h.Node { return nil }
`)

	writeTestFile(t, filepath.Join(root, "rpc", "reports.go"), `package rpc

import "context"

//fw:lazy chunk=reports
func FetchReport(ctx context.Context, id string) (string, error) { return "", nil }

//fw:lazy chunk=reports
//fw:rpc
func ExportCSV(id string) string { return "" }
`)

	// Hygiene: skip go1.27 and fwexp files.
	writeTestFile(t, filepath.Join(root, "exp", "skip.go"), "//go:build fwexp && js\npackage exp\nbad syntax {{{\n")

	decls, err := ScanLazyDecls(root, "example.com/app")
	if err != nil {
		t.Fatalf("ScanLazyDecls failed: %v", err)
	}
	if len(decls) != 5 {
		t.Fatalf("got %d decls (%+v), want 5", len(decls), decls)
	}

	kindByFunc := make(map[string]string, len(decls))
	chunkByFunc := make(map[string]string, len(decls))
	for _, d := range decls {
		kindByFunc[d.FuncName] = d.Kind
		chunkByFunc[d.FuncName] = d.Chunk
	}
	if kindByFunc["AdminDashboard"] != "component" || chunkByFunc["AdminDashboard"] != "admin" {
		t.Errorf("AdminDashboard = (%q, %q), want (component, admin)", kindByFunc["AdminDashboard"], chunkByFunc["AdminDashboard"])
	}
	if kindByFunc["ChartModal"] != "component" || chunkByFunc["ChartModal"] != "chart-modal" {
		t.Errorf("ChartModal = (%q, %q), want (component, chart-modal)", kindByFunc["ChartModal"], chunkByFunc["ChartModal"])
	}
	if kindByFunc["FetchReport"] != "rpc" || chunkByFunc["FetchReport"] != "reports" {
		t.Errorf("FetchReport = (%q, %q), want (rpc, reports)", kindByFunc["FetchReport"], chunkByFunc["FetchReport"])
	}
	if kindByFunc["ExportCSV"] != "rpc" || chunkByFunc["ExportCSV"] != "reports" {
		t.Errorf("ExportCSV = (%q, %q), want (rpc, reports)", kindByFunc["ExportCSV"], chunkByFunc["ExportCSV"])
	}

	outDir := filepath.Join(root, "dist")
	adminWasmBytes := []byte("fake-admin-wasm-payload")
	writeTestFile(t, filepath.Join(outDir, "_fw", "chunks", "admin.wasm"), string(adminWasmBytes))

	manifest, err := WriteLazyChunkManifest(outDir, decls)
	if err != nil {
		t.Fatalf("WriteLazyChunkManifest failed: %v", err)
	}
	if manifest.Version != 1 {
		t.Fatalf("manifest.Version = %d, want 1", manifest.Version)
	}
	if len(manifest.Chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(manifest.Chunks))
	}

	adminEntry := manifest.Chunks[0]
	if adminEntry.Name != "admin" {
		t.Fatalf("first chunk = %q, want admin", adminEntry.Name)
	}
	wantSRI := sriSHA384(adminWasmBytes)
	if adminEntry.SRI != wantSRI {
		t.Errorf("admin SRI = %q, want %q", adminEntry.SRI, wantSRI)
	}
	if adminEntry.WasmFile != "_fw/chunks/admin.wasm" {
		t.Errorf("admin WasmFile = %q", adminEntry.WasmFile)
	}
	if len(adminEntry.Symbols) != 2 {
		t.Errorf("admin Symbols = %v, want 2", adminEntry.Symbols)
	}
	// Missing chart-modal.wasm must not fabricate an SRI hash.
	if manifest.Chunks[1].Name == "chart-modal" && manifest.Chunks[1].SRI != "" {
		t.Errorf("expected empty SRI for unbuilt chunk, got %q", manifest.Chunks[1].SRI)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(outDir, "_fw", "chunks", "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var decoded LazyChunkManifest
	if err := json.Unmarshal(manifestBytes, &decoded); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if len(decoded.Chunks) != 3 {
		t.Fatalf("decoded chunks = %d, want 3", len(decoded.Chunks))
	}

	loaderBytes, err := os.ReadFile(filepath.Join(outDir, "_fw", "chunks", "loader.js"))
	if err != nil {
		t.Fatalf("read loader.js: %v", err)
	}
	loader := string(loaderBytes)
	for _, want := range []string{
		"export function loadChunk",
		"inflightChunks",
		"loadedChunks",
		"integrity",
		"sha384-",
		"Object.prototype.hasOwnProperty.call",
	} {
		if !strings.Contains(loader, want) {
			t.Errorf("loader.js missing %q", want)
		}
	}
	if strings.Contains(loader, "eval(") || strings.Contains(loader, "new Function") {
		t.Errorf("loader.js violates strict CSP")
	}

	// If Node.js is available, verify loader.js behavior (deduplication, SRI, unknown chunk).
	if nodePath, err := exec.LookPath("node"); err == nil {
		loaderPath := filepath.Join(outDir, "_fw", "chunks", "loader.mjs")
		if err := os.WriteFile(loaderPath, loaderBytes, 0o644); err != nil {
			t.Fatalf("write loader.mjs: %v", err)
		}
		harness := `
import assert from "node:assert/strict";
import { pathToFileURL } from "node:url";

const payload = new TextEncoder().encode("fake-admin-wasm-payload");
let fetchCalls = 0;
globalThis.fetch = async (url, opts) => {
  fetchCalls++;
  assert.equal(opts.credentials, "same-origin");
  assert.ok(opts.integrity.startsWith("sha384-"));
  await new Promise((r) => setTimeout(r, 10));
  return { ok: true, status: 200, arrayBuffer: async () => payload.buffer.slice(payload.byteOffset, payload.byteOffset + payload.byteLength) };
};
// Stub WebAssembly.compile so non-wasm fake payload succeeds after SRI check.
const origCompile = WebAssembly.compile;
WebAssembly.compile = async () => ({ stub: true });

try {
  const mod = await import(pathToFileURL(process.argv[2]).href);
  assert.deepEqual(mod.listChunks().sort(), ["admin", "chart-modal", "reports"]);
  assert.equal(mod.hasChunk("constructor"), false);
  await assert.rejects(() => mod.loadChunk("__proto__"), /Unknown lazy chunk/);

  const p1 = mod.loadChunk("admin");
  const p2 = mod.loadChunk("admin");
  assert.equal(p1, p2, "in-flight promises must be deduplicated");
  const [r1, r2] = await Promise.all([p1, p2]);
  assert.equal(r1, r2);
  assert.equal(fetchCalls, 1, "chunk should only be fetched once");
} finally {
  WebAssembly.compile = origCompile;
}
`
		harnessPath := filepath.Join(outDir, "verify_loader.mjs")
		if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
			t.Fatalf("write harness: %v", err)
		}
		cmd := exec.Command(nodePath, harnessPath, loaderPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("node loader verification failed: %v\n%s", err, string(out))
		}
	}
}
