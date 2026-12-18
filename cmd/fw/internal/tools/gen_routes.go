package tools

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// RouteParam describes a typed path parameter extracted from a route pattern.
type RouteParam struct {
	Name   string `json:"name"`
	GoType string `json:"goType"`
}

// DiscoveredRoute describes a route discovered via AST scanning of router
// Handle/HandlePage registration calls.
type DiscoveredRoute struct {
	Pattern  string       `json:"pattern"`
	FuncName string       `json:"funcName"`
	Params   []RouteParam `json:"params,omitempty"`
	File     string       `json:"file"`
	Line     int          `json:"line"`
}

var (
	routeSkipDirs = map[string]bool{
		".git":         true,
		"dist":         true,
		"node_modules": true,
		"vendor":       true,
		".fw":          true,
	}
	reRouteGoVersion    = regexp.MustCompile(`go(\d+)\.(\d+)`)
	reRouteGoTagVersion = regexp.MustCompile(`^go(\d+)\.(\d+)$`)
	reRouteParamSeg     = regexp.MustCompile(`\{([^}]+)\}`)
	reRouteParamComment = regexp.MustCompile(`^fw:param\s+([a-zA-Z_][a-zA-Z0-9_]*)\s+([a-zA-Z0-9_]+)\s*$`)
	reGoIdent           = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

	goKeywords = map[string]bool{
		"break": true, "case": true, "chan": true, "const": true, "continue": true,
		"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
		"func": true, "go": true, "goto": true, "if": true, "import": true,
		"interface": true, "map": true, "package": true, "range": true, "return": true,
		"select": true, "struct": true, "switch": true, "type": true, "var": true,
	}
)

func routeCurrentGoVersion() (int, int) {
	m := reRouteGoVersion.FindStringSubmatch(runtime.Version())
	if len(m) != 3 {
		return 1, 25
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 1, 25
	}
	return maj, min
}

func routeShouldSkipBuildConstraint(src []byte) bool {
	maxMaj, maxMin := routeCurrentGoVersion()
	lines := bytes.Split(src, []byte("\n"))
	for _, raw := range lines {
		line := strings.TrimSpace(string(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "package ") || strings.HasPrefix(line, "package\t") {
			break
		}
		if !strings.HasPrefix(line, "//go:build") {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			continue
		}
		if !routeBuildExprSatisfiable(expr, true, maxMaj, maxMin) {
			return true
		}
	}
	return false
}

func routeBuildExprSatisfiable(expr constraint.Expr, want bool, maxMaj, maxMin int) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		tag := e.Tag
		if tag == "fwexp" {
			return !want
		}
		if m := reRouteGoTagVersion.FindStringSubmatch(tag); len(m) == 3 {
			maj, err1 := strconv.Atoi(m[1])
			min, err2 := strconv.Atoi(m[2])
			if err1 == nil && err2 == nil {
				supported := maj < maxMaj || (maj == maxMaj && min <= maxMin)
				return supported == want
			}
		}
		return true
	case *constraint.NotExpr:
		return routeBuildExprSatisfiable(e.X, !want, maxMaj, maxMin)
	case *constraint.AndExpr:
		if want {
			return routeBuildExprSatisfiable(e.X, true, maxMaj, maxMin) &&
				routeBuildExprSatisfiable(e.Y, true, maxMaj, maxMin)
		}
		return routeBuildExprSatisfiable(e.X, false, maxMaj, maxMin) ||
			routeBuildExprSatisfiable(e.Y, false, maxMaj, maxMin)
	case *constraint.OrExpr:
		if want {
			return routeBuildExprSatisfiable(e.X, true, maxMaj, maxMin) ||
				routeBuildExprSatisfiable(e.Y, true, maxMaj, maxMin)
		}
		return routeBuildExprSatisfiable(e.X, false, maxMaj, maxMin) &&
			routeBuildExprSatisfiable(e.Y, false, maxMaj, maxMin)
	default:
		return true
	}
}

func walkRouteGoFiles(rootDir string, fn func(filePath string, src []byte) error) error {
	return filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != rootDir && routeSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if routeShouldSkipBuildConstraint(src) {
			return nil
		}
		return fn(p, src)
	})
}

