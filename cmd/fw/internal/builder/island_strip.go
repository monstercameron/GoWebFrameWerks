package builder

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
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// IslandDecl describes an exported Go function annotated with //fw:island.
type IslandDecl struct {
	Name     string
	PkgPath  string
	PkgAlias string
	FuncName string
	File     string
	Line     int
}

const (
	fwAppImportPath = "github.com/monstercameron/GoWebFrameWerks/app"
	maxFWIdentLen   = 128
)

var (
	skipScanDirs = map[string]bool{
		".git":         true,
		"dist":         true,
		"node_modules": true,
		"vendor":       true,
		".fw":          true,
	}
	reGoVersion     = regexp.MustCompile(`go(\d+)\.(\d+)`)
	reGoTagVersion  = regexp.MustCompile(`^go(\d+)\.(\d+)$`)
	reIslandName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	reDirectiveKV   = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9_-]*)=("([^"]*)"|'([^']*)'|([^\s,;]+))`)
	reservedGoAlias = map[string]bool{
		"app": true, "context": true, "main": true, "reg": true, "ctx": true,
		"cancel": true, "dispose": true,
		"break": true, "case": true, "chan": true, "const": true, "continue": true,
		"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
		"func": true, "go": true, "goto": true, "if": true, "import": true,
		"interface": true, "map": true, "package": true, "range": true, "return": true,
		"select": true, "struct": true, "switch": true, "type": true, "var": true,
	}
)

// currentGoVersion parses runtime.Version() into (major, minor), defaulting to (1, 25).
func currentGoVersion() (int, int) {
	m := reGoVersion.FindStringSubmatch(runtime.Version())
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

// shouldSkipBuildConstraint reports whether src carries a //go:build directive
// that requires the fwexp build tag or a Go release newer than the current runtime.
func shouldSkipBuildConstraint(src []byte) bool {
	maxMaj, maxMin := currentGoVersion()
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
		if !buildExprSatisfiable(expr, true, maxMaj, maxMin) {
			return true
		}
	}
	return false
}

// buildExprSatisfiable conservatively checks whether expr can evaluate to want
// when fwexp is false and goM.N tags with (M, N) > (maxMaj, maxMin) are false.
func buildExprSatisfiable(expr constraint.Expr, want bool, maxMaj, maxMin int) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		tag := e.Tag
		if tag == "fwexp" {
			return !want
		}
		if m := reGoTagVersion.FindStringSubmatch(tag); len(m) == 3 {
			maj, err1 := strconv.Atoi(m[1])
			min, err2 := strconv.Atoi(m[2])
			if err1 == nil && err2 == nil {
				supported := maj < maxMaj || (maj == maxMaj && min <= maxMin)
				return supported == want
			}
		}
		return true
	case *constraint.NotExpr:
		return buildExprSatisfiable(e.X, !want, maxMaj, maxMin)
	case *constraint.AndExpr:
		if want {
			return buildExprSatisfiable(e.X, true, maxMaj, maxMin) &&
				buildExprSatisfiable(e.Y, true, maxMaj, maxMin)
		}
		return buildExprSatisfiable(e.X, false, maxMaj, maxMin) ||
			buildExprSatisfiable(e.Y, false, maxMaj, maxMin)
	case *constraint.OrExpr:
		if want {
			return buildExprSatisfiable(e.X, true, maxMaj, maxMin) ||
				buildExprSatisfiable(e.Y, true, maxMaj, maxMin)
		}
		return buildExprSatisfiable(e.X, false, maxMaj, maxMin) &&
			buildExprSatisfiable(e.Y, false, maxMaj, maxMin)
	default:
		return true
	}
}

// walkGoFiles walks rootDir calling fn for each non-test .go file outside ignored
// build/vendor directories and without fwexp or future-Go-version build constraints.
func walkGoFiles(rootDir string, fn func(filePath string, src []byte) error) error {
	return filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != rootDir && skipScanDirs[d.Name()] {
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
		if shouldSkipBuildConstraint(src) {
			return nil
		}
		return fn(p, src)
	})
}

// resolvePkgPath converts a file path under rootDir into its Go import path under modulePath.
func resolvePkgPath(rootDir, filePath, modulePath string) string {
	rel, err := filepath.Rel(rootDir, filepath.Dir(filePath))
	if err != nil {
		return strings.TrimRight(modulePath, "/")
	}
	slash := filepath.ToSlash(rel)
	mod := strings.TrimRight(modulePath, "/")
	if slash == "." || slash == "" {
		return mod
	}
	if mod == "" {
		return slash
	}
	return mod + "/" + slash
}

