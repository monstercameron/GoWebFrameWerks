package tools

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
	"strings"
)

// This file holds the second-pass rules of the v1.6.0 codemod. They share the
// v16Walker and the FW-UPDATE-V16-NAMES rule code with update_v16.go.

// updateV16Methods are method renames whose old names are distinctive. A
// rename is applied only in files that import one of pkgs and only for one of
// the listed argument counts.
var updateV16Methods = map[string]struct {
	to    string
	argcs []int
	pkgs  []string
}{
	"ParamsSignal":       {"BindParams", []int{1}, []string{fwRouterPkgPath}},
	"ParamsResultSignal": {"BindParamsResult", []int{1}, []string{fwRouterPkgPath}},
	"GetKey":             {"Get", []int{2}, []string{fwRxPkgPath}},
	"PeekKey":            {"Peek", []int{1}, []string{fwRxPkgPath}},
	"GetRaw":             {"Raw", []int{1}, []string{fwRxPkgPath}},
	"FallbackActive":     {"IsFallbackActive", []int{0}, []string{fwParallelPkgPath}},
	"UsingWebWorkers":    {"IsUsingWebWorkers", []int{0}, []string{fwParallelPkgPath}},
	"RouteLoaded":        {"IsRouteLoaded", []int{2}, []string{fwI18nPkgPath}},
	"OpenAt":             {"ShowAt", []int{2}, []string{fwA11yPkgPath}},
	"HeaderCellAttrs":    {"HeaderCell", []int{1}, []string{fwVirtualPkgPath}},
	"StickyHeaderAttrs":  {"StickyHeader", []int{0}, []string{fwVirtualPkgPath}},
	"HeaderAttrs":        {"Header", []int{1}, []string{fwVirtualPkgPath}},
}

// updateV16SpreadAttrs are the a11y methods that returned []h.Item. A call that
// spreads one of them (append(items, x.TriggerAttrs()...)) becomes a call of the
// single-item part without the spread.
var updateV16SpreadAttrs = map[string]struct {
	to    string
	argcs []int
}{
	"TriggerAttrs":  {"Trigger", []int{0, 1}},
	"DialogAttrs":   {"Dialog", []int{0}},
	"TitleAttrs":    {"Title", []int{0}},
	"DescAttrs":     {"Desc", []int{0}},
	"BackdropAttrs": {"Backdrop", []int{0}},
	"MenuAttrs":     {"Menu", []int{0}},
	"ItemAttrs":     {"Item", []int{1}},
	"BarAttrs":      {"Bar", []int{0}},
	"ListAttrs":     {"List", []int{0}},
	"TabAttrs":      {"Tab", []int{1}},
	"PanelAttrs":    {"Panel", []int{1}},
	"ToolbarAttrs":  {"Toolbar", []int{0}},
	"TooltipAttrs":  {"Tooltip", []int{0}},
	"InputAttrs":    {"Input", []int{0, 1}},
	"ListboxAttrs":  {"Listbox", []int{0}},
	"OptionAttrs":   {"Option", []int{1}},
}

// v16HandleRead describes a method that returned a reactive handle and now is
// the tracked read itself: x.name(args).Get(t) becomes x.to(t, args...).
type v16HandleRead struct {
	name, to  string
	peek      string // replacement for x.name(args).Peek(), when there is one
	argc      int
	pkgs      []string
	recvHints []string // when set, the receiver name must contain one of these (lowercase)
	untracked bool     // x.name().Peek() becomes x.to(rx.Untracked())
	quiet     bool     // a bare, unchained call is not reported: the name is too common
}

