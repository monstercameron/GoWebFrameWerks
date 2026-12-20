package tools

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
	"strings"
)

// updateV16Rule is the single rule code for every v1.6.0 rename edit and advisory.
const updateV16Rule = "FW-UPDATE-V16-NAMES"

const (
	fwRouterPkgPath   = fwModulePath + "/router"
	fwRPCPkgPath      = fwModulePath + "/rpc"
	fwValidatePkgPath = fwModulePath + "/validate"
	fwAnimPkgPath     = fwModulePath + "/anim"
	fwParallelPkgPath = fwModulePath + "/parallel"
	fwVirtualPkgPath  = fwModulePath + "/virtual"
)

// updateV16Renames maps package-level functions removed in v1.6.0 to their
// replacements. Argument lists keep the same shape.
var updateV16Renames = map[string]map[string]string{
	fwHPkgPath: {
		"BindText":         "Text",
		"BindInt":          "TextInt",
		"Show":             "If",
		"BindValueTo":      "BindValue",
		"BindCheckedTo":    "BindChecked",
		"BindSelectTo":     "BindSelect",
		"BindIntValueTo":   "BindIntValue",
		"BindFloatValueTo": "BindFloatValue",
		"BindValueToWith":  "BindValueFnWith",
		"Each":             "ForValues",
	},
	fwRxPkgPath: {
		"MapGetter": "View",
		"IsPending": "TransitionPending",
	},
	fwRouterPkgPath: {
		"IsActive": "Active",
	},
}

// updateV16GetArg lists package-level functions whose first argument changed
// from a signal to its Get method value.
var updateV16GetArg = []struct {
	pkg, old, new string
	argc          int
}{
	{fwHPkgPath, "TextOf", "Text", 1},
	{fwHPkgPath, "IntOf", "TextInt", 1},
	{fwHPkgPath, "ShowSignal", "If", 2},
	{fwHPkgPath, "KeySignal", "Key", 2},
	{fwRxPkgPath, "MapRead", "View", 2},
}

// updateV16A11yMethods are a11y part methods whose names are distinctive enough to rewrite.
// They are only rewritten in files that import the a11y package.
var updateV16A11yMethods = map[string]struct {
	new   string
	argcs []int
}{
	"TriggerItem":    {"Trigger", []int{0, 1}},
	"PanelItem":      {"Panel", []int{1}},
	"ChipAttrs":      {"Chip", []int{1}},
	"RemoveBtnAttrs": {"RemoveButton", []int{1}},
	"CellItem":       {"Cell", []int{1}},
	"DialogItem":     {"Dialog", []int{0}},
	"GridItem":       {"Grid", []int{0}},
	"RowItem":        {"Row", []int{1}},
	"StepItem":       {"Step", []int{1}},
	"RegionItem":     {"Region", []int{0}},
	"ToastItemAttrs": {"Toast", []int{1}},
	"OpenPopup":      {"Show", []int{0}},
}

// v16Shape describes the argument shape an advisory requires.
type v16Shape int

const (
	v16ShapeNone       v16Shape = iota // zero arguments; the suggestion gains a leading t
	v16ShapeIdent                      // one identifier argument, kept as is
	v16ShapeAnyOne                     // one argument, kept as is
	v16ShapePrepend                    // one argument; the suggestion prepends t
	v16ShapeIsT                        // (t, k): first argument is an identifier
	v16ShapeSwap                       // (id, t): second argument is an identifier; the suggestion is (t, id)
	v16ShapeNoneNoArgs                 // zero arguments, suggestion keeps zero arguments
	v16ShapeAnyTwo                     // two arguments, kept as is
)

type v16Advisory struct {
	name      string
	shape     v16Shape
	to        string
	pkgs      []string // the call is only reported when the file imports one of these
	recvHints []string // when set, the receiver name must contain one of these (lowercase)
	note      string
}

