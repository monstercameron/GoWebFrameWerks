package devserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestEmbedPatterns(t *testing.T) {
	src := "package p\n\n//go:embed a/*.json b.txt\r\n//go:embed \"with space.txt\" `raw*`\nvar X embed.FS\n" +
		"var (\n\t//go:embed all:dist\n\tY embed.FS\n)\n//go:embedded no\n// go:embed no\nfunc broken( {\n"
	want := []string{"a/*.json", "b.txt", "with space.txt", "raw*", "all:dist"}
	if got := embedPatterns(src); !slices.Equal(got, want) {
		t.Errorf("embedPatterns = %q, want %q", got, want)
	}
}

func TestEmbedIndexMatches(t *testing.T) {
	x := embedIndex{}
	x.set("content/content.go", []byte("//go:embed data/*.json tree\n"))
	x.set("root.go", []byte("//go:embed all:hidden top.txt\n"))
	x.set("a[1]/x.go", []byte("//go:embed f.txt\n"))
	x.set("content/content_test.go", []byte("//go:embed testonly.txt\n"))
	cases := []struct {
		file string
		want bool
	}{
		{"content/data/a.json", true},
		{"content/data/.a.json", true}, // * matches a leading dot, as in go:embed
		{"content/data/a.txt", false},
		{"content/data/sub/a.json", false},
		{"data/a.json", false},
		{"content/tree/deep/er/f.bin", true},
		{"content/tree/.keep", false},
		{"content/tree/_x/f", false},
		{"hidden/.keep", true},
		{"hidden/_x/.f", true},
		{"top.txt", true},
		{"sub/top.txt", false},
		{"a[1]/f.txt", true},
		{"a1/f.txt", false},
		{"content/testonly.txt", false},
	}
	for _, tc := range cases {
		if got := x.matches(tc.file); got != tc.want {
			t.Errorf("matches(%q) = %v, want %v", tc.file, got, tc.want)
		}
	}
	if !x.reaches("content") || !x.reaches("content/data") || !x.reaches("content/tree/deep") {
		t.Error("reaches is false for a directory that holds embedded files")
	}
	if x.reaches("content/tree/.git") || x.reaches("node_modules") {
		t.Error("reaches is true for a directory no pattern can enter")
	}
}

// writeTree writes files, by slash-separated path, below root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWatchTreeDirectories(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"assets.go":                            "package a\n//go:embed all:build all:dist\n",
		"ui/ui.go":                             "package ui\n//go:embed all:dist/x\n",
		"build/fw-manifest.json":               "{}",
		".fw/dev/app.wasm":                     "x",
		".git/HEAD":                            "x",
		"dist/kept.txt":                        "x",
		"ui/dist/x/a.js":                       "x",
		"ui/dist/y/a.js":                       "x",
		"web/web.go":                           "package web\n//go:embed node_modules/htmx/dist/htmx.js\n",
		"web/node_modules/htmx/dist/htmx.js":   "x",
		"web/node_modules/react/index.js":      "x",
		"web/node_modules/htmx/lib/deeper/a.c": "x",
	})
	cfg := config.Default()
	cfg.App.OutDir = "./build"
	var watched []string
	tree := newWatchTree(root, projectWatchPaths(root, cfg),
		func(dir string) error { watched = append(watched, relativeWatchPath(root, dir)); return nil },
		func(string) {}, func(err error) { t.Error(err) })
	tree.addTree(root)
	slices.Sort(watched)
	want := []string{".", "dist", "ui", "ui/dist", "ui/dist/x", "web", "web/node_modules", "web/node_modules/htmx", "web/node_modules/htmx/dist"}
	if !slices.Equal(watched, want) {
		t.Errorf("watched directories = %q\nwant %q", watched, want)
	}
}

