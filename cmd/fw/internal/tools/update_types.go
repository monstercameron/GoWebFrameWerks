package tools

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// updateTypeCheckRule is the rule code for diagnostics about the type checking
// that fw update runs around its rewrites.
const updateTypeCheckRule = "FW-UPDATE-TYPECHECK"

// updateSource is one .go file of a project as fw update reads it.
type updateSource struct {
	abs, rel string
	dir      string
	src      []byte
	skip     bool      // gated by a build tag that fw update never rewrites; still type-checked
	f        *ast.File // parsed from src; nil when parsing failed for a skipped file

	edits    []UpdateEdit
	hints    []UpdateHint
	out      []byte // rewritten source, when changed
	changed  bool
	reverted bool // the rewrite introduced a compile error and was dropped
}

// updateTypes is the type information for one fw update run. Expressions the
// type checker could not resolve have no entry in info; the codemods then fall
// back to name matching and record the file in untyped.
type updateTypes struct {
	info    *types.Info
	tags    map[string]bool
	untyped map[string]bool
}

// hasTag reports whether the project builds with the build tag t.
func (ut *updateTypes) hasTag(t string) bool {
	return ut != nil && ut.tags[t]
}

func (ut *updateTypes) markUntyped(rel string) {
	if ut != nil && ut.untyped != nil {
		ut.untyped[rel] = true
	}
}

// updateCheck is the outcome of type-checking a set of sources.
type updateCheck struct {
	info   *types.Info
	errors map[string]map[string]int // rel file -> error message -> count
}

// readUpdateSources reads every .go file under root that fw update considers.
func readUpdateSources(root string) ([]*updateSource, error) {
	var out []*updateSource
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", "dist", "site-dist":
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
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		out = append(out, &updateSource{
			abs:  path,
			rel:  filepath.ToSlash(rel),
			dir:  filepath.Dir(path),
			src:  src,
			skip: shouldSkipBuildTagSource(src),
		})
		return nil
	})
	return out, err
}

// parseUpdateSource parses s.src into s.f. Skipped files are parsed on a
// best-effort basis because they may still declare symbols other files use.
func parseUpdateSource(fset *token.FileSet, s *updateSource, src []byte) error {
	f, err := parser.ParseFile(fset, s.abs, src, parser.ParseComments)
	if err != nil {
		if s.skip {
			s.f = nil
			return nil
		}
		return fmt.Errorf("parse %q: %w", s.abs, err)
	}
	s.f = f
	return nil
}

// checkUpdateSources type-checks the parsed sources package by package, using
// the build tags of the project. Type errors are collected, not returned: a
// project being migrated usually does not compile yet.
//
// Files that only build for GOOS=js GOARCH=wasm (*_wasm.go and
// //go:build js && wasm) are invisible to the host configuration, so a second
// pass type-checks them together with their portable siblings. It shares one
// types.Info, and counts errors only for the files the host pass skipped, so
// a portable file is never counted twice.
func checkUpdateSources(fset *token.FileSet, srcs []*updateSource, tags []string) updateCheck {
	out := updateCheck{
		info: &types.Info{
			Types:      make(map[ast.Expr]types.TypeAndValue),
			Uses:       make(map[*ast.Ident]types.Object),
			Selections: make(map[*ast.SelectorExpr]*types.Selection),
		},
		errors: make(map[string]map[string]int),
	}
	host := build.Default
	host.BuildTags = tags
	hostImp := &updateImporter{
		ctx:  host,
		fset: fset,
		std:  importer.ForCompiler(fset, "gc", nil),
		pkgs: make(map[string]*types.Package),
		busy: make(map[string]bool),
	}
	checkUpdateConfig(fset, srcs, host, hostImp, nil, &out)

	wasm := host
	wasm.GOOS, wasm.GOARCH, wasm.CgoEnabled = "js", "wasm", false
	hostOnly := make(map[string]bool)
	for _, s := range srcs {
		if s.f == nil {
			continue
		}
		name := filepath.Base(s.abs)
		hostOK, _ := host.MatchFile(s.dir, name)
		wasmOK, _ := wasm.MatchFile(s.dir, name)
		if wasmOK && !hostOK {
			hostOnly[s.abs] = true
		}
	}
	if len(hostOnly) == 0 {
		return out
	}
	wasmImp := &updateImporter{
		ctx:  wasm,
		fset: fset,
		std:  importer.ForCompiler(fset, "gc", exportLookup("js", "wasm")),
		pkgs: make(map[string]*types.Package),
		busy: make(map[string]bool),
	}
	checkUpdateConfig(fset, srcs, wasm, wasmImp, hostOnly, &out)
	return out
}

