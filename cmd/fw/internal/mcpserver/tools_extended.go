package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

var reWasmFuncIndex = regexp.MustCompile(`(?:wasm-)?func(?:tion)?\[(\d+)\]`)

type errorCodeEntry struct {
	Code        string `json:"code"`
	Family      string `json:"family"`
	Recoverable bool   `json:"recoverable"`
	Headline    string `json:"headline"`
	Remediation string `json:"remediation"`
}

type symbolMatch struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// registerExtendedTools registers CLI-parity MCP tools covering export,
// HTML/JSX import, doclint, Wasm symbolication, reproducible builds,
// project scaffolding, and FW-* error-code lookup.
func (s *Server) registerExtendedTools() {
	s.registerTool(toolDef{
		Name:        "fw_export",
		Description: "Export static/CDN deployment bundle (nginx, caddy, cloudflare, netlify, vercel, s3, github-pages) inside project dir",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId":           strProp("Active write leaseId"),
			"target":            strProp("Export target: nginx, caddy, cloudflare, netlify, vercel, s3, or github-pages"),
			"outDir":            strProp("Output directory relative to project root (default dist/export)"),
			"precompressedEdge": boolProp("Emit precompressed edge middleware and retain .br/.gz/.zst sidecars"),
			"allowCSRFallback":  boolProp("Allow export when features.ssrMode is not csr"),
			"apiOrigin":         strProp("API origin URL for s3 upload-plan.json"),
		}, "target"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			target, _ := args["target"].(string)
			if target == "" {
				return toolErr("FW-MCP-INVALID-ARGS", "target is required", "Specify nginx, caddy, cloudflare, netlify, vercel, s3, or github-pages.", false, nil), nil
			}
			outDir, _ := args["outDir"].(string)
			if strings.TrimSpace(outDir) == "" {
				outDir = "dist/export"
			}
			outAbs, relOut, err := s.resolveProjectPath(outDir)
			if err != nil {
				return toolErr("FW-MCP-PATH-ESCAPE", err.Error(), "Provide an outDir inside the project directory.", false, nil), nil
			}

			cfg, rev, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			distRel := cfg.App.OutDir
			if distRel == "" {
				distRel = "dist"
			}
			distAbs, _, err := s.resolveProjectPath(distRel)
			if err != nil {
				return toolErr("FW-MCP-PATH-ESCAPE", err.Error(), "Configure output.dir inside the project directory.", false, nil), nil
			}

			precompressedEdge, _ := args["precompressedEdge"].(bool)
			allowCSRFallback, _ := args["allowCSRFallback"].(bool)
			apiOrigin, _ := args["apiOrigin"].(string)

			publicAbs := ""
			if cfg.App.PublicDir != "" {
				publicAbs, _, err = s.resolveProjectPath(cfg.App.PublicDir)
				if err != nil {
					return toolErr("FW-MCP-PATH-ESCAPE", err.Error(), "Configure app.publicDir inside the project directory.", false, nil), nil
				}
			}

			res, err := builder.Export(builder.ExportOptions{
				DistDir:           distAbs,
				PublicDir:         publicAbs,
				OutDir:            outAbs,
				Target:            target,
				Config:            cfg,
				PrecompressedEdge: precompressedEdge,
				AllowCSRFallback:  allowCSRFallback,
				APIOrigin:         apiOrigin,
			})
			if err != nil {
				return toolErr("FW-MCP-EXPORT", err.Error(), "Check target, features.ssrMode (or allowCSRFallback), and outDir.", false, nil), nil
			}
			res.OutDir = filepath.ToSlash(relOut)
			return toolOK(rev, res), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_import_html",
		Description: "Convert static HTML5/JSX snippet or project file into pure-Go h.* and css.Style code",
		InputSchema: objSchema(map[string]any{
			"html": strProp("Inline HTML5 or JSX snippet to convert"),
			"file": strProp("Project-relative path to an HTML/JSX file to convert"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			htmlStr, _ := args["html"].(string)
			fileArg, _ := args["file"].(string)

			var (
				res tools.ImportResult
				err error
			)
			switch {
			case strings.TrimSpace(fileArg) != "":
				_, relPath, pathErr := s.resolveProjectPath(fileArg)
				if pathErr != nil {
					return toolErr("FW-MCP-PATH-ESCAPE", pathErr.Error(), "Provide a file path inside the project directory.", false, nil), nil
				}
				root, rootErr := s.openProjectRoot()
				if rootErr != nil {
					return toolErr("FW-MCP-IMPORT", rootErr.Error(), "Verify the project directory is readable.", false, nil), nil
				}
				rawHTML, readErr := root.ReadFile(filepath.ToSlash(relPath))
				_ = root.Close()
				if readErr != nil {
					err = fmt.Errorf("read %q: %w", relPath, readErr)
				} else {
					res, err = tools.ConvertMarkup(filepath.ToSlash(relPath), string(rawHTML))
				}
			case strings.TrimSpace(htmlStr) != "":
				res, err = tools.ConvertMarkup("inline.html", htmlStr)
			default:
				return toolErr("FW-MCP-INVALID-ARGS", "either html or file must be provided", "Pass an html string or a project-relative file path.", false, nil), nil
			}
			if err != nil {
				return toolErr("FW-MCP-IMPORT", err.Error(), "Verify the input file exists and is readable.", false, nil), nil
			}

			todos := res.Todos
			if todos == nil {
				todos = []string{}
			}
			warnings := []string{}
			if len(todos) > 0 {
				warnings = append(warnings, fmt.Sprintf("%d TODO(fw-import) item(s) require manual conversion", len(todos)))
			}
			data := map[string]any{
				"sourceFile":        res.SourceFile,
				"goCode":            res.GoCode,
				"convertedElements": res.Converted,
				"todoCount":         res.TodoCount,
				"todos":             todos,
				"warnings":          warnings,
			}
			return toolOK(sha256Revision([]byte(res.GoCode)), data, warnings...), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_doclint",
		Description: "Run 5-pillar documentation lint across markdown files (links, flags, Go syntax, CLI commands, FW-* codes)",
		InputSchema: objSchema(map[string]any{
			"rootDir": strProp("Optional directory relative to project root (defaults to project root)"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			rootArg, _ := args["rootDir"].(string)
			targetDir := s.effectiveProjectDir()
			if strings.TrimSpace(rootArg) != "" {
				absDir, _, err := s.resolveProjectPath(rootArg)
				if err != nil {
					return toolErr("FW-MCP-PATH-ESCAPE", err.Error(), "Provide a rootDir inside the project directory.", false, nil), nil
				}
				targetDir = absDir
			}

			res, err := tools.RunDocLint(targetDir, nil)
			if err != nil {
				return toolErr("FW-MCP-DOCLINT", err.Error(), "Verify rootDir exists and is readable.", false, nil), nil
			}
			diags := res.Diagnostics
			if diags == nil {
				diags = []diag.Diagnostic{}
			}
			return toolOK("", map[string]any{
				"ok":           len(diags) == 0,
				"filesScanned": res.FilesChecked,
				"diagnostics":  diags,
			}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_symbolicate",
		Description: "Symbolicate a Wasm stack trace against a post-wasm-opt .sym.json map and classify into 3 buckets",
		InputSchema: objSchema(map[string]any{
			"symFile": strProp("Project-relative path to .sym.json symbol map"),
			"trace":   strProp("Raw Go/Wasm stack trace"),
		}, "symFile", "trace"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			symFile, _ := args["symFile"].(string)
			trace, _ := args["trace"].(string)
			if strings.TrimSpace(symFile) == "" || strings.TrimSpace(trace) == "" {
				return toolErr("FW-MCP-INVALID-ARGS", "symFile and trace are required", "Provide both symFile and trace.", false, nil), nil
			}

			_, symRel, err := s.resolveProjectPath(symFile)
			if err != nil {
				return toolErr("FW-MCP-PATH-ESCAPE", err.Error(), "Provide a symFile inside the project directory.", false, nil), nil
			}
			root, rootErr := s.openProjectRoot()
			if rootErr != nil {
				return toolErr("FW-MCP-SYMBOLICATE", fmt.Sprintf("open project root: %v", rootErr), "Check project directory permissions.", false, nil), nil
			}
			rawSym, err := root.ReadFile(filepath.ToSlash(symRel))
			_ = root.Close()
			if err != nil {
				return toolErr("FW-MCP-SYMBOLICATE", fmt.Sprintf("read symFile: %v", err), "Check that symFile exists.", false, nil), nil
			}
			var sm diag.SymbolMap
			if err := json.Unmarshal(rawSym, &sm); err != nil {
				return toolErr("FW-MCP-SYMBOLICATE", fmt.Sprintf("parse symFile: %v", err), "Ensure symFile is valid .sym.json.", false, nil), nil
			}

			seen := make(map[int]bool)
			resolved := make([]symbolMatch, 0)
			symbolicated := reWasmFuncIndex.ReplaceAllStringFunc(trace, func(match string) string {
				sub := reWasmFuncIndex.FindStringSubmatch(match)
				if len(sub) != 2 {
					return match
				}
				idx, convErr := strconv.Atoi(sub[1])
				if convErr != nil {
					return match
				}
				name, ok := sm.Functions[idx]
				if !ok {
					return match
				}
				if !seen[idx] {
					seen[idx] = true
					resolved = append(resolved, symbolMatch{Index: idx, Name: name})
				}
				return name
			})

			buckets := diag.ClassifyStack(symbolicated)
			return toolOK(sha256Revision(rawSym), map[string]any{
				"symFile":           filepath.ToSlash(symRel),
				"symbolicatedTrace": symbolicated,
				"resolved":          resolved,
				"buckets":           buckets,
			}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_reprobuild",
		Description: "Verify deterministic Wasm builds by compiling twice and comparing SHA-256 digests",
		InputSchema: objSchema(map[string]any{
			"pkg": strProp("Optional client package override (defaults to fw.json app.clientPkg or ./cmd/client)"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, rev, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			if pkg, _ := args["pkg"].(string); strings.TrimSpace(pkg) != "" {
				trimmed := strings.TrimSpace(pkg)
				if err := config.ValidatePackagePath(trimmed); err != nil {
					return toolErr("FW-MCP-INVALID-ARGS", err.Error(), "Provide a valid Go package path without leading '-' or '..' segments.", false, nil), nil
				}
				cfg.App.ClientPkg = trimmed
			}
			res, err := tools.RunReproBuild(ctx, s.effectiveProjectDir(), cfg)
			if err != nil {
				return toolErr("FW-MCP-REPROBUILD", err.Error(), "Ensure Go Wasm build succeeds in projectDir.", false, nil), nil
			}
			return toolOK(rev, map[string]any{
				"reproducible": res.Reproducible,
				"sha256Run1":   res.HashA,
				"sha256Run2":   res.HashB,
			}), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_scaffold_new",
		Description:    "Preview or scaffold a canonical GoWebFrameWerks starter project inside projectDir",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId (not required when dryRun=true)"),
			"name":    strProp("New project directory name (single path segment, no separators)"),
			"dryRun":  boolProp("Preview files that would be created without writing to disk"),
		}, "name"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			dryRun, _ := args["dryRun"].(bool)
			if name == "" || strings.ContainsAny(name, `/\:*?"<>|`) || strings.Contains(name, "..") {
				return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("invalid project name %q", name), "Use a simple directory name without path separators or '..'.", false, nil), nil
			}

			baseDir := s.effectiveProjectDir()
			if _, relTarget, err := s.resolveProjectPath(name); err != nil || relTarget == "." {
				return toolErr("FW-MCP-PATH-ESCAPE", fmt.Sprintf("invalid project target %q", name), "Project must be created as a subdirectory of projectDir.", false, nil), nil
			}

			if dryRun {
				targetAbs := filepath.Join(baseDir, name)
				if _, err := os.Stat(targetAbs); err == nil {
					return toolErr("FW-MCP-SCAFFOLD-EXISTS", fmt.Sprintf("target directory %q already exists", name), "Choose a different project name.", false, nil), nil
				}
				return toolOK("", map[string]any{
					"dryRun":     true,
					"projectDir": filepath.ToSlash(name),
					"moduleName": strings.ToLower(strings.ReplaceAll(name, " ", "-")),
					"files": []string{
						"fw.json",
						"go.mod",
						"assets.go",
						"shared/rpc.go",
						"ui/app.go",
						"cmd/client/main.go",
						"cmd/server/main.go",
						"dist/.gitkeep",
					},
				}), nil
			}

			res, err := tools.ScaffoldProject(baseDir, name)
			if err != nil {
				return toolErr("FW-MCP-SCAFFOLD", err.Error(), "Check that the target directory does not already exist.", false, nil), nil
			}
			res.ProjectDir = filepath.ToSlash(name)
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_error_code_lookup",
		Description: "Look up canonical FW-* error codes (headline, family, recoverable, remediation) from docs/error-codes.md or built-in catalog",
		InputSchema: objSchema(map[string]any{
			"code":   strProp("Optional exact FW-* error code (e.g. FW-RX-CYCLE)"),
			"family": strProp("Optional family filter (e.g. rx, parallel, hydrate, ssr, router, rpc, sec, build, mcp, vet, conc)"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			codeFilter := strings.ToUpper(strings.TrimSpace(strArg(args, "code")))
			familyFilter := strings.ToLower(strings.TrimSpace(strArg(args, "family")))

			catalog, source := s.loadErrorCodeCatalog()
			matches := make([]errorCodeEntry, 0, len(catalog))
			for _, entry := range catalog {
				if codeFilter != "" && !strings.EqualFold(entry.Code, codeFilter) {
					continue
				}
				if familyFilter != "" && !strings.EqualFold(entry.Family, familyFilter) {
					continue
				}
				matches = append(matches, entry)
			}

			if codeFilter != "" && len(matches) == 0 {
				return toolErr("FW-MCP-ERRCODE-NOT-FOUND", fmt.Sprintf("unknown error code %q", codeFilter), "Omit code or filter by family to list available FW-* codes.", false, nil), nil
			}
			return toolOK("", map[string]any{
				"source": source,
				"count":  len(matches),
				"codes":  matches,
			}), nil
		},
	})
}

func (s *Server) effectiveProjectDir() string {
	if s.opts.ProjectDir != "" {
		return s.opts.ProjectDir
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func (s *Server) resolveProjectPath(p string) (string, string, error) {
	if strings.ContainsRune(p, 0) {
		return "", "", fmt.Errorf("path %q contains forbidden NUL byte", p)
	}
	baseAbs, err := filepath.Abs(s.effectiveProjectDir())
	if err != nil {
		return "", "", err
	}
	baseReal, err := evalPathWithSymlinks(baseAbs)
	if err != nil {
		return "", "", err
	}

	var targetAbs string
	if filepath.IsAbs(p) {
		targetAbs = filepath.Clean(p)
	} else {
		targetAbs = filepath.Clean(filepath.Join(baseAbs, p))
	}
	relLex, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil {
		return "", "", err
	}
	if relLex == ".." || strings.HasPrefix(relLex, ".."+string(filepath.Separator)) || filepath.IsAbs(relLex) {
		return "", "", fmt.Errorf("path %q escapes project directory", p)
	}

	targetForEval := targetAbs
	if !filepath.IsAbs(p) {
		targetForEval = filepath.Clean(filepath.Join(baseReal, relLex))
	}
	targetReal, err := evalPathWithSymlinks(targetForEval)
	if err != nil {
		return "", "", fmt.Errorf("path %q escapes project directory: %w", p, err)
	}
	relReal, err := filepath.Rel(baseReal, targetReal)
	if err != nil {
		return "", "", err
	}
	if relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) || filepath.IsAbs(relReal) {
		return "", "", fmt.Errorf("path %q escapes project directory via symlink", p)
	}
	if err := verifyRootConfinement(baseReal, relReal); err != nil {
		return "", "", fmt.Errorf("path %q escapes project directory: %w", p, err)
	}
	return targetReal, relReal, nil
}

func verifyRootConfinement(baseReal, relReal string) error {
	if relReal == "." || relReal == "" {
		return nil
	}
	root, err := os.OpenRoot(baseReal)
	if err != nil {
		return err
	}
	defer root.Close()

	curr := filepath.ToSlash(relReal)
	for curr != "." && curr != "" {
		_, statErr := root.Stat(curr)
		if statErr == nil {
			return nil
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		lastSlash := strings.LastIndexByte(curr, '/')
		if lastSlash < 0 {
			break
		}
		curr = curr[:lastSlash]
	}
	return nil
}

func evalPathWithSymlinks(absPath string) (string, error) {
	curr := absPath
	var tail []string
	for {
		realPath, err := filepath.EvalSymlinks(curr)
		if err == nil {
			if len(tail) == 0 {
				return realPath, nil
			}
			for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
				tail[i], tail[j] = tail[j], tail[i]
			}
			parts := append([]string{realPath}, tail...)
			return filepath.Join(parts...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if fi, lerr := os.Lstat(curr); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("dangling symlink at %q", curr)
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return "", err
		}
		tail = append(tail, filepath.Base(curr))
		curr = parent
	}
}

func strArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

func (s *Server) loadErrorCodeCatalog() ([]errorCodeEntry, string) {
	if entries, path := parseErrorCodesMarkdown(s.effectiveProjectDir()); len(entries) > 0 {
		return entries, path
	}
	out := make([]errorCodeEntry, len(builtinErrorCodes))
	copy(out, builtinErrorCodes)
	return out, "builtin"
}

func parseErrorCodesMarkdown(startDir string) ([]errorCodeEntry, string) {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return nil, ""
	}
	for i := 0; i < 6; i++ {
		candidate := filepath.Join(dir, "docs", "error-codes.md")
		raw, readErr := os.ReadFile(candidate)
		if readErr == nil {
			entries := parseErrorCodesTable(string(raw))
			if len(entries) > 0 {
				return entries, "docs/error-codes.md"
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil, ""
}

func parseErrorCodesTable(md string) []errorCodeEntry {
	var out []errorCodeEntry
	for _, line := range strings.Split(md, "\n") {
		trim := strings.TrimSpace(line)
		if !strings.HasPrefix(trim, "|") {
			continue
		}
		parts := strings.Split(strings.Trim(trim, "|"), "|")
		if len(parts) < 5 {
			continue
		}
		code := strings.Trim(strings.TrimSpace(parts[0]), "`")
		if !strings.HasPrefix(code, "FW-") {
			continue
		}
		family := strings.Trim(strings.TrimSpace(parts[1]), "`")
		recStr := strings.ToLower(strings.TrimSpace(parts[2]))
		recoverable := recStr == "true"
		headline := strings.TrimSpace(parts[3])
		remediation := strings.TrimSpace(parts[4])
		out = append(out, errorCodeEntry{
			Code:        code,
			Family:      family,
			Recoverable: recoverable,
			Headline:    headline,
			Remediation: remediation,
		})
	}
	return out
}

var builtinErrorCodes = []errorCodeEntry{
	{"FW-RX-CYCLE", "rx", false, "Reactive flush cycle limit exceeded", "Break the circular Signal.Set inside Effect or guard with equality checks."},
	{"FW-RX-STALE-TRACK", "rx", false, "Signal.Get called with nil or escaped *rx.Track", "Use sig.Get(t) only synchronously inside the reactive closure that received t, or call sig.Peek() / sig.Get(rx.Untracked())."},
	{"FW-RX-MEMO-WRITE", "rx", false, "Signal.Set called inside rx.Memo computation", "Memos must be pure derived computations; move side-effect writes into rx.Effect or event handlers."},
	{"FW-RX-DUP-KEY", "rx", true, "Duplicate key in rx.KeyedList", "Ensure keyFn returns a unique key per row."},
	{"FW-RX-NO-OWNER", "rx", false, "Reactive scope requires an rx.Owner", "Pass the component or branch ctx carrying an active rx.Owner."},

	{"FW-PARALLEL-NO-POOL", "parallel", false, "Worker booted without an app.ParallelRunner", "Register app.WithParallel(parallel.NewPool(reg)) in app.New."},
	{"FW-PARALLEL-DUP-TASK", "parallel", false, "Duplicate or invalid parallel task name", "Use a unique valid task identifier in parallel.Define / DefineStream."},
	{"FW-PARALLEL-WORKER-DIED", "parallel", true, "Parallel worker crashed or terminated unexpectedly", "Check worker panic logs; the pool restarts crashed workers automatically."},
	{"FW-PARALLEL-COI-REQUIRED", "parallel", true, "SharedArrayBuffer requires cross-origin isolation", "Enable app.WithCrossOriginIsolation() or use parallel.Bytes (Transferable)."},

	{"FW-HYDRATE-MISMATCH", "hydrate", true, "SSR DOM did not match client hydration tree", "Ensure SSR and initial client render produce identical markup and avoid browser-only branches during initial mount."},
	{"FW-HYDRATE-VERSION-SKEW", "hydrate", true, "SSR build hash differs from loaded Wasm binary", "Falling back to clean CSR mount; reload page to sync client and server versions."},
	{"FW-HYDRATE-BOOT-CORRUPT", "hydrate", true, "Invalid __fw_boot JSON payload", "Inspect server boot serialization for malformed JSON."},
	{"FW-HYDRATE-MISSING-ROOT", "hydrate", false, "Mount target selector not found in DOM", "Ensure the document contains the target mount element (e.g. #app)."},
	{"FW-SSR-HEADERS-FLUSHED", "ssr", true, "Attempted to write cookies or headers after streaming flush", "Move rpc.SetCookie / rpc.ResponseHeader into a blocking router.Loaded loader or guard."},
	{"FW-SSR-HEAD-FLUSHED", "ssr", true, "head.* invoked inside a deferred Suspense branch after flush", "Place SEO head.* tags outside deferred h.Suspense boundaries."},

	{"FW-ROUTER-CONFLICT", "router", false, "Conflicting route patterns in router.Mux", "Disambiguate overlapping route patterns following Go net/http.ServeMux precedence."},
	{"FW-ROUTER-REDIRECT-LOOP", "router", true, "Router exceeded maximum redirect depth (8)", "Check guard redirect conditions to prevent cyclic redirects."},
	{"FW-ROUTER-HASH-WITH-SSR", "router", false, "router.WithHashMode cannot be combined with SSR", "Use History mode for SSR or set ssrMode to csr for Hash mode."},

	{"FW-RPC-UNREGISTERED", "rpc", false, "Registered RPC contract has no server handler", "Attach a server handler with rpc.Handle(app, proc, fn) before calling a.Handler()."},
	{"FW-RPC-DUP-NAME", "rpc", false, "Duplicate RPC procedure name in registry", "Assign a unique name to each rpc.Query, rpc.Action, or rpc.Stream."},
	{"FW-RPC-INVALID-NAME", "rpc", false, "Invalid RPC procedure name", "Names must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$."},
	{"FW-RPC-ACTION-IN-SSR", "rpc", true, "rpc.Action called during SSR GET render", "Only rpc.Query may run during SSR; invoke rpc.Action from client events."},
	{"FW-RPC-CSRF", "rpc", true, "Cross-origin RPC request blocked by CSRF protection", "Ensure requests originate from a trusted origin with matching Content-Type."},
	{"FW-RPC-TOO-LARGE", "rpc", true, "RPC request body exceeded MaxBodyBytes limit", "Reduce payload size or configure rpc.WithMaxBodyBytes."},
	{"FW-RPC-TIMEOUT", "rpc", true, "RPC handler exceeded execution timeout", "Optimize the handler or configure rpc.WithTimeout."},
	{"FW-RPC-BAD-REQUEST", "rpc", true, "Malformed RPC request payload", "Verify client and server request DTO schemas match."},
	{"FW-RPC-INTERNAL", "rpc", true, "Internal server error during RPC execution", "Inspect server logs using the returned request_id."},
	{"FW-RPC-UNAUTHORIZED", "rpc", true, "RPC request was not authorized (HTTP 401)", "Re-authenticate or supply valid credentials and retry."},
	{"FW-RPC-NOT-FOUND", "rpc", true, "RPC endpoint or procedure was not found (HTTP 404)", "Check the endpoint URL/prefix and that the server registers this procedure."},
	{"FW-RPC-RATE-LIMITED", "rpc", true, "RPC request was rate limited (HTTP 429)", "Respect Retry-After if present and retry with backoff."},
	{"FW-RPC-UNAVAILABLE", "rpc", true, "RPC service is temporarily unavailable (HTTP 503)", "Retry after a short backoff or check upstream health."},

	{"FW-SEC-UNSAFE-URL", "sec", true, "Blocked disallowed URL protocol", "Use http, https, mailto, tel, or relative URLs (or explicit h.UnsafeURL if audited)."},
	{"FW-SEC-UNSAFE-ATTR", "sec", true, "Blocked unsafe HTML attribute (on*, srcdoc, or style)", "Use typed h.Click/h.Submit/h.On event builders instead of raw on* attributes, and css.Style / css.CustomProp or data-* attributes instead of inline style."},
	{"FW-SEC-CSP-VIOLATION", "sec", true, "Content Security Policy violation detected", "Avoid inline scripts/styles; use css.Style/Bind* and nonce-bearing tags."},
	{"FW-SEC-RAW-CSS-ESCAPE", "sec", true, "Rejected unsafe characters in CSS custom property or raw declaration", "Remove ';', '{', '}', '</style', or disallowed url() values."},

	{"FW-BUILD-TYPE", "build", true, "Go type or compilation error", "Inspect the reported file:line and hint."},
	{"FW-BUILD-TINYGO-SCHEDULER", "build", false, "TinyGo -scheduler=none incompatible with async packages", "Use -scheduler=asyncify or remove goroutine/RPC/Resource/parallel imports."},
	{"FW-MCP-AMBIGUOUS-TARGET", "mcp", true, "Ambiguous Go AST edit target", "Specify explicit file paths in fw.json targets."},
	{"FW-MCP-AST-VERIFY", "mcp", true, "Generated Go AST edit failed type verification", "Review the dryRun diff and fix target types."},
	{"FW-VET-GLOBAL-SIGNAL", "vet", true, "Package-level mutable rx.Signal in shared/SSR package", "Move signal into a component struct or request-scoped rx.Provide."},

	{"FW-CONC-PANIC", "conc", true, "Recovered panic inside app.Go or event boundary", "Fix the panic root cause; ErrorBoundary contained the crash."},
	{"FW-CONC-LEAK", "conc", true, "Leaked reactive Owner, JS listener, worker, or goroutine detected", "Ensure async resources attach to component ctx and release on disposal."},
}