func isSupportedRouteParamType(t string) bool {
	switch t {
	case "string", "int", "int64":
		return true
	default:
		return false
	}
}

func parseParamCommentLine(text string) (name, goType string, ok bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(text, "//"))
	m := reRouteParamComment.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return "", "", false
	}
	return m[1], m[2], true
}

// collectNearbyParamComments collects //fw:param <name> <type> hints attached to
// callLine (inline, contiguous preceding comment lines, or enclosing func doc).
func collectNearbyParamComments(fset *token.FileSet, file *ast.File, callLine int, funcDoc *ast.CommentGroup) map[string]string {
	hints := make(map[string]string)

	// Lowest precedence: enclosing function doc comment.
	if funcDoc != nil {
		for _, c := range funcDoc.List {
			if name, goType, ok := parseParamCommentLine(c.Text); ok {
				hints[name] = goType
			}
		}
	}

	// Build line -> comment text index for contiguous preceding lines & inline comment.
	byLine := make(map[int][]string)
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			ln := fset.Position(c.Pos()).Line
			byLine[ln] = append(byLine[ln], c.Text)
		}
	}

	// Walk upward across contiguous comment-only lines directly above callLine.
	var above []int
	for ln := callLine - 1; ln >= 1; ln-- {
		if len(byLine[ln]) == 0 {
			break
		}
		above = append(above, ln)
	}
	for i := len(above) - 1; i >= 0; i-- {
		for _, txt := range byLine[above[i]] {
			if name, goType, ok := parseParamCommentLine(txt); ok {
				hints[name] = goType
			}
		}
	}

	// Highest precedence: inline comment on callLine itself.
	for _, txt := range byLine[callLine] {
		if name, goType, ok := parseParamCommentLine(txt); ok {
			hints[name] = goType
		}
	}

	return hints
}

func isRouteRegisterCall(call *ast.CallExpr) bool {
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		return fn.Sel.Name == "Handle" || fn.Sel.Name == "HandlePage"
	case *ast.Ident:
		return fn.Name == "Handle" || fn.Name == "HandlePage"
	default:
		return false
	}
}

func extractPatternString(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(s, "/") {
		return "", false
	}
	return s, true
}

func sanitizeParamName(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, "...")
	raw = strings.TrimPrefix(raw, "...")
	raw = strings.TrimPrefix(raw, "*")

	var b strings.Builder
	upperNext := false
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if b.Len() == 0 {
				if unicode.IsDigit(r) {
					b.WriteByte('p')
				}
				b.WriteRune(unicode.ToLower(r))
			} else if upperNext {
				b.WriteRune(unicode.ToUpper(r))
			} else {
				b.WriteRune(r)
			}
			upperNext = false
		} else {
			upperNext = b.Len() > 0
		}
	}
	name := b.String()
	if name == "" {
		return "param"
	}
	if goKeywords[name] {
		return name + "Param"
	}
	return name
}

func parseRoutePattern(pattern string, commentHints map[string]string) (canonical string, params []RouteParam, err error) {
	var canonicalBuf strings.Builder
	last := 0
	usedNames := make(map[string]int)

	matches := reRouteParamSeg.FindAllStringSubmatchIndex(pattern, -1)
	for _, m := range matches {
		canonicalBuf.WriteString(pattern[last:m[0]])
		rawSpec := strings.TrimSpace(pattern[m[2]:m[3]])
		last = m[1]

		rawName := rawSpec
		explicitType := ""
		if colon := strings.IndexByte(rawSpec, ':'); colon >= 0 {
			rawName = strings.TrimSpace(rawSpec[:colon])
			explicitType = strings.TrimSpace(rawSpec[colon+1:])
		}

		cleanName := sanitizeParamName(rawName)
		if count := usedNames[cleanName]; count > 0 {
			usedNames[cleanName] = count + 1
			cleanName = fmt.Sprintf("%s%d", cleanName, count+1)
		} else {
			usedNames[cleanName] = 1
		}

		goType := "string"
		if explicitType != "" {
			if !isSupportedRouteParamType(explicitType) {
				return "", nil, fmt.Errorf("gen-routes: unsupported param type %q for param %q in pattern %q (allowed: string, int, int64)", explicitType, rawName, pattern)
			}
			goType = explicitType
		} else if t, ok := commentHints[rawName]; ok {
			if !isSupportedRouteParamType(t) {
				return "", nil, fmt.Errorf("gen-routes: unsupported //fw:param type %q for param %q in pattern %q (allowed: string, int, int64)", t, rawName, pattern)
			}
			goType = t
		} else if t, ok := commentHints[cleanName]; ok {
			if !isSupportedRouteParamType(t) {
				return "", nil, fmt.Errorf("gen-routes: unsupported //fw:param type %q for param %q in pattern %q (allowed: string, int, int64)", t, cleanName, pattern)
			}
			goType = t
		}

		canonicalBuf.WriteByte('{')
		canonicalBuf.WriteString(cleanName)
		canonicalBuf.WriteByte('}')

		params = append(params, RouteParam{
			Name:   cleanName,
			GoType: goType,
		})
	}
	canonicalBuf.WriteString(pattern[last:])
	return canonicalBuf.String(), params, nil
}

