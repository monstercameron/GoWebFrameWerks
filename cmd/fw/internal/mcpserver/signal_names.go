package mcpserver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// rxImportPath is the package whose New and NewEqual create the signals that a
// dev build names by source location.
const rxImportPath = "github.com/monstercameron/GoWebFrameWerks/rx"

// A dev build names a signal "dir/file.go:line" (or "...#2" for a second signal
// on the line). The runtime cannot read source, so the server adds the variable
// name: "ui/home.go:95 menuOpen". A name that cannot be recovered without a
// guess is left as the location.

// signalSite splits an automatic name into its file, line and position on the
// line. ok is false for any other text.
func signalSite(key string) (file string, line, nth int, ok bool) {
	rest, ordinal, hasOrdinal := strings.Cut(key, "#")
	nth = 1
	if hasOrdinal {
		n, err := strconv.Atoi(ordinal)
		if err != nil || n < 2 {
			return "", 0, 0, false
		}
		nth = n
	}
	colon := strings.LastIndexByte(rest, ':')
	if colon < 0 || !strings.HasSuffix(rest[:colon], ".go") {
		return "", 0, 0, false
	}
	line, err := strconv.Atoi(rest[colon+1:])
	if err != nil || line < 1 {
		return "", 0, 0, false
	}
	return rest[:colon], line, nth, true
}

// runtimeSignalKey returns the name the running app knows a signal by: key
// without the variable name the server appended.
func runtimeSignalKey(key string) string {
	site, _, found := strings.Cut(key, " ")
	if !found {
		return key
	}
	if _, _, _, ok := signalSite(site); !ok {
		return key
	}
	return site
}

// nameSignals appends the variable name to each automatic signal name that the
// project's source identifies. It changes sigs in place and returns it.
func (s *Server) nameSignals(sigs []SignalSnapshot) []SignalSnapshot {
	if !slices.ContainsFunc(sigs, func(sig SignalSnapshot) bool { return sig.Auto }) {
		return sigs
	}
	root, err := s.openProjectRoot()
	if err != nil {
		return sigs
	}
	defer func() { _ = root.Close() }()
	names := newSignalNamer(root.FS(), path.Base(strings.ReplaceAll(root.Name(), "\\", "/")))
	for i := range sigs {
		if !sigs[i].Auto {
			continue
		}
		if name := names.variable(sigs[i].Key); name != "" {
			sigs[i].Key += " " + name
		}
	}
	return sigs
}

// signalNamer reads each source file once per request, so names follow edits.
type signalNamer struct {
	fsys fs.FS
	// rootNames are what a location calls the module root: the directory name,
	// or the last element of the module path in a -trimpath build.
	rootNames []string
	paths     []string
	files     map[string]map[int][]signalCall
}

// signalCall is one rx.New or rx.NewEqual call: the variable or field it is
// assigned to, if any, and the statement that holds it.
type signalCall struct {
	name string
	stmt ast.Node
}

func newSignalNamer(fsys fs.FS, rootName string) *signalNamer {
	n := &signalNamer{fsys: fsys, rootNames: []string{rootName}, files: map[string]map[int][]signalCall{}}
	if mod := moduleName(fsys); mod != "" && mod != rootName {
		n.rootNames = append(n.rootNames, mod)
	}
	// An unreadable directory only costs the names of its files.
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != "." && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "testdata" || name == "dist") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			n.paths = append(n.paths, p)
		}
		return nil
	})
	return n
}

// moduleName returns the last element of the module path in go.mod, or "".
func moduleName(fsys fs.FS) string {
	src, err := fs.ReadFile(fsys, "go.mod")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(src)) {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
			return path.Base(strings.Trim(f[1], "\"`"))
		}
	}
	return ""
}

// variable returns the name the signal under key is assigned to, or "" when the
// source does not say exactly: no file or more than one matches the location,
// the line has no such call, the calls on it belong to different statements (so
// their order of execution is unknown), or the call is not assigned to a name.
func (n *signalNamer) variable(key string) string {
	file, line, nth, ok := signalSite(key)
	if !ok {
		return ""
	}
	// The location keeps only the last two path elements, so a file at the
	// module root carries the name of the root directory.
	var match string
	for _, p := range n.paths {
		if !slices.ContainsFunc(n.rootNames, func(root string) bool {
			full := root + "/" + p
			return full == file || strings.HasSuffix(full, "/"+file)
		}) {
			continue
		}
		if match != "" {
			return ""
		}
		match = p
	}
	if match == "" {
		return ""
	}
	calls := n.calls(match)[line]
	if nth > len(calls) {
		return ""
	}
	for _, c := range calls {
		if c.stmt != calls[0].stmt {
			return ""
		}
	}
	return calls[nth-1].name
}