var updateV16HandleReads = []v16HandleRead{
	{name: "PathValueSignal", to: "PathValue", peek: "PeekPathValue", argc: 1, pkgs: []string{fwRouterPkgPath}},
	{name: "QuerySignal", to: "Query", peek: "PeekQuery", argc: 1, pkgs: []string{fwRouterPkgPath}},
	{name: "QueryAllSignal", to: "QueryAll", argc: 1, pkgs: []string{fwRouterPkgPath}},
	{name: "Current", to: "Get", argc: 0, pkgs: []string{fwRxPkgPath}, recvHints: []string{"hist"}},
	{name: "SavedAt", to: "SavedAt", argc: 0, pkgs: []string{fwRxPkgPath}},
	{name: "Err", to: "Err", argc: 0, pkgs: []string{fwRxPkgPath}, recvHints: []string{"save"}},
	{name: "Status", to: "Status", argc: 0, pkgs: []string{fwRxPkgPath}, recvHints: []string{"save"}},
	{name: "Pages", to: "Pages", argc: 0, pkgs: []string{fwRPCPkgPath}},
	{name: "SubmitError", to: "SubmitError", argc: 0, pkgs: []string{fwValidatePkgPath}},
	{name: "FieldError", to: "FieldError", argc: 1, pkgs: []string{fwValidatePkgPath}},
	{name: "FieldValue", to: "FieldValue", argc: 1, pkgs: []string{fwValidatePkgPath}},
	{name: "FieldTouched", to: "IsFieldTouched", argc: 1, pkgs: []string{fwValidatePkgPath}},
	{name: "ItemError", to: "ItemError", argc: 1, pkgs: []string{fwValidatePkgPath}},
	{name: "Position", to: "Position", argc: 0, pkgs: []string{fwAnimPkgPath, fwA11yPkgPath}},
	{name: "Velocity", to: "Velocity", argc: 0, pkgs: []string{fwAnimPkgPath}},
	{name: "Progress", to: "Progress", argc: 0, pkgs: []string{fwAnimPkgPath}},
	{name: "ColumnWidth", to: "ColumnWidth", argc: 1, pkgs: []string{fwVirtualPkgPath}},
	{name: "SortColumn", to: "SortColumn", argc: 0, pkgs: []string{fwVirtualPkgPath}},
	{name: "TotalWidth", to: "TotalWidth", argc: 0, pkgs: []string{fwVirtualPkgPath}},
	{name: "VisibleRows", to: "VisibleRows", argc: 0, pkgs: []string{fwVirtualPkgPath}},
	{name: "Window", to: "Window", argc: 0, pkgs: []string{fwVirtualPkgPath}},
	{name: "FocusedIndex", to: "FocusedIndex", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "ActiveIndex", to: "ActiveIndex", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "MonthGrid", to: "MonthGrid", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "ViewMonth", to: "ViewMonth", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "GrabbedIndex", to: "GrabbedIndex", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "Placement", to: "Placement", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "Filtered", to: "Filtered", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "Query", to: "Query", argc: 0, pkgs: []string{fwA11yPkgPath}},
	{name: "Open", to: "IsOpen", argc: 0, pkgs: []string{fwA11yPkgPath}},
}

// updateV16SignalWriters are a11y handles that were writable signals. Their
// writable use moves to the ...Signal accessor next to the tracked read.
var updateV16SignalWriters = map[string]bool{
	"Open": true, "ActiveIndex": true, "FocusedIndex": true, "Query": true, "Chips": true,
}

// argKind is the coarse syntactic class of a call argument, used to tell the
// old argument order of a reordered constructor from the new one.
type argKind int

const (
	kindUnknown argKind = iota
	kindFn              // a function literal or a name bound to one
	kindValue           // a composite, string or nil literal
	kindNum             // a numeric literal expression
	kindTime            // an expression that mentions the time package
)

// v16Reorder describes a constructor whose arguments were reordered. new[i]
// is the old argument perm[i]. isOld and isNew classify the argument kinds;
// the call is rewritten only when exactly one of them holds.
type v16Reorder struct {
	pkg, name string
	argc      int
	variadic  bool // argc fixed arguments followed by options
	perm      []int
	isOld     func(k []argKind) bool
	isNew     func(k []argKind) bool
}