func toPascalSegment(s string) string {
	var b strings.Builder
	upperNext := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if upperNext {
				b.WriteRune(unicode.ToUpper(r))
				upperNext = false
			} else {
				b.WriteRune(r)
			}
		} else {
			upperNext = true
		}
	}
	return b.String()
}

func singularizeWord(w string) string {
	if len(w) <= 2 {
		return w
	}
	lower := strings.ToLower(w)
	if strings.HasSuffix(lower, "ss") || strings.HasSuffix(lower, "us") || strings.HasSuffix(lower, "is") {
		return w
	}
	if strings.HasSuffix(lower, "ies") && len(w) > 3 {
		return w[:len(w)-3] + "y"
	}
	if strings.HasSuffix(lower, "s") {
		return w[:len(w)-1]
	}
	return w
}

func buildRouteFuncBaseName(pattern string) string {
	trimmed := strings.Trim(pattern, "/")
	if trimmed == "" {
		return "Home"
	}
	parts := strings.Split(trimmed, "/")
	var tokens []string
	for i, part := range parts {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			// Skip param token when preceded by a static segment; singularize that segment.
			if len(tokens) > 0 {
				continue
			}
			inner := strings.TrimSuffix(strings.TrimPrefix(part, "{"), "}")
			if colon := strings.IndexByte(inner, ':'); colon >= 0 {
				inner = inner[:colon]
			}
			tokens = append(tokens, "By"+toPascalSegment(sanitizeParamName(inner)))
			continue
		}
		seg := toPascalSegment(part)
		if seg == "" {
			continue
		}
		if i+1 < len(parts) && strings.HasPrefix(parts[i+1], "{") && strings.HasSuffix(parts[i+1], "}") {
			seg = singularizeWord(seg)
		}
		tokens = append(tokens, seg)
	}
	name := strings.Join(tokens, "")
	if name == "" {
		return "Home"
	}
	first := rune(name[0])
	if !unicode.IsLetter(first) && first != '_' {
		name = "Route" + name
	}
	return name
}

func assignUniqueFuncNames(routes []DiscoveredRoute) {
	used := make(map[string]bool, len(routes))
	for i := range routes {
		base := routes[i].FuncName
		if base == "" {
			base = buildRouteFuncBaseName(routes[i].Pattern)
		}
		if !used[base] {
			routes[i].FuncName = base
			used[base] = true
			continue
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s%d", base, n)
			if !used[cand] {
				routes[i].FuncName = cand
				used[cand] = true
				break
			}
		}
	}
}

