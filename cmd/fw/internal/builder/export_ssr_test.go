package builder

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

func writeSSR(t *testing.T, out string, files map[string]string) (*ssrExport, error) {
	t.Helper()
	e := &ssrExport{opts: ExportOptions{OutDir: out}, files: map[string][]byte{}, pages: map[string]prerenderedEntry{}}
	for name, body := range files {
		if err := e.add(name, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	return e, e.write(prerenderInfo{Build: "b1", Assets: []string{"app.wasm"}})
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSSRExportWriteSiblingsAndDeterminism(t *testing.T) {
	page := strings.Repeat("<p>hello</p>", 100)
	files := map[string]string{"index.html": page, "es/index.html": page, "logo.png": "png"}
	a, b := t.TempDir(), t.TempDir()
	for _, dir := range []string{a, b} {
		if _, err := writeSSR(t, dir, files); err != nil {
			t.Fatal(err)
		}
	}
	got := readTree(t, a)
	other := readTree(t, b)
	if len(got) != len(other) {
		t.Fatalf("got %d files, want %d", len(other), len(got))
	}
	for name, body := range got {
		if other[name] != body {
			t.Errorf("%s differs between two exports of the same input", name)
		}
	}
	gz, err := gzip.NewReader(strings.NewReader(got["index.html.gz"]))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(gz)
	if err != nil || string(plain) != page {
		t.Errorf("gzip sibling: got %d bytes, err %v", len(plain), err)
	}
	plain, err = io.ReadAll(brotli.NewReader(strings.NewReader(got["es/index.html.br"])))
	if err != nil || string(plain) != page {
		t.Errorf("brotli sibling: got %d bytes, err %v", len(plain), err)
	}
	if _, ok := got["logo.png.br"]; ok {
		t.Error("got a sibling of a binary image, want none")
	}
}

func TestSSRExportPrunesOnlyItsOwnFiles(t *testing.T) {
	out := t.TempDir()
	if _, err := writeSSR(t, out, map[string]string{"index.html": "1", "old/index.html": "old", "edited.txt": "made"}); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"keep.txt": "user", "old/notes.md": "user", "edited.txt": "changed by the user"} {
		if err := os.WriteFile(filepath.Join(out, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e, err := writeSSR(t, out, map[string]string{"index.html": "2"})
	if err != nil {
		t.Fatal(err)
	}
	got := readTree(t, out)
	names := make([]string, 0, len(got))
	for n := range got {
		names = append(names, n)
	}
	slices.Sort(names)
	want := []string{"edited.txt", "fw-prerender.json", "index.html", "index.html.br", "index.html.gz", "keep.txt", "old/notes.md"}
	if !slices.Equal(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
	if got["index.html"] != "2" {
		t.Errorf("got index.html %q, want the new export", got["index.html"])
	}
	if len(e.res.Warnings) == 0 {
		t.Error("got no warning for the edited file that was kept")
	}
}

func TestSSRExportRefusesForeignFilesAndSymlinks(t *testing.T) {
	t.Run("existing file", func(t *testing.T) {
		out := t.TempDir()
		if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := writeSSR(t, out, map[string]string{"a/index.html": "x", "index.html": "x"})
		if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
			t.Fatalf("got %v, want a refusal", err)
		}
		if got := readTree(t, out); len(got) != 1 || got["index.html"] != "mine" {
			t.Errorf("got %v, want the directory unchanged", got)
		}
	})
	for _, tc := range []struct{ name, link, target string }{
		{"symlinked directory inside", "es", "other"},
		{"symlinked directory outside", "es", "OUTSIDE"},
		{"symlinked file", "index.html", "OUTSIDE/victim"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, outside := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(out, "other"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(outside, "victim"), []byte("v"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(strings.Replace(tc.target, "OUTSIDE", outside, 1), filepath.Join(out, tc.link)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			_, err := writeSSR(t, out, map[string]string{"index.html": "x", "es/index.html": "x"})
			if err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("got %v, want a symlink refusal", err)
			}
			if got := readTree(t, outside); len(got) != 1 || got["victim"] != "v" {
				t.Errorf("outside directory changed: %v", got)
			}
		})
	}
}

func TestSSRExportPageFile(t *testing.T) {
	for path, want := range map[string]string{"/": "index.html", "/es": "es/index.html", "/a/b": "a/b/index.html"} {
		if got, err := pageFile(path); err != nil || got != want {
			t.Errorf("pageFile(%q) got %q, %v, want %q", path, got, err, want)
		}
	}
	for _, path := range []string{"", "a", "/../x", "/a/../../x", "/.env", "/_fw/assets", "/a//b", `/a\b`, "/a?b", "//x"} {
		if got, err := pageFile(path); err == nil {
			t.Errorf("pageFile(%q) got %q, want an error", path, got)
		}
	}
}

func TestExportStaticNeedsSSR(t *testing.T) {
	_, err := Export(ExportOptions{Target: "static", OutDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "--ssr") {
		t.Errorf("got %v, want a hint to add --ssr", err)
	}
	_, err = Export(ExportOptions{Target: "nginx", OutDir: t.TempDir(), SSR: true})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("--target static")) {
		t.Errorf("got %v, want --target static", err)
	}
}
