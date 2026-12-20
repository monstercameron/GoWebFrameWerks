package builder

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// CacheDirective describes a parsed //fw:cache annotation on a Go function.
type CacheDirective struct {
	FuncName string        `json:"funcName"`
	File     string        `json:"file"`
	Line     int           `json:"line"`
	TTL      time.Duration `json:"ttl"`
	Tags     []string      `json:"tags,omitempty"`
	Scope    string        `json:"scope"`
	Public   bool          `json:"public"`
}

var (
	reCacheTag   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]*$`)
	reCacheToken = regexp.MustCompile(`[^\s]+`)
)

// ScanCacheDirectives scans non-test Go source files under rootDir for
// `//fw:cache ttl=5m tags=tasks,stats [public|private]` function directives.
//
// It validates TTL and tag syntax and enforces the SEC-5 rule flagging any
// function marked `public` whose body accesses auth., session, Cookie, or
// Authorization.
func ScanCacheDirectives(rootDir string) ([]CacheDirective, []diag.Diagnostic, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, nil, fmt.Errorf("cache directive scan: rootDir must not be empty")
	}

	fset := token.NewFileSet()
	var directives []CacheDirective
	var diags []diag.Diagnostic

	err := walkGoFiles(rootDir, func(filePath string, src []byte) error {
		file, err := parser.ParseFile(fset, filePath, src, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("cache directive scan: parse %s: %w", filePath, err)
		}
		rel, err := filepath.Rel(rootDir, filePath)
		if err != nil {
			rel = filePath
		}
		relSlash := filepath.ToSlash(rel)

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Doc == nil {
				continue
			}
			line, rest, found := findCacheDirectiveLine(fset, fn.Doc)
			if !found {
				continue
			}

			cd, parseDiags := parseCacheDirective(fn.Name.Name, relSlash, line, rest)
			diags = append(diags, parseDiags...)
			directives = append(directives, cd)

			if cd.Public && fn.Body != nil {
				if hit, hitLine := detectPublicCacheAuthAccess(fset, fn.Body); hit != "" {
					diags = append(diags, diag.Diagnostic{
						Code:     "FW-VET-CACHE-PUBLIC-AUTH",
						Severity: "error",
						File:     relSlash,
						Line:     hitLine,
						Message:  fmt.Sprintf("function %s is marked //fw:cache public but accesses %s (SEC-5)", fn.Name.Name, hit),
						Hint:     "Change the directive to private (default) or remove per-user auth/session/cookie/Authorization access from the cached function.",
						Docs:     "docs/error-codes.md#fw-vet-cache-public-auth",
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	sort.Slice(directives, func(i, j int) bool {
		if directives[i].File != directives[j].File {
			return directives[i].File < directives[j].File
		}
		if directives[i].Line != directives[j].Line {
			return directives[i].Line < directives[j].Line
		}
		return directives[i].FuncName < directives[j].FuncName
	})

	sort.Slice(diags, func(i, j int) bool {
		if diags[i].File != diags[j].File {
			return diags[i].File < diags[j].File
		}
		if diags[i].Line != diags[j].Line {
			return diags[i].Line < diags[j].Line
		}
		return diags[i].Code < diags[j].Code
	})

	return directives, diags, nil
}

func findCacheDirectiveLine(fset *token.FileSet, doc *ast.CommentGroup) (line int, rest string, ok bool) {
	if doc == nil {
		return 0, "", false
	}
	const target = "fw:cache"
	for _, c := range doc.List {
		text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		if text == target {
			return fset.Position(c.Pos()).Line, "", true
		}
		if strings.HasPrefix(text, target) {
			next := text[len(target)]
			if next != ' ' && next != '\t' && next != ':' {
				continue
			}
			return fset.Position(c.Pos()).Line, strings.TrimSpace(strings.TrimLeft(text[len(target):], ":")), true
		}
	}
	return 0, "", false
}

func unquoteOpt(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseCacheDirective(funcName, file string, line int, rest string) (CacheDirective, []diag.Diagnostic) {
	cd := CacheDirective{
		FuncName: funcName,
		File:     file,
		Line:     line,
		Scope:    "private",
		Public:   false,
	}
	var diags []diag.Diagnostic
	sawPublic := false
	sawPrivate := false

	for _, tok := range reCacheToken.FindAllString(rest, -1) {
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			key := strings.ToLower(strings.TrimSpace(tok[:eq]))
			val := unquoteOpt(strings.TrimSpace(tok[eq+1:]))
			switch key {
			case "ttl":
				if val == "" {
					diags = append(diags, diag.Diagnostic{
						Code:     "FW-CACHE-INVALID-TTL",
						Severity: "error",
						File:     file,
						Line:     line,
						Message:  fmt.Sprintf("function %s has empty //fw:cache ttl value", funcName),
						Hint:     "Provide a positive Go duration such as ttl=30s or ttl=5m.",
					})
					continue
				}
				d, err := time.ParseDuration(val)
				if err != nil || d <= 0 {
					diags = append(diags, diag.Diagnostic{
						Code:     "FW-CACHE-INVALID-TTL",
						Severity: "error",
						File:     file,
						Line:     line,
						Message:  fmt.Sprintf("function %s has invalid //fw:cache ttl %q", funcName, val),
						Hint:     "Provide a positive Go duration such as ttl=30s or ttl=5m.",
					})
					continue
				}
				cd.TTL = d
			case "tags":
				if val == "" {
					diags = append(diags, diag.Diagnostic{
						Code:     "FW-CACHE-INVALID-TAG",
						Severity: "error",
						File:     file,
						Line:     line,
						Message:  fmt.Sprintf("function %s has empty //fw:cache tags value", funcName),
						Hint:     "Provide comma-separated tag names matching [a-zA-Z0-9][a-zA-Z0-9._:-]*.",
					})
					continue
				}
				parts := strings.Split(val, ",")
				seenTags := make(map[string]bool, len(parts))
				for _, p := range parts {
					tag := strings.TrimSpace(p)
					if tag == "" || strings.Contains(tag, "..") || !reCacheTag.MatchString(tag) {
						diags = append(diags, diag.Diagnostic{
							Code:     "FW-CACHE-INVALID-TAG",
							Severity: "error",
							File:     file,
							Line:     line,
							Message:  fmt.Sprintf("function %s has malformed //fw:cache tag %q", funcName, tag),
							Hint:     "Use tag names matching [a-zA-Z0-9][a-zA-Z0-9._:-]* without '..'.",
						})
						continue
					}
					if !seenTags[tag] {
						seenTags[tag] = true
						cd.Tags = append(cd.Tags, tag)
					}
				}
			case "scope":
				switch strings.ToLower(val) {
				case "public":
					sawPublic = true
				case "private":
					sawPrivate = true
				default:
					diags = append(diags, diag.Diagnostic{
						Code:     "FW-CACHE-INVALID-SCOPE",
						Severity: "error",
						File:     file,
						Line:     line,
						Message:  fmt.Sprintf("function %s has invalid //fw:cache scope %q (expected public or private)", funcName, val),
						Hint:     "Use public or private scope.",
					})
				}
			}
			continue
		}

		switch strings.ToLower(tok) {
		case "public":
			sawPublic = true
		case "private":
			sawPrivate = true
		}
	}

	if sawPublic && sawPrivate {
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-CACHE-INVALID-SCOPE",
			Severity: "error",
			File:     file,
			Line:     line,
			Message:  fmt.Sprintf("function %s specifies both public and private in //fw:cache; defaulting to private", funcName),
			Hint:     "Specify only one of public or private.",
		})
		cd.Scope = "private"
		cd.Public = false
	} else if sawPublic {
		cd.Scope = "public"
		cd.Public = true
	}

	return cd, diags
}

// detectPublicCacheAuthAccess inspects a function body for references to auth.,
// session, Cookie, or Authorization identifiers or header string literals.
func detectPublicCacheAuthAccess(fset *token.FileSet, body *ast.BlockStmt) (match string, line int) {
	if body == nil {
		return "", 0
	}
	lineFor := func(pos token.Pos) int {
		if fset == nil {
			return 0
		}
		return fset.Position(pos).Line
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if match != "" || n == nil {
			return false
		}
		switch node := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := node.X.(*ast.Ident); ok && id.Name == "auth" {
				match = "auth." + node.Sel.Name
				line = lineFor(node.Pos())
				return false
			}
			if node.Sel != nil && (strings.Contains(node.Sel.Name, "Cookie") || strings.Contains(node.Sel.Name, "Authorization")) {
				match = node.Sel.Name
				line = lineFor(node.Sel.Pos())
				return false
			}
		case *ast.Ident:
			name := node.Name
			lower := strings.ToLower(name)
			switch {
			case strings.Contains(lower, "session"):
				match = name
				line = lineFor(node.Pos())
				return false
			case strings.Contains(name, "Cookie"):
				match = name
				line = lineFor(node.Pos())
				return false
			case strings.Contains(name, "Authorization"):
				match = name
				line = lineFor(node.Pos())
				return false
			}
		case *ast.BasicLit:
			if node.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(node.Value)
			if err != nil {
				return true
			}
			lower := strings.ToLower(strings.TrimSpace(val))
			if lower == "authorization" || lower == "cookie" || lower == "set-cookie" {
				match = strconv.Quote(val)
				line = fset.Position(node.Pos()).Line
				return false
			}
		}
		return true
	})
	return match, line
}