var updateV16Advisories = []v16Advisory{
	{name: "Is", shape: v16ShapeIsT, to: "IsSelected", pkgs: []string{fwRxPkgPath}},
	{name: "Peek", shape: v16ShapeIdent, to: "PeekSelected", pkgs: []string{fwRxPkgPath}},
	{name: "Get", shape: v16ShapeNoneNoArgs, to: "Peek", pkgs: []string{fwRxPkgPath}, recvHints: []string{"hist"}},
	{name: "Loading", shape: v16ShapeIdent, to: "IsLoading", pkgs: []string{fwRxPkgPath, fwRPCPkgPath}},
	{name: "Pending", shape: v16ShapeIdent, to: "IsPending", pkgs: []string{fwRxPkgPath, fwRPCPkgPath}},
	{name: "PendingInitial", shape: v16ShapeIdent, to: "IsPendingInitial", pkgs: []string{fwRxPkgPath}},
	{name: "Ready", shape: v16ShapeIdent, to: "IsReady", pkgs: []string{fwRxPkgPath, fwRPCPkgPath}, note: "Resource.Ready(t) still returns (T, bool) and stays as is"},
	{name: "Value", shape: v16ShapeIdent, to: "Get", pkgs: []string{fwRxPkgPath}, note: "on an Action write .Data(t) instead"},
	{name: "Dirty", shape: v16ShapeNone, to: "IsDirty", pkgs: []string{fwRxPkgPath, fwValidatePkgPath}},
	{name: "IsPending", shape: v16ShapeNone, to: "IsPending", pkgs: []string{fwRxPkgPath}},
	{name: "Submitted", shape: v16ShapeIdent, to: "IsSubmitted", pkgs: []string{fwRPCPkgPath}},
	{name: "Connected", shape: v16ShapeIdent, to: "IsConnected", pkgs: []string{fwRPCPkgPath}},
	{name: "HasMore", shape: v16ShapeNone, to: "HasMore", pkgs: []string{fwRPCPkgPath}},
	{name: "Loading", shape: v16ShapeNone, to: "IsLoading", pkgs: []string{fwRPCPkgPath, fwI18nPkgPath}},
	{name: "LoadingMore", shape: v16ShapeNone, to: "IsLoadingMore", pkgs: []string{fwRPCPkgPath}},
	{name: "Error", shape: v16ShapeNone, to: "Err", pkgs: []string{fwRPCPkgPath}, recvHints: []string{"page", "pq"}},
	{name: "Navigating", shape: v16ShapeIdent, to: "IsNavigating", pkgs: []string{fwRouterPkgPath}},
	{name: "Completed", shape: v16ShapeSwap, to: "IsCompleted", pkgs: []string{fwA11yPkgPath}},
	{name: "Expanded", shape: v16ShapeSwap, to: "IsExpanded", pkgs: []string{fwA11yPkgPath}},
	{name: "Selected", shape: v16ShapeSwap, to: "IsSelected", pkgs: []string{fwA11yPkgPath}},
	{name: "AnyOpen", shape: v16ShapeIdent, to: "IsAnyOpen", pkgs: []string{fwA11yPkgPath}},
	{name: "Open", shape: v16ShapeNone, to: "IsOpen", pkgs: []string{fwA11yPkgPath}},
	{name: "IsOpen", shape: v16ShapePrepend, to: "IsExpanded", pkgs: []string{fwA11yPkgPath}},
	{name: "Open", shape: v16ShapeAnyOne, to: "Expand", pkgs: []string{fwA11yPkgPath}},
	{name: "Close", shape: v16ShapeAnyOne, to: "Collapse", pkgs: []string{fwA11yPkgPath}},
	{name: "Hide", shape: v16ShapeNoneNoArgs, to: "Close", pkgs: []string{fwA11yPkgPath}},
	{name: "MenuItem", shape: v16ShapeNoneNoArgs, to: "List", pkgs: []string{fwA11yPkgPath}},
	{name: "ListItem", shape: v16ShapeNoneNoArgs, to: "List", pkgs: []string{fwA11yPkgPath}},
	{name: "Settled", shape: v16ShapeIdent, to: "IsSettled", pkgs: []string{fwAnimPkgPath}},
	{name: "Settled", shape: v16ShapeNone, to: "IsSettled", pkgs: []string{fwAnimPkgPath}},
	{name: "Dragging", shape: v16ShapeNone, to: "IsDragging", pkgs: []string{fwAnimPkgPath}},
	{name: "Valid", shape: v16ShapeIdent, to: "IsValid", pkgs: []string{fwValidatePkgPath}},
	{name: "Valid", shape: v16ShapeNone, to: "IsValid", pkgs: []string{fwValidatePkgPath}},
	{name: "Validating", shape: v16ShapePrepend, to: "IsValidating", pkgs: []string{fwValidatePkgPath}},
	{name: "AnyValidating", shape: v16ShapeNone, to: "IsAnyValidating", pkgs: []string{fwValidatePkgPath}},
	{name: "Submitting", shape: v16ShapeNone, to: "IsSubmitting", pkgs: []string{fwValidatePkgPath}},
	{name: "FallbackSignal", shape: v16ShapeNone, to: "IsFallback", pkgs: []string{fwParallelPkgPath}},
	{name: "SortDesc", shape: v16ShapeNone, to: "IsSortDesc", pkgs: []string{fwVirtualPkgPath}},

	// Second pass: names shared with unrelated methods, reported only.
	{name: "Peek", shape: v16ShapeNoneNoArgs, to: "PeekData", pkgs: []string{fwRxPkgPath}, recvHints: []string{"res"}, note: "Resource.Peek() returned (T, bool) and now returns T; PeekData() keeps the old pair"},
	{name: "Get", shape: v16ShapeAnyOne, to: "Result", pkgs: []string{fwRxPkgPath}, recvHints: []string{"async"}, note: "AsyncMemo.Get(t) returned (val, ready, err) and is now Result(t); Get(t) returns the value alone"},
	{name: "Set", shape: v16ShapeAnyTwo, to: "SetAt", pkgs: []string{fwRxPkgPath}, recvHints: []string{"list"}},
	{name: "Value", shape: v16ShapeNone, to: "Value", pkgs: []string{fwA11yPkgPath, fwValidatePkgPath}, note: "on a validate field the field is itself the rx.Writable[string] (h.BindValue(field)) and Value() is gone"},
	{name: "Selected", shape: v16ShapeNone, to: "Selected", pkgs: []string{fwA11yPkgPath, fwVirtualPkgPath}},
	{name: "Active", shape: v16ShapeNone, to: "ActiveIndex", pkgs: []string{fwA11yPkgPath}, note: "the writable signal is ActiveIndexSignal()"},
	{name: "Focused", shape: v16ShapeNone, to: "FocusedIndex", pkgs: []string{fwA11yPkgPath}, note: "tree.Focused() is now FocusedID(t) and datePicker.Focused() keeps its name with the track"},
	{name: "Items", shape: v16ShapeNone, to: "Items", pkgs: []string{fwA11yPkgPath, fwValidatePkgPath}, recvHints: []string{"toast", "arr"}},
	{name: "Len", shape: v16ShapeNone, to: "Len", pkgs: []string{fwValidatePkgPath}, recvHints: []string{"arr"}},
	{name: "Errors", shape: v16ShapeNone, to: "Errors", pkgs: []string{fwValidatePkgPath}, recvHints: []string{"arr"}},
	{name: "State", shape: v16ShapeNone, to: "State", pkgs: []string{fwVirtualPkgPath}, recvHints: []string{"sort"}},
	{name: "Error", shape: v16ShapeNone, to: "Err", pkgs: []string{fwValidatePkgPath, fwI18nPkgPath}, recvHints: []string{"field", "lazy", "bound", "input", "form"}},
	{name: "Touched", shape: v16ShapeNone, to: "IsTouched", pkgs: []string{fwValidatePkgPath}},
	{name: "Locale", shape: v16ShapeNone, to: "Locale", pkgs: []string{fwI18nPkgPath}, recvHints: []string{"lazy"}},
	{name: "Loaded", shape: v16ShapeAnyOne, to: "IsLoaded", pkgs: []string{fwI18nPkgPath}},
	{name: "Attrs", shape: v16ShapeNoneNoArgs, to: "Form", pkgs: []string{fwRPCPkgPath}, recvHints: []string{"form"}},
}

