package tools

import (
	"path/filepath"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// counterRawBudget and counterGzipBudget are the 01-counter hard ceilings in
// scripts/ci (4.20 MiB raw, 1.16 MiB gzip), copied here because scripts/ci is
// a separate main package.
const (
	counterRawBudget  int64 = 420 * (1 << 20) / 100
	counterGzipBudget int64 = 116 * (1 << 20) / 100
)

// TestScaffoldWritesCounterSizeBudget checks that a new project starts with
// the same Wasm ceilings the 01-counter gate enforces in scripts/ci, so it is
// size-gated from its first build instead of the looser config default.
func TestScaffoldWritesCounterSizeBudget(t *testing.T) {
	tests := []struct {
		name     string
		template string
	}{
		{name: "default template", template: ""},
		{name: "local-first template", template: TemplateLocalFirst},
		{name: "crud template", template: TemplateCRUD},
		{name: "feed template", template: TemplateFeed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ScaffoldProjectWithOptions(t.TempDir(), "budgetapp", ScaffoldOptions{Template: tc.template})
			if err != nil {
				t.Fatalf("ScaffoldProjectWithOptions: %v", err)
			}
			cfg, err := config.Load(filepath.Join(res.ProjectDir, "fw.json"))
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			if got, want := cfg.Budgets.MaxWasmRawBytes, counterRawBudget; got != want {
				t.Errorf("got maxWasmRawBytes %d, want %d", got, want)
			}
			if got, want := cfg.Budgets.MaxWasmBrotliBytes, counterGzipBudget; got != want {
				t.Errorf("got maxWasmBrotliBytes %d, want %d", got, want)
			}
		})
	}
}