// checkUpdateConfig type-checks the packages of srcs that build under ctx and
// merges the result into out. When countOnly is not nil, errors are recorded
// only for the files it names.
func checkUpdateConfig(fset *token.FileSet, srcs []*updateSource, ctx build.Context, imp *updateImporter, countOnly map[string]bool, out *updateCheck) {
	rels := make(map[string]string, len(srcs))
	byDir := make(map[string][]*updateSource)
	for _, s := range srcs {
		rels[s.abs] = s.rel
		if s.f != nil {
			byDir[s.dir] = append(byDir[s.dir], s)
		}
	}
	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		groups := make(map[string][]*updateSource)
		wanted := countOnly == nil
		for _, s := range byDir[dir] {
			ok, err := ctx.MatchFile(dir, filepath.Base(s.abs))
			if err != nil || !ok {
				continue
			}
			if countOnly[s.abs] {
				wanted = true
			}
			groups[s.f.Name.Name] = append(groups[s.f.Name.Name], s)
		}
		if !wanted {
			continue
		}
		names := make([]string, 0, len(groups))
		for name := range groups {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			files := make([]*ast.File, 0, len(groups[name]))
			for _, s := range groups[name] {
				files = append(files, s.f)
			}
			conf := types.Config{
				Importer:    imp,
				FakeImportC: true,
				Error: func(err error) {
					te, ok := err.(types.Error)
					if !ok {
						return
					}
					abs := fset.Position(te.Pos).Filename
					if countOnly != nil && !countOnly[abs] {
						return
					}
					file := rels[abs]
					if file == "" {
						return
					}
					if out.errors[file] == nil {
						out.errors[file] = make(map[string]int)
					}
					out.errors[file][te.Msg]++
				},
			}
			path := "fwupdate/" + ctx.GOOS + "/" + filepath.ToSlash(dir) + "#" + name
			_, _ = conf.Check(path, fset, files, out.info)
		}
	}
}

// exportLookup finds compiler export data for standard library packages of a
// target other than the host, such as syscall/js, which has no host export data.
func exportLookup(goos, goarch string) importer.Lookup {
	return func(path string) (io.ReadCloser, error) {
		cmd := exec.Command("go", "list", "-export", "-f", "{{.Export}}", "--", path)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list -export %s (GOOS=%s GOARCH=%s): %w", path, goos, goarch, err)
		}
		file := strings.TrimSpace(string(raw))
		if file == "" {
			return nil, fmt.Errorf("no export data for %q (GOOS=%s GOARCH=%s)", path, goos, goarch)
		}
		return os.Open(file)
	}
}

// updateImporter resolves imports for fw update. The standard library comes
// from compiler export data; every other package is type-checked from source
// with the project's build tags, so framework packages match the project's
// build (for example -tags fwexp).
type updateImporter struct {
	ctx  build.Context
	fset *token.FileSet
	std  types.Importer
	pkgs map[string]*types.Package
	busy map[string]bool
}

// Import implements types.Importer.
func (im *updateImporter) Import(path string) (*types.Package, error) {
	return im.ImportFrom(path, "", 0)
}

// ImportFrom implements types.ImporterFrom.
func (im *updateImporter) ImportFrom(path, srcDir string, _ types.ImportMode) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if p := im.pkgs[path]; p != nil {
		return p, nil
	}
	if im.busy[path] {
		return nil, fmt.Errorf("import cycle through %q", path)
	}
	// go/build runs `go list` in ctx.Dir, not in srcDir, so the importing
	// package's directory must be set on the context for module lookups.
	ctx := im.ctx
	if srcDir != "" {
		ctx.Dir = srcDir
	}
	bp, err := ctx.Import(path, srcDir, 0)
	if err != nil {
		return nil, err
	}
	if bp.Goroot {
		p, err := im.std.Import(path)
		if err != nil {
			return nil, err
		}
		im.pkgs[path] = p
		return p, nil
	}
	im.busy[path] = true
	defer delete(im.busy, path)
	files := make([]*ast.File, 0, len(bp.GoFiles))
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(im.fset, filepath.Join(bp.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		files = append(files, f)
	}
	conf := types.Config{Importer: im, FakeImportC: true, Error: func(error) {}}
	p, _ := conf.Check(path, im.fset, files, nil)
	im.pkgs[path] = p
	return p, nil
}

// selectorRecv reports the declaring package and the type name of what sel
// selects from, as the type checker resolved them. known is false when the
// receiver has no usable type; the caller then matches by name instead.
func (w *v16Walker) selectorRecv(sel *ast.SelectorExpr) (pkgPath, typeName string, known bool) {
	if w.ut == nil || w.ut.info == nil {
		return "", "", false
	}
	info := w.ut.info
	if s := info.Selections[sel]; s != nil && s.Obj() != nil {
		if pkg := s.Obj().Pkg(); pkg != nil {
			pkgPath = pkg.Path()
		}
		if n := namedType(s.Recv()); n != nil {
			typeName = n.Obj().Name()
		}
		return pkgPath, typeName, true
	}
	t := info.TypeOf(sel.X)
	if t == nil || t == types.Typ[types.Invalid] {
		return "", "", false
	}
	n := namedType(t)
	if n == nil {
		return "", "", true
	}
	if pkg := n.Obj().Pkg(); pkg != nil {
		pkgPath = pkg.Path()
	}
	return pkgPath, n.Obj().Name(), true
}

