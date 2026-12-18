package tools

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

const (
	fwHPkgPath    = "github.com/monstercameron/GoWebFrameWerks/h"
	fwRxPkgPath   = "github.com/monstercameron/GoWebFrameWerks/rx"
	fwA11yPkgPath = "github.com/monstercameron/GoWebFrameWerks/a11y"
	fwCSSPkgPath  = "github.com/monstercameron/GoWebFrameWerks/css"
	fwTWPkgPath   = "github.com/monstercameron/GoWebFrameWerks/css/tw"
)

// checkA11Y performs static accessibility checks on GoWebFrameWerks `h.*` UI
// builders for files importing github.com/monstercameron/GoWebFrameWerks/h:
//   - FW-VET-A11Y-CLICK-DIV: clickable h.Div/h.Span without role, tabindex, or a11y.* item
//   - FW-VET-A11Y-IMG-ALT: h.Img without alt or decorative aria-hidden/presentation role
//   - FW-VET-A11Y-BUTTON-LABEL: h.Button with only known non-text/non-label args
func checkA11Y(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	hAlias, hDot, hFound := importIdent(f, fwHPkgPath, false)
	if !hFound {
		return nil
	}

	a11yAlias, a11yDot, a11yFound := importIdent(f, fwA11yPkgPath, false)
	cssAlias, cssDot, cssFound := importIdent(f, fwCSSPkgPath, false)
	twAliases, twDot := importIdents(f, fwTWPkgPath, false)

	a11yVars, a11yFields := collectA11yControllerNames(f, a11yAlias, a11yDot, a11yFound)
	styleVars, styleFields := collectStyleVarNames(f, cssAlias, cssDot, cssFound, twAliases, twDot)

	ctx := a11yCheckCtx{
		hAlias:      hAlias,
		hDot:        hDot,
		a11yAlias:   a11yAlias,
		a11yDot:     a11yDot,
		a11yFound:   a11yFound,
		cssAlias:    cssAlias,
		cssDot:      cssDot,
		cssFound:    cssFound,
		twAliases:   twAliases,
		twDot:       twDot,
		a11yVars:    a11yVars,
		a11yFields:  a11yFields,
		styleVars:   styleVars,
		styleFields: styleFields,
	}

	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fnName, ok := matchHCall(call, hAlias, hDot)
		if !ok {
			return true
		}
		switch fnName {
		case "Div", "Span":
			if d, found := checkClickableDivOrSpan(fset, call, fnName, relPath, ctx); found {
				diags = append(diags, d)
			}
		case "Img":
			if d, found := checkImgAlt(fset, call, relPath, ctx); found {
				diags = append(diags, d)
			}
		case "Button":
			if d, found := checkButtonLabel(fset, call, relPath, ctx); found {
				diags = append(diags, d)
			}
		}
		return true
	})
	return diags
}

type a11yCheckCtx struct {
	hAlias      string
	hDot        bool
	a11yAlias   string
	a11yDot     bool
	a11yFound   bool
	cssAlias    string
	cssDot      bool
	cssFound    bool
	twAliases   map[string]bool
	twDot       bool
	a11yVars    map[string]bool
	a11yFields  map[string]bool
	styleVars   map[string]bool
	styleFields map[string]bool
}

func matchHCall(call *ast.CallExpr, hAlias string, hDot bool) (string, bool) {
	if call == nil {
		return "", false
	}
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if hAlias == "" {
			return "", false
		}
		id, ok := fn.X.(*ast.Ident)
		if ok && id.Name == hAlias {
			return fn.Sel.Name, true
		}
	case *ast.Ident:
		if hDot {
			return fn.Name, true
		}
	}
	return "", false
}

func flattenHItems(args []ast.Expr, hAlias string, hDot bool) (items []ast.Expr, hasSpread bool) {
	for _, arg := range args {
		call, ok := arg.(*ast.CallExpr)
		if !ok {
			items = append(items, arg)
			continue
		}
		fnName, isH := matchHCall(call, hAlias, hDot)
		if !isH {
			items = append(items, arg)
			continue
		}
		switch fnName {
		case "Items":
			if call.Ellipsis.IsValid() {
				hasSpread = true
				continue
			}
			nested, nestedSpread := flattenHItems(call.Args, hAlias, hDot)
			items = append(items, nested...)
			if nestedSpread {
				hasSpread = true
			}
		case "WhenItem":
			if call.Ellipsis.IsValid() {
				hasSpread = true
				continue
			}
			if len(call.Args) > 1 {
				nested, nestedSpread := flattenHItems(call.Args[1:], hAlias, hDot)
				items = append(items, nested...)
				if nestedSpread {
					hasSpread = true
				}
			}
		default:
			items = append(items, arg)
		}
	}
	return items, hasSpread
}

