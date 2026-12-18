package mcpserver

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type parallelEntry struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Registry string `json:"registry"`
}

func (s *Server) registerI18nAndParallelTools() {
	s.registerTool(toolDef{
		Name:        "fw_i18n_audit",
		Description: "Audit i18n AddMessages/AddPlurals literals across Go files and report missing keys per locale",
		InputSchema: objSchema(map[string]any{
			"dir": strProp("Optional relative directory to scan (default project root)"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			dir, _ := args["dir"].(string)
			res, err := s.auditI18n(dir)
			if err != nil {
				return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_i18n_add_key",
		Description:    "Insert or update a translation key in an i18n.AddMessages literal (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision of target file"),
			"file":             strProp("Relative path to target Go file"),
			"locale":           strProp("Target locale tag e.g. es"),
			"key":              strProp("Message key e.g. greeting"),
			"value":            strProp("Message value e.g. Hola"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "file", "locale", "key", "value"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			file, _ := args["file"].(string)
			locale, _ := args["locale"].(string)
			key, _ := args["key"].(string)
			value, _ := args["value"].(string)
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateI18nAddKey(file, locale, key, value, expRev, dryRun)
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_parallel_list",
		Description: "List parallel.Define and parallel.DefineStream registrations discovered via Go AST",
		InputSchema: objSchema(map[string]any{
			"dir": strProp("Optional relative directory to scan (default project root)"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			dir, _ := args["dir"].(string)
			tasks, err := s.scanParallelTasks(dir)
			if err != nil {
				return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
			}
			return toolOK("", map[string]any{"tasks": tasks}), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_parallel_create",
		Description:    "Add a typed parallel.Define or parallel.DefineStream declaration and handler stub (supports dryRun)",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision of target file"),
			"file":             strProp("Relative path to target Go file"),
			"registry":         strProp("Registry expression e.g. Reg"),
			"varName":          strProp("Go variable name e.g. IndexDocs"),
			"taskName":         strProp("Wire task name e.g. indexDocs"),
			"kind":             strProp("Task kind: task or stream (default task)"),
			"inType":           strProp("Input Go type (default struct{})"),
			"outType":          strProp("Output Go type (default struct{})"),
			"dryRun":           boolProp("Return unified diff without writing"),
		}, "file", "registry", "varName", "taskName"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			file, _ := args["file"].(string)
			registry, _ := args["registry"].(string)
			varName, _ := args["varName"].(string)
			taskName, _ := args["taskName"].(string)
			kind, _ := args["kind"].(string)
			if kind == "" {
				kind = "task"
			}
			inType, _ := args["inType"].(string)
			if inType == "" {
				inType = "struct{}"
			}
			outType, _ := args["outType"].(string)
			if outType == "" {
				outType = "struct{}"
			}
			dryRun, _ := args["dryRun"].(bool)
			expRev, _ := args["expectedRevision"].(string)
			return s.mutateParallelCreate(file, registry, varName, taskName, kind, inType, outType, expRev, dryRun)
		},
	})
}

func normalizeRootSubdir(dir string) (string, error) {
	if dir == "" || dir == "." {
		return ".", nil
	}
	if filepath.IsAbs(dir) {
		return "", fmt.Errorf("dir %q must be relative to project root", dir)
	}
	cleaned := filepath.ToSlash(filepath.Clean(dir))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("dir %q escapes project root", dir)
	}
	return cleaned, nil
}

func (s *Server) walkProjectGoFiles(dir string, fn func(relPath string, src []byte, fset *token.FileSet, f *ast.File) error) error {
	startDir, err := normalizeRootSubdir(dir)
	if err != nil {
		return err
	}
	root, err := s.openProjectRoot()
	if err != nil {
		return err
	}
	defer root.Close()

	rootFS := root.FS()
	return fs.WalkDir(rootFS, startDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if path != startDir && (name == ".git" || name == ".fw" || name == "node_modules" || name == "dist" || name == "vendor") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		src, err := fs.ReadFile(rootFS, path)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			return err
		}
		return fn(filepath.ToSlash(path), src, fset, f)
	})
}

func (s *Server) auditI18n(dir string) (map[string]any, error) {
	keysByLocale := make(map[string]map[string]bool)
	var firstLocale string

	err := s.walkProjectGoFiles(dir, func(_ string, _ []byte, _ *token.FileSet, f *ast.File) error {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			if !isSelectorMethod(call.Fun, "AddMessages") && !isSelectorMethod(call.Fun, "AddPlurals") {
				return true
			}
			locLit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || locLit.Kind != token.STRING {
				return true
			}
			locale, err := strconv.Unquote(locLit.Value)
			if err != nil || locale == "" {
				return true
			}
			cl, ok := call.Args[1].(*ast.CompositeLit)
			if !ok {
				return true
			}
			if firstLocale == "" {
				firstLocale = locale
			}
			set := keysByLocale[locale]
			if set == nil {
				set = make(map[string]bool)
				keysByLocale[locale] = set
			}
			for _, elt := range cl.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				kLit, ok := kv.Key.(*ast.BasicLit)
				if !ok || kLit.Kind != token.STRING {
					continue
				}
				k, err := strconv.Unquote(kLit.Value)
				if err == nil {
					set[k] = true
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	locales := make([]string, 0, len(keysByLocale))
	for loc := range keysByLocale {
		locales = append(locales, loc)
	}
	slices.Sort(locales)

	defaultLocale := ""
	if _, hasEN := keysByLocale["en"]; hasEN {
		defaultLocale = "en"
	} else if firstLocale != "" {
		defaultLocale = firstLocale
	}

	defaultKeys := keysByLocale[defaultLocale]
	missingByLocale := make(map[string][]string)
	for _, loc := range locales {
		if loc == defaultLocale {
			continue
		}
		locKeys := keysByLocale[loc]
		var missing []string
		for k := range defaultKeys {
			if !locKeys[k] {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			slices.Sort(missing)
			missingByLocale[loc] = missing
		}
	}

	return map[string]any{
		"locales":         locales,
		"defaultLocale":   defaultLocale,
		"missingByLocale": missingByLocale,
		"totalKeys":       len(defaultKeys),
	}, nil
}

func (s *Server) mutateI18nAddKey(file, locale, key, value, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	if file == "" || locale == "" || key == "" {
		return toolErr("FW-MCP-AST", "file, locale, and key are required", "", false, nil), nil
	}
	src, err := s.readRootFile(file)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}

	var matchedMaps []*ast.CompositeLit
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 || !isSelectorMethod(call.Fun, "AddMessages") {
			return true
		}
		locLit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || locLit.Kind != token.STRING {
			return true
		}
		loc, err := strconv.Unquote(locLit.Value)
		if err != nil || loc != locale {
			return true
		}
		if cl, ok := call.Args[1].(*ast.CompositeLit); ok {
			matchedMaps = append(matchedMaps, cl)
		}
		return true
	})

	if len(matchedMaps) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple AddMessages(%q, ...) calls found in %s", locale, file), "Keep a single AddMessages block per locale in the target file.", false, nil), nil
	}
	if len(matchedMaps) == 0 {
		return toolErr("FW-MCP-TARGET-NOT-FOUND", fmt.Sprintf("no AddMessages(%q, ...) call found in %s", locale, file), "", false, nil), nil
	}

	cl := matchedMaps[0]
	var keyMatches []*ast.KeyValueExpr
	for _, elt := range cl.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		kLit, ok := kv.Key.(*ast.BasicLit)
		if !ok || kLit.Kind != token.STRING {
			continue
		}
		if k, err := strconv.Unquote(kLit.Value); err == nil && k == key {
			keyMatches = append(keyMatches, kv)
		}
	}
	if len(keyMatches) > 1 {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", fmt.Sprintf("multiple entries for key %q in locale %q", key, locale), "", false, nil), nil
	}

	var edited []byte
	updated := false
	if len(keyMatches) == 1 {
		v := keyMatches[0].Value
		edited = applyByteEdit(src, fset.Position(v.Pos()).Offset, fset.Position(v.End()).Offset, []byte(strconv.Quote(value)))
		updated = true
	} else {
		rbraceOff := fset.Position(cl.Rbrace).Offset
		if len(cl.Elts) > 0 {
			lastEnd := fset.Position(cl.Elts[len(cl.Elts)-1].End()).Offset
			if !bytes.Contains(src[lastEnd:rbraceOff], []byte(",")) {
				entry := fmt.Sprintf(",\n\t%q: %q,\n", key, value)
				edited = applyByteEdit(src, lastEnd, rbraceOff, []byte(entry))
			} else {
				entry := fmt.Sprintf("\t%q: %q,\n", key, value)
				edited = applyByteEdit(src, rbraceOff, rbraceOff, []byte(entry))
			}
		} else {
			entry := fmt.Sprintf("\n\t%q: %q,\n", key, value)
			edited = applyByteEdit(src, rbraceOff, rbraceOff, []byte(entry))
		}
	}

	return s.finishASTEdit(file, src, edited, dryRun, map[string]any{
		"locale":  locale,
		"key":     key,
		"value":   value,
		"updated": updated,
	})
}

func (s *Server) scanParallelTasks(dir string) ([]parallelEntry, error) {
	out := []parallelEntry{}
	err := s.walkProjectGoFiles(dir, func(relPath string, src []byte, fset *token.FileSet, f *ast.File) error {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			kind, ok := parallelCallKind(call.Fun)
			if !ok {
				return true
			}
			reg := exprString(src, fset, call.Args[0])
			name := exprString(src, fset, call.Args[1])
			if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if unq, err := strconv.Unquote(lit.Value); err == nil {
					name = unq
				}
			}
			out = append(out, parallelEntry{
				Name:     name,
				Kind:     kind,
				File:     relPath,
				Line:     fset.Position(call.Pos()).Line,
				Registry: reg,
			})
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) mutateParallelCreate(file, registry, varName, taskName, kind, inType, outType, expRev string, dryRun bool) (mcpToolCallResult, *rpcError) {
	if file == "" || registry == "" || varName == "" || taskName == "" {
		return toolErr("FW-MCP-AST", "file, registry, varName, and taskName are required", "", false, nil), nil
	}
	if kind != "task" && kind != "stream" {
		return toolErr("FW-MCP-AST", fmt.Sprintf("invalid parallel kind %q: must be \"task\" or \"stream\"", kind), "", false, nil), nil
	}
	if err := validateGoIdent("varName", varName); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go variable identifier.", false, nil), nil
	}
	if err := validateGoSelectorOrIdent("registry", registry); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go identifier or selector for registry.", false, nil), nil
	}
	if err := validateGoTypeExpr("inType", inType); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go type expression for inType.", false, nil), nil
	}
	if err := validateGoTypeExpr("outType", outType); err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "Provide a valid Go type expression for outType.", false, nil), nil
	}
	src, err := s.readRootFile(file)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}
	if expRev != "" && expRev != sha256Revision(src) {
		return mcpToolCallResult{}, &rpcError{Code: CodeOptimisticLockConflict, Message: "expectedRevision mismatch"}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.ParseComments)
	if err != nil {
		return toolErr("FW-MCP-AST", err.Error(), "", false, nil), nil
	}

	var duplicateErr string
	ast.Inspect(f, func(n ast.Node) bool {
		if duplicateErr != "" {
			return false
		}
		if vs, ok := n.(*ast.ValueSpec); ok {
			for _, id := range vs.Names {
				if id.Name == varName {
					duplicateErr = fmt.Sprintf("variable %q already exists in %s", varName, file)
					return false
				}
			}
		}
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) >= 2 {
			if _, ok := parallelCallKind(call.Fun); ok {
				if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if unq, err := strconv.Unquote(lit.Value); err == nil && unq == taskName {
						duplicateErr = fmt.Sprintf("parallel task %q already exists in %s", taskName, file)
						return false
					}
				}
			}
		}
		return true
	})
	if duplicateErr != "" {
		return toolErr("FW-MCP-AMBIGUOUS-TARGET", duplicateErr, "", false, nil), nil
	}

	handlerName := parallelHandlerName(varName)
	var snippet string
	if kind == "stream" {
		snippet = fmt.Sprintf(
			"\nvar %s = parallel.DefineStream[%s, %s](%s, %q, %s)\n\nfunc %s(ctx context.Context, in %s, emit func(%s) error) error {\n\treturn nil\n}\n",
			varName, inType, outType, registry, taskName, handlerName,
			handlerName, inType, outType,
		)
	} else {
		snippet = fmt.Sprintf(
			"\nvar %s = parallel.Define[%s, %s](%s, %q, %s)\n\nfunc %s(ctx context.Context, in %s) (%s, error) {\n\tvar out %s\n\treturn out, nil\n}\n",
			varName, inType, outType, registry, taskName, handlerName,
			handlerName, inType, outType, outType,
		)
	}

	edited := append(append([]byte(nil), src...), []byte(snippet)...)
	return s.finishASTEdit(file, src, edited, dryRun, map[string]any{
		"varName":  varName,
		"taskName": taskName,
		"kind":     kind,
		"registry": registry,
		"inType":   inType,
		"outType":  outType,
	})
}

func parallelCallKind(expr ast.Expr) (string, bool) {
	if idx, ok := expr.(*ast.IndexListExpr); ok {
		expr = idx.X
	} else if idx, ok := expr.(*ast.IndexExpr); ok {
		expr = idx.X
	}
	if isSelectorIdent(expr, "parallel", "Define") {
		return "task", true
	}
	if isSelectorIdent(expr, "parallel", "DefineStream") {
		return "stream", true
	}
	return "", false
}

func parallelHandlerName(varName string) string {
	if varName == "" {
		return "handleTask"
	}
	r, size := utf8.DecodeRuneInString(varName)
	return "handle" + string(unicode.ToUpper(r)) + varName[size:]
}
