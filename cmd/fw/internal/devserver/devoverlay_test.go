package devserver

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// readOverlay decodes the overlay file writeDevOverlay wrote.
func readOverlay(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var o struct {
		Replace map[string]string `json:"Replace"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		t.Fatalf("overlay is not JSON: %v", err)
	}
	return o.Replace
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDevOverlayMapsOutDirToDevBuild covers the outDir forms an app can use:
// the default, ./dist, a nested dir, an absolute dir with a space, and a dist
// that does not exist yet. The release file is hidden, the dev file replaces
// the path, and the placeholder keeps the embed non-empty.
func TestDevOverlayMapsOutDirToDevBuild(t *testing.T) {
	cases := []struct {
		name   string
		outDir func(project string) string
		want   string // the outDir the overlay must map, under project
	}{
		{"default", func(string) string { return "" }, "dist"},
		{"dot dist", func(string) string { return "./dist" }, "dist"},
		{"nested", func(string) string { return "out/web" }, "out/web"},
		{"absolute with space", func(project string) string { return filepath.Join(project, "my out") }, "my out"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			writeFiles(t, project, map[string]string{
				".fw/dev/app.bbbbbbbbbbbb.wasm": "dev",
				".fw/dev/fw-manifest.json":      "{}",
			})
			dist := filepath.Join(project, filepath.FromSlash(tc.want))
			writeFiles(t, dist, map[string]string{"app.aaaaaaaaaaaa.wasm": "release", "old.txt": "x"})

			overlay, err := writeDevOverlay(project, tc.outDir(project))
			if err != nil {
				t.Fatalf("writeDevOverlay: %v", err)
			}
			got := readOverlay(t, overlay)
			if got[filepath.Join(dist, "app.aaaaaaaaaaaa.wasm")] != "" || got[filepath.Join(dist, "old.txt")] != "" {
				t.Errorf("release files are not hidden: %v", got)
			}
			if got[filepath.Join(dist, "app.bbbbbbbbbbbb.wasm")] != filepath.Join(project, ".fw", "dev", "app.bbbbbbbbbbbb.wasm") {
				t.Errorf("dev wasm not mapped into outDir: %v", got)
			}
			if got[filepath.Join(dist, devOverlayPlaceholder)] == "" {
				t.Errorf("no placeholder keeps the embed non-empty: %v", got)
			}
			for path := range got {
				if !strings.HasPrefix(path, dist+string(filepath.Separator)) {
					t.Errorf("overlay touches %s, outside outDir %s", path, dist)
				}
			}
		})
	}
}

// TestDevOverlayServerEmbedsDevBuildAndLeavesDistAlone builds a server that
// embeds app.outDir through the overlay and checks that it serves the dev build,
// while the release dist keeps its bytes.
func TestDevOverlayServerEmbedsDevBuildAndLeavesDistAlone(t *testing.T) {
	project := t.TempDir()
	writeFiles(t, project, map[string]string{
		"go.mod":                        "module overlayapp\n\ngo 1.25.0\n",
		"assets.go":                     "package assets\n\nimport (\n\t\"embed\"\n\t\"io/fs\"\n)\n\n//go:embed all:dist\nvar distEmbed embed.FS\n\n// Dist returns the embedded dist.\nfunc Dist() fs.FS { return distEmbed }\n",
		"server/main.go":                "package main\n\nimport (\n\t\"fmt\"\n\t\"io/fs\"\n\n\t\"overlayapp\"\n)\n\nfunc main() {\n\tfs.WalkDir(assets.Dist(), \".\", func(p string, d fs.DirEntry, err error) error {\n\t\tif err == nil && !d.IsDir() {\n\t\t\tfmt.Println(p)\n\t\t}\n\t\treturn nil\n\t})\n}\n",
		"dist/app.aaaaaaaaaaaa.wasm":    "release wasm",
		"dist/fw-manifest.json":         "release manifest",
		".fw/dev/app.bbbbbbbbbbbb.wasm": "dev wasm",
		".fw/dev/fw-manifest.json":      "dev manifest",
	})
	before := snapshotTree(t, filepath.Join(project, "dist"))

	overlay, err := writeDevOverlay(project, "")
	if err != nil {
		t.Fatalf("writeDevOverlay: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "server")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-overlay="+overlay, "-o", bin, "./server")
	build.Dir = project
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build with overlay: %v\n%s", err, out)
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("run server: %v\n%s", err, out)
	}
	listing := string(out)
	if !strings.Contains(listing, "app.bbbbbbbbbbbb.wasm") || strings.Contains(listing, "app.aaaaaaaaaaaa.wasm") {
		t.Errorf("server embeds %q, want the dev build and not the release", listing)
	}

	after := snapshotTree(t, filepath.Join(project, "dist"))
	if len(before) != len(after) {
		t.Fatalf("dist changed: before %v after %v", before, after)
	}
	for name, body := range before {
		if after[name] != body {
			t.Errorf("dist file %s changed", name)
		}
	}
}

// snapshotTree maps each regular file under root, by relative name, to its body.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := walkRegularFiles(root, func(path, rel string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[rel] = string(raw)
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