func isDur(k argKind) bool { return k == kindTime || k == kindNum }

var updateV16Reorders = []v16Reorder{
	{
		pkg: fwRxPkgPath, name: "AutoSave", argc: 4, variadic: true, perm: []int{0, 1, 3, 2},
		isOld: func(k []argKind) bool { return k[2] == kindFn && k[3] != kindFn || isDur(k[3]) && !isDur(k[2]) },
		isNew: func(k []argKind) bool { return k[3] == kindFn && k[2] != kindFn || isDur(k[2]) && !isDur(k[3]) },
	},
	{
		pkg: fwRPCPkgPath, name: "NewOptimisticAction", argc: 2, perm: []int{1, 0},
		isOld: func(k []argKind) bool {
			return k[0] == kindFn && k[1] != kindFn || k[1] == kindValue && k[0] != kindValue
		},
		isNew: func(k []argKind) bool {
			return k[1] == kindFn && k[0] != kindFn || k[0] == kindValue && k[1] != kindValue
		},
	},
	{
		pkg: fwRPCPkgPath, name: "NewPagedQueryFunc", argc: 3, perm: []int{1, 0, 2},
		isOld: func(k []argKind) bool { return k[0] == kindFn && k[1] != kindFn },
		isNew: func(k []argKind) bool { return k[1] == kindFn && k[0] != kindFn },
	},
	{
		pkg: fwRPCPkgPath, name: "NewRecordWireCodecWithLimit", argc: 3, perm: []int{2, 0, 1},
		isOld: func(k []argKind) bool { return k[2] == kindNum && k[0] != kindNum || k[0] == kindFn && k[2] != kindFn },
		isNew: func(k []argKind) bool { return k[0] == kindNum && k[2] != kindNum || k[2] == kindFn && k[0] != kindFn },
	},
	{
		pkg: fwAppPkgPath, name: "NewProxyMiddleware", argc: 2, perm: []int{1, 0},
		isOld: func(k []argKind) bool { return k[0] == kindFn && k[1] != kindFn },
		isNew: func(k []argKind) bool { return k[1] == kindFn && k[0] != kindFn },
	},
	{
		pkg: fwVirtualPkgPath, name: "NewDataGrid", argc: 4, variadic: true, perm: []int{0, 1, 3, 2},
		isOld: func(k []argKind) bool {
			return k[2] == kindFn && k[3] != kindFn || k[3] == kindValue && k[2] != kindValue
		},
		isNew: func(k []argKind) bool {
			return k[3] == kindFn && k[2] != kindFn || k[2] == kindValue && k[3] != kindValue
		},
	},
}

// mentionsTime reports whether e refers to the time package.
func mentionsTime(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "time" && id.Obj == nil {
			found = true
		}
		return !found
	})
	return found
}

func argKindOf(e ast.Expr) argKind {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return argKindOf(x.X)
	case *ast.FuncLit:
		return kindFn
	case *ast.CompositeLit:
		return kindValue
	case *ast.UnaryExpr:
		if _, ok := x.X.(*ast.CompositeLit); ok && x.Op == token.AND {
			return kindValue
		}
		return argKindOf(x.X)
	case *ast.BasicLit:
		if x.Kind == token.INT || x.Kind == token.FLOAT {
			return kindNum
		}
		return kindValue
	case *ast.BinaryExpr:
		if mentionsTime(x) {
			return kindTime
		}
		if argKindOf(x.X) == kindNum && argKindOf(x.Y) == kindNum {
			return kindNum
		}
	case *ast.SelectorExpr, *ast.CallExpr:
		if mentionsTime(e) {
			return kindTime
		}
	case *ast.Ident:
		if x.Name == "nil" {
			return kindValue
		}
		if x.Obj == nil {
			return kindUnknown
		}
		switch d := x.Obj.Decl.(type) {
		case *ast.FuncDecl:
			return kindFn
		case *ast.AssignStmt:
			for i, l := range d.Lhs {
				if li, ok := l.(*ast.Ident); ok && li.Name == x.Name && len(d.Rhs) == len(d.Lhs) {
					if _, ok := d.Rhs[i].(*ast.FuncLit); ok {
						return kindFn
					}
				}
			}
		}
	}
	return kindUnknown
}

