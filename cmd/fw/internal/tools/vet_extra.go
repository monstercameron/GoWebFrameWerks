package tools

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// checkBlockingInHandlers detects blocking calls (time.Sleep, channel receives,
// sync.WaitGroup.Wait, idb.Open/Get/Put/Delete, http.Get/Post) directly inside
// h.Click, h.Submit, and h.On* DOM event handler closures, excluding code inside
// nested `go` statements or `app.Go(...)` goroutine launchers.
func checkBlockingInHandlers(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	hAlias, hDot, hFound := importIdent(f, "h", true)
	if !hFound {
		return nil
	}

	appAlias, appDot, appFound := importIdent(f, "app", true)
	timeAlias, timeDot, timeFound := importIdent(f, "time", false)
	idbAlias, idbDot, idbFound := importIdent(f, "idb", true)
	httpAlias, httpDot, httpFound := importIdent(f, "net/http", false)
	syncAlias, syncDot, syncFound := importIdent(f, "sync", false)

	wgNames := collectWaitGroupNames(f, syncAlias, syncDot, syncFound)

	var diags []diag.Diagnostic
	scanned := make(map[*ast.FuncLit]bool)

	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if !isDOMEventHandlerCall(call, hAlias, hDot) {
			return true
		}
		for _, arg := range call.Args {
			fnLit, ok := arg.(*ast.FuncLit)
			if !ok || fnLit.Body == nil || scanned[fnLit] {
				continue
			}
			scanned[fnLit] = true
			inspectHandlerBody(
				fset,
				fnLit.Body,
				relPath,
				handlerCheckCtx{
					appAlias:  appAlias,
					appDot:    appDot,
					appFound:  appFound,
					timeAlias: timeAlias,
					timeDot:   timeDot,
					timeFound: timeFound,
					idbAlias:  idbAlias,
					idbDot:    idbDot,
					idbFound:  idbFound,
					httpAlias: httpAlias,
					httpDot:   httpDot,
					httpFound: httpFound,
					syncAlias: syncAlias,
					syncDot:   syncDot,
					syncFound: syncFound,
					wgNames:   wgNames,
				},
				&diags,
			)
		}
		return true
	})

	return diags
}

type handlerCheckCtx struct {
	appAlias  string
	appDot    bool
	appFound  bool
	timeAlias string
	timeDot   bool
	timeFound bool
	idbAlias  string
	idbDot    bool
	idbFound  bool
	httpAlias string
	httpDot   bool
	httpFound bool
	syncAlias string
	syncDot   bool
	syncFound bool
	wgNames   map[string]bool
}

func isDOMEventHandlerCall(call *ast.CallExpr, hAlias string, hDot bool) bool {
	fun := unwrapGenericFun(call.Fun)
	var name string
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if hAlias == "" {
			return false
		}
		id, ok := fn.X.(*ast.Ident)
		if !ok || id.Name != hAlias {
			return false
		}
		name = fn.Sel.Name
	case *ast.Ident:
		if !hDot {
			return false
		}
		name = fn.Name
	default:
		return false
	}
	if name == "Click" || name == "Submit" || name == "On" {
		return true
	}
	return strings.HasPrefix(name, "On") && name != "OnMount"
}

func unwrapGenericFun(expr ast.Expr) ast.Expr {
	switch ix := expr.(type) {
	case *ast.IndexExpr:
		return ix.X
	case *ast.IndexListExpr:
		return ix.X
	default:
		return expr
	}
}

func isNamedPkgCall(call *ast.CallExpr, alias string, dot, found bool, names ...string) (string, bool) {
	if !found {
		return "", false
	}
	fun := unwrapGenericFun(call.Fun)
	match := func(got string) bool {
		for _, want := range names {
			if got == want {
				return true
			}
		}
		return false
	}
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if alias == "" {
			return "", false
		}
		id, ok := fn.X.(*ast.Ident)
		if ok && id.Name == alias && match(fn.Sel.Name) {
			return fn.Sel.Name, true
		}
	case *ast.Ident:
		if dot && match(fn.Name) {
			return fn.Name, true
		}
	}
	return "", false
}

func isAppGoCall(call *ast.CallExpr, ctx handlerCheckCtx) bool {
	if _, ok := isNamedPkgCall(call, ctx.appAlias, ctx.appDot, ctx.appFound, "Go"); ok {
		return true
	}
	return isSelectorCall(call, "app", "Go")
}

func isDotGoCall(call *ast.CallExpr) bool {
	sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Go"
}

