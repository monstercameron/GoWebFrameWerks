package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const updateV16Header = `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var _ = context.Background
var _ = a11y.Dialog{}
var _ = h.T
var _ = router.From
var _ = rx.New

`

// updateV16Run writes src as main.go in a temp project, runs fw update on it
// and returns the result plus the file content afterwards.
func updateV16Run(t *testing.T, src string, dryRun bool) (UpdateResult, string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	writeTestFile(t, path, src)
	res, err := UpdateProject(dir, UpdateOptions{DryRun: dryRun})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	return res, string(got), dir
}

func updateV16Count(res UpdateResult, rule string) (edits, hints int) {
	for _, e := range res.Edits {
		if e.Rule == rule {
			edits++
		}
	}
	for _, h := range res.Hints {
		if h.Rule == rule {
			hints++
		}
	}
	return edits, hints
}

func TestUpdateV16Rewrites(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string // substrings that must appear after the rewrite
		gone []string // substrings that must not remain
	}{
		{
			name: "package function renames",
			body: `func f(g func() string, n func() int, ctx context.Context) {
	_ = h.BindText(g)
	_ = h.BindInt(n)
	_ = h.Show(func() bool { return true }, nil)
	_ = rx.MapGetter(g, func(s string) int { return len(s) })
	_ = router.IsActive(ctx, "/", true)
	_ = rx.IsPending(ctx)
}`,
			want: []string{"h.Text(g)", "h.TextInt(n)", "h.If(func() bool", "rx.View(g,", "router.Active(ctx", "rx.TransitionPending(ctx)"},
			gone: []string{"BindText", "BindInt", "h.Show", "MapGetter", "IsActive", "rx.IsPending"},
		},
		{
			name: "function values are renamed",
			body: `func f() {
	fn := h.BindText
	vs := []any{rx.MapGetter[int, int], router.IsActive}
	_, _ = fn, vs
}`,
			want: []string{"fn := h.Text", "rx.View[int, int]", "router.Active}"},
			gone: []string{"BindText", "MapGetter", "IsActive"},
		},
		{
			name: "first argument gains Get",
			body: `func f(s *rx.Signal[string], n *rx.Signal[int], b *rx.Signal[bool]) {
	_ = h.TextOf(s)
	_ = h.IntOf(n)
	_ = h.ShowSignal(b, nil)
	_ = h.KeySignal(s, nil)
	_ = rx.MapRead(n, func(i int) string { return "" })
}`,
			want: []string{"h.Text(s.Get)", "h.TextInt(n.Get)", "h.If(b.Get, nil)", "h.Key(s.Get, nil)", "rx.View(n.Get,"},
			gone: []string{"TextOf", "IntOf", "ShowSignal", "KeySignal", "MapRead"},
		},
		{
			name: "non trivial source expression is parenthesized",
			body: `func f(s *rx.Signal[string], c *struct{ Name *rx.Signal[string] }) {
	_ = h.TextOf(c.Name)
	_ = h.TextOf(*(&s))
}`,
			want: []string{"h.Text(c.Name.Get)", "h.Text((*(&s)).Get)"},
			gone: []string{"TextOf"},
		},
		{
			name: "TextMap and FieldText wrap rx.View",
			body: `func f(s *rx.Signal[string]) {
	_ = h.TextMap(s, func(v string) string { return v })
	_ = h.FieldText(s, func(v string) string { return v })
}`,
			want: []string{"h.Text(rx.View(s.Get, func(v string) string"},
			gone: []string{"TextMap", "FieldText"},
		},
		{
			name: "LastNavTiming becomes a method",
			body: `func f(rc *router.Context, t *rx.Track) {
	_ = router.LastNavTiming(rc, t)
}`,
			want: []string{"rc.NavTiming(t)"},
			gone: []string{"LastNavTiming"},
		},
		{
			name: "undo and redo",
			body: `func f(hist *rx.History[int], cmds *rx.CommandHistory, t *rx.Track) {
	_ = hist.CanUndo()(t)
	_ = hist.CanRedo()(t)
	_ = cmds.HasUndo(t)
	_ = cmds.HasRedo(rx.Untracked())
}`,
			want: []string{"hist.CanUndo(t)", "hist.CanRedo(t)", "cmds.CanUndo(t)", "cmds.CanRedo(rx.Untracked())"},
			gone: []string{"CanUndo()(", "CanRedo()(", "HasUndo", "HasRedo"},
		},
		{
			name: "a11y part names",
			body: `func f(acc *a11y.Accordion, chips *a11y.Chips, dp *a11y.DatePicker, st *a11y.Stepper, ts *a11y.Toasts, item int) {
	_ = acc.TriggerItem(0)
	_ = acc.PanelItem(0)
	_ = chips.ChipAttrs(0)
	_ = chips.RemoveBtnAttrs(0)
	_ = dp.CellItem(0)
	_ = dp.DialogItem()
	_ = dp.GridItem()
	_ = dp.TriggerItem()
	_ = dp.OpenPopup()
	_ = st.StepItem(0)
	_ = ts.RegionItem()
	_ = ts.ToastItemAttrs(item)
}`,
			want: []string{"acc.Trigger(0)", "acc.Panel(0)", "chips.Chip(0)", "chips.RemoveButton(0)", "dp.Cell(0)", "dp.Dialog()", "dp.Grid()", "dp.Trigger()", "dp.Show()", "st.Step(0)", "ts.Region()", "ts.Toast(item)"},
			gone: []string{"TriggerItem", "PanelItem", "ChipAttrs", "RemoveBtnAttrs", "CellItem", "DialogItem", "GridItem", "OpenPopup", "StepItem", "RegionItem", "ToastItemAttrs"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, got, _ := updateV16Run(t, updateV16Header+tc.body+"\n", false)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("rewritten file lacks %q:\n%s", w, got)
				}
			}
			for _, g := range tc.gone {
				if strings.Contains(got, g) {
					t.Errorf("rewritten file still has %q:\n%s", g, got)
				}
			}
			edits, _ := updateV16Count(res, updateV16Rule)
			if edits == 0 {
				t.Fatalf("no %s edits reported: %+v", updateV16Rule, res.Edits)
			}
			for _, e := range res.Edits {
				if e.Rule == updateV16Rule && (!e.Applied || e.Before == "" || e.After == "" || e.Line == 0) {
					t.Errorf("bad edit record %+v", e)
				}
			}
			// A second run must find nothing left to rewrite.
			res2, got2, _ := updateV16Run(t, got, false)
			if edits2, _ := updateV16Count(res2, updateV16Rule); edits2 != 0 || got2 != got {
				t.Errorf("second run not idempotent: %d edits\n%s", edits2, got2)
			}
		})
	}
}

