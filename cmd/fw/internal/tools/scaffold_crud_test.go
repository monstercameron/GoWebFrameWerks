package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCRUDTableSpec(t *testing.T) {
	validCases := []struct {
		raw    string
		table  string
		slug   string
		entity string
	}{
		{raw: "tasks", table: "tasks", slug: "tasks", entity: "Task"},
		{raw: "invoices", table: "invoices", slug: "invoices", entity: "Invoice"},
		{raw: "work_items", table: "work_items", slug: "work-items", entity: "WorkItem"},
		{raw: "work-items", table: "work_items", slug: "work-items", entity: "WorkItem"},
		{raw: "categories", table: "categories", slug: "categories", entity: "Category"},
		{raw: "addresses", table: "addresses", slug: "addresses", entity: "Address"},
		{raw: "statuses", table: "statuses", slug: "statuses", entity: "Status"},
		{raw: "task", table: "task", slug: "task", entity: "Task"},
	}
	for _, tc := range validCases {
		got, err := ParseCRUDTableSpec(tc.raw)
		if err != nil {
			t.Fatalf("ParseCRUDTableSpec(%q) unexpected err = %v", tc.raw, err)
		}
		if got.Table != tc.table || got.Slug != tc.slug || got.Entity != tc.entity {
			t.Fatalf("ParseCRUDTableSpec(%q) = {Table:%q Slug:%q Entity:%q}, want {Table:%q Slug:%q Entity:%q}",
				tc.raw, got.Table, got.Slug, got.Entity, tc.table, tc.slug, tc.entity)
		}
	}

	invalidCases := []string{
		"",
		"   ",
		"123tasks",
		"_tasks",
		"-tasks",
		"tasks_",
		"tasks-",
		"work__items",
		"work--items",
		"bad table",
		"tasks;drop",
		"tasks/evil",
	}
	for _, raw := range invalidCases {
		if _, err := ParseCRUDTableSpec(raw); err == nil {
			t.Fatalf("ParseCRUDTableSpec(%q) expected error, got nil", raw)
		}
	}
}

func TestParseCRUDTableSpecPluralAndTableLength(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		entity string
		plural string
	}{
		{name: "singular uncountable-looking ss noun", raw: "address", entity: "Address", plural: "Addresses"},
		{name: "singular us noun", raw: "bus", entity: "Bus", plural: "Buses"},
		{name: "singular y noun", raw: "category", entity: "Category", plural: "Categories"},
		{name: "plural stays plural", raw: "tasks", entity: "Task", plural: "Tasks"},
		{name: "plural ies stays plural", raw: "categories", entity: "Category", plural: "Categories"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseCRUDTableSpec(tc.raw)
			if err != nil {
				t.Fatalf("ParseCRUDTableSpec(%q) unexpected err = %v", tc.raw, err)
			}
			if got.Entity != tc.entity || got.EntityPlural != tc.plural {
				t.Fatalf("ParseCRUDTableSpec(%q) entity/plural = %q/%q, want %q/%q",
					tc.raw, got.Entity, got.EntityPlural, tc.entity, tc.plural)
			}
		})
	}

	// A camelCase input of 64 characters derives a longer snake_case table
	// name (one underscore per word boundary), which must still respect the
	// 64-character table limit.
	derivedTooLong := strings.Repeat("aB", 32)
	if _, err := ParseCRUDTableSpec(derivedTooLong); err == nil {
		t.Fatalf("ParseCRUDTableSpec(%q) expected table length error, got nil", derivedTooLong)
	}
	if _, err := ParseCRUDTableSpec(strings.Repeat("a", 64)); err != nil {
		t.Fatalf("ParseCRUDTableSpec(64 lowercase letters) unexpected err = %v", err)
	}
}