// parseFWDirective looks for a comment line starting with `//fw:<name>` (or `// fw:<name>`)
// in doc and returns (true, kvMap) for the first matching directive line.
func parseFWDirective(doc *ast.CommentGroup, directive string) (bool, map[string]string) {
	if doc == nil {
		return false, nil
	}
	target := "fw:" + directive
	for _, c := range doc.List {
		text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		if text == target {
			return true, map[string]string{}
		}
		if strings.HasPrefix(text, target) {
			next := text[len(target)]
			if next != ' ' && next != '\t' && next != ':' {
				continue
			}
			rest := strings.TrimSpace(text[len(target):])
			kv := make(map[string]string)
			for _, m := range reDirectiveKV.FindAllStringSubmatch(rest, -1) {
				key := strings.ToLower(m[1])
				val := m[3]
				if val == "" {
					val = m[4]
				}
				if val == "" {
					val = m[5]
				}
				kv[key] = val
			}
			return true, kv
		}
	}
	return false, nil
}

// toKebabCase converts Go identifiers like CounterWidget or HTTPChart to kebab-case.
func toKebabCase(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				if unicode.IsLower(prev) || unicode.IsDigit(prev) {
					b.WriteByte('-')
				} else if i+1 < len(runes) && unicode.IsLower(runes[i+1]) && prev != '-' && prev != '_' {
					b.WriteByte('-')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else if r == '_' {
			if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
				b.WriteByte('-')
			}
		} else {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return strings.Trim(b.String(), "-")
}

func isValidFWName(name string) bool {
	if len(name) == 0 || len(name) > maxFWIdentLen {
		return false
	}
	if strings.Contains(name, "..") {
		return false
	}
	return reIslandName.MatchString(name)
}

func sanitizePkgAlias(pkgPath string, used map[string]bool) string {
	base := path.Base(pkgPath)
	var b strings.Builder
	for i, r := range base {
		if unicode.IsLetter(r) || r == '_' || (i > 0 && unicode.IsDigit(r)) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	alias := b.String()
	if alias == "" || alias == "." || reservedGoAlias[alias] {
		alias = "islandpkg"
	}
	if !used[alias] {
		used[alias] = true
		return alias
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s%d", alias, i)
		if !used[cand] {
			used[cand] = true
			return cand
		}
	}
}

func assignIslandAliases(decls []IslandDecl) []IslandDecl {
	out := make([]IslandDecl, len(decls))
	copy(out, decls)
	pkgToAlias := make(map[string]string)
	used := make(map[string]bool)
	for i := range out {
		if out[i].PkgAlias != "" {
			if existing, ok := pkgToAlias[out[i].PkgPath]; ok {
				out[i].PkgAlias = existing
				continue
			}
			if !used[out[i].PkgAlias] && !reservedGoAlias[out[i].PkgAlias] {
				pkgToAlias[out[i].PkgPath] = out[i].PkgAlias
				used[out[i].PkgAlias] = true
				continue
			}
		}
		if existing, ok := pkgToAlias[out[i].PkgPath]; ok {
			out[i].PkgAlias = existing
			continue
		}
		alias := sanitizePkgAlias(out[i].PkgPath, used)
		pkgToAlias[out[i].PkgPath] = alias
		out[i].PkgAlias = alias
	}
	return out
}

// ScanIslands walks rootDir and finds exported package-level functions annotated
// with //fw:island or //fw:island name=<name> in their doc comments.
func ScanIslands(rootDir, modulePath string) ([]IslandDecl, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, fmt.Errorf("island scan: rootDir must not be empty")
	}
	fset := token.NewFileSet()
	var decls []IslandDecl
	seenNames := make(map[string]string)

	err := walkGoFiles(rootDir, func(filePath string, src []byte) error {
		file, err := parser.ParseFile(fset, filePath, src, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("island scan: parse %s: %w", filePath, err)
		}
		pkgPath := resolvePkgPath(rootDir, filePath, modulePath)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !ast.IsExported(fn.Name.Name) {
				continue
			}
			found, kv := parseFWDirective(fn.Doc, "island")
			if !found {
				continue
			}
			name := kv["name"]
			if name == "" {
				name = toKebabCase(fn.Name.Name)
			}
			if !isValidFWName(name) {
				return fmt.Errorf("island scan: invalid island name %q in %s:%d", name, filePath, fset.Position(fn.Pos()).Line)
			}
			if prev, exists := seenNames[name]; exists {
				return fmt.Errorf("island scan: duplicate island name %q in %s and %s", name, prev, filePath)
			}
			seenNames[name] = filePath
			decls = append(decls, IslandDecl{
				Name:     name,
				PkgPath:  pkgPath,
				FuncName: fn.Name.Name,
				File:     filePath,
				Line:     fset.Position(fn.Pos()).Line,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(decls, func(i, j int) bool {
		if decls[i].Name != decls[j].Name {
			return decls[i].Name < decls[j].Name
		}
		if decls[i].PkgPath != decls[j].PkgPath {
			return decls[i].PkgPath < decls[j].PkgPath
		}
		return decls[i].FuncName < decls[j].FuncName
	})

	return assignIslandAliases(decls), nil
}

// GenerateIslandEntrypoint generates a minimal, go/format-clean //go:build js && wasm
// main package that imports only the packages declaring islands and mounts each island
// onto [data-fw-island="<name>"].
func GenerateIslandEntrypoint(decls []IslandDecl) ([]byte, error) {
	if len(decls) == 0 {
		raw := `// Code generated by fw island-strip. DO NOT EDIT.
//go:build js && wasm

package main

func main() {}
`
		return format.Source([]byte(raw))
	}

	sorted := assignIslandAliases(decls)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Name != sorted[j].Name {
			return sorted[i].Name < sorted[j].Name
		}
		if sorted[i].PkgPath != sorted[j].PkgPath {
			return sorted[i].PkgPath < sorted[j].PkgPath
		}
		return sorted[i].FuncName < sorted[j].FuncName
	})

	seenNames := make(map[string]bool, len(sorted))
	type imp struct {
		alias string
		path  string
	}
	seenPkgs := make(map[string]bool)
	var imports []imp
	for _, d := range sorted {
		if !isValidFWName(d.Name) {
			return nil, fmt.Errorf("island entrypoint: invalid island name %q", d.Name)
		}
		if seenNames[d.Name] {
			return nil, fmt.Errorf("island entrypoint: duplicate island name %q", d.Name)
		}
		seenNames[d.Name] = true
		if d.PkgPath == "" || d.FuncName == "" {
			return nil, fmt.Errorf("island entrypoint: island %q missing package path or function name", d.Name)
		}
		if !seenPkgs[d.PkgPath] {
			seenPkgs[d.PkgPath] = true
			imports = append(imports, imp{alias: d.PkgAlias, path: d.PkgPath})
		}
	}
	sort.Slice(imports, func(i, j int) bool {
		return imports[i].path < imports[j].path
	})

	var buf strings.Builder
	buf.WriteString("// Code generated by fw island-strip. DO NOT EDIT.\n")
	buf.WriteString("//go:build js && wasm\n\n")
	buf.WriteString("package main\n\n")
	buf.WriteString("import (\n")
	buf.WriteString("\t\"context\"\n\n")
	fmt.Fprintf(&buf, "\t%q\n", fwAppImportPath)
	for _, im := range imports {
		fmt.Fprintf(&buf, "\t%s %q\n", im.alias, im.path)
	}
	buf.WriteString(")\n\n")
	buf.WriteString("// Mounted island selectors:\n")
	for _, d := range sorted {
		fmt.Fprintf(&buf, "//   - [data-fw-island=%q] -> %s.%s\n", d.Name, d.PkgAlias, d.FuncName)
	}
	buf.WriteString("func main() {\n")
	buf.WriteString("\treg := app.NewIslandRegistry()\n")
	for _, d := range sorted {
		fmt.Fprintf(&buf, "\treg.Register(%q, %s.%s)\n", d.Name, d.PkgAlias, d.FuncName)
	}
	buf.WriteString("\n\tctx, cancel := context.WithCancel(context.Background())\n")
	buf.WriteString("\tdefer cancel()\n")
	buf.WriteString("\tdispose := app.MountIslands(ctx, reg)\n")
	buf.WriteString("\tdefer dispose()\n")
	buf.WriteString("\tselect {}\n")
	buf.WriteString("}\n")

	formatted, err := format.Source([]byte(buf.String()))
	if err != nil {
		return nil, fmt.Errorf("island entrypoint: gofmt failed: %w\n%s", err, buf.String())
	}
	return formatted, nil
}

// WriteIslandEntrypoint scans rootDir for //fw:island declarations, generates the
// minimal Wasm entrypoint, writes it to outFile, and returns the discovered declarations.
func WriteIslandEntrypoint(rootDir, outFile, modulePath string) ([]IslandDecl, error) {
	if strings.TrimSpace(outFile) == "" {
		return nil, fmt.Errorf("island entrypoint: outFile must not be empty")
	}
	decls, err := ScanIslands(rootDir, modulePath)
	if err != nil {
		return nil, err
	}
	src, err := GenerateIslandEntrypoint(decls)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
		return nil, fmt.Errorf("island entrypoint: mkdir %s: %w", filepath.Dir(outFile), err)
	}
	if err := os.WriteFile(outFile, src, 0o644); err != nil {
		return nil, fmt.Errorf("island entrypoint: write %s: %w", outFile, err)
	}
	return decls, nil
}