// v16Pkg resolves members of one imported framework package.
type v16Pkg struct {
	aliases map[string]bool
	dot     bool
	path    string       // import path of the package; empty when not tracked
	ut      *updateTypes // resolves qualifiers when the file has type information
}

// member reports the package member that e names: pkg.Name through an import
// alias, or a bare Name through a dot import. With type information the
// qualifier must resolve to the package itself, so a package-level variable of
// another file that shares the alias name is not taken for it. Without it,
// locals shadowing the package name (Obj != nil) are not package references.
func (p v16Pkg) member(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		if !ok || !p.aliases[id.Name] {
			return "", false
		}
		if got, known := p.ut.qualifierPkg(id); known && p.path != "" {
			return x.Sel.Name, got == p.path
		}
		if id.Obj == nil {
			return x.Sel.Name, true
		}
	case *ast.Ident:
		if !p.dot {
			return "", false
		}
		if p.ut != nil && p.ut.info != nil && p.path != "" {
			if obj := p.ut.info.Uses[x]; obj != nil {
				return x.Name, obj.Pkg() != nil && obj.Pkg().Path() == p.path
			}
		}
		if x.Obj == nil {
			return x.Name, true
		}
	}
	return "", false
}

func setV16Member(e ast.Expr, name string) {
	switch x := e.(type) {
	case *ast.SelectorExpr:
		x.Sel.Name = name
	case *ast.Ident:
		x.Name = name
	}
}