// DiscoverRoutes AST-scans non-test Go source files under rootDir for
// `.Handle("/...", ...)` and `HandlePage("/...", ...)` calls, deduplicates
// deterministically by canonical pattern, and assigns unique PascalCase Go
// constructor names.
func DiscoverRoutes(rootDir string) ([]DiscoveredRoute, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, fmt.Errorf("gen-routes: rootDir must not be empty")
	}
	fset := token.NewFileSet()
	byPattern := make(map[string]DiscoveredRoute)

	err := walkRouteGoFiles(rootDir, func(filePath string, src []byte) error {
		file, err := parser.ParseFile(fset, filePath, src, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("gen-routes: parse %s: %w", filePath, err)
		}
		rel, err := filepath.Rel(rootDir, filePath)
		if err != nil {
			rel = filePath
		}
		relSlash := filepath.ToSlash(rel)

		var inspectNode func(n ast.Node, funcDoc *ast.CommentGroup) error
		inspectNode = func(n ast.Node, funcDoc *ast.CommentGroup) error {
			var visitErr error
			ast.Inspect(n, func(cur ast.Node) bool {
				if visitErr != nil || cur == nil {
					return false
				}
				if fn, ok := cur.(*ast.FuncDecl); ok && fn != n {
					if fn.Body != nil {
						visitErr = inspectNode(fn.Body, fn.Doc)
					}
					return false
				}
				call, ok := cur.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 || !isRouteRegisterCall(call) {
					return true
				}
				pattern, ok := extractPatternString(call.Args[0])
				if !ok {
					return true
				}
				line := fset.Position(call.Pos()).Line
				hints := collectNearbyParamComments(fset, file, line, funcDoc)
				canonical, params, err := parseRoutePattern(pattern, hints)
				if err != nil {
					visitErr = fmt.Errorf("%s:%d: %w", relSlash, line, err)
					return false
				}

				cand := DiscoveredRoute{
					Pattern:  canonical,
					FuncName: buildRouteFuncBaseName(canonical),
					Params:   params,
					File:     relSlash,
					Line:     line,
				}
				if existing, exists := byPattern[canonical]; exists {
					// Preserve any non-default param type discovered at either site.
					for i := range existing.Params {
						if existing.Params[i].GoType == "string" && i < len(cand.Params) && cand.Params[i].GoType != "string" {
							existing.Params[i].GoType = cand.Params[i].GoType
						}
					}
					if cand.File < existing.File || (cand.File == existing.File && cand.Line < existing.Line) {
						existing.File = cand.File
						existing.Line = cand.Line
					}
					byPattern[canonical] = existing
					return true
				}
				byPattern[canonical] = cand
				return true
			})
			return visitErr
		}

		return inspectNode(file, nil)
	})
	if err != nil {
		return nil, err
	}

	routes := make([]DiscoveredRoute, 0, len(byPattern))
	for _, r := range byPattern {
		routes = append(routes, r)
	}
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Pattern != routes[j].Pattern {
			return routes[i].Pattern < routes[j].Pattern
		}
		if routes[i].File != routes[j].File {
			return routes[i].File < routes[j].File
		}
		return routes[i].Line < routes[j].Line
	})
	assignUniqueFuncNames(routes)
	return routes, nil
}

func formatRouteExpr(pattern string, params []RouteParam) (expr string, needsURL bool, needsStrconv bool, err error) {
	if len(params) == 0 {
		return strconv.Quote(pattern), false, false, nil
	}

	matches := reRouteParamSeg.FindAllStringSubmatchIndex(pattern, -1)
	if len(matches) != len(params) {
		return "", false, false, fmt.Errorf("gen-routes: pattern %q has %d placeholders but %d params", pattern, len(matches), len(params))
	}

	var parts []string
	last := 0
	for i, m := range matches {
		if m[0] > last {
			parts = append(parts, strconv.Quote(pattern[last:m[0]]))
		}
		p := params[i]
		if !reGoIdent.MatchString(p.Name) || goKeywords[p.Name] {
			return "", false, false, fmt.Errorf("gen-routes: invalid parameter identifier %q in route %q", p.Name, pattern)
		}
		switch p.GoType {
		case "", "string":
			needsURL = true
			parts = append(parts, fmt.Sprintf("url.PathEscape(%s)", p.Name))
		case "int":
			needsStrconv = true
			parts = append(parts, fmt.Sprintf("strconv.Itoa(%s)", p.Name))
		case "int64":
			needsStrconv = true
			parts = append(parts, fmt.Sprintf("strconv.FormatInt(%s, 10)", p.Name))
		default:
			return "", false, false, fmt.Errorf("gen-routes: unsupported param type %q for %q in route %q", p.GoType, p.Name, pattern)
		}
		last = m[1]
	}
	if last < len(pattern) {
		parts = append(parts, strconv.Quote(pattern[last:]))
	}
	return strings.Join(parts, " + "), needsURL, needsStrconv, nil
}

