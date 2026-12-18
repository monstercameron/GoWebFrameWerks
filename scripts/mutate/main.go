//go:build !js || !wasm

// Command mutate runs a lightweight, zero-dependency Go AST mutation testing
// runner using temporary go test -overlay JSON files so the working tree is
// never modified.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Kind identifies the category of an AST mutation.
type Kind string

const (
	KindRelational Kind = "relational"
	KindLogical    Kind = "logical"
	KindBool       Kind = "bool"
	KindArithmetic Kind = "arithmetic"
	KindNegateCond Kind = "negate_cond"
)

// Status represents the execution outcome of a single mutant.
type Status string

const (
	StatusKilled       Status = "killed"
	StatusSurvived     Status = "survived"
	StatusTimedOut     Status = "timed_out"
	StatusCompileError Status = "compile_error"
)

// Config configures a mutation testing run.
type Config struct {
	Pkg          string
	WorkDir      string
	Max          int
	Sample       int
	Seed         int64
	SeedSet      bool
	Workers      int
	Timeout      time.Duration
	JSON         bool
	Verbose      bool
	SkipBaseline bool
	FailUnder    float64
}

// Mutant describes a single source-level AST mutation.
type Mutant struct {
	ID          int    `json:"id"`
	File        string `json:"file"`
	RelFile     string `json:"rel_file"`
	Line        int    `json:"line"`
	Column      int    `json:"column"`
	Kind        Kind   `json:"kind"`
	Before      string `json:"before"`
	After       string `json:"after"`
	Description string `json:"description"`

	startOffset int
	endOffset   int
	replacement string
}

// MutantResult captures the outcome of running tests against one Mutant.
type MutantResult struct {
	Mutant     Mutant `json:"mutant"`
	Status     Status `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

// SurvivingMutant summarizes a mutant that was not caught by tests.
type SurvivingMutant struct {
	ID          int    `json:"id"`
	Location    string `json:"location"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Column      int    `json:"column"`
	Kind        Kind   `json:"kind"`
	Before      string `json:"before"`
	After       string `json:"after"`
	Description string `json:"description"`
}

// Summary holds aggregate metrics for a mutation testing run.
type Summary struct {
	Package         string  `json:"package"`
	TotalDiscovered int     `json:"total_discovered"`
	Tested          int     `json:"tested"`
	Killed          int     `json:"killed"`
	Survived        int     `json:"survived"`
	TimedOut        int     `json:"timed_out"`
	CompileErrors   int     `json:"compile_errors"`
	MutationScore   float64 `json:"mutation_score"`
	DurationMS      int64   `json:"duration_ms"`
	Seed            int64   `json:"seed,omitempty"`
}

// Report is the full output of a mutation testing run.
type Report struct {
	Summary   Summary           `json:"summary"`
	Surviving []SurvivingMutant `json:"surviving"`
	Results   []MutantResult    `json:"results,omitempty"`
}

type pkgInfo struct {
	Dir        string   `json:"Dir"`
	ImportPath string   `json:"ImportPath"`
	GoFiles    []string `json:"GoFiles"`
}

type overlayConfig struct {
	Replace map[string]string `json:"Replace"`
}

func main() {
	cfg := parseFlags(os.Args[1:])

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	report, err := run(ctx, cfg, os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mutate: %v\n", err)
		os.Exit(1)
	}

	if cfg.JSON {
		if err := formatJSONReport(os.Stdout, report); err != nil {
			fmt.Fprintf(os.Stderr, "mutate: write json: %v\n", err)
			os.Exit(1)
		}
	} else {
		formatHumanReport(os.Stdout, report)
	}

	if cfg.FailUnder > 0 && report.Summary.MutationScore < cfg.FailUnder {
		fmt.Fprintf(os.Stderr, "mutate: score %.2f%% is below -fail-under=%.2f%%\n", report.Summary.MutationScore, cfg.FailUnder)
		os.Exit(2)
	}
}

