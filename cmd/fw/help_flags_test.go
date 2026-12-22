package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// This file keeps `fw <cmd> --help` in step with the flags each command's
// parser accepts (#161). The parsers are hand-written switch statements, so
// the test reads their source with go/ast: every flag-looking string literal
// in a parser's case labels, ==/!= comparisons, call arguments and flag.FlagSet
// definitions is an accepted flag. The help printed by printCommandHelp must
// list exactly that set, once each, and its Usage and Example may only mention
// accepted flags.

// universalFlags are not per-command flags: help, version and the global
// --json and --config are handled before any command parser runs.
var universalFlags = map[string]bool{"--help": true, "-h": true, "--json": true, "--config": true, "--version": true}

// flagScope names code whose flag literals belong to one command. Dir is the
// package directory relative to cmd/fw. Func is the function to read. When Case
// is set, only the switch clauses labelled Case inside Func are read, which is
// how the inline cases of runWithIO and the subcommand switch of runWireCommand
// are covered.
type flagScope struct {
	Dir  string
	Func string
	Case string
}

// commandParser maps one dispatched command to the code that parses its flags.
// Every dispatched command must have an entry (TestParserTableCoversDispatch),
// so a new command cannot skip the drift check.
type commandParser struct {
	Scopes []flagScope
	// Rejected lists flag literals the parser refuses on purpose. They appear
	// in the source but are not accepted, so help must not list them.
	Rejected []string
}

var commandParsers = map[string]commandParser{
	"new":          {Scopes: []flagScope{{".", "parseNewFlags", ""}}},
	"add":          {Scopes: []flagScope{{"internal/tools", "ParseAddFlags", ""}}},
	"build":        {Scopes: []flagScope{{".", "parseBuildCommandFlags", ""}}},
	"release":      {Scopes: []flagScope{{".", "parseReleaseCommandFlags", ""}}},
	"replay":       {Scopes: []flagScope{{".", "parseReplayRunFlags", ""}}},
	"export":       {Scopes: []flagScope{{".", "parseExportFlagsWithPPR", ""}}},
	"deploy":       {Scopes: []flagScope{{".", "parseDeployFlags", ""}}},
	"generate":     {Scopes: []flagScope{{".", "runWithIO", "generate"}}},
	"audit":        {Scopes: []flagScope{{".", "runWithIO", "audit"}}},
	"test":         {Scopes: []flagScope{{".", "parseTestFlags", ""}}, Rejected: []string{"--watch"}},
	"soak":         {Scopes: []flagScope{{".", "parseSoakFlags", ""}}},
	"vet":          {Scopes: []flagScope{{".", "runWithIO", "vet"}}},
	"fix":          {Scopes: []flagScope{{".", "parseFixFlags", ""}}},
	"workbench":    {Scopes: []flagScope{{".", "parseWorkbenchFlags", ""}}},
	"doclint":      {Scopes: []flagScope{{".", "parseDocLintArgs", ""}}},
	"size":         {Scopes: []flagScope{{".", "parseSizeFlags", ""}}},
	"symbolicate":  {Scopes: []flagScope{{".", "parseSymbolicateFlags", ""}}},
	"buildreport":  {Scopes: []flagScope{{".", "runWithIO", "buildreport"}}},
	"reprobuild":   {Scopes: []flagScope{{".", "runWithIO", "reprobuild"}}},
	"doctor":       {Scopes: []flagScope{{".", "parseDoctorFlags", ""}}},
	"import":       {Scopes: []flagScope{{".", "runWithIO", "import"}}},
	"extract-i18n": {Scopes: []flagScope{{".", "parseExtractI18nFlags", ""}}},
	"gen-routes":   {Scopes: []flagScope{{".", "parseGenRoutesFlags", ""}}},
	"update":       {Scopes: []flagScope{{".", "parseUpdateFlags", ""}}},
	"version":      {Scopes: []flagScope{{".", "runWithIO", "version"}}},
	"check":        {Scopes: []flagScope{{".", "parseCheckFlags", ""}}},
	"serve":        {Scopes: []flagScope{{".", "runWireCommand", "serve"}}},
	"status":       {Scopes: []flagScope{{".", "runWireCommand", "status"}}},
	"migrate":      {Scopes: []flagScope{{".", "runWireCommand", "migrate"}}},
	"dev":          {Scopes: []flagScope{{".", "parseDevFlags", ""}}},
	"browser":      {Scopes: []flagScope{{".", "parseBrowserOpenFlags", ""}}},
	"debug":        {Scopes: []flagScope{{".", "parseDebugArgs", ""}}},
	"mcp":          {Scopes: []flagScope{{".", "runWithIO", "mcp"}}},
	// help takes a command name, not flags.
	"help": {},
}

