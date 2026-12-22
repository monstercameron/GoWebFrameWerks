// Package diag implements structured go build -json / go test -json parsing,
// 3-bucket stack trace classification, and post-wasm-opt symbolication.
package diag

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SuggestedPatch describes a machine-readable source edit an AI agent or
// `fw fix` can apply to resolve a diagnostic.
type SuggestedPatch struct {
	File        string `json:"file"`
	Line        int    `json:"line"`
	Old         string `json:"old"`
	New         string `json:"new"`
	Explanation string `json:"explanation"`
}

// Diagnostic is the canonical LLM-first structured diagnostic entry.
type Diagnostic struct {
	Code     string          `json:"code"`
	Severity string          `json:"severity"`
	File     string          `json:"file,omitempty"`
	Line     int             `json:"line,omitempty"`
	Col      int             `json:"col,omitempty"`
	Message  string          `json:"message"`
	Snippet  string          `json:"snippet,omitempty"`
	Hint     string          `json:"hint,omitempty"`
	Docs     string          `json:"docs,omitempty"`
	Patch    *SuggestedPatch `json:"patch,omitempty"`
}

// BuildEvent represents a single JSON line emitted by `go build -json`.
type BuildEvent struct {
	ImportPath string `json:"ImportPath"`
	Action     string `json:"Action"`
	Output     string `json:"Output"`
}

// TestEvent represents a single JSON line emitted by `go test -json`.
type TestEvent struct {
	Time    string  `json:"Time"`
	Action  string  `json:"Action"`
	Package string  `json:"Package"`
	Test    string  `json:"Test"`
	Elapsed float64 `json:"Elapsed"`
	Output  string  `json:"Output"`
}

// TestSummary aggregates results from `go test -json`.
type TestSummary struct {
	Passed  int     `json:"passed"`
	Failed  int     `json:"failed"`
	Skipped int     `json:"skipped"`
	Elapsed float64 `json:"elapsedSec"`
}

// StackFrame represents one parsed frame from a Go or Wasm stack trace.
type StackFrame struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Bucket   string `json:"bucket"`
}

// StackBuckets partitions stack frames into bounded LLM-readable buckets:
// app (max 3), framework (max 4), platform (max 1).
type StackBuckets struct {
	App       []StackFrame `json:"app"`
	Framework []StackFrame `json:"framework"`
	Platform  []StackFrame `json:"platform"`
}

// SymbolMap maps post-wasm-opt function indices to symbol names.
type SymbolMap struct {
	Functions map[int]string `json:"functions"`
}

// ParseGoBuildJSON parses `go build -json` output (and plain compiler lines as fallback)
// into structured Diagnostic values with FW-BUILD-TYPE.
func ParseGoBuildJSON(raw []byte, workDir string) []Diagnostic {
	var diags []Diagnostic
	for _, l := range strings.Split(GoBuildText(raw), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "# ") {
			continue
		}
		if d, ok := parseCompilerLine(l, workDir); ok {
			diags = append(diags, d)
		}
	}
	return diags
}

// FormatLine renders d as the one entry the CLI prints for it:
// "[CODE] file:line: message", without the location when d has none.
func FormatLine(d Diagnostic) string {
	loc := d.File
	if d.Line > 0 {
		loc = fmt.Sprintf("%s:%d", d.File, d.Line)
	}
	if loc != "" {
		return fmt.Sprintf("[%s] %s: %s", d.Code, loc, d.Message)
	}
	return fmt.Sprintf("[%s] %s", d.Code, d.Message)
}

// GoBuildText returns the plain text of `go build -json` output: the text of
// its build-output events and any line that is not a build event, trimmed.
func GoBuildText(raw []byte) string {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var textChunks []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev BuildEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil && ev.Action != "" {
			if ev.Action == "build-output" && ev.Output != "" {
				textChunks = append(textChunks, ev.Output)
			}
			continue
		}
		textChunks = append(textChunks, line+"\n")
	}

	return strings.TrimSpace(strings.Join(textChunks, ""))
}