// GenerateTypedRoutes emits go/format-clean Go source with type-checked route
// constructor functions for every supplied route.
func GenerateTypedRoutes(pkgName string, routes []DiscoveredRoute) ([]byte, error) {
	pkg := strings.TrimSpace(pkgName)
	if pkg == "" {
		pkg = "routes"
	}
	if !reGoIdent.MatchString(pkg) || goKeywords[pkg] {
		return nil, fmt.Errorf("gen-routes: invalid package name %q", pkgName)
	}

	sorted := make([]DiscoveredRoute, len(routes))
	copy(sorted, routes)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].FuncName != sorted[j].FuncName {
			return sorted[i].FuncName < sorted[j].FuncName
		}
		return sorted[i].Pattern < sorted[j].Pattern
	})

	type renderedRoute struct {
		funcName string
		pattern  string
		sig      string
		expr     string
	}
	seenFuncs := make(map[string]bool, len(sorted))
	rendered := make([]renderedRoute, 0, len(sorted))
	needsURL := false
	needsStrconv := false

	for _, r := range sorted {
		fn := r.FuncName
		if fn == "" {
			fn = buildRouteFuncBaseName(r.Pattern)
		}
		if !reGoIdent.MatchString(fn) || goKeywords[fn] {
			return nil, fmt.Errorf("gen-routes: invalid route function name %q for pattern %q", fn, r.Pattern)
		}
		if seenFuncs[fn] {
			return nil, fmt.Errorf("gen-routes: duplicate route function name %q", fn)
		}
		seenFuncs[fn] = true

		params := make([]RouteParam, len(r.Params))
		copy(params, r.Params)
		for i := range params {
			if params[i].GoType == "" {
				params[i].GoType = "string"
			}
		}

		expr, u, s, err := formatRouteExpr(r.Pattern, params)
		if err != nil {
			return nil, err
		}
		needsURL = needsURL || u
		needsStrconv = needsStrconv || s

		var sigParts []string
		for _, p := range params {
			sigParts = append(sigParts, p.Name+" "+p.GoType)
		}
		rendered = append(rendered, renderedRoute{
			funcName: fn,
			pattern:  r.Pattern,
			sig:      strings.Join(sigParts, ", "),
			expr:     expr,
		})
	}

	var buf strings.Builder
	buf.WriteString("// Code generated by fw gen-routes; DO NOT EDIT.\n\n")
	fmt.Fprintf(&buf, "package %s\n\n", pkg)

	var imports []string
	if needsURL {
		imports = append(imports, "net/url")
	}
	if needsStrconv {
		imports = append(imports, "strconv")
	}
	if len(imports) == 1 {
		fmt.Fprintf(&buf, "import %q\n\n", imports[0])
	} else if len(imports) > 1 {
		buf.WriteString("import (\n")
		for _, imp := range imports {
			fmt.Fprintf(&buf, "\t%q\n", imp)
		}
		buf.WriteString(")\n\n")
	}

	for _, rr := range rendered {
		fmt.Fprintf(&buf, "// %s returns the path for %q.\n", rr.funcName, rr.pattern)
		fmt.Fprintf(&buf, "func %s(%s) string {\n\treturn %s\n}\n\n", rr.funcName, rr.sig, rr.expr)
	}

	formatted, err := format.Source([]byte(buf.String()))
	if err != nil {
		return nil, fmt.Errorf("gen-routes: gofmt failed: %w\n%s", err, buf.String())
	}
	return formatted, nil
}

// WriteTypedRoutes discovers routes under rootDir, generates typed route
// constructors in package pkgName, writes them to outFile, and returns the
// discovered routes.
func WriteTypedRoutes(rootDir, outFile, pkgName string) ([]DiscoveredRoute, error) {
	if strings.TrimSpace(outFile) == "" {
		return nil, fmt.Errorf("gen-routes: outFile must not be empty")
	}
	routes, err := DiscoverRoutes(rootDir)
	if err != nil {
		return nil, err
	}
	src, err := GenerateTypedRoutes(pkgName, routes)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
		return nil, fmt.Errorf("gen-routes: mkdir %s: %w", filepath.Dir(outFile), err)
	}
	if err := os.WriteFile(outFile, src, 0o644); err != nil {
		return nil, fmt.Errorf("gen-routes: write %s: %w", outFile, err)
	}
	return routes, nil
}