func checkClickableDivOrSpan(fset *token.FileSet, call *ast.CallExpr, tagName, relPath string, ctx a11yCheckCtx) (diag.Diagnostic, bool) {
	if call.Ellipsis.IsValid() {
		return diag.Diagnostic{}, false
	}
	items, hasSpread := flattenHItems(call.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return diag.Diagnostic{}, false
	}

	var hasClick, hasRole, hasTabIndex, hasA11y, isAriaHidden bool
	for _, item := range items {
		if isA11yWidgetItem(item, ctx) {
			hasA11y = true
			continue
		}
		c, ok := item.(*ast.CallExpr)
		if !ok {
			continue
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			continue
		}
		switch name {
		case "Click", "OnClick":
			hasClick = true
		case "On":
			if len(c.Args) >= 1 {
				if ev, ok := extractStaticStringExpr(c.Args[0]); ok && strings.EqualFold(strings.TrimSpace(ev), "click") {
					hasClick = true
				}
			}
		case "Role":
			hasRole = true
		case "TabIndex":
			hasTabIndex = true
		case "AriaHidden":
			if len(c.Args) >= 1 && !isFalseIdent(c.Args[0]) {
				isAriaHidden = true
			}
		case "Aria":
			if len(c.Args) >= 2 {
				k, okK := extractStaticStringExpr(c.Args[0])
				v, okV := extractStaticStringExpr(c.Args[1])
				if okK && (strings.EqualFold(k, "hidden") || strings.EqualFold(k, "aria-hidden")) {
					if !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
						isAriaHidden = true
					}
				}
			}
		case "Attr", "BindAttr":
			if len(c.Args) >= 1 {
				if attr, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(attr)) {
					case "role":
						hasRole = true
					case "tabindex":
						hasTabIndex = true
					case "aria-hidden":
						if name == "BindAttr" || len(c.Args) < 2 {
							isAriaHidden = true
						} else if v, okV := extractStaticStringExpr(c.Args[1]); !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
							isAriaHidden = true
						}
					}
				}
			}
		}
	}

	if !hasClick || hasRole || hasTabIndex || hasA11y || isAriaHidden {
		return diag.Diagnostic{}, false
	}
	pos := fset.Position(call.Pos())
	return diag.Diagnostic{
		Code:     "FW-VET-A11Y-CLICK-DIV",
		Severity: "warning",
		File:     relPath,
		Line:     pos.Line,
		Col:      pos.Column,
		Message:  fmt.Sprintf("clickable h.%s has no h.Role or h.TabIndex and is not keyboard-accessible", tagName),
		Hint:     "Use h.Button(...) instead, or add h.Role(\"button\"), h.TabIndex(0), and a keyboard handler (h.OnKeyDown).",
		Docs:     "docs/error-codes.md#fw-vet-a11y-click-div",
	}, true
}

func checkImgAlt(fset *token.FileSet, call *ast.CallExpr, relPath string, ctx a11yCheckCtx) (diag.Diagnostic, bool) {
	if call.Ellipsis.IsValid() {
		return diag.Diagnostic{}, false
	}
	items, hasSpread := flattenHItems(call.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return diag.Diagnostic{}, false
	}

	for _, item := range items {
		if isA11yWidgetItem(item, ctx) {
			return diag.Diagnostic{}, false
		}
		c, ok := item.(*ast.CallExpr)
		if !ok {
			continue
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			continue
		}
		switch name {
		case "Alt":
			return diag.Diagnostic{}, false
		case "AriaHidden":
			if len(c.Args) >= 1 && !isFalseIdent(c.Args[0]) {
				return diag.Diagnostic{}, false
			}
		case "Aria":
			if len(c.Args) >= 2 {
				k, okK := extractStaticStringExpr(c.Args[0])
				v, okV := extractStaticStringExpr(c.Args[1])
				if okK && (strings.EqualFold(k, "hidden") || strings.EqualFold(k, "aria-hidden")) {
					if !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
						return diag.Diagnostic{}, false
					}
				}
			}
		case "Role":
			if len(c.Args) >= 1 {
				if v, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(v)) {
					case "presentation", "none":
						return diag.Diagnostic{}, false
					}
				}
			}
		case "Attr", "BindAttr":
			if len(c.Args) >= 1 {
				if attr, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(attr)) {
					case "alt":
						return diag.Diagnostic{}, false
					case "aria-hidden":
						if name == "BindAttr" || len(c.Args) < 2 {
							return diag.Diagnostic{}, false
						}
						if v, okV := extractStaticStringExpr(c.Args[1]); !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
							return diag.Diagnostic{}, false
						}
					case "role":
						if len(c.Args) >= 2 {
							if v, okV := extractStaticStringExpr(c.Args[1]); okV {
								switch strings.ToLower(strings.TrimSpace(v)) {
								case "presentation", "none":
									return diag.Diagnostic{}, false
								}
							}
						}
					}
				}
			}
		}
	}

	pos := fset.Position(call.Pos())
	return diag.Diagnostic{
		Code:     "FW-VET-A11Y-IMG-ALT",
		Severity: "warning",
		File:     relPath,
		Line:     pos.Line,
		Col:      pos.Column,
		Message:  "h.Img is missing an accessible alt attribute",
		Hint:     "Add h.Alt(\"description\") for informative images, or h.Alt(\"\") / h.AriaHidden(true) for decorative images.",
		Docs:     "docs/error-codes.md#fw-vet-a11y-img-alt",
	}, true
}

