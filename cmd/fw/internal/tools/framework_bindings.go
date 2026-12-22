package tools

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

const (
	rpcPackage     = frameworkModule + "/rpc"
	devMCPEndpoint = "/_fw/mcp"
)

// bindingSource is one production Go file of the checked project.
type bindingSource struct {
	rel     string
	dir     string
	file    *ast.File
	imports map[string]string // local name to import path
	devOnly bool
}

// procedureKey names a declared procedure by package directory and identifier.
type procedureKey struct{ dir, ident string }

type procedureUse struct {
	name           string
	file           string
	line           int
	handled, bound bool
	// escaped reports that the procedure was passed somewhere this source scan
	// cannot follow, so nothing is claimed about it.
	escaped bool
}

// inspectBindings reports what the project's own source shows about its typed
// procedures and deployment mode: a procedure the client calls that no handler
// serves, a registered procedure nothing calls, a package that builds both a
// Wire server and a Wire gateway, and a development MCP endpoint that would be
// part of a production build.
func inspectBindings(projectDir string) []diag.Diagnostic {
	fset := token.NewFileSet()
	sources, modulePath := loadBindingSources(projectDir, fset)
	var out []diag.Diagnostic
	report := func(code, severity, file string, line int, message, hint string) {
		out = append(out, diag.Diagnostic{Code: code, Severity: severity, File: file, Line: line, Message: message, Hint: hint})
	}

	procedures := map[procedureKey]*procedureUse{}
	declared := map[*ast.Ident]bool{}
	wireServers, gateways := map[string]string{}, map[string]string{}
	for _, src := range sources {
		ast.Inspect(src.file, func(node ast.Node) bool {
			var names []*ast.Ident
			var values []ast.Expr
			switch n := node.(type) {
			case *ast.ValueSpec:
				names, values = n.Names, n.Values
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					ident, ok := lhs.(*ast.Ident)
					if !ok {
						return true
					}
					names = append(names, ident)
				}
				values = n.Rhs
			case *ast.CallExpr:
				switch {
				case src.calls(n, wireModule+"/wire", "New"):
					wireServers[src.dir] = src.rel
				case src.calls(n, wireModule+"/gateway", "New"):
					gateways[src.dir] = src.rel
				}
			case *ast.BasicLit:
				if !src.devOnly && n.Kind == token.STRING && strings.Contains(n.Value, devMCPEndpoint) {
					report("FW-CHECK-DEPLOY", "error", src.rel, fset.Position(n.Pos()).Line,
						"a production build refers to the development MCP endpoint "+devMCPEndpoint,
						"Only fw dev serves "+devMCPEndpoint+". Remove the mount or proxy, or move it into a file with //go:build fwdev")
				}
			}
			if len(names) != len(values) {
				return true
			}
			for i, value := range values {
				call, ok := value.(*ast.CallExpr)
				if !ok || len(call.Args) < 2 || !(src.calls(call, rpcPackage, "Query") || src.calls(call, rpcPackage, "Action") || src.calls(call, rpcPackage, "Stream")) {
					continue
				}
				lit, ok := call.Args[1].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				name, err := strconv.Unquote(lit.Value)
				if err != nil {
					continue
				}
				declared[names[i]] = true
				procedures[procedureKey{src.dir, names[i].Name}] = &procedureUse{name: name, file: src.rel, line: fset.Position(call.Pos()).Line}
			}
			return true
		})
	}

	anyHandler := false
	for _, src := range sources {
		resolve := func(expr ast.Expr) *procedureUse {
			switch e := expr.(type) {
			case *ast.Ident:
				if !declared[e] {
					return procedures[procedureKey{src.dir, e.Name}]
				}
			case *ast.SelectorExpr:
				if pkg, ok := e.X.(*ast.Ident); ok {
					if dir, ok := projectDirOfImport(modulePath, src.imports[pkg.Name]); ok {
						return procedures[procedureKey{dir, e.Sel.Name}]
					}
				}
			}
			return nil
		}
		var visit func(ast.Node) bool
		walk := func(nodes ...ast.Expr) {
			for _, n := range nodes {
				if n != nil {
					ast.Inspect(n, visit)
				}
			}
		}
		visit = func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				if len(n.Args) >= 2 && (src.calls(n, rpcPackage, "Handle") || src.calls(n, rpcPackage, "HandleStream")) {
					anyHandler = true
					if use := resolve(n.Args[1]); use != nil {
						use.handled = true
						walk(n.Args[0])
						walk(n.Args[2:]...)
						return false
					}
				}
			case *ast.SelectorExpr:
				if use := resolve(n.X); use != nil {
					switch n.Sel.Name {
					case "Call", "Resource", "Bind", "Subscribe", "SubscribeWith", "Optimistic":
						use.bound = true
					case "Name", "Tags", "Invalidate":
					default:
						use.escaped = true
					}
					return false
				}
				if use := resolve(n); use != nil {
					use.escaped = true
					return false
				}
				walk(n.X) // Sel is a member name, not a reference.
				return false
			case *ast.Field:
				walk(n.Type)
				return false
			case *ast.KeyValueExpr:
				if _, ok := n.Key.(*ast.Ident); ok {
					walk(n.Value)
					return false
				}
			case *ast.FuncDecl:
				if n.Recv != nil {
					ast.Inspect(n.Recv, visit)
				}
				ast.Inspect(n.Type, visit)
				if n.Body != nil {
					ast.Inspect(n.Body, visit)
				}
				return false
			case *ast.Ident:
				if use := resolve(n); use != nil {
					use.escaped = true
				}
			}
			return true
		}
		ast.Inspect(src.file, visit)
	}

	for _, use := range procedures {
		switch {
		case use.escaped:
		case use.bound && !use.handled && anyHandler:
			report("FW-CHECK-BINDING", "error", use.file, use.line,
				"procedure "+strconv.Quote(use.name)+" is called but no rpc.Handle in this project serves it",
				"Register it with rpc.Handle or rpc.HandleStream in the server, or remove the call")
		case !use.bound:
			report("FW-CHECK-BINDING", "warning", use.file, use.line,
				"procedure "+strconv.Quote(use.name)+" is registered but nothing in this project calls it",
				"Bind it with Call, Resource, Bind or Subscribe, or remove it if no other client uses it")
		}
	}
	for dir, file := range gateways {
		if _, ok := wireServers[dir]; ok {
			report("FW-CHECK-DEPLOY", "error", file, 0, "one package builds both an in-app Wire server (wire.New) and a Wire gateway (gateway.New)",
				"Choose one deployment mode per program: run the gateway as its own process in front of the application")
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Message < b.Message
	})
	return out
}

