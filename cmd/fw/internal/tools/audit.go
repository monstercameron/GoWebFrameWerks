package tools

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// AuditCheck represents one scored check in the `fw audit` security scorecard.
type AuditCheck struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"` // "pass", "warn", or "fail"
	Message  string   `json:"message"`
	Hint     string   `json:"hint,omitempty"`
	Findings []string `json:"findings,omitempty"`
}

// AuditResult summarizes the `fw audit` security scorecard (SEC-20).
type AuditResult struct {
	FilesScanned int               `json:"filesScanned"`
	Passed       int               `json:"passed"`
	Warned       int               `json:"warned"`
	Failed       int               `json:"failed"`
	Total        int               `json:"total"`
	Score        string            `json:"score"`
	OK           bool              `json:"ok"`
	Checks       []AuditCheck      `json:"checks"`
	Diagnostics  []diag.Diagnostic `json:"diagnostics,omitempty"`
}

var (
	reJSBlockComment    = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reJSLineComment     = regexp.MustCompile(`(?m)//.*$`)
	reJSInnerHTML       = regexp.MustCompile(`\.innerHTML\b`)
	reCSPConfigInline   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])unsafe-inline(?:[^a-z0-9_-]|$)`)
	reCSPConfigEval     = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])unsafe-eval(?:[^a-z0-9_-]|$)`)
	reCSPQuotedInline   = regexp.MustCompile(`(?i)'unsafe-inline'`)
	reCSPQuotedEval     = regexp.MustCompile(`(?i)'unsafe-eval'`)
)

