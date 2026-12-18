package tools

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

const (
	// FixRuleKeyedListAliases rewrites deprecated KeyedList aliases (Insert, UpdateByKey, RemoveByKey).
	FixRuleKeyedListAliases = "FW-FIX-KEYEDLIST-ALIASES"
	// FixRuleRawFontFamily rewrites css.RawDecl("font-family", x) to css.FontFamily(x).
	FixRuleRawFontFamily = "FW-FIX-RAW-FONT-FAMILY"
	// FixRuleWhenItemSingle flattens redundant h.Fragment(...) inside h.WhenItem(...).
	FixRuleWhenItemSingle = "FW-FIX-WHENITEM-SINGLE"
	// FixRuleStyleTWWrapper unwraps redundant css.Style(tw.Class(...)) to tw.Class(...).
	FixRuleStyleTWWrapper = "FW-FIX-STYLE-TW-WRAPPER"
	// FixRuleBareString wraps bare string literals passed directly to h.* element constructors in h.T(...).
	FixRuleBareString = "FW-FIX-BARE-STRING"
)

var hBareStringElementConstructors = map[string]bool{
	// Item container / grouping constructors in h taking only ...Item.
	"Fragment": true,
	"Items":    true,
	"Group":    true,

	// HTML element constructors in h/elements.go (all take only items ...Item).
	"Div":        true,
	"Span":       true,
	"Main":       true,
	"Section":    true,
	"Article":    true,
	"Header":     true,
	"Footer":     true,
	"Nav":        true,
	"Aside":      true,
	"H1":         true,
	"H2":         true,
	"H3":         true,
	"H4":         true,
	"H5":         true,
	"H6":         true,
	"P":          true,
	"Strong":     true,
	"Em":         true,
	"Small":      true,
	"Code":       true,
	"Pre":        true,
	"Blockquote": true,
	"A":          true,
	"Img":        true,
	"Button":     true,
	"Form":       true,
	"Input":      true,
	"Textarea":   true,
	"Select":     true,
	"Option":     true,
	"OptGroup":   true,
	"Label":      true,
	"Fieldset":   true,
	"Legend":     true,
	"Ul":         true,
	"Ol":         true,
	"Li":         true,
	"Table":      true,
	"Thead":      true,
	"Tbody":      true,
	"Tfoot":      true,
	"Tr":         true,
	"Th":         true,
	"Td":         true,
	"Dialog":     true,
	"Details":    true,
	"Summary":    true,
	"Canvas":     true,
	"Br":         true,
	"Hr":         true,
	"Time":       true,
	"Mark":       true,
	"Html":       true,
	"Head":       true,
	"Body":       true,
	"Meta":       true,
	"LinkEl":     true,
	"Title":      true,
	"Script":     true,
	"Style":      true,
	"Template":   true,

	// SVG element constructors in h/elements.go (all take only items ...Item).
	"Svg":            true,
	"G":              true,
	"Path":           true,
	"Circle":         true,
	"SVGRect":        true,
	"Line":           true,
	"Polygon":        true,
	"Defs":           true,
	"LinearGradient": true,
	"SVGStop":        true,
	"ClipPath":       true,
	"ForeignObject":  true,
}

var keyedListMethodAliases = map[string]struct {
	replacement string
	argCount    int
}{
	"Insert":      {replacement: "InsertAt", argCount: 2},
	"UpdateByKey": {replacement: "UpdateKey", argCount: 2},
	"RemoveByKey": {replacement: "RemoveKey", argCount: 1},
}