func TestWatchTreeClassify(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.App.PublicDir = "./public"
	cfg.Images = &config.ImagesConfig{Dir: "photos"}
	tree := newWatchTree(root, projectWatchPaths(root, cfg), nil, nil, nil)
	tree.embeds.set("app.go", []byte("//go:embed public styles data/*.json node_modules/x.js all:dist\n"))
	cases := []struct {
		file string
		want change
	}{
		{"ui/app.go", changeBuild},
		{"index.html", changeBuild},
		{"fw.json", changeBuild},
		{"go.mod", changeBuild},
		{"go.sum", changeBuild},
		{"cmd/server/asm.s", changeBuild},
		{"data/a.json", changeBuild},
		{"data/a.txt", changeNone},
		{"notes.txt", changeNone},
		{"public/logo.svg", changeBuild},
		{"public/app.css", changeCSS},
		{"other/app.css", changeCSS},
		{"styles/app.CSS", changeBuild},
		{"node_modules/x.js", changeBuild},
		{"node_modules/y.go", changeNone},
		{"data/.fw-tmp-1.json", changeNone},
	}
	for _, tc := range cases {
		if got := tree.classify(tc.file); got != tc.want {
			t.Errorf("classify(%q) = %v, want %v", tc.file, got, tc.want)
		}
	}
	tree.embeds = embedIndex{}
	if got := tree.classify("public/photos/a.jpg"); got != changeOnRetry {
		t.Errorf("classify of a source picture = %v, want changeOnRetry", got)
	}
	if got := tree.classify("public/logo.svg"); got != changeNone {
		t.Errorf("classify of an unused public file = %v, want changeNone", got)
	}
}

// watchFixture runs a watcher over a project and reports its builds.
type watchFixture struct {
	t      *testing.T
	root   string
	wc     *watchCoordinator
	builds chan struct{}
}

