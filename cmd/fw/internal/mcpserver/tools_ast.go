package mcpserver

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type routeEntry struct {
	Path string `json:"path"`
	// Handler is the handler as written in source; a function literal is
	// reported as "func literal".
	Handler string `json:"handler"`
	// HandlerKind is one of funcLiteral, function, method, call or other.
	HandlerKind string `json:"handlerKind"`
	File        string `json:"file"`
	Line        int    `json:"line"`
}

type rpcEntry struct {
	VarName string `json:"varName"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	ReqType string `json:"reqType,omitempty"`
	ResType string `json:"resType,omitempty"`
	File    string `json:"file"`
	Line    int    `json:"line"`
}

type themeToken struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	File  string `json:"file"`
	Line  int    `json:"line"`
}

func (s *Server) registerASTTools() {
	// --- Routes ---
	s.registerTool(toolDef{
		Name:        "fw_route_list",
		Description: "List routes discovered via Go AST in targets.routes",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			routes, warnings, err := s.scanRoutes()
			if err != nil {
				return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
			}
			return toolOK("", map[string]any{"routes": routes}, warnings...), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_route_create",
		Description:    "Add a route to targets.routes using surgical comment-preserving AST edits (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision of target file"),
			"path":             strProp("Route path e.g. /users"),
			"handler":          strProp("Go component/handler identifier e.g. UsersPage"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "path", "handler"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			pathArg, _ := args["path"].(string)
			handlerArg, _ := args["handler"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateRouteCreate(pathArg, handlerArg, expRev, dryRun)
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_route_update",
		Description:    "Update an existing route handler in targets.routes (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"path":             strProp("Existing route path"),
			"handler":          strProp("New Go handler identifier"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "path", "handler"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			pathArg, _ := args["path"].(string)
			handlerArg, _ := args["handler"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateRouteUpdate(pathArg, handlerArg, expRev, dryRun)
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_route_delete",
		Description:    "Remove a route from targets.routes (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"path":             strProp("Route path to remove"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "path"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			pathArg, _ := args["path"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateRouteDelete(pathArg, expRev, dryRun)
		},
	})

	// --- RPCs ---
	s.registerTool(toolDef{
		Name:        "fw_rpc_list",
		Description: "List rpc.Query/Action/Stream endpoints discovered via Go AST",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			rpcs, err := s.scanRPCs()
			if err != nil {
				return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
			}
			return toolOK("", map[string]any{"rpcs": rpcs}), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_rpc_create",
		Description:    "Add a typed rpc.Query/Action/Stream contract (and handler stub if targets.rpcHandlers exists)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"varName":          strProp("Exported Go variable name e.g. GetUser"),
			"kind":             strProp("Query, Action, or Stream"),
			"name":             strProp("Wire RPC name e.g. getUser"),
			"reqType":          strProp("Request Go type e.g. struct{}"),
			"resType":          strProp("Response Go type e.g. Greeting"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "varName", "name"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			varName, _ := args["varName"].(string)
			kind, _ := args["kind"].(string)
			if kind == "" {
				kind = "Query"
			}
			name, _ := args["name"].(string)
			reqType, _ := args["reqType"].(string)
			if reqType == "" {
				reqType = "struct{}"
			}
			resType, _ := args["resType"].(string)
			if resType == "" {
				resType = "struct{}"
			}
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateRPCCreate(varName, kind, name, reqType, resType, expRev, dryRun)
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_rpc_delete",
		Description:    "Delete an RPC contract from targets.rpc (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"name":             strProp("Wire RPC name or varName to delete"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "name"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateRPCDelete(name, expRev, dryRun)
		},
	})

	// --- Theme Tokens ---
	s.registerTool(toolDef{
		Name:        "fw_theme_get",
		Description: "Read theme tokens from targets.theme",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			tokens, err := s.scanThemeTokens()
			if err != nil {
				return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
			}
			return toolOK("", map[string]any{"tokens": tokens}), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_theme_set_token",
		Description:    "Create or update a theme token in targets.theme (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"name":             strProp("Token name e.g. --fw-primary"),
			"value":            strProp("CSS token value e.g. #2563eb"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "name", "value"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			val, _ := args["value"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateThemeSet(name, val, expRev, dryRun)
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_theme_delete_token",
		Description:    "Delete a theme token from targets.theme (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"name":             strProp("Token name"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "name"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateThemeDelete(name, expRev, dryRun)
		},
	})
}

func (s *Server) targetPaths() (routes, rpc, rpcHandlers, theme string) {
	cfg, _, _ := s.currentConfig()
	routes = cfg.Targets.Routes
	if routes == "" {
		routes = "ui/app.go"
	}
	rpc = cfg.Targets.RPC
	if rpc == "" {
		rpc = "shared/rpc.go"
	}
	rpcHandlers = cfg.Targets.RPCHandlers
	if rpcHandlers == "" {
		rpcHandlers = "cmd/server/main.go"
	}
	theme = cfg.Targets.Theme
	if theme == "" {
		theme = "ui/theme.go"
	}
	return routes, rpc, rpcHandlers, theme
}

func (s *Server) readRootFile(rel string) ([]byte, error) {
	root, err := s.openProjectRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(filepath.ToSlash(rel))
}

func (s *Server) writeRootFileAtomic(rel string, data []byte) error {
	root, err := s.openProjectRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	relSlash := filepath.ToSlash(rel)
	dir := filepath.Dir(relSlash)
	if dir != "." && dir != "" {
		parts := strings.Split(filepath.ToSlash(dir), "/")
		curr := ""
		for _, p := range parts {
			if curr == "" {
				curr = p
			} else {
				curr += "/" + p
			}
			_ = root.Mkdir(curr, 0o755)
		}
	}
	tmpPath := relSlash + ".fw-tmp"
	f, err := root.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpPath)
		return err
	}
	return root.Rename(tmpPath, relSlash)
}

// routeRegistrars are the router.Mux methods that register a page. Route is
// the name the route mutation tools use.
var routeRegistrars = map[string]bool{"Route": true, "Handle": true, "HandleIndex": true, "HandleFunc": true}

// scanRoutes lists the route registrations in targets.routes. A route whose path
// or handler cannot be resolved to a literal is still listed, as written, and
// described in warnings. The result is never nil, so it encodes as [].
func (s *Server) scanRoutes() ([]routeEntry, []string, error) {
	routesFile, _, _, _ := s.targetPaths()
	src, err := s.readRootFile(routesFile)
	if err != nil {
		if os.IsNotExist(err) {
			return []routeEntry{}, nil, nil
		}
		return nil, nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, routesFile, src, parser.ParseComments)
	if err != nil {
		return nil, nil, err
	}
	imports := importNames(f)
	type prefixScope struct {
		start, end token.Pos
		prefix     string
		line       int
	}
	var prefixes []prefixScope
	out := make([]routeEntry, 0)
	var warnings []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		line := fset.Position(call.Pos()).Line
		where := fmt.Sprintf("%s:%d", routesFile, line)
		if pkg, ok := sel.X.(*ast.Ident); ok && imports[pkg.Name] && (pkg.Name != "router" || sel.Sel.Name != "Route") {
			// A package-level function such as http.Handle is not a router registration.
			return true
		}
		if sel.Sel.Name == "Prefix" && len(call.Args) == 2 {
			if v, ok := stringLit(call.Args[0]); ok {
				prefixes = append(prefixes, prefixScope{start: call.Pos(), end: call.End(), prefix: v, line: line})
			} else {
				warnings = append(warnings, fmt.Sprintf("%s: Prefix argument %s is not a string literal; routes under it are listed without it", where, exprString(src, fset, call.Args[0])))
			}
			return true
		}
		if !routeRegistrars[sel.Sel.Name] {
			return true
		}
		// HandleIndex takes only the page; the others take a path and a page.
		var pathArg, handler ast.Expr
		switch {
		case sel.Sel.Name == "HandleIndex" && len(call.Args) >= 1:
			handler = call.Args[0]
		case sel.Sel.Name != "HandleIndex" && len(call.Args) >= 2:
			pathArg, handler = call.Args[0], call.Args[1]
		default:
			return true
		}
		routePath := "/"
		if pathArg != nil {
			if v, ok := stringLit(pathArg); ok {
				routePath = v
			} else {
				routePath = exprString(src, fset, pathArg)
				warnings = append(warnings, fmt.Sprintf("%s: route path %s is not a string literal; listed as written", where, routePath))
			}
		}
		kind, text := routeHandler(src, fset, imports, handler)
		if kind == "other" {
			warnings = append(warnings, fmt.Sprintf("%s: handler %s cannot be resolved; listed as written", where, text))
		}
		for _, p := range prefixes {
			if call.Pos() >= p.start && call.End() <= p.end {
				warnings = append(warnings, fmt.Sprintf("%s: route %q is inside Prefix(%q) at line %d; its path is shown without that prefix", where, routePath, p.prefix, p.line))
				break
			}
		}
		out = append(out, routeEntry{
			Path:        routePath,
			Handler:     text,
			HandlerKind: kind,
			File:        routesFile,
			Line:        line,
		})
		return true
	})
	return out, warnings, nil
}

// routeHandler classifies a handler argument. A function literal is a
// funcLiteral; a bare name, or a package-qualified one, is a function; x.Method
// is a method value; a call such as wrap(page) is a call. Anything else is
// other and cannot be resolved.
func routeHandler(src []byte, fset *token.FileSet, imports map[string]bool, e ast.Expr) (kind, text string) {
	text = exprString(src, fset, e)
	switch x := e.(type) {
	case *ast.FuncLit:
		return "funcLiteral", "func literal"
	case *ast.Ident, *ast.IndexExpr, *ast.IndexListExpr:
		return "function", text
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && imports[id.Name] {
			return "function", text
		}
		return "method", text
	case *ast.CallExpr:
		return "call", text
	}
	return "other", text
}

// stringLit returns the unquoted value of a string literal.
func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	return v, err == nil
}

// importNames maps each name a file's imports are referred to by to true.
func importNames(f *ast.File) map[string]bool {
	names := make(map[string]bool, len(f.Imports))
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = true
	}
	return names
}

func (s *Server) mutateRouteCreate(routePath, handler, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	if err := validateGoSelectorOrIdent("handler", handler); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go identifier or package.Identifier.", false, nil), nil
	}
	routesFile, _, _, _ := s.targetPaths()
	src, err := s.readRootFile(routesFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	curRev := sha256Revision(src)
	if expRev != "" && expRev != curRev {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, routesFile, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}

	// Find router.New(...) calls; refuse if ambiguous (>1).
	var routerCalls []*ast.CallExpr
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isSelectorIdent(call.Fun, "router", "New") {
			routerCalls = append(routerCalls, call)
		}
		return true
	})
	if len(routerCalls) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", "multiple router.New() calls found in "+routesFile, "Consolidate to a single router.New() call.", false, nil), nil
	}
	if len(routerCalls) == 0 {
		return toolErr("FW-MCP-TARGET-NOT-FOUND", "no router.New() call found in "+routesFile, "Add router.New(...) to "+routesFile, false, nil), nil
	}

	target := routerCalls[0]
	insertPos := fset.Position(target.Rparen).Offset
	snippet := fmt.Sprintf("\trouter.Route(%q, %s),\n", routePath, handler)
	if len(target.Args) == 0 {
		snippet = fmt.Sprintf("\n\trouter.Route(%q, %s),\n", routePath, handler)
	} else {
		lastEnd := fset.Position(target.Args[len(target.Args)-1].End()).Offset
		if !hasTrailingComma(src[lastEnd:insertPos]) {
			snippet = ",\n" + snippet
		}
	}
	edited := applyByteEdit(src, insertPos, insertPos, []byte(snippet))
	return s.finishASTEdit(routesFile, src, edited, dryRun, map[string]any{"path": routePath, "handler": handler})
}

func (s *Server) mutateRouteUpdate(routePath, handler, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	if err := validateGoSelectorOrIdent("handler", handler); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go identifier or package.Identifier.", false, nil), nil
	}
	routesFile, _, _, _ := s.targetPaths()
	src, err := s.readRootFile(routesFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, routesFile, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	var matches []*ast.CallExpr
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		if isSelectorIdent(call.Fun, "router", "Route") || isSelectorMethod(call.Fun, "Route") {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if p, _ := strconv.Unquote(lit.Value); p == routePath {
					matches = append(matches, call)
				}
			}
		}
		return true
	})
	if len(matches) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple routes match %q", routePath), "", false, nil), nil
	}
	if len(matches) == 0 {
		return toolErr("FW-MCP-TARGET-NOT-FOUND", fmt.Sprintf("route %q not found", routePath), "", false, nil), nil
	}
	arg := matches[0].Args[1]
	start := fset.Position(arg.Pos()).Offset
	end := fset.Position(arg.End()).Offset
	edited := applyByteEdit(src, start, end, []byte(handler))
	return s.finishASTEdit(routesFile, src, edited, dryRun, map[string]any{"path": routePath, "handler": handler})
}

func (s *Server) mutateRouteDelete(routePath, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	routesFile, _, _, _ := s.targetPaths()
	src, err := s.readRootFile(routesFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, routesFile, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	var matches []*ast.CallExpr
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		if isSelectorIdent(call.Fun, "router", "Route") || isSelectorMethod(call.Fun, "Route") {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if p, _ := strconv.Unquote(lit.Value); p == routePath {
					matches = append(matches, call)
				}
			}
		}
		return true
	})
	if len(matches) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple routes match %q", routePath), "", false, nil), nil
	}
	if len(matches) == 0 {
		return toolErr("FW-MCP-TARGET-NOT-FOUND", fmt.Sprintf("route %q not found", routePath), "", false, nil), nil
	}
	start, end := expandLineSpan(src, fset.Position(matches[0].Pos()).Offset, fset.Position(matches[0].End()).Offset)
	edited := applyByteEdit(src, start, end, nil)
	return s.finishASTEdit(routesFile, src, edited, dryRun, map[string]any{"deleted": routePath})
}

func (s *Server) scanRPCs() ([]rpcEntry, error) {
	_, rpcFile, _, _ := s.targetPaths()
	src, err := s.readRootFile(rpcFile)
	if err != nil {
		if os.IsNotExist(err) {
			return []rpcEntry{}, nil
		}
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rpcFile, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	out := make([]rpcEntry, 0)
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) == 0 || len(vs.Values) == 0 {
				continue
			}
			call, ok := vs.Values[0].(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				continue
			}
			kind, ok := rpcCallKind(call.Fun)
			if !ok {
				continue
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				continue
			}
			wireName, _ := strconv.Unquote(lit.Value)
			reqT, resT := rpcTypeArgs(src, fset, call.Fun)
			out = append(out, rpcEntry{
				VarName: vs.Names[0].Name,
				Kind:    kind,
				Name:    wireName,
				ReqType: reqT,
				ResType: resT,
				File:    rpcFile,
				Line:    fset.Position(vs.Pos()).Line,
			})
		}
	}
	return out, nil
}

func (s *Server) mutateRPCCreate(varName, kind, name, reqType, resType, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	if err := validateGoIdent("varName", varName); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go variable identifier.", false, nil), nil
	}
	switch kind {
	case "Query", "Action", "Stream":
	default:
		return toolErr("FW-MCP-AST", fmt.Sprintf("invalid rpc kind %q: must be Query, Action, or Stream", kind), "", false, nil), nil
	}
	if err := validateGoTypeExpr("reqType", reqType); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go type expression.", false, nil), nil
	}
	if err := validateGoTypeExpr("resType", resType); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go type expression.", false, nil), nil
	}
	_, rpcFile, _, _ := s.targetPaths()
	src, err := s.readRootFile(rpcFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, rpcFile, src, parser.ParseComments); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}

	decl := fmt.Sprintf("\nvar %s = rpc.%s[%s, %s](%q)\n", varName, kind, reqType, resType, name)
	edited := append(append([]byte(nil), src...), []byte(decl)...)
	return s.finishASTEdit(rpcFile, src, edited, dryRun, map[string]any{"varName": varName, "kind": kind, "name": name})
}

func (s *Server) mutateRPCDelete(name, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	_, rpcFile, _, _ := s.targetPaths()
	src, err := s.readRootFile(rpcFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rpcFile, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}

	var matchNode ast.Node
	var matchCount int
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) == 0 || len(vs.Values) == 0 {
				continue
			}
			isMatch := vs.Names[0].Name == name
			if !isMatch {
				if call, ok := vs.Values[0].(*ast.CallExpr); ok && len(call.Args) > 0 {
					if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if w, _ := strconv.Unquote(lit.Value); w == name {
							isMatch = true
						}
					}
				}
			}
			if isMatch {
				matchCount++
				if len(gd.Specs) == 1 {
					matchNode = gd
				} else {
					matchNode = vs
				}
			}
		}
	}
	if matchCount > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple RPCs match %q", name), "", false, nil), nil
	}
	if matchCount == 0 {
		return toolErr("FW-MCP-TARGET-NOT-FOUND", fmt.Sprintf("RPC %q not found", name), "", false, nil), nil
	}
	start := fset.Position(matchNode.Pos()).Offset
	end := fset.Position(matchNode.End()).Offset
	if end < len(src) && src[end] == '\n' {
		end++
	}
	edited := applyByteEdit(src, start, end, nil)
	return s.finishASTEdit(rpcFile, src, edited, dryRun, map[string]any{"deleted": name})
}

func (s *Server) scanThemeTokens() ([]themeToken, error) {
	_, _, _, themeFile := s.targetPaths()
	src, err := s.readRootFile(themeFile)
	if err != nil {
		if os.IsNotExist(err) {
			return []themeToken{}, nil
		}
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, themeFile, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	out := make([]themeToken, 0)
	ast.Inspect(f, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		kLit, ok1 := kv.Key.(*ast.BasicLit)
		vLit, ok2 := kv.Value.(*ast.BasicLit)
		if ok1 && ok2 && kLit.Kind == token.STRING && vLit.Kind == token.STRING {
			k, _ := strconv.Unquote(kLit.Value)
			v, _ := strconv.Unquote(vLit.Value)
			out = append(out, themeToken{
				Name:  k,
				Value: v,
				File:  themeFile,
				Line:  fset.Position(kv.Pos()).Line,
			})
		}
		return true
	})
	return out, nil
}

func (s *Server) mutateThemeSet(name, value, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	_, _, _, themeFile := s.targetPaths()
	src, err := s.readRootFile(themeFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, themeFile, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}

	var existing []*ast.KeyValueExpr
	var maps []*ast.CompositeLit
	ast.Inspect(f, func(n ast.Node) bool {
		if cl, ok := n.(*ast.CompositeLit); ok {
			if _, isMap := cl.Type.(*ast.MapType); isMap {
				maps = append(maps, cl)
			}
		}
		if kv, ok := n.(*ast.KeyValueExpr); ok {
			if kLit, ok := kv.Key.(*ast.BasicLit); ok && kLit.Kind == token.STRING {
				if k, _ := strconv.Unquote(kLit.Value); k == name {
					existing = append(existing, kv)
				}
			}
		}
		return true
	})

	if len(existing) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple theme tokens match %q", name), "", false, nil), nil
	}
	var edited []byte
	if len(existing) == 1 {
		v := existing[0].Value
		edited = applyByteEdit(src, fset.Position(v.Pos()).Offset, fset.Position(v.End()).Offset, []byte(strconv.Quote(value)))
	} else {
		if len(maps) > 1 {
			return toolErr("FW-MCP-AMBIGUOUS-TARGET", "multiple theme map literals found in "+themeFile, "", false, nil), nil
		}
		if len(maps) == 0 {
			return toolErr("FW-MCP-TARGET-NOT-FOUND", "no theme map literal found in "+themeFile, "", false, nil), nil
		}
		cl := maps[0]
		pos := fset.Position(cl.Rbrace).Offset
		entry := fmt.Sprintf("\t%q: %q,\n", name, value)
		if len(cl.Elts) == 0 {
			entry = "\n" + entry
		} else {
			lastEnd := fset.Position(cl.Elts[len(cl.Elts)-1].End()).Offset
			if !hasTrailingComma(src[lastEnd:pos]) {
				entry = ",\n" + entry
			}
		}
		edited = applyByteEdit(src, pos, pos, []byte(entry))
	}
	return s.finishASTEdit(themeFile, src, edited, dryRun, map[string]any{"name": name, "value": value})
}

func (s *Server) mutateThemeDelete(name, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	_, _, _, themeFile := s.targetPaths()
	src, err := s.readRootFile(themeFile)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, themeFile, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	var matches []*ast.KeyValueExpr
	ast.Inspect(f, func(n ast.Node) bool {
		if kv, ok := n.(*ast.KeyValueExpr); ok {
			if kLit, ok := kv.Key.(*ast.BasicLit); ok && kLit.Kind == token.STRING {
				if k, _ := strconv.Unquote(kLit.Value); k == name {
					matches = append(matches, kv)
				}
			}
		}
		return true
	})
	if len(matches) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple theme tokens match %q", name), "", false, nil), nil
	}
	if len(matches) == 0 {
		return toolErr("FW-MCP-TARGET-NOT-FOUND", fmt.Sprintf("theme token %q not found", name), "", false, nil), nil
	}
	start, end := expandLineSpan(src, fset.Position(matches[0].Pos()).Offset, fset.Position(matches[0].End()).Offset)
	edited := applyByteEdit(src, start, end, nil)
	return s.finishASTEdit(themeFile, src, edited, dryRun, map[string]any{"deleted": name})
}

func (s *Server) finishASTEdit(relPath string, orig, edited []byte, dryRun bool, data map[string]any) (mcpToolCallResult, *rpcError) {
	formatted, err := format.Source(edited)
	if err != nil {
		return toolErr("FW-MCP-FORMAT", err.Error(), "Generated Go code failed gofmt.", false, nil), nil
	}
	diff := unifiedDiff(relPath, string(orig), string(formatted))
	data["file"] = relPath
	data["diff"] = diff
	data["dryRun"] = dryRun
	newRev := sha256Revision(formatted)
	if dryRun {
		return toolOK(sha256Revision(orig), data), nil
	}
	if err := s.writeRootFileAtomic(relPath, formatted); err != nil {
		return toolErr("FW-MCP-WRITE", err.Error(), "", false, nil), nil
	}
	return toolOK(newRev, data), nil
}

func applyByteEdit(src []byte, start, end int, replacement []byte) []byte {
	out := make([]byte, 0, len(src)-(end-start)+len(replacement))
	out = append(out, src[:start]...)
	out = append(out, replacement...)
	out = append(out, src[end:]...)
	return out
}

func expandLineSpan(src []byte, start, end int) (int, int) {
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	for end < len(src) && src[end] != '\n' {
		end++
	}
	if end < len(src) && src[end] == '\n' {
		end++
	}
	return start, end
}

func unifiedDiff(file, oldText, newText string) string {
	oldLines := strings.Split(strings.TrimSuffix(oldText, "\n"), "\n")
	newLines := strings.Split(strings.TrimSuffix(newText, "\n"), "\n")
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", file, file)
	i, j := 0, 0
	for i < len(oldLines) || j < len(newLines) {
		if i < len(oldLines) && j < len(newLines) && oldLines[i] == newLines[j] {
			i++
			j++
			continue
		}
		if i < len(oldLines) {
			fmt.Fprintf(&b, "-%s\n", oldLines[i])
			i++
		}
		if j < len(newLines) {
			fmt.Fprintf(&b, "+%s\n", newLines[j])
			j++
		}
	}
	return b.String()
}

func isSelectorIdent(expr ast.Expr, pkg, sel string) bool {
	s, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && id.Name == pkg && s.Sel.Name == sel
}

func isSelectorMethod(expr ast.Expr, sel string) bool {
	s, ok := expr.(*ast.SelectorExpr)
	return ok && s.Sel.Name == sel
}

func exprString(src []byte, fset *token.FileSet, e ast.Expr) string {
	start := fset.Position(e.Pos()).Offset
	end := fset.Position(e.End()).Offset
	if start >= 0 && end <= len(src) && start <= end {
		return string(bytes.TrimSpace(src[start:end]))
	}
	return ""
}

func rpcCallKind(expr ast.Expr) (string, bool) {
	if idx, ok := expr.(*ast.IndexListExpr); ok {
		expr = idx.X
	} else if idx, ok := expr.(*ast.IndexExpr); ok {
		expr = idx.X
	}
	s, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	id, ok := s.X.(*ast.Ident)
	if !ok || id.Name != "rpc" {
		return "", false
	}
	switch s.Sel.Name {
	case "Query", "Action", "Stream":
		return s.Sel.Name, true
	default:
		return "", false
	}
}

func rpcTypeArgs(src []byte, fset *token.FileSet, expr ast.Expr) (string, string) {
	if idx, ok := expr.(*ast.IndexListExpr); ok && len(idx.Indices) >= 2 {
		return exprString(src, fset, idx.Indices[0]), exprString(src, fset, idx.Indices[1])
	}
	return "", ""
}

func validateGoIdent(field, v string) error {
	if !token.IsIdentifier(v) || token.IsKeyword(v) {
		return fmt.Errorf("invalid %s %q: must be a non-keyword Go identifier", field, v)
	}
	return nil
}

func validateGoSelectorOrIdent(field, v string) error {
	if v == "" || strings.ContainsAny(v, "\x00 \t\r\n;/\\") {
		return fmt.Errorf("invalid %s %q: must be a Go identifier or selector expression", field, v)
	}
	expr, err := parser.ParseExpr(v)
	if err != nil || !isValidIdentOrSelectorAST(expr) {
		return fmt.Errorf("invalid %s %q: must be a Go identifier or selector expression", field, v)
	}
	return nil
}

func isValidIdentOrSelectorAST(e ast.Expr) bool {
	switch n := e.(type) {
	case *ast.Ident:
		return token.IsIdentifier(n.Name) && !token.IsKeyword(n.Name)
	case *ast.SelectorExpr:
		return isValidIdentOrSelectorAST(n.X) && token.IsIdentifier(n.Sel.Name) && !token.IsKeyword(n.Sel.Name)
	default:
		return false
	}
}

func validateGoTypeExpr(field, v string) error {
	if v == "" || strings.ContainsAny(v, "\x00\r\n;") || strings.Contains(v, "//") || strings.Contains(v, "/*") {
		return fmt.Errorf("invalid %s %q: forbidden characters in Go type expression", field, v)
	}
	expr, err := parser.ParseExpr(v)
	if err != nil || !isValidGoTypeAST(expr) {
		return fmt.Errorf("invalid %s %q: must be a valid Go type expression", field, v)
	}
	return nil
}

func isValidGoTypeAST(e ast.Expr) bool {
	switch n := e.(type) {
	case *ast.Ident:
		return token.IsIdentifier(n.Name) && !token.IsKeyword(n.Name)
	case *ast.SelectorExpr:
		return isValidIdentOrSelectorAST(n.X) && token.IsIdentifier(n.Sel.Name) && !token.IsKeyword(n.Sel.Name)
	case *ast.StarExpr:
		return isValidGoTypeAST(n.X)
	case *ast.ArrayType:
		if n.Len != nil {
			lit, ok := n.Len.(*ast.BasicLit)
			if !ok || lit.Kind != token.INT {
				return false
			}
		}
		return isValidGoTypeAST(n.Elt)
	case *ast.MapType:
		return isValidGoTypeAST(n.Key) && isValidGoTypeAST(n.Value)
	case *ast.IndexExpr:
		return isValidGoTypeAST(n.X) && isValidGoTypeAST(n.Index)
	case *ast.IndexListExpr:
		if !isValidGoTypeAST(n.X) || len(n.Indices) == 0 {
			return false
		}
		for _, idx := range n.Indices {
			if !isValidGoTypeAST(idx) {
				return false
			}
		}
		return true
	case *ast.StructType:
		return !n.Incomplete && (n.Fields == nil || len(n.Fields.List) == 0)
	default:
		return false
	}
}

func hasTrailingComma(between []byte) bool {
	var s scanner.Scanner
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(between))
	s.Init(file, between, nil, 0)
	for {
		_, tok, _ := s.Scan()
		if tok == token.EOF {
			return false
		}
		if tok == token.COMMA {
			return true
		}
	}
}