func TestUpdateV16RouterImportPrunedAfterLastNavTiming(t *testing.T) {
	src := `package main

import (
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func f(rc *router.Context, t *rx.Track) { _ = router.LastNavTiming(rc, t) }
`
	_, got, _ := updateV16Run(t, src, false)
	if !strings.Contains(got, "rc.NavTiming(t)") {
		t.Fatalf("not rewritten:\n%s", got)
	}
	// router is still used for *router.Context, so the import must stay.
	if !strings.Contains(got, "GoWebFrameWerks/router") {
		t.Fatalf("router import was pruned although still used:\n%s", got)
	}
	src2 := strings.Replace(src, "rc *router.Context", "rc interface{ NavTiming(*rx.Track) any }", 1)
	_, got2, _ := updateV16Run(t, src2, false)
	if strings.Contains(got2, "GoWebFrameWerks/router") {
		t.Fatalf("unused router import not pruned:\n%s", got2)
	}
}

func TestUpdateV16AliasedAndDotImports(t *testing.T) {
	aliased := `package main

import (
	hh "github.com/monstercameron/GoWebFrameWerks/h"
	r "github.com/monstercameron/GoWebFrameWerks/rx"
)

func f(s *r.Signal[string]) {
	_ = hh.BindText(nil)
	_ = hh.TextOf(s)
	_ = hh.TextMap(s, func(v string) string { return v })
	_ = r.MapRead(s, func(v string) int { return 0 })
}
`
	_, got, _ := updateV16Run(t, aliased, false)
	for _, w := range []string{"hh.Text(nil)", "hh.Text(s.Get)", "hh.Text(r.View(s.Get,", "r.View(s.Get,"} {
		if !strings.Contains(got, w) {
			t.Errorf("aliased rewrite lacks %q:\n%s", w, got)
		}
	}

	dot := `package main

import (
	. "github.com/monstercameron/GoWebFrameWerks/h"
	. "github.com/monstercameron/GoWebFrameWerks/rx"
)

type opts struct{ Show bool }

func f(s *Signal[string]) {
	_ = BindText(nil)
	_ = TextOf(s)
	_ = ShowSignal(s, nil)
	_ = TextMap(s, func(v string) string { return v })
	_ = opts{Show: true}
}
`
	_, got, _ = updateV16Run(t, dot, false)
	for _, w := range []string{"= Text(nil)", "= Text(s.Get)", "= If(s.Get, nil)", "Text(View(s.Get,", "opts{Show: true}", "Show bool"} {
		if !strings.Contains(got, w) {
			t.Errorf("dot rewrite lacks %q:\n%s", w, got)
		}
	}
}