// FixChange describes one AST codemod replacement.
type FixChange struct {
	Rule   string `json:"rule"`
	Line   int    `json:"line"`
	Col    int    `json:"col"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// FixFileReport summarizes codemod replacements for a single Go source file.
type FixFileReport struct {
	File         string      `json:"file"`
	Replacements int         `json:"replacements"`
	Applied      bool        `json:"applied"`
	Changes      []FixChange `json:"changes"`
}

// FixReport summarizes a `fw fix` AST migration run.
type FixReport struct {
	RootDir           string            `json:"rootDir"`
	Write             bool              `json:"write"`
	DryRun            bool              `json:"dryRun"`
	FilesScanned      int               `json:"filesScanned"`
	FilesModified     int               `json:"filesModified"`
	TotalReplacements int               `json:"totalReplacements"`
	Files             []FixFileReport   `json:"files"`
	Diagnostics       []diag.Diagnostic `json:"diagnostics,omitempty"`
}

// RunFix runs GoWebFrameWerks AST codemods across Go source files under rootDir.
// By default (write=false) it operates as a dry-run; when write=true it writes
// go/format-formatted changes back to disk.
func RunFix(rootDir string, write bool) (*FixReport, error) {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "."
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve root dir %q: %w", rootDir, err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("stat root dir %q: %w", rootDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("fix target %q is not a directory", rootDir)
	}

	rep := &FixReport{
		RootDir: filepath.ToSlash(absRoot),
		Write:   write,
		DryRun:  !write,
		Files:   []FixFileReport{},
	}

	fset := token.NewFileSet()
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}

		srcBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read %q: %w", path, readErr)
		}
		f, parseErr := parser.ParseFile(fset, path, srcBytes, parser.ParseComments)
		if parseErr != nil {
			return fmt.Errorf("parse %q: %w", path, parseErr)
		}

		rep.FilesScanned++
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		changes, formatted, changed, fixErr := applyFixRulesToFile(fset, f)
		if fixErr != nil {
			return fmt.Errorf("format %q: %w", path, fixErr)
		}
		if !changed || len(changes) == 0 {
			return nil
		}

		applied := false
		if write {
			mode := fs.FileMode(0o644)
			if fi, statErr := d.Info(); statErr == nil {
				mode = fi.Mode().Perm()
			}
			if writeErr := os.WriteFile(path, formatted, mode); writeErr != nil {
				return fmt.Errorf("write %q: %w", path, writeErr)
			}
			applied = true
		}

		rep.FilesModified++
		rep.TotalReplacements += len(changes)
		rep.Files = append(rep.Files, FixFileReport{
			File:         relSlash,
			Replacements: len(changes),
			Applied:      applied,
			Changes:      changes,
		})

		for _, ch := range changes {
			sev := "warning"
			msg := fmt.Sprintf("%s: %s -> %s (dry-run)", ch.Rule, ch.Before, ch.After)
			hint := "Re-run `fw fix --write` to apply this codemod."
			if applied {
				sev = "info"
				msg = fmt.Sprintf("%s: rewrote %s -> %s", ch.Rule, ch.Before, ch.After)
				hint = ""
			}
			rep.Diagnostics = append(rep.Diagnostics, diag.Diagnostic{
				Code:     ch.Rule,
				Severity: sev,
				File:     relSlash,
				Line:     ch.Line,
				Col:      ch.Col,
				Message:  msg,
				Hint:     hint,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(rep.Files, func(i, j int) bool {
		return rep.Files[i].File < rep.Files[j].File
	})

	return rep, nil
}

func applyFixRulesToFile(fset *token.FileSet, f *ast.File) ([]FixChange, []byte, bool, error) {
	if f == nil {
		return nil, nil, false, nil
	}

	hasRx := hasExactImport(f, fwRxPkgPath)
	cssAliases, cssDot := importIdents(f, fwCSSPkgPath, false)
	twAliases, twDot := importIdents(f, fwTWPkgPath, false)
	hAliases, hDot := importIdents(f, fwHPkgPath, false)

	if !hasRx && len(cssAliases) == 0 && !cssDot && len(hAliases) == 0 && !hDot {
		return nil, nil, false, nil
	}

	pkgAliases := collectNonDotImportAliases(f)

	var changes []FixChange
	removedCSSStyle := false

	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		// Rule 1: FW-FIX-KEYEDLIST-ALIASES
		if hasRx {
			if sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr); ok {
				if spec, match := keyedListMethodAliases[sel.Sel.Name]; match {
					if len(call.Args) == spec.argCount && !call.Ellipsis.IsValid() && !isImportedPkgSelector(sel.X, pkgAliases) {
						pos := fset.Position(call.Pos())
						before := formatASTExpr(fset, call)
						sel.Sel.Name = spec.replacement
						after := formatASTExpr(fset, call)
						changes = append(changes, FixChange{
							Rule:   FixRuleKeyedListAliases,
							Line:   pos.Line,
							Col:    pos.Column,
							Before: before,
							After:  after,
						})
					}
				}
			}
		}

		// Rule 2: FW-FIX-RAW-FONT-FAMILY
		if len(cssAliases) > 0 || cssDot {
			if matchPkgCall(call, cssAliases, cssDot, "RawDecl") && len(call.Args) == 2 && !call.Ellipsis.IsValid() {
				if prop, okProp := extractStaticStringExpr(call.Args[0]); okProp && strings.EqualFold(strings.TrimSpace(prop), "font-family") {
					pos := fset.Position(call.Pos())
					before := formatASTExpr(fset, call)
					renameCallFun(call, "FontFamily")
					call.Args = []ast.Expr{call.Args[1]}
					after := formatASTExpr(fset, call)
					changes = append(changes, FixChange{
						Rule:   FixRuleRawFontFamily,
						Line:   pos.Line,
						Col:    pos.Column,
						Before: before,
						After:  after,
					})
				}
			}
		}

		// Rule 3a: FW-FIX-WHENITEM-SINGLE — flatten h.Fragment(...) inside h.WhenItem(...)
		if (len(hAliases) > 0 || hDot) && matchPkgCall(call, hAliases, hDot, "WhenItem") && len(call.Args) >= 2 {
			if flattened, ok := flattenWhenItemFragments(fset, call, hAliases, hDot); ok {
				changes = append(changes, flattened...)
			}
		}

		// Rule 3b: FW-FIX-STYLE-TW-WRAPPER — unwrap css.Style(tw.Class(...)) -> tw.Class(...)
		if (len(cssAliases) > 0 || cssDot) && (len(twAliases) > 0 || twDot) {
			if matchPkgCall(call, cssAliases, cssDot, "Style") && len(call.Args) == 1 && !call.Ellipsis.IsValid() {
				if inner, okInner := call.Args[0].(*ast.CallExpr); okInner && matchPkgCall(inner, twAliases, twDot, "Class") {
					pos := fset.Position(call.Pos())
					before := formatASTExpr(fset, call)
					call.Fun = inner.Fun
					call.Lparen = inner.Lparen
					call.Args = inner.Args
					call.Ellipsis = inner.Ellipsis
					call.Rparen = inner.Rparen
					after := formatASTExpr(fset, call)
					removedCSSStyle = true
					changes = append(changes, FixChange{
						Rule:   FixRuleStyleTWWrapper,
						Line:   pos.Line,
						Col:    pos.Column,
						Before: before,
						After:  after,
					})
				}
			}
		}

		// Rule 4: FW-FIX-BARE-STRING — wrap bare string literals passed to h.* element constructors in h.T(...)
		if len(hAliases) > 0 || hDot {
			if hAlias, ok := matchHElementCall(call, hAliases, hDot); ok {
				changes = append(changes, wrapBareStringArgs(fset, call, hAlias, 0)...)
			} else if hAlias, ok := matchPkgCallAlias(call, hAliases, hDot, "WhenItem"); ok && len(call.Args) >= 2 {
				changes = append(changes, wrapBareStringArgs(fset, call, hAlias, 1)...)
			}
		}

		return true
	})

	if len(changes) == 0 {
		return nil, nil, false, nil
	}

	if removedCSSStyle && !cssDot {
		pruneUnusedImportAlias(f, fwCSSPkgPath, cssAliases)
	}

	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return nil, nil, false, err
	}
	return changes, buf.Bytes(), true, nil
}

func flattenWhenItemFragments(fset *token.FileSet, call *ast.CallExpr, hAliases map[string]bool, hDot bool) ([]FixChange, bool) {
	hasFrag := false
	for _, arg := range call.Args[1:] {
		if fc, ok := arg.(*ast.CallExpr); ok && matchPkgCall(fc, hAliases, hDot, "Fragment") {
			if (!fc.Ellipsis.IsValid() && len(fc.Args) > 0) || (len(call.Args) == 2 && len(fc.Args) == 1 && fc.Ellipsis.IsValid()) {
				hasFrag = true
				break
			}
		}
	}
	if !hasFrag {
		return nil, false
	}

	pos := fset.Position(call.Pos())
	before := formatASTExpr(fset, call)

	newArgs := make([]ast.Expr, 0, len(call.Args)+2)
	newArgs = append(newArgs, call.Args[0])
	for _, arg := range call.Args[1:] {
		fc, ok := arg.(*ast.CallExpr)
		if ok && matchPkgCall(fc, hAliases, hDot, "Fragment") {
			if !fc.Ellipsis.IsValid() && len(fc.Args) > 0 {
				newArgs = append(newArgs, fc.Args...)
				continue
			}
			if len(call.Args) == 2 && len(fc.Args) == 1 && fc.Ellipsis.IsValid() && !call.Ellipsis.IsValid() {
				newArgs = append(newArgs, fc.Args[0])
				call.Ellipsis = fc.Ellipsis
				continue
			}
		}
		newArgs = append(newArgs, arg)
	}
	call.Args = newArgs
	after := formatASTExpr(fset, call)

	return []FixChange{{
		Rule:   FixRuleWhenItemSingle,
		Line:   pos.Line,
		Col:    pos.Column,
		Before: before,
		After:  after,
	}}, true
}

func hasExactImport(f *ast.File, pkgPath string) bool {
	for _, imp := range f.Imports {
		if strings.Trim(imp.Path.Value, `"`) == pkgPath {
			return true
		}
	}
	return false
}

