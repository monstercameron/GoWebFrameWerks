package tools

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// KnownCLICommands lists the finite set of valid `fw` subcommands.
var KnownCLICommands = map[string]bool{
	"serve": true, "status": true, "migrate": true,
	"new": true, "dev": true, "mcp": true, "build": true, "release": true,
	"export": true, "test": true, "vet": true, "size": true, "buildreport": true,
	"reprobuild": true, "doctor": true, "import": true, "doclint": true, "check": true,
	"symbolicate": true, "fix": true, "workbench": true, "soak": true,
	"add": true, "deploy": true, "audit": true, "extract-i18n": true, "update": true, "gen-routes": true, "generate": true, "version": true, "browser": true, "debug": true,
	"replay": true, "help": true,
}

// KnownCLIFlags lists valid POSIX --long flags accepted by `fw`.
var KnownCLIFlags = map[string]bool{
	"--wire":   true,
	"--vscode": true, "--app-factory": true, "--import": true, "--break": true, "--run": true,
	"--json": true, "--watch": true, "--lane": true, "--profile": true,
	"--out": true, "--target": true, "--fix": true, "--docker": true,
	"--dry-run": true, "--fast-no-dwarf": true, "--config": true,
	"--precompressed-edge": true, "--allow-csr-fallback": true, "--ssr": true, "--api-origin": true, "--base": true,
	"--wasm": true, "--sym": true, "--stack": true, "--force": true, "--help": true, "--version": true,
	"--simd": true, "--dual-simd": true, "--experimental": true, "--browser": true, "--results": true, "--baseline": true, "--max-regression": true,
	"--pkg": true, "--max-mutants": true, "--min-score": true, "--ledger": true, "--packages": true,
	"--snapshot": true, "--write": true, "--iters": true, "--tag": true, "--root": true,
	"--url": true, "--script": true, "--timeout": true, "--duration": true,
	"--actions": true, "--seed": true, "--interval-ms": true,
	"--template": true, "--table": true, "--dir": true, "--name": true,
	"--viewport": true, "--color-scheme": true, "--reduced-motion": true,
	"--perf": true, "--soak": true, "--app": true, "--branch": true, "--package": true,
	"--format": true, "--locale": true, "--to": true, "--ppr": true,
	"--islands": true, "--element": true, "--prod-parity": true,
}

// DocLintResult summarizes the 5-pillar documentation lint pass.
type DocLintResult struct {
	FilesChecked int               `json:"filesChecked"`
	Diagnostics  []diag.Diagnostic `json:"diagnostics,omitempty"`
}

var (
	reMDLink     = regexp.MustCompile(`\[[^\]]+\]\(([^)]+)\)`)
	reAnyFence   = regexp.MustCompile("(?s)```.*?```")
	reInlineCode = regexp.MustCompile("`[^`]+`")
	reCodeFence  = regexp.MustCompile("(?ms)^[ \\t]*```go[ \\t]*\\r?\\n(.*?)\\r?\\n[ \\t]*```[ \\t]*$")
	reFWCmd      = regexp.MustCompile(`\bfw\s+([a-z][a-z0-9-]*)`)
	reCLIFlag    = regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	reFWCode     = regexp.MustCompile(`\bFW-[A-Z0-9]+-[A-Z0-9-]+\b`)
)