func parseFlags(args []string) Config {
	fs := flag.NewFlagSet("mutate", flag.ExitOnError)
	var cfg Config
	fs.StringVar(&cfg.Pkg, "pkg", ".", "target Go package path or import path")
	fs.StringVar(&cfg.WorkDir, "dir", "", "working directory for resolving package and running go test")
	fs.IntVar(&cfg.Max, "max", 0, "maximum number of mutants to execute (0 = unlimited)")
	fs.IntVar(&cfg.Sample, "sample", 0, "deterministic sample size of mutants to execute (0 = disabled)")
	fs.Int64Var(&cfg.Seed, "seed", 0, "PRNG seed for deterministic mutant sampling")
	fs.IntVar(&cfg.Workers, "workers", 4, "maximum concurrent go test workers")
	fs.DurationVar(&cfg.Timeout, "timeout", 15*time.Second, "per-mutant go test timeout")
	fs.BoolVar(&cfg.JSON, "json", false, "emit JSON report")
	fs.BoolVar(&cfg.Verbose, "verbose", false, "print per-mutant execution results")
	fs.BoolVar(&cfg.SkipBaseline, "skip-baseline", false, "skip baseline go test pre-flight check")
	fs.Float64Var(&cfg.FailUnder, "fail-under", 0, "fail with exit code 2 if mutation score is below threshold")

	_ = fs.Parse(normalizeArgs(args))
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "seed" {
			cfg.SeedSet = true
		}
	})
	if cfg.Workers < 1 {
		cfg.Workers = 1
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return cfg
}

// normalizeArgs rejoins `-flag=` + `value` pairs split by Windows PowerShell
// when an unquoted value begins with `.` or `/` (e.g. `-pkg=./sanitize`).
func normalizeArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") && strings.HasSuffix(arg, "=") && len(arg) > 2 &&
			i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			out = append(out, arg+args[i+1])
			i++
			continue
		}
		out = append(out, arg)
	}
	return out
}

func run(ctx context.Context, cfg Config, stdout, stderr io.Writer) (Report, error) {
	start := time.Now()
	workDir := cfg.WorkDir
	if workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return Report{}, fmt.Errorf("getwd: %w", err)
		}
		workDir = wd
	}

	info, err := resolvePackage(ctx, workDir, cfg.Pkg)
	if err != nil {
		return Report{}, err
	}

	if !cfg.SkipBaseline {
		if err := runBaseline(ctx, workDir, cfg.Pkg, cfg.Timeout); err != nil {
			return Report{}, err
		}
	}

	discovered, sources, err := discoverPackageMutants(info, workDir)
	if err != nil {
		return Report{}, err
	}

	selected := selectMutants(discovered, cfg.Max, cfg.Sample, cfg.Seed, cfg.SeedSet)
	if !cfg.JSON && cfg.Verbose {
		fmt.Fprintf(stderr, "mutate: discovered %d mutants in %s, testing %d with %d workers\n",
			len(discovered), info.ImportPath, len(selected), cfg.Workers)
	}

	results, err := executeMutants(ctx, cfg, workDir, info, selected, sources, stderr)
	if err != nil {
		return Report{}, err
	}

	report := buildReport(cfg, info, len(discovered), results, time.Since(start))
	return report, nil
}

func resolvePackage(ctx context.Context, workDir, pkg string) (pkgInfo, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-json", pkg)
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return pkgInfo{}, fmt.Errorf("go list -json %s failed: %w\n%s", pkg, err, strings.TrimSpace(string(out)))
	}
	var info pkgInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return pkgInfo{}, fmt.Errorf("decode go list output: %w", err)
	}
	if info.Dir == "" {
		return pkgInfo{}, fmt.Errorf("package %q resolved to empty directory", pkg)
	}
	return info, nil
}