func TestUpdateV16LocalShadowingIsNotRewritten(t *testing.T) {
	src := updateV16Header + `func f() {
	h := struct{ BindText func() }{}
	h.BindText()
}
`
	res, got, _ := updateV16Run(t, src, false)
	if !strings.Contains(got, "h.BindText()") {
		t.Fatalf("local variable named h was rewritten:\n%s", got)
	}
	if edits, _ := updateV16Count(res, updateV16Rule); edits != 0 {
		t.Fatalf("got %d edits, want 0", edits)
	}
}

func TestUpdateV16NilAndWrongShapeAreAdvisoryOnly(t *testing.T) {
	body := `func f(s *rx.Signal[string], fn func(string) string, g func() string) {
	_ = h.TextOf(nil)
	_ = h.ShowSignal(nil, nil)
	_ = h.TextOf(s, s)
	_ = []any{h.TextOf, h.KeySignal}
	_ = g
}`
	res, got, _ := updateV16Run(t, updateV16Header+body+"\n", false)
	if edits, _ := updateV16Count(res, updateV16Rule); edits != 0 {
		t.Fatalf("got %d edits, want 0: %+v", edits, res.Edits)
	}
	if _, hints := updateV16Count(res, updateV16Rule); hints != 5 {
		t.Fatalf("got %d advisories, want 5: %+v", hints, res.Hints)
	}
	for _, w := range []string{"h.TextOf(nil)", "h.ShowSignal(nil, nil)", "h.TextOf(s, s)", "h.TextOf, h.KeySignal"} {
		if !strings.Contains(got, w) {
			t.Errorf("advisory-only call %q was changed:\n%s", w, got)
		}
	}
}

func TestUpdateV16TextMapWithoutRxImportIsAdvisory(t *testing.T) {
	src := `package main

import "github.com/monstercameron/GoWebFrameWerks/h"

func f(s any) { _ = h.TextMap(s, nil) }
`
	res, got, _ := updateV16Run(t, src, false)
	if edits, hints := updateV16Count(res, updateV16Rule); edits != 0 || hints != 1 {
		t.Fatalf("got %d edits, %d hints, want 0 and 1", edits, hints)
	}
	if !strings.Contains(got, "h.TextMap(s, nil)") {
		t.Fatalf("file was changed:\n%s", got)
	}
	if !strings.Contains(res.Hints[0].Message, "rx.View") {
		t.Errorf("advisory does not say what to write: %q", res.Hints[0].Message)
	}
}