func isTimeAfterFuncCall(call *ast.CallExpr, ctx handlerCheckCtx) bool {
	_, ok := isNamedPkgCall(call, ctx.timeAlias, ctx.timeDot, ctx.timeFound, "AfterFunc")
	return ok
}

func isIDBTxCall(call *ast.CallExpr, ctx handlerCheckCtx) (string, bool) {
	if !ctx.idbFound {
		return "", false
	}
	sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if sel.Sel.Name == "ReadTx" || sel.Sel.Name == "WriteTx" {
		return sel.Sel.Name, true
	}
	return "", false
}

func isWaitGroupTypeExpr(expr ast.Expr, syncAlias string, syncDot, syncFound bool) bool {
	if !syncFound || expr == nil {
		return false
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && syncAlias != "" && id.Name == syncAlias && t.Sel.Name == "WaitGroup"
	case *ast.Ident:
		return syncDot && t.Name == "WaitGroup"
	default:
		return false
	}
}

func isWaitGroupValueExpr(expr ast.Expr, syncAlias string, syncDot, syncFound bool) bool {
	if !syncFound || expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return isWaitGroupValueExpr(e.X, syncAlias, syncDot, syncFound)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return isWaitGroupValueExpr(e.X, syncAlias, syncDot, syncFound)
		}
	case *ast.CompositeLit:
		return isWaitGroupTypeExpr(e.Type, syncAlias, syncDot, syncFound)
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && id.Name == "new" && len(e.Args) == 1 {
			return isWaitGroupTypeExpr(e.Args[0], syncAlias, syncDot, syncFound)
		}
	}
	return false
}

func collectWaitGroupNames(f *ast.File, syncAlias string, syncDot, syncFound bool) map[string]bool {
	names := make(map[string]bool)
	if !syncFound {
		return names
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ValueSpec:
			if isWaitGroupTypeExpr(node.Type, syncAlias, syncDot, syncFound) {
				for _, id := range node.Names {
					if id.Name != "_" {
						names[id.Name] = true
					}
				}
			}
			for i, val := range node.Values {
				if i < len(node.Names) && node.Names[i].Name != "_" && isWaitGroupValueExpr(val, syncAlias, syncDot, syncFound) {
					names[node.Names[i].Name] = true
				}
			}
		case *ast.Field:
			if isWaitGroupTypeExpr(node.Type, syncAlias, syncDot, syncFound) {
				for _, id := range node.Names {
					if id.Name != "_" {
						names[id.Name] = true
					}
				}
			}
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i < len(node.Lhs) && isWaitGroupValueExpr(rhs, syncAlias, syncDot, syncFound) {
					if id, ok := node.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
						names[id.Name] = true
					}
				}
			}
		}
		return true
	})
	return names
}

func isWaitGroupWaitCall(call *ast.CallExpr, ctx handlerCheckCtx) bool {
	if len(call.Args) != 0 {
		return false
	}
	sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Wait" {
		return false
	}
	if isWaitGroupValueExpr(sel.X, ctx.syncAlias, ctx.syncDot, ctx.syncFound) {
		return true
	}
	switch recv := sel.X.(type) {
	case *ast.Ident:
		return ctx.wgNames[recv.Name]
	case *ast.SelectorExpr:
		return ctx.wgNames[recv.Sel.Name]
	default:
		return false
	}
}