func checkButtonLabel(fset *token.FileSet, call *ast.CallExpr, relPath string, ctx a11yCheckCtx) (diag.Diagnostic, bool) {
	if call.Ellipsis.IsValid() {
		return diag.Diagnostic{}, false
	}
	items, hasSpread := flattenHItems(call.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return diag.Diagnostic{}, false
	}

	for _, item := range items {
		if providesButtonLabel(item, ctx) {
			return diag.Diagnostic{}, false
		}
		if !isKnownNonTextButtonArg(item, ctx) {
			return diag.Diagnostic{}, false
		}
	}

	pos := fset.Position(call.Pos())
	return diag.Diagnostic{
		Code:     "FW-VET-A11Y-BUTTON-LABEL",
		Severity: "warning",
		File:     relPath,
		Line:     pos.Line,
		Col:      pos.Column,
		Message:  "h.Button has no visible text or accessible label",
		Hint:     "Add button text (h.T(\"...\")), h.Aria(\"label\", \"...\") / h.AriaLabel(\"...\"), h.AriaLabelledBy(\"...\"), or h.TitleAttr(\"...\").",
		Docs:     "docs/error-codes.md#fw-vet-a11y-button-label",
	}, true
}

var buttonTextHelpers = map[string]bool{
	"T":          true,
	"Text":       true,
	"TextSignal": true,
	"TextF":      true,
	"Int":        true,
	"Float":      true,
	"BindText":   true,
	"BindInt":    true,
	"TextIf":     true,
}

var buttonLabelAttrs = map[string]bool{
	"AriaLabel":      true,
	"AriaLabelledBy": true,
	"Title":          true,
	"TitleAttr":      true,
}

var knownNonLabelHAttrs = map[string]bool{
	"ID":              true,
	"Type":            true,
	"Name":            true,
	"Value":           true,
	"Placeholder":     true,
	"Role":            true,
	"TabIndex":        true,
	"TestID":          true,
	"Data":            true,
	"Rel":             true,
	"Target":          true,
	"Lang":            true,
	"Dir":             true,
	"Width":           true,
	"Height":          true,
	"FormAction":      true,
	"AutoComplete":    true,
	"Download":        true,
	"Disabled":        true,
	"DisabledIf":      true,
	"Checked":         true,
	"CheckedIf":       true,
	"Selected":        true,
	"SelectedIf":      true,
	"ReadOnly":        true,
	"ReadOnlyIf":      true,
	"Required":        true,
	"RequiredIf":      true,
	"Hidden":          true,
	"HiddenIf":        true,
	"Open":            true,
	"OpenIf":          true,
	"Multiple":        true,
	"MultipleIf":      true,
	"Ref":             true,
	"OnMount":         true,
	"BindBoolAttr":    true,
	"AriaHidden":      true,
	"AriaExpanded":    true,
	"AriaPressed":     true,
	"AriaSelected":    true,
	"AriaControls":    true,
	"AriaDescribedBy": true,
	"AriaCurrent":     true,
	"AriaDisabled":    true,
	"AriaHasPopup":    true,
	"AriaLive":        true,
	"AriaBusy":        true,
	"AriaChecked":     true,
	"AriaModal":       true,
}

var knownSVGIconElements = map[string]bool{
	"Svg":            true,
	"G":              true,
	"Path":           true,
	"Circle":         true,
	"SVGRect":        true,
	"Line":           true,
	"Polygon":        true,
	"Defs":           true,
	"LinearGradient": true,
	"SVGStop":        true,
	"ClipPath":       true,
}

func providesButtonLabel(expr ast.Expr, ctx a11yCheckCtx) bool {
	c, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
	if !isH {
		return false
	}
	if buttonTextHelpers[name] || buttonLabelAttrs[name] {
		return true
	}
	switch name {
	case "Aria":
		if len(c.Args) >= 1 {
			if k, ok := extractStaticStringExpr(c.Args[0]); ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "label", "aria-label", "labelledby", "aria-labelledby":
					return true
				}
			}
		}
	case "Attr", "BindAttr":
		if len(c.Args) >= 1 {
			if k, ok := extractStaticStringExpr(c.Args[0]); ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "aria-label", "aria-labelledby", "title":
					return true
				}
			}
		}
	case "Svg":
		return svgProvidesLabel(c, ctx)
	case "Img":
		return imgProvidesAltText(c, ctx)
	}
	return false
}