// RunAudit scans Go source files, JS helpers, public/static web roots, and
// optional fw.toml/fw.json config files under rootDir and returns a structured
// 7-check security scorecard with an overall pass/warn/fail score.
func RunAudit(rootDir string) (AuditResult, error) {
	if rootDir == "" {
		rootDir = "."
	}
	res := AuditResult{}
	fset := token.NewFileSet()

	var (
		rawHTMLFindings    []string
		rawCSSFindings     []string
		publicSymFindings  []string
		cspFindings        []string
		lockoutFindings    []string
		timeoutFindings    []string
		bannedWasmFindings []string
		sawHardenedServer  bool
	)

	// Check 3: Scan public/ and static/ web roots for leaked *.sym.json / *.wasm.map files.
	for _, webRoot := range []string{"public", "static"} {
		wrPath := filepath.Join(rootDir, webRoot)
		if info, err := os.Stat(wrPath); err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(wrPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			lower := strings.ToLower(d.Name())
			if strings.HasSuffix(lower, ".sym.json") || strings.HasSuffix(lower, ".wasm.map") {
				rel, err := filepath.Rel(rootDir, p)
				if err != nil {
					rel = p
				}
				publicSymFindings = append(publicSymFindings, filepath.ToSlash(rel))
			}
			return nil
		})
	}

	// Inspect optional fw.toml / fw.json / _headers / vercel.json for unsafe CSP directives.
	for _, cfgName := range []string{"fw.toml", "fw.json", "_headers", "vercel.json"} {
		cfgPath := filepath.Join(rootDir, cfgName)
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		res.FilesScanned++
		for i, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if (cfgName == "fw.toml" || cfgName == "_headers") && strings.HasPrefix(trimmed, "#") {
				continue
			}
			if reCSPConfigInline.MatchString(trimmed) {
				cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: unsafe-inline directive", cfgName, i+1))
			}
			if reCSPConfigEval.MatchString(trimmed) {
				cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: unsafe-eval directive", cfgName, i+1))
			}
		}
	}

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" || name == ".fw" || name == "bench" {
				return filepath.SkipDir
			}
			return nil
		}

		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "cmd/fw/internal/tools/audit.go" || relSlash == "internal/tools/audit.go" {
			return nil
		}
		lowerName := strings.ToLower(d.Name())

		// Inspect JS helper files for innerHTML / quoted 'unsafe-inline' / 'unsafe-eval'.
		if strings.HasSuffix(lowerName, ".js") || strings.HasSuffix(lowerName, ".mjs") || strings.HasSuffix(lowerName, ".cjs") {
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			res.FilesScanned++
			stripped := stripJSComments(string(raw))
			for i, line := range strings.Split(stripped, "\n") {
				if reJSInnerHTML.MatchString(line) {
					cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: innerHTML assignment/access", relSlash, i+1))
				}
				if reCSPQuotedInline.MatchString(line) {
					cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: unsafe-inline token", relSlash, i+1))
				}
				if reCSPQuotedEval.MatchString(line) {
					cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: unsafe-eval token", relSlash, i+1))
				}
			}
			return nil
		}

		if !strings.HasSuffix(lowerName, ".go") || strings.HasSuffix(lowerName, "_test.go") {
			return nil
		}

		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if shouldSkipBuildTagSource(src) {
			return nil
		}
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			return err
		}
		res.FilesScanned++

		// Checks 1, 2, 4, 6 on Go AST.
		httpAlias, httpDot, httpFound := importIdent(f, "net/http", false)
		appAlias, appDot, appFound := importIdent(f, "app", true)

		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				pos := fset.Position(node.Pos())
				switch {
				case isSelectorCall(node, "h", "RawHTML"):
					rawHTMLFindings = append(rawHTMLFindings, fmt.Sprintf("%s:%d: h.RawHTML", relSlash, pos.Line))
				case isSelectorCall(node, "h", "UnsafeURL"):
					rawHTMLFindings = append(rawHTMLFindings, fmt.Sprintf("%s:%d: h.UnsafeURL", relSlash, pos.Line))
				case isSelectorCall(node, "css", "RawDecl"):
					rawCSSFindings = append(rawCSSFindings, fmt.Sprintf("%s:%d: css.RawDecl", relSlash, pos.Line))
				case isSelectorCall(node, "css", "UnsafeExternalClass"):
					rawCSSFindings = append(rawCSSFindings, fmt.Sprintf("%s:%d: css.UnsafeExternalClass", relSlash, pos.Line))
				}
				if appFound {
					if name, ok := isNamedPkgCall(node, appAlias, appDot, appFound, "NewServer", "Handler"); ok {
						_ = name
						sawHardenedServer = true
					}
				}
				if httpFound {
					if name, ok := isNamedPkgCall(node, httpAlias, httpDot, httpFound, "ListenAndServe", "ListenAndServeTLS"); ok {
						timeoutFindings = append(timeoutFindings, fmt.Sprintf("%s:%d: http.%s without hardened timeouts", relSlash, pos.Line, name))
					}
				}
			case *ast.CompositeLit:
				if httpFound && isHTTPServerType(node.Type, httpAlias, httpDot) {
					hasReadHeader := false
					hasRead := false
					hasWrite := false
					hasIdle := false
					for _, elt := range node.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						keyID, ok := kv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						switch keyID.Name {
						case "ReadHeaderTimeout":
							hasReadHeader = true
						case "ReadTimeout":
							hasRead = true
						case "WriteTimeout":
							hasWrite = true
						case "IdleTimeout":
							hasIdle = true
						}
					}
					if !hasReadHeader || !hasRead || !hasWrite || !hasIdle {
						pos := fset.Position(node.Pos())
						timeoutFindings = append(timeoutFindings, fmt.Sprintf("%s:%d: http.Server missing explicit ReadHeaderTimeout/ReadTimeout/WriteTimeout/IdleTimeout", relSlash, pos.Line))
					} else {
						sawHardenedServer = true
					}
				}
			case *ast.BasicLit:
				if node.Kind != token.STRING {
					return true
				}
				val, unqErr := strconv.Unquote(node.Value)
				if unqErr != nil {
					val = node.Value
				}
				if reCSPQuotedInline.MatchString(val) {
					pos := fset.Position(node.Pos())
					cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: unsafe-inline in string literal", relSlash, pos.Line))
				}
				if reCSPQuotedEval.MatchString(val) {
					pos := fset.Position(node.Pos())
					cspFindings = append(cspFindings, fmt.Sprintf("%s:%d: unsafe-eval in string literal", relSlash, pos.Line))
				}
			}
			return true
		})

		// Check 5: SEC-13 legacy AccountLockout.Check / RecordFailure.
		for _, d := range checkAuthLegacyLockout(fset, f, relSlash) {
			lockoutFindings = append(lockoutFindings, fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message))
		}

		// Check 7: Banned Wasm imports in *_wasm.go / cmd/client.
		var wasmVet VetResult
		checkWasmBannedImports(fset, f, relSlash, &wasmVet)
		for _, d := range wasmVet.Diagnostics {
			bannedWasmFindings = append(bannedWasmFindings, fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message))
		}

		return nil
	})
	if err != nil {
		return res, err
	}

	buildCheck := func(id, name string, findings []string, failOnFindings bool, passMsg, failMsg, hint string) AuditCheck {
		if len(findings) == 0 {
			return AuditCheck{
				ID:      id,
				Name:    name,
				Status:  "pass",
				Message: passMsg,
			}
		}
		status := "warn"
		if failOnFindings {
			status = "fail"
		}
		return AuditCheck{
			ID:       id,
			Name:     name,
			Status:   status,
			Message:  fmt.Sprintf("%s (%d finding(s))", failMsg, len(findings)),
			Hint:     hint,
			Findings: findings,
		}
	}

	timeoutPassMsg := "no unhardened HTTP server listeners found"
	if sawHardenedServer {
		timeoutPassMsg = "hardened server defaults/timeouts configured (app.NewServer/app.Handler or explicit http.Server timeouts)"
	}

	res.Checks = []AuditCheck{
		buildCheck(
			"SEC-AUDIT-RAW-HTML",
			"No unaudited h.RawHTML / h.UnsafeURL usage",
			rawHTMLFindings,
			false,
			"zero unaudited h.RawHTML / h.UnsafeURL calls found",
			"found unaudited h.RawHTML / h.UnsafeURL calls",
			"Prefer typed h.* builders and sanitize.URL/sanitize.HTML unless a reviewed trusted constant is required.",
		),
		buildCheck(
			"SEC-AUDIT-RAW-CSS",
			"No unaudited css.RawDecl / css.UnsafeExternalClass usage",
			rawCSSFindings,
			false,
			"zero unaudited css.RawDecl / css.UnsafeExternalClass calls found",
			"found unaudited css.RawDecl / css.UnsafeExternalClass calls",
			"Prefer typed css.* property builders or css/tw utility classes instead of raw CSS escapes.",
		),
		buildCheck(
			"SEC-AUDIT-PUBLIC-SYMS",
			"No *.sym.json in public/ or static/ web roots",
			publicSymFindings,
			true,
			"no debug/symbol map files exposed in public/ or static/",
			"found private debug/symbol map files in public/ or static/ web root",
			"Move *.sym.json and *.wasm.map files outside public web roots (e.g. .fw/symbols/).",
		),
		buildCheck(
			"SEC-AUDIT-STRICT-CSP",
			"Strict CSP compliance (no unsafe-inline, unsafe-eval, innerHTML)",
			cspFindings,
			true,
			"no unsafe-inline, unsafe-eval, or innerHTML usage detected",
			"found CSP weakening or innerHTML sink",
			"Remove 'unsafe-inline'/'unsafe-eval' directives and replace innerHTML with safe DOM APIs (textContent/createElement).",
		),
		buildCheck(
			"SEC-AUDIT-LEGACY-LOCKOUT",
			"No legacy AccountLockout.Check/RecordFailure without IP (SEC-13)",
			lockoutFindings,
			false,
			"zero legacy 1-arg AccountLockout.Check/RecordFailure calls found",
			"found legacy 1-arg AccountLockout calls omitting client IP",
			"Migrate to CheckIP/CheckRequest (CheckWithIP) and RecordFailureIP/RecordFailureRequest (RecordFailureWithIP).",
		),
		buildCheck(
			"SEC-AUDIT-SERVER-TIMEOUTS",
			"Hardened server timeouts / app.NewServer / app.Handler defaults",
			timeoutFindings,
			false,
			timeoutPassMsg,
			"found HTTP server setup without hardened timeouts",
			"Prefer app.NewServer / app.Handler or set ReadHeaderTimeout, ReadTimeout, WriteTimeout, and IdleTimeout on http.Server.",
		),
		buildCheck(
			"SEC-AUDIT-BANNED-WASM",
			"Zero banned Wasm imports in *_wasm.go / cmd/client",
			bannedWasmFindings,
			true,
			"zero banned heavy imports found in Wasm client files",
			"found banned heavy imports in Wasm client files",
			"Remove banned imports (reflect, net/http, fmt, regexp, html/template, log/slog, database/sql, encoding/json/v2) from *_wasm.go and cmd/client.",
		),
	}

	for _, c := range res.Checks {
		res.Total++
		switch c.Status {
		case "pass":
			res.Passed++
		case "warn":
			res.Warned++
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     c.ID,
				Severity: "warning",
				Message:  c.Message,
				Hint:     c.Hint,
			})
		case "fail":
			res.Failed++
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     c.ID,
				Severity: "error",
				Message:  c.Message,
				Hint:     c.Hint,
			})
		}
	}
	res.OK = res.Failed == 0
	res.Score = fmt.Sprintf("%d/%d checks passed", res.Passed, res.Total)
	return res, nil
}

func isHTTPServerType(expr ast.Expr, httpAlias string, httpDot bool) bool {
	if expr == nil {
		return false
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && httpAlias != "" && id.Name == httpAlias && t.Sel.Name == "Server"
	case *ast.Ident:
		return httpDot && t.Name == "Server"
	default:
		return false
	}
}

func stripJSComments(src string) string {
	noBlock := reJSBlockComment.ReplaceAllStringFunc(src, func(m string) string {
		// Preserve newlines so reported line numbers stay accurate.
		return strings.Repeat("\n", strings.Count(m, "\n"))
	})
	return reJSLineComment.ReplaceAllString(noBlock, "")
}