// rxMember builds rx.name for the file's rx import, or reports that rx is not imported.
func (w *v16Walker) rxMember(name string) (ast.Expr, bool) {
	rx := w.pkgs[fwRxPkgPath]
	switch {
	case len(rx.aliases) > 0:
		names := make([]string, 0, len(rx.aliases))
		for a := range rx.aliases {
			names = append(names, a)
		}
		sort.Strings(names)
		return &ast.SelectorExpr{X: ast.NewIdent(names[0]), Sel: ast.NewIdent(name)}, true
	case rx.dot:
		return ast.NewIdent(name), true
	}
	return nil, false
}

func (w *v16Walker) importsAny(pkgs []string) bool {
	for _, p := range pkgs {
		if w.imports[p] {
			return true
		}
	}
	return false
}

func recvHintOK(recv ast.Expr, hints []string) bool {
	if len(hints) == 0 {
		return true
	}
	name := strings.ToLower(v16RecvName(recv))
	for _, h := range hints {
		if strings.Contains(name, h) {
			return true
		}
	}
	return false
}

func (w *v16Walker) handleEntry(name string, argc int, sel *ast.SelectorExpr) (v16HandleRead, bool) {
	for _, e := range updateV16HandleReads {
		if e.name == name && e.argc == argc && recvHintOK(sel.X, e.recvHints) && w.frameworkCall(sel, e.pkgs) {
			return e, true
		}
	}
	return v16HandleRead{}, false
}

func intIn(n int, set []int) bool {
	for _, s := range set {
		if s == n {
			return true
		}
	}
	return false
}

// spreadAttrs rewrites append(items, x.TriggerAttrs()...) to
// append(items, x.Trigger()) for the a11y methods that returned []h.Item.
func (w *v16Walker) spreadAttrs(x *ast.CallExpr) {
	if !x.Ellipsis.IsValid() || len(x.Args) == 0 || !w.imports[fwA11yPkgPath] {
		return
	}
	last, ok := x.Args[len(x.Args)-1].(*ast.CallExpr)
	if !ok || last.Ellipsis.IsValid() {
		return
	}
	sel, ok := last.Fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(sel.X, w.nonPkg) {
		return
	}
	spec, hit := updateV16SpreadAttrs[sel.Sel.Name]
	if !hit || !intIn(len(last.Args), spec.argcs) {
		return
	}
	before := formatASTExpr(w.fset, x)
	sel.Sel.Name = spec.to
	x.Ellipsis = token.NoPos
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
}