func svgProvidesLabel(svgCall *ast.CallExpr, ctx a11yCheckCtx) bool {
	found := false
	ast.Inspect(svgCall, func(n ast.Node) bool {
		if found {
			return false
		}
		c, ok := n.(*ast.CallExpr)
		if !ok || c == svgCall {
			return true
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			return true
		}
		if buttonLabelAttrs[name] {
			found = true
			return false
		}
		if name == "Aria" && len(c.Args) >= 1 {
			if k, ok := extractStaticStringExpr(c.Args[0]); ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "label", "aria-label", "labelledby", "aria-labelledby":
					found = true
					return false
				}
			}
		}
		if (name == "Attr" || name == "BindAttr") && len(c.Args) >= 1 {
			if k, ok := extractStaticStringExpr(c.Args[0]); ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "aria-label", "aria-labelledby", "title":
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func imgProvidesAltText(imgCall *ast.CallExpr, ctx a11yCheckCtx) bool {
	items, hasSpread := flattenHItems(imgCall.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return true
	}
	for _, item := range items {
		c, ok := item.(*ast.CallExpr)
		if !ok {
			continue
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			continue
		}
		switch name {
		case "Alt":
			if len(c.Args) >= 1 {
				if v, ok := extractStaticStringExpr(c.Args[0]); ok {
					return strings.TrimSpace(v) != ""
				}
				return true
			}
		case "Attr":
			if len(c.Args) >= 2 {
				if k, ok := extractStaticStringExpr(c.Args[0]); ok && strings.EqualFold(strings.TrimSpace(k), "alt") {
					if v, okV := extractStaticStringExpr(c.Args[1]); okV {
						return strings.TrimSpace(v) != ""
					}
					return true
				}
			}
		case "BindAttr":
			if len(c.Args) >= 1 {
				if k, ok := extractStaticStringExpr(c.Args[0]); ok && strings.EqualFold(strings.TrimSpace(k), "alt") {
					return true
				}
			}
		}
	}
	return false
}

func isKnownNonTextButtonArg(expr ast.Expr, ctx a11yCheckCtx) bool {
	if expr == nil {
		return true
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return isKnownNonTextButtonArg(e.X, ctx)
	case *ast.Ident:
		if e.Name == "nil" {
			return true
		}
		return ctx.styleVars[e.Name]
	case *ast.SelectorExpr:
		return ctx.styleFields[e.Sel.Name]
	case *ast.CallExpr:
		if isStyleBuilderCall(e, ctx) {
			return true
		}
		if isDOMEventHandlerCall(e, ctx.hAlias, ctx.hDot) {
			return true
		}
		name, isH := matchHCall(e, ctx.hAlias, ctx.hDot)
		if !isH {
			return false
		}
		if knownNonLabelHAttrs[name] || knownSVGIconElements[name] || name == "None" {
			return true
		}
		switch name {
		case "Img":
			return !imgProvidesAltText(e, ctx)
		case "Aria":
			if len(e.Args) >= 1 {
				if k, ok := extractStaticStringExpr(e.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(k)) {
					case "label", "aria-label", "labelledby", "aria-labelledby":
						return false
					default:
						return true
					}
				}
			}
			return false
		case "Attr", "BindAttr":
			if len(e.Args) >= 1 {
				if k, ok := extractStaticStringExpr(e.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(k)) {
					case "aria-label", "aria-labelledby", "title":
						return false
					default:
						return true
					}
				}
			}
			return false
		}
		return false
	default:
		return false
	}
}

func isStyleBuilderCall(call *ast.CallExpr, ctx a11yCheckCtx) bool {
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		if !ok {
			return false
		}
		if ctx.cssFound && ctx.cssAlias != "" && id.Name == ctx.cssAlias {
			return true
		}
		if ctx.twAliases[id.Name] {
			return true
		}
	case *ast.Ident:
		if ctx.cssDot && (fn.Name == "Style" || fn.Name == "When" || fn.Name == "Class") {
			return true
		}
		if ctx.twDot && (fn.Name == "Class" || fn.Name == "ClassWhen") {
			return true
		}
	}
	return false
}

func isA11yWidgetItem(expr ast.Expr, ctx a11yCheckCtx) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return isA11yWidgetItem(e.X, ctx)
	case *ast.CallExpr:
		fun := unwrapGenericFun(e.Fun)
		sel, ok := fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		switch recv := sel.X.(type) {
		case *ast.Ident:
			if ctx.a11yFound && ctx.a11yAlias != "" && recv.Name == ctx.a11yAlias {
				return true
			}
			if recv.Name == "a11y" || ctx.a11yVars[recv.Name] {
				return true
			}
		case *ast.SelectorExpr:
			if ctx.a11yFields[recv.Sel.Name] {
				return true
			}
		}
	}
	return false
}

func isFalseIdent(expr ast.Expr) bool {
	if p, ok := expr.(*ast.ParenExpr); ok {
		return isFalseIdent(p.X)
	}
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "false"
}

func isA11yTypeExpr(expr ast.Expr, a11yAlias string, a11yDot, a11yFound bool) bool {
	if !a11yFound || expr == nil {
		return false
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	expr = unwrapGenericFun(expr)
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && a11yAlias != "" && id.Name == a11yAlias
	case *ast.Ident:
		if !a11yDot {
			return false
		}
		switch t.Name {
		case "Dialog", "Tabs", "Menu", "MenuBar", "Listbox", "Combobox", "Toolbar", "Tooltip":
			return true
		}
	}
	return false
}

func isA11yConstructorExpr(expr ast.Expr, a11yAlias string, a11yDot, a11yFound bool) bool {
	if !a11yFound || expr == nil {
		return false
	}
	if p, ok := expr.(*ast.ParenExpr); ok {
		return isA11yConstructorExpr(p.X, a11yAlias, a11yDot, a11yFound)
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		return ok && a11yAlias != "" && id.Name == a11yAlias && strings.HasPrefix(fn.Sel.Name, "New")
	case *ast.Ident:
		return a11yDot && strings.HasPrefix(fn.Name, "New")
	default:
		return false
	}
}

