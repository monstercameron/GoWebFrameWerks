package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecipeCatalog(t *testing.T) {
	recipes := AvailableRecipes()
	want := []string{"crud-screen", "dialog-form", "filtered-view", "synced-collection"}
	if len(recipes) != len(want) {
		t.Fatalf("AvailableRecipes() len = %d, want %d", len(recipes), len(want))
	}
	for i, w := range want {
		if recipes[i].Name != w {
			t.Fatalf("recipes[%d].Name = %q, want %q", i, recipes[i].Name, w)
		}
		if recipes[i].Description == "" || recipes[i].DefaultDir == "" {
			t.Fatalf("recipe %q missing metadata: %+v", w, recipes[i])
		}
	}
}

func TestAddRecipeParseFlags(t *testing.T) {
	opts, errMsg := ParseAddFlags([]string{"--dir", "internal/tasks", "--pkg=tasks", "--force", "dialog-form", "TaskItem"})
	if errMsg != "" {
		t.Fatalf("unexpected parse error: %s", errMsg)
	}
	if opts.Recipe != "dialog-form" || opts.Name != "TaskItem" || opts.Dir != "internal/tasks" || opts.Package != "tasks" || !opts.Force {
		t.Fatalf("unexpected parsed opts: %+v", opts)
	}

	if _, msg := ParseAddFlags(nil); msg == "" {
		t.Fatal("expected usage error for missing recipe")
	}
	if _, msg := ParseAddFlags([]string{"--unknown", "dialog-form"}); msg == "" {
		t.Fatal("expected usage error for unknown flag")
	}
}

func TestAddRecipeBuildAndVetAll(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot, err := filepath.Abs(filepath.Join(wd, "..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repoRoot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Fatalf("expected repo root go.mod at %s: %v", repoRoot, err)
	}

	tmpMod := t.TempDir()
	goMod := fmt.Sprintf(
		"module example.com/recipecheck\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.3.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => %s\n",
		filepath.ToSlash(repoRoot),
	)
	if err := os.WriteFile(filepath.Join(tmpMod, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	recipes := []AddRecipeOptions{
		{Recipe: "filtered-view", Name: "Task"},
		{Recipe: "synced-collection", Name: "Note"},
		{Recipe: "crud-screen", Name: "Record"},
		{Recipe: "dialog-form", Name: "Profile"},
	}

	for _, opts := range recipes {
		res, err := RunAddRecipe(tmpMod, opts)
		if err != nil {
			t.Fatalf("RunAddRecipe(%q) failed: %v", opts.Recipe, err)
		}
		if len(res.Files) == 0 {
			t.Fatalf("RunAddRecipe(%q) wrote no files", opts.Recipe)
		}
	}

	// Native build check.
	cmdNative := exec.Command("go", "build", "./...")
	cmdNative.Dir = tmpMod
	if out, err := cmdNative.CombinedOutput(); err != nil {
		t.Fatalf("native go build ./... failed: %v\n%s", err, string(out))
	}

	// Wasm build check.
	cmdWasm := exec.Command("go", "build", "./...")
	cmdWasm.Dir = tmpMod
	cmdWasm.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := cmdWasm.CombinedOutput(); err != nil {
		t.Fatalf("wasm go build ./... failed: %v\n%s", err, string(out))
	}

	// Static AST vet check: must have 0 errors AND 0 warnings across all 4 recipes.
	vetRes, err := RunVet(tmpMod)
	if err != nil {
		t.Fatalf("RunVet failed: %v", err)
	}
	if vetRes.FilesScanned != len(recipes) {
		t.Fatalf("RunVet scanned %d files, want %d", vetRes.FilesScanned, len(recipes))
	}
	if len(vetRes.Diagnostics) > 0 {
		var b strings.Builder
		for _, d := range vetRes.Diagnostics {
			fmt.Fprintf(&b, "\n  [%s] %s %s:%d: %s (hint: %s)", d.Severity, d.Code, d.File, d.Line, d.Message, d.Hint)
		}
		t.Fatalf("RunVet reported %d diagnostic(s):%s", len(vetRes.Diagnostics), b.String())
	}
}

func TestAddRecipeOverwriteAndPathTraversal(t *testing.T) {
	tmp := t.TempDir()

	// Reject path traversal and absolute paths.
	for _, badDir := range []string{"../escape", "internal/../../escape", filepath.Join(tmp, "abs"), `/abs/path`} {
		if _, err := RunAddRecipe(tmp, AddRecipeOptions{
			Recipe: "filtered-view",
			Name:   "Task",
			Dir:    badDir,
		}); err == nil {
			t.Fatalf("expected path traversal rejection for Dir=%q", badDir)
		}
	}

	// Unknown recipe.
	if _, err := RunAddRecipe(tmp, AddRecipeOptions{Recipe: "nope"}); err == nil {
		t.Fatal("expected error for unknown recipe")
	}

	// First write succeeds.
	opts := AddRecipeOptions{Recipe: "dialog-form", Name: "Task", Dir: "internal/ui"}
	res1, err := RunAddRecipe(tmp, opts)
	if err != nil {
		t.Fatalf("first RunAddRecipe failed: %v", err)
	}
	if len(res1.Files) != 1 {
		t.Fatalf("expected 1 file, got %v", res1.Files)
	}

	// Write a sentinel to verify Force=false preserves the existing file.
	target := filepath.Join(tmp, filepath.FromSlash(res1.Files[0]))
	sentinel := []byte("// sentinel\n")
	if err := os.WriteFile(target, sentinel, 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}

	// Overwrite without Force must fail and leave sentinel intact.
	if _, err := RunAddRecipe(tmp, opts); err == nil {
		t.Fatal("expected error when overwriting existing file without Force")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read sentinel: %v", err)
	}
	if string(got) != string(sentinel) {
		t.Fatalf("existing file was modified when Force=false: got %q", string(got))
	}

	// Overwrite with Force=true succeeds and replaces sentinel.
	opts.Force = true
	if _, err := RunAddRecipe(tmp, opts); err != nil {
		t.Fatalf("RunAddRecipe with Force=true failed: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil {
		t.Fatalf("read overwritten file: %v", err)
	}
	if string(got) == string(sentinel) || !strings.Contains(string(got), "TaskDialogForm") {
		t.Fatalf("expected overwritten recipe content, got:\n%s", string(got))
	}
}
