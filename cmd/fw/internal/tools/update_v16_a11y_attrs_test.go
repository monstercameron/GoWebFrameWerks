package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// a11yAttrsAccessor is one removed accessor from the table in docs/api-naming.md.
type a11yAttrsAccessor struct {
	typ, old, to string
	index        bool // takes an index argument
}

// a11yAttrsAccessors lists the 21 accessors; TestA11yAttrsTableMatchesDocs keeps it in step with the docs.
var a11yAttrsAccessors = []a11yAttrsAccessor{
	{"Dialog", "TriggerAttrs", "Trigger", false},
	{"Dialog", "DialogAttrs", "Dialog", false},
	{"Dialog", "TitleAttrs", "Title", false},
	{"Dialog", "DescAttrs", "Desc", false},
	{"Dialog", "BackdropAttrs", "Backdrop", false},
	{"Menu", "TriggerAttrs", "Trigger", false},
	{"Menu", "MenuAttrs", "Menu", false},
	{"Menu", "ItemAttrs", "Item", true},
	{"MenuBar", "BarAttrs", "Bar", false},
	{"Tabs", "ListAttrs", "List", false},
	{"Tabs", "TabAttrs", "Tab", true},
	{"Tabs", "PanelAttrs", "Panel", true},
	{"Toolbar", "ToolbarAttrs", "Toolbar", false},
	{"Toolbar", "ItemAttrs", "Item", true},
	{"Tooltip", "TriggerAttrs", "Trigger", false},
	{"Tooltip", "TooltipAttrs", "Tooltip", false},
	{"Combobox", "InputAttrs", "Input", false},
	{"Combobox", "ListboxAttrs", "Listbox", false},
	{"Combobox", "OptionAttrs", "Option", true},
	{"Listbox", "ListboxAttrs", "Listbox", false},
	{"Listbox", "OptionAttrs", "Option", true},
}

func (a a11yAttrsAccessor) call(recv string) (old, new string) {
	args := ""
	if a.index {
		args = "i"
	}
	return recv + "." + a.old + "(" + args + ")", recv + "." + a.to + "(" + args + ")"
}

func TestA11yAttrsTableMatchesDocs(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "api-naming.md"))
	if err != nil {
		t.Skipf("docs/api-naming.md is not reachable: %v", err)
	}
	line := ""
	for _, l := range strings.Split(string(doc), "\n") {
		if strings.Contains(l, "the 21 methods returning `[]h.Item`") {
			line = l
		}
	}
	if line == "" {
		t.Fatal("docs/api-naming.md has no a11y accessor row")
	}
	for _, a := range a11yAttrsAccessors {
		args := ""
		if a.index {
			args = "i"
		}
		if want := "." + a.old + "(" + args + ")`"; !strings.Contains(line, want) {
			t.Errorf("docs row lacks %s", want)
		}
	}
	if got, want := strings.Count(line, "Attrs("), len(a11yAttrsAccessors); got != want {
		t.Errorf("docs list %d accessors, table has %d", got, want)
	}
}

const a11yAttrsHeader = `package main

import (
	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

var _ = h.T

`

// a11yAttrsRun writes one source file and runs fw update on it.
func a11yAttrsRun(t *testing.T, name, src string) (UpdateResult, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	writeTestFile(t, path, src)
	res, err := UpdateProject(dir, UpdateOptions{})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return res, string(got)
}

func a11yAttrsHints(res UpdateResult, symbol string) int {
	n := 0
	for _, h := range res.Hints {
		if h.Rule == updateV16Rule && h.Symbol == symbol {
			n++
		}
	}
	return n
}

