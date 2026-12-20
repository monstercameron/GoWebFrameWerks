package devserver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
)

// HotPatchKind classifies an in-place DOM/CSS hot-patch operation that can be
// applied in the browser without relinking Wasm or reloading the page.
type HotPatchKind string

const (
	PatchCSSVar  HotPatchKind = "css-var"
	PatchCSSRule HotPatchKind = "css-rule"
	PatchText    HotPatchKind = "text"
	PatchAttr    HotPatchKind = "attr"
)

// HotPatchOp describes a single atomic in-place DOM or CSS patch operation.
type HotPatchOp struct {
	Kind     HotPatchKind `json:"kind"`
	Selector string       `json:"selector,omitempty"`
	Key      string       `json:"key,omitempty"`
	Value    string       `json:"value"`
}

// HotPatchPayload is the WebSocket message broadcast to dev browser tabs for
// sub-50ms in-place template/text/CSS-token patching.
type HotPatchPayload struct {
	Type     string       `json:"type"`
	Revision int          `json:"revision"`
	Ops      []HotPatchOp `json:"ops"`
}

// NewHotPatchPayload constructs a HotPatchPayload with Type set to "hot-patch".
func NewHotPatchPayload(revision int, ops []HotPatchOp) HotPatchPayload {
	return HotPatchPayload{
		Type:     "hot-patch",
		Revision: revision,
		Ops:      ops,
	}
}

// DiffHotPatches compares two versions of a Go source file using go/parser and
// go/ast. When the ONLY changes between prevSource and nextSource are string
// literal values inside css.Token(...), css.Var(...), CSS :root custom-property
// blocks, h.T("..."), h.Text("..."), or tw.Class("..."), it returns the exact
// patch ops and canHotPatch=true.
//
// Any structural, logic, type, import, signature, or unrecognized literal change
// conservatively returns (nil, false) so `fw dev` falls back to a Wasm rebuild.
func DiffHotPatches(prevSource, nextSource string) ([]HotPatchOp, bool) {
	fsetPrev := token.NewFileSet()
	prevFile, err := parser.ParseFile(fsetPrev, "prev.go", prevSource, 0)
	if err != nil {
		return nil, false
	}
	fsetNext := token.NewFileSet()
	nextFile, err := parser.ParseFile(fsetNext, "next.go", nextSource, 0)
	if err != nil {
		return nil, false
	}

	d := &astHotPatchDiffer{}
	if !d.compareNode(prevFile, nextFile) {
		return nil, false
	}
	return d.ops, true
}

type astHotPatchDiffer struct {
	ops []HotPatchOp
}