func collectA11yControllerNames(f *ast.File, a11yAlias string, a11yDot, a11yFound bool) (vars, fields map[string]bool) {
	vars = make(map[string]bool)
	fields = make(map[string]bool)
	if !a11yFound {
		return vars, fields
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.StructType:
			if node.Fields != nil {
				for _, field := range node.Fields.List {
					if isA11yTypeExpr(field.Type, a11yAlias, a11yDot, a11yFound) {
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
					if isA11yTypeExpr(field.Type, a11yAlias, a11yDot, a11yFound) {
						for _, id := range field.Names {
							if id.Name != "_" {
								vars[id.Name] = true
							}
						}
					}
				}
			}
		case *ast.ValueSpec:
			if isA11yTypeExpr(node.Type, a11yAlias, a11yDot, a11yFound) {
				for _, id := range node.Names {
					if id.Name != "_" {
						vars[id.Name] = true
					}
				}
			}
			for i, val := range node.Values {
				if i < len(node.Names) && node.Names[i].Name != "_" && isA11yConstructorExpr(val, a11yAlias, a11yDot, a11yFound) {
					vars[node.Names[i].Name] = true
				}
			}
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i < len(node.Lhs) && isA11yConstructorExpr(rhs, a11yAlias, a11yDot, a11yFound) {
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

func isStyleTypeExpr(expr ast.Expr, cssAlias string, cssDot, cssFound bool) bool {
	if !cssFound || expr == nil {
		return false
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && cssAlias != "" && id.Name == cssAlias && (t.Sel.Name == "Sheet" || t.Sel.Name == "Rule")
	case *ast.Ident:
		return cssDot && (t.Name == "Sheet" || t.Name == "Rule")
	default:
		return false
	}
}

func isStyleValueExpr(expr ast.Expr, cssAlias string, cssDot, cssFound bool, twAliases map[string]bool, twDot bool) bool {
	if expr == nil {
		return false
	}
	if p, ok := expr.(*ast.ParenExpr); ok {
		return isStyleValueExpr(p.X, cssAlias, cssDot, cssFound, twAliases, twDot)
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	fun := unwrapGenericFun(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		if !ok {
			return false
		}
		if cssFound && cssAlias != "" && id.Name == cssAlias && (fn.Sel.Name == "Style" || fn.Sel.Name == "When") {
			return true
		}
		if twAliases[id.Name] && (fn.Sel.Name == "Class" || fn.Sel.Name == "ClassWhen") {
			return true
		}
	case *ast.Ident:
		if cssDot && (fn.Name == "Style" || fn.Name == "When") {
			return true
		}
		if twDot && (fn.Name == "Class" || fn.Name == "ClassWhen") {
			return true
		}
	}
	return false
}

func collectStyleVarNames(f *ast.File, cssAlias string, cssDot, cssFound bool, twAliases map[string]bool, twDot bool) (vars, fields map[string]bool) {
	vars = make(map[string]bool)
	fields = make(map[string]bool)
	if !cssFound && len(twAliases) == 0 && !twDot {
		return vars, fields
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.StructType:
			if node.Fields != nil {
				for _, field := range node.Fields.List {
					if isStyleTypeExpr(field.Type, cssAlias, cssDot, cssFound) {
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
					if isStyleTypeExpr(field.Type, cssAlias, cssDot, cssFound) {
						for _, id := range field.Names {
							if id.Name != "_" {
								vars[id.Name] = true
							}
						}
					}
				}
			}
		case *ast.ValueSpec:
			if isStyleTypeExpr(node.Type, cssAlias, cssDot, cssFound) {
				for _, id := range node.Names {
					if id.Name != "_" {
						vars[id.Name] = true
					}
				}
			}
			for i, val := range node.Values {
				if i < len(node.Names) && node.Names[i].Name != "_" && isStyleValueExpr(val, cssAlias, cssDot, cssFound, twAliases, twDot) {
					vars[node.Names[i].Name] = true
				}
			}
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i < len(node.Lhs) && isStyleValueExpr(rhs, cssAlias, cssDot, cssFound, twAliases, twDot) {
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

// checkEffectSSRServerOnly emits FW-VET-EFFECT-SSR warnings when rx.Effect is
// called in server/SSR-only files (*_native.go) or inside functions accepting
// http.ResponseWriter when importing github.com/monstercameron/GoWebFrameWerks/rx.
func checkEffectSSRServerOnly(fset *token.FileSet, f *ast.File, relPath string, existing []diag.Diagnostic) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	rxAlias, rxDot, rxFound := importIdent(f, fwRxPkgPath, false)
	if !rxFound {
		return nil
	}

	isNativeFile := strings.HasSuffix(relPath, "_native.go")
	httpAlias, httpDot, httpFound := importIdent(f, "net/http", false)
	if !isNativeFile && !httpFound {
		return nil
	}

	type diagPos struct {
		file string
		line int
		col  int
	}
	seen := make(map[diagPos]bool)
	for _, d := range existing {
		if d.Code == "FW-VET-EFFECT-SSR" {
			seen[diagPos{file: d.File, line: d.Line, col: d.Col}] = true
		}
	}

	var diags []diag.Diagnostic
	emitEffect := func(call *ast.CallExpr, reason string) {
		pos := fset.Position(call.Pos())
		key := diagPos{file: relPath, line: pos.Line, col: pos.Column}
		if seen[key] {
			return
		}
		seen[key] = true
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-VET-EFFECT-SSR",
			Severity: "warning",
			File:     relPath,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  fmt.Sprintf("rx.Effect called in %s; rx.Effect does not execute during SSR", reason),
			Hint:     "Use rx.WatchSync for synchronous reactive updates or rx.NewMemo for derived SSR-visible output; reserve rx.Effect for client post-mount side effects.",
			Docs:     "docs/error-codes.md#fw-vet-effect-ssr",
		})
	}

	if isNativeFile {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if ok && isRxNamedCall(call, rxAlias, rxDot, "Effect") {
				emitEffect(call, "server/native-only file")
			}
			return true
		})
		return diags
	}

	ast.Inspect(f, func(n ast.Node) bool {
		var body *ast.BlockStmt
		switch fn := n.(type) {
		case *ast.FuncDecl:
			if fn.Body != nil && hasHTTPResponseWriterParam(fn.Type, httpAlias, httpDot) {
				body = fn.Body
			}
		case *ast.FuncLit:
			if fn.Body != nil && hasHTTPResponseWriterParam(fn.Type, httpAlias, httpDot) {
				body = fn.Body
			}
		}
		if body == nil {
			return true
		}
		ast.Inspect(body, func(inner ast.Node) bool {
			call, ok := inner.(*ast.CallExpr)
			if ok && isRxNamedCall(call, rxAlias, rxDot, "Effect") {
				emitEffect(call, "HTTP/SSR handler function")
			}
			return true
		})
		return true
	})

	return diags
}

type a11yDiagKey struct {
	file string
	line int
	col  int
}

var nonInteractiveClickTags = map[string]bool{
	"Div":     true,
	"Span":    true,
	"P":       true,
	"Li":      true,
	"Section": true,
	"Article": true,
	"Header":  true,
	"Footer":  true,
	"Main":    true,
	"Img":     true,
}

var inputLabelTags = map[string]bool{
	"Input":    true,
	"Textarea": true,
	"Select":   true,
}

var unlabeledInputTypes = map[string]bool{
	"hidden": true,
	"submit": true,
	"button": true,
	"reset":  true,
}

// checkA11yWarnings emits Svelte-style compile-time accessibility warnings
// (all Severity: "warning") for files importing github.com/monstercameron/GoWebFrameWerks/h:
//   - FW-VET-A11Y-IMG-ALT: h.Img without alt, aria-hidden, presentation role, or spread
//   - FW-VET-A11Y-CLICK-NON-INTERACTIVE: clickable non-interactive element without role, tabindex, or key handler
//   - FW-VET-A11Y-INPUT-LABEL: h.Input/h.Textarea/h.Select without label association or accessible name
//   - FW-VET-A11Y-ANCHOR-HREF: h.A with click handler and missing/placeholder href without role="button"
func checkA11yWarnings(fset *token.FileSet, f *ast.File, relPath string, diags *[]diag.Diagnostic) {
	if f == nil || diags == nil {
		return
	}
	hAlias, hDot, hFound := importIdent(f, fwHPkgPath, false)
	if !hFound {
		return
	}

	a11yAlias, a11yDot, a11yFound := importIdent(f, fwA11yPkgPath, false)
	cssAlias, cssDot, cssFound := importIdent(f, fwCSSPkgPath, false)
	twAliases, twDot := importIdents(f, fwTWPkgPath, false)

	a11yVars, a11yFields := collectA11yControllerNames(f, a11yAlias, a11yDot, a11yFound)
	styleVars, styleFields := collectStyleVarNames(f, cssAlias, cssDot, cssFound, twAliases, twDot)

	ctx := a11yCheckCtx{
		hAlias:      hAlias,
		hDot:        hDot,
		a11yAlias:   a11yAlias,
		a11yDot:     a11yDot,
		a11yFound:   a11yFound,
		cssAlias:    cssAlias,
		cssDot:      cssDot,
		cssFound:    cssFound,
		twAliases:   twAliases,
		twDot:       twDot,
		a11yVars:    a11yVars,
		a11yFields:  a11yFields,
		styleVars:   styleVars,
		styleFields: styleFields,
	}

	seenImgAlt := make(map[a11yDiagKey]bool)
	for _, d := range *diags {
		if d.Code == "FW-VET-A11Y-IMG-ALT" {
			seenImgAlt[a11yDiagKey{file: d.File, line: d.Line, col: d.Col}] = true
		}
	}

	v := &a11yWarningsVisitor{
		fset:       fset,
		relPath:    relPath,
		ctx:        ctx,
		diags:      diags,
		seenImgAlt: seenImgAlt,
	}
	ast.Walk(v, f)
}

type a11yWarningsVisitor struct {
	fset       *token.FileSet
	relPath    string
	ctx        a11yCheckCtx
	diags      *[]diag.Diagnostic
	seenImgAlt map[a11yDiagKey]bool
	labelDepth int
}

func (v *a11yWarningsVisitor) Visit(n ast.Node) ast.Visitor {
	if n == nil {
		return nil
	}
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return v
	}
	fnName, isH := matchHCall(call, v.ctx.hAlias, v.ctx.hDot)
	if !isH {
		return v
	}

	if fnName == "Label" {
		v.labelDepth++
		for _, arg := range call.Args {
			ast.Walk(v, arg)
		}
		v.labelDepth--
		return nil
	}

	if fnName == "Img" {
		if d, found := checkImgAlt(v.fset, call, v.relPath, v.ctx); found {
			key := a11yDiagKey{file: d.File, line: d.Line, col: d.Col}
			if !v.seenImgAlt[key] {
				v.seenImgAlt[key] = true
				*v.diags = append(*v.diags, d)
			}
		}
	}
	if nonInteractiveClickTags[fnName] {
		if d, found := checkClickNonInteractive(v.fset, call, fnName, v.relPath, v.ctx); found {
			*v.diags = append(*v.diags, d)
		}
	}
	if inputLabelTags[fnName] {
		if d, found := checkInputLabel(v.fset, call, fnName, v.relPath, v.ctx, v.labelDepth > 0); found {
			*v.diags = append(*v.diags, d)
		}
	}
	if fnName == "A" {
		if d, found := checkAnchorHref(v.fset, call, v.relPath, v.ctx); found {
			*v.diags = append(*v.diags, d)
		}
	}
	return v
}

func checkClickNonInteractive(fset *token.FileSet, call *ast.CallExpr, tagName, relPath string, ctx a11yCheckCtx) (diag.Diagnostic, bool) {
	if call.Ellipsis.IsValid() {
		return diag.Diagnostic{}, false
	}
	items, hasSpread := flattenHItems(call.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return diag.Diagnostic{}, false
	}

	var hasClick, hasRole, hasTabIndex, hasKeyHandler, hasA11y, isAriaHidden bool
	for _, item := range items {
		if isA11yWidgetItem(item, ctx) {
			hasA11y = true
			continue
		}
		c, ok := item.(*ast.CallExpr)
		if !ok {
			continue
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			continue
		}
		switch name {
		case "OnClick", "Click":
			hasClick = true
		case "OnKeyDown", "OnKeyUp":
			hasKeyHandler = true
		case "On":
			if len(c.Args) >= 1 {
				if ev, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(ev)) {
					case "click":
						hasClick = true
					case "keydown", "keyup":
						hasKeyHandler = true
					}
				}
			}
		case "Role":
			hasRole = true
		case "TabIndex":
			hasTabIndex = true
		case "AriaHidden":
			if len(c.Args) >= 1 && !isFalseIdent(c.Args[0]) {
				isAriaHidden = true
			}
		case "Aria":
			if len(c.Args) >= 2 {
				k, okK := extractStaticStringExpr(c.Args[0])
				v, okV := extractStaticStringExpr(c.Args[1])
				if okK && (strings.EqualFold(k, "hidden") || strings.EqualFold(k, "aria-hidden")) {
					if !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
						isAriaHidden = true
					}
				}
			}
		case "Attr", "BindAttr":
			if len(c.Args) >= 1 {
				if attr, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(attr)) {
					case "role":
						hasRole = true
					case "tabindex":
						hasTabIndex = true
					case "aria-hidden":
						if name == "BindAttr" || len(c.Args) < 2 {
							isAriaHidden = true
						} else if v, okV := extractStaticStringExpr(c.Args[1]); !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
							isAriaHidden = true
						}
					}
				}
			}
		}
	}

	if !hasClick || hasRole || hasTabIndex || hasKeyHandler || hasA11y || isAriaHidden {
		return diag.Diagnostic{}, false
	}
	pos := fset.Position(call.Pos())
	return diag.Diagnostic{
		Code:     "FW-VET-A11Y-CLICK-NON-INTERACTIVE",
		Severity: "warning",
		File:     relPath,
		Line:     pos.Line,
		Col:      pos.Column,
		Message:  fmt.Sprintf("clickable non-interactive h.%s has no h.Role, h.TabIndex, or keyboard handler", tagName),
		Hint:     "Use h.Button(...) for clickable actions, or add h.Role(\"button\"), h.TabIndex(0), and keyboard handling (h.OnKeyDown).",
		Docs:     "docs/error-codes.md#fw-vet-a11y-click-non-interactive",
	}, true
}