var (
	flagLiteral    = regexp.MustCompile(`^(--?[a-z][a-z0-9-]*)(=.*)?$`)
	flagInText     = regexp.MustCompile(`-{1,2}[a-z][a-z0-9-]*`)
	longFlagInLine = regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	flagNameShape  = regexp.MustCompile(`^--?[a-z][a-z0-9-]*$`)
	flagMethods    = map[string]bool{"Bool": true, "String": true, "Int": true, "Int64": true, "Uint": true, "Uint64": true, "Float64": true, "Duration": true, "Func": true, "Var": true, "BoolVar": true, "StringVar": true, "IntVar": true, "Int64Var": true, "UintVar": true, "Uint64Var": true, "Float64Var": true, "DurationVar": true, "TextVar": true}
)

// parseDirFiles parses the non-test Go files of a directory, without type
// checking, so the parser source can be read as written.
func parseDirFiles(t *testing.T, dir string) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
	}
	return files
}

// funcDecls returns every top-level function or method named name.
func funcDecls(files []*ast.File, name string) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == name && fd.Body != nil {
				out = append(out, fd)
			}
		}
	}
	return out
}

func importsFlag(f *ast.File) bool {
	for _, imp := range f.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err == nil && p == "flag" {
			return true
		}
	}
	return false
}

// stringLit returns the unquoted value of a string literal expression.
func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// addFlagLiteral records s when it is a flag name, with any =value dropped.
func addFlagLiteral(s string, into map[string]bool) {
	if m := flagLiteral.FindStringSubmatch(s); m != nil {
		into[m[1]] = true
	}
}

// flagLiteralsIn records the flag literals under node that a parser compares
// or passes on: case labels, ==/!= operands, call arguments, and the names
// given to a flag.FlagSet when the file imports "flag".
func flagLiteralsIn(file *ast.File, node ast.Node, into map[string]bool) {
	useFlag := importsFlag(file)
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CaseClause:
			for _, e := range x.List {
				if s, ok := stringLit(e); ok {
					addFlagLiteral(s, into)
				}
			}
		case *ast.BinaryExpr:
			if x.Op == token.EQL || x.Op == token.NEQ {
				for _, e := range []ast.Expr{x.X, x.Y} {
					if s, ok := stringLit(e); ok {
						addFlagLiteral(s, into)
					}
				}
			}
		case *ast.CallExpr:
			for _, a := range x.Args {
				if s, ok := stringLit(a); ok {
					addFlagLiteral(s, into)
				}
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && useFlag && flagMethods[sel.Sel.Name] {
				idx := 0
				if strings.HasSuffix(sel.Sel.Name, "Var") {
					idx = 1
				}
				if len(x.Args) > idx {
					if s, ok := stringLit(x.Args[idx]); ok {
						addFlagLiteral(s, into)
					}
				}
			}
		}
		return true
	})
}