// chainedRead rewrites x.name(args).Get(t), x.name(args)(t), x.name(args).Peek()
// and the writable ...Signal uses of a11y handles.
func (w *v16Walker) chainedRead(x *ast.CallExpr, fun ast.Expr) bool {
	if x.Ellipsis.IsValid() {
		return false
	}
	var inner *ast.CallExpr
	suffix := ""
	if c, ok := x.Fun.(*ast.CallExpr); ok {
		inner = c
	} else if sel, ok := fun.(*ast.SelectorExpr); ok {
		if c, ok := sel.X.(*ast.CallExpr); ok {
			inner, suffix = c, sel.Sel.Name
		}
	}
	if inner == nil || inner.Ellipsis.IsValid() {
		return false
	}
	isel, ok := inner.Fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(isel.X, w.nonPkg) {
		return false
	}
	name := isel.Sel.Name
	ent, hasEnt := w.handleEntry(name, len(inner.Args), isel)
	switch suffix {
	case "", "Get":
		if !hasEnt || len(x.Args) != 1 {
			return false
		}
		before := formatASTExpr(w.fset, x)
		x.Fun = &ast.SelectorExpr{X: isel.X, Sel: ast.NewIdent(ent.to)}
		x.Args = append([]ast.Expr{x.Args[0]}, inner.Args...)
		w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
		return true
	case "Peek", "Set", "Update":
		if suffix == "Peek" && len(x.Args) == 0 && hasEnt && ent.peek != "" {
			before := formatASTExpr(w.fset, x)
			x.Fun = &ast.SelectorExpr{X: isel.X, Sel: ast.NewIdent(ent.peek)}
			x.Args = inner.Args
			w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
			return true
		}
		if suffix == "Peek" && len(x.Args) == 0 && hasEnt && ent.untracked {
			u, ok := w.untracked()
			if !ok {
				return false
			}
			before := formatASTExpr(w.fset, x)
			x.Fun = &ast.SelectorExpr{X: isel.X, Sel: ast.NewIdent(ent.to)}
			x.Args = append([]ast.Expr{u}, inner.Args...)
			w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
			return true
		}
		if len(inner.Args) == 0 && updateV16SignalWriters[name] && w.imports[fwA11yPkgPath] {
			before := formatASTExpr(w.fset, x)
			isel.Sel.Name = name + "Signal"
			w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
			return true
		}
	}
	return false
}

// routerCtx classifies a receiver expression: whether it is a *router.Context
// and whether that is known from the file (a declaration or router.From) or
// only guessed from the name rc.
func (w *v16Walker) routerCtx(e ast.Expr) (isCtx, known bool) {
	isFrom := func(c ast.Expr) bool {
		call, ok := c.(*ast.CallExpr)
		if !ok {
			return false
		}
		name, ok := w.pkgs[fwRouterPkgPath].member(call.Fun)
		return ok && name == "From"
	}
	isCtxType := func(t ast.Expr) bool {
		if s, ok := t.(*ast.StarExpr); ok {
			t = s.X
		}
		name, ok := w.pkgs[fwRouterPkgPath].member(t)
		return ok && name == "Context"
	}
	if isFrom(e) {
		return true, true
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		if s, ok := e.(*ast.SelectorExpr); ok && s.Sel.Name == "rc" {
			return true, false
		}
		return false, false
	}
	if id.Obj != nil {
		switch d := id.Obj.Decl.(type) {
		case *ast.Field:
			return isCtxType(d.Type), true
		case *ast.ValueSpec:
			if d.Type != nil {
				return isCtxType(d.Type), true
			}
			for i, n := range d.Names {
				if n.Name == id.Name && len(d.Values) == len(d.Names) && isFrom(d.Values[i]) {
					return true, true
				}
			}
		case *ast.AssignStmt:
			for i, l := range d.Lhs {
				if li, ok := l.(*ast.Ident); ok && li.Name == id.Name && len(d.Rhs) == len(d.Lhs) && isFrom(d.Rhs[i]) {
					return true, true
				}
			}
		}
	}
	return id.Name == "rc", false
}

func httpReceiverName(e ast.Expr) bool {
	switch v16RecvName(e) {
	case "r", "req", "request":
		return true
	}
	return false
}

// routerPeek handles rc.PathValue(k) and rc.Query(k), which became rc.PeekPathValue(k)
// and rc.PeekQuery(k) while the names now carry the tracked read.
func (w *v16Walker) routerPeek(x *ast.CallExpr, sel *ast.SelectorExpr) bool {
	name := sel.Sel.Name
	if (name != "PathValue" && name != "Query") || len(x.Args) != 1 || !w.imports[fwRouterPkgPath] {
		return false
	}
	isCtx, known := w.routerCtx(sel.X)
	switch {
	case isCtx:
		before := formatASTExpr(w.fset, x)
		sel.Sel.Name = "Peek" + name
		w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
	case known || httpReceiverName(sel.X):
		// A declared non-router receiver, or the conventional net/http request name.
	default:
		w.addHint(x.Pos(), "."+name, "rc.Peek"+name+"(k)", fmt.Sprintf("%s: if the receiver is a *router.Context, v1.6.0 renamed this untracked read to Peek%s; %s(t, k) is the tracked read now. net/http Request methods keep their name.", formatASTExpr(w.fset, x), name, name))
	}
	return true
}

