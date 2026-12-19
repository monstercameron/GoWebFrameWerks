package builder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBugfixIssue15PrecompressUnknownAlgorithm covers #15 item 9: an unknown
// algorithm name is reported as a warning and the known ones still run.
func TestBugfixIssue15PrecompressUnknownAlgorithm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.js")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 512)), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	_, warns, err := PrecompressFile(context.Background(), path, []string{"lz4", "gz"})
	if err != nil {
		t.Fatalf("PrecompressFile: %v", err)
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, `"lz4"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings %q, want one naming lz4", warns)
	}
	if _, err := os.Stat(path + ".gz"); err != nil {
		t.Fatalf("gz sidecar missing: %v", err)
	}
}
