package tools

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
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
	TargetVersion string   `json:"targetVersion,omitempty"` // defaults to FrameworkModuleVersion
	DryRun        bool     `json:"dryRun"`
	BuildTags     []string `json:"buildTags,omitempty"` // build tags the project builds with, for example fwexp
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
	// UntypedFiles lists the files whose rules fell back to name matching
	// because the type checker could not resolve their receivers.
	UntypedFiles []string `json:"untypedFiles,omitempty"`
}

// UpdateProject upgrades the GoWebFrameWerks dependency version in go.mod and
// runs AST migration codemods and deprecation checks across project .go files.
//
// Every file is type-checked before it is rewritten, and the rewritten sources
// are type-checked again before anything is written. A rewrite that introduces
// a compile error is dropped and reported as a hint, so a bad rule cannot leave
// the project broken.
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

	// Step 1: compute the go.mod upgrade. It is written only after the sources
	// are checked, because the type checker resolves the framework through the
	// go.mod that is on disk.
	goModPath := filepath.Join(absRoot, "go.mod")
	var goModOut []byte
	goModMode := fs.FileMode(0o644)
	if rawGoMod, readErr := os.ReadFile(goModPath); readErr == nil {
		fromVer, updatedGoMod, edits, changed := upgradeGoModContent(rawGoMod, toVersion, opts.DryRun)
		res.FromVersion = fromVer
		if changed {
			res.GoModUpdated = true
			res.Edits = append(res.Edits, edits...)
			modifiedFiles["go.mod"] = true
			goModOut = updatedGoMod
			if fi, statErr := os.Stat(goModPath); statErr == nil {
				goModMode = fi.Mode().Perm()
			}
		}
	} else if !os.IsNotExist(readErr) {
		return res, fmt.Errorf("read %q: %w", goModPath, readErr)
	}

	// Step 2: type-check the project, then run the AST codemods over every
	// non-skipped file.
	srcs, err := readUpdateSources(absRoot)
	if err != nil {
		return res, err
	}
	fset := token.NewFileSet()
	for _, s := range srcs {
		if err := parseUpdateSource(fset, s, s.src); err != nil {
			return res, err
		}
	}
	before := checkUpdateSources(fset, srcs, opts.BuildTags)
	ut := &updateTypes{
		info:    before.info,
		tags:    make(map[string]bool),
		untyped: make(map[string]bool),
	}
	for _, t := range opts.BuildTags {
		ut.tags[t] = true
	}
	for _, s := range srcs {
		if s.skip || s.f == nil {
			continue
		}
		edits, hints, formatted, changed, applyErr := applyUpdateRulesToFile(fset, s.f, s.rel, opts.DryRun, ut)
		if applyErr != nil {
			return res, fmt.Errorf("format %q: %w", s.abs, applyErr)
		}
		s.edits = edits
		s.hints = hints
		if changed {
			s.changed = true
			s.out = formatted
		}
	}

	// Step 3: type-check the rewritten sources. A file whose rewrite adds a
	// compile error (one the original did not have) is reverted.
	if err := revertIntroducedErrors(srcs, before, opts.BuildTags, ut); err != nil {
		return res, err
	}

	// Step 4: write the results.
	for _, s := range srcs {
		res.Edits = append(res.Edits, s.edits...)
		res.Hints = append(res.Hints, s.hints...)
		if !s.changed || s.reverted {
			continue
		}
		modifiedFiles[s.rel] = true
		if opts.DryRun {
			continue
		}
		mode := fs.FileMode(0o644)
		if fi, statErr := os.Stat(s.abs); statErr == nil {
			mode = fi.Mode().Perm()
		}
		out := s.out
		if bytes.Contains(s.src, []byte("\r\n")) {
			out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
		}
		if writeErr := os.WriteFile(s.abs, out, mode); writeErr != nil {
			return res, fmt.Errorf("write %q: %w", s.abs, writeErr)
		}
	}
	if goModOut != nil && !opts.DryRun {
		if writeErr := os.WriteFile(goModPath, goModOut, goModMode); writeErr != nil {
			return res, fmt.Errorf("write %q: %w", goModPath, writeErr)
		}
	}

	for rel := range ut.untyped {
		res.UntypedFiles = append(res.UntypedFiles, rel)
	}
	sort.Strings(res.UntypedFiles)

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

