package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// SizeOptions configures `fw size` analysis and per-route budget overrides.
type SizeOptions struct {
	WasmPath     string
	RoutesDir    string
	RouteBudgets map[string]int64
}

// RouteSizeReport records raw/brotli byte measurements and budget status for a lazy-split route Wasm binary.
type RouteSizeReport struct {
	Route        string `json:"route"`
	File         string `json:"file"`
	RawBytes     int64  `json:"rawBytes"`
	BrotliBytes  int64  `json:"brotliBytes,omitempty"`
	BudgetBytes  int64  `json:"budgetBytes,omitempty"`
	BudgetMetric string `json:"budgetMetric,omitempty"`
	OverrunBytes int64  `json:"overrunBytes,omitempty"`
	BudgetPassed bool   `json:"budgetPassed"`
}

// PackageSize records attributed symbol bytes for a package.
type PackageSize struct {
	Package string `json:"package"`
	Bytes   int64  `json:"bytes"`
	Delta   int64  `json:"deltaBytes,omitempty"`
}

// SizeReport is the output of `fw size`.
type SizeReport struct {
	RawBytes     int64             `json:"rawBytes"`
	BrotliBytes  int64             `json:"brotliBytes,omitempty"`
	BudgetRaw    int64             `json:"budgetRawBytes"`
	BudgetBrotli int64             `json:"budgetBrotliBytes"`
	BudgetPassed bool              `json:"budgetPassed"`
	HeavyImports []string          `json:"heavyImports,omitempty"`
	Packages     []PackageSize     `json:"packages,omitempty"`
	Routes       []RouteSizeReport `json:"routes,omitempty"`
	Diagnostics  []diag.Diagnostic `json:"diagnostics,omitempty"`
	Warnings     []string          `json:"warnings,omitempty"`
}

var heavyWasmImports = []string{
	"reflect",
	"net/http",
	"encoding/json/v2",
	"fmt",
	"regexp",
}

// AnalyzeSize inspects a built Wasm artifact (or clientPkg), runs `go tool nm`
// attribution if a native/ELF/Mach-O/PE or Wasm symbol table is available,
// checks heavy imports, diffs fw-size-baseline.json, and enforces budgets.
func AnalyzeSize(ctx context.Context, projectDir string, cfg config.Config, wasmPath string) (SizeReport, error) {
	return AnalyzeSizeWithOptions(ctx, projectDir, cfg, SizeOptions{WasmPath: wasmPath})
}

