package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// typedRuleCase is one older fw update rule that resolves its receiver with the
// type checker. The source declares the framework receivers first and starts
// the application's own functions at "func app(" (or "func shadow("), so a hint
// can be attributed by its line.
type typedRuleCase struct {
	name string
	src  string
	// rewritten must appear in the output and gone must not (framework side).
	rewritten []string
	gone      []string
	// kept must appear in the output (application side).
	kept []string
	// hintRule, when set, names a rule whose hints are checked instead of edits:
	// wantHints of them must exist and every one must come before the
	// application's functions.
	hintRule  string
	wantHints int
}

var typedRuleCases = []typedRuleCase{
	{
		name: "KeyedList Insert and UpdateByKey",
		src: `package main

import "github.com/monstercameron/GoWebFrameWerks/rx"

type store struct{}

func (store) Insert(i int, s string)               {}
func (store) UpdateByKey(k int, fn func(*string)) {}

func framework(l *rx.KeyedList[int, string]) {
	l.Insert(0, "a")
	l.UpdateByKey(1, func(*string) {})
}

func app(s store) {
	s.Insert(0, "a")
	s.UpdateByKey(1, func(*string) {})
}
`,
		rewritten: []string{"l.InsertAt(0", "l.UpdateKey(1"},
		gone:      []string{"l.Insert(", "l.UpdateByKey("},
		kept:      []string{"s.Insert(0", "s.UpdateByKey(1"},
	},
	{
		name: "CanUndo chained read",
		src: `package main

import "github.com/monstercameron/GoWebFrameWerks/rx"

type undoer struct{}

func (undoer) CanUndo() func(*rx.Track) bool { return nil }

func framework(h *rx.History[int], t *rx.Track) bool { return h.CanUndo()(t) }

func app(u undoer, t *rx.Track) bool { return u.CanUndo()(t) }
`,
		rewritten: []string{"h.CanUndo(t)"},
		gone:      []string{"h.CanUndo()(t)"},
		kept:      []string{"u.CanUndo()(t)"},
	},
	{
		name: "a11y writable handle chain",
		src: `package main

import "github.com/monstercameron/GoWebFrameWerks/a11y"

type flag struct{}

func (flag) Set(bool) {}

type panel struct{}

func (panel) Open() flag { return flag{} }

func framework(d *a11y.Dialog) { d.Open().Set(true) }

func app(p panel) { p.Open().Set(true) }
`,
		rewritten: []string{"d.OpenSignal().Set(true)"},
		gone:      []string{"d.Open().Set(true)"},
		kept:      []string{"p.Open().Set(true)"},
	},
	{
		name: "router peek",
		src: `package main

import "github.com/monstercameron/GoWebFrameWerks/router"

type request struct{}

func (request) PathValue(k string) string { return k }
func (request) Query(k string) string     { return k }

type holder struct{ rc request }

func framework(rc *router.Context) string { return rc.PathValue("id") + rc.Query("q") }

func app(h holder) string { return h.rc.PathValue("id") + h.rc.Query("q") }
`,
		rewritten: []string{`rc.PeekPathValue("id")`, `rc.PeekQuery("q")`},
		gone:      []string{`return rc.PathValue("id")`, `+ rc.Query("q")`},
		kept:      []string{`h.rc.PathValue("id")`, `h.rc.Query("q")`},
	},
	{
		name: "a11y Attrs hint",
		src: `package main

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

type dialog struct{}

func (dialog) TitleAttrs(n int) []h.Item { return nil }

func framework(d *a11y.Dialog) { _ = d.TitleAttrs(1) }

func app(d dialog) { _ = d.TitleAttrs(1) }
`,
		hintRule:  "FW-UPDATE-A11Y-ATTRS",
		wantHints: 1,
		kept:      []string{"d.TitleAttrs(1)"},
	},
	{
		name: "rx scheduler hooks",
		src: `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type hooks struct{}

func (hooks) Flush(context.Context) {}
func (hooks) NewRuntime()           {}

func framework(ctx context.Context) {
	rx.Flush(ctx)
	_ = rx.NewRuntime()
}

func shadow(ctx context.Context) {
	rx := hooks{}
	rx.Flush(ctx)
	rx.NewRuntime()
}
`,
		hintRule:  "FW-UPDATE-RX-DEPRECATED",
		wantHints: 2,
		kept:      []string{"rx.Flush(ctx)", "rx.NewRuntime()"},
	},
	{
		name: "OnBeforeUnload move",
		src: `package main

import "github.com/monstercameron/GoWebFrameWerks/app"

var _ = app.New

type window struct{}

func (window) OnBeforeUnload(func() bool) {}

func framework() { app.OnBeforeUnload(func() bool { return true }) }

func shadow() {
	app := window{}
	app.OnBeforeUnload(func() bool { return true })
}
`,
		rewritten: []string{"observers.OnBeforeUnload("},
		kept:      []string{"app.OnBeforeUnload(func() bool { return true })"},
	},
}

// TestUpdateTypedOlderRules guards the older rules (the pre-v1.6 rules, the
// chained reads and the router peek): each is applied to a framework receiver
// and left alone on an application type that shares the method name.
func TestUpdateTypedOlderRules(t *testing.T) {
	for _, tc := range typedRuleCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeTypedFixture(t, tc.src)
			res, err := UpdateProject(dir, UpdateOptions{})
			if err != nil {
				t.Fatalf("UpdateProject: %v", err)
			}
			if len(res.UntypedFiles) != 0 {
				t.Fatalf("typed fixture fell back to name matching: %v", res.UntypedFiles)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Fatalf("read main.go: %v", err)
			}
			got := string(raw)
			appLine := lineOf(tc.src, "func app(")
			if appLine == 0 {
				appLine = lineOf(tc.src, "func shadow(")
			}

			t.Run("framework receiver is rewritten", func(t *testing.T) {
				for _, want := range tc.rewritten {
					if !strings.Contains(got, want) {
						t.Errorf("output lacks %q:\n%s", want, got)
					}
				}
				for _, bad := range tc.gone {
					if strings.Contains(got, bad) {
						t.Errorf("output still has %q:\n%s", bad, got)
					}
				}
				if tc.hintRule == "" {
					return
				}
				n := 0
				for _, h := range res.Hints {
					if h.Rule == tc.hintRule && h.Line < appLine {
						n++
					}
				}
				if n != tc.wantHints {
					t.Errorf("got %d %s hints on framework receivers, want %d: %+v", n, tc.hintRule, tc.wantHints, res.Hints)
				}
			})

			t.Run("application type is left untouched", func(t *testing.T) {
				for _, want := range tc.kept {
					if !strings.Contains(got, want) {
						t.Errorf("application call %q was rewritten:\n%s", want, got)
					}
				}
				for _, h := range res.Hints {
					if h.Line >= appLine && (tc.hintRule == "" || h.Rule == tc.hintRule) {
						t.Errorf("application code got a hint: %+v", h)
					}
				}
				for _, e := range res.Edits {
					if e.Line >= appLine && e.File == "main.go" {
						t.Errorf("application code got an edit: %+v", e)
					}
				}
			})
		})
	}
}

// lineOf returns the 1-based line of src that contains marker, or 0.
func lineOf(src, marker string) int {
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, marker) {
			return i + 1
		}
	}
	return 0
}
