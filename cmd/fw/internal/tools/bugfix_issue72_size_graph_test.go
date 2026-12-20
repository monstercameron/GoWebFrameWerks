package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestAnalyzeSizeChecksUntaggedAndProductionGraphs(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":               "module fixture\n\ngo 1.25.0\n",
		"client/client.go":     "package client\n",
		"client/dev.go":        "//go:build !production\n\npackage client\n\nimport _ \"fmt\"\n",
		"client/production.go": "//go:build production\n\npackage client\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.Default()
	cfg.App.ClientPkg = "./client"
	report, err := AnalyzeSize(context.Background(), dir, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	// fmt transitively imports reflect, so the untagged graph may report both;
	// the contract is that every warning names the untagged graph and that the
	// production graph contributes none.
	var sawFmt bool
	for _, w := range report.Warnings {
		if !strings.Contains(w, "(untagged)") {
			t.Fatalf("got warning %q, want only untagged graph warnings %v", w, report.Warnings)
		}
		if strings.Contains(w, `heavy import "fmt"`) {
			sawFmt = true
		}
	}
	if !sawFmt {
		t.Fatalf("got warnings %v, want untagged fmt warning", report.Warnings)
	}
}