// calls returns the signal constructor calls of a file, by the line of the
// call's opening parenthesis (the line the runtime reports), in source order.
func (n *signalNamer) calls(p string) map[int][]signalCall {
	if c, ok := n.files[p]; ok {
		return c
	}
	out := map[int][]signalCall{}
	n.files[p] = out
	src, err := fs.ReadFile(n.fsys, p)
	if err != nil {
		return out
	}
	fset := token.NewFileSet()
	// A file with a syntax error still yields the statements that parsed.
	f, _ := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
	if f == nil {
		return out
	}
	alias := rxImportName(f)
	if alias == "" {
		return out
	}

	var stack []ast.Node
	ast.Inspect(f, func(node ast.Node) bool {
		if node == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, node)
		call, ok := node.(*ast.CallExpr)
		if !ok || !isSignalConstructor(call.Fun, alias) {
			return true
		}
		line := fset.Position(call.Lparen).Line
		out[line] = append(out[line], signalCall{name: assignedName(stack), stmt: enclosingStmt(stack)})
		return true
	})
	return out
}

// rxImportName returns the name f refers to package rx by, "." for a dot
// import, or "" when f does not import it.
func rxImportName(f *ast.File) string {
	for _, imp := range f.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || p != rxImportPath {
			continue
		}
		if imp.Name == nil {
			return "rx"
		}
		if imp.Name.Name != "_" {
			return imp.Name.Name
		}
	}
	return ""
}

func isSignalConstructor(fun ast.Expr, alias string) bool {
	switch e := fun.(type) {
	case *ast.IndexExpr:
		fun = e.X
	case *ast.IndexListExpr:
		fun = e.X
	}
	var name *ast.Ident
	switch e := fun.(type) {
	case *ast.SelectorExpr:
		if pkg, ok := e.X.(*ast.Ident); !ok || pkg.Name != alias {
			return false
		}
		name = e.Sel
	case *ast.Ident:
		if alias != "." {
			return false
		}
		name = e
	default:
		return false
	}
	return name.Name == "New" || name.Name == "NewEqual"
}

// enclosingStmt returns the outermost part of the last statement or package
// declaration that holds the call at the top of stack. A function literal
// starts its own statements.
func enclosingStmt(stack []ast.Node) ast.Node {
	for i := len(stack) - 1; i >= 0; i-- {
		switch stack[i].(type) {
		case *ast.AssignStmt, *ast.DeclStmt, *ast.ReturnStmt, *ast.ExprStmt, *ast.GenDecl:
			return stack[i]
		}
	}
	return stack[0]
}

// assignedName returns the variable, field or struct key that the call at the
// top of stack is assigned to directly, or "".
func assignedName(stack []ast.Node) string {
	value := stack[len(stack)-1].(ast.Expr)
	i := len(stack) - 2
	for ; i >= 0; i-- {
		p, ok := stack[i].(*ast.ParenExpr)
		if !ok {
			break
		}
		value = p
	}
	if i < 0 {
		return ""
	}
	switch parent := stack[i].(type) {
	case *ast.AssignStmt:
		if at := slices.Index(parent.Rhs, value); at >= 0 && len(parent.Lhs) == len(parent.Rhs) {
			return exprName(parent.Lhs[at])
		}
	case *ast.ValueSpec:
		if at := slices.Index(parent.Values, value); at >= 0 && len(parent.Names) == len(parent.Values) {
			return exprName(parent.Names[at])
		}
	case *ast.KeyValueExpr:
		// Only a struct field: a map or slice key is an expression, not a name.
		if parent.Value != value || i == 0 {
			return ""
		}
		if lit, ok := stack[i-1].(*ast.CompositeLit); ok {
			switch lit.Type.(type) {
			case *ast.MapType, *ast.ArrayType:
				return ""
			}
		}
		if key, ok := parent.Key.(*ast.Ident); ok {
			return key.Name
		}
	}
	return ""
}

// exprName renders an assignment target: "open", "s.open" or "s.menu.open". An
// index or a dereference is not a stable name.
func exprName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		if x.Name == "_" {
			return ""
		}
		return x.Name
	case *ast.SelectorExpr:
		if base := exprName(x.X); base != "" {
			return base + "." + x.Sel.Name
		}
	}
	return ""
}