// calls reports whether call is pkg.name(...), with or without type arguments,
// where pkg is the file's import of importPath.
func (s bindingSource) calls(call *ast.CallExpr, importPath, name string) bool {
	fun := call.Fun
	switch indexed := fun.(type) {
	case *ast.IndexExpr:
		fun = indexed.X
	case *ast.IndexListExpr:
		fun = indexed.X
	}
	selector, ok := fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && s.imports[pkg.Name] == importPath
}

// loadBindingSources parses the project's non-test Go files and returns them
// with the module path. Nested modules and directories the go command ignores
// are not part of the project. A file that does not parse is left to vet.
func loadBindingSources(projectDir string, fset *token.FileSet) ([]bindingSource, string) {
	modulePath := ""
	if raw, err := os.ReadFile(filepath.Join(projectDir, "go.mod")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "module" {
				modulePath = strings.Trim(fields[1], `"`)
				break
			}
		}
	}
	var sources []bindingSource
	_ = filepath.WalkDir(projectDir, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if file == projectDir {
				return nil
			}
			if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(file, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		parsed, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(projectDir, file)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		src := bindingSource{rel: rel, dir: path.Dir(rel), file: parsed, imports: map[string]string{}, devOnly: requiresDevTag(parsed)}
		for _, spec := range parsed.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			local := path.Base(importPath)
			if spec.Name != nil {
				local = spec.Name.Name
			}
			src.imports[local] = importPath
		}
		sources = append(sources, src)
		return nil
	})
	return sources, modulePath
}

// projectDirOfImport maps an import path inside the module to its directory.
func projectDirOfImport(modulePath, importPath string) (string, bool) {
	if modulePath == "" || importPath == "" {
		return "", false
	}
	if importPath == modulePath {
		return ".", true
	}
	return strings.CutPrefix(importPath, modulePath+"/")
}

// requiresDevTag reports whether the file's build constraint can be satisfied
// only with the fwdev tag, so no production build compiles it.
func requiresDevTag(file *ast.File) bool {
	for _, group := range file.Comments {
		if group.Pos() >= file.Package {
			break
		}
		for _, comment := range group.List {
			if !constraint.IsGoBuild(comment.Text) {
				continue
			}
			expr, err := constraint.Parse(comment.Text)
			if err != nil {
				return false
			}
			var tags []string
			for _, field := range strings.FieldsFunc(strings.TrimPrefix(comment.Text, "//go:build"), func(r rune) bool {
				return strings.ContainsRune(" \t()!&|", r)
			}) {
				if field != "fwdev" && !slices.Contains(tags, field) {
					tags = append(tags, field)
				}
			}
			if len(tags) > 12 {
				return false
			}
			for mask := 0; mask < 1<<len(tags); mask++ {
				if expr.Eval(func(tag string) bool {
					i := slices.Index(tags, tag)
					return i >= 0 && mask&(1<<i) != 0
				}) {
					return false
				}
			}
			return true
		}
	}
	return false
}