func checkInputLabel(fset *token.FileSet, call *ast.CallExpr, tagName, relPath string, ctx a11yCheckCtx, insideLabel bool) (diag.Diagnostic, bool) {
	if insideLabel || call.Ellipsis.IsValid() {
		return diag.Diagnostic{}, false
	}
	items, hasSpread := flattenHItems(call.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return diag.Diagnostic{}, false
	}

	for _, item := range items {
		if isA11yWidgetItem(item, ctx) {
			return diag.Diagnostic{}, false
		}
		c, ok := item.(*ast.CallExpr)
		if !ok {
			continue
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			continue
		}
		switch name {
		case "ID", "AriaLabel", "AriaLabelledBy", "Title", "TitleAttr", "BindField":
			return diag.Diagnostic{}, false
		case "Type":
			if len(c.Args) >= 1 {
				if typ, ok := extractStaticStringExpr(c.Args[0]); ok && unlabeledInputTypes[strings.ToLower(strings.TrimSpace(typ))] {
					return diag.Diagnostic{}, false
				}
			}
		case "AriaHidden":
			if len(c.Args) >= 1 && !isFalseIdent(c.Args[0]) {
				return diag.Diagnostic{}, false
			}
		case "Aria":
			if len(c.Args) >= 1 {
				if k, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(k)) {
					case "label", "aria-label", "labelledby", "aria-labelledby":
						return diag.Diagnostic{}, false
					case "hidden", "aria-hidden":
						if len(c.Args) < 2 {
							return diag.Diagnostic{}, false
						}
						if v, okV := extractStaticStringExpr(c.Args[1]); !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
							return diag.Diagnostic{}, false
						}
					}
				}
			}
		case "Attr", "BindAttr":
			if len(c.Args) >= 1 {
				if attr, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(attr)) {
					case "aria-label", "aria-labelledby", "id", "title":
						return diag.Diagnostic{}, false
					case "type":
						if len(c.Args) >= 2 {
							if typ, okT := extractStaticStringExpr(c.Args[1]); okT && unlabeledInputTypes[strings.ToLower(strings.TrimSpace(typ))] {
								return diag.Diagnostic{}, false
							}
						}
					case "aria-hidden":
						if name == "BindAttr" || len(c.Args) < 2 {
							return diag.Diagnostic{}, false
						}
						if v, okV := extractStaticStringExpr(c.Args[1]); !okV || strings.EqualFold(strings.TrimSpace(v), "true") {
							return diag.Diagnostic{}, false
						}
					}
				}
			}
		}
	}

	pos := fset.Position(call.Pos())
	return diag.Diagnostic{
		Code:     "FW-VET-A11Y-INPUT-LABEL",
		Severity: "warning",
		File:     relPath,
		Line:     pos.Line,
		Col:      pos.Column,
		Message:  fmt.Sprintf("h.%s has no associated label or accessible name", tagName),
		Hint:     "Associate a label via h.Label(...), h.ID(...) + h.For(...), h.AriaLabel(...), or h.AriaLabelledBy(...).",
		Docs:     "docs/error-codes.md#fw-vet-a11y-input-label",
	}, true
}

