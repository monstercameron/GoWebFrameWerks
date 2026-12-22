package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// dispatchedCommands returns every command name that runWithIO dispatches,
// read from the string cases of the switch statements on cmdName in main.go.
func dispatchedCommands(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	seen := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		tag, ok := sw.Tag.(*ast.Ident)
		if !ok || tag.Name != "cmdName" {
			return true
		}
		for _, stmt := range sw.Body.List {
			cc, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, e := range cc.List {
				lit, ok := e.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				name, err := strconv.Unquote(lit.Value)
				if err == nil {
					seen[name] = true
				}
			}
		}
		return true
	})
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) == 0 {
		t.Fatal("found no dispatched commands in main.go")
	}
	return out
}

func TestEveryDispatchedCommandHasHelp(t *testing.T) {
	for _, name := range dispatchedCommands(t) {
		t.Run(name, func(t *testing.T) {
			h, ok := helpFor(name)
			if !ok {
				t.Fatalf("command %q has no entry in commandHelps (help.go)", name)
			}
			if h.Summary == "" || h.Usage == "" || h.Example == "" {
				t.Errorf("command %q needs Summary, Usage and Example; got %+v", name, h)
			}
			for _, f := range h.Flags {
				if !strings.HasPrefix(f.Name, "--") && !strings.HasPrefix(f.Name, "-") {
					t.Errorf("flag %q of %q must start with -", f.Name, name)
				}
				if f.Desc == "" {
					t.Errorf("flag %q of %q has no description", f.Name, name)
				}
			}
		})
	}
}

func TestCommandHelpExitsZeroForEveryForm(t *testing.T) {
	forms := map[string]func(name string) []string{
		"long_flag":   func(name string) []string { return []string{name, "--help"} },
		"short_flag":  func(name string) []string { return []string{name, "-h"} },
		"help_subcmd": func(name string) []string { return []string{"help", name} },
	}
	for _, name := range dispatchedCommands(t) {
		for form, argsFor := range forms {
			t.Run(name+"/"+form, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				code := runWithIO(context.Background(), argsFor(name), strings.NewReader(""), &stdout, &stderr)
				if code != exitOK {
					t.Fatalf("exit code %d, want %d; stderr %q", code, exitOK, stderr.String())
				}
				want := "fw " + name + " —"
				if !strings.Contains(stdout.String(), want) || !strings.Contains(stdout.String(), "Example:") {
					t.Errorf("stdout %q does not carry the %q help with an example", stdout.String(), want)
				}
			})
		}
	}
}

func TestBadFlagErrorPointsAtHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runWithIO(context.Background(), []string{"size", "--no-such-flag"}, strings.NewReader(""), &stdout, &stderr)
	if code == exitOK {
		t.Fatal("exit code 0 for a bad flag, want non-zero")
	}
	if !strings.Contains(stderr.String(), "fw size --help") {
		t.Errorf("stderr %q does not point at fw size --help", stderr.String())
	}
}

// TestSingleDashHelpExitsZero guards #180: -h is help for a command, not an
// unknown flag, so new -h and import -h print their usage and exit 0.
func TestSingleDashHelpExitsZero(t *testing.T) {
	for _, name := range []string{"new", "import"} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runWithIO(context.Background(), []string{"--json", name, "-h"}, strings.NewReader(""), &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("exit code %d, want %d; stderr %q", code, exitOK, stderr.String())
			}
			if want := "fw " + name + " —"; !strings.Contains(stdout.String(), want) {
				t.Errorf("stdout %q does not carry the %q help", stdout.String(), want)
			}
		})
	}
}