// revertIntroducedErrors type-checks the rewritten sources and reverts every
// changed file whose rewrite added a compile error that was not in before.
// Errors that were already present, and errors in files nobody rewrote, are
// reported as hints only. A file whose imports did not load cannot be checked
// reliably, so it is kept and recorded as untyped.
func revertIntroducedErrors(srcs []*updateSource, before updateCheck, tags []string, ut *updateTypes) error {
	anyChanged := false
	for _, s := range srcs {
		if s.changed {
			anyChanged = true
			break
		}
	}
	if !anyChanged {
		return nil
	}
	candidates := make([]*updateSource, 0, len(srcs))
	fset := token.NewFileSet()
	for _, s := range srcs {
		c := &updateSource{abs: s.abs, rel: s.rel, dir: s.dir, skip: s.skip, src: s.src}
		if s.changed {
			c.src = s.out
			if err := parseUpdateSource(fset, c, c.src); err != nil {
				// The rewrite produced Go that does not parse: revert it.
				s.hints = append(s.hints, revertHints(s.rel, s.edits, []string{fmt.Sprintf("the result does not parse: %v", err)})...)
				s.reverted = true
				s.changed = false
				s.edits = nil
				c.src = s.src
				c.changed = false
			}
		}
		if c.f == nil {
			if err := parseUpdateSource(fset, c, c.src); err != nil {
				return err
			}
		}
		candidates = append(candidates, c)
	}
	after := checkUpdateSources(fset, candidates, tags)

	for i, s := range srcs {
		if !s.changed {
			continue
		}
		if hasImportFailure(before.errors[s.rel]) || hasImportFailure(after.errors[s.rel]) {
			ut.markUntyped(s.rel)
			continue
		}
		beforeCount := updateErrorCount(before.errors[s.rel])
		afterCount := updateErrorCount(after.errors[s.rel])
		if afterCount <= beforeCount && len(newErrorMessages(before.errors[s.rel], after.errors[s.rel])) == 0 {
			continue
		}
		// The file has an error it did not have before, or its total rose. Keep
		// the part of the rewrite that does not add errors, and drop only the
		// hunks that do.
		if keepSafeHunks(srcs, candidates, i, after, beforeCount, tags) {
			continue
		}
		msgs := introducedMessages(before.errors[s.rel], after.errors[s.rel])
		s.hints = append(s.hints, revertHints(s.rel, s.edits, msgs)...)
		s.reverted = true
		s.changed = false
		s.edits = nil
	}
	return nil
}

// newErrorMessages lists the messages that are more frequent in after than in
// before, without the missing-framework-import errors the codemods cause.
func newErrorMessages(before, after map[string]int) []string {
	var out []string
	for msg, n := range after {
		if n > before[msg] && !isMissingFrameworkImport(msg) {
			out = append(out, msg)
		}
	}
	return out
}

// introducedMessages lists the error messages of after that are more frequent
// than in before, without the missing-framework-import errors the codemods
// are expected to cause. When every message already existed (the total rose
// through a different wording), all messages of after are listed.
func introducedMessages(before, after map[string]int) []string {
	var out, all []string
	for msg, n := range after {
		if n <= 0 || isMissingFrameworkImport(msg) {
			continue
		}
		all = append(all, msg)
		if n > before[msg] {
			out = append(out, msg)
		}
	}
	if len(out) == 0 {
		out = all
	}
	sort.Strings(out)
	return out
}