func checkAnchorHref(fset *token.FileSet, call *ast.CallExpr, relPath string, ctx a11yCheckCtx) (diag.Diagnostic, bool) {
	if call.Ellipsis.IsValid() {
		return diag.Diagnostic{}, false
	}
	items, hasSpread := flattenHItems(call.Args, ctx.hAlias, ctx.hDot)
	if hasSpread {
		return diag.Diagnostic{}, false
	}

	var hasClick, hasRealHref, hasButtonRole, hasA11y bool
	for _, item := range items {
		if isA11yWidgetItem(item, ctx) {
			hasA11y = true
			continue
		}
		c, ok := item.(*ast.CallExpr)
		if !ok {
			continue
		}
		name, isH := matchHCall(c, ctx.hAlias, ctx.hDot)
		if !isH {
			continue
		}
		switch name {
		case "OnClick", "Click":
			hasClick = true
		case "On":
			if len(c.Args) >= 1 {
				if ev, ok := extractStaticStringExpr(c.Args[0]); ok && strings.EqualFold(strings.TrimSpace(ev), "click") {
					hasClick = true
				}
			}
		case "Href":
			if len(c.Args) >= 1 && isNonPlaceholderHrefExpr(c.Args[0]) {
				hasRealHref = true
			}
		case "Role":
			if len(c.Args) >= 1 {
				if role, ok := extractStaticStringExpr(c.Args[0]); ok && strings.EqualFold(strings.TrimSpace(role), "button") {
					hasButtonRole = true
				}
			}
		case "UnsafeURL":
			if len(c.Args) >= 2 {
				if attr, ok := extractStaticStringExpr(c.Args[0]); ok && strings.EqualFold(strings.TrimSpace(attr), "href") {
					if isNonPlaceholderHrefExpr(c.Args[1]) {
						hasRealHref = true
					}
				}
			}
		case "Attr", "BindAttr":
			if len(c.Args) >= 1 {
				if attr, ok := extractStaticStringExpr(c.Args[0]); ok {
					switch strings.ToLower(strings.TrimSpace(attr)) {
					case "href":
						if name == "BindAttr" {
							hasRealHref = true
						} else if len(c.Args) >= 2 && isNonPlaceholderHrefExpr(c.Args[1]) {
							hasRealHref = true
						}
					case "role":
						if len(c.Args) >= 2 {
							if role, okR := extractStaticStringExpr(c.Args[1]); okR && strings.EqualFold(strings.TrimSpace(role), "button") {
								hasButtonRole = true
							}
						}
					}
				}
			}
		}
	}

	if !hasClick || hasRealHref || hasButtonRole || hasA11y {
		return diag.Diagnostic{}, false
	}
	pos := fset.Position(call.Pos())
	return diag.Diagnostic{
		Code:     "FW-VET-A11Y-ANCHOR-HREF",
		Severity: "warning",
		File:     relPath,
		Line:     pos.Line,
		Col:      pos.Column,
		Message:  "h.A with click handler is missing a valid h.Href",
		Hint:     "Use h.Button(...) for click actions that do not navigate, or provide a real h.Href(...).",
		Docs:     "docs/error-codes.md#fw-vet-a11y-anchor-href",
	}, true
}

func isNonPlaceholderHrefExpr(expr ast.Expr) bool {
	if s, ok := extractStaticStringExpr(expr); ok {
		trimmed := strings.TrimSpace(s)
		return trimmed != "" && trimmed != "#"
	}
	return true
}

func hasHTTPResponseWriterParam(ft *ast.FuncType, httpAlias string, httpDot bool) bool {
	if ft == nil || ft.Params == nil {
		return false
	}
	for _, field := range ft.Params.List {
		t := field.Type
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		switch typ := t.(type) {
		case *ast.SelectorExpr:
			id, ok := typ.X.(*ast.Ident)
			if ok && httpAlias != "" && id.Name == httpAlias && typ.Sel.Name == "ResponseWriter" {
				return true
			}
		case *ast.Ident:
			if httpDot && typ.Name == "ResponseWriter" {
				return true
			}
		}
	}
	return false
}