func runBaseline(ctx context.Context, workDir, pkg string, timeout time.Duration) error {
	runCtx, cancel := context.WithTimeout(ctx, timeout+15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "go", "test", "-vet=off", "-count=1", fmt.Sprintf("-timeout=%s", timeout), pkg)
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("baseline tests failed for %s: %w\n%s", pkg, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func discoverPackageMutants(info pkgInfo, workDir string) ([]Mutant, map[string][]byte, error) {
	files := append([]string(nil), info.GoFiles...)
	sort.Strings(files)

	var all []Mutant
	sources := make(map[string][]byte, len(files))

	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		absPath := filepath.Join(info.Dir, name)
		relPath := relativeDisplayPath(workDir, absPath)

		mutants, src, err := discoverMutantsInFile(absPath, relPath)
		if err != nil {
			return nil, nil, err
		}
		if len(mutants) > 0 {
			sources[absPath] = src
			all = append(all, mutants...)
		}
	}
	return all, sources, nil
}

func relativeDisplayPath(workDir, absPath string) string {
	if workDir != "" {
		if rel, err := filepath.Rel(workDir, absPath); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.Base(absPath)
}

func discoverMutantsInFile(absPath, displayPath string) ([]Mutant, []byte, error) {
	if strings.HasSuffix(absPath, "_test.go") {
		return nil, nil, nil
	}
	src, err := os.ReadFile(absPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", absPath, err)
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, absPath, src, parser.ParseComments)
	if err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", absPath, err)
	}
	if isGeneratedFile(file) {
		return nil, nil, nil
	}

	tf := fset.File(file.Pos())
	if tf == nil {
		return nil, nil, fmt.Errorf("missing token.File for %s", absPath)
	}

	var mutants []Mutant
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		strVars := collectFuncStringVars(fn.Type, fn.Body)
		mutants = append(mutants, walkStmtMutants(fset, tf, src, absPath, displayPath, fn.Body, strVars)...)
	}

	return mutants, src, nil
}

// isGeneratedFile checks the canonical Go generated-code marker in comments.
func isGeneratedFile(f *ast.File) bool {
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			text := strings.TrimSuffix(c.Text, "\r")
			if strings.HasPrefix(text, "// Code generated ") && strings.HasSuffix(text, " DO NOT EDIT.") {
				return true
			}
		}
	}
	return false
}

// collectFuncStringVars gathers local and parameter identifiers obviously typed
// as string so arithmetic + -> - avoids futile string concatenation mutants.
func collectFuncStringVars(ft *ast.FuncType, body *ast.BlockStmt) map[string]bool {
	vars := make(map[string]bool)
	if ft != nil && ft.Params != nil {
		for _, field := range ft.Params.List {
			if isStringTypeExpr(field.Type) {
				for _, name := range field.Names {
					vars[name.Name] = true
				}
			}
		}
	}
	if body == nil {
		return vars
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ValueSpec:
			if isStringTypeExpr(node.Type) {
				for _, name := range node.Names {
					vars[name.Name] = true
				}
			}
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE && len(node.Lhs) == len(node.Rhs) {
				for i, lhs := range node.Lhs {
					ident, ok := lhs.(*ast.Ident)
					if ok && looksLikeStringExpr(node.Rhs[i], vars) {
						vars[ident.Name] = true
					}
				}
			}
		}
		return true
	})
	return vars
}

func isStringTypeExpr(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "string"
}

func looksLikeStringExpr(expr ast.Expr, strVars map[string]bool) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING
	case *ast.Ident:
		return strVars[e.Name]
	case *ast.ParenExpr:
		return looksLikeStringExpr(e.X, strVars)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return looksLikeStringExpr(e.X, strVars) || looksLikeStringExpr(e.Y, strVars)
		}
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && id.Name == "string" {
			return true
		}
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				switch pkg.Name {
				case "strings", "strconv":
					return true
				case "fmt":
					return strings.HasPrefix(sel.Sel.Name, "Sprint")
				}
			}
		}
	}
	return false
}

func walkStmtMutants(
	fset *token.FileSet,
	tf *token.File,
	src []byte,
	absPath, displayPath string,
	root ast.Node,
	strVars map[string]bool,
) []Mutant {
	var mutants []Mutant
	var stack []ast.Node

	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return false
		}

		// Skip compile-time declarations and array type lengths.
		if gd, ok := n.(*ast.GenDecl); ok && (gd.Tok == token.CONST || gd.Tok == token.TYPE) {
			return false
		}
		if arr, ok := n.(*ast.ArrayType); ok {
			if arr.Elt != nil {
				mutants = append(mutants, walkStmtMutants(fset, tf, src, absPath, displayPath, arr.Elt, strVars)...)
			}
			return false
		}

		var parent ast.Node
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		stack = append(stack, n)

		switch node := n.(type) {
		case *ast.BinaryExpr:
			if m, ok := binaryMutant(fset, tf, src, absPath, displayPath, node, strVars); ok {
				mutants = append(mutants, m)
			}
		case *ast.Ident:
			if m, ok := boolIdentMutant(fset, tf, src, absPath, displayPath, node, parent); ok {
				mutants = append(mutants, m)
			}
		case *ast.IfStmt:
			if m, ok := ifCondMutant(fset, tf, src, absPath, displayPath, node); ok {
				mutants = append(mutants, m)
			}
		}
		return true
	})

	return mutants
}