// v16Walker applies the v1.6.0 rename rules to one file.
type v16Walker struct {
	fset      *token.FileSet
	file      *ast.File
	relFile   string
	dryRun    bool
	pkgs      map[string]v16Pkg
	imports   map[string]bool
	nonPkg    map[string]bool
	handled   map[ast.Expr]bool
	callFuns  map[ast.Expr]bool
	skipCalls map[*ast.CallExpr]bool
	getters   map[*ast.Object]bool // variables that now hold an rx.Getter instead of a handle
	assigned  map[*ast.CallExpr]bool
	edits     []UpdateEdit
	hints     []UpdateHint
	prunePath bool
	ut        *updateTypes
}

// applyUpdateV16Names rewrites or reports the exported names renamed in v1.6.0.
func applyUpdateV16Names(fset *token.FileSet, f *ast.File, relFile string, dryRun bool, ut *updateTypes) ([]UpdateEdit, []UpdateHint) {
	w := &v16Walker{
		fset:    fset,
		file:    f,
		relFile: relFile,
		dryRun:  dryRun,
		ut:      ut,
		pkgs:    make(map[string]v16Pkg),
		imports: make(map[string]bool),
		nonPkg:  collectNonDotImportAliases(f),
		handled: make(map[ast.Expr]bool),

		callFuns:  make(map[ast.Expr]bool),
		skipCalls: make(map[*ast.CallExpr]bool),
		getters:   make(map[*ast.Object]bool),
		assigned:  make(map[*ast.CallExpr]bool),
	}
	paths := []string{fwHPkgPath, fwRxPkgPath, fwRouterPkgPath, fwRPCPkgPath, fwAppPkgPath, fwVirtualPkgPath, fwI18nPkgPath, fwAnimPkgPath, fwIDBPkgPath, fwObserversPkgPath, fwDevicePkgPath, fwPWAPkgPath}
	for p := range updateV16Renames {
		paths = append(paths, p)
	}
	for _, p := range paths {
		aliases, dot := importIdents(f, p, false)
		w.pkgs[p] = v16Pkg{aliases: aliases, dot: dot, path: p, ut: ut}
	}
	for _, imp := range f.Imports {
		w.imports[strings.Trim(imp.Path.Value, `"`)] = true
	}
	w.atValues()
	w.a11yAttrs()
	w.getterValues()
	w.findGetterVars()
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.CallExpr:
			w.call(x)
		case *ast.SelectorExpr:
			w.selector(x)
		case *ast.FuncDecl:
			w.implementation(x)
		case *ast.TypeAssertExpr:
			w.localeAssert(x)
		}
		return true
	})
	w.dropGetterGets()
	if w.prunePath {
		aliases, _ := importIdents(f, fwRouterPkgPath, false)
		pruneUnusedImportAlias(f, fwRouterPkgPath, aliases)
	}
	return w.edits, w.hints
}

