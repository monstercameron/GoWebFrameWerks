//go:build !js || !wasm

package docsnippets_test

import (
	"bufio"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// moduleEnv holds cached package metadata and source-mode importers for native
// and js/wasm targets against the current repository module.
type moduleEnv struct {
	root       string
	modulePath string
	pkgByName  map[string]string // short package name -> import path (unique names only)
	pkgDirs    map[string]string // import path -> absolute directory
	nativeImp  *moduleImporter
	wasmImp    *moduleImporter
}

func newModuleEnv(root string) (*moduleEnv, error) {
	modPath, err := readModulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}

	pkgDirs, pkgByName, err := discoverModulePackages(root, modPath)
	if err != nil {
		return nil, err
	}

	nativeFset := token.NewFileSet()
	nativeCtx := newSourceContext(build.Default, root)

	wasmFset := token.NewFileSet()
	wasmCtx := newSourceContext(build.Default, root)
	wasmCtx.GOOS = "js"
	wasmCtx.GOARCH = "wasm"
	// Clear host ToolTags (e.g. goexperiment.regabiargs from windows/arm64) so
	// js/wasm selects generic stdlib ABI files such as internal/abi/abi_generic.go.
	wasmCtx.ToolTags = nil

	env := &moduleEnv{
		root:       root,
		modulePath: modPath,
		pkgByName:  pkgByName,
		pkgDirs:    pkgDirs,
	}
	// Load both module and GOROOT/src packages (including GOROOT/src/vendor) in source mode
	// with IgnoreFuncBodies: true and a single canonical package cache per target.
	// Mixing go/importer.ForCompiler("source") with a custom loader creates duplicate
	// *types.Package instances for stdlib packages imported via GOROOT/src/vendor (e.g.
	// crypto/hpke -> golang.org/x/crypto/chacha20poly1305 -> crypto/cipher) and parses full
	// stdlib function bodies. Snippets themselves are always checked with IgnoreFuncBodies: false.
	env.nativeImp = newModuleImporter(nativeFset, nativeCtx, modPath, pkgDirs)
	env.wasmImp = newModuleImporter(wasmFset, wasmCtx, modPath, pkgDirs)
	return env, nil
}

// newSourceContext derives the build context used to type-check packages from
// source. cgo is always off: go/types cannot analyze the cgo-preprocessed files
// that GOROOT packages such as net select when CgoEnabled is true (the Linux
// default), whereas the pure-Go fallbacks type-check cleanly and expose the
// same API, matching how go vet analyzes a cgo-less build.
func newSourceContext(base build.Context, dir string) *build.Context {
	ctx := base
	ctx.Dir = dir
	ctx.UseAllFiles = false
	ctx.CgoEnabled = false
	return &ctx
}

func readModulePath(goModPath string) (string, error) {
	f, err := os.Open(goModPath)
	if err != nil {
		return "", fmt.Errorf("open go.mod: %w", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if after, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(after), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("scan go.mod: %w", err)
	}
	return "", errors.New("module directive not found in go.mod")
}

func discoverModulePackages(root, modPath string) (pkgDirs, pkgByName map[string]string, err error) {
	pkgDirs = make(map[string]string)
	nameToPaths := make(map[string][]string)

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if path != root {
			switch name {
			case ".git", ".fw", "dist", "node_modules", "site", "bench", "tests", "examples", "scale-demo", "formal", "notes", "docs", "skills", "scripts", "tools", "cmd", "internal", "editors":
				return filepath.SkipDir
			}
			// Nested modules are excluded from the root module package map.
			if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
				return filepath.SkipDir
			}
		}

		entries, readErr := os.ReadDir(path)
		if readErr != nil {
			return readErr
		}
		var pkgName string
		fset := token.NewFileSet()
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			en := e.Name()
			if !strings.HasSuffix(en, ".go") || strings.HasSuffix(en, "_test.go") {
				continue
			}
			f, parseErr := parser.ParseFile(fset, filepath.Join(path, en), nil, parser.PackageClauseOnly)
			if parseErr != nil {
				continue
			}
			if f.Name != nil && f.Name.Name != "" && f.Name.Name != "main" {
				pkgName = f.Name.Name
				break
			}
		}
		if pkgName == "" {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		importPath := modPath
		if rel != "." {
			importPath = modPath + "/" + filepath.ToSlash(rel)
		}
		pkgDirs[importPath] = path
		nameToPaths[pkgName] = append(nameToPaths[pkgName], importPath)
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("discover module packages: %w", err)
	}

	// Register internal packages in pkgDirs (so transitive imports resolve)
	// without exposing them for auto-import in doc snippets.
	internalRoot := filepath.Join(root, "internal")
	if _, statErr := os.Stat(internalRoot); statErr == nil {
		_ = filepath.WalkDir(internalRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || !d.IsDir() {
				return walkErr
			}
			entries, readErr := os.ReadDir(path)
			if readErr != nil {
				return readErr
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
					rel, relErr := filepath.Rel(root, path)
					if relErr == nil {
						pkgDirs[modPath+"/"+filepath.ToSlash(rel)] = path
					}
					break
				}
			}
			return nil
		})
	}

	// Also allow sub-packages in known dirs like web/cache, web/storage, etc.
	pkgByName = make(map[string]string, len(nameToPaths))
	for name, paths := range nameToPaths {
		if len(paths) == 1 {
			pkgByName[name] = paths[0]
		}
	}
	return pkgDirs, pkgByName, nil
}