func (d *astHotPatchDiffer) compareNode(prev, next ast.Node) bool {
	if isNilAST(prev) && isNilAST(next) {
		return true
	}
	if isNilAST(prev) || isNilAST(next) {
		return false
	}
	if reflect.TypeOf(prev) != reflect.TypeOf(next) {
		return false
	}

	// Special-case approved call expressions before recursing generically.
	if pCall, ok := prev.(*ast.CallExpr); ok {
		nCall := next.(*ast.CallExpr)
		if handled, okMatch := d.tryCompareHotPatchCall(pCall, nCall); handled {
			return okMatch
		}
	}

	switch p := prev.(type) {
	case *ast.File:
		n := next.(*ast.File)
		if !compareIdent(p.Name, n.Name) {
			return false
		}
		if len(p.Decls) != len(n.Decls) {
			return false
		}
		for i := range p.Decls {
			if !d.compareNode(p.Decls[i], n.Decls[i]) {
				return false
			}
		}
		return true

	case *ast.BasicLit:
		n := next.(*ast.BasicLit)
		if p.Kind != n.Kind {
			return false
		}
		if p.Value == n.Value {
			return true
		}
		// Outside approved call contexts, only strict CSS :root custom-property
		// value changes are eligible for hot-patching.
		if p.Kind == token.STRING && n.Kind == token.STRING {
			if ops, ok := diffRootCSSVarLiteral(p.Value, n.Value); ok {
				d.ops = append(d.ops, ops...)
				return true
			}
		}
		return false

	case *ast.Ident:
		return compareIdent(p, next.(*ast.Ident))

	case *ast.ImportSpec:
		n := next.(*ast.ImportSpec)
		if !compareIdent(p.Name, n.Name) {
			return false
		}
		if (p.Path == nil) != (n.Path == nil) {
			return false
		}
		return p.Path == nil || (p.Path.Kind == n.Path.Kind && p.Path.Value == n.Path.Value)

	case *ast.GenDecl:
		n := next.(*ast.GenDecl)
		if p.Tok != n.Tok || len(p.Specs) != len(n.Specs) {
			return false
		}
		for i := range p.Specs {
			if !d.compareNode(p.Specs[i], n.Specs[i]) {
				return false
			}
		}
		return true

	case *ast.ValueSpec:
		n := next.(*ast.ValueSpec)
		if !compareIdentSlice(p.Names, n.Names) || !d.compareNode(p.Type, n.Type) {
			return false
		}
		return d.compareExprSlice(p.Values, n.Values)

	case *ast.TypeSpec:
		n := next.(*ast.TypeSpec)
		if !compareIdent(p.Name, n.Name) || p.Assign.IsValid() != n.Assign.IsValid() {
			return false
		}
		return d.compareNode(p.TypeParams, n.TypeParams) && d.compareNode(p.Type, n.Type)

	case *ast.FuncDecl:
		n := next.(*ast.FuncDecl)
		return d.compareNode(p.Recv, n.Recv) &&
			compareIdent(p.Name, n.Name) &&
			d.compareNode(p.Type, n.Type) &&
			d.compareNode(p.Body, n.Body)

	case *ast.FuncType:
		n := next.(*ast.FuncType)
		return d.compareNode(p.TypeParams, n.TypeParams) &&
			d.compareNode(p.Params, n.Params) &&
			d.compareNode(p.Results, n.Results)

	case *ast.FuncLit:
		n := next.(*ast.FuncLit)
		return d.compareNode(p.Type, n.Type) && d.compareNode(p.Body, n.Body)

	case *ast.FieldList:
		n := next.(*ast.FieldList)
		if len(p.List) != len(n.List) {
			return false
		}
		for i := range p.List {
			if !d.compareNode(p.List[i], n.List[i]) {
				return false
			}
		}
		return true

	case *ast.Field:
		n := next.(*ast.Field)
		if !compareIdentSlice(p.Names, n.Names) || !d.compareNode(p.Type, n.Type) {
			return false
		}
		if (p.Tag == nil) != (n.Tag == nil) {
			return false
		}
		return p.Tag == nil || p.Tag.Value == n.Tag.Value

	case *ast.BlockStmt:
		return d.compareStmtSlice(p.List, next.(*ast.BlockStmt).List)

	case *ast.ExprStmt:
		return d.compareNode(p.X, next.(*ast.ExprStmt).X)

	case *ast.AssignStmt:
		n := next.(*ast.AssignStmt)
		return p.Tok == n.Tok &&
			d.compareExprSlice(p.Lhs, n.Lhs) &&
			d.compareExprSlice(p.Rhs, n.Rhs)

	case *ast.DeclStmt:
		return d.compareNode(p.Decl, next.(*ast.DeclStmt).Decl)

	case *ast.ReturnStmt:
		return d.compareExprSlice(p.Results, next.(*ast.ReturnStmt).Results)

	case *ast.IfStmt:
		n := next.(*ast.IfStmt)
		return d.compareNode(p.Init, n.Init) &&
			d.compareNode(p.Cond, n.Cond) &&
			d.compareNode(p.Body, n.Body) &&
			d.compareNode(p.Else, n.Else)

	case *ast.ForStmt:
		n := next.(*ast.ForStmt)
		return d.compareNode(p.Init, n.Init) &&
			d.compareNode(p.Cond, n.Cond) &&
			d.compareNode(p.Post, n.Post) &&
			d.compareNode(p.Body, n.Body)

	case *ast.RangeStmt:
		n := next.(*ast.RangeStmt)
		return p.Tok == n.Tok &&
			d.compareNode(p.Key, n.Key) &&
			d.compareNode(p.Value, n.Value) &&
			d.compareNode(p.X, n.X) &&
			d.compareNode(p.Body, n.Body)

	case *ast.SwitchStmt:
		n := next.(*ast.SwitchStmt)
		return d.compareNode(p.Init, n.Init) &&
			d.compareNode(p.Tag, n.Tag) &&
			d.compareNode(p.Body, n.Body)

	case *ast.TypeSwitchStmt:
		n := next.(*ast.TypeSwitchStmt)
		return d.compareNode(p.Init, n.Init) &&
			d.compareNode(p.Assign, n.Assign) &&
			d.compareNode(p.Body, n.Body)

	case *ast.CaseClause:
		n := next.(*ast.CaseClause)
		return d.compareExprSlice(p.List, n.List) && d.compareStmtSlice(p.Body, n.Body)

	case *ast.SelectStmt:
		return d.compareNode(p.Body, next.(*ast.SelectStmt).Body)

	case *ast.CommClause:
		n := next.(*ast.CommClause)
		return d.compareNode(p.Comm, n.Comm) && d.compareStmtSlice(p.Body, n.Body)

	case *ast.DeferStmt:
		return d.compareNode(p.Call, next.(*ast.DeferStmt).Call)

	case *ast.GoStmt:
		return d.compareNode(p.Call, next.(*ast.GoStmt).Call)

	case *ast.SendStmt:
		n := next.(*ast.SendStmt)
		return d.compareNode(p.Chan, n.Chan) && d.compareNode(p.Value, n.Value)

	case *ast.IncDecStmt:
		n := next.(*ast.IncDecStmt)
		return p.Tok == n.Tok && d.compareNode(p.X, n.X)

	case *ast.BranchStmt:
		n := next.(*ast.BranchStmt)
		return p.Tok == n.Tok && compareIdent(p.Label, n.Label)

	case *ast.LabeledStmt:
		n := next.(*ast.LabeledStmt)
		return compareIdent(p.Label, n.Label) && d.compareNode(p.Stmt, n.Stmt)

	case *ast.EmptyStmt:
		return true

	case *ast.CallExpr:
		n := next.(*ast.CallExpr)
		return p.Ellipsis.IsValid() == n.Ellipsis.IsValid() &&
			d.compareNode(p.Fun, n.Fun) &&
			d.compareExprSlice(p.Args, n.Args)

	case *ast.SelectorExpr:
		n := next.(*ast.SelectorExpr)
		return d.compareNode(p.X, n.X) && compareIdent(p.Sel, n.Sel)

	case *ast.CompositeLit:
		n := next.(*ast.CompositeLit)
		return d.compareNode(p.Type, n.Type) && d.compareExprSlice(p.Elts, n.Elts)

	case *ast.KeyValueExpr:
		n := next.(*ast.KeyValueExpr)
		// Never allow map/struct keys to mutate.
		if !compareExactNode(p.Key, n.Key) {
			return false
		}
		return d.compareNode(p.Value, n.Value)

	case *ast.BinaryExpr:
		n := next.(*ast.BinaryExpr)
		return p.Op == n.Op && d.compareNode(p.X, n.X) && d.compareNode(p.Y, n.Y)

	case *ast.UnaryExpr:
		n := next.(*ast.UnaryExpr)
		return p.Op == n.Op && d.compareNode(p.X, n.X)

	case *ast.ParenExpr:
		return d.compareNode(p.X, next.(*ast.ParenExpr).X)

	case *ast.StarExpr:
		return d.compareNode(p.X, next.(*ast.StarExpr).X)

	case *ast.IndexExpr:
		n := next.(*ast.IndexExpr)
		return d.compareNode(p.X, n.X) && d.compareNode(p.Index, n.Index)

	case *ast.IndexListExpr:
		n := next.(*ast.IndexListExpr)
		return d.compareNode(p.X, n.X) && d.compareExprSlice(p.Indices, n.Indices)

	case *ast.SliceExpr:
		n := next.(*ast.SliceExpr)
		return p.Slice3 == n.Slice3 &&
			d.compareNode(p.X, n.X) &&
			d.compareNode(p.Low, n.Low) &&
			d.compareNode(p.High, n.High) &&
			d.compareNode(p.Max, n.Max)

	case *ast.TypeAssertExpr:
		n := next.(*ast.TypeAssertExpr)
		return d.compareNode(p.X, n.X) && d.compareNode(p.Type, n.Type)

	case *ast.Ellipsis:
		return d.compareNode(p.Elt, next.(*ast.Ellipsis).Elt)

	case *ast.ArrayType:
		n := next.(*ast.ArrayType)
		return d.compareNode(p.Len, n.Len) && d.compareNode(p.Elt, n.Elt)

	case *ast.StructType:
		return d.compareNode(p.Fields, next.(*ast.StructType).Fields)

	case *ast.InterfaceType:
		return d.compareNode(p.Methods, next.(*ast.InterfaceType).Methods)

	case *ast.MapType:
		n := next.(*ast.MapType)
		return d.compareNode(p.Key, n.Key) && d.compareNode(p.Value, n.Value)

	case *ast.ChanType:
		n := next.(*ast.ChanType)
		return p.Dir == n.Dir && d.compareNode(p.Value, n.Value)

	default:
		return compareExactNode(prev, next)
	}
}

