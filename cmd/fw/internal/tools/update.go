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
	"regexp"
	"sort"
	"strings"
)

const (
	fwModulePath       = "github.com/monstercameron/GoWebFrameWerks"
	fwAppPkgPath       = "github.com/monstercameron/GoWebFrameWerks/app"
	fwObserversPkgPath = "github.com/monstercameron/GoWebFrameWerks/web/observers"
)

var (
	reGoModRequireBlockStart = regexp.MustCompile(`^\s*require\s*\(\s*(//.*)?$`)
	reGoModSingleRequire     = regexp.MustCompile(`^(\s*require\s+` + regexp.QuoteMeta(fwModulePath) + `\s+)(v[^\s/]+)(.*)$`)
	reGoModBlockRequire      = regexp.MustCompile(`^(\s*` + regexp.QuoteMeta(fwModulePath) + `\s+)(v[^\s/]+)(.*)$`)
)

var updateKeyedListAliases = map[string]struct {
	replacement string
	argCount    int
}{
	"Insert":      {replacement: "InsertAt", argCount: 2},
	"UpdateByKey": {replacement: "UpdateKey", argCount: 2},
}

var deprecatedA11yAttrsReplacements = map[string]string{
	"InputAttrs":    "Input",
	"ListboxAttrs":  "Listbox",
	"OptionAttrs":   "Option",
	"TriggerAttrs":  "Trigger",
	"DialogAttrs":   "Dialog",
	"TitleAttrs":    "Title",
	"DescAttrs":     "Desc",
	"BackdropAttrs": "Backdrop",
	"MenuAttrs":     "Menu",
	"ItemAttrs":     "Item",
	"BarAttrs":      "Bar",
	"ListAttrs":     "List",
	"TabAttrs":      "Tab",
	"PanelAttrs":    "Panel",
	"ToolbarAttrs":  "Toolbar",
	"TooltipAttrs":  "Tooltip",
}

// UpdateOptions configures `fw update`.
type UpdateOptions struct {
	TargetVersion string `json:"targetVersion,omitempty"` // defaults to FrameworkModuleVersion
	DryRun        bool   `json:"dryRun"`
}