func parseCompilerLine(line, workDir string) (Diagnostic, bool) {
	// Match Go compiler format: file.go:line:col: message  OR  file.go:line: message
	// Watch out for Windows drive letters like C:\foo\bar.go:10:2: msg.
	start := 0
	if len(line) >= 2 && line[1] == ':' && ((line[0] >= 'a' && line[0] <= 'z') || (line[0] >= 'A' && line[0] <= 'Z')) {
		start = 2
	}
	idx1 := strings.IndexByte(line[start:], ':')
	if idx1 < 0 {
		return Diagnostic{}, false
	}
	idx1 += start
	filePart := line[:idx1]
	if !strings.HasSuffix(filePart, ".go") && !strings.ContainsAny(filePart, `/\`) {
		return Diagnostic{}, false
	}

	rest := line[idx1+1:]
	idx2 := strings.IndexByte(rest, ':')
	if idx2 < 0 {
		return Diagnostic{}, false
	}
	lineNum, err := strconv.Atoi(rest[:idx2])
	if err != nil || lineNum <= 0 {
		return Diagnostic{}, false
	}

	rest = rest[idx2+1:]
	colNum := 0
	msg := strings.TrimSpace(rest)
	if idx3 := strings.IndexByte(rest, ':'); idx3 >= 0 {
		if c, err := strconv.Atoi(rest[:idx3]); err == nil && c > 0 {
			colNum = c
			msg = strings.TrimSpace(rest[idx3+1:])
		}
	}

	snippet := readSourceLine(workDir, filePart, lineNum)
	return Diagnostic{
		Code:     "FW-BUILD-TYPE",
		Severity: "error",
		File:     filepath.ToSlash(filePart),
		Line:     lineNum,
		Col:      colNum,
		Message:  msg,
		Snippet:  snippet,
		Hint:     hintForBuildMessage(msg),
		Docs:     "docs/error-codes.md#fw-build-type",
	}, true
}

func hintForBuildMessage(msg string) string {
	switch {
	case strings.Contains(msg, "imported and not used"):
		return "Remove the unused import or run goimports."
	case strings.Contains(msg, "undefined:"):
		return "Verify symbol spelling, package import, and build-tag parity (_wasm.go vs _native.go)."
	case strings.Contains(msg, "cannot use"):
		return "Check Go type compatibility or generic type parameters."
	default:
		return "Inspect the reported file:line and compiler message."
	}
}

func readSourceLine(workDir, file string, line int) string {
	if line <= 0 {
		return ""
	}
	target := file
	if !filepath.IsAbs(target) && workDir != "" {
		target = filepath.Join(workDir, file)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if line > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[line-1])
}

// ParseGoTestJSON parses `go test -json` NDJSON into a TestSummary and failure Diagnostics.
func ParseGoTestJSON(raw []byte) (TestSummary, []Diagnostic) {
	var sum TestSummary
	var diags []Diagnostic
	outputs := make(map[string][]string)
	pkgFailedTests := make(map[string]bool)

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev TestEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		key := ev.Package + "::" + ev.Test
		switch ev.Action {
		case "output":
			if ev.Output != "" {
				outputs[key] = append(outputs[key], ev.Output)
			}
		case "pass":
			if ev.Test != "" {
				sum.Passed++
			} else if ev.Elapsed > sum.Elapsed {
				sum.Elapsed = ev.Elapsed
			}
		case "skip":
			if ev.Test != "" {
				sum.Skipped++
			}
		case "fail":
			if ev.Test != "" {
				sum.Failed++
				pkgFailedTests[ev.Package] = true
				body := strings.TrimSpace(strings.Join(outputs[key], ""))
				diags = append(diags, Diagnostic{
					Code:     "FW-TEST-FAIL",
					Severity: "error",
					Message:  fmt.Sprintf("%s (%s): %s", ev.Test, ev.Package, compactTestOutput(body)),
					Hint:     "Re-run the failing test with -v to inspect full output.",
				})
			} else {
				if ev.Elapsed > sum.Elapsed {
					sum.Elapsed = ev.Elapsed
				}
				if !pkgFailedTests[ev.Package] {
					sum.Failed++
					body := strings.TrimSpace(strings.Join(outputs[ev.Package+"::"], ""))
					msg := fmt.Sprintf("package %s failed", ev.Package)
					if body != "" {
						msg = fmt.Sprintf("package %s: %s", ev.Package, compactTestOutput(body))
					}
					diags = append(diags, Diagnostic{
						Code:     "FW-TEST-FAIL",
						Severity: "error",
						Message:  msg,
						Hint:     "Re-run go test on this package to inspect build or TestMain failure output.",
					})
				}
			}
		}
	}
	return sum, diags
}

func compactTestOutput(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, " | ")
}

// ClassifyStack partitions a Go or Wasm stack trace into 3 bounded buckets:
// app (max 3), framework (max 4), and platform (max 1).
func ClassifyStack(raw string) StackBuckets {
	const (
		maxApp       = 3
		maxFramework = 4
		maxPlatform  = 1
	)
	var out StackBuckets
	lines := strings.Split(raw, "\n")
	for i := 0; i < len(lines); i++ {
		fnLine := strings.TrimSpace(lines[i])
		if fnLine == "" || strings.HasPrefix(fnLine, "goroutine ") || strings.HasPrefix(fnLine, "panic:") {
			continue
		}
		if i+1 >= len(lines) {
			break
		}
		locLine := strings.TrimSpace(lines[i+1])
		file, lineNum, ok := parseStackLocation(locLine)
		if !ok {
			continue
		}
		i++ // consumed location line
		bucket := classifyFrame(fnLine, file)
		frame := StackFrame{
			Function: fnLine,
			File:     file,
			Line:     lineNum,
			Bucket:   bucket,
		}
		switch bucket {
		case "app":
			if len(out.App) < maxApp {
				out.App = append(out.App, frame)
			}
		case "framework":
			if len(out.Framework) < maxFramework {
				out.Framework = append(out.Framework, frame)
			}
		case "platform":
			if len(out.Platform) < maxPlatform {
				out.Platform = append(out.Platform, frame)
			}
		}
	}
	return out
}

func parseStackLocation(loc string) (string, int, bool) {
	// Format: /path/to/file.go:123 +0x45
	if offIdx := strings.LastIndex(loc, " +0x"); offIdx >= 0 {
		loc = loc[:offIdx]
	}
	colonIdx := strings.LastIndexByte(loc, ':')
	if colonIdx <= 0 {
		return "", 0, false
	}
	lineNum, err := strconv.Atoi(loc[colonIdx+1:])
	if err != nil {
		return "", 0, false
	}
	return strings.ReplaceAll(filepath.ToSlash(loc[:colonIdx]), "\\", "/"), lineNum, true
}

func classifyFrame(fn, file string) string {
	norm := fn + " " + file
	if strings.Contains(norm, "runtime/") ||
		strings.Contains(norm, "syscall/") ||
		strings.Contains(norm, "internal/poll") ||
		strings.Contains(norm, "wasm_exec.js") {
		return "platform"
	}
	frameworkPkgs := []string{
		"github.com/monstercameron/GoWebFrameWerks/rx",
		"github.com/monstercameron/GoWebFrameWerks/h",
		"github.com/monstercameron/GoWebFrameWerks/css",
		"github.com/monstercameron/GoWebFrameWerks/router",
		"github.com/monstercameron/GoWebFrameWerks/rpc",
		"github.com/monstercameron/GoWebFrameWerks/parallel",
		"github.com/monstercameron/GoWebFrameWerks/app",
		"github.com/monstercameron/GoWebFrameWerks/sanitize",
		"github.com/monstercameron/GoWebFrameWerks/internal/",
	}
	for _, pkg := range frameworkPkgs {
		if strings.Contains(norm, pkg) {
			return "framework"
		}
	}
	return "app"
}

// BuildSymbolMapJSON converts a Binaryen `wasm-opt --symbolmap` text file
// (`<index>:<name>`) into a JSON SymbolMap file.
func BuildSymbolMapJSON(symPath, jsonOutPath string) error {
	raw, err := os.ReadFile(symPath)
	if err != nil {
		return fmt.Errorf("read symbolmap %q: %w", symPath, err)
	}
	sm := SymbolMap{Functions: make(map[int]string)}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		fnIdx, err := strconv.Atoi(strings.TrimSpace(line[:idx]))
		if err != nil {
			continue
		}
		sm.Functions[fnIdx] = strings.TrimSpace(line[idx+1:])
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(sm, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return os.WriteFile(jsonOutPath, encoded, 0o644)
}

// Symbolicate looks up a post-wasm-opt function index in a .sym.json file.
func Symbolicate(symMapJSONPath string, funcIndex int) (string, bool) {
	raw, err := os.ReadFile(symMapJSONPath)
	if err != nil {
		return "", false
	}
	var sm SymbolMap
	if err := json.Unmarshal(raw, &sm); err != nil {
		return "", false
	}
	name, ok := sm.Functions[funcIndex]
	return name, ok
}
