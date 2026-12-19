package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveModulePath(t *testing.T) {
	tests := []struct {
		name    string
		goMod   string
		subdir  string
		want    string
		wantErr bool
	}{
		{name: "plain module at root", goMod: "module example.com/app\n\ngo 1.25.0\n", want: "example.com/app"},
		{name: "quoted module", goMod: "module \"example.com/quoted\"\n", want: "example.com/quoted"},
		{name: "parenthesised module block", goMod: "module (\n\texample.com/block\n)\n", want: "example.com/block"},
		{name: "comment after directive", goMod: "module example.com/c // project\n", want: "example.com/c"},
		{name: "subdirectory appends offset", goMod: "module example.com/app\n", subdir: "cmd/web", want: "example.com/app/cmd/web"},
		{name: "missing module directive", goMod: "go 1.25.0\n", wantErr: true},
		{name: "empty module path", goMod: "module \"\"\n", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeModpathFile(t, filepath.Join(root, "go.mod"), tc.goMod)
			dir := filepath.Join(root, filepath.FromSlash(tc.subdir))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			got, err := ResolveModulePath(dir)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ResolveModulePath() err = nil, want error; got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveModulePath() err = %v", err)
			}
			if got != tc.want {
				t.Fatalf("ResolveModulePath() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveModulePathNearestGoModWins(t *testing.T) {
	root := t.TempDir()
	writeModpathFile(t, filepath.Join(root, "go.mod"), "module example.com/outer\n")
	nested := filepath.Join(root, "tools")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	writeModpathFile(t, filepath.Join(nested, "go.mod"), "module example.com/outer/tools\n")
	got, err := ResolveModulePath(filepath.Join(nested, "gen"))
	if err != nil {
		t.Fatalf("ResolveModulePath() err = %v", err)
	}
	if want := "example.com/outer/tools/gen"; got != want {
		t.Fatalf("ResolveModulePath() = %q, want %q", got, want)
	}
}

func TestResolveModulePathMissingGoMod(t *testing.T) {
	dir := t.TempDir()
	if _, err := ResolveModulePath(dir); err == nil {
		t.Fatal("ResolveModulePath() err = nil, want missing go.mod error")
	}
}

// TestIslandsEntrypointBuildsForWasm is the end-to-end regression for issue #33:
// the generated entrypoint must import the project's island packages by their
// full module path and compile for js/wasm.
func TestIslandsEntrypointBuildsForWasm(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Wasm fixture; skipped in -short mode")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot, err := filepath.Abs(filepath.Join(wd, "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Skipf("repo root go.mod not found at %s: %v", repoRoot, err)
	}

	root := t.TempDir()
	writeModpathFile(t, filepath.Join(root, "go.mod"), strings.Join([]string{
		"module example.com/islandapp",
		"",
		"go 1.25.0",
		"",
		"require github.com/monstercameron/GoWebFrameWerks v0.0.0",
		"",
		"replace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot),
		"",
	}, "\n"))
	writeModpathFile(t, filepath.Join(root, "islands", "counter.go"), `package islands

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// Counter renders a counter island.
//fw:island name=counter
func Counter(ctx context.Context, props string) h.Node { return nil }
`)

	modPath, err := ResolveModulePath(root)
	if err != nil {
		t.Fatalf("ResolveModulePath() err = %v", err)
	}
	entry := filepath.Join(root, ".fw", "islands_gen", "main.go")
	if _, err := WriteIslandEntrypoint(root, entry, modPath); err != nil {
		t.Fatalf("WriteIslandEntrypoint() err = %v", err)
	}
	src, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"example.com/islandapp/islands"`; !strings.Contains(string(src), want) {
		t.Fatalf("entrypoint does not import %s:\n%s", want, src)
	}

	cmd := exec.Command("go", "build", "-o", filepath.Join(t.TempDir(), "islands.wasm"), "./.fw/islands_gen")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./.fw/islands_gen failed: %v\n%s", err, out)
	}
}

func writeModpathFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
