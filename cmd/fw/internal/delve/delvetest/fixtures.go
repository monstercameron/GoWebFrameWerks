package delvetest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// BugAppSource is a one-component app whose click handler computes the wrong
// value: bump adds 2 where the label promises +1. The break marker comment
// sits on the line a debugger should stop at, after the wrong value is
// computed and before it is shown.
const BugAppSource = `// Package bugapp is a counter whose +1 button adds 2.
package bugapp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bump returns the count after one click.
func bump(n int) int { return n + 2 }

// NewApp builds the app.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		return h.Main(
			h.P(h.TestID("count"), h.TextInt(count.Get)),
			h.Button(h.TestID("inc"), h.Type("button"), h.Click(func() {
				before := count.Peek()
				next := bump(before)
				count.Set(next) // break here
			}), h.T("+1")),
		)
	})
	return app.New(mux)
}
`

// BugReplayJSON is a recording of one click on the +1 button.
const BugReplayJSON = `{"formatVersion":1,"initialURL":"/","steps":[{"seq":1,"offsetMs":10,"kind":"click","selector":"testid:inc"}]}
`

// RepoRoot returns the directory of the GoWebFrameWerks root module, found by
// walking up from this source file.
func RepoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the delvetest source file")
	}
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.HasPrefix(string(raw), "module github.com/monstercameron/GoWebFrameWerks\n") {
			return dir
		}
		if parent := filepath.Dir(dir); parent == dir {
			t.Fatal("the GoWebFrameWerks root module was not found above " + file)
		}
	}
}

// BugApp is a module on disk made by WriteBugApp.
type BugApp struct {
	// Dir is the module root, the project directory for fw.
	Dir string
	// Replay is the absolute path of bug.fwreplay.json.
	Replay string
	// BreakLine is the line of bugapp.go carrying the break marker.
	BreakLine int
}

// WriteBugApp writes the bugapp module, wired to the repository's framework
// through a replace directive, and a replay file clicking its button.
func WriteBugApp(t testing.TB) BugApp {
	t.Helper()
	dir := t.TempDir()
	root := filepath.ToSlash(RepoRoot(t))
	files := map[string]string{
		"go.mod":            "module example.com/bugapp\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => " + root + "\n",
		"bugapp.go":         BugAppSource,
		"bug.fwreplay.json": BugReplayJSON,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	line := 0
	for i, l := range strings.Split(BugAppSource, "\n") {
		if strings.Contains(l, "// break here") {
			line = i + 1
		}
	}
	return BugApp{Dir: dir, Replay: filepath.Join(dir, "bug.fwreplay.json"), BreakLine: line}
}
