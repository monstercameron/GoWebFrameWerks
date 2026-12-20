//go:build !js || !wasm

package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// noSleepMarker allows one real-time sleep in a test file that does not use
// testing/synctest. It must sit on the call's line or on the line above and
// carry a reason after the marker.
const noSleepMarker = "fw:realtime"

// cmdNoSleep fails on time.Sleep calls in _test.go files that do not import
// testing/synctest, unless the call is marked fw:realtime with a reason.
func cmdNoSleep(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("no-sleep", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	violations, scanned, err := checkNoSleep(rootDir)
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintln(stdout, v)
		}
		return fmt.Errorf("no-sleep: %d time.Sleep call(s) in tests without testing/synctest; use synctest, a channel or a deadline-bounded wait, or mark a real-time wait with a %q comment that states why", len(violations), "// "+noSleepMarker+" <reason>")
	}
	fmt.Fprintf(stdout, "no-sleep: PASS (%d test files scanned)\n", scanned)
	return nil
}

// checkNoSleep walks rootDir and returns one "path:line: message" entry per
// violation, plus the number of _test.go files it parsed. The scan is
// AST-based, so a time.Sleep inside a string fixture or a comment is not a call
// and never counts.
func checkNoSleep(rootDir string) ([]string, int, error) {
	var violations []string
	scanned := 0
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", ".fw", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(rootDir, p)
		if err != nil {
			return err
		}
		found, err := noSleepViolations(filepath.ToSlash(rel), src)
		if err != nil {
			return err
		}
		scanned++
		violations = append(violations, found...)
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("scan test files: %w", err)
	}
	sort.Strings(violations)
	return violations, scanned, nil
}

// noSleepViolations reports the unmarked time.Sleep calls in one test file.
func noSleepViolations(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}

	timeName := ""
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		switch path {
		case "testing/synctest":
			return nil, nil
		case "time":
			timeName = "time"
			if imp.Name != nil {
				timeName = imp.Name.Name
			}
		}
	}
	if timeName == "" || timeName == "_" || timeName == "." {
		return nil, nil
	}

	// markers maps a line to whether its marker carries a reason.
	markers := make(map[int]bool)
	for _, group := range file.Comments {
		for _, c := range group.List {
			idx := strings.Index(c.Text, noSleepMarker)
			if idx < 0 {
				continue
			}
			reason := strings.TrimSpace(strings.TrimSuffix(c.Text[idx+len(noSleepMarker):], "*/"))
			line := fset.Position(c.Pos()).Line
			end := fset.Position(c.End()).Line
			for l := line; l <= end; l++ {
				markers[l] = reason != ""
			}
		}
	}

	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Sleep" {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != timeName {
			return true
		}
		line := fset.Position(call.Pos()).Line
		for _, l := range []int{line, line - 1} {
			hasReason, marked := markers[l]
			if !marked {
				continue
			}
			if !hasReason {
				out = append(out, fmt.Sprintf("%s:%d: %s needs a reason after the marker", name, l, noSleepMarker))
			}
			return true
		}
		out = append(out, fmt.Sprintf("%s:%d: time.Sleep in a test that does not use testing/synctest", name, line))
		return true
	})
	return out, nil
}
