package devserver

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// watchPaths names the project directories with a special meaning to the
// watcher, slash-separated and relative to the project root.
type watchPaths struct {
	// outDir is app.outDir. Builds write it, so it is never watched.
	outDir string
	// publicDir is app.publicDir. fw dev serves it from disk, so a stylesheet in
	// it needs no build even when the app embeds it.
	publicDir string
	// picturesDir holds the source pictures of the images build, or is empty.
	picturesDir string
}

// watchTree knows which directories are watched, which files are in them, and
// which files the app embeds. Only watchCoordinator.Run uses it.
type watchTree struct {
	root    string
	paths   watchPaths
	add     func(dir string) error // starts watching a directory
	remove  func(dir string)       // stops watching a directory
	onError func(error)            // called when a directory cannot be watched

	embeds  embedIndex
	dirs    map[string]bool // watched directories
	files   map[string]bool // files seen in watched directories
	skipped map[string]bool // directories left out by name
}

func newWatchTree(root string, paths watchPaths, add func(string) error, remove func(string), onError func(error)) *watchTree {
	return &watchTree{
		root: root, paths: paths, add: add, remove: remove, onError: onError,
		embeds:  embedIndex{},
		dirs:    map[string]bool{},
		files:   map[string]bool{},
		skipped: map[string]bool{},
	}
}

// ownPath reports whether rel is, or lies below, a directory that fw or git
// writes. Watching one would make every build start the next.
func (t *watchTree) ownPath(rel string) bool {
	for e := range strings.SplitSeq(rel, "/") {
		if e == ".git" || e == ".fw" {
			return true
		}
	}
	return isBelow(rel, t.paths.outDir)
}

// inSkippedArea reports whether rel is, or lies below, a directory whose name
// marks it as dependencies or build output. Such a tree can be huge, so only the
// parts of it that the app embeds are watched.
func inSkippedArea(rel string) bool {
	for e := range strings.SplitSeq(rel, "/") {
		if e == "dist" || e == "node_modules" || e == "vendor" {
			return true
		}
	}
	return false
}

// isBelow reports whether rel is dir or lies below it. An empty dir holds nothing.
func isBelow(rel, dir string) bool {
	return dir != "" && (rel == dir || strings.HasPrefix(rel, dir+"/"))
}

// projectWatchPaths reads the watcher's paths from the project's configuration.
func projectWatchPaths(projectDir string, cfg config.Config) watchPaths {
	rel := func(dir string) string {
		if dir == "" {
			return ""
		}
		dir = filepath.Clean(filepath.FromSlash(dir))
		if filepath.IsAbs(dir) {
			dir = filepath.FromSlash(relativeWatchPath(projectDir, dir))
		}
		if dir == "." {
			return "" // the project itself has no special meaning
		}
		return filepath.ToSlash(dir)
	}
	out := cfg.App.OutDir
	if out == "" {
		out = "dist"
	}
	paths := watchPaths{outDir: rel(out), publicDir: rel(cfg.App.PublicDir)}
	if cfg.Images != nil {
		paths.picturesDir = rel(filepath.Join(cfg.App.PublicDir, cfg.Images.Dir))
	}
	return paths
}

// addTree watches dir and everything below it, and returns the files it found
// there. A directory is watched before it is listed, so a file that appears
// meanwhile is either listed or reported.
func (t *watchTree) addTree(dir string) []string {
	var found []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // it vanished or cannot be read; the rest is still watched
		}
		rel := relativeWatchPath(t.root, p)
		if !d.IsDir() {
			t.files[rel] = true
			t.index(rel)
			found = append(found, rel)
			return nil
		}
		if rel != "." {
			if t.ownPath(rel) {
				return filepath.SkipDir
			}
			if inSkippedArea(rel) && !t.embeds.reaches(rel) {
				t.skipped[rel] = true
				return filepath.SkipDir
			}
			delete(t.skipped, rel)
			t.dirs[rel] = true
		}
		if err := t.add(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.onError(err)
		}
		return nil
	})
	return append(found, t.addEmbeddedSkips()...)
}