// signalValue rewrites a bare x.QuerySignal(k) used as a value to rx.At(x.Query, k).
func (w *v16Walker) signalValue(x *ast.CallExpr, sel *ast.SelectorExpr, ent v16HandleRead) {
	if w.skipCalls[x] {
		return
	}
	at, ok := w.rxMember("At")
	if !ok {
		w.addHint(x.Pos(), "."+ent.name, "rx.At(x."+ent.to+", k)", fmt.Sprintf("%s is removed; write rx.At(%s.%s, %s) (add an import of %q).", formatASTExpr(w.fset, x), formatASTExpr(w.fset, sel.X), ent.to, formatASTExpr(w.fset, x.Args[0]), fwRxPkgPath))
		return
	}
	pos := x.Pos()
	before := formatASTExpr(w.fset, x)
	x.Fun = at
	x.Args = []ast.Expr{&ast.SelectorExpr{X: sel.X, Sel: ast.NewIdent(ent.to)}, x.Args[0]}
	w.addEdit(pos, before, formatASTExpr(w.fset, x))
	if !w.assigned[x] {
		w.addHint(pos, "."+ent.name, "rx.At", "The value is now an rx.Getter (a function): call it as getter(t) instead of getter.Get(t) and pass it directly to h.Text and h.If.")
	}
}

// isAtHandle reports whether e is a call of a handle that becomes rx.At(...) as a value.
func (w *v16Walker) isAtHandle(e ast.Expr) (*ast.CallExpr, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(sel.X, w.nonPkg) {
		return nil, false
	}
	ent, ok := w.handleEntry(sel.Sel.Name, 1, sel)
	if !ok || (ent.peek == "" && ent.name != "QueryAllSignal") {
		return nil, false
	}
	_, hasRx := w.rxMember("At")
	return call, hasRx
}

// findGetterVars records variables initialised with a route handle that becomes
// an rx.Getter, so their later .Get(t) reads can follow.
func (w *v16Walker) findGetterVars() {
	ast.Inspect(w.file, func(n ast.Node) bool {
		a, ok := n.(*ast.AssignStmt)
		if !ok || a.Tok != token.DEFINE || len(a.Lhs) != len(a.Rhs) {
			return true
		}
		for i, r := range a.Rhs {
			call, ok := w.isAtHandle(r)
			id, isID := a.Lhs[i].(*ast.Ident)
			if ok && isID && id.Obj != nil {
				w.getters[id.Obj] = true
				w.assigned[call] = true
			} else if isID && id.Obj != nil && w.getterFunc(r) {
				w.getters[id.Obj] = true
			}
		}
		return true
	})
}

func (w *v16Walker) getterIdent(e ast.Expr) (*ast.Ident, bool) {
	id, ok := e.(*ast.Ident)
	return id, ok && id.Obj != nil && w.getters[id.Obj]
}

// getterCall rewrites getter.Get(t) to getter(t) for variables found by findGetterVars.
func (w *v16Walker) getterCall(x *ast.CallExpr) bool {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if ok && w.peekGetter(x, sel) {
		return true
	}
	if !ok || sel.Sel.Name != "Get" || len(x.Args) != 1 || x.Ellipsis.IsValid() {
		return false
	}
	id, ok := w.getterIdent(sel.X)
	if !ok {
		return false
	}
	before := formatASTExpr(w.fset, x)
	x.Fun = id
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
	return true
}