func startWatchFixture(t *testing.T, files map[string]string) *watchFixture {
	t.Helper()
	f := &watchFixture{t: t, root: t.TempDir(), builds: make(chan struct{}, 64)}
	writeTree(t, f.root, files)
	f.wc = newWatchCoordinator(f.root, 20, func(context.Context) { f.builds <- struct{}{} })
	f.wc.paths = projectWatchPaths(f.root, config.Default())
	f.wc.onWatchError = func(err error) { t.Errorf("watch error: %v", err) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.wc.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	select {
	case <-f.wc.ready:
	case <-time.After(time.Minute):
		t.Fatal("the watcher never became ready")
	}
	return f
}

// wantBuild waits for a build and then for the edits' last events to settle.
func (f *watchFixture) wantBuild(what string) {
	f.t.Helper()
	select {
	case <-f.builds:
	case <-time.After(time.Minute):
		f.t.Fatalf("no build after %s", what)
	}
	for !holdsFor(200*time.Millisecond, 10*time.Millisecond, func() bool { return len(f.builds) == 0 }) {
		<-f.builds
	}
}

func (f *watchFixture) wantNoBuild(what string) {
	f.t.Helper()
	if !holdsFor(300*time.Millisecond, 10*time.Millisecond, func() bool { return len(f.builds) == 0 }) {
		f.t.Fatalf("a build started after %s", what)
	}
}

// TestWatcherBuildsForEmbeddedFiles is issue #214: a file that only a go:embed
// pattern names starts a build, also when the pattern matched nothing before.
func TestWatcherBuildsForEmbeddedFiles(t *testing.T) {
	f := startWatchFixture(t, map[string]string{
		"assets.go":          "package a\n//go:embed all:dist\n",
		"content/content.go": "package content\n//go:embed data/*.json\n",
		"tree/tree.go":       "package tree\n//go:embed all:files\n",
	})
	write := func(name string) {
		t.Helper()
		writeTree(t, f.root, map[string]string{name: "{}"})
	}

	write("content/data/a.json") // creates the directory as well
	f.wantBuild("adding the first embedded file in a new directory")
	write("tree/files/deep/er/.hidden")
	f.wantBuild("adding a hidden file an all: pattern names")
	write("content/late/x.txt")
	f.wantNoBuild("adding a file nothing embeds")
	write("content/content.go")
	writeTree(t, f.root, map[string]string{"content/content.go": "package content\n//go:embed data/*.json late\n"})
	f.wantBuild("adding a pattern")
	write("content/late/y.txt")
	f.wantBuild("adding a file for the new pattern")

	// A directory that is moved in or out takes its files with it.
	outside := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(filepath.Join(f.root, "content", "late"), outside); err != nil {
		t.Skipf("this system does not rename a watched directory: %v", err)
	}
	f.wantBuild("moving an embedded directory away")
	if err := os.Rename(outside, filepath.Join(f.root, "content", "late")); err != nil {
		t.Fatal(err)
	}
	f.wantBuild("moving an embedded directory in")
}

// TestWatcherIgnoresOwnOutput guards against a rebuild loop: the directories fw
// writes start no build, although the app embeds all:dist.
func TestWatcherIgnoresOwnOutput(t *testing.T) {
	f := startWatchFixture(t, map[string]string{
		"assets.go":     "package a\n//go:embed all:dist\n//go:embed *\n",
		"dist/.gitkeep": "",
	})
	f.wc.BuildFinished(true)
	writeTree(t, f.root, map[string]string{
		"dist/app.1.wasm":       "x",
		"dist/images/a.css":     "x",
		".fw/dev/loader.js":     "x",
		".fw/dev-overlay.json":  "{}",
		".git/index":            "x",
		".fw-tmp-1":             "x",
		".fw/islands_gen/i.go":  "package main\n",
		"dist/fw-manifest.json": "{}",
	})
	f.wantNoBuild("writes to fw's own output")
	writeTree(t, f.root, map[string]string{"x.txt": "x"})
	f.wantBuild("a write to an embedded file")
}

// TestWatcherRetriesAfterFailure covers changes that need no build while the app
// builds, but can be the fix when it does not.
func TestWatcherRetriesAfterFailure(t *testing.T) {
	f := startWatchFixture(t, map[string]string{"app.go": "package a\n//go:embed public/*.css\n"})
	css := make(chan []string, 16)
	f.wc.SetCSSReloadHandler(func(files []string) { css <- files })
	edit := func(body string) {
		t.Helper()
		writeTree(t, f.root, map[string]string{"public/a.css": body})
	}

	edit("a{}")
	<-css
	f.wantNoBuild("a stylesheet edit while the app builds")

	f.wc.BuildFinished(true) // that edit came while the build ran
	f.wantBuild("a failed build that missed an edit")
	f.wc.BuildFinished(true)
	f.wantNoBuild("a failed build that missed nothing")

	edit("b{}")
	f.wantBuild("a stylesheet edit after a failed build")

	f.wc.BuildFinished(false)
	f.wantNoBuild("a good build")
	edit("c{}")
	f.wantNoBuild("a stylesheet edit after a good build")
}

// TestBuildsDoNotOverlap checks that a new build waits for the one it cancels.
func TestBuildsDoNotOverlap(t *testing.T) {
	entered := make(chan context.Context, 4)
	release := make(chan struct{})
	wc := newWatchCoordinator("", 10, func(ctx context.Context) {
		entered <- ctx
		<-release
	})
	ctx := context.Background()
	wc.startBuild(ctx)
	first := <-entered
	wc.startBuild(ctx)
	<-first.Done()
	if !holdsFor(50*time.Millisecond, 5*time.Millisecond, func() bool { return len(entered) == 0 }) {
		t.Fatal("the second build started while the first one still ran")
	}
	release <- struct{}{}
	<-entered
	release <- struct{}{}
	wc.Wait()
}

func TestWatchTreeReportsUnwatchedDirectory(t *testing.T) {
	root := t.TempDir()
	limit := errors.New("no space left on device")
	var got error
	newWatchTree(root, watchPaths{}, func(string) error { return limit }, nil, func(err error) { got = err }).addTree(root)
	if !errors.Is(got, limit) {
		t.Errorf("reported %v, want %v", got, limit)
	}
}

func TestProjectWatchPaths(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.App.OutDir, cfg.App.PublicDir = "", "."
	if got := projectWatchPaths(root, cfg); got != (watchPaths{outDir: "dist"}) {
		t.Errorf("defaults = %+v", got)
	}
	cfg.App.OutDir = filepath.Join(root, "web", "out")
	cfg.App.PublicDir = strings.Join([]string{".", "static", ""}, "/")
	if got := projectWatchPaths(root, cfg); got != (watchPaths{outDir: "web/out", publicDir: "static"}) {
		t.Errorf("custom = %+v", got)
	}
}