func binaryMutant(
	fset *token.FileSet,
	tf *token.File,
	src []byte,
	absPath, displayPath string,
	expr *ast.BinaryExpr,
	strVars map[string]bool,
) (Mutant, bool) {
	var kind Kind
	var after string

	switch expr.Op {
	case token.EQL:
		kind, after = KindRelational, "!="
	case token.NEQ:
		kind, after = KindRelational, "=="
	case token.LSS:
		kind, after = KindRelational, "<="
	case token.LEQ:
		kind, after = KindRelational, "<"
	case token.GTR:
		kind, after = KindRelational, ">="
	case token.GEQ:
		kind, after = KindRelational, ">"
	case token.LAND:
		kind, after = KindLogical, "||"
	case token.LOR:
		kind, after = KindLogical, "&&"
	case token.ADD:
		if looksLikeStringExpr(expr.X, strVars) || looksLikeStringExpr(expr.Y, strVars) {
			return Mutant{}, false
		}
		kind, after = KindArithmetic, "-"
	case token.SUB:
		kind, after = KindArithmetic, "+"
	default:
		return Mutant{}, false
	}

	before := expr.Op.String()
	opOffset := tf.Offset(expr.OpPos)
	endOffset := opOffset + len(before)
	if opOffset < 0 || endOffset > len(src) {
		return Mutant{}, false
	}

	replacement := after
	// Avoid turning `a+-b` into `a--b` (syntax error) when flipping + <-> -.
	if kind == KindArithmetic {
		prevIsSign := opOffset > 0 && (src[opOffset-1] == '+' || src[opOffset-1] == '-')
		nextIsSign := endOffset < len(src) && (src[endOffset] == '+' || src[endOffset] == '-')
		if prevIsSign || nextIsSign {
			replacement = " " + after + " "
		}
	}

	pos := fset.Position(expr.OpPos)
	snippet := formatSingleLine(fset, expr)
	return Mutant{
		File:        absPath,
		RelFile:     displayPath,
		Line:        pos.Line,
		Column:      pos.Column,
		Kind:        kind,
		Before:      before,
		After:       after,
		Description: fmt.Sprintf("%s -> %s in %s", before, after, snippet),
		startOffset: opOffset,
		endOffset:   endOffset,
		replacement: replacement,
	}, true
}

func boolIdentMutant(
	fset *token.FileSet,
	tf *token.File,
	src []byte,
	absPath, displayPath string,
	ident *ast.Ident,
	parent ast.Node,
) (Mutant, bool) {
	if ident.Name != "true" && ident.Name != "false" {
		return Mutant{}, false
	}
	// Avoid mutating non-value identifier positions.
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		if p.Sel == ident {
			return Mutant{}, false
		}
	case *ast.Field:
		return Mutant{}, false
	case *ast.KeyValueExpr:
		if p.Key == ident {
			return Mutant{}, false
		}
	case *ast.AssignStmt:
		if p.Tok == token.DEFINE {
			for _, lhs := range p.Lhs {
				if lhs == ident {
					return Mutant{}, false
				}
			}
		}
	}

	after := "false"
	if ident.Name == "false" {
		after = "true"
	}

	startOffset := tf.Offset(ident.Pos())
	endOffset := tf.Offset(ident.End())
	if startOffset < 0 || endOffset > len(src) {
		return Mutant{}, false
	}

	pos := fset.Position(ident.Pos())
	lineText := extractLineText(src, pos.Line)
	return Mutant{
		File:        absPath,
		RelFile:     displayPath,
		Line:        pos.Line,
		Column:      pos.Column,
		Kind:        KindBool,
		Before:      ident.Name,
		After:       after,
		Description: fmt.Sprintf("%s -> %s in %s", ident.Name, after, lineText),
		startOffset: startOffset,
		endOffset:   endOffset,
		replacement: after,
	}, true
}

