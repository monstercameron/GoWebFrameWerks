package tools

import (
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keyedListBreaker is a framework call whose rewrite is wrong for its argument
// types: Insert(1.5, 2) on a KeyedList of strings becomes InsertAt(1.5, 2), which
// does not compile.
const keyedListBreaker = `
func fill(l *rx.KeyedList[int, string]) { l.Insert(1.5, 2) }
`

// TestUpdateMidMigrationKeepsCorrectRewrites covers a package that already has
// compile errors: a correct rewrite is kept when the file's total error count
// does not rise, and a rewrite that adds an error is reverted on its own while
// the correct one stays.
func TestUpdateMidMigrationKeepsCorrectRewrites(t *testing.T) {
	const header = `package main

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

var _ rx.Signal[int]

func broken() int { return unrelatedMissing }

func view(f *validate.TypedField[string, string]) h.Node { return h.TextOf(f.Error()) }
`
	tests := []struct {
		name        string
		extra       string
		wantKept    string
		wantAbsent  string
		wantHintFor string // text of the reverted call, "" when nothing is reverted
	}{
		{name: "correct rewrite is kept next to an unrelated error", wantKept: "h.Text(f.Error)", wantAbsent: "h.TextOf"},
		{name: "breaking rewrite is reverted alone", extra: keyedListBreaker, wantKept: "h.Text(f.Error)", wantAbsent: "l.InsertAt", wantHintFor: "InsertAt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeTypedFixture(t, header+tc.extra)
			res, err := UpdateProject(dir, UpdateOptions{})
			if err != nil {
				t.Fatalf("UpdateProject: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Fatalf("read main.go: %v", err)
			}
			if !strings.Contains(string(got), tc.wantKept) || strings.Contains(string(got), tc.wantAbsent) {
				t.Fatalf("rewrite wrong, want %q kept and %q gone:\n%s", tc.wantKept, tc.wantAbsent, got)
			}
			var typecheck []UpdateHint
			for _, h := range res.Hints {
				if h.Rule == updateTypeCheckRule {
					typecheck = append(typecheck, h)
				}
			}
			if tc.wantHintFor == "" {
				if len(typecheck) != 0 {
					t.Fatalf("unexpected %s hints: %+v", updateTypeCheckRule, typecheck)
				}
				return
			}
			if len(typecheck) != 1 {
				t.Fatalf("got %d %s hints, want 1: %+v", len(typecheck), updateTypeCheckRule, typecheck)
			}
			line := 0
			for i, l := range strings.Split(string(got), "\n") {
				if strings.Contains(l, "l.Insert(1.5, 2)") {
					line = i + 1
				}
			}
			if h := typecheck[0]; h.File != "main.go" || h.Line != line || !strings.Contains(h.Message, "InsertAt") {
				t.Fatalf("hint = %+v, want main.go:%d naming the InsertAt error", h, line)
			}
		})
	}
}

// TestUpdateWasmFilesAreTypeChecked covers a _wasm.go file: it gets type
// information (no name-matching fallback), its framework call is rewritten,
// and a rewrite there that adds an error is judged and reverted.
func TestUpdateWasmFilesAreTypeChecked(t *testing.T) {
	const portable = "package main\n\nfunc main() {}\n"
	const wasm = `package main

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

var (
	_ rx.Signal[int]
	_ = js.Global
)

func view(f *validate.TypedField[string, string]) h.Node { return h.TextOf(f.Error()) }
` + keyedListBreaker
	dir := writeTypedFixture(t, portable)
	writeTestFile(t, filepath.Join(dir, "ui_wasm.go"), wasm)
	res, err := UpdateProject(dir, UpdateOptions{})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if len(res.UntypedFiles) != 0 {
		t.Fatalf("wasm file fell back to name matching: %v", res.UntypedFiles)
	}
	got, err := os.ReadFile(filepath.Join(dir, "ui_wasm.go"))
	if err != nil {
		t.Fatalf("read ui_wasm.go: %v", err)
	}
	if !strings.Contains(string(got), "h.Text(f.Error)") {
		t.Fatalf("framework call in the wasm file was not rewritten:\n%s", got)
	}
	if strings.Contains(string(got), "InsertAt") {
		t.Fatalf("application method in the wasm file was renamed:\n%s", got)
	}
	found := false
	for _, h := range res.Hints {
		if h.Rule == updateTypeCheckRule && h.File == "ui_wasm.go" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no %s hint for the reverted wasm rewrite: %+v", updateTypeCheckRule, res.Hints)
	}
}

// TestKeepSafeHunks is the table for the per-hunk revert: which hunks of a
// rewrite survive, and what the reverted ones report.
func TestKeepSafeHunks(t *testing.T) {
	tests := []struct {
		name      string
		before    string
		after     string
		wantKept  bool // some part of the rewrite is kept
		wantText  string
		wantGone  string
		wantLines []int
	}{
		{
			name:      "bad hunk dropped, good hunk kept",
			before:    "package main\n\nfunc f() int { return 1 }\n\nfunc g() int { return 2 }\n",
			after:     "package main\n\nfunc f() int { return missing }\n\nfunc g() int { return 3 }\n",
			wantKept:  true,
			wantText:  "return 3",
			wantGone:  "missing",
			wantLines: []int{3},
		},
		{
			name:     "every hunk bad reverts the whole file",
			before:   "package main\n\nfunc f() int { return 1 }\n",
			after:    "package main\n\nfunc f() int { return missing }\n",
			wantKept: false,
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
				t.Fatalf("parse: %v", err)
			}
			before := checkUpdateSources(fset, []*updateSource{s}, nil)
			s.changed, s.out = true, []byte(tc.after)
			for i, l := range strings.Split(tc.after, "\n") {
				if strings.HasPrefix(l, "func") {
					s.edits = append(s.edits, UpdateEdit{File: "main.go", Line: i + 1, Rule: updateV16Rule})
				}
			}
			ut := &updateTypes{untyped: map[string]bool{}}
			if err := revertIntroducedErrors([]*updateSource{s}, before, nil, ut); err != nil {
				t.Fatalf("revertIntroducedErrors: %v", err)
			}
			if s.reverted == tc.wantKept {
				t.Fatalf("reverted = %v, want %v", s.reverted, !tc.wantKept)
			}
			if tc.wantKept {
				if !strings.Contains(string(s.out), tc.wantText) || strings.Contains(string(s.out), tc.wantGone) {
					t.Fatalf("kept source wrong:\n%s", s.out)
				}
			}
			var lines []int
			for _, h := range s.hints {
				if h.Rule != updateTypeCheckRule || !strings.Contains(h.Message, "missing") {
					t.Fatalf("hint %+v is not a typecheck hint naming the error", h)
				}
				lines = append(lines, h.Line)
			}
			if tc.wantKept && (len(lines) != 1 || lines[0] != tc.wantLines[0]) {
				t.Fatalf("hint lines = %v, want %v", lines, tc.wantLines)
			}
			if !tc.wantKept && len(lines) == 0 {
				t.Fatalf("whole-file revert has no hint")
			}
		})
	}
}