// revertHints builds one FW-UPDATE-TYPECHECK hint per reverted edit, each
// carrying the edit's line and the errors the rewrite would have added.
func revertHints(rel string, edits []UpdateEdit, msgs []string) []UpdateHint {
	lines := make([]int, 0, len(edits))
	seen := make(map[int]bool, len(edits))
	for _, e := range edits {
		if e.Line > 0 && !seen[e.Line] {
			seen[e.Line] = true
			lines = append(lines, e.Line)
		}
	}
	if len(lines) == 0 {
		lines = append(lines, 1)
	}
	sort.Ints(lines)
	detail := strings.Join(msgs, "; ")
	if detail == "" {
		detail = "the total error count of the file rose"
	}
	out := make([]UpdateHint, 0, len(lines))
	for _, line := range lines {
		out = append(out, UpdateHint{
			File:    rel,
			Line:    line,
			Rule:    updateTypeCheckRule,
			Symbol:  "rewrite",
			Message: fmt.Sprintf("fw update reverted its rewrite at line %d of this file because it introduced a compile error: %s", line, detail),
		})
	}
	return out
}

func updateErrorCount(errors map[string]int) int {
	total := 0
	for _, count := range errors {
		total += count
	}
	return total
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

func applyUpdateRulesToFile(fset *token.FileSet, f *ast.File, relFile string, dryRun bool, ut *updateTypes) ([]UpdateEdit, []UpdateHint, []byte, bool, error) {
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
	resolve := newReceiverResolver(f, relFile, ut)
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
	edits, hints := applyUpdateV16Names(fset, f, relFile, dryRun, ut)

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
					if len(call.Args) == spec.argCount && !call.Ellipsis.IsValid() && !isImportedPkgSelector(sel.X, pkgAliases) && resolve.frameworkCall(sel, []string{fwRxPkgPath}) {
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
		if (len(appAliases) > 0 || appDot) && matchPkgCall(call, appAliases, appDot, "OnBeforeUnload") && ut.pkgFuncOK(call.Fun, fwAppPkgPath) {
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
				if repl, match := deprecatedA11yAttrsReplacements[sel.Sel.Name]; match && !isImportedPkgSelector(sel.X, pkgAliases) && resolve.frameworkCall(sel, []string{fwA11yPkgPath}) {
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
			if matchPkgCall(call, rxAliases, rxDot, "NewRuntime") && ut.pkgFuncOK(call.Fun, fwRxPkgPath) {
				hints = append(hints, UpdateHint{
					File:        relFile,
					Line:        pos.Line,
					Rule:        "FW-UPDATE-RX-DEPRECATED",
					Symbol:      "rx.NewRuntime",
					Replacement: "rx.NewRootContext",
					Message:     "rx.NewRuntime is deprecated internal scheduler constructor; use rx.NewRootContext for isolated reactive roots.",
				})
			} else if matchPkgCall(call, rxAliases, rxDot, "Flush") && ut.pkgFuncOK(call.Fun, fwRxPkgPath) {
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

// hasImportFailure reports whether a file's type errors include an import that
// could not be loaded, which leaves its types unreliable.
func hasImportFailure(errs map[string]int) bool {
	for msg := range errs {
		if strings.HasPrefix(msg, "could not import ") {
			return true
		}
	}
	return false
}

// isMissingFrameworkImport reports whether msg is an undefined framework
// package name. The codemod reports such a rewrite with an "Add import" hint,
// so the missing import is the author's step, not a broken rewrite.
func isMissingFrameworkImport(msg string) bool {
	name, ok := strings.CutPrefix(msg, "undefined: ")
	if !ok {
		return false
	}
	switch name {
	case "a11y", "anim", "app", "h", "head", "i18n", "observers", "parallel", "router", "rpc", "rx", "sanitize", "validate", "virtual", "css", "testkit", "flags", "idb", "pwa", "device":
		return true
	}
	return false
}