// newReceiverResolver returns a walker that only resolves receivers for f, for
// the rules outside the v1.6.0 walk. It shares frameworkCall, receiverIn and the
// untyped fallback with the v1.6.0 rules, so there is one resolution path.
func newReceiverResolver(f *ast.File, relFile string, ut *updateTypes) *v16Walker {
	w := &v16Walker{ut: ut, relFile: relFile, imports: make(map[string]bool, len(f.Imports))}
	for _, imp := range f.Imports {
		w.imports[strings.Trim(imp.Path.Value, `"`)] = true
	}
	return w
}

// namedType returns the named type of t, looking through one pointer.
func namedType(t types.Type) *types.Named {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, _ := t.(*types.Named)
	return n
}

// frameworkCall reports whether the method selected by sel is declared by one
// of pkgs. Without type information it matches the file's imports instead and
// marks the file as untyped.
func (w *v16Walker) frameworkCall(sel *ast.SelectorExpr, pkgs []string) bool {
	in, known := w.receiverIn(sel, pkgs)
	if known {
		return in
	}
	return w.importsAny(pkgs)
}

// receiverIn reports whether the method selected by sel is declared by one of
// pkgs. known is false when the receiver has no usable type; the file is then
// recorded as untyped and the caller keeps its name-based behavior.
func (w *v16Walker) receiverIn(sel *ast.SelectorExpr, pkgs []string) (in, known bool) {
	pkg, _, known := w.selectorRecv(sel)
	if !known {
		w.ut.markUntyped(w.relFile)
		return false, false
	}
	return slices.Contains(pkgs, pkg), true
}

// untypedOrIn is receiverIn for rules that always matched by name: a receiver
// without type information is accepted, a typed one must be declared by pkg.
func (w *v16Walker) untypedOrIn(sel *ast.SelectorExpr, pkg string) bool {
	in, known := w.receiverIn(sel, []string{pkg})
	return in || !known
}

// qualifierPkg reports the import path of the package that the identifier id
// names, as the type checker resolved it. known is false when id was not
// resolved; path is empty when id resolved to something that is not a package.
func (ut *updateTypes) qualifierPkg(id *ast.Ident) (path string, known bool) {
	if ut == nil || ut.info == nil {
		return "", false
	}
	obj := ut.info.Uses[id]
	if obj == nil {
		return "", false
	}
	if pn, ok := obj.(*types.PkgName); ok {
		return pn.Imported().Path(), true
	}
	return "", true
}

// pkgFuncOK reports whether fun, a package-qualified (or dot-imported) function
// reference, resolves to a function of the package at path. Without type
// information for fun it returns true, so the import-alias match decides.
func (ut *updateTypes) pkgFuncOK(fun ast.Expr, path string) bool {
	if ut == nil || ut.info == nil {
		return true
	}
	switch f := unwrapGenericFun(fun).(type) {
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok {
			if got, known := ut.qualifierPkg(id); known {
				return got == path
			}
		}
	case *ast.Ident:
		if obj := ut.info.Uses[f]; obj != nil {
			return obj.Pkg() != nil && obj.Pkg().Path() == path
		}
	}
	return true
}

// hasGetter reports whether the type of e has a Get method. known is false
// when e has no usable type; callers keep the name-based rewrite then.
func (w *v16Walker) hasGetter(e ast.Expr) (has, known bool) {
	if w.ut == nil || w.ut.info == nil {
		w.ut.markUntyped(w.relFile)
		return false, false
	}
	t := w.ut.info.TypeOf(e)
	if t == nil || t == types.Typ[types.Invalid] {
		w.ut.markUntyped(w.relFile)
		return false, false
	}
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, "Get")
	_, isFunc := obj.(*types.Func)
	return isFunc, true
}

// fwexpMap renames Signal.Map and Memo.Map to View when the project builds with
// the fwexp tag: rx/exp_go127_fwexp.go provides the generic View methods in
// their place. Only receivers whose type is rx.Signal or rx.Memo match.
func (w *v16Walker) fwexpMap(x *ast.CallExpr, fun ast.Expr) bool {
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Map" || len(x.Args) != 1 || x.Ellipsis.IsValid() || !w.ut.hasTag("fwexp") {
		return false
	}
	pkg, typeName, known := w.selectorRecv(sel)
	if !known || pkg != fwRxPkgPath || (typeName != "Signal" && typeName != "Memo") {
		return false
	}
	before := formatASTExpr(w.fset, x)
	sel.Sel.Name = "View"
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
	return true
}
