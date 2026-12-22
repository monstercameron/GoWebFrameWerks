package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadParsesDevMatrixFromFwJSON reads dev.matrix from a real fw.json file,
// as fw test --lane matrix does, and checks every field the lane uses.
func TestLoadParsesDevMatrixFromFwJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fw.json")
	raw := `{
  "dev": {
    "matrix": {
      "axes": {"width": [375, 1280], "locale": ["en-US", "ar-EG"]},
      "checks": ["overflow", "console", "text", "a11y"],
      "url": "/notice",
      "baseline": "ci/matrix-baseline.json",
      "timeoutMs": 60000
    }
  }
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := cfg.Dev.Matrix
	if m == nil {
		t.Fatal("dev.matrix was not read")
	}
	if got := string(m.Axes["width"][0]) + " " + string(m.Axes["width"][1]); got != "375 1280" {
		t.Errorf("width axis: got %s, want 375 1280", got)
	}
	if got := string(m.Axes["locale"][1]); got != `"ar-EG"` {
		t.Errorf("locale axis: got %s, want \"ar-EG\"", got)
	}
	if len(m.Checks) != 4 || m.Checks[3] != "a11y" {
		t.Errorf("checks: got %v", m.Checks)
	}
	if m.URL != "/notice" || m.Baseline != "ci/matrix-baseline.json" || m.TimeoutMs != 60000 {
		t.Errorf("got url %q baseline %q timeoutMs %d", m.URL, m.Baseline, m.TimeoutMs)
	}

	// Without a dev.matrix section the lane uses the AGENTS.md set.
	if err := os.WriteFile(path, []byte(`{"dev":{"addr":"127.0.0.1:3000"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dev.Matrix != nil {
		t.Errorf("dev.matrix without the section: got %+v, want nil", cfg.Dev.Matrix)
	}

	// A misspelt key is rejected, as for every other fw.json section.
	if err := os.WriteFile(path, []byte(`{"dev":{"matrix":{"check":["overflow"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("an unknown dev.matrix key loaded without error")
	}
}