// RunDocLint validates markdown files under rootDir across 5 pillars:
// 1. Relative file paths exist
// 2. CLI flags match KnownCLIFlags
// 3. Go code blocks parse cleanly with go/parser
// 4. CLI commands match KnownCLICommands
// 5. FW-* error codes exist in internal/errcode/errcode.go (when present)
func RunDocLint(rootDir string, files []string) (DocLintResult, error) {
	var res DocLintResult
	knownCodes := loadKnownErrorCodes(rootDir)

	if len(files) == 0 {
		err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if path != rootDir && isNestedCheckout(rootDir, path) {
					return filepath.SkipDir
				}
				name := d.Name()
				if name == ".git" || name == "node_modules" || name == "dist" || name == "site-dist" || name == "research" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(strings.ToLower(d.Name()), ".md") && strings.ToLower(d.Name()) != "idea.md" {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return res, err
		}
	}

	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return res, fmt.Errorf("read %q: %w", f, err)
		}
		res.FilesChecked++
		text := string(raw)
		relFile := f
		if r, err := filepath.Rel(rootDir, f); err == nil {
			relFile = filepath.ToSlash(r)
		}

		proseText := reAnyFence.ReplaceAllString(text, "")
		proseNoCode := reInlineCode.ReplaceAllString(proseText, "")

		// Pillar 1: Relative file links (prose only, skipping code blocks/inline code).
		for _, m := range reMDLink.FindAllStringSubmatch(proseNoCode, -1) {
			target := m[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "#") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			if hashIdx := strings.IndexByte(target, '#'); hashIdx >= 0 {
				target = target[:hashIdx]
			}
			if target == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(f), filepath.FromSlash(target))
			if _, err := os.Stat(resolved); err != nil {
				res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
					Code:     "FW-DOC-PATH",
					Severity: "warning",
					File:     relFile,
					Message:  fmt.Sprintf("broken relative link target %q", m[1]),
				})
			}
		}

		// Pillar 2: CLI flags (only when following `fw ` commands, skipping CSS custom props `--foo`).
		for _, loc := range reCLIFlag.FindAllStringIndex(proseNoCode, -1) {
			flag := proseNoCode[loc[0]:loc[1]]
			if isCSSCustomPropRef(proseNoCode, loc[0], loc[1]) {
				continue
			}
			if strings.HasPrefix(flag, "--enable-") || strings.HasPrefix(flag, "--strip-") || strings.HasPrefix(flag, "--symbolmap") {
				continue
			}
			if !KnownCLIFlags[flag] {
				res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
					Code:     "FW-DOC-FLAG",
					Severity: "warning",
					File:     relFile,
					Message:  fmt.Sprintf("unknown CLI flag %q", flag),
				})
			}
		}

		// Pillar 3: Complete Go code blocks parse cleanly (skipping API signature summary tables).
		fset := token.NewFileSet()
		for _, m := range reCodeFence.FindAllStringSubmatch(text, -1) {
			snippet := m[1]
			trimmed := strings.TrimSpace(snippet)
			if trimmed == "" || strings.Contains(trimmed, "/* internal") {
				continue
			}
			if strings.HasPrefix(trimmed, "package ") {
				if _, err := parser.ParseFile(fset, relFile, snippet, parser.AllErrors); err != nil {
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-DOC-GO-SYNTAX",
						Severity: "error",
						File:     relFile,
						Message:  fmt.Sprintf("Go code block syntax error: %v", err),
					})
				}
				continue
			}
			// Skip compact multi-signature spec summaries (`; func `).
			if strings.Contains(trimmed, "; func ") || strings.Contains(trimmed, "/* ... */") {
				continue
			}
			// Accept either top-level declarations OR function-body statements.
			_, pkgErr := parser.ParseFile(fset, relFile, "package doccheck\n"+snippet+"\n", parser.AllErrors)
			if pkgErr != nil {
				_, fnErr := parser.ParseFile(fset, relFile, "package doccheck\nfunc _() {\n"+snippet+"\n}\n", parser.AllErrors)
				if fnErr != nil {
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-DOC-GO-SYNTAX",
						Severity: "error",
						File:     relFile,
						Message:  fmt.Sprintf("Go code block syntax error: %v", pkgErr),
					})
				}
			}
		}

		// Pillar 4: CLI commands.
		for _, m := range reFWCmd.FindAllStringSubmatch(text, -1) {
			cmdName := m[1]
			if !KnownCLICommands[cmdName] {
				res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
					Code:     "FW-DOC-CMD",
					Severity: "warning",
					File:     relFile,
					Message:  fmt.Sprintf("unknown CLI command %q", "fw "+cmdName),
				})
			}
		}

		// Pillar 5: FW-* error codes.
		if len(knownCodes) > 0 {
			for _, code := range reFWCode.FindAllString(text, -1) {
				// FW-DOC-*, FW-TEST-*, FW-VET-* and FW-UPDATE-* are rule ids of
				// the CLI's own checks and codemods, not codes in internal/errcode.
				if strings.Contains(code, "*") || strings.HasPrefix(code, "FW-DOC-") ||
					strings.HasPrefix(code, "FW-TEST-") || strings.HasPrefix(code, "FW-VET-") ||
					strings.HasPrefix(code, "FW-UPDATE-") {
					continue
				}
				if !knownCodes[code] {
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-DOC-ERRCODE",
						Severity: "error",
						File:     relFile,
						Message:  fmt.Sprintf("undocumented error code %q not found in internal/errcode", code),
					})
				}
			}
		}
	}
	return res, nil
}

func loadKnownErrorCodes(rootDir string) map[string]bool {
	p := filepath.Join(rootDir, "internal", "errcode", "errcode.go")
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	out := make(map[string]bool)
	for _, code := range reFWCode.FindAllString(string(raw), -1) {
		out[code] = true
	}
	return out
}

// isCSSCustomPropRef reports whether the "--name" match at prose[start:end] is
// a CSS custom property rather than a CLI flag: a declaration ("--name:") or a
// reference inside var(). Such names are never flags.
func isCSSCustomPropRef(prose string, start, end int) bool {
	if end < len(prose) && prose[end] == ':' {
		return true
	}
	for i := start - 1; i >= 0 && (prose[i] == ' ' || prose[i] == '\t' || prose[i] == '\n' || prose[i] == '\r'); i-- {
		start = i
	}
	return start > 0 && prose[start-1] == '('
}