// AnalyzeSizeWithOptions extends AnalyzeSize with explicit per-route budgets and routes directory overrides.
func AnalyzeSizeWithOptions(ctx context.Context, projectDir string, cfg config.Config, opts SizeOptions) (SizeReport, error) {
	wasmPath := opts.WasmPath
	rep := SizeReport{
		BudgetRaw:    cfg.Budgets.MaxWasmRawBytes,
		BudgetBrotli: cfg.Budgets.MaxWasmBrotliBytes,
		BudgetPassed: true,
	}

	var displayWasmFile string
	if wasmPath != "" {
		if strings.ContainsRune(wasmPath, 0) || strings.HasPrefix(strings.TrimSpace(wasmPath), "-") {
			return rep, fmt.Errorf("invalid wasmPath %q: flag injection or NUL byte blocked", wasmPath)
		}
		resolvedWasm := wasmPath
		if projectDir != "" {
			confined, err := resolveSizePathInProject(projectDir, wasmPath)
			if err != nil {
				return rep, err
			}
			resolvedWasm = confined
		}
		fi, err := os.Stat(resolvedWasm)
		if err != nil {
			return rep, fmt.Errorf("stat wasm %q: %w", wasmPath, err)
		}
		displayWasmFile = displaySizeRelPath(projectDir, resolvedWasm)
		rep.RawBytes = fi.Size()
		if brFi, err := os.Stat(resolvedWasm + ".br"); err == nil {
			rep.BrotliBytes = brFi.Size()
		}
		if pkgs, err := nmAttribution(ctx, resolvedWasm); err == nil {
			rep.Packages = pkgs
		}
	}

	// Check both graphs because development-only imports can disappear from the
	// production Wasm binary while still mattering to developers.
	if cfg.App.ClientPkg != "" && projectDir != "" {
		if err := config.ValidatePackagePath(cfg.App.ClientPkg); err != nil {
			return rep, fmt.Errorf("invalid clientPkg: %w", err)
		}
		for _, graph := range []struct {
			name string
			args []string
		}{{name: "untagged"}, {name: "production", args: []string{"-tags", "production"}}} {
			args := append([]string{"list", "-deps"}, graph.args...)
			args = append(args, cfg.App.ClientPkg)
			cmd := exec.CommandContext(ctx, "go", args...)
			cmd.Dir = projectDir
			cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
			if out, err := cmd.Output(); err == nil {
				deps := string(out)
				for _, h := range heavyWasmImports {
					for _, line := range strings.Split(deps, "\n") {
						if strings.TrimSpace(line) == h {
							rep.HeavyImports = append(rep.HeavyImports, h)
							rep.Warnings = append(rep.Warnings, fmt.Sprintf("heavy import %q present in %s Wasm dependency graph (%s)", h, cfg.App.ClientPkg, graph.name))
							break
						}
					}
				}
			}
		}
	}

	// Diff against fw-size-baseline.json if present.
	if projectDir != "" {
		if root, err := os.OpenRoot(projectDir); err == nil {
			if raw, err := root.ReadFile("fw-size-baseline.json"); err == nil {
				var base map[string]int64
				if json.Unmarshal(raw, &base) == nil {
					for i := range rep.Packages {
						if prev, ok := base[rep.Packages[i].Package]; ok {
							rep.Packages[i].Delta = rep.Packages[i].Bytes - prev
						}
					}
				}
			}
			_ = root.Close()
		}
	}

	if rep.BudgetRaw > 0 && rep.RawBytes > rep.BudgetRaw {
		rep.BudgetPassed = false
		msg := fmt.Sprintf("raw wasm size %d exceeds budget %d (+%d bytes)", rep.RawBytes, rep.BudgetRaw, rep.RawBytes-rep.BudgetRaw)
		rep.Warnings = append(rep.Warnings, msg)
		rep.Diagnostics = append(rep.Diagnostics, diag.Diagnostic{
			Code:     "FW-SIZE-BUDGET",
			Severity: "error",
			File:     displayWasmFile,
			Message:  msg,
			Hint:     "Trim heavy imports, or adjust budgets.maxWasmRawBytes in fw.json. wasm-opt shrinks the raw module, which does not always shrink the brotli download.",
			Docs:     "docs/error-codes.md#fw-size-budget",
		})
	}
	if rep.BudgetBrotli > 0 && rep.BrotliBytes > 0 && rep.BrotliBytes > rep.BudgetBrotli {
		rep.BudgetPassed = false
		msg := fmt.Sprintf("brotli wasm size %d exceeds budget %d (+%d bytes)", rep.BrotliBytes, rep.BudgetBrotli, rep.BrotliBytes-rep.BudgetBrotli)
		rep.Warnings = append(rep.Warnings, msg)
		brFile := displayWasmFile
		if brFile != "" {
			brFile += ".br"
		}
		rep.Diagnostics = append(rep.Diagnostics, diag.Diagnostic{
			Code:     "FW-SIZE-BUDGET",
			Severity: "error",
			File:     brFile,
			Message:  msg,
			Hint:     "Trim heavy imports, or adjust budgets.maxWasmBrotliBytes in fw.json. The release keeps whichever of the raw and wasm-opt builds is smaller after brotli.",
			Docs:     "docs/error-codes.md#fw-size-budget",
		})
	}

	if err := analyzeRouteBudgets(projectDir, cfg, opts, &rep); err != nil {
		return rep, err
	}
	return rep, nil
}