// moduleImporter implements types.ImporterFrom using pure stdlib go/parser,
// go/types, go/build, and go/importer source mode.
type moduleImporter struct {
	fset       *token.FileSet
	ctx        *build.Context
	modPath    string
	pkgDirs    map[string]string
	gorootSrc  string
	cache      map[string]*types.Package
	errCache   map[string]error
	inProgress map[string]bool
}

func newModuleImporter(fset *token.FileSet, ctx *build.Context, modPath string, pkgDirs map[string]string) *moduleImporter {
	goroot := ctx.GOROOT
	if goroot == "" {
		goroot = runtime.GOROOT()
	}
	return &moduleImporter{
		fset:       fset,
		ctx:        ctx,
		modPath:    modPath,
		pkgDirs:    pkgDirs,
		gorootSrc:  filepath.Join(goroot, "src"),
		cache:      make(map[string]*types.Package),
		errCache:   make(map[string]error),
		inProgress: make(map[string]bool),
	}
}

func (m *moduleImporter) Import(path string) (*types.Package, error) {
	return m.ImportFrom(path, "", 0)
}

func (m *moduleImporter) ImportFrom(path, srcDir string, mode types.ImportMode) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if pkg, ok := m.cache[path]; ok {
		return pkg, nil
	}
	if err, ok := m.errCache[path]; ok {
		return nil, err
	}
	if m.inProgress[path] {
		return nil, fmt.Errorf("import cycle involving %q", path)
	}

	dir, isLocal := m.resolveDir(path)
	if !isLocal {
		stdDir := filepath.Join(m.gorootSrc, filepath.FromSlash(path))
		if info, err := os.Stat(stdDir); err == nil && info.IsDir() {
			return m.loadDir(path, stdDir)
		}
		if strings.HasPrefix(filepath.Clean(srcDir), filepath.Clean(m.gorootSrc)) {
			vendorDir := filepath.Join(m.gorootSrc, "vendor", filepath.FromSlash(path))
			if info, err := os.Stat(vendorDir); err == nil && info.IsDir() {
				return m.loadDir(path, vendorDir)
			}
		}
		err := fmt.Errorf("cannot resolve package %q in %s/%s mode", path, m.ctx.GOOS, m.ctx.GOARCH)
		m.errCache[path] = err
		return nil, err
	}

	return m.loadDir(path, dir)
}

func (m *moduleImporter) resolveDir(path string) (string, bool) {
	if dir, ok := m.pkgDirs[path]; ok {
		return dir, true
	}
	if path == m.modPath || strings.HasPrefix(path, m.modPath+"/") {
		rel := strings.TrimPrefix(path, m.modPath)
		rel = strings.TrimPrefix(rel, "/")
		dir := filepath.Join(m.ctx.Dir, filepath.FromSlash(rel))
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, true
		}
	}
	return "", false
}

func (m *moduleImporter) loadDir(importPath, dir string) (*types.Package, error) {
	m.inProgress[importPath] = true
	defer delete(m.inProgress, importPath)

	bp, err := m.ctx.ImportDir(dir, 0)
	if err != nil {
		return nil, fmt.Errorf("import dir %s: %w", importPath, err)
	}

	files := make([]*ast.File, 0, len(bp.GoFiles))
	for _, name := range bp.GoFiles {
		full := filepath.Join(dir, name)
		f, parseErr := parser.ParseFile(m.fset, full, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s: %w", full, parseErr)
		}
		files = append(files, f)
	}

	var firstErr error
	cfg := types.Config{
		Importer:         m,
		Sizes:            types.SizesFor("gc", m.ctx.GOARCH),
		IgnoreFuncBodies: true,
		FakeImportC:      true,
		Error: func(err error) {
			if firstErr == nil {
				firstErr = err
			}
		},
	}
	pkg, err := cfg.Check(importPath, m.fset, files, nil)
	if err != nil {
		var retErr error
		if firstErr != nil {
			retErr = fmt.Errorf("type-check %s: %w", importPath, firstErr)
		} else {
			retErr = fmt.Errorf("type-check %s: %w", importPath, err)
		}
		m.errCache[importPath] = retErr
		return nil, retErr
	}
	m.cache[importPath] = pkg
	return pkg, nil
}