func (w *v16Walker) line(pos token.Pos) int { return w.fset.Position(pos).Line }

func (w *v16Walker) addEdit(pos token.Pos, before, after string) {
	w.edits = append(w.edits, UpdateEdit{
		File:    w.relFile,
		Line:    w.line(pos),
		Rule:    updateV16Rule,
		Before:  before,
		After:   after,
		Applied: !w.dryRun,
	})
}

func (w *v16Walker) addHint(pos token.Pos, symbol, repl, msg string) {
	w.hints = append(w.hints, UpdateHint{
		File:        w.relFile,
		Line:        w.line(pos),
		Rule:        updateV16Rule,
		Symbol:      symbol,
		Replacement: repl,
		Message:     msg,
	})
}

// selector renames package-qualified function names, as calls or as values,
// and reports get-argument functions that are used as values.
func (w *v16Walker) selector(x *ast.SelectorExpr) {
	if w.handled[x] {
		return
	}
	w.getValue(x)
	for path, table := range updateV16Renames {
		name, ok := w.pkgs[path].member(x)
		if !ok {
			continue
		}
		if repl, hit := table[name]; hit {
			before := formatASTExpr(w.fset, x)
			setV16Member(x, repl)
			w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
			return
		}
	}
	for _, spec := range updateV16GetArg {
		if name, ok := w.pkgs[spec.pkg].member(x); ok && name == spec.old {
			w.addHint(x.Pos(), spec.old, spec.new, fmt.Sprintf("%s changed in v1.6.0 and is used here as a function value; replace it with %s and pass the signal's Get method value as the first argument.", formatASTExpr(w.fset, x), spec.new))
			return
		}
	}
}

func (w *v16Walker) call(x *ast.CallExpr) {
	fun := unwrapGenericFun(x.Fun)
	w.callFuns[x.Fun] = true
	if w.getterCall(x) || w.getterResultCall(x) {
		return
	}
	if id, ok := fun.(*ast.Ident); ok {
		// Dot-imported names are only rewritten in call position, where a
		// struct field or composite-literal key cannot be mistaken for them.
		for path, table := range updateV16Renames {
			if name, ok := w.pkgs[path].member(id); ok {
				if repl, hit := table[name]; hit {
					before := formatASTExpr(w.fset, x)
					id.Name = repl
					w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
					return
				}
			}
		}
	}
	if w.packageCall(x, fun) {
		return
	}
	w.methodCall(x, fun)
}

// packageCall handles package-qualified calls whose arguments change shape.
func (w *v16Walker) packageCall(x *ast.CallExpr, fun ast.Expr) bool {
	for _, spec := range updateV16GetArg {
		if name, ok := w.pkgs[spec.pkg].member(fun); ok && name == spec.old {
			w.getArgCall(x, fun, spec.old, spec.new, spec.argc)
			return true
		}
	}
	if name, ok := w.pkgs[fwHPkgPath].member(fun); ok && (name == "TextMap" || name == "FieldText") {
		w.viewCall(x, fun, name)
		return true
	}
	if name, ok := w.pkgs[fwRouterPkgPath].member(fun); ok && name == "LastNavTiming" {
		w.navTimingCall(x, fun)
		return true
	}
	return w.pass2Package(x, fun)
}

func (w *v16Walker) shapeOK(x *ast.CallExpr, fun ast.Expr, argc int, symbol, repl string) bool {
	w.handled[fun] = true
	call := formatASTExpr(w.fset, x)
	switch {
	case x.Ellipsis.IsValid() || len(x.Args) != argc:
		w.addHint(x.Pos(), symbol, repl, fmt.Sprintf("%s does not have the %d-argument shape of the removed API; rewrite it to %s by hand.", call, argc, repl))
	case isNilIdent(x.Args[0]):
		w.addHint(x.Pos(), symbol, repl, fmt.Sprintf("%s passes a literal nil source; rewrite it to %s by hand.", call, repl))
	case fun != x.Fun:
		w.addHint(x.Pos(), symbol, repl, fmt.Sprintf("%s has explicit type arguments; rewrite it to %s and re-check them.", call, repl))
	default:
		return true
	}
	return false
}