func (d *astHotPatchDiffer) tryCompareHotPatchCall(p, n *ast.CallExpr) (handled bool, ok bool) {
	pkgName, fnName, match := selectorCallName(p.Fun)
	if !match {
		return false, false
	}
	nPkg, nFn, nMatch := selectorCallName(n.Fun)
	if !nMatch || pkgName != nPkg || fnName != nFn {
		return true, false
	}
	if p.Ellipsis.IsValid() != n.Ellipsis.IsValid() || len(p.Args) != len(n.Args) {
		return true, false
	}

	switch {
	case pkgName == "css" && (fnName == "Token" || fnName == "Var"):
		if len(p.Args) != 2 {
			return false, false
		}
		pKey, pKeyOK := stringLitValue(p.Args[0])
		nKey, nKeyOK := stringLitValue(n.Args[0])
		pVal, pValOK := stringLitValue(p.Args[1])
		nVal, nValOK := stringLitValue(n.Args[1])
		if !pKeyOK || !nKeyOK || !pValOK || !nValOK {
			return false, false
		}
		// An empty name normalises to a bare "--", which is not a custom
		// property; refuse the patch so the caller rebuilds instead.
		if normalizeCSSVarName(pKey) == "--" || normalizeCSSVarName(nKey) == "--" {
			return false, false
		}
		if pKey != nKey {
			return true, false
		}
		if pVal != nVal {
			d.ops = append(d.ops, HotPatchOp{
				Kind:     PatchCSSVar,
				Selector: ":root",
				Key:      normalizeCSSVarName(pKey),
				Value:    nVal,
			})
		}
		return true, true

	case pkgName == "h" && (fnName == "T" || fnName == "Text"):
		if len(p.Args) != 1 {
			return false, false
		}
		// Direct string literal: h.T("...") / h.Text("...")
		pVal, pOK := stringLitValue(p.Args[0])
		nVal, nOK := stringLitValue(n.Args[0])
		if pOK && nOK {
			if pVal == nVal {
				return true, true
			}
			if pVal == "" {
				return true, false
			}
			d.ops = append(d.ops, HotPatchOp{
				Kind:  PatchText,
				Key:   pVal,
				Value: nVal,
			})
			return true, true
		}
		// Also support GoWebFrameWerks h.Text(func(_ *rx.Track) string { return "..." })
		if fnName == "Text" {
			pFn, pIsFn := p.Args[0].(*ast.FuncLit)
			nFn, nIsFn := n.Args[0].(*ast.FuncLit)
			if pIsFn && nIsFn && d.compareNode(pFn.Type, nFn.Type) {
				pRet, pRetOK := singleReturnStringLit(pFn.Body)
				nRet, nRetOK := singleReturnStringLit(nFn.Body)
				if pRetOK && nRetOK {
					if pRet == nRet {
						return true, true
					}
					if pRet == "" {
						return true, false
					}
					d.ops = append(d.ops, HotPatchOp{
						Kind:  PatchText,
						Key:   pRet,
						Value: nRet,
					})
					return true, true
				}
			}
		}
		return false, false

	case pkgName == "tw" && fnName == "Class":
		if len(p.Args) == 0 {
			return true, true
		}
		prevParts := make([]string, len(p.Args))
		nextParts := make([]string, len(n.Args))
		for i := range p.Args {
			pv, pok := stringLitValue(p.Args[i])
			nv, nok := stringLitValue(n.Args[i])
			if !pok || !nok {
				return false, false
			}
			prevParts[i] = pv
			nextParts[i] = nv
		}
		prevCombined := strings.Join(strings.Fields(strings.Join(prevParts, " ")), " ")
		nextCombined := strings.Join(strings.Fields(strings.Join(nextParts, " ")), " ")
		if prevCombined == nextCombined {
			return true, true
		}
		if prevCombined == "" {
			return true, false
		}
		d.ops = append(d.ops, HotPatchOp{
			Kind:     PatchAttr,
			Selector: `[class="` + escapeCSSAttrSelector(prevCombined) + `"]`,
			Key:      "class",
			Value:    nextCombined,
		})
		return true, true

	default:
		return false, false
	}
}