func ifCondMutant(
	fset *token.FileSet,
	tf *token.File,
	src []byte,
	absPath, displayPath string,
	stmt *ast.IfStmt,
) (Mutant, bool) {
	if stmt.Cond == nil {
		return Mutant{}, false
	}
	// Relational comparisons are already mutated directly (== <-> !=, etc.);
	// negating `if a == b` into `if !(a == b)` would produce an equivalent mutant.
	if bin, ok := stmt.Cond.(*ast.BinaryExpr); ok && isRelationalOp(bin.Op) {
		return Mutant{}, false
	}

	condStart := tf.Offset(stmt.Cond.Pos())
	condEnd := tf.Offset(stmt.Cond.End())
	if condStart < 0 || condEnd > len(src) {
		return Mutant{}, false
	}

	beforeCond := formatSingleLine(fset, stmt.Cond)
	var replacement string
	var afterCond string

	if un, ok := stmt.Cond.(*ast.UnaryExpr); ok && un.Op == token.NOT {
		xStart := tf.Offset(un.X.Pos())
		xEnd := tf.Offset(un.X.End())
		if xStart < 0 || xEnd > len(src) {
			return Mutant{}, false
		}
		inner := string(src[xStart:xEnd])
		// Keep a space after `if` when original source wrote `if!cond`.
		if condStart > 0 && isIdentByte(src[condStart-1]) {
			replacement = " " + inner
		} else {
			replacement = inner
		}
		afterCond = formatSingleLine(fset, un.X)
	} else {
		condSrc := string(src[condStart:condEnd])
		if needsNegationParens(stmt.Cond) {
			replacement = "!(" + condSrc + ")"
			afterCond = "!(" + beforeCond + ")"
		} else {
			replacement = "!" + condSrc
			afterCond = "!" + beforeCond
		}
	}

	pos := fset.Position(stmt.Cond.Pos())
	return Mutant{
		File:        absPath,
		RelFile:     displayPath,
		Line:        pos.Line,
		Column:      pos.Column,
		Kind:        KindNegateCond,
		Before:      "if " + beforeCond,
		After:       "if " + afterCond,
		Description: fmt.Sprintf("if %s -> if %s", beforeCond, afterCond),
		startOffset: condStart,
		endOffset:   condEnd,
		replacement: replacement,
	}, true
}

func isRelationalOp(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	default:
		return false
	}
}

func needsNegationParens(expr ast.Expr) bool {
	switch expr.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.CallExpr, *ast.ParenExpr:
		return false
	default:
		return true
	}
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func formatSingleLine(fset *token.FileSet, node ast.Node) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, node); err != nil {
		return ""
	}
	s := strings.Join(strings.Fields(buf.String()), " ")
	if len(s) > 72 {
		return s[:69] + "..."
	}
	return s
}

func extractLineText(src []byte, lineNum int) string {
	if lineNum < 1 {
		return ""
	}
	lines := bytes.Split(src, []byte{'\n'})
	if lineNum > len(lines) {
		return ""
	}
	s := strings.TrimSpace(string(lines[lineNum-1]))
	if len(s) > 72 {
		return s[:69] + "..."
	}
	return s
}

func selectMutants(mutants []Mutant, max, sample int, seed int64, seedSet bool) []Mutant {
	ordered := make([]Mutant, len(mutants))
	copy(ordered, mutants)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].RelFile != ordered[j].RelFile {
			return ordered[i].RelFile < ordered[j].RelFile
		}
		if ordered[i].startOffset != ordered[j].startOffset {
			return ordered[i].startOffset < ordered[j].startOffset
		}
		if ordered[i].Kind != ordered[j].Kind {
			return ordered[i].Kind < ordered[j].Kind
		}
		return ordered[i].After < ordered[j].After
	})

	if sample > 0 || seedSet {
		rng := rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15))
		rng.Shuffle(len(ordered), func(i, j int) {
			ordered[i], ordered[j] = ordered[j], ordered[i]
		})
	}

	limit := len(ordered)
	if sample > 0 && sample < limit {
		limit = sample
	}
	if max > 0 && max < limit {
		limit = max
	}

	selected := ordered[:limit]
	for i := range selected {
		selected[i].ID = i + 1
	}
	return selected
}

