package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateDryRunNoDiskMutation(t *testing.T) {
	dir := t.TempDir()
	origGoMod := "module example.com/demo\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.2.0\n"
	origGo := `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func run(ctx context.Context, list *rx.KeyedList[string, string], d *a11y.Dialog) {
	list.Insert(0, "a")
	list.UpdateByKey("a", func(s *string) {})
	_ = app.OnBeforeUnload(ctx, func() {})
	_ = d.DialogAttrs()
	_ = d.TriggerAttrs()
	_ = rx.NewRuntime()
	rx.Flush(ctx)
}
`
	goModPath := filepath.Join(dir, "go.mod")
	mainPath := filepath.Join(dir, "main.go")
	writeTestFile(t, goModPath, origGoMod)
	writeTestFile(t, mainPath, origGo)

	res, err := UpdateProject(dir, UpdateOptions{DryRun: true})
	if err != nil {
		t.Fatalf("UpdateProject dry-run failed: %v", err)
	}
	if !res.DryRun {
		t.Fatal("expected DryRun=true")
	}
	if res.FromVersion != "v0.2.0" || res.ToVersion != FrameworkModuleVersion {
		t.Fatalf("unexpected versions: from=%q to=%q", res.FromVersion, res.ToVersion)
	}
	if !res.GoModUpdated {
		t.Fatal("expected GoModUpdated=true in dry-run preview")
	}
	if res.FilesModified != 2 {
		t.Fatalf("FilesModified = %d, want 2", res.FilesModified)
	}
	if len(res.Edits) != 4 {
		t.Fatalf("Edits count = %d, want 4; edits=%+v", len(res.Edits), res.Edits)
	}
	for _, e := range res.Edits {
		if e.Applied {
			t.Fatalf("dry-run edit must have Applied=false: %+v", e)
		}
	}
	if len(res.Hints) < 5 {
		t.Fatalf("expected >=5 hints (OnBeforeUnload, DialogAttrs, TriggerAttrs, NewRuntime, Flush), got %d: %+v", len(res.Hints), res.Hints)
	}

	// Verify zero disk mutations.
	gotGoMod, _ := os.ReadFile(goModPath)
	gotGo, _ := os.ReadFile(mainPath)
	if string(gotGoMod) != origGoMod {
		t.Fatalf("dry-run mutated go.mod:\n%s", string(gotGoMod))
	}
	if string(gotGo) != origGo {
		t.Fatalf("dry-run mutated main.go:\n%s", string(gotGo))
	}
}

func TestUpdateApplyAndIdempotentSecondRun(t *testing.T) {
	dir := t.TempDir()
	goModPath := filepath.Join(dir, "go.mod")
	mainPath := filepath.Join(dir, "main.go")
	writeTestFile(t, goModPath, "module example.com/demo\n\ngo 1.25.0\n\nrequire (\n\tgithub.com/monstercameron/GoWebFrameWerks v0.2.0 // indirect\n)\n")
	writeTestFile(t, mainPath, `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func run(ctx context.Context, list *rx.KeyedList[string, string], d *a11y.Dialog, m *a11y.Menu, tb *a11y.Tabs) {
	list.Insert(0, "a")
	list.UpdateByKey("a", func(s *string) {})
	_ = app.OnBeforeUnload(ctx, func() {})
	_ = d.DialogAttrs()
	_ = m.MenuAttrs()
	_ = tb.TabAttrs(0)
	_ = rx.NewRuntime()
	rx.Flush(ctx)
}
`)
	// Must be skipped by shouldSkipBuildTagSource.
	writeTestFile(t, filepath.Join(dir, "exp.go"), `//go:build fwexp

package main

func broken( {
`)

	res, err := UpdateProject(dir, UpdateOptions{TargetVersion: "v1.3.0"})
	if err != nil {
		t.Fatalf("UpdateProject apply failed: %v", err)
	}
	if res.FromVersion != "v0.2.0" || res.ToVersion != "v1.3.0" {
		t.Fatalf("unexpected versions: from=%q to=%q", res.FromVersion, res.ToVersion)
	}
	if !res.GoModUpdated || res.FilesModified != 2 {
		t.Fatalf("unexpected summary: %+v", res)
	}

	gotGoMod, _ := os.ReadFile(goModPath)
	if !strings.Contains(string(gotGoMod), "github.com/monstercameron/GoWebFrameWerks v1.3.0 // indirect") {
		t.Fatalf("go.mod was not updated as expected:\n%s", string(gotGoMod))
	}
	gotMain, _ := os.ReadFile(mainPath)
	mainText := string(gotMain)
	for _, want := range []string{"list.InsertAt(0, \"a\")", "list.UpdateKey(\"a\",", "observers.OnBeforeUnload("} {
		if !strings.Contains(mainText, want) {
			t.Fatalf("expected %q in updated main.go:\n%s", want, mainText)
		}
	}
	for _, unwanted := range []string{"list.Insert(", "list.UpdateByKey(", "app.OnBeforeUnload("} {
		if strings.Contains(mainText, unwanted) {
			t.Fatalf("unexpected remaining deprecated call %q in main.go:\n%s", unwanted, mainText)
		}
	}

	// Verify actionable deprecation hints.
	wantHints := map[string]bool{
		"DialogAttrs->Dialog": false,
		"MenuAttrs->Menu":     false,
		"TabAttrs->Tab":       false,
		"NewRuntime":          false,
		"Flush":               false,
		"app.OnBeforeUnload":  false,
	}
	for _, h := range res.Hints {
		switch h.Symbol {
		case "a11y.DialogAttrs":
			if h.Replacement == "Dialog" {
				wantHints["DialogAttrs->Dialog"] = true
			}
		case "a11y.MenuAttrs":
			if h.Replacement == "Menu" {
				wantHints["MenuAttrs->Menu"] = true
			}
		case "a11y.TabAttrs":
			if h.Replacement == "Tab" {
				wantHints["TabAttrs->Tab"] = true
			}
		case "rx.NewRuntime":
			wantHints["NewRuntime"] = true
		case "rx.Flush":
			wantHints["Flush"] = true
		case "app.OnBeforeUnload":
			if strings.Contains(h.Message, "web/observers") {
				wantHints["app.OnBeforeUnload"] = true
			}
		}
	}
	for k, ok := range wantHints {
		if !ok {
			t.Fatalf("missing expected hint %q; hints=%+v", k, res.Hints)
		}
	}

	// Second run must be idempotent: 0 edits, GoModUpdated=false, FilesModified=0.
	res2, err := UpdateProject(dir, UpdateOptions{TargetVersion: "v1.3.0"})
	if err != nil {
		t.Fatalf("second UpdateProject failed: %v", err)
	}
	if res2.GoModUpdated || res2.FilesModified != 0 || len(res2.Edits) != 0 {
		t.Fatalf("second run not idempotent: %+v", res2)
	}
}