func (d *astHotPatchDiffer) compareStmtSlice(prev, next []ast.Stmt) bool {
	if len(prev) != len(next) {
		return false
	}
	for i := range prev {
		if !d.compareNode(prev[i], next[i]) {
			return false
		}
	}
	return true
}

func (d *astHotPatchDiffer) compareExprSlice(prev, next []ast.Expr) bool {
	if len(prev) != len(next) {
		return false
	}
	for i := range prev {
		if !d.compareNode(prev[i], next[i]) {
			return false
		}
	}
	return true
}

func selectorCallName(fun ast.Expr) (pkgName, fnName string, ok bool) {
	sel, isSel := fun.(*ast.SelectorExpr)
	if !isSel || sel.Sel == nil {
		return "", "", false
	}
	id, isIdent := sel.X.(*ast.Ident)
	if !isIdent {
		return "", "", false
	}
	return id.Name, sel.Sel.Name, true
}

func stringLitValue(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	val, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return val, true
}

func singleReturnStringLit(body *ast.BlockStmt) (string, bool) {
	if body == nil || len(body.List) != 1 {
		return "", false
	}
	ret, ok := body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return "", false
	}
	return stringLitValue(ret.Results[0])
}

func diffRootCSSVarLiteral(prevRaw, nextRaw string) ([]HotPatchOp, bool) {
	prevCSS, err := strconv.Unquote(prevRaw)
	if err != nil {
		return nil, false
	}
	nextCSS, err := strconv.Unquote(nextRaw)
	if err != nil {
		return nil, false
	}
	prevVars, prevOrder, ok := parseStrictRootCSSVars(prevCSS)
	if !ok {
		return nil, false
	}
	nextVars, nextOrder, ok := parseStrictRootCSSVars(nextCSS)
	if !ok {
		return nil, false
	}
	if len(prevOrder) != len(nextOrder) {
		return nil, false
	}
	for i := range prevOrder {
		if prevOrder[i] != nextOrder[i] {
			return nil, false
		}
	}
	var ops []HotPatchOp
	for _, key := range prevOrder {
		nv := nextVars[key]
		if prevVars[key] != nv {
			ops = append(ops, HotPatchOp{
				Kind:     PatchCSSVar,
				Selector: ":root",
				Key:      key,
				Value:    nv,
			})
		}
	}
	return ops, true
}