func inspectHandlerBody(fset *token.FileSet, body *ast.BlockStmt, relPath string, ctx handlerCheckCtx, diags *[]diag.Diagnostic) {
	emitBlocking := func(pos token.Pos, op string) {
		p := fset.Position(pos)
		*diags = append(*diags, diag.Diagnostic{
			Code:     "FW-VET-BLOCKING-HANDLER",
			Severity: "error",
			File:     relPath,
			Line:     p.Line,
			Col:      p.Column,
			Message:  fmt.Sprintf("blocking operation %s directly inside DOM event handler blocks the browser main thread", op),
			Hint:     "Move blocking I/O or waits into app.Go(ctx, func(ctx context.Context) { ... }) or a goroutine so DOM event handlers return immediately.",
			Docs:     "docs/error-codes.md#fw-vet-blocking-handler",
		})
	}

	// Track non-blocking select case receive statements (select with a default branch)
	// and function literals passed to async launchers (.Go(...), time.AfterFunc(...)).
	skippedNodes := make(map[ast.Node]bool)

	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if skippedNodes[n] {
			return false
		}

		switch node := n.(type) {
		case *ast.GoStmt:
			// Blocking calls inside a spawned goroutine do not block the event tick.
			return false

		case *ast.SelectStmt:
			if node.Body != nil {
				hasDefault := false
				for _, stmt := range node.Body.List {
					if cc, ok := stmt.(*ast.CommClause); ok && cc.Comm == nil {
						hasDefault = true
						break
					}
				}
				if hasDefault {
					for _, stmt := range node.Body.List {
						if cc, ok := stmt.(*ast.CommClause); ok && cc.Comm != nil {
							skippedNodes[cc.Comm] = true
						}
					}
				}
			}
			return true

		case *ast.UnaryExpr:
			if node.Op == token.ARROW {
				emitBlocking(node.Pos(), "channel receive (<-ch)")
			}
			return true

		case *ast.CallExpr:
			if isAppGoCall(node, ctx) || isDotGoCall(node) || isTimeAfterFuncCall(node, ctx) {
				// Async launchers run their function literal callbacks off the event tick.
				for _, arg := range node.Args {
					if fnLit, ok := arg.(*ast.FuncLit); ok {
						skippedNodes[fnLit] = true
					}
				}
				return true
			}
			if _, ok := isNamedPkgCall(node, ctx.timeAlias, ctx.timeDot, ctx.timeFound, "Sleep"); ok {
				emitBlocking(node.Pos(), "time.Sleep")
				return true
			}
			if isWaitGroupWaitCall(node, ctx) {
				emitBlocking(node.Pos(), "sync.WaitGroup.Wait")
				return true
			}
			if name, ok := isNamedPkgCall(node, ctx.idbAlias, ctx.idbDot, ctx.idbFound, "Open", "OpenWithFallback", "Get", "Put", "Delete"); ok {
				emitBlocking(node.Pos(), "idb."+name)
				return true
			}
			if name, ok := isIDBTxCall(node, ctx); ok {
				emitBlocking(node.Pos(), "idb."+name)
				return true
			}
			if name, ok := isNamedPkgCall(node, ctx.httpAlias, ctx.httpDot, ctx.httpFound, "Get", "Post", "PostForm", "Head"); ok {
				emitBlocking(node.Pos(), "http."+name)
				return true
			}
		}
		return true
	})
}

var rxReadableTypeNames = map[string]bool{
	"Signal":           true,
	"Memo":             true,
	"Read":             true,
	"Writable":         true,
	"Resource":         true,
	"Store":            true,
	"FieldSignal":      true,
	"KeyedFieldSignal": true,
	"KeyedList":        true,
}

func isRxTypeExpr(expr ast.Expr, rxAlias string, rxDot bool) bool {
	if expr == nil {
		return false
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	expr = unwrapGenericFun(expr)
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && rxAlias != "" && id.Name == rxAlias && rxReadableTypeNames[t.Sel.Name]
	case *ast.Ident:
		return rxDot && rxReadableTypeNames[t.Name]
	default:
		return false
	}
}

func isRxValueExpr(expr ast.Expr, rxAlias string, rxDot bool) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return isRxValueExpr(e.X, rxAlias, rxDot)
	case *ast.CallExpr:
		_, ok := isNamedPkgCall(e, rxAlias, rxDot, true,
			"New", "NewEqual", "NewSignal",
			"NewMemo", "NewMemoEqual",
			"NewResource", "NewResourceSource",
			"NewStore", "NewStoreEqual",
			"NewKeyedList", "NewKeyedListEqual",
			"Const",
		)
		return ok
	default:
		return false
	}
}

func collectRxReceiverNames(f *ast.File, rxAlias string, rxDot bool) (vars map[string]bool, fields map[string]bool) {
	vars = make(map[string]bool)
	fields = make(map[string]bool)
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.StructType:
			if node.Fields != nil {
				for _, field := range node.Fields.List {
					if isRxTypeExpr(field.Type, rxAlias, rxDot) {
						for _, id := range field.Names {
							if id.Name != "_" {
								fields[id.Name] = true
							}
						}
					}
				}
			}
		case *ast.FuncType:
			if node.Params != nil {
				for _, field := range node.Params.List {
					if isRxTypeExpr(field.Type, rxAlias, rxDot) {
						for _, id := range field.Names {
							if id.Name != "_" {
								vars[id.Name] = true
							}
						}
					}
				}
			}
		case *ast.ValueSpec:
			if isRxTypeExpr(node.Type, rxAlias, rxDot) {
				for _, id := range node.Names {
					if id.Name != "_" {
						vars[id.Name] = true
					}
				}
			}
			for i, val := range node.Values {
				if i < len(node.Names) && node.Names[i].Name != "_" && isRxValueExpr(val, rxAlias, rxDot) {
					vars[node.Names[i].Name] = true
				}
			}
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i < len(node.Lhs) && isRxValueExpr(rhs, rxAlias, rxDot) {
					if id, ok := node.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
						vars[id.Name] = true
					}
				}
			}
		}
		return true
	})
	return vars, fields
}