// UpdateEdit describes a single automated modification performed (or previewed) by `fw update`.
type UpdateEdit struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Rule    string `json:"rule"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Applied bool   `json:"applied"`
}

// UpdateHint describes a non-mutating deprecation or manual migration note emitted by `fw update`.
type UpdateHint struct {
	File        string `json:"file"`
	Line        int    `json:"line"`
	Rule        string `json:"rule"`
	Symbol      string `json:"symbol"`
	Replacement string `json:"replacement,omitempty"`
	Message     string `json:"message"`
}

// UpdateResult summarizes an `fw update` version migration run.
type UpdateResult struct {
	FromVersion   string       `json:"fromVersion"`
	ToVersion     string       `json:"toVersion"`
	DryRun        bool         `json:"dryRun"`
	GoModUpdated  bool         `json:"goModUpdated"`
	FilesModified int          `json:"filesModified"`
	Edits         []UpdateEdit `json:"edits"`
	Hints         []UpdateHint `json:"hints"`
}

// UpdateProject upgrades the GoWebFrameWerks dependency version in go.mod and
// runs AST migration codemods and deprecation checks across project .go files.
func UpdateProject(projectDir string, opts UpdateOptions) (UpdateResult, error) {
	res := UpdateResult{
		DryRun: opts.DryRun,
		Edits:  []UpdateEdit{},
		Hints:  []UpdateHint{},
	}

	if strings.TrimSpace(projectDir) == "" {
		projectDir = "."
	}
	absRoot, err := filepath.Abs(projectDir)
	if err != nil {
		return res, fmt.Errorf("resolve project dir %q: %w", projectDir, err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return res, fmt.Errorf("stat project dir %q: %w", projectDir, err)
	}
	if !info.IsDir() {
		return res, fmt.Errorf("update target %q is not a directory", projectDir)
	}

	toVersion := strings.TrimSpace(opts.TargetVersion)
	if toVersion == "" {
		toVersion = FrameworkModuleVersion
	} else if !strings.HasPrefix(toVersion, "v") {
		toVersion = "v" + toVersion
	}
	res.ToVersion = toVersion

	modifiedFiles := make(map[string]bool)

	// Step 1: upgrade github.com/monstercameron/GoWebFrameWerks in go.mod.
	goModPath := filepath.Join(absRoot, "go.mod")
	if rawGoMod, readErr := os.ReadFile(goModPath); readErr == nil {
		fromVer, updatedGoMod, edits, changed := upgradeGoModContent(rawGoMod, toVersion, opts.DryRun)
		res.FromVersion = fromVer
		if changed {
			res.GoModUpdated = true
			res.Edits = append(res.Edits, edits...)
			modifiedFiles["go.mod"] = true
			if !opts.DryRun {
				mode := fs.FileMode(0o644)
				if fi, statErr := os.Stat(goModPath); statErr == nil {
					mode = fi.Mode().Perm()
				}
				if writeErr := os.WriteFile(goModPath, updatedGoMod, mode); writeErr != nil {
					return res, fmt.Errorf("write %q: %w", goModPath, writeErr)
				}
			}
		}
	} else if !os.IsNotExist(readErr) {
		return res, fmt.Errorf("read %q: %w", goModPath, readErr)
	}

	// Step 2: run AST codemods and deprecation hints across .go files.
	fset := token.NewFileSet()
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" || name == "dist" || name == "site-dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}

		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read %q: %w", path, readErr)
		}
		if shouldSkipBuildTagSource(src) {
			return nil
		}

		f, parseErr := parser.ParseFile(fset, path, src, parser.ParseComments)
		if parseErr != nil {
			return fmt.Errorf("parse %q: %w", path, parseErr)
		}

		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		edits, hints, formatted, changed, applyErr := applyUpdateRulesToFile(fset, f, relSlash, opts.DryRun)
		if applyErr != nil {
			return fmt.Errorf("format %q: %w", path, applyErr)
		}
		res.Edits = append(res.Edits, edits...)
		res.Hints = append(res.Hints, hints...)
		if changed {
			modifiedFiles[relSlash] = true
			if !opts.DryRun {
				mode := fs.FileMode(0o644)
				if fi, statErr := d.Info(); statErr == nil {
					mode = fi.Mode().Perm()
				}
				if bytes.Contains(src, []byte("\r\n")) {
					formatted = bytes.ReplaceAll(formatted, []byte("\n"), []byte("\r\n"))
				}
				if writeErr := os.WriteFile(path, formatted, mode); writeErr != nil {
					return fmt.Errorf("write %q: %w", path, writeErr)
				}
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	sort.Slice(res.Edits, func(i, j int) bool {
		if res.Edits[i].File != res.Edits[j].File {
			return res.Edits[i].File < res.Edits[j].File
		}
		if res.Edits[i].Line != res.Edits[j].Line {
			return res.Edits[i].Line < res.Edits[j].Line
		}
		return res.Edits[i].Rule < res.Edits[j].Rule
	})
	sort.Slice(res.Hints, func(i, j int) bool {
		if res.Hints[i].File != res.Hints[j].File {
			return res.Hints[i].File < res.Hints[j].File
		}
		if res.Hints[i].Line != res.Hints[j].Line {
			return res.Hints[i].Line < res.Hints[j].Line
		}
		return res.Hints[i].Rule < res.Hints[j].Rule
	})

	res.FilesModified = len(modifiedFiles)
	return res, nil
}

func upgradeGoModContent(raw []byte, toVersion string, dryRun bool) (fromVersion string, updated []byte, edits []UpdateEdit, changed bool) {
	newline := "\n"
	text := string(raw)
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}

	lines := strings.Split(text, "\n")
	inRequireBlock := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inRequireBlock {
			if trimmed == ")" {
				inRequireBlock = false
				continue
			}
			if m := reGoModBlockRequire.FindStringSubmatch(line); m != nil {
				oldVer := m[2]
				if fromVersion == "" {
					fromVersion = oldVer
				}
				if oldVer != toVersion {
					newLine := m[1] + toVersion + m[3]
					lines[i] = newLine
					changed = true
					edits = append(edits, UpdateEdit{
						File:    "go.mod",
						Line:    i + 1,
						Rule:    "FW-UPDATE-GOMOD",
						Before:  strings.TrimSpace(line),
						After:   strings.TrimSpace(newLine),
						Applied: !dryRun,
					})
				}
			}
			continue
		}
		if reGoModRequireBlockStart.MatchString(line) {
			inRequireBlock = true
			continue
		}
		if m := reGoModSingleRequire.FindStringSubmatch(line); m != nil {
			oldVer := m[2]
			if fromVersion == "" {
				fromVersion = oldVer
			}
			if oldVer != toVersion {
				newLine := m[1] + toVersion + m[3]
				lines[i] = newLine
				changed = true
				edits = append(edits, UpdateEdit{
					File:    "go.mod",
					Line:    i + 1,
					Rule:    "FW-UPDATE-GOMOD",
					Before:  strings.TrimSpace(line),
					After:   strings.TrimSpace(newLine),
					Applied: !dryRun,
				})
			}
		}
	}

	if !changed {
		return fromVersion, raw, nil, false
	}
	out := strings.Join(lines, newline)
	return fromVersion, []byte(out), edits, true
}

func applyUpdateRulesToFile(fset *token.FileSet, f *ast.File, relFile string, dryRun bool) ([]UpdateEdit, []UpdateHint, []byte, bool, error) {
	if f == nil {
		return nil, nil, nil, false, nil
	}

	hasRx := hasExactImport(f, fwRxPkgPath)
	rxAliases, rxDot := importIdents(f, fwRxPkgPath, false)
	appAliases, appDot := importIdents(f, fwAppPkgPath, false)
	obsAliases, _ := importIdents(f, fwObserversPkgPath, false)
	hasA11y := hasExactImport(f, fwA11yPkgPath)

	if !hasRx && len(appAliases) == 0 && !appDot && !hasA11y && !importsFrameworkPackage(f) {
		return nil, nil, nil, false, nil
	}

	pkgAliases := collectNonDotImportAliases(f)
	obsTargetAlias := "observers"
	hasObsImport := len(obsAliases) > 0
	if hasObsImport {
		aliasesSorted := make([]string, 0, len(obsAliases))
		for a := range obsAliases {
			aliasesSorted = append(aliasesSorted, a)
		}
		sort.Strings(aliasesSorted)
		obsTargetAlias = aliasesSorted[0]
	}

	// The v1.6.0 rules run first so that the older a11y *Attrs advice below
	// does not fire for calls they already rewrote.
	edits, hints := applyUpdateV16Names(fset, f, relFile, dryRun)

	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		pos := fset.Position(call.Pos())

		// 1. rx.KeyedList deprecated aliases: .Insert( -> .InsertAt(, .UpdateByKey( -> .UpdateKey(
		if hasRx {
			if sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr); ok {
				if spec, match := updateKeyedListAliases[sel.Sel.Name]; match {
					if len(call.Args) == spec.argCount && !call.Ellipsis.IsValid() && !isImportedPkgSelector(sel.X, pkgAliases) {
						before := formatASTExpr(fset, call)
						sel.Sel.Name = spec.replacement
						after := formatASTExpr(fset, call)
						edits = append(edits, UpdateEdit{
							File:    relFile,
							Line:    pos.Line,
							Rule:    "FW-UPDATE-KEYEDLIST",
							Before:  before,
							After:   after,
							Applied: !dryRun,
						})
					}
				}
			}
		}

		// 2. app.OnBeforeUnload( -> observers.OnBeforeUnload(
		if (len(appAliases) > 0 || appDot) && matchPkgCall(call, appAliases, appDot, "OnBeforeUnload") {
			before := formatASTExpr(fset, call)
			switch fn := unwrapGenericFun(call.Fun).(type) {
			case *ast.SelectorExpr:
				if id, ok := fn.X.(*ast.Ident); ok {
					id.Name = obsTargetAlias
				} else {
					call.Fun = &ast.SelectorExpr{
						X:   ast.NewIdent(obsTargetAlias),
						Sel: ast.NewIdent("OnBeforeUnload"),
					}
				}
			case *ast.Ident:
				call.Fun = &ast.SelectorExpr{
					X:   ast.NewIdent(obsTargetAlias),
					Sel: ast.NewIdent("OnBeforeUnload"),
				}
			}
			after := formatASTExpr(fset, call)
			edits = append(edits, UpdateEdit{
				File:    relFile,
				Line:    pos.Line,
				Rule:    "FW-UPDATE-ONBEFOREUNLOAD",
				Before:  before,
				After:   after,
				Applied: !dryRun,
			})
			msg := fmt.Sprintf("Verify callback signature: %s.OnBeforeUnload expects func() bool (or use %s.OnPageHide for synchronous teardown).", obsTargetAlias, obsTargetAlias)
			if !hasObsImport {
				msg = fmt.Sprintf("Add import %q and verify callback signature (expects func() bool; or use %s.OnPageHide for synchronous teardown).", fwObserversPkgPath, obsTargetAlias)
			}
			hints = append(hints, UpdateHint{
				File:        relFile,
				Line:        pos.Line,
				Rule:        "FW-UPDATE-ONBEFOREUNLOAD",
				Symbol:      "app.OnBeforeUnload",
				Replacement: obsTargetAlias + ".OnBeforeUnload",
				Message:     msg,
			})
		}

		// 3. a11y.*Attrs( slice-returning methods -> single-item h.Item helpers
		if hasA11y {
			if sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr); ok {
				if repl, match := deprecatedA11yAttrsReplacements[sel.Sel.Name]; match && !isImportedPkgSelector(sel.X, pkgAliases) {
					hints = append(hints, UpdateHint{
						File:        relFile,
						Line:        pos.Line,
						Rule:        "FW-UPDATE-A11Y-ATTRS",
						Symbol:      "a11y." + sel.Sel.Name,
						Replacement: repl,
						Message:     fmt.Sprintf("Deprecated slice-returning method %s() returns []h.Item; migrate to single-item %s() returning h.Item.", sel.Sel.Name, repl),
					})
				}
			}
		}

		// 4. rx.NewRuntime( / rx.Flush( deprecated scheduler hooks
		if len(rxAliases) > 0 || rxDot {
			if matchPkgCall(call, rxAliases, rxDot, "NewRuntime") {
				hints = append(hints, UpdateHint{
					File:        relFile,
					Line:        pos.Line,
					Rule:        "FW-UPDATE-RX-DEPRECATED",
					Symbol:      "rx.NewRuntime",
					Replacement: "rx.NewRootContext",
					Message:     "rx.NewRuntime is deprecated internal scheduler constructor; use rx.NewRootContext for isolated reactive roots.",
				})
			} else if matchPkgCall(call, rxAliases, rxDot, "Flush") {
				hints = append(hints, UpdateHint{
					File:        relFile,
					Line:        pos.Line,
					Rule:        "FW-UPDATE-RX-DEPRECATED",
					Symbol:      "rx.Flush",
					Replacement: "rx.Batch / rx.AfterCommit",
					Message:     "rx.Flush is a deprecated internal scheduler flush hook; use rx.Batch and rx.AfterCommit instead.",
				})
			}
		}

		return true
	})

	if len(edits) == 0 {
		return nil, hints, nil, false, nil
	}

	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return nil, hints, nil, false, err
	}
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, hints, nil, false, err
	}
	return edits, hints, formatted, true, nil
}

// importsFrameworkPackage reports whether f imports the framework module or any of its packages.
func importsFrameworkPackage(f *ast.File) bool {
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		if p == fwModulePath || strings.HasPrefix(p, fwModulePath+"/") {
			return true
		}
	}
	return false
}