func parseStrictRootCSSVars(src string) (map[string]string, []string, bool) {
	cleaned := stripCSSComments(src)
	vars := make(map[string]string)
	var order []string
	i := 0
	n := len(cleaned)
	for i < n {
		for i < n && isCSSSpace(cleaned[i]) {
			i++
		}
		if i >= n {
			break
		}
		brace := strings.IndexByte(cleaned[i:], '{')
		if brace < 0 {
			return nil, nil, false
		}
		sel := normalizeCSSSelector(cleaned[i : i+brace])
		if sel != ":root" {
			return nil, nil, false
		}
		i += brace + 1
		closeBrace := indexUnquotedChar(cleaned[i:], '}')
		if closeBrace < 0 {
			return nil, nil, false
		}
		body := cleaned[i : i+closeBrace]
		i += closeBrace + 1
		for _, part := range splitCSSUnquoted(body, ';') {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			colon := indexUnquotedChar(part, ':')
			if colon <= 0 {
				return nil, nil, false
			}
			key := strings.TrimSpace(part[:colon])
			if !strings.HasPrefix(key, "--") || len(key) <= 2 {
				return nil, nil, false
			}
			val := normalizeCSSValue(part[colon+1:])
			if _, exists := vars[key]; !exists {
				order = append(order, key)
			}
			vars[key] = val
		}
	}
	if len(vars) == 0 {
		return nil, nil, false
	}
	return vars, order, true
}