func collectNonDotImportAliases(f *ast.File) map[string]bool {
	out := make(map[string]bool)
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				continue
			}
			out[imp.Name.Name] = true
			continue
		}
		parts := strings.Split(p, "/")
		if len(parts) > 0 && parts[len(parts)-1] != "" {
			out[parts[len(parts)-1]] = true
		}
	}
	return out
}

func isImportedPkgSelector(recv ast.Expr, pkgAliases map[string]bool) bool {
	id, ok := recv.(*ast.Ident)
	if !ok {
		return false
	}
	return pkgAliases[id.Name]
}

func matchPkgCall(call *ast.CallExpr, aliases map[string]bool, dot bool, fnName string) bool {
	_, ok := matchPkgCallAlias(call, aliases, dot, fnName)
	return ok
}

func matchPkgCallAlias(call *ast.CallExpr, aliases map[string]bool, dot bool, fnName string) (string, bool) {
	if call == nil {
		return "", false
	}
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if len(aliases) == 0 {
			return "", false
		}
		id, ok := fn.X.(*ast.Ident)
		if ok && aliases[id.Name] && fn.Sel.Name == fnName {
			return id.Name, true
		}
		return "", false
	case *ast.Ident:
		if dot && fn.Name == fnName {
			return "", true
		}
		return "", false
	default:
		return "", false
	}
}