func TestScaffoldCRUDCompilesNativeWasmAndVetsClean(t *testing.T) {
	base := t.TempDir()

	// Verify default table ("items") when Table is omitted.
	defRes, err := ScaffoldProjectWithOptions(base, "default-items-app", ScaffoldOptions{
		Template: TemplateCRUD,
	})
	if err != nil {
		t.Fatalf("ScaffoldProjectWithOptions(crud default table) err = %v", err)
	}
	if defRes.Table != "items" {
		t.Fatalf("default CRUD table = %q, want %q", defRes.Table, "items")
	}
	defModel, err := os.ReadFile(filepath.Join(defRes.ProjectDir, "shared", "model.go"))
	if err != nil {
		t.Fatalf("read default shared/model.go: %v", err)
	}
	if !strings.Contains(string(defModel), "type Item struct") {
		t.Fatalf("expected `type Item struct` in default CRUD shared/model.go")
	}

	// Verify multi-word table ("work_items" -> WorkItem).
	wiRes, err := ScaffoldProjectWithOptions(base, "work-items", ScaffoldOptions{
		Template: TemplateCRUD,
		Table:    "work_items",
	})
	if err != nil {
		t.Fatalf("ScaffoldProjectWithOptions(crud work_items) err = %v", err)
	}
	wiModel, err := os.ReadFile(filepath.Join(wiRes.ProjectDir, "shared", "model.go"))
	if err != nil {
		t.Fatalf("read work_items shared/model.go: %v", err)
	}
	if !strings.Contains(string(wiModel), "type WorkItem struct") {
		t.Fatalf("expected `type WorkItem struct` in work_items shared/model.go")
	}

	// Primary end-to-end verification: `fw new crud --table tasks`.
	res, err := ScaffoldProjectWithOptions(base, "tasks", ScaffoldOptions{
		Template: TemplateCRUD,
		Table:    "tasks",
	})
	if err != nil {
		t.Fatalf("ScaffoldProjectWithOptions(crud tasks) err = %v", err)
	}
	if res.Template != TemplateCRUD || res.Table != "tasks" {
		t.Fatalf("unexpected ScaffoldResult: %+v", res)
	}

	expectedFiles := []string{
		"fw.json",
		"go.mod",
		"assets.go",
		"README.md",
		"shared/model.go",
		"shared/ui.go",
		"cmd/client/main.go",
		"cmd/server/main.go",
		"dist/.gitkeep",
	}
	for _, rel := range expectedFiles {
		full := filepath.Join(res.ProjectDir, filepath.FromSlash(rel))
		if _, err := os.Stat(full); err != nil {
			t.Fatalf("expected scaffolded CRUD file %q: %v", rel, err)
		}
	}

	modelSrc, err := os.ReadFile(filepath.Join(res.ProjectDir, "shared", "model.go"))
	if err != nil {
		t.Fatalf("read shared/model.go: %v", err)
	}
	for _, want := range []string{
		"type Task struct",
		"idb.RecordCodec[Task]",
		"validate.NewSchema",
		"rpc.NewRegistry()",
		"CREATE TABLE IF NOT EXISTS tasks",
	} {
		if !strings.Contains(string(modelSrc), want) {
			t.Fatalf("shared/model.go missing %q", want)
		}
	}

	uiSrc, err := os.ReadFile(filepath.Join(res.ProjectDir, "shared", "ui.go"))
	if err != nil {
		t.Fatalf("read shared/ui.go: %v", err)
	}
	for _, want := range []string{
		"app.WithSetup",
		"idb.NewCollection",
		"PutMany",
		"rx.NewDerivedList",
		"slices.SortStableFunc",
		"150 * time.Millisecond",
		"rx.NewCommandHistory",
		`h.Shortcut("Mod+Z"`,
		`h.Shortcut("Mod+Shift+Z"`,
		"rx.NewSelector",
		"virtual.List",
		"h.BindCheckedFn",
		"rx.View",
		"a11y.NewDialog",
		"rx.NewStore",
		"rx.Field",
		"h.BindValue",
		"h.BindIntValue",
		"h.BindChecked",
		"css.GridTemplateRows",
		"-translate-x-1/2 -translate-y-1/2",
		"app.Expose",
	} {
		if !strings.Contains(string(uiSrc), want) {
			t.Fatalf("shared/ui.go missing %q", want)
		}
	}

	// Verify fw vet returns 0 diagnostics (0 errors AND 0 warnings!).
	vetRes, err := RunVet(res.ProjectDir)
	if err != nil {
		t.Fatalf("RunVet on CRUD project: %v", err)
	}
	if len(vetRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 vet diagnostics (0 errors, 0 warnings) on CRUD project, got %d:\n%+v", len(vetRes.Diagnostics), vetRes.Diagnostics)
	}

	// Verify fw audit scores 7/7 with zero failures and zero warnings.
	auditRes, err := RunAudit(res.ProjectDir)
	if err != nil {
		t.Fatalf("RunAudit on CRUD project: %v", err)
	}
	if !auditRes.OK || auditRes.Passed != 7 || auditRes.Failed != 0 || auditRes.Warned != 0 {
		t.Fatalf("expected 7/7 clean audit on CRUD project, got %+v", auditRes)
	}

	// Verify doclint passes on generated README.md with 0 diagnostics.
	docRes, err := RunDocLint(res.ProjectDir, nil)
	if err != nil {
		t.Fatalf("RunDocLint on CRUD project: %v", err)
	}
	if len(docRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 doclint diagnostics on CRUD project, got: %+v", docRes.Diagnostics)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Skipf("repo root go.mod not found at %s: %v", repoRoot, err)
	}

	goModPath := filepath.Join(res.ProjectDir, "go.mod")
	goModBytes, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read scaffolded go.mod: %v", err)
	}
	if !strings.Contains(string(goModBytes), FrameworkModuleVersion) {
		t.Fatalf("CRUD go.mod missing FrameworkModuleVersion %q:\n%s", FrameworkModuleVersion, string(goModBytes))
	}
	updatedGoMod := string(goModBytes) + "\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot) + "\n"
	if err := os.WriteFile(goModPath, []byte(updatedGoMod), 0o644); err != nil {
		t.Fatalf("update go.mod with replace: %v", err)
	}

	// Verify native build across all packages (shared + cmd/server + root assets).
	nativeCmd := exec.Command("go", "build", "./...")
	nativeCmd.Dir = res.ProjectDir
	if out, err := nativeCmd.CombinedOutput(); err != nil {
		t.Fatalf("CRUD native `go build ./...` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	// Verify js/wasm client build.
	wasmOut := filepath.Join(t.TempDir(), "app.wasm")
	wasmCmd := exec.Command("go", "build", "-o", wasmOut, "./cmd/client")
	wasmCmd.Dir = res.ProjectDir
	wasmCmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := wasmCmd.CombinedOutput(); err != nil {
		t.Fatalf("CRUD wasm `GOOS=js GOARCH=wasm go build ./cmd/client` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}