func analyzeRouteBudgets(projectDir string, cfg config.Config, opts SizeOptions, rep *SizeReport) error {
	merged := make(map[string]int64, len(cfg.Budgets.RouteBudgets)+len(opts.RouteBudgets))
	mergeBudget := func(rawKey string, limit int64) error {
		if err := config.ValidateRouteBudgetKey(rawKey); err != nil {
			return err
		}
		if limit < 0 {
			return fmt.Errorf("route budget for %q must be >= 0 (got %d)", rawKey, limit)
		}
		merged[normalizeRouteBudgetKey(rawKey)] = limit
		return nil
	}
	for k, v := range cfg.Budgets.RouteBudgets {
		if err := mergeBudget(k, v); err != nil {
			return err
		}
	}
	for k, v := range opts.RouteBudgets {
		if err := mergeBudget(k, v); err != nil {
			return err
		}
	}

	var routesDir string
	if opts.RoutesDir != "" {
		if strings.ContainsRune(opts.RoutesDir, 0) || strings.HasPrefix(strings.TrimSpace(opts.RoutesDir), "-") {
			return fmt.Errorf("invalid routesDir %q: flag injection or NUL byte blocked", opts.RoutesDir)
		}
		if projectDir != "" {
			confined, err := resolveSizePathInProject(projectDir, opts.RoutesDir)
			if err != nil {
				return err
			}
			routesDir = confined
		} else {
			routesDir = opts.RoutesDir
		}
	} else if projectDir != "" {
		outDir := cfg.App.OutDir
		if outDir == "" {
			outDir = "./dist"
		}
		candidate := filepath.Join(outDir, "routes")
		if confined, err := resolveSizePathInProject(projectDir, candidate); err == nil {
			routesDir = confined
		}
	}

	matchedKeys := make(map[string]bool)
	seenFiles := make(map[string]bool)

	evaluateArtifact := func(routeName, absPath string, explicitKey string) error {
		cleanAbs := filepath.Clean(absPath)
		if seenFiles[cleanAbs] {
			return nil
		}
		fi, err := os.Stat(cleanAbs)
		if err != nil {
			return fmt.Errorf("stat route wasm %q: %w", routeName, err)
		}
		if fi.IsDir() {
			return nil
		}
		seenFiles[cleanAbs] = true

		relFile := displaySizeRelPath(projectDir, cleanAbs)
		entry := RouteSizeReport{
			Route:        routeName,
			File:         relFile,
			RawBytes:     fi.Size(),
			BudgetPassed: true,
		}
		if brFi, err := os.Stat(cleanAbs + ".br"); err == nil && !brFi.IsDir() {
			entry.BrotliBytes = brFi.Size()
		}

		// Match most-specific configured route budget.
		var budget int64
		var matchedKey string
		candidates := []string{}
		if explicitKey != "" {
			candidates = append(candidates, explicitKey)
		}
		normRoute := normalizeRouteBudgetKey(routeName)
		strippedRoute := stripRouteWasmHash(normRoute)
		normRel := normalizeRouteBudgetKey(relFile)
		candidates = append(candidates, normRoute, strippedRoute, normRel, "*")
		for _, c := range candidates {
			if c == "" {
				continue
			}
			if b, ok := merged[c]; ok {
				budget = b
				matchedKey = c
				break
			}
		}
		if matchedKey != "" {
			matchedKeys[matchedKey] = true
			if strippedRoute != "" && strippedRoute != normRoute && matchedKey == strippedRoute {
				entry.Route = strippedRoute
			}
		}

		if budget > 0 {
			entry.BudgetBytes = budget
			actual := entry.RawBytes
			metric := "raw"
			diagFile := relFile
			if entry.BrotliBytes > 0 {
				actual = entry.BrotliBytes
				metric = "brotli"
				diagFile = relFile + ".br"
			}
			entry.BudgetMetric = metric
			if actual > budget {
				overrun := actual - budget
				entry.OverrunBytes = overrun
				entry.BudgetPassed = false
				rep.BudgetPassed = false
				msg := fmt.Sprintf("route %q %s wasm size %d bytes exceeds budget %d bytes (+%d bytes)", entry.Route, metric, actual, budget, overrun)
				rep.Warnings = append(rep.Warnings, msg)
				rep.Diagnostics = append(rep.Diagnostics, diag.Diagnostic{
					Code:     "FW-SIZE-BUDGET",
					Severity: "error",
					File:     diagFile,
					Message:  msg,
					Hint:     fmt.Sprintf("Trim heavy imports in route %q, or adjust budgets.routeBudgets[%q] in fw.json. The release keeps whichever of the raw and wasm-opt builds is smaller after brotli.", entry.Route, entry.Route),
					Docs:     "docs/error-codes.md#fw-size-budget",
				})
			}
		}

		rep.Routes = append(rep.Routes, entry)
		return nil
	}

	if routesDir != "" {
		if info, err := os.Stat(routesDir); err == nil && info.IsDir() {
			err = filepath.WalkDir(routesDir, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.IsDir() {
					return nil
				}
				if !strings.HasSuffix(strings.ToLower(d.Name()), ".wasm") {
					return nil
				}
				relToRoutes, err := filepath.Rel(routesDir, p)
				if err != nil {
					return err
				}
				routeName := trimWasmSuffixFold(filepath.ToSlash(relToRoutes))
				return evaluateArtifact(routeName, p, "")
			})
			if err != nil {
				return err
			}
		}
	}

	// Evaluate explicit .wasm file keys in routeBudgets (sorted for determinism) and warn on unmatched route budgets.
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "*" || matchedKeys[k] {
			continue
		}
		if strings.HasSuffix(strings.ToLower(k), ".wasm") {
			target := k
			if projectDir != "" {
				confined, err := resolveSizePathInProject(projectDir, k)
				if err != nil {
					return err
				}
				target = confined
			}
			if _, err := os.Stat(target); err == nil {
				routeName := stripRouteWasmHash(trimWasmSuffixFold(filepath.Base(k)))
				if err := evaluateArtifact(routeName, target, k); err != nil {
					return err
				}
				continue
			}
		}
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("configured route budget %q has no matching route wasm artifact", k))
	}

	sort.Slice(rep.Routes, func(i, j int) bool {
		if rep.Routes[i].Route != rep.Routes[j].Route {
			return rep.Routes[i].Route < rep.Routes[j].Route
		}
		return rep.Routes[i].File < rep.Routes[j].File
	})
	return nil
}