func TestUpdateV16A11yAttrsShapes(t *testing.T) {
	shapes := []struct {
		name string
		src  string // %s is the receiver expression, %o the old call, %n the new call
		want []string
	}{
		{"spread as only argument", "func f(r %T) { _ = h.H2(%o...) }", []string{"h.H2(%n)"}},
		{"spread as last argument", "func f(r %T, items []h.Item) { items = append(items, %o...) }", []string{"append(items, %n)"}},
		{"stored value", "func f(r %T, items []h.Item) {\n\tx := %o\n\titems = append(items, x...)\n}", []string{"x := []h.Item{%n}", "append(items, x...)"}},
		{"var declaration", "func f(r %T) {\n\tvar x []h.Item = %o\n\t_ = x\n}", []string{"[]h.Item{%n}"}},
		{"return value", "func f(r %T) []h.Item { return %o }", []string{"return []h.Item{%n}"}},
		{"struct field receiver", "type s struct{ dlg %T }\n\nfunc f(v *s, items []h.Item) { items = append(items, v.dlg.%m...) }", []string{"append(items, v.dlg.%t)"}},
	}
	for _, a := range a11yAttrsAccessors {
		for _, file := range []string{"ui.go", "ui_wasm.go"} {
			for _, sh := range shapes {
				t.Run(a.typ+"."+a.old+"/"+file+"/"+sh.name, func(t *testing.T) {
					recv := "r"
					oldCall, newCall := a.call(recv)
					call := strings.TrimPrefix(oldCall, "r.")
					repl := strings.NewReplacer(
						"%T", "*a11y."+a.typ,
						"%o", oldCall,
						"%n", newCall,
						"%m", call,
						"%t", strings.TrimPrefix(newCall, "r."),
					)
					body := repl.Replace(sh.src)
					src := a11yAttrsHeader + body + "\n"
					if file == "ui_wasm.go" {
						src = "//go:build js && wasm\n\n" + src
					}
					res, got := a11yAttrsRun(t, file, src)
					for _, w := range sh.want {
						w = repl.Replace(w)
						if !strings.Contains(got, w) {
							t.Errorf("got:\n%s\nwant it to contain %q", got, w)
						}
					}
					if strings.Contains(got, a.old+"(") {
						t.Errorf("got stale %s in:\n%s", a.old, got)
					}
					if n := a11yAttrsHints(res, "."+a.old); n != 0 {
						t.Errorf("got %d hints for a rewritten call, want 0", n)
					}
				})
			}
		}
	}
}

func TestUpdateV16A11yAttrsMethodValue(t *testing.T) {
	for _, a := range a11yAttrsAccessors {
		for _, file := range []string{"ui.go", "ui_wasm.go"} {
			t.Run(a.typ+"."+a.old+"/"+file, func(t *testing.T) {
				src := a11yAttrsHeader + "func f(d *a11y." + a.typ + ") {\n\tg := d." + a.old + "\n\t_ = g\n}\n"
				if file == "ui_wasm.go" {
					src = "//go:build js && wasm\n\n" + src
				}
				res, got := a11yAttrsRun(t, file, src)
				if !strings.Contains(got, "d."+a.old) {
					t.Errorf("method value was rewritten:\n%s", got)
				}
				found := false
				for _, h := range res.Hints {
					if h.Rule == updateV16Rule && h.Symbol == "."+a.old && h.Replacement == "d."+a.to {
						found = true
					}
				}
				if !found {
					t.Errorf("got hints %+v, want one with replacement d.%s", res.Hints, a.to)
				}
			})
		}
	}
}

func TestUpdateV16A11yAttrsOwnMethodIsUntouched(t *testing.T) {
	src := a11yAttrsHeader + `type custom struct{}

func (custom) TitleAttrs() []h.Item { return nil }
func (custom) TabAttrs(i int) []h.Item { return nil }

func f(c custom, d *a11y.Dialog, items []h.Item) {
	items = append(items, c.TitleAttrs()...)
	x := c.TabAttrs(1)
	_ = x
	items = append(items, d.TitleAttrs()...)
}
`
	res, got := a11yAttrsRun(t, "ui.go", src)
	for _, want := range []string{"append(items, c.TitleAttrs()...)", "x := c.TabAttrs(1)", "append(items, d.Title())"} {
		if !strings.Contains(got, want) {
			t.Errorf("got:\n%s\nwant it to contain %q", got, want)
		}
	}
	for _, h := range res.Hints {
		if h.Rule == updateV16Rule && strings.HasSuffix(h.Symbol, "Attrs") && h.Line < 14 {
			t.Errorf("got hint for the application's own method: %+v", h)
		}
	}
}

func TestUpdateV16A11yAttrsNoSilentSkips(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"receiver of unknown type in a file without the a11y import", "//noa11y\nfunc f(v other) { _ = h.H2(v.TitleAttrs()...) }", "v.Title"},
		{"wrong argument count", "func f(d *a11y.Tabs) { _ = h.H2(d.TabAttrs()...) }", "d.Tab"},
		{"method value", "func f(d *a11y.Dialog) { g := d.DescAttrs; _ = g }", "d.Desc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := a11yAttrsHeader
			if strings.HasPrefix(tc.src, "//noa11y\n") {
				header = strings.Replace(header, "\t\"github.com/monstercameron/GoWebFrameWerks/a11y\"\n", "", 1)
			}
			res, got := a11yAttrsRun(t, "ui.go", header+strings.TrimPrefix(tc.src, "//noa11y\n")+"\n")
			if !strings.Contains(got, "Attrs") {
				t.Errorf("accessor vanished without a rewrite hint:\n%s", got)
			}
			for _, h := range res.Hints {
				if h.Rule == updateV16Rule && h.Replacement == tc.want {
					return
				}
			}
			t.Errorf("got hints %+v, want one with replacement %s; source:\n%s", res.Hints, tc.want, got)
		})
	}
}