// dropGetterGets turns the method value getter.Get into getter.
func (w *v16Walker) dropGetterGets() {
	if len(w.getters) == 0 {
		return
	}
	replaceExprs(w.file, func(e ast.Expr) ast.Expr {
		s, ok := e.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != "Get" || w.callFuns[e] {
			return e
		}
		id, ok := w.getterIdent(s.X)
		if !ok {
			return e
		}
		w.addEdit(s.Pos(), formatASTExpr(w.fset, s), id.Name)
		return id
	})
}

// pass2Method applies the second-pass method rules and reports whether the call is done.
func (w *v16Walker) pass2Method(x *ast.CallExpr, fun ast.Expr) bool {
	w.spreadAttrs(x)
	if w.chainedRead(x, fun) {
		return true
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(sel.X, w.nonPkg) || x.Ellipsis.IsValid() {
		return false
	}
	name := sel.Sel.Name
	if w.routerPeek(x, sel) {
		return true
	}
	if spec, hit := updateV16Methods[name]; hit && intIn(len(x.Args), spec.argcs) && w.frameworkCall(sel, spec.pkgs) {
		before := formatASTExpr(w.fset, x)
		sel.Sel.Name = spec.to
		w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
		return true
	}
	if ent, ok := w.handleEntry(name, len(x.Args), sel); ok {
		if ent.peek != "" || ent.name == "QueryAllSignal" {
			w.signalValue(x, sel, ent)
			return true
		}
		if ent.quiet {
			return false
		}
		args := "t"
		for _, a := range x.Args {
			args += ", " + formatASTExpr(w.fset, a)
		}
		repl := formatASTExpr(w.fset, sel.X) + "." + ent.to + "(" + args + ")"
		w.addHint(x.Pos(), "."+name, repl, fmt.Sprintf("v1.6.0 turned this handle into a tracked read; if the receiver is one of the framework types, write %s and drop any .Get on the old result (check the receiver type).", repl))
		return true
	}
	return false
}

// getValue handles x.name().Get used as a method value (not called).
func (w *v16Walker) getValue(s *ast.SelectorExpr) {
	if s.Sel.Name != "Get" || w.callFuns[s] {
		return
	}
	inner, ok := s.X.(*ast.CallExpr)
	if !ok || inner.Ellipsis.IsValid() {
		return
	}
	isel, ok := inner.Fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(isel.X, w.nonPkg) {
		return
	}
	ent, ok := w.handleEntry(isel.Sel.Name, len(inner.Args), isel)
	if !ok {
		return
	}
	if len(inner.Args) == 0 {
		before := formatASTExpr(w.fset, s)
		s.X, s.Sel = isel.X, ast.NewIdent(ent.to)
		w.addEdit(s.Pos(), before, formatASTExpr(w.fset, s))
		return
	}
	w.skipCalls[inner] = true
	call := formatASTExpr(w.fset, s)
	w.addHint(s.Pos(), "."+ent.name, "rx.At(x."+ent.to+", k)", fmt.Sprintf("%s is a removed handle used as a method value; write rx.At(%s.%s, %s).", call, formatASTExpr(w.fset, isel.X), ent.to, formatASTExpr(w.fset, inner.Args[0])))
}

// reorderCall rewrites a package constructor whose arguments were reordered, or
// reports it when the old and the new order cannot be told apart syntactically.
func (w *v16Walker) reorderCall(x *ast.CallExpr, fun ast.Expr, spec v16Reorder) {
	w.handled[fun] = true
	n := len(x.Args)
	if n < spec.argc || (!spec.variadic && n != spec.argc) || (x.Ellipsis.IsValid() && n == spec.argc) {
		return
	}
	kinds := make([]argKind, n)
	for i, a := range x.Args {
		kinds[i] = argKindOf(a)
	}
	old, cur := spec.isOld(kinds), spec.isNew(kinds)
	switch {
	case old && !cur:
		before := formatASTExpr(w.fset, x)
		args := make([]ast.Expr, len(spec.perm))
		for i, p := range spec.perm {
			args[i] = x.Args[p]
		}
		copy(x.Args, args)
		w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
	case cur && !old:
	default:
		w.addHint(x.Pos(), spec.name, spec.name, fmt.Sprintf("%s changed its argument order in v1.6.0 and the order used here cannot be told from the call; check it against the signature.", formatASTExpr(w.fset, fun)))
	}
}

// pass2Package handles package-qualified calls of the second pass.
func (w *v16Walker) pass2Package(x *ast.CallExpr, fun ast.Expr) bool {
	for _, spec := range updateV16Reorders {
		if name, ok := w.pkgs[spec.pkg].member(fun); ok && name == spec.name {
			w.reorderCall(x, fun, spec)
			return true
		}
	}
	if name, ok := w.pkgs[fwHPkgPath].member(fun); ok && (name == "DblClick" || name == "RightClick") && (len(x.Args) > 1 || x.Ellipsis.IsValid()) {
		w.addHint(x.Pos(), "h."+name, "h.On"+name, fmt.Sprintf("h.%s takes exactly one func() in v1.6.0; move the options to h.On%s.", name, name))
		return true
	}
	if name, ok := w.pkgs[fwRxPkgPath].member(fun); ok && (name == "Optimistic" || name == "OptimisticEqual") && len(x.Args) >= 2 {
		if s, ok := x.Args[1].(*ast.SelectorExpr); !ok || s.Sel.Name != "Get" {
			w.addHint(x.Pos(), "rx."+name, "rx."+name+"(ctx, sig.Get, ...)", fmt.Sprintf("rx.%s takes an rx.Getter as its base in v1.6.0; pass the signal's Get method value.", name))
		}
		return true
	}
	return false
}

// replaceExprs calls fn on every expression held in a position where it can be
// replaced by an expression of another node type: call arguments, assignment and
// return values, composite elements and value specs.
func replaceExprs(root ast.Node, fn func(ast.Expr) ast.Expr) {
	each := func(list []ast.Expr) {
		for i, e := range list {
			list[i] = fn(e)
		}
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			each(x.Args)
		case *ast.AssignStmt:
			each(x.Rhs)
		case *ast.ReturnStmt:
			each(x.Results)
		case *ast.CompositeLit:
			each(x.Elts)
		case *ast.ValueSpec:
			each(x.Values)
		case *ast.KeyValueExpr:
			x.Value = fn(x.Value)
		}
		return true
	})
}

// atValues rewrites x.name(k).Get method values of one-argument handles into
// rx.At(x.to, k) before the main walk, because a selector cannot turn into a call in place.
func (w *v16Walker) atValues() {
	if _, ok := w.rxMember("At"); !ok {
		return
	}
	replaceExprs(w.file, func(e ast.Expr) ast.Expr {
		s, ok := e.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != "Get" {
			return e
		}
		inner, ok := s.X.(*ast.CallExpr)
		if !ok || len(inner.Args) != 1 || inner.Ellipsis.IsValid() {
			return e
		}
		isel, ok := inner.Fun.(*ast.SelectorExpr)
		if !ok || isImportedPkgSelector(isel.X, w.nonPkg) {
			return e
		}
		ent, ok := w.handleEntry(isel.Sel.Name, 1, isel)
		if !ok {
			return e
		}
		at, _ := w.rxMember("At")
		before := formatASTExpr(w.fset, e)
		out := &ast.CallExpr{Fun: at, Args: []ast.Expr{&ast.SelectorExpr{X: isel.X, Sel: ast.NewIdent(ent.to)}, inner.Args[0]}}
		w.addEdit(e.Pos(), before, formatASTExpr(w.fset, out))
		return out
	})
}