func matchHElementCall(call *ast.CallExpr, hAliases map[string]bool, hDot bool) (string, bool) {
	if call == nil {
		return "", false
	}
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if len(hAliases) == 0 {
			return "", false
		}
		id, ok := fn.X.(*ast.Ident)
		if ok && hAliases[id.Name] && hBareStringElementConstructors[fn.Sel.Name] {
			return id.Name, true
		}
		return "", false
	case *ast.Ident:
		if hDot && hBareStringElementConstructors[fn.Name] {
			return "", true
		}
		return "", false
	default:
		return "", false
	}
}

func wrapBareStringArgs(fset *token.FileSet, call *ast.CallExpr, hAlias string, startIdx int) []FixChange {
	if call == nil || startIdx >= len(call.Args) {
		return nil
	}
	var changes []FixChange
	for i := startIdx; i < len(call.Args); i++ {
		if call.Ellipsis.IsValid() && i == len(call.Args)-1 {
			continue
		}
		lit, ok := call.Args[i].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		pos := fset.Position(lit.Pos())
		before := lit.Value

		var fun ast.Expr
		if hAlias != "" {
			fun = &ast.SelectorExpr{
				X:   &ast.Ident{NamePos: lit.ValuePos, Name: hAlias},
				Sel: ast.NewIdent("T"),
			}
		} else {
			fun = &ast.Ident{NamePos: lit.ValuePos, Name: "T"}
		}
		wrapped := &ast.CallExpr{
			Fun: fun,
			Args: []ast.Expr{
				&ast.BasicLit{Kind: token.STRING, Value: lit.Value},
			},
		}
		call.Args[i] = wrapped
		after := formatASTExpr(fset, wrapped)
		changes = append(changes, FixChange{
			Rule:   FixRuleBareString,
			Line:   pos.Line,
			Col:    pos.Column,
			Before: before,
			After:  after,
		})
	}
	return changes
}

func renameCallFun(call *ast.CallExpr, newName string) {
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		fn.Sel.Name = newName
	case *ast.Ident:
		fn.Name = newName
	}
}

func formatASTExpr(fset *token.FileSet, expr ast.Expr) string {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, expr); err != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}

func pruneUnusedImportAlias(f *ast.File, pkgPath string, aliases map[string]bool) {
	if len(aliases) == 0 {
		return
	}
	used := make(map[string]bool)
	ast.Inspect(f, func(n ast.Node) bool {
		if _, isImp := n.(*ast.ImportSpec); isImp {
			return false
		}
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, okID := sel.X.(*ast.Ident); okID && aliases[id.Name] {
				used[id.Name] = true
			}
		}
		return true
	})

	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		kept := gd.Specs[:0]
		for _, spec := range gd.Specs {
			imp, okImp := spec.(*ast.ImportSpec)
			if !okImp {
				kept = append(kept, spec)
				continue
			}
			p := strings.Trim(imp.Path.Value, `"`)
			if p == pkgPath {
				alias := ""
				if imp.Name != nil {
					alias = imp.Name.Name
				} else {
					parts := strings.Split(p, "/")
					alias = parts[len(parts)-1]
				}
				if aliases[alias] && !used[alias] {
					continue
				}
			}
			kept = append(kept, spec)
		}
		gd.Specs = kept
	}

	keptImps := f.Imports[:0]
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		if p == pkgPath {
			alias := ""
			if imp.Name != nil {
				alias = imp.Name.Name
			} else {
				parts := strings.Split(p, "/")
				alias = parts[len(parts)-1]
			}
			if aliases[alias] && !used[alias] {
				continue
			}
		}
		keptImps = append(keptImps, imp)
	}
	f.Imports = keptImps
}