func normalizeCSSVarName(name string) string {
	trimmed := strings.TrimSpace(name)
	if strings.HasPrefix(trimmed, "--") {
		return trimmed
	}
	return "--" + trimmed
}

func escapeCSSAttrSelector(val string) string {
	val = strings.ReplaceAll(val, `\`, `\\`)
	val = strings.ReplaceAll(val, `"`, `\"`)
	return val
}

func compareIdent(a, b *ast.Ident) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Name == b.Name
}

func compareIdentSlice(a, b []*ast.Ident) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !compareIdent(a[i], b[i]) {
			return false
		}
	}
	return true
}

func compareExactNode(prev, next ast.Node) bool {
	if isNilAST(prev) && isNilAST(next) {
		return true
	}
	if isNilAST(prev) || isNilAST(next) {
		return false
	}
	return reflect.DeepEqual(stripPositions(reflect.ValueOf(prev)), stripPositions(reflect.ValueOf(next)))
}

func stripPositions(v reflect.Value) any {
	if !v.IsValid() {
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return stripPositions(v.Elem())
	case reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return stripPositions(v.Elem())
	case reflect.Struct:
		t := v.Type()
		if t == reflect.TypeOf(token.Pos(0)) {
			return 0
		}
		fields := make(map[string]any, t.NumField())
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if f.Type == reflect.TypeOf(token.Pos(0)) {
				continue
			}
			fields[f.Name] = stripPositions(v.Field(i))
		}
		return fields
	case reflect.Slice:
		if v.IsNil() {
			return nil
		}
		out := make([]any, v.Len())
		for i := 0; i < v.Len(); i++ {
			out[i] = stripPositions(v.Index(i))
		}
		return out
	default:
		if v.CanInterface() {
			return v.Interface()
		}
		return nil
	}
}