// addEmbeddedSkips watches the directories that were left out by name but that
// a //go:embed pattern found since then reaches.
func (t *watchTree) addEmbeddedSkips() []string {
	for rel := range t.skipped {
		if t.embeds.reaches(rel) {
			delete(t.skipped, rel)
			// addTree comes back here, so the map is not ranged over any further.
			return t.addTree(filepath.Join(t.root, filepath.FromSlash(rel)))
		}
	}
	return nil
}

// index reads the //go:embed patterns of rel when it is a Go file of the app.
func (t *watchTree) index(rel string) bool {
	if path.Ext(rel) != ".go" || inSkippedArea(rel) {
		return false
	}
	src, err := os.ReadFile(filepath.Join(t.root, filepath.FromSlash(rel)))
	if err != nil {
		delete(t.embeds, rel)
		return false
	}
	return t.embeds.set(rel, src)
}

// apply records ev and returns the files it touched. A new directory stands for
// the files already in it, and one that went away for the files it had: they may
// get no event of their own.
func (t *watchTree) apply(ev fsnotify.Event) []string {
	rel := relativeWatchPath(t.root, ev.Name)
	if rel == "." || t.ownPath(rel) {
		return nil
	}
	if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
		return t.forget(rel)
	}
	if ev.Has(fsnotify.Create) {
		if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() {
			return t.addTree(ev.Name)
		}
	}
	if t.dirs[rel] || t.skipped[rel] {
		return nil // a directory's own time stamp or mode changed
	}
	t.files[rel] = true
	if t.index(rel) {
		t.addEmbeddedSkips()
	}
	return []string{rel}
}

// forget drops rel, a file or a directory with all it held.
func (t *watchTree) forget(rel string) []string {
	if !t.dirs[rel] {
		wasSkipped := t.skipped[rel]
		delete(t.skipped, rel)
		delete(t.files, rel)
		delete(t.embeds, rel)
		if wasSkipped {
			return nil
		}
		return []string{rel}
	}
	var gone []string
	for f := range t.files {
		if isBelow(f, rel) {
			gone = append(gone, f)
			delete(t.files, f)
			delete(t.embeds, f)
		}
	}
	for d := range t.dirs {
		if isBelow(d, rel) {
			delete(t.dirs, d)
			// A renamed directory would keep reporting under its old name.
			t.remove(filepath.Join(t.root, filepath.FromSlash(d)))
		}
	}
	for d := range t.skipped {
		if isBelow(d, rel) {
			delete(t.skipped, d)
		}
	}
	return gone
}

// change says what an edit to one file calls for.
type change int

const (
	changeNone    change = iota
	changeOnRetry        // nothing, unless the last build failed
	changeCSS            // reload the stylesheets; also a retry after a failed build
	changeBuild          // build
)

// classify returns what a change to the file rel calls for.
func (t *watchTree) classify(rel string) change {
	base := path.Base(rel)
	if strings.HasPrefix(base, ".fw-") {
		return changeNone // a temporary file fw is about to rename
	}
	embedded := t.embeds.matches(rel)
	switch {
	case inSkippedArea(rel) && !embedded:
		return changeNone
	case strings.EqualFold(path.Ext(rel), ".css"):
		if embedded && !isBelow(rel, t.paths.publicDir) {
			return changeBuild // the running server holds the old text
		}
		return changeCSS
	case embedded || isWatchedFile(rel):
		return changeBuild
	case isBelow(rel, t.paths.picturesDir):
		return changeOnRetry
	}
	return changeNone
}

// isWatchedFile reports whether a build reads the file because of its name.
func isWatchedFile(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".go", ".html", ".s", ".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".syso":
		return true
	}
	switch path.Base(rel) {
	case "fw.json", "go.mod", "go.sum", "go.work":
		return true
	}
	return false
}
