package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestAnalyzeSizeRouteBudgetsPassAndOverrun(t *testing.T) {
	dir := t.TempDir()
	routesDir := filepath.Join(dir, "dist", "routes")
	if err := os.MkdirAll(routesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Route "admin" has raw 4096 bytes and brotli 1000 bytes -> should check brotli (1000).
	if err := os.WriteFile(filepath.Join(routesDir, "admin.wasm"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "admin.wasm.br"), make([]byte, 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	// Route "checkout" has hashed filename and raw-only 2500 bytes -> should check raw (2500).
	if err := os.WriteFile(filepath.Join(routesDir, "checkout.deadbeef1234.wasm"), make([]byte, 2500), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Passing budgets.
	cfg := config.Default()
	cfg.App.ClientPkg = ""
	cfg.Budgets.RouteBudgets = map[string]int64{
		"admin":    1200, // brotli 1000 <= 1200 -> pass
		"checkout": 3000, // raw 2500 <= 3000 -> pass
	}
	passRep, err := AnalyzeSize(context.Background(), dir, cfg, "")
	if err != nil {
		t.Fatalf("AnalyzeSize(pass) err = %v", err)
	}
	if !passRep.BudgetPassed {
		t.Fatalf("expected BudgetPassed=true, got false (diags=%+v warnings=%+v)", passRep.Diagnostics, passRep.Warnings)
	}
	if len(passRep.Routes) != 2 {
		t.Fatalf("expected 2 routes reported, got %d: %+v", len(passRep.Routes), passRep.Routes)
	}
	if passRep.Routes[0].Route != "admin" || passRep.Routes[0].BudgetMetric != "brotli" || !passRep.Routes[0].BudgetPassed {
		t.Fatalf("unexpected admin route report: %+v", passRep.Routes[0])
	}
	if passRep.Routes[1].Route != "checkout" || passRep.Routes[1].BudgetMetric != "raw" || !passRep.Routes[1].BudgetPassed {
		t.Fatalf("unexpected checkout route report: %+v", passRep.Routes[1])
	}
	if len(passRep.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics on passing budgets, got %+v", passRep.Diagnostics)
	}

	// 2. Failing overruns (admin brotli overrun via CLI override + checkout raw overrun).
	failRep, err := AnalyzeSizeWithOptions(context.Background(), dir, cfg, SizeOptions{
		RouteBudgets: map[string]int64{
			"admin":    800,  // brotli 1000 > 800 (+200)
			"checkout": 2000, // raw 2500 > 2000 (+500)
		},
	})
	if err != nil {
		t.Fatalf("AnalyzeSizeWithOptions(fail) err = %v", err)
	}
	if failRep.BudgetPassed {
		t.Fatalf("expected BudgetPassed=false on route overruns, got true")
	}
	if len(failRep.Diagnostics) != 2 {
		t.Fatalf("expected 2 FW-SIZE-BUDGET diagnostics, got %d: %+v", len(failRep.Diagnostics), failRep.Diagnostics)
	}
	for _, d := range failRep.Diagnostics {
		if d.Code != "FW-SIZE-BUDGET" || d.Severity != "error" {
			t.Errorf("unexpected diagnostic: %+v", d)
		}
		if d.File == "" || d.Message == "" {
			t.Errorf("diagnostic missing file/message: %+v", d)
		}
	}
	if failRep.Routes[0].OverrunBytes != 200 || failRep.Routes[0].BudgetPassed {
		t.Fatalf("expected admin OverrunBytes=200 BudgetPassed=false, got %+v", failRep.Routes[0])
	}
	if failRep.Routes[1].OverrunBytes != 500 || failRep.Routes[1].BudgetPassed {
		t.Fatalf("expected checkout OverrunBytes=500 BudgetPassed=false, got %+v", failRep.Routes[1])
	}
}

func TestAnalyzeSizeRouteBudgetsWildcardAndSecurity(t *testing.T) {
	dir := t.TempDir()
	routesDir := filepath.Join(dir, "dist", "routes")
	if err := os.MkdirAll(routesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "reports.wasm"), make([]byte, 1500), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.App.ClientPkg = ""
	cfg.Budgets.RouteBudgets = map[string]int64{
		"*": 1000,
	}

	rep, err := AnalyzeSize(context.Background(), dir, cfg, "")
	if err != nil {
		t.Fatalf("AnalyzeSize(wildcard) err = %v", err)
	}
	if rep.BudgetPassed {
		t.Fatalf("expected wildcard route budget failure")
	}
	if len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Code != "FW-SIZE-BUDGET" || !strings.Contains(rep.Diagnostics[0].Message, "reports") {
		t.Fatalf("unexpected wildcard diagnostics: %+v", rep.Diagnostics)
	}

	// Path traversal in routesDir or route budget key must fail.
	if _, err := AnalyzeSizeWithOptions(context.Background(), dir, cfg, SizeOptions{
		RoutesDir: "../outside",
	}); err == nil {
		t.Fatal("expected error for escaping routesDir")
	}
	if _, err := AnalyzeSizeWithOptions(context.Background(), dir, cfg, SizeOptions{
		RouteBudgets: map[string]int64{"../outside.wasm": 1024},
	}); err == nil {
		t.Fatal("expected error for escaping route budget key")
	}
}

func TestAnalyzeSizeUpperCaseWasmRouteSuffix(t *testing.T) {
	dir := t.TempDir()
	routesDir := filepath.Join(dir, "dist", "routes")
	if err := os.MkdirAll(routesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "Admin.WASM"), make([]byte, 123), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.App.ClientPkg = ""
	rep, err := AnalyzeSizeWithOptions(context.Background(), "", cfg, SizeOptions{
		RoutesDir:    routesDir,
		RouteBudgets: map[string]int64{"Admin": 100},
	})
	if err != nil {
		t.Fatalf("AnalyzeSizeWithOptions: %v", err)
	}
	if len(rep.Routes) != 1 {
		t.Fatalf("got %d routes, want 1", len(rep.Routes))
	}
	if got, want := rep.Routes[0].Route, "Admin"; got != want {
		t.Fatalf("route got %q, want %q", got, want)
	}
	if rep.Routes[0].BudgetPassed {
		t.Fatal("got BudgetPassed=true, want false")
	}
}