func isNilAST(n ast.Node) bool {
	if n == nil {
		return true
	}
	rv := reflect.ValueOf(n)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

// HotPatchClientJS is a strict-CSP browser script that handles "hot-patch"
// WebSocket messages and applies CSS custom properties, CSS rules, text nodes,
// and element attributes in-place without reloading or relinking Wasm.
const HotPatchClientJS = `(() => {
  "use strict";
  let lastRevision = -1;
  let adoptedSheet = null;

  function ensureRuleSheet() {
    if (adoptedSheet) return adoptedSheet;
    if (typeof CSSStyleSheet === "function" && Array.isArray(document.adoptedStyleSheets)) {
      const sheet = new CSSStyleSheet();
      document.adoptedStyleSheets = document.adoptedStyleSheets.concat([sheet]);
      adoptedSheet = sheet;
      return sheet;
    }
    return null;
  }

  function applyCSSVar(op) {
    if (!op.key) return;
    if (!op.selector || op.selector === ":root") {
      if (document.documentElement && document.documentElement.style) {
        document.documentElement.style.setProperty(op.key, op.value);
      }
      return;
    }
    const nodes = document.querySelectorAll(op.selector);
    for (let i = 0; i < nodes.length; i++) {
      if (nodes[i] && nodes[i].style) {
        nodes[i].style.setProperty(op.key, op.value);
      }
    }
  }

  function applyCSSRule(op) {
    if (!op.selector || !op.value) return;
    const sheet = ensureRuleSheet();
    if (!sheet) return;
    const ruleText = op.selector + " { " + op.value + " }";
    for (let i = sheet.cssRules.length - 1; i >= 0; i--) {
      const r = sheet.cssRules[i];
      if (r && r.selectorText === op.selector) {
        sheet.deleteRule(i);
      }
    }
    try {
      sheet.insertRule(ruleText, sheet.cssRules.length);
    } catch (_) {}
  }

  function replaceTextInRoot(root, oldText, newText) {
    if (!root || !oldText) return;
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, null);
    let node = walker.nextNode();
    while (node) {
      if (node.nodeValue === oldText) {
        node.nodeValue = newText;
      } else if (typeof node.nodeValue === "string" && node.nodeValue.indexOf(oldText) !== -1) {
        node.nodeValue = node.nodeValue.replace(oldText, newText);
      }
      node = walker.nextNode();
    }
  }

  function applyText(op) {
    if (!op.key) return;
    if (op.selector) {
      const roots = document.querySelectorAll(op.selector);
      for (let i = 0; i < roots.length; i++) {
        replaceTextInRoot(roots[i], op.key, op.value);
      }
      return;
    }
    replaceTextInRoot(document.body, op.key, op.value);
  }

  function applyAttr(op) {
    if (!op.selector || !op.key) return;
    const nodes = document.querySelectorAll(op.selector);
    for (let i = 0; i < nodes.length; i++) {
      const el = nodes[i];
      if (el && typeof el.setAttribute === "function") {
        el.setAttribute(op.key, op.value);
      }
    }
  }

  function applyHotPatch(payload) {
    if (!payload || payload.type !== "hot-patch" || !Array.isArray(payload.ops)) {
      return false;
    }
    if (typeof payload.revision === "number" && payload.revision <= lastRevision) {
      return false;
    }
    if (typeof payload.revision === "number") {
      lastRevision = payload.revision;
    }
    for (let i = 0; i < payload.ops.length; i++) {
      const op = payload.ops[i];
      if (!op || !op.kind) continue;
      if (op.kind === "css-var") {
        applyCSSVar(op);
      } else if (op.kind === "css-rule") {
        applyCSSRule(op);
      } else if (op.kind === "text") {
        applyText(op);
      } else if (op.kind === "attr") {
        applyAttr(op);
      }
    }
    return true;
  }

  function handleMessage(ev) {
    if (!ev || typeof ev.data !== "string") return false;
    let msg;
    try {
      msg = JSON.parse(ev.data);
    } catch (_) {
      return false;
    }
    return applyHotPatch(msg);
  }

  window.__FW_HOT_PATCH__ = {
    apply: applyHotPatch,
    handleMessage: handleMessage,
    reset: () => { lastRevision = -1; }
  };
})();
`
