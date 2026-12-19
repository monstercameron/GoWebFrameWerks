package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestBugfixIssue15DoctorRelativeConfigPath covers #15 item 6: a relative
// --config is resolved against the project, so the project's own config (its
// outDir here) is the one doctor acts on.
func TestBugfixIssue15DoctorRelativeConfigPath(t *testing.T) {
	projectDir := t.TempDir()
	cfgBody := `{"app":{"outDir":"custom-out"}}`
	if err := os.WriteFile(filepath.Join(projectDir, "conf.json"), []byte(cfgBody), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	RunDoctorWithOptions(context.Background(), projectDir, "conf.json", true)
	if _, err := os.Stat(filepath.Join(projectDir, "custom-out", ".gitkeep")); err != nil {
		t.Fatalf("doctor did not use the project's config outDir: %v", err)
	}
}