// acceptedFlags reads a command's parser source and returns the flags it
// accepts, minus the universal flags and the parser's rejected ones.
func acceptedFlags(t *testing.T, cmd string, p commandParser) map[string]bool {
	t.Helper()
	scan := map[string]bool{}
	for _, sc := range p.Scopes {
		files := parseDirFiles(t, sc.Dir)
		decls := funcDecls(files, sc.Func)
		if len(decls) == 0 {
			t.Fatalf("command %q: parser function %s not found in %s", cmd, sc.Func, sc.Dir)
		}
		for _, file := range files {
			for _, fd := range funcDecls([]*ast.File{file}, sc.Func) {
				if sc.Case == "" {
					flagLiteralsIn(file, fd.Body, scan)
					continue
				}
				found := false
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					cc, ok := n.(*ast.CaseClause)
					if !ok || !caseHasLabel(cc, sc.Case) {
						return true
					}
					found = true
					for _, s := range cc.Body {
						flagLiteralsIn(file, s, scan)
					}
					return true
				})
				if !found {
					t.Fatalf("command %q: %s has no case %q", cmd, sc.Func, sc.Case)
				}
			}
		}
	}
	for _, r := range p.Rejected {
		if !scan[r] {
			t.Errorf("command %q: rejected flag %s is not in its parser source; remove it from commandParsers", cmd, r)
		}
		delete(scan, r)
	}
	for f := range universalFlags {
		delete(scan, f)
	}
	return scan
}

func caseHasLabel(cc *ast.CaseClause, label string) bool {
	for _, e := range cc.List {
		if s, ok := stringLit(e); ok && s == label {
			return true
		}
	}
	return false
}

// dispatchReach returns the names of functions and methods that the dispatch
// clauses for cmd in runWithIO reach, following calls within package main.
func dispatchReach(t *testing.T, cmd string) map[string]bool {
	t.Helper()
	files := parseDirFiles(t, ".")
	decls := map[string][]*ast.FuncDecl{}
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				decls[fd.Name.Name] = append(decls[fd.Name.Name], fd)
			}
		}
	}
	var queue []string
	for _, fd := range decls["runWithIO"] {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if cc, ok := n.(*ast.CaseClause); ok && caseHasLabel(cc, cmd) {
				queue = append(queue, callNames(cc)...)
			}
			return true
		})
	}
	reach := map[string]bool{"runWithIO": true}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if reach[name] {
			continue
		}
		reach[name] = true
		for _, fd := range decls[name] {
			queue = append(queue, callNames(fd.Body)...)
		}
	}
	return reach
}

// callNames lists the called identifiers and selector names under node.
func callNames(node ast.Node) []string {
	var out []string
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			out = append(out, fn.Name)
		case *ast.SelectorExpr:
			out = append(out, fn.Sel.Name)
		}
		return true
	})
	return out
}

// printedFlags returns the flag names that printCommandHelp prints in its
// Flags section, with aliases such as "-t, --template" split apart.
func printedFlags(t *testing.T, cmd string) []string {
	t.Helper()
	h, ok := helpFor(cmd)
	if !ok {
		t.Fatalf("command %q has no help", cmd)
	}
	var buf bytes.Buffer
	printCommandHelp(&buf, cmd, h)
	var names []string
	inFlags := false
	for _, line := range strings.Split(buf.String(), "\n") {
		if line == "Flags:" {
			inFlags = true
			continue
		}
		if !inFlags {
			continue
		}
		if line == "" {
			break
		}
		col := strings.TrimLeft(line, " ")
		if i := strings.Index(col, "  "); i >= 0 {
			col = col[:i]
		}
		for _, tok := range strings.Split(col, ", ") {
			if tok = strings.TrimSpace(tok); tok != "" {
				names = append(names, tok)
			}
		}
	}
	return names
}

