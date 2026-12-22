package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestFWBudgetCheckMeasuresManifestWasm checks that fw_budget_check with no
// wasmPath or reportPath measures the Wasm that fw-manifest.json names, and
// says which file that is and whether it is a dev build.
func TestFWBudgetCheckMeasuresManifestWasm(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Budgets.MaxWasmRawBytes = 1024
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "app.abc123.wasm"), make([]byte, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	writeManifest := func(profile string) {
		m := map[string]any{
			"schemaVersion": 1,
			"buildHash":     "abc123",
			"assets":        map[string]any{"wasm": "app.abc123.wasm"},
		}
		if profile != "" {
			m["profile"] = profile
		}
		raw, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(outDir, "fw-manifest.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, h := newAgentDXTestServer(t, dir)

	writeManifest("dev")
	_, env := callAgentDXTool(t, h, 1, "fw_budget_check", map[string]any{})
	data := env["data"].(map[string]any)
	if data["wasmFile"] != "dist/app.abc123.wasm" || data["wasmBytes"].(float64) != 2048 {
		t.Fatalf("did not measure the manifest's Wasm: %+v", data)
	}
	if data["wasmProfile"] != "dev" || data["wasmDevBuild"] != true {
		t.Fatalf("profile not reported as a dev build: %+v", data)
	}
	if data["passed"] != false {
		t.Fatalf("2048 bytes against a 1024 budget should fail: %+v", data)
	}

	writeManifest("release")
	_, env = callAgentDXTool(t, h, 2, "fw_budget_check", map[string]any{})
	data = env["data"].(map[string]any)
	if data["wasmProfile"] != "release" || data["wasmDevBuild"] != false {
		t.Fatalf("release build reported wrong: %+v", data)
	}

	writeManifest("")
	_, env = callAgentDXTool(t, h, 3, "fw_budget_check", map[string]any{})
	data = env["data"].(map[string]any)
	warnings, _ := env["warnings"].([]any)
	var joined string
	for _, w := range warnings {
		joined += w.(string) + "\n"
	}
	if !strings.Contains(joined, "predates the profile field") {
		t.Fatalf("manifest without profile does not say so: %q", joined)
	}
	if data["wasmDevBuild"] != false {
		t.Fatalf("unknown profile must not claim a dev build: %+v", data)
	}

	if err := os.Remove(filepath.Join(outDir, "fw-manifest.json")); err != nil {
		t.Fatal(err)
	}
	_, env = callAgentDXTool(t, h, 4, "fw_budget_check", map[string]any{})
	data = env["data"].(map[string]any)
	if data["wasmMeasured"] != false {
		t.Fatalf("nothing should be measured without a manifest: %+v", data)
	}
}