func (w *v16Walker) getArgCall(x *ast.CallExpr, fun ast.Expr, oldName, newName string, argc int) {
	if !w.shapeOK(x, fun, argc, oldName, newName) {
		return
	}
	arg := x.Args[0]
	m, tracked := w.trackedErrorValue(arg)
	if !tracked {
		// Appending .Get is only right when the argument has one; otherwise
		// the rewrite would not compile, so leave the call for the author.
		if has, known := w.hasGetter(arg); known && !has {
			w.addHint(x.Pos(), oldName, newName, fmt.Sprintf("%s passes a value with no Get method; %s takes a signal or a getter, so rewrite the argument by hand.", formatASTExpr(w.fset, x), newName))
			return
		}
	}
	before := formatASTExpr(w.fset, x)
	setV16Member(fun, newName)
	if tracked {
		x.Args[0] = m
	} else {
		x.Args[0] = v16Get(arg)
	}
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
}

// trackedErrorValue returns the method value X.Error for a zero-argument
// X.Error() call in a file that imports validate. On validate fields Error(t)
// is itself the tracked read, so the method value is the getter; appending
// .Get would not compile.
func (w *v16Walker) trackedErrorValue(e ast.Expr) (ast.Expr, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 || call.Ellipsis.IsValid() {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Error" || !w.frameworkCall(sel, []string{fwValidatePkgPath}) {
		return nil, false
	}
	return sel, true
}

// viewCall rewrites h.TextMap / h.FieldText (src, fn) to h.Text(rx.View(src.Get, fn)).
func (w *v16Walker) viewCall(x *ast.CallExpr, fun ast.Expr, oldName string) {
	repl := "Text(rx.View(src.Get, fn))"
	if !w.shapeOK(x, fun, 2, oldName, repl) {
		return
	}
	rx := w.pkgs[fwRxPkgPath]
	var viewFun ast.Expr
	switch {
	case len(rx.aliases) > 0:
		names := make([]string, 0, len(rx.aliases))
		for a := range rx.aliases {
			names = append(names, a)
		}
		sort.Strings(names)
		viewFun = &ast.SelectorExpr{X: ast.NewIdent(names[0]), Sel: ast.NewIdent("View")}
	case rx.dot:
		viewFun = ast.NewIdent("View")
	default:
		w.addHint(x.Pos(), oldName, repl, fmt.Sprintf("%s is removed; write Text(rx.View(src.Get, fn)) (add an import of %q) with the same two arguments.", formatASTExpr(w.fset, x), fwRxPkgPath))
		return
	}
	before := formatASTExpr(w.fset, x)
	setV16Member(fun, "Text")
	x.Args = []ast.Expr{&ast.CallExpr{Fun: viewFun, Args: []ast.Expr{v16Get(x.Args[0]), x.Args[1]}}}
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
}

// navTimingCall rewrites router.LastNavTiming(rc, t) to rc.NavTiming(t).
func (w *v16Walker) navTimingCall(x *ast.CallExpr, fun ast.Expr) {
	if !w.shapeOK(x, fun, 2, "LastNavTiming", "rc.NavTiming(t)") {
		return
	}
	before := formatASTExpr(w.fset, x)
	x.Fun = &ast.SelectorExpr{X: v16Operand(x.Args[0]), Sel: ast.NewIdent("NavTiming")}
	x.Args = x.Args[1:]
	w.prunePath = true
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
}