func normalizeRouteBudgetKey(k string) string {
	k = strings.TrimSpace(k)
	if k == "*" {
		return "*"
	}
	k = strings.TrimPrefix(k, "./")
	k = strings.TrimPrefix(k, "/")
	k = strings.TrimSuffix(k, "/")
	return k
}

func stripRouteWasmHash(name string) string {
	idx := strings.LastIndexByte(name, '.')
	if idx <= 0 {
		return name
	}
	suffix := name[idx+1:]
	if len(suffix) < 6 || len(suffix) > 64 {
		return name
	}
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return name
		}
	}
	return name[:idx]
}

func displaySizeRelPath(projectDir, absPath string) string {
	if projectDir == "" {
		return filepath.ToSlash(absPath)
	}
	baseAbs, err := filepath.Abs(projectDir)
	if err != nil {
		return filepath.ToSlash(absPath)
	}
	if baseReal, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseAbs = baseReal
	}
	if rel, err := filepath.Rel(baseAbs, absPath); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(absPath)
}

func resolveSizePathInProject(projectDir, p string) (string, error) {
	baseAbs, err := filepath.Abs(projectDir)
	if err != nil {
		return "", err
	}
	baseReal, err := filepath.EvalSymlinks(baseAbs)
	if err != nil {
		return "", err
	}
	var targetAbs string
	if filepath.IsAbs(p) {
		targetAbs = filepath.Clean(p)
	} else {
		targetAbs = filepath.Clean(filepath.Join(baseAbs, p))
	}
	relLex, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil || relLex == ".." || strings.HasPrefix(relLex, ".."+string(filepath.Separator)) || filepath.IsAbs(relLex) {
		return "", fmt.Errorf("wasmPath %q escapes project directory", p)
	}
	targetForEval := targetAbs
	if !filepath.IsAbs(p) {
		targetForEval = filepath.Join(baseReal, relLex)
	}
	targetReal, err := filepath.EvalSymlinks(targetForEval)
	if err != nil {
		return "", fmt.Errorf("resolve wasmPath %q: %w", p, err)
	}
	relReal, err := filepath.Rel(baseReal, targetReal)
	if err != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) || filepath.IsAbs(relReal) {
		return "", fmt.Errorf("wasmPath %q escapes project directory via symlink", p)
	}
	if relReal != "." && relReal != "" {
		root, err := os.OpenRoot(baseReal)
		if err != nil {
			return "", err
		}
		defer root.Close()
		if _, err := root.Stat(filepath.ToSlash(relReal)); err != nil {
			return "", fmt.Errorf("wasmPath %q escapes project directory: %w", p, err)
		}
	}
	return targetReal, nil
}

func nmAttribution(ctx context.Context, binPath string) ([]PackageSize, error) {
	if strings.HasPrefix(strings.TrimSpace(binPath), "-") {
		return nil, fmt.Errorf("invalid binary path %q", binPath)
	}
	out, err := exec.CommandContext(ctx, "go", "tool", "nm", "-size", binPath).Output()
	if err != nil {
		return nil, err
	}
	totals := make(map[string]int64)
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		sz, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		sym := fields[3]
		pkg := extractPkgFromSymbol(sym)
		totals[pkg] += sz
	}
	res := make([]PackageSize, 0, len(totals))
	for pkg, sz := range totals {
		res = append(res, PackageSize{Package: pkg, Bytes: sz})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Bytes > res[j].Bytes })
	if len(res) > 25 {
		res = res[:25]
	}
	return res, nil
}

func extractPkgFromSymbol(sym string) string {
	// Example: github.com/monstercameron/GoWebFrameWerks/rx.(*Signal[int]).Set -> github.com/monstercameron/GoWebFrameWerks/rx
	if idx := strings.LastIndexByte(sym, '/'); idx >= 0 {
		rest := sym[idx+1:]
		if dot := strings.IndexByte(rest, '.'); dot >= 0 {
			return sym[:idx+1+dot]
		}
	}
	if dot := strings.IndexByte(sym, '.'); dot > 0 {
		return sym[:dot]
	}
	return "runtime"
}