func applyMutant(src []byte, m Mutant) []byte {
	out := make([]byte, 0, len(src)-(m.endOffset-m.startOffset)+len(m.replacement))
	out = append(out, src[:m.startOffset]...)
	out = append(out, m.replacement...)
	out = append(out, src[m.endOffset:]...)
	return out
}

func buildOverlayJSON(origAbsPath, mutatedAbsPath string) ([]byte, error) {
	cfg := overlayConfig{
		Replace: map[string]string{
			origAbsPath: mutatedAbsPath,
		},
	}
	return json.Marshal(cfg)
}

func executeMutants(
	ctx context.Context,
	cfg Config,
	workDir string,
	info pkgInfo,
	mutants []Mutant,
	sources map[string][]byte,
	stderr io.Writer,
) ([]MutantResult, error) {
	results := make([]MutantResult, len(mutants))
	if len(mutants) == 0 {
		return results, nil
	}

	tmpRoot, err := os.MkdirTemp("", "fw-mutate-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpRoot)

	workers := cfg.Workers
	if workers > len(mutants) {
		workers = len(mutants)
	}

	var next atomic.Int64
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				idx := int(next.Add(1) - 1)
				if idx >= len(mutants) {
					return
				}
				m := mutants[idx]
				res, runErr := runSingleMutant(ctx, cfg, workDir, tmpRoot, m, sources[m.File])
				if runErr != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = runErr
					}
					errMu.Unlock()
					return
				}
				results[idx] = res
				if !cfg.JSON && cfg.Verbose {
					fmt.Fprintf(stderr, "  [%s] #%d %s:%d (%s)\n", res.Status, m.ID, m.RelFile, m.Line, m.Description)
				}
			}
		}()
	}

	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return results, nil
}

func runSingleMutant(
	ctx context.Context,
	cfg Config,
	workDir, tmpRoot string,
	m Mutant,
	origSrc []byte,
) (MutantResult, error) {
	mutantDir := filepath.Join(tmpRoot, fmt.Sprintf("m%d", m.ID))
	if err := os.MkdirAll(mutantDir, 0o755); err != nil {
		return MutantResult{}, fmt.Errorf("mkdir mutant dir: %w", err)
	}
	defer os.RemoveAll(mutantDir)

	mutatedPath := filepath.Join(mutantDir, filepath.Base(m.File))
	mutatedSrc := applyMutant(origSrc, m)
	if err := os.WriteFile(mutatedPath, mutatedSrc, 0o600); err != nil {
		return MutantResult{}, fmt.Errorf("write mutated file: %w", err)
	}

	overlayPath := filepath.Join(mutantDir, "overlay.json")
	overlayBytes, err := buildOverlayJSON(m.File, mutatedPath)
	if err != nil {
		return MutantResult{}, fmt.Errorf("marshal overlay json: %w", err)
	}
	if err := os.WriteFile(overlayPath, overlayBytes, 0o600); err != nil {
		return MutantResult{}, fmt.Errorf("write overlay file: %w", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, cfg.Timeout+10*time.Second)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(
		runCtx,
		"go",
		"test",
		"-vet=off",
		fmt.Sprintf("-overlay=%s", overlayPath),
		"-count=1",
		fmt.Sprintf("-timeout=%s", cfg.Timeout),
		cfg.Pkg,
	)
	cmd.Dir = workDir
	out, execErr := cmd.CombinedOutput()
	elapsed := time.Since(start)

	if ctx.Err() != nil {
		return MutantResult{}, ctx.Err()
	}

	output := string(out)
	status := classifyTestOutput(execErr, runCtx.Err(), output)

	res := MutantResult{
		Mutant:     m,
		Status:     status,
		DurationMS: elapsed.Milliseconds(),
	}
	if status == StatusCompileError {
		res.Error = firstNonEmptyLines(output, 3)
	}
	return res, nil
}

func classifyTestOutput(execErr error, ctxErr error, output string) Status {
	if errors.Is(ctxErr, context.DeadlineExceeded) || strings.Contains(output, "test timed out after") {
		return StatusTimedOut
	}
	if execErr == nil {
		return StatusSurvived
	}
	if (strings.Contains(output, "[build failed]") || strings.Contains(output, "[setup failed]")) &&
		!strings.Contains(output, "--- FAIL:") {
		return StatusCompileError
	}
	return StatusKilled
}

func firstNonEmptyLines(s string, maxLines int) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, maxLines)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
		if len(out) >= maxLines {
			break
		}
	}
	return strings.Join(out, " | ")
}