func TestUpdateV16AmbiguousMethodsAreAdvisoryOnly(t *testing.T) {
	body := `func f(sel *rx.Selection[int], res *rx.Resource[int], t *rx.Track, hist *rx.History[int], k int) {
	_ = sel.Is(t, k)
	_ = res.Loading(t)
	_ = res.Pending(t)
	_ = res.Ready(t)
	_ = res.Value(t)
	_ = hist.Get()
	_ = sel.Is(1, t)
	_ = res.Loading()
	_ = res.Loading(t, k)
}`
	res, got, _ := updateV16Run(t, updateV16Header+body+"\n", false)
	edits, hints := updateV16Count(res, updateV16Rule)
	if edits != 0 {
		t.Fatalf("got %d edits, want 0: %+v", edits, res.Edits)
	}
	if hints != 6 {
		t.Fatalf("got %d advisories, want 6: %+v", hints, res.Hints)
	}
	for _, h := range res.Hints {
		if h.Rule == updateV16Rule && !strings.Contains(h.Message, "check the receiver type") {
			t.Errorf("advisory lacks the receiver warning: %q", h.Message)
		}
	}
	for _, w := range []string{"sel.Is(t, k)", "res.Loading(t)", "res.Value(t)", "hist.Get()"} {
		if !strings.Contains(got, w) {
			t.Errorf("ambiguous call %q was rewritten:\n%s", w, got)
		}
	}
	want := map[string]bool{
		"sel.IsSelected(t, k)": false, "res.IsLoading(t)": false, "res.IsPending(t)": false,
		"res.IsReady(t)": false, "res.Get(t)": false, "hist.Peek()": false,
	}
	for _, h := range res.Hints {
		if _, ok := want[h.Replacement]; ok {
			want[h.Replacement] = true
		}
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("missing advisory suggesting %q: %+v", k, res.Hints)
		}
	}
}

func TestUpdateV16AdvisoryShapesAndImports(t *testing.T) {
	tests := []struct {
		name    string
		imports string
		body    string
		want    string // expected suggestion; empty means no advisory
	}{
		{"a11y swap", "a11y", "_ = st.Completed(1, t)", "st.IsCompleted(t, 1)"},
		{"a11y expanded", "a11y", "_ = tree.Expanded(id, t)", "tree.IsExpanded(t, id)"},
		{"a11y open getter", "a11y", "_ = cm.Open()", "cm.IsOpen(t)"},
		{"a11y accordion open", "a11y", "acc.Open(i)", "acc.Expand(i)"},
		{"a11y isopen index", "a11y", "_ = acc.IsOpen(i)", "acc.IsExpanded(t, i)"},
		{"a11y hide", "a11y", "tip.Hide()", "tip.Close()"},
		{"anim settled", "anim", "_ = sp.Settled(t)", "sp.IsSettled(t)"},
		{"validate valid", "validate", "_ = form.Valid(t)", "form.IsValid(t)"},
		{"validate validating", "validate", "_ = form.Validating(field)", "form.IsValidating(t, field)"},
		{"validate dirty", "validate", "_ = typed.Dirty()", "typed.IsDirty(t)"},
		{"rpc loading", "rpc", "_ = pq.Loading()", "pq.IsLoading(t)"},
		{"rpc error on pager", "rpc", "_ = pq.Error()", "pq.Err(t)"},
		{"rpc error on plain error is silent", "rpc", "_ = err.Error()", ""},
		{"router navigating", "router", "_ = rc.Navigating(t)", "rc.IsNavigating(t)"},
		{"virtual sortdesc", "virtual", "_ = grid.SortDesc()", "grid.IsSortDesc(t)"},
		{"parallel fallback", "parallel", "_ = pool.FallbackSignal()", "pool.IsFallback(t)"},
		{"i18n loading", "i18n", "_ = catalog.Loading()", "catalog.IsLoading(t)"},
		{"a11y name without a11y import is silent", "rpc", "_ = st.Completed(1, t)", ""},
		{"settled without anim import is silent", "rx", "_ = sp.Settled(t)", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := "package main\n\nimport _ \"github.com/monstercameron/GoWebFrameWerks/" + tc.imports + "\"\n\nfunc f() {\n\t" + tc.body + "\n}\n"
			res, got, _ := updateV16Run(t, src, false)
			if got != src {
				t.Fatalf("advisory run changed the file:\n%s", got)
			}
			var found []string
			for _, h := range res.Hints {
				if h.Rule == updateV16Rule {
					found = append(found, h.Replacement)
				}
			}
			if tc.want == "" {
				if len(found) != 0 {
					t.Fatalf("got advisories %v, want none", found)
				}
				return
			}
			if len(found) != 1 || found[0] != tc.want {
				t.Fatalf("got advisories %v, want [%s]", found, tc.want)
			}
		})
	}
}