// methodCall rewrites methods that are unambiguous by name and shape, and
// reports the ambiguous ones without changing them.
func (w *v16Walker) methodCall(x *ast.CallExpr, fun ast.Expr) {
	if w.fwexpMap(x, fun) || w.pass2Method(x, fun) {
		return
	}
	if inner, ok := x.Fun.(*ast.CallExpr); ok && len(inner.Args) == 0 && len(x.Args) == 1 && !x.Ellipsis.IsValid() {
		// hist.CanUndo()(t) -> hist.CanUndo(t)
		if sel, ok := inner.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "CanUndo" || sel.Sel.Name == "CanRedo") && !isImportedPkgSelector(sel.X, w.nonPkg) && w.untypedOrIn(sel, fwRxPkgPath) {
			before := formatASTExpr(w.fset, x)
			x.Fun = sel
			w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
		}
		return
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(sel.X, w.nonPkg) || x.Ellipsis.IsValid() {
		return
	}
	name := sel.Sel.Name

	if (name == "HasUndo" || name == "HasRedo") && len(x.Args) == 1 && w.trackArg(x.Args[0]) && w.frameworkCall(sel, []string{fwRxPkgPath}) {
		before := formatASTExpr(w.fset, x)
		sel.Sel.Name = "CanUndo"
		if name == "HasRedo" {
			sel.Sel.Name = "CanRedo"
		}
		w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
		return
	}

	if spec, hit := updateV16A11yMethods[name]; hit && w.frameworkCall(sel, []string{fwA11yPkgPath}) {
		for _, n := range spec.argcs {
			if len(x.Args) == n {
				before := formatASTExpr(w.fset, x)
				sel.Sel.Name = spec.new
				w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
				return
			}
		}
		return
	}

	for _, adv := range updateV16Advisories {
		if adv.name != name || !w.advisoryApplies(adv, sel, x.Args) {
			continue
		}
		repl := w.suggest(adv, sel, x.Args)
		msg := fmt.Sprintf("v1.6.0 renamed this method on some types; if the receiver is one of them, write %s (check the receiver type).", repl)
		if adv.note != "" {
			msg += " Note: " + adv.note + "."
		}
		w.addHint(x.Pos(), "."+name, repl, msg)
		return
	}
}

// trackArg reports whether e is an identifier or rx.Untracked(), the two
// argument forms the HasUndo/HasRedo rewrite accepts.
func (w *v16Walker) trackArg(e ast.Expr) bool {
	switch a := e.(type) {
	case *ast.Ident:
		return a.Name != "nil"
	case *ast.CallExpr:
		if len(a.Args) != 0 {
			return false
		}
		name, ok := w.pkgs[fwRxPkgPath].member(a.Fun)
		return ok && name == "Untracked"
	}
	return false
}

func (w *v16Walker) advisoryApplies(adv v16Advisory, sel *ast.SelectorExpr, args []ast.Expr) bool {
	if !w.frameworkCall(sel, adv.pkgs) {
		return false
	}
	if len(adv.recvHints) > 0 {
		recv := strings.ToLower(v16RecvName(sel.X))
		hit := false
		for _, h := range adv.recvHints {
			if strings.Contains(recv, h) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	switch adv.shape {
	case v16ShapeNone, v16ShapeNoneNoArgs:
		return len(args) == 0
	case v16ShapeIdent:
		return len(args) == 1 && isPlainIdent(args[0])
	case v16ShapeAnyOne, v16ShapePrepend:
		return len(args) == 1
	case v16ShapeAnyTwo:
		return len(args) == 2
	case v16ShapeIsT:
		return len(args) == 2 && isPlainIdent(args[0])
	case v16ShapeSwap:
		return len(args) == 2 && isPlainIdent(args[1])
	}
	return false
}

func (w *v16Walker) suggest(adv v16Advisory, sel *ast.SelectorExpr, args []ast.Expr) string {
	texts := make([]string, len(args))
	for i, a := range args {
		texts[i] = formatASTExpr(w.fset, a)
	}
	switch adv.shape {
	case v16ShapeNone:
		texts = []string{"t"}
	case v16ShapePrepend:
		texts = append([]string{"t"}, texts...)
	case v16ShapeSwap:
		texts[0], texts[1] = texts[1], texts[0]
	}
	return formatASTExpr(w.fset, sel.X) + "." + adv.to + "(" + strings.Join(texts, ", ") + ")"
}

func isNilIdent(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "nil"
}

func isPlainIdent(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name != "nil" && id.Name != "_"
}

func v16RecvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

// v16Operand parenthesizes e when it is not safe as a selector operand.
func v16Operand(e ast.Expr) ast.Expr {
	switch e.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.ParenExpr:
		return e
	}
	return &ast.ParenExpr{X: e}
}

// v16Get returns the method value e.Get.
func v16Get(e ast.Expr) ast.Expr {
	return &ast.SelectorExpr{X: v16Operand(e), Sel: ast.NewIdent("Get")}
}