func buildReport(cfg Config, info pkgInfo, totalDiscovered int, results []MutantResult, elapsed time.Duration) Report {
	var killed, survived, timedOut, compileErrors int
	surviving := make([]SurvivingMutant, 0)

	for _, r := range results {
		switch r.Status {
		case StatusKilled:
			killed++
		case StatusSurvived:
			survived++
			surviving = append(surviving, SurvivingMutant{
				ID:          r.Mutant.ID,
				Location:    fmt.Sprintf("%s:%d", r.Mutant.RelFile, r.Mutant.Line),
				File:        r.Mutant.RelFile,
				Line:        r.Mutant.Line,
				Column:      r.Mutant.Column,
				Kind:        r.Mutant.Kind,
				Before:      r.Mutant.Before,
				After:       r.Mutant.After,
				Description: r.Mutant.Description,
			})
		case StatusTimedOut:
			timedOut++
		case StatusCompileError:
			compileErrors++
		}
	}

	valid := killed + survived + timedOut
	score := 0.0
	if valid > 0 {
		score = math.Round((float64(killed+timedOut)/float64(valid))*10000) / 100
	}

	pkgName := info.ImportPath
	if pkgName == "" {
		pkgName = cfg.Pkg
	}

	return Report{
		Summary: Summary{
			Package:         pkgName,
			TotalDiscovered: totalDiscovered,
			Tested:          len(results),
			Killed:          killed,
			Survived:        survived,
			TimedOut:        timedOut,
			CompileErrors:   compileErrors,
			MutationScore:   score,
			DurationMS:      elapsed.Milliseconds(),
			Seed:            cfg.Seed,
		},
		Surviving: surviving,
		Results:   results,
	}
}

func formatHumanReport(w io.Writer, rep Report) {
	s := rep.Summary
	fmt.Fprintf(w, "Mutation Test Report: %s\n", s.Package)
	fmt.Fprintf(w, "  Discovered    : %d\n", s.TotalDiscovered)
	if s.Seed != 0 {
		fmt.Fprintf(w, "  Tested        : %d (seed=%d)\n", s.Tested, s.Seed)
	} else {
		fmt.Fprintf(w, "  Tested        : %d\n", s.Tested)
	}
	fmt.Fprintf(w, "  Killed        : %d\n", s.Killed)
	fmt.Fprintf(w, "  Survived      : %d\n", s.Survived)
	fmt.Fprintf(w, "  TimedOut      : %d\n", s.TimedOut)
	if s.CompileErrors > 0 {
		fmt.Fprintf(w, "  CompileErrors : %d\n", s.CompileErrors)
	}
	fmt.Fprintf(w, "  Mutation Score: %.2f%%\n", s.MutationScore)
	fmt.Fprintf(w, "  Duration      : %s\n", (time.Duration(s.DurationMS) * time.Millisecond).Round(time.Millisecond))

	if len(rep.Surviving) == 0 {
		fmt.Fprintln(w, "\nSurviving Mutants (0): none")
		return
	}

	fmt.Fprintf(w, "\nSurviving Mutants (%d):\n", len(rep.Surviving))
	for _, m := range rep.Surviving {
		fmt.Fprintf(w, "  - %s [%s] %s\n", m.Location, m.Kind, m.Description)
	}
}

func formatJSONReport(w io.Writer, rep Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