// flagsInText returns the flags a Usage or Example string mentions. A flag
// must start the string or follow a space, bracket, pipe or parenthesis, so
// words such as github-pages are not read as flags.
func flagsInText(s string) []string {
	var out []string
	for _, loc := range flagInText.FindAllStringIndex(s, -1) {
		if loc[0] > 0 && !strings.ContainsRune(" \t[|(", rune(s[loc[0]-1])) {
			continue
		}
		out = append(out, s[loc[0]:loc[1]])
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func setOf(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// TestParserTableCoversDispatch fails when a command is dispatched, has help,
// or is in the parser table only on some of those lists, and when a parser
// function is not reached from that command's dispatch clause.
func TestParserTableCoversDispatch(t *testing.T) {
	dispatched := setOf(dispatchedCommands(t))
	for _, cmd := range dispatchedCommands(t) {
		if _, ok := commandParsers[cmd]; !ok {
			t.Errorf("dispatched command %q has no entry in commandParsers (help_flags_test.go)", cmd)
		}
	}
	for cmd := range commandParsers {
		if cmd != "help" && !dispatched[cmd] {
			t.Errorf("commandParsers lists %q, which runWithIO does not dispatch", cmd)
		}
	}
	for cmd := range commandHelps {
		if _, ok := commandParsers[cmd]; !ok {
			t.Errorf("command %q has help but no commandParsers entry", cmd)
		}
	}
	for cmd, p := range commandParsers {
		if len(p.Scopes) == 0 {
			continue
		}
		reach := dispatchReach(t, cmd)
		for _, sc := range p.Scopes {
			if !reach[sc.Func] {
				t.Errorf("command %q: parser function %s is not reached from its dispatch in runWithIO; fix commandParsers", cmd, sc.Func)
			}
		}
	}
}

// TestHelpFlagsMatchParsers compares the flags each command's help prints with
// the flags its parser accepts, in both directions, and checks Usage and
// Example.
func TestHelpFlagsMatchParsers(t *testing.T) {
	for _, cmd := range sortedKeys(setOf(dispatchedCommands(t))) {
		t.Run(cmd, func(t *testing.T) { checkCommandHelp(t, cmd) })
	}
	t.Run("help", func(t *testing.T) { checkCommandHelp(t, "help") })
}

func checkCommandHelp(t *testing.T, cmd string) {
	accepted := acceptedFlags(t, cmd, commandParsers[cmd])
	printed := printedFlags(t, cmd)

	seen := map[string]bool{}
	for _, name := range printed {
		if !flagNameShape.MatchString(name) {
			t.Errorf("help for %q prints %q, which is not a flag name", cmd, name)
		}
		if seen[name] {
			t.Errorf("help for %q lists %s more than once", cmd, name)
		}
		seen[name] = true
	}
	listed := setOf(printed)
	for _, f := range sortedKeys(accepted) {
		if !listed[f] {
			t.Errorf("fw %s accepts %s, but its help does not list it", cmd, f)
		}
	}
	for _, f := range printed {
		if !accepted[f] && !universalFlags[f] {
			t.Errorf("fw %s help lists %s, which its parser does not accept", cmd, f)
		}
	}

	h, _ := helpFor(cmd)
	for label, text := range map[string]string{"Usage": h.Usage, "Example": h.Example} {
		for _, f := range flagsInText(text) {
			if !accepted[f] && !universalFlags[f] {
				t.Errorf("fw %s %s mentions %s, which its parser does not accept", cmd, label, f)
			}
		}
	}
}

// parserDefaults are defaults the parser itself sets, read by calling it with
// no arguments. Each must match the Default the help prints for that flag. A
// default that lives outside the parser (such as the --lane default, applied by
// the test runner) is not listed here.
var parserDefaults = []struct {
	cmd, flag string
	parsed    func() string
}{
	{"soak", "--seed", func() string { o, _ := parseSoakFlags(nil); return fmt.Sprint(o.Seed) }},
	{"soak", "--interval-ms", func() string { o, _ := parseSoakFlags(nil); return fmt.Sprint(o.IntervalMs) }},
	{"soak", "--duration", func() string { o, _ := parseSoakFlags(nil); return o.Duration.String() }},
	{"soak", "--actions", func() string { o, _ := parseSoakFlags(nil); return fmt.Sprint(o.Actions) }},
	{"test", "--timeout", func() string { o, _ := parseTestFlags(nil); return o.Browser.Timeout.String() }},
	{"workbench", "--addr", func() string { addr, _, _, _ := parseWorkbenchFlags(nil, "/w"); return addr }},
	{"gen-routes", "--out", func() string {
		out, _, _ := parseGenRoutesFlags(nil, "/w")
		rel, err := filepath.Rel("/w", out)
		if err != nil {
			return out
		}
		return rel
	}},
	{"gen-routes", "--package", func() string { _, pkg, _ := parseGenRoutesFlags(nil, "/w"); return pkg }},
	{"new", "--table", func() string {
		_, opts, _ := parseNewFlags([]string{"--template=crud", "shop"})
		return opts.Table
	}},
	{"fix", "--write", func() string { write, _, _ := parseFixFlags(nil, "/w"); return fmt.Sprint(write) }},
	{"fix", "--dry-run", func() string { write, _, _ := parseFixFlags(nil, "/w"); return fmt.Sprint(!write) }},
	{"check", "--experimental", func() string { c, _ := parseCheckFlags(nil); return fmt.Sprint(c.Experimental) }},
	{"deploy", "--dry-run", func() string { d, _ := parseDeployFlags(nil, "/w", config.Config{}); return fmt.Sprint(d.DryRun) }},
	{"update", "--dry-run", func() string { u, _ := parseUpdateFlags(nil); return fmt.Sprint(u.DryRun) }},
	{"dev", "--prod-parity", func() string { d, _ := parseDevFlags(nil); return fmt.Sprint(d.prodParity) }},
	{"dev", "--browser", func() string { d, _ := parseDevFlags(nil); return fmt.Sprint(d.browser) }},
	{"release", "--docker", func() string { docker, _, _, _, _, _ := parseReleaseCommandFlags(nil); return fmt.Sprint(docker) }},
	{"build", "--fast-no-dwarf", func() string { _, fast, _, _, _, _, _, _ := parseBuildCommandFlags(nil); return fmt.Sprint(fast) }},
	{"build", "--islands", func() string { _, _, _, _, islands, _, _, _ := parseBuildCommandFlags(nil); return fmt.Sprint(islands) }},
	{"export", "--ppr", func() string {
		_, ppr, _ := parseExportFlagsWithPPR(nil, "/w", config.Config{})
		return fmt.Sprint(ppr.Enabled)
	}},
	{"browser", "--reduced-motion", func() string {
		var req mcpserver.BrowserOpenRequest
		parseBrowserOpenFlags(nil, &req)
		return fmt.Sprint(req.ReducedMotion)
	}},
}

// normalizeDefault makes equal durations compare equal, so "60s" and the
// parser's time.Duration string "1m0s" agree.
func normalizeDefault(s string) string {
	if d, err := time.ParseDuration(s); err == nil {
		return d.String()
	}
	return s
}

func TestHelpDefaultsMatchParsers(t *testing.T) {
	for _, c := range parserDefaults {
		t.Run(c.cmd+c.flag, func(t *testing.T) {
			h, ok := helpFor(c.cmd)
			if !ok {
				t.Fatalf("no help for %q", c.cmd)
			}
			var found *helpFlag
			for i := range h.Flags {
				for _, tok := range strings.Split(h.Flags[i].Name, ", ") {
					if tok == c.flag {
						found = &h.Flags[i]
					}
				}
			}
			if found == nil {
				t.Fatalf("fw %s help does not list %s, so its default cannot be checked", c.cmd, c.flag)
			}
			want := c.parsed()
			if got := found.Default; normalizeDefault(got) != normalizeDefault(want) {
				t.Errorf("fw %s %s: help says default %q, the parser gives %q", c.cmd, c.flag, got, want)
			}
		})
	}
}

// TestPrintedUsageFlagsAccepted checks the command summary that `fw help`
// prints: each command's line may only mention flags its parser accepts.
func TestPrintedUsageFlagsAccepted(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	accepted := map[string]map[string]bool{}
	for _, line := range strings.Split(buf.String(), "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		cmd := fields[0]
		p, ok := commandParsers[cmd]
		if !ok {
			continue
		}
		if accepted[cmd] == nil {
			accepted[cmd] = acceptedFlags(t, cmd, p)
		}
		for _, f := range longFlagInLine.FindAllString(line, -1) {
			if !accepted[cmd][f] && !universalFlags[f] {
				t.Errorf("the fw help summary for %q mentions %s, which its parser does not accept", cmd, f)
			}
		}
	}
}

// TestTestRejectsWatch backs the Rejected entry for fw test: the parser really
// refuses --watch, so help must not offer it.
func TestTestRejectsWatch(t *testing.T) {
	if _, msg := parseTestFlags([]string{"--watch"}); msg == "" {
		t.Fatal("fw test accepted --watch; remove it from commandParsers.Rejected and document it")
	}
}
