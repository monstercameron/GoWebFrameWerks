package tools

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFixKeyedListAliasesDryRunAndWrite(t *testing.T) {
	dir := t.TempDir()

	rxSrc := `package ui

import (
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type item struct{ id string }

func updateList(l *rx.KeyedList[string, item], s []string) []string {
	// Keep this comment intact.
	l.Insert(0, item{id: "a"})
	l.UpdateByKey("a", func(v *item) { v.id = "b" })
	_, _ = l.RemoveByKey("b")
	return slices.Insert(s, 0, "keep-stdlib")
}
`
	otherSrc := `package plain

type customList struct{}

func (c *customList) Insert(idx int, v string) {}
func (c *customList) UpdateByKey(k string, fn func(*string)) {}
func (c *customList) RemoveByKey(k string) {}

func run(c *customList) {
	c.Insert(0, "x")
	c.UpdateByKey("x", nil)
	c.RemoveByKey("x")
}
`
	writeTempGoFile(t, dir, "ui/list.go", rxSrc)
	writeTempGoFile(t, dir, "plain/other.go", otherSrc)

	// 1. Dry-run must report replacements without modifying files on disk.
	dryRep, err := RunFix(dir, false)
	if err != nil {
		t.Fatalf("RunFix(dry-run) err = %v", err)
	}
	if !dryRep.DryRun || dryRep.Write {
		t.Fatalf("expected DryRun=true Write=false, got %+v", dryRep)
	}
	if dryRep.FilesScanned != 2 || dryRep.FilesModified != 1 || dryRep.TotalReplacements != 3 {
		t.Fatalf("unexpected dry-run counts: %+v", dryRep)
	}
	if dryRep.Files[0].File != "ui/list.go" || dryRep.Files[0].Applied {
		t.Fatalf("unexpected file report in dry-run: %+v", dryRep.Files[0])
	}
	gotDisk, err := os.ReadFile(filepath.Join(dir, "ui", "list.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotDisk) != rxSrc {
		t.Fatalf("dry-run modified file on disk:\n%s", string(gotDisk))
	}

	// 2. Write mode applies rewrites and leaves non-rx files + slices.Insert untouched.
	writeRep, err := RunFix(dir, true)
	if err != nil {
		t.Fatalf("RunFix(write) err = %v", err)
	}
	if writeRep.DryRun || !writeRep.Write {
		t.Fatalf("expected DryRun=false Write=true, got %+v", writeRep)
	}
	if writeRep.FilesModified != 1 || writeRep.TotalReplacements != 3 || !writeRep.Files[0].Applied {
		t.Fatalf("unexpected write report: %+v", writeRep)
	}

	updatedBytes, err := os.ReadFile(filepath.Join(dir, "ui", "list.go"))
	if err != nil {
		t.Fatal(err)
	}
	updated := string(updatedBytes)
	for _, want := range []string{
		"// Keep this comment intact.",
		`l.InsertAt(0, item{id: "a"})`,
		`l.UpdateKey("a",`,
		`l.RemoveKey("b")`,
		`slices.Insert(s, 0, "keep-stdlib")`,
	} {
		if !strings.Contains(updated, want) {
			t.Fatalf("updated file missing %q:\n%s", want, updated)
		}
	}
	for _, forbidden := range []string{"l.Insert(", "l.UpdateByKey(", "l.RemoveByKey("} {
		if strings.Contains(updated, forbidden) {
			t.Fatalf("updated file still contains %q:\n%s", forbidden, updated)
		}
	}

	plainBytes, err := os.ReadFile(filepath.Join(dir, "plain", "other.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(plainBytes) != otherSrc {
		t.Fatalf("non-rx file should not be modified:\n%s", string(plainBytes))
	}

	// 3. Idempotent on second run.
	secondRep, err := RunFix(dir, true)
	if err != nil {
		t.Fatalf("second RunFix err = %v", err)
	}
	if secondRep.FilesModified != 0 || secondRep.TotalReplacements != 0 {
		t.Fatalf("expected idempotent second run, got %+v", secondRep)
	}
}

func TestRunFixRawFontFamily(t *testing.T) {
	dir := t.TempDir()

	src := `package theme

import c "github.com/monstercameron/GoWebFrameWerks/css"

func CardStyle() c.Sheet {
	return c.Style(
		c.RawDecl("font-family", "\"Inter\", sans-serif"),
		c.RawDecl("color", "rebeccapurple"),
	)
}
`
	noCSSSrc := `package fake

type fakeCSS struct{}

func (fakeCSS) RawDecl(a, b string) {}

func run(css fakeCSS) {
	css.RawDecl("font-family", "monospace")
}
`
	writeTempGoFile(t, dir, "theme/card.go", src)
	writeTempGoFile(t, dir, "fake/fake.go", noCSSSrc)

	rep, err := RunFix(dir, true)
	if err != nil {
		t.Fatalf("RunFix err = %v", err)
	}
	if rep.FilesModified != 1 || rep.TotalReplacements != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Files[0].Changes[0].Rule != FixRuleRawFontFamily {
		t.Fatalf("unexpected rule %q, want %q", rep.Files[0].Changes[0].Rule, FixRuleRawFontFamily)
	}

	gotBytes, err := os.ReadFile(filepath.Join(dir, "theme", "card.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	if !strings.Contains(got, `c.FontFamily("\"Inter\", sans-serif")`) {
		t.Fatalf("expected c.FontFamily rewrite, got:\n%s", got)
	}
	if !strings.Contains(got, `c.RawDecl("color", "rebeccapurple")`) {
		t.Fatalf("expected non-font-family RawDecl preserved, got:\n%s", got)
	}
}

func TestRunFixWhenItemAndStyleTWWrapper(t *testing.T) {
	dir := t.TempDir()

	src := `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func View(show bool) h.Node {
	return h.Div(
		css.Style(tw.Class("p-4 rounded")),
		h.WhenItem(show, h.Fragment(h.Span(h.T("A")), h.Span(h.T("B")))),
	)
}
`
	keepMultiSrc := `package ui2

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
)

func Multi() css.Sheet {
	return css.Style(tw.Class("p-4"), css.Color("red"))
}
`
	writeTempGoFile(t, dir, "ui/view.go", src)
	writeTempGoFile(t, dir, "ui2/multi.go", keepMultiSrc)

	rep, err := RunFix(dir, true)
	if err != nil {
		t.Fatalf("RunFix err = %v", err)
	}
	if rep.FilesModified != 1 || rep.TotalReplacements != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	gotBytes, err := os.ReadFile(filepath.Join(dir, "ui", "view.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	if strings.Contains(got, "css.Style(") {
		t.Fatalf("expected css.Style wrapper unwrapped:\n%s", got)
	}
	if strings.Contains(got, "h.Fragment(") {
		t.Fatalf("expected h.Fragment inside h.WhenItem flattened:\n%s", got)
	}
	if !strings.Contains(got, `tw.Class("p-4 rounded")`) {
		t.Fatalf("expected tw.Class preserved:\n%s", got)
	}
	if !strings.Contains(got, `h.WhenItem(show, h.Span(h.T("A")), h.Span(h.T("B")))`) {
		t.Fatalf("expected flattened h.WhenItem args:\n%s", got)
	}
	if strings.Contains(got, `"github.com/monstercameron/GoWebFrameWerks/css"`) {
		t.Fatalf("expected unused css import pruned after unwrapping:\n%s", got)
	}
	if _, parseErr := parser.ParseFile(token.NewFileSet(), "ui/view.go", gotBytes, parser.AllErrors); parseErr != nil {
		t.Fatalf("rewritten file failed go/parser: %v\n%s", parseErr, got)
	}

	multiBytes, err := os.ReadFile(filepath.Join(dir, "ui2", "multi.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(multiBytes) != keepMultiSrc {
		t.Fatalf("multi-arg css.Style should not be modified:\n%s", string(multiBytes))
	}
}

func TestRunFixJSONAndErrorHandling(t *testing.T) {
	if _, err := RunFix(filepath.Join(t.TempDir(), "missing"), false); err == nil {
		t.Fatal("expected error for missing directory")
	}

	dir := t.TempDir()
	rep, err := RunFix(dir, false)
	if err != nil {
		t.Fatalf("RunFix empty dir err = %v", err)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("json.Marshal(rep) err = %v", err)
	}
	if !strings.Contains(string(raw), `"dryRun":true`) || !strings.Contains(string(raw), `"files":[]`) {
		t.Fatalf("unexpected JSON output: %s", string(raw))
	}
}

func TestRunFixBareStringTruePositivesAndNegativeGuards(t *testing.T) {
	dir := t.TempDir()

	mainSrc := `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

func View() h.Node {
	return h.Div(
		h.ID("x"),
		h.Role("region"),
		h.TestID("card"),
		h.TitleAttr("Card tooltip"),
		h.Attr("data-kind", "demo"),
		h.Aria("label", "Demo card"),
		h.Data("id", "42"),
		"Hello", // inline comment
		h.Title("Page Title"),
		h.Button(h.Type("button"), h.Name("save"), h.Value("1"), "Save"),
		h.A(h.Href("/a"), h.T("ok")),
		h.Img(h.Src("/logo.png"), h.Alt("logo")),
		h.P(` + "`raw text`" + `),
		h.Elem("custom-card", h.T("inside")),
	)
}
`
	aliasSrc := `package aliased

import ui "github.com/monstercameron/GoWebFrameWerks/h"

func Badge() ui.Node {
	return ui.Span(ui.ID("b"), "New")
}
`
	dotSrc := `package dotted

import . "github.com/monstercameron/GoWebFrameWerks/h"

func Action() Node {
	return Button(ID("go"), "Go")
}
`
	nonHSrc := `package other

type fakeH struct{}

func (fakeH) Div(s string) string    { return s }
func (fakeH) Button(s string) string { return s }

func Run(h fakeH) string {
	return h.Div(h.Button("untouched"))
}
`

	writeTempGoFile(t, dir, "ui/view.go", mainSrc)
	writeTempGoFile(t, dir, "aliased/badge.go", aliasSrc)
	writeTempGoFile(t, dir, "dotted/action.go", dotSrc)
	writeTempGoFile(t, dir, "other/other.go", nonHSrc)

	// 1. Dry-run reports all bare string replacements without modifying disk.
	dryRep, err := RunFix(dir, false)
	if err != nil {
		t.Fatalf("RunFix(dry-run) err = %v", err)
	}
	if dryRep.FilesScanned != 4 || dryRep.FilesModified != 3 || dryRep.TotalReplacements != 6 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	for _, fr := range dryRep.Files {
		for _, ch := range fr.Changes {
			if ch.Rule != FixRuleBareString {
				t.Fatalf("unexpected rule %q in %s, want %q", ch.Rule, fr.File, FixRuleBareString)
			}
		}
	}

	// 2. Write mode applies rewrites.
	writeRep, err := RunFix(dir, true)
	if err != nil {
		t.Fatalf("RunFix(write) err = %v", err)
	}
	if writeRep.FilesModified != 3 || writeRep.TotalReplacements != 6 {
		t.Fatalf("unexpected write report: %+v", writeRep)
	}

	// Verify ui/view.go
	viewBytes, err := os.ReadFile(filepath.Join(dir, "ui", "view.go"))
	if err != nil {
		t.Fatal(err)
	}
	viewGot := string(viewBytes)
	for _, want := range []string{
		`h.ID("x")`,
		`h.Role("region")`,
		`h.TestID("card")`,
		`h.TitleAttr("Card tooltip")`,
		`h.Attr("data-kind", "demo")`,
		`h.Aria("label", "Demo card")`,
		`h.Data("id", "42")`,
		`h.T("Hello"), // inline comment`,
		`h.Title(h.T("Page Title"))`,
		`h.Button(h.Type("button"), h.Name("save"), h.Value("1"), h.T("Save"))`,
		`h.A(h.Href("/a"), h.T("ok"))`,
		`h.Img(h.Src("/logo.png"), h.Alt("logo"))`,
		"h.P(h.T(`raw text`))",
		`h.Elem("custom-card", h.T("inside"))`,
	} {
		if !strings.Contains(viewGot, want) {
			t.Fatalf("ui/view.go missing %q:\n%s", want, viewGot)
		}
	}
	for _, forbidden := range []string{
		`h.ID(h.T(`,
		`h.Href(h.T(`,
		`h.T(h.T(`,
		`h.Attr(h.T(`,
		`h.TitleAttr(h.T(`,
		`h.Elem(h.T(`,
	} {
		if strings.Contains(viewGot, forbidden) {
			t.Fatalf("ui/view.go must not contain %q:\n%s", forbidden, viewGot)
		}
	}
	if _, parseErr := parser.ParseFile(token.NewFileSet(), "ui/view.go", viewBytes, parser.AllErrors); parseErr != nil {
		t.Fatalf("rewritten ui/view.go failed go/parser: %v\n%s", parseErr, viewGot)
	}

	// Verify aliased/badge.go
	aliasBytes, err := os.ReadFile(filepath.Join(dir, "aliased", "badge.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(aliasBytes), `ui.Span(ui.ID("b"), ui.T("New"))`) {
		t.Fatalf("aliased/badge.go unexpected output:\n%s", string(aliasBytes))
	}

	// Verify dotted/action.go
	dotBytes, err := os.ReadFile(filepath.Join(dir, "dotted", "action.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dotBytes), `Button(ID("go"), T("Go"))`) {
		t.Fatalf("dotted/action.go unexpected output:\n%s", string(dotBytes))
	}

	// Verify other/other.go is untouched
	otherBytes, err := os.ReadFile(filepath.Join(dir, "other", "other.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(otherBytes) != nonHSrc {
		t.Fatalf("non-h file should not be modified:\n%s", string(otherBytes))
	}

	// 3. Idempotent on second run.
	secondRep, err := RunFix(dir, true)
	if err != nil {
		t.Fatalf("second RunFix err = %v", err)
	}
	if secondRep.FilesModified != 0 || secondRep.TotalReplacements != 0 {
		t.Fatalf("expected idempotent second run, got %+v", secondRep)
	}
}
