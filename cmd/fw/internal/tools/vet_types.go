package tools

import (
	"go/ast"
	"go/build"
	"go/token"
	"go/types"
	"path/filepath"
)

const rxPkgPath = "github.com/monstercameron/GoWebFrameWerks/rx"

// vetTypes holds the type information fw vet uses to resolve receivers. It is
// built once per run, package by package, for the host build configuration
// and, when some file is excluded from it, for js/wasm. A nil *vetTypes means
// no type information, so checks fall back to syntax.
type vetTypes struct {
	infos []*types.Info
}

// vetFile is one parsed file fw vet scans.
type vetFile struct {
	abs, rel string
	f        *ast.File
}

// hasNilTrackCandidate reports whether f calls a tracked read with a literal
// nil first argument on a receiver that is not already proven to be an rx
// type by syntax. Only such calls need type information.
func hasNilTrackCandidate(f *ast.File) bool {
	rxAlias, rxDot, rxFound := importIdent(f, rxPkgPath, false)
	rxVars, rxFields := collectRxReceiverNames(f, rxAlias, rxDot)
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 1 {
			return true
		}
		if id, ok := call.Args[0].(*ast.Ident); !ok || id.Name != "nil" {
			return true
		}
		sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
		if !ok || !takesTrackFirst(sel.Sel.Name) {
			return true
		}
		if rxFound && (isProvenRxReceiver(sel.X, rxAlias, rxDot, rxVars, rxFields) || isRxPkgRef(sel.X, rxAlias)) {
			return true
		}
		found = true
		return false
	})
	return found
}

// loadVetTypes type-checks, with the loader fw update uses, only the packages
// (directories) that contain a candidate call, and only when there is one:
// loading framework packages from source is expensive. It returns nil when
// no file has a candidate. Type errors are ignored: a project with errors
// still resolves most expressions.
func loadVetTypes(fset *token.FileSet, files []vetFile) *vetTypes {
	host := build.Default
	candDirs := make(map[string]bool)
	needWasm := false
	for _, vf := range files {
		if !hasNilTrackCandidate(vf.f) {
			continue
		}
		abs, err := filepath.Abs(vf.abs)
		if err != nil {
			abs = vf.abs
		}
		candDirs[filepath.Dir(abs)] = true
		if ok, err := host.MatchFile(filepath.Dir(abs), filepath.Base(abs)); err == nil && !ok {
			needWasm = true
		}
	}
	if len(candDirs) == 0 {
		return nil
	}
	srcs := make([]*updateSource, 0, len(files))
	for _, vf := range files {
		abs, err := filepath.Abs(vf.abs)
		if err != nil {
			abs = vf.abs
		}
		if candDirs[filepath.Dir(abs)] {
			srcs = append(srcs, &updateSource{abs: abs, rel: vf.rel, dir: filepath.Dir(abs), f: vf.f})
		}
	}
	vt := &vetTypes{}
	vt.infos = append(vt.infos, checkUpdateSources(fset, srcs, nil).info)
	if needWasm {
		// The js and wasm tags select files such as ui_wasm.go (file-name
		// suffixes included) without changing the host's export data.
		vt.infos = append(vt.infos, checkUpdateSources(fset, srcs, []string{"js", "wasm"}).info)
	}
	return vt
}

// rxCall classifies the call target sel: isRx is true when it resolves to the
// rx package (a method of an rx type or an rx function); known is false when
// no type information covers sel.
func (vt *vetTypes) rxCall(sel *ast.SelectorExpr) (isRx, known bool) {
	if vt == nil {
		return false, false
	}
	for _, info := range vt.infos {
		if s := info.Selections[sel]; s != nil && s.Obj() != nil {
			pkg := s.Obj().Pkg()
			if pkg == nil {
				continue
			}
			return pkg.Path() == rxPkgPath, true
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			if pn, ok := info.Uses[id].(*types.PkgName); ok {
				return pn.Imported().Path() == rxPkgPath, true
			}
		}
	}
	return false, false
}
