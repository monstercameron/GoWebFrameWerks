package tools

import (
	"go/token"
	"go/version"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeTypedFixture writes a project whose go.mod replaces the framework with
// this checkout, so the type checker can resolve framework imports. The
// checkout root is derived from the test's working directory.
func writeTypedFixture(t *testing.T, src string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve checkout root: %v", err)
	}
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => "+filepath.ToSlash(root)+"\n")
	writeTestFile(t, filepath.Join(dir, "main.go"), src)
	return dir
}

// TestUpdateTypedReceiversDecideRules guards issue #32 item 2: with type
// information, a method on an application type that shares a framework
// method's name is left alone, and a framework call is rewritten.
func TestUpdateTypedReceiversDecideRules(t *testing.T) {
	src := `package main

import (
	_ "github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// Book has its own Progress method; anim's Progress does not apply to it.
type Book struct{ pages int }

func (b *Book) Progress() int { return b.pages }

func progress(b *Book) int { return b.Progress() }

func view(f *validate.TypedField[string, string]) h.Node { return h.TextOf(f.Error()) }
`
	dir := writeTypedFixture(t, src)
	res, err := UpdateProject(dir, UpdateOptions{})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	for _, h := range res.Hints {
		if strings.Contains(h.Symbol, "Progress") {
			t.Errorf("application method got a framework hint: %+v", h)
		}
	}
	if len(res.UntypedFiles) != 0 {
		t.Fatalf("typed fixture fell back to name matching: %v", res.UntypedFiles)
	}
	got, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	if !strings.Contains(string(got), "h.Text(f.Error)") {
		t.Fatalf("framework call was not rewritten:\n%s", got)
	}
	if !strings.Contains(string(got), "b.Progress()") {
		t.Fatalf("application method was rewritten:\n%s", got)
	}
}

// TestUpdateTypedFwexpMapRename covers item 3: Signal.Map and Memo.Map become
// View under the fwexp build tag, and only for rx receivers.
func TestUpdateTypedFwexpMapRename(t *testing.T) {
	tests := []struct {
		name string
		tags []string
		want string
	}{
		{name: "fwexp renames Map to View", tags: []string{"fwexp"}, want: "s.View(strconv.Itoa)"},
		{name: "without fwexp the call is kept", tags: nil, want: "s.Map(strconv.Itoa)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.tags) > 0 && version.Compare(version.Lang(runtime.Version()), "go1.27") < 0 && !strings.Contains(runtime.Version(), "devel") {
				t.Skipf("View needs generic methods in rx (Go 1.27+); running %s", runtime.Version())
			}
			src := `package main

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func label(s *rx.Signal[int]) rx.Getter[string] { return s.Map(strconv.Itoa) }
`
			dir := writeTypedFixture(t, src)
			if _, err := UpdateProject(dir, UpdateOptions{BuildTags: tc.tags}); err != nil {
				t.Fatalf("UpdateProject: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Fatalf("read main.go: %v", err)
			}
			if !strings.Contains(string(got), tc.want) {
				t.Fatalf("got %q missing, want it:\n%s", tc.want, got)
			}
		})
	}
}

// TestUpdateUntypedFallbackIsReported checks that a project whose framework
// cannot be resolved still migrates by name, and that the result says so.
func TestUpdateUntypedFallbackIsReported(t *testing.T) {
	src := `package main

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func f(f *validate.TypedField[string, string]) h.Node { return h.TextOf(f.Error()) }
`
	res, got, _ := updateV16Run(t, src, false)
	if len(res.UntypedFiles) != 1 || res.UntypedFiles[0] != "main.go" {
		t.Fatalf("UntypedFiles = %v, want [main.go]", res.UntypedFiles)
	}
	if !strings.Contains(got, "h.Text(f.Error)") {
		t.Fatalf("name-based fallback lost the rewrite:\n%s", got)
	}
}

// TestRevertIntroducedErrors covers item 4: a rewrite that adds a compile
// error is reverted and reported, and an error the file already had is not
// blamed on the rewrite.
func TestRevertIntroducedErrors(t *testing.T) {
	tests := []struct {
		name     string
		before   string
		after    string
		reverted bool
	}{
		{
			name:     "new undefined name is reverted",
			before:   "package main\n\nfunc f() int { return 1 }\n",
			after:    "package main\n\nfunc f() int { return missing }\n",
			reverted: true,
		},
		{
			name:     "error that was already there is kept",
			before:   "package main\n\nfunc f() int { return missing }\n",
			after:    "package main\n\nfunc f() int { return missing + 0 }\n",
			reverted: false,
		},
		{
			name:     "migration reducing total errors is kept",
			before:   "package main\n\nfunc f() int { return missing + 1 }\nfunc g() { gone(); vanished() }\n",
			after:    "package main\n\nfunc f() int { return missing + 1 }\nfunc g() { newName() }\n",
			reverted: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "main.go")
			writeTestFile(t, path, tc.before)
			fset := token.NewFileSet()
			s := &updateSource{abs: path, rel: "main.go", dir: dir, src: []byte(tc.before)}
			if err := parseUpdateSource(fset, s, s.src); err != nil {
				t.Fatalf("parse before: %v", err)
			}
			before := checkUpdateSources(fset, []*updateSource{s}, nil)

			s.changed = true
			s.out = []byte(tc.after)
			s.edits = []UpdateEdit{{File: "main.go", Rule: updateV16Rule}}
			ut := &updateTypes{untyped: map[string]bool{}}
			if err := revertIntroducedErrors([]*updateSource{s}, before, nil, ut); err != nil {
				t.Fatalf("revertIntroducedErrors: %v", err)
			}
			if s.reverted != tc.reverted {
				t.Fatalf("reverted = %v, want %v", s.reverted, tc.reverted)
			}
			if tc.reverted {
				if len(s.edits) != 0 || len(s.hints) == 0 || s.hints[0].Rule != updateTypeCheckRule {
					t.Fatalf("reverted file lacks its edit drop or diagnostic: edits=%v hints=%v", s.edits, s.hints)
				}
			}
		})
	}
}