func isProvenRxReceiver(recv ast.Expr, rxAlias string, rxDot bool, rxVars, rxFields map[string]bool) bool {
	if isRxValueExpr(recv, rxAlias, rxDot) {
		return true
	}
	switch r := recv.(type) {
	case *ast.ParenExpr:
		return isProvenRxReceiver(r.X, rxAlias, rxDot, rxVars, rxFields)
	case *ast.Ident:
		return rxVars[r.Name]
	case *ast.SelectorExpr:
		return rxFields[r.Sel.Name]
	default:
		return false
	}
}

// isRxPkgRef reports whether expr is the rx package identifier itself, which
// makes a call such as rx.UseResourceTracked(nil, r) a provable rx call.
func isRxPkgRef(expr ast.Expr, rxAlias string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && rxAlias != "" && id.Name == rxAlias
}

// takesTrackFirst reports whether an rx method or function named name takes a
// *rx.Track as its first parameter. The set mirrors the rx read API; a test in
// vet_extra_test.go re-derives it from the rx sources so a new tracked read
// cannot silently fall out of the check.
func takesTrackFirst(name string) bool {
	switch name {
	case "Get", "Data", "State", "IsLoading", "Err", "IsPending", "PendingCount",
		"IsReady", "Result", "IsPendingInitial", "Status", "SavedAt", "Now",
		"OrderVersion", "ContentVersion", "All", "Len", "At", "IndexOf", "Keys",
		"RowsSnapshot", "RowsRangeSnapshot", "CanRedo", "CanUndo", "IsDirty", "IsSelected",
		"UseResourceTracked":
		return true
	default:
		return false
	}
}

// checkGetNilMisuse detects calls that pass a nil *rx.Track as the first
// argument of a tracked rx read, such as `.Get(nil)`, `list.At(nil, i)` or
// `list.Len(nil)`, in files importing
// github.com/monstercameron/GoWebFrameWerks/rx. A nil track panics in
// development builds and reads without tracking in production, so the view
// silently stops updating. Calls whose receiver cannot be syntactically proven
// to be an rx type are reported as warnings.
func checkGetNilMisuse(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	return checkGetNilMisuseTyped(fset, f, relPath, nil)
}

// checkGetNilMisuseTyped is checkGetNilMisuse with type information: a call
// whose target the type checker resolves is an error when it belongs to the rx
// package and is ignored otherwise, whether or not the file imports rx. Calls
// vt does not cover keep the syntactic check.
func checkGetNilMisuseTyped(fset *token.FileSet, f *ast.File, relPath string, vt *vetTypes) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	rxAlias, rxDot, rxFound := importIdent(f, "github.com/monstercameron/GoWebFrameWerks/rx", false)
	rxVars, rxFields := collectRxReceiverNames(f, rxAlias, rxDot)

	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 1 {
			return true
		}
		arg0, ok := call.Args[0].(*ast.Ident)
		if !ok || arg0.Name != "nil" {
			return true
		}
		sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
		if !ok || !takesTrackFirst(sel.Sel.Name) {
			return true
		}
		severity := "warning"
		if isRx, known := vt.rxCall(sel); known {
			if !isRx {
				return true
			}
			severity = "error"
		} else if rxFound && (isProvenRxReceiver(sel.X, rxAlias, rxDot, rxVars, rxFields) || isRxPkgRef(sel.X, rxAlias)) {
			severity = "error"
		}
		pos := fset.Position(call.Pos())
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-VET-GET-NIL",
			Severity: severity,
			File:     relPath,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  "calling ." + sel.Sel.Name + "(nil) passes a nil *rx.Track; use .Peek() or .Get(rx.Untracked()) instead",
			Hint:     "Replace .Get(nil) with .Peek() for untracked reads, or pass a valid *rx.Track / rx.Untracked().",
			Docs:     "docs/error-codes.md#fw-vet-get-nil",
		})
		return true
	})
	return diags
}
