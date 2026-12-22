package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestScaffoldFeedTemplateBuildsNativeAndWasm(t *testing.T) {
	result, err := ScaffoldProjectWithOptions(t.TempDir(), "feed-app", ScaffoldOptions{Template: TemplateFeed})
	if err != nil {
		t.Fatalf("ScaffoldProjectWithOptions(feed) error = %v", err)
	}
	for _, rel := range []string{"README.md", "go.mod", "assets.go", "shared/feed.go", "ui/app.go", "cmd/client/main.go", "cmd/server/main.go", "scripts/001_feed.sql", "dist/.gitkeep"} {
		if _, err := os.Stat(filepath.Join(result.ProjectDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected generated file %q: %v", rel, err)
		}
	}
	mod, err := os.ReadFile(filepath.Join(result.ProjectDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"go 1.28rc1", "GoWebFrameWerks " + FrameworkModuleVersion, "GoWebFrameWidgets " + feedWidgetsVersion, "GoWebFrameWire " + feedWireVersion, "GoWebFrameWire/providers/sql " + feedSQLVersion} {
		if !strings.Contains(string(mod), want) {
			t.Errorf("generated go.mod missing %q:\n%s", want, mod)
		}
	}
	if strings.Contains(string(mod), "replace ") {
		t.Fatalf("generated go.mod unexpectedly contains a local replacement:\n%s", mod)
	}
	for _, rel := range result.Files {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		cmd := exec.Command("gofmt", "-l", filepath.Join(result.ProjectDir, filepath.FromSlash(rel)))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gofmt -l %s failed: %v\n%s", rel, err, strings.TrimSpace(string(output)))
		} else if len(output) != 0 {
			diff, _ := exec.Command("gofmt", "-d", filepath.Join(result.ProjectDir, filepath.FromSlash(rel))).CombinedOutput()
			t.Fatalf("generated Go file %s is not gofmt-clean:\n%s", rel, diff)
		}
	}

	// The scaffold must point at the released version. Until this release is
	// published, add a test-only replacement so the generated app can still be
	// compiled against this checkout.
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not locate scaffold test source")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(source), "..", "..", "..", ".."))
	testMod := string(mod) + "\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot) + "\n"
	if err := os.WriteFile(filepath.Join(result.ProjectDir, "go.mod"), []byte(testMod), 0o644); err != nil {
		t.Fatal(err)
	}

	goCmd := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = result.ProjectDir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %s failed: %v\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
		}
	}
	goCmd("mod", "tidy")
	// Tidy must keep the published pins. A rewritten requirement means the
	// generated app would depend on a revision that no release names.
	tidied, err := os.ReadFile(filepath.Join(result.ProjectDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GoWebFrameWire " + feedWireVersion + "\n", "GoWebFrameWire/providers/sql " + feedSQLVersion + "\n"} {
		if !strings.Contains(string(tidied), want) {
			t.Errorf("go mod tidy rewrote the feed pin; go.mod lacks %q:\n%s", want, tidied)
		}
	}
	goCmd("build", "./...")
	cmd := exec.Command("go", "build", "-o", filepath.Join(t.TempDir(), "feed.wasm"), "./cmd/client")
	cmd.Dir = result.ProjectDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOOS=js", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GOOS=js GOARCH=wasm go build ./cmd/client failed: %v\n%s", err, strings.TrimSpace(string(output)))
	}
	vet, err := RunVet(result.ProjectDir)
	if err != nil {
		t.Fatalf("RunVet(feed) error = %v", err)
	}
	for _, diagnostic := range vet.Diagnostics {
		if diagnostic.Severity == "error" {
			t.Errorf("generated feed vet error: %+v", diagnostic)
		}
	}
}
