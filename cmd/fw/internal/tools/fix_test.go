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