func TestUpdateV16UnrelatedFilesAreUntouched(t *testing.T) {
	src := `package main

import "example.com/other/h"

type thing struct{}

func (thing) BindText() {}
func (thing) HasUndo(t int) bool { return false }
func (thing) TriggerItem() {}

func f(t thing) {
	t.BindText()
	_ = t.HasUndo(1)
	t.TriggerItem()
	h.BindText()
	h.Show()
}
`
	res, got, _ := updateV16Run(t, src, false)
	if got != src {
		t.Fatalf("file without framework imports changed:\n%s", got)
	}
	if len(res.Edits) != 0 || len(res.Hints) != 0 {
		t.Fatalf("got edits %+v hints %+v, want none", res.Edits, res.Hints)
	}

	// The a11y part names are only rewritten when a11y is imported.
	withRx := strings.Replace(src, `import "example.com/other/h"`, "import _ \"github.com/monstercameron/GoWebFrameWerks/rx\"\nimport \"example.com/other/h\"", 1)
	_, got, _ = updateV16Run(t, withRx, false)
	if !strings.Contains(got, "t.TriggerItem()") || !strings.Contains(got, "h.BindText()") || !strings.Contains(got, "t.BindText()") {
		t.Fatalf("names outside the framework were rewritten:\n%s", got)
	}
}

func TestUpdateV16HasUndoRequiresSafeArgument(t *testing.T) {
	src := updateV16Header + `func f(cmds *rx.CommandHistory, t *rx.Track) {
	_ = cmds.HasUndo(nil)
	_ = cmds.HasRedo(t, t)
	_ = cmds.HasUndo(func() {})
}
`
	res, got, _ := updateV16Run(t, src, false)
	if edits, _ := updateV16Count(res, updateV16Rule); edits != 0 {
		t.Fatalf("got %d edits, want 0:\n%s", edits, got)
	}
}

func TestUpdateV16DryRunWritesNothing(t *testing.T) {
	src := updateV16Header + `func f(s *rx.Signal[string], hist *rx.History[int], t *rx.Track) {
	_ = h.TextOf(s)
	_ = hist.CanUndo()(t)
}
`
	res, got, _ := updateV16Run(t, src, true)
	if got != src {
		t.Fatalf("dry-run modified the file:\n%s", got)
	}
	edits, _ := updateV16Count(res, updateV16Rule)
	if edits != 2 || res.FilesModified != 1 {
		t.Fatalf("got %d edits in %d files, want 2 in 1", edits, res.FilesModified)
	}
	for _, e := range res.Edits {
		if e.Applied {
			t.Errorf("dry-run edit marked applied: %+v", e)
		}
	}
}
