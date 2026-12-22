package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

const fwModulePath = "github.com/monstercameron/GoWebFrameWerks"

var (
	reVerifyCmdInHeader = regexp.MustCompile("(?i)Automated Verification:\\*\\*\\s*Run\\s*`([^`]+)`")
	reMarkdownLink      = regexp.MustCompile(`\[[^\]]+\]\(([^)]+)\)`)
	reBacktickCode      = regexp.MustCompile("`([^`]+)`")
	reTestSymbol        = regexp.MustCompile(`^(?:Test|Benchmark|Example|Fuzz)[A-Za-z0-9_]*$`)
)

type apiSymbolInfo struct {
	Symbol    string `json:"symbol"`
	Package   string `json:"package"`
	Receiver  string `json:"receiver,omitempty"`
	Kind      string `json:"kind"` // func, method, type, field, var, const
	Signature string `json:"signature"`
	Doc       string `json:"doc,omitempty"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

type apiFuzzyMatch struct {
	apiSymbolInfo
	Score int `json:"score"`
}

type claimEntry struct {
	ID            string   `json:"id"`
	Surface       string   `json:"surface"`
	Claim         string   `json:"claim"`
	Status        string   `json:"status"`
	Evidence      string   `json:"evidence"`
	Files         []string `json:"files,omitempty"`
	Symbols       []string `json:"symbols,omitempty"`
	VerifyCommand string   `json:"verifyCommand"`
}

type apiChangelogFile struct {
	SchemaVersion  int                   `json:"schemaVersion"`
	Module         string                `json:"module,omitempty"`
	CurrentVersion string                `json:"currentVersion"`
	Versions       []apiChangelogVersion `json:"versions"`
}

type apiChangelogVersion struct {
	Version        string                `json:"version"`
	Date           string                `json:"date"`
	Summary        string                `json:"summary"`
	Added          []apiChangeRecord     `json:"added"`
	Deprecated     []apiDeprecatedRecord `json:"deprecated"`
	Renamed        []apiRenameRecord     `json:"renamed"`
	Breaking       []apiChangeRecord     `json:"breaking"`
	MigrationHints []apiMigrationHint    `json:"migrationHints"`
}

type apiChangeRecord struct {
	Version string `json:"version,omitempty"`
	Package string `json:"package"`
	Symbol  string `json:"symbol"`
	Kind    string `json:"kind,omitempty"`
	Summary string `json:"summary"`
}

type apiDeprecatedRecord struct {
	Version     string `json:"version,omitempty"`
	Package     string `json:"package"`
	Symbol      string `json:"symbol"`
	Kind        string `json:"kind,omitempty"`
	Replacement string `json:"replacement,omitempty"`
	RemoveIn    string `json:"removeIn,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

type apiRenameRecord struct {
	Version       string `json:"version,omitempty"`
	Package       string `json:"package"`
	From          string `json:"from"`
	To            string `json:"to"`
	Reason        string `json:"reason,omitempty"`
	MigrationHint string `json:"migrationHint,omitempty"`
}

type apiMigrationHint struct {
	Version string `json:"version,omitempty"`
	Package string `json:"package"`
	Topic   string `json:"topic"`
	Hint    string `json:"hint"`
}

type budgetCheckItem struct {
	Kind       string  `json:"kind"` // size, interaction
	Name       string  `json:"name"`
	Passed     bool    `json:"passed"`
	Metric     string  `json:"metric"`
	Actual     float64 `json:"actual"`
	Budget     float64 `json:"budget"`
	Unit       string  `json:"unit"` // bytes, ms
	MedianMs   float64 `json:"medianMs,omitempty"`
	P95Ms      float64 `json:"p95Ms,omitempty"`
	OverBy     float64 `json:"overBy,omitempty"`
	SourceHint string  `json:"sourceHint,omitempty"`
}

// registerAgentDXTools registers read-only agent developer-experience tools:
// fw_api, fw_claims, fw_changelog, and fw_budget_check.
func (s *Server) registerAgentDXTools() {
	s.registerTool(toolDef{
		Name:        "fw_api",
		Description: "Look up exact GoWebFrameWerks API signatures, doc comments, file paths, and line numbers via Go AST parsing (with fuzzy suggestions)",
		InputSchema: objSchema(map[string]any{
			"query": strProp("Symbol query such as h.Submit, rx.NewMemoEqual, virtual.List, KeyedList.ContentVersion, or app.WithSetup"),
			"pkg":   strProp("Optional package filter (e.g. h, rx, virtual, web/storage/idb)"),
			"limit": intProp("Maximum fuzzy suggestions when no exact match is found (default 10, max 50)"),
		}, "query"),
		Handler: s.handleFWAPI,
	})

	s.registerTool(toolDef{
		Name:        "fw_claims",
		Description: "Parse docs/CLAIMS_LEDGER.md into structured claims with status, evidence, linked symbols/files, and verify commands",
		InputSchema: objSchema(map[string]any{
			"id":     strProp("Optional exact claim ID filter (e.g. CLM-PERF-01)"),
			"status": strProp("Optional status filter (e.g. Verified, Target)"),
			"query":  strProp("Optional case-insensitive substring filter across claim text, surface, and evidence"),
		}),
		Handler: s.handleFWClaims,
	})

	s.registerTool(toolDef{
		Name:        "fw_changelog",
		Description: "Query machine-readable docs/api-changelog.json filtered by version range and package with migration hints",
		InputSchema: objSchema(map[string]any{
			"fromVersion": strProp("Optional minimum SemVer version (inclusive unless excludeFrom=true, e.g. 1.0.0)"),
			"toVersion":   strProp("Optional maximum SemVer version (inclusive, e.g. 1.3.0)"),
			"package":     strProp("Optional package filter (e.g. rx, a11y, web/storage/idb)"),
			"excludeFrom": boolProp("When true, exclude fromVersion itself and return strictly newer versions"),
		}),
		Handler: s.handleFWChangelog,
	})

	s.registerTool(toolDef{
		Name:        "fw_budget_check",
		Description: "Evaluate Wasm binary size and interaction latency budgets against fw.json, a .wasm artifact, and/or a benchmark/soak JSON report. With no wasmPath or reportPath, it measures the Wasm that the last build wrote, as its fw-manifest.json names it, and returns wasmFile and wasmProfile (wasmDevBuild is true for a dev build)",
		InputSchema: objSchema(map[string]any{
			"sizeBudgetBytes":     intProp("Optional raw Wasm size budget override in bytes (defaults to fw.json budgets.maxWasmRawBytes)"),
			"wasmPath":            strProp("Optional project-relative path to a .wasm binary to measure"),
			"interactionBudgetMs": map[string]any{"type": "number", "description": "Maximum allowed interaction latency in ms (default 100)"},
			"reportPath":          strProp("Optional project-relative path to a benchmark/soak JSON report"),
		}),
		Handler: s.handleFWBudgetCheck,
	})
}

func (s *Server) handleFWAPI(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
	query := strings.TrimSpace(strArg(args, "query"))
	if query == "" {
		return toolErr("FW-MCP-INVALID-ARGS", "query is required", "Provide a symbol query such as h.Submit, rx.NewMemoEqual, or KeyedList.ContentVersion.", false, nil), nil
	}
	pkgFilter := normalizePkgFilter(strArg(args, "pkg"))
	if strings.Contains(pkgFilter, "..") || strings.HasPrefix(pkgFilter, "/") {
		return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("invalid pkg filter %q", pkgFilter), "Use a clean package path relative to the GoWebFrameWerks root.", false, nil), nil
	}
	limit := intArg(args, "limit", 10)
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	fwRoot, rootSrc, err := s.resolveFrameworkDir(ctx)
	if err != nil {
		return toolErr("FW-MCP-API-ROOT", err.Error(), "Run inside a GoWebFrameWerks checkout or a module requiring github.com/monstercameron/GoWebFrameWerks.", false, nil), nil
	}

	qPkg, qRecv, qSym := parseAPIQuery(fwRoot, pkgFilter, query)
	if strings.Contains(qPkg, "..") || strings.HasPrefix(qPkg, "/") {
		return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("invalid package in query %q", query), "Use a valid framework package name.", false, nil), nil
	}

	var searchPkgs []string
	if qPkg != "" {
		searchPkgs = findMatchingPackages(fwRoot, qPkg)
	}
	if len(searchPkgs) == 0 {
		searchPkgs = listFrameworkPackages(fwRoot)
	}

	symbols := collectPackageSymbols(fwRoot, searchPkgs)
	exact := matchExactSymbols(symbols, qPkg, qRecv, qSym, true)
	exactCase := true
	if len(exact) == 0 {
		exact = matchExactSymbols(symbols, qPkg, qRecv, qSym, false)
		if len(exact) > 0 {
			exactCase = false
		}
	}

	// If package-scoped search yielded nothing exact, fall back to whole framework for fuzzy hints.
	if len(exact) == 0 && qPkg != "" {
		allPkgs := listFrameworkPackages(fwRoot)
		if len(allPkgs) > len(searchPkgs) {
			symbols = collectPackageSymbols(fwRoot, allPkgs)
		}
	}

	if len(exact) > 0 {
		return toolOK("", map[string]any{
			"query":        query,
			"package":      qPkg,
			"source":       rootSrc,
			"exact":        exactCase,
			"count":        len(exact),
			"matches":      exact,
			"fuzzyMatches": []apiFuzzyMatch{},
		}), nil
	}

	fuzzy := matchFuzzySymbols(symbols, qPkg, qRecv, qSym, query, limit)
	return toolOK("", map[string]any{
		"query":        query,
		"package":      qPkg,
		"source":       rootSrc,
		"exact":        false,
		"count":        0,
		"matches":      []apiSymbolInfo{},
		"fuzzyMatches": fuzzy,
	}), nil
}

func (s *Server) handleFWClaims(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
	idFilter := strings.TrimSpace(strArg(args, "id"))
	statusFilter := strings.TrimSpace(strArg(args, "status"))
	queryFilter := strings.ToLower(strings.TrimSpace(strArg(args, "query")))

	ledgerPath, sourceLabel, err := s.findRepoFile(ctx, filepath.Join("docs", "CLAIMS_LEDGER.md"))
	if err != nil {
		return toolErr("FW-MCP-CLAIMS-NOT-FOUND", err.Error(), "Ensure docs/CLAIMS_LEDGER.md exists in the project or framework root.", false, nil), nil
	}
	raw, err := os.ReadFile(ledgerPath)
	if err != nil {
		return toolErr("FW-MCP-CLAIMS-READ", fmt.Sprintf("read %s: %v", sourceLabel, err), "Check file permissions on docs/CLAIMS_LEDGER.md.", false, nil), nil
	}

	claims, defaultVerify := parseClaimsLedger(string(raw))
	matches := make([]claimEntry, 0, len(claims))
	for _, c := range claims {
		if idFilter != "" && !strings.EqualFold(c.ID, idFilter) {
			continue
		}
		if statusFilter != "" && !strings.EqualFold(c.Status, statusFilter) {
			continue
		}
		if queryFilter != "" {
			hay := strings.ToLower(c.ID + " " + c.Surface + " " + c.Claim + " " + c.Evidence)
			if !strings.Contains(hay, queryFilter) {
				continue
			}
		}
		matches = append(matches, c)
	}

	if idFilter != "" && len(matches) == 0 {
		return toolErr("FW-MCP-CLAIM-NOT-FOUND", fmt.Sprintf("unknown claim id %q", idFilter), "Omit id or filter by status/query to list available claims.", false, nil), nil
	}

	return toolOK(sha256Revision(raw), map[string]any{
		"source":               sourceLabel,
		"defaultVerifyCommand": defaultVerify,
		"total":                len(claims),
		"count":                len(matches),
		"claims":               matches,
	}), nil
}

func (s *Server) handleFWChangelog(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
	fromStr := strings.TrimSpace(strArg(args, "fromVersion"))
	toStr := strings.TrimSpace(strArg(args, "toVersion"))
	pkgFilter := normalizePkgFilter(strArg(args, "package"))
	excludeFrom, _ := args["excludeFrom"].(bool)

	var (
		hasFrom, hasTo bool
		fromV, toV     semver
		err            error
	)
	if fromStr != "" {
		fromV, err = parseSemver(fromStr)
		if err != nil {
			return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("invalid fromVersion %q: %v", fromStr, err), "Use SemVer format such as 1.0.0 or v1.2.1.", false, nil), nil
		}
		hasFrom = true
	}
	if toStr != "" {
		toV, err = parseSemver(toStr)
		if err != nil {
			return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("invalid toVersion %q: %v", toStr, err), "Use SemVer format such as 1.3.0 or v1.3.0.", false, nil), nil
		}
		hasTo = true
	}
	if hasFrom && hasTo && compareSemver(fromV, toV) > 0 {
		return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("fromVersion %q is greater than toVersion %q", fromStr, toStr), "Swap fromVersion and toVersion so fromVersion <= toVersion.", false, nil), nil
	}

	clPath, sourceLabel, err := s.findRepoFile(ctx, filepath.Join("docs", "api-changelog.json"))
	if err != nil {
		return toolErr("FW-MCP-CHANGELOG-NOT-FOUND", err.Error(), "Ensure docs/api-changelog.json exists in the project or framework root.", false, nil), nil
	}
	raw, err := os.ReadFile(clPath)
	if err != nil {
		return toolErr("FW-MCP-CHANGELOG-READ", fmt.Sprintf("read %s: %v", sourceLabel, err), "Check file permissions on docs/api-changelog.json.", false, nil), nil
	}

	var cl apiChangelogFile
	if err := json.Unmarshal(raw, &cl); err != nil {
		return toolErr("FW-MCP-CHANGELOG-PARSE", fmt.Sprintf("parse %s: %v", sourceLabel, err), "Ensure docs/api-changelog.json is valid JSON.", false, nil), nil
	}

	filteredVersions := make([]apiChangelogVersion, 0, len(cl.Versions))
	allAdded := make([]apiChangeRecord, 0)
	allDeprecated := make([]apiDeprecatedRecord, 0)
	allRenamed := make([]apiRenameRecord, 0)
	allBreaking := make([]apiChangeRecord, 0)
	allHints := make([]apiMigrationHint, 0)

	for _, ver := range cl.Versions {
		sv, parseErr := parseSemver(ver.Version)
		if parseErr != nil {
			continue
		}
		if hasFrom {
			cmp := compareSemver(sv, fromV)
			if excludeFrom && cmp <= 0 {
				continue
			}
			if !excludeFrom && cmp < 0 {
				continue
			}
		}
		if hasTo && compareSemver(sv, toV) > 0 {
			continue
		}

		fv := apiChangelogVersion{
			Version:        ver.Version,
			Date:           ver.Date,
			Summary:        ver.Summary,
			Added:          make([]apiChangeRecord, 0),
			Deprecated:     make([]apiDeprecatedRecord, 0),
			Renamed:        make([]apiRenameRecord, 0),
			Breaking:       make([]apiChangeRecord, 0),
			MigrationHints: make([]apiMigrationHint, 0),
		}
		for _, a := range ver.Added {
			if !packageMatchesFilter(a.Package, pkgFilter) {
				continue
			}
			fv.Added = append(fv.Added, a)
			a.Version = ver.Version
			allAdded = append(allAdded, a)
		}
		for _, d := range ver.Deprecated {
			if !packageMatchesFilter(d.Package, pkgFilter) {
				continue
			}
			fv.Deprecated = append(fv.Deprecated, d)
			d.Version = ver.Version
			allDeprecated = append(allDeprecated, d)
		}
		for _, r := range ver.Renamed {
			if !packageMatchesFilter(r.Package, pkgFilter) {
				continue
			}
			fv.Renamed = append(fv.Renamed, r)
			r.Version = ver.Version
			allRenamed = append(allRenamed, r)
		}
		for _, b := range ver.Breaking {
			if !packageMatchesFilter(b.Package, pkgFilter) {
				continue
			}
			fv.Breaking = append(fv.Breaking, b)
			b.Version = ver.Version
			allBreaking = append(allBreaking, b)
		}
		for _, h := range ver.MigrationHints {
			if !packageMatchesFilter(h.Package, pkgFilter) {
				continue
			}
			fv.MigrationHints = append(fv.MigrationHints, h)
			h.Version = ver.Version
			allHints = append(allHints, h)
		}

		if pkgFilter != "" && len(fv.Added) == 0 && len(fv.Deprecated) == 0 && len(fv.Renamed) == 0 && len(fv.Breaking) == 0 && len(fv.MigrationHints) == 0 {
			continue
		}
		filteredVersions = append(filteredVersions, fv)
	}

	return toolOK(sha256Revision(raw), map[string]any{
		"source":         sourceLabel,
		"schemaVersion":  cl.SchemaVersion,
		"currentVersion": cl.CurrentVersion,
		"fromVersion":    fromStr,
		"toVersion":      toStr,
		"inclusiveFrom":  !excludeFrom,
		"package":        pkgFilter,
		"versionCount":   len(filteredVersions),
		"versions":       filteredVersions,
		"added":          allAdded,
		"deprecated":     allDeprecated,
		"renamed":        allRenamed,
		"breaking":       allBreaking,
		"migrationHints": allHints,
	}), nil
}

func (s *Server) handleFWBudgetCheck(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
	cfg, rev, err := s.currentConfig()
	if err != nil {
		return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
	}

	sizeBudget := cfg.Budgets.MaxWasmRawBytes
	if _, explicit := args["sizeBudgetBytes"]; explicit {
		sb := int64(intArg(args, "sizeBudgetBytes", int(sizeBudget)))
		if sb < 0 {
			return toolErr("FW-MCP-INVALID-ARGS", "sizeBudgetBytes must be >= 0", "Pass a non-negative byte limit.", false, nil), nil
		}
		sizeBudget = sb
	}

	interactionBudget := floatArg(args, "interactionBudgetMs", 100)
	if interactionBudget <= 0 {
		return toolErr("FW-MCP-INVALID-ARGS", "interactionBudgetMs must be > 0", "Pass a positive latency budget in milliseconds (default 100).", false, nil), nil
	}

	wasmPathArg := strings.TrimSpace(strArg(args, "wasmPath"))
	reportPathArg := strings.TrimSpace(strArg(args, "reportPath"))

	checks := make([]budgetCheckItem, 0)
	violations := make([]budgetCheckItem, 0)
	warnings := make([]string, 0)

	var (
		wasmBytes   int64
		hasWasmSize bool
		wasmSource  string
	)

	var wasmProfile string
	if wasmPathArg == "" && reportPathArg == "" {
		// Why: with no path given, measure the bundle the last build wrote, as
		// its fw-manifest.json names it, and say which file and profile that was.
		if m, rel, ok, note := readBuildManifestWasm(s.effectiveProjectDir(), cfg.App.OutDir); ok {
			wasmPathArg = rel
			wasmProfile = m.Profile
			if wasmProfile == "" {
				note = "fw-manifest.json predates the profile field, so whether the measured build is a dev build is unknown"
			}
			warnings = append(warnings, note)
		} else if note != "" {
			warnings = append(warnings, note)
		}
	}

	if wasmPathArg != "" {
		wasmAbs, wasmRel, pathErr := s.resolveProjectPath(wasmPathArg)
		if pathErr != nil {
			return toolErr("FW-MCP-PATH-ESCAPE", pathErr.Error(), "Provide a wasmPath inside the project directory.", false, nil), nil
		}
		fi, statErr := os.Stat(wasmAbs)
		if statErr != nil {
			return toolErr("FW-MCP-BUDGET-WASM", fmt.Sprintf("stat wasmPath %q: %v", wasmRel, statErr), "Verify the .wasm binary exists at wasmPath.", false, nil), nil
		}
		wasmBytes = fi.Size()
		hasWasmSize = true
		wasmSource = filepath.ToSlash(wasmRel)
	}

	var reportRel string
	if reportPathArg != "" {
		reportAbs, relPath, pathErr := s.resolveProjectPath(reportPathArg)
		if pathErr != nil {
			return toolErr("FW-MCP-PATH-ESCAPE", pathErr.Error(), "Provide a reportPath inside the project directory.", false, nil), nil
		}
		reportRel = filepath.ToSlash(relPath)
		rawReport, readErr := os.ReadFile(reportAbs)
		if readErr != nil {
			return toolErr("FW-MCP-BUDGET-REPORT", fmt.Sprintf("read reportPath %q: %v", reportRel, readErr), "Verify the benchmark/soak JSON report exists at reportPath.", false, nil), nil
		}
		var doc map[string]any
		if jsonErr := json.Unmarshal(rawReport, &doc); jsonErr != nil {
			return toolErr("FW-MCP-BUDGET-REPORT", fmt.Sprintf("parse reportPath %q: %v", reportRel, jsonErr), "Ensure reportPath contains valid JSON.", false, nil), nil
		}

		if !hasWasmSize {
			if b, ok := extractReportWasmBytes(doc); ok {
				wasmBytes = b
				hasWasmSize = true
				wasmSource = reportRel
			}
		}

		interactions := extractInteractionMetrics(doc, reportRel)
		if len(interactions) == 0 {
			warnings = append(warnings, fmt.Sprintf("no interaction latency metrics found in %s", reportRel))
		}
		for _, im := range interactions {
			actual, metric := im.actualValue()
			passed := actual <= interactionBudget
			item := budgetCheckItem{
				Kind:       "interaction",
				Name:       im.name,
				Passed:     passed,
				Metric:     metric,
				Actual:     round2(actual),
				Budget:     round2(interactionBudget),
				Unit:       "ms",
				MedianMs:   round2(im.medianMs),
				P95Ms:      round2(im.p95Ms),
				SourceHint: im.sourceHint,
			}
			if !passed {
				item.OverBy = round2(actual - interactionBudget)
				violations = append(violations, item)
			}
			checks = append(checks, item)
		}
	}

	if hasWasmSize && sizeBudget > 0 {
		passed := wasmBytes <= sizeBudget
		item := budgetCheckItem{
			Kind:       "size",
			Name:       "wasmRawBytes",
			Passed:     passed,
			Metric:     "bytes",
			Actual:     float64(wasmBytes),
			Budget:     float64(sizeBudget),
			Unit:       "bytes",
			SourceHint: wasmSource,
		}
		if !passed {
			item.OverBy = float64(wasmBytes - sizeBudget)
			violations = append(violations, item)
		}
		checks = append(checks, item)
	} else if !hasWasmSize && reportPathArg == "" {
		warnings = append(warnings, "no wasmPath or reportPath provided; nothing was measured")
	}

	return toolOK(rev, map[string]any{
		"passed":              len(violations) == 0,
		"sizeBudgetBytes":     sizeBudget,
		"wasmBytes":           wasmBytes,
		"wasmMeasured":        hasWasmSize,
		"wasmFile":            wasmSource,
		"wasmProfile":         wasmProfile,
		"wasmDevBuild":        wasmProfile == "dev",
		"interactionBudgetMs": interactionBudget,
		"reportPath":          reportRel,
		"checkedCount":        len(checks),
		"violationCount":      len(violations),
		"checks":              checks,
		"violations":          violations,
	}, warnings...), nil
}

// --- Framework root & file resolution ---

func (s *Server) resolveFrameworkDir(ctx context.Context) (string, string, error) {
	start := s.effectiveProjectDir()
	if dir, err := filepath.Abs(start); err == nil {
		for i := 0; i < 8; i++ {
			if isFrameworkRoot(dir) {
				return dir, "local", nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	// Fallback: ask `go list` for the framework module directory.
	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}", fwModulePath)
	cmd.Dir = start
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		resolved := strings.TrimSpace(stdout.String())
		if resolved != "" && isFrameworkRoot(resolved) {
			return resolved, "go-list", nil
		}
	}
	return "", "", fmt.Errorf("could not locate %s source directory from %q", fwModulePath, start)
}

func isFrameworkRoot(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(trim, "module "))
			return mod == fwModulePath
		}
	}
	return false
}

func (s *Server) findRepoFile(ctx context.Context, rel string) (string, string, error) {
	slashRel := filepath.ToSlash(rel)
	if dir, err := filepath.Abs(s.effectiveProjectDir()); err == nil {
		for i := 0; i < 8; i++ {
			candidate := filepath.Join(dir, rel)
			if fi, statErr := os.Stat(candidate); statErr == nil && !fi.IsDir() {
				return candidate, slashRel, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	fwRoot, _, err := s.resolveFrameworkDir(ctx)
	if err == nil {
		candidate := filepath.Join(fwRoot, rel)
		if fi, statErr := os.Stat(candidate); statErr == nil && !fi.IsDir() {
			return candidate, slashRel, nil
		}
	}
	return "", "", fmt.Errorf("%s not found relative to %q", slashRel, s.effectiveProjectDir())
}

// --- fw_api AST indexing & matching ---

func normalizePkgFilter(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, fwModulePath+"/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	return p
}

func parseAPIQuery(fwRoot, pkgFilter, query string) (pkg, recv, sym string) {
	q := strings.TrimSpace(strings.ReplaceAll(query, "\\", "/"))
	q = strings.TrimPrefix(q, fwModulePath+"/")
	q = strings.TrimPrefix(q, "./")

	if pkgFilter != "" {
		pkg = pkgFilter
		if idx := strings.LastIndexByte(q, '.'); idx >= 0 {
			left := strings.TrimPrefix(q[:idx], pkg+".")
			right := q[idx+1:]
			if left != pkg && !strings.Contains(left, "/") {
				recv = left
			}
			sym = right
			return pkg, recv, sym
		}
		return pkg, "", q
	}

	if !strings.Contains(q, ".") {
		return "", "", q
	}

	parts := strings.Split(q, ".")
	// Try longest prefix that resolves to a package directory under fwRoot.
	for i := len(parts) - 1; i >= 1; i-- {
		candPkg := strings.Join(parts[:i], ".")
		if matches := findMatchingPackages(fwRoot, candPkg); len(matches) > 0 {
			rest := parts[i:]
			if len(rest) == 1 {
				return candPkg, "", rest[0]
			}
			return candPkg, rest[len(rest)-2], rest[len(rest)-1]
		}
	}

	// No package prefix matched: treat as Receiver.Member (e.g. KeyedList.ContentVersion)
	// or Pkg.Symbol for fuzzy matching (e.g. unknownpkg.Foo).
	if len(parts) == 2 {
		return "", parts[0], parts[1]
	}
	return strings.Join(parts[:len(parts)-2], "."), parts[len(parts)-2], parts[len(parts)-1]
}

var skipFrameworkDirs = map[string]bool{
	".git":         true,
	".github":      true,
	"node_modules": true,
	"dist":         true,
	"cmd":          true,
	"examples":     true,
	"site":         true,
	"scale-demo":   true,
	"bench":        true,
	"scripts":      true,
	"formal":       true,
	"docs":         true,
	"notes":        true,
	"editors":      true,
	"internal":     true,
	"vendor":       true,
}

func listFrameworkPackages(fwRoot string) []string {
	seen := make(map[string]bool)
	var pkgs []string
	_ = filepath.WalkDir(fwRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != fwRoot && (strings.HasPrefix(name, ".") || skipFrameworkDirs[name]) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		dir := filepath.Dir(p)
		rel, relErr := filepath.Rel(fwRoot, dir)
		if relErr != nil || rel == "." {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if !seen[slashRel] {
			seen[slashRel] = true
			pkgs = append(pkgs, slashRel)
		}
		return nil
	})
	sort.Strings(pkgs)
	return pkgs
}

func findMatchingPackages(fwRoot, pkgFilter string) []string {
	norm := normalizePkgFilter(pkgFilter)
	if norm == "" {
		return nil
	}
	abs := filepath.Join(fwRoot, filepath.FromSlash(norm))
	if fi, err := os.Stat(abs); err == nil && fi.IsDir() && hasNonTestGoFiles(abs) {
		return []string{norm}
	}
	var out []string
	for _, p := range listFrameworkPackages(fwRoot) {
		if p == norm || path.Base(p) == norm || strings.HasSuffix(p, "/"+norm) {
			out = append(out, p)
		}
	}
	return out
}

func hasNonTestGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			return true
		}
	}
	return false
}

func collectPackageSymbols(fwRoot string, pkgs []string) []apiSymbolInfo {
	type dedupKey struct {
		pkg  string
		recv string
		sym  string
		kind string
	}
	seen := make(map[dedupKey]int)
	var out []apiSymbolInfo
	fset := token.NewFileSet()

	for _, pkgRel := range pkgs {
		pkgDir := filepath.Join(fwRoot, filepath.FromSlash(pkgRel))
		entries, err := os.ReadDir(pkgDir)
		if err != nil {
			continue
		}
		var files []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				files = append(files, name)
			}
		}
		sort.Strings(files)

		for _, name := range files {
			fullPath := filepath.Join(pkgDir, name)
			fileAST, parseErr := parser.ParseFile(fset, fullPath, nil, parser.ParseComments)
			if parseErr != nil {
				continue
			}
			relFile := filepath.ToSlash(filepath.Join(pkgRel, name))
			for _, decl := range fileAST.Decls {
				items := extractDeclSymbols(fset, decl, pkgRel, relFile)
				for _, item := range items {
					k := dedupKey{pkg: item.Package, recv: item.Receiver, sym: item.Symbol, kind: item.Kind}
					if idx, exists := seen[k]; exists {
						if out[idx].Doc == "" && item.Doc != "" {
							out[idx].Doc = item.Doc
						}
						continue
					}
					seen[k] = len(out)
					out = append(out, item)
				}
			}
		}
	}
	return out
}

func extractDeclSymbols(fset *token.FileSet, decl ast.Decl, pkgRel, relFile string) []apiSymbolInfo {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if !d.Name.IsExported() {
			return nil
		}
		clone := *d
		clone.Body = nil
		clone.Doc = nil
		sig := printNode(fset, &clone)
		pos := fset.Position(d.Pos())
		doc := cleanDoc(d.Doc.Text())
		if d.Recv != nil && len(d.Recv.List) > 0 {
			recv := receiverTypeName(d.Recv.List[0].Type)
			return []apiSymbolInfo{{
				Symbol:    d.Name.Name,
				Package:   pkgRel,
				Receiver:  recv,
				Kind:      "method",
				Signature: sig,
				Doc:       doc,
				File:      relFile,
				Line:      pos.Line,
			}}
		}
		return []apiSymbolInfo{{
			Symbol:    d.Name.Name,
			Package:   pkgRel,
			Kind:      "func",
			Signature: sig,
			Doc:       doc,
			File:      relFile,
			Line:      pos.Line,
		}}

	case *ast.GenDecl:
		var out []apiSymbolInfo
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.TypeSpec:
				if !s.Name.IsExported() {
					continue
				}
				doc := cleanDoc(s.Doc.Text())
				if doc == "" {
					doc = cleanDoc(d.Doc.Text())
				}
				sig := "type " + printNode(fset, s)
				if len(sig) > 1200 {
					sig = sig[:1200] + " ..."
				}
				pos := fset.Position(s.Pos())
				out = append(out, apiSymbolInfo{
					Symbol:    s.Name.Name,
					Package:   pkgRel,
					Kind:      "type",
					Signature: sig,
					Doc:       doc,
					File:      relFile,
					Line:      pos.Line,
				})
				// Index exported struct fields so queries like virtual.Options.Height resolve cleanly.
				if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
					for _, field := range st.Fields.List {
						typeStr := printNode(fset, field.Type)
						fDoc := cleanDoc(field.Doc.Text())
						if fDoc == "" {
							fDoc = cleanDoc(field.Comment.Text())
						}
						for _, fname := range field.Names {
							if !fname.IsExported() {
								continue
							}
							fpos := fset.Position(fname.Pos())
							out = append(out, apiSymbolInfo{
								Symbol:    fname.Name,
								Package:   pkgRel,
								Receiver:  s.Name.Name,
								Kind:      "field",
								Signature: fname.Name + " " + typeStr,
								Doc:       fDoc,
								File:      relFile,
								Line:      fpos.Line,
							})
						}
					}
				}

			case *ast.ValueSpec:
				kind := "var"
				if d.Tok == token.CONST {
					kind = "const"
				}
				doc := cleanDoc(s.Doc.Text())
				if doc == "" {
					doc = cleanDoc(d.Doc.Text())
				}
				specSig := kind + " " + printNode(fset, s)
				if len(specSig) > 400 {
					specSig = specSig[:400] + " ..."
				}
				for _, name := range s.Names {
					if !name.IsExported() {
						continue
					}
					pos := fset.Position(name.Pos())
					out = append(out, apiSymbolInfo{
						Symbol:    name.Name,
						Package:   pkgRel,
						Kind:      kind,
						Signature: specSig,
						Doc:       doc,
						File:      relFile,
						Line:      pos.Line,
					})
				}
			}
		}
		return out
	}
	return nil
}

func receiverTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(e.X)
	case *ast.IndexExpr:
		return receiverTypeName(e.X)
	case *ast.IndexListExpr:
		return receiverTypeName(e.X)
	case *ast.Ident:
		return e.Name
	default:
		return ""
	}
}

func printNode(fset *token.FileSet, node any) string {
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 4}
	_ = cfg.Fprint(&buf, fset, node)
	return strings.TrimSpace(buf.String())
}

func cleanDoc(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func matchExactSymbols(symbols []apiSymbolInfo, qPkg, qRecv, qSym string, caseSensitive bool) []apiSymbolInfo {
	eq := func(a, b string) bool {
		if caseSensitive {
			return a == b
		}
		return strings.EqualFold(a, b)
	}
	var out []apiSymbolInfo
	for _, s := range symbols {
		if qPkg != "" && !packageMatchesFilter(s.Package, qPkg) {
			continue
		}
		if qRecv != "" {
			if eq(s.Receiver, qRecv) && eq(s.Symbol, qSym) {
				out = append(out, s)
			}
			continue
		}
		// Match top-level symbol first, or type/method with matching symbol name.
		if eq(s.Symbol, qSym) {
			if s.Receiver == "" {
				out = append(out, s)
			}
		}
	}
	// If no top-level match and no receiver specified, allow method/field name exact matches.
	if len(out) == 0 && qRecv == "" {
		for _, s := range symbols {
			if qPkg != "" && !packageMatchesFilter(s.Package, qPkg) {
				continue
			}
			if s.Receiver != "" && eq(s.Symbol, qSym) {
				out = append(out, s)
			}
		}
	}
	// If query looked like Pkg.Sym where Pkg wasn't a dir (e.g. a11y.MenuButton vs Type.Method).
	if len(out) == 0 && qRecv != "" && qPkg == "" {
		for _, s := range symbols {
			if (eq(s.Package, qRecv) || eq(path.Base(s.Package), qRecv)) && eq(s.Symbol, qSym) && s.Receiver == "" {
				out = append(out, s)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Package != out[j].Package {
			return out[i].Package < out[j].Package
		}
		if out[i].Receiver != out[j].Receiver {
			return out[i].Receiver < out[j].Receiver
		}
		return out[i].Line < out[j].Line
	})
	return out
}

func matchFuzzySymbols(symbols []apiSymbolInfo, qPkg, qRecv, qSym, rawQuery string, limit int) []apiFuzzyMatch {
	targetSym := strings.ToLower(qSym)
	targetFull := strings.ToLower(rawQuery)
	if qRecv != "" {
		targetFull = strings.ToLower(qRecv + "." + qSym)
	}

	scored := make([]apiFuzzyMatch, 0, 32)
	for _, s := range symbols {
		pkgBonus := 0
		if qPkg != "" && packageMatchesFilter(s.Package, qPkg) {
			pkgBonus = 20
		}
		symLow := strings.ToLower(s.Symbol)
		fullSym := symLow
		if s.Receiver != "" {
			fullSym = strings.ToLower(s.Receiver) + "." + symLow
		}
		pkgFull := strings.ToLower(path.Base(s.Package) + "." + fullSym)

		score := 0
		switch {
		case symLow == targetSym && targetSym != "":
			score = 100
		case strings.HasPrefix(symLow, targetSym) && len(targetSym) >= 2:
			score = 80
		case strings.Contains(symLow, targetSym) && len(targetSym) >= 2:
			score = 65
		case strings.Contains(pkgFull, targetFull) && len(targetFull) >= 3:
			score = 60
		default:
			dSym := levenshtein(symLow, targetSym)
			maxLen := max(len(symLow), len(targetSym))
			if maxLen > 0 && dSym <= max(2, maxLen/3) {
				score = 75 - dSym*12
			}
			dFull := levenshtein(fullSym, targetFull)
			maxFull := max(len(fullSym), len(targetFull))
			if maxFull > 0 && dFull <= max(3, maxFull/3) {
				if cand := 82 - dFull*10; cand > score {
					score = cand
				}
			}
		}
		if score <= 0 {
			continue
		}
		score += pkgBonus
		scored = append(scored, apiFuzzyMatch{apiSymbolInfo: s, Score: score})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		if scored[i].Package != scored[j].Package {
			return scored[i].Package < scored[j].Package
		}
		return scored[i].Symbol < scored[j].Symbol
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	return scored
}

func levenshtein(a, b string) int {
	if a == b {
		return 0
	}
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := 0; j <= len(b); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

// --- fw_claims markdown parser ---

func parseClaimsLedger(md string) ([]claimEntry, string) {
	defaultVerify := "go run ./scripts/ci claims-check --ledger=docs/CLAIMS_LEDGER.md"
	if m := reVerifyCmdInHeader.FindStringSubmatch(md); len(m) == 2 {
		defaultVerify = strings.TrimSpace(m[1])
	}

	var out []claimEntry
	for _, line := range strings.Split(md, "\n") {
		trim := strings.TrimSpace(line)
		if !strings.HasPrefix(trim, "|") {
			continue
		}
		parts := strings.Split(strings.Trim(trim, "|"), "|")
		if len(parts) < 5 {
			continue
		}
		id := strings.Trim(strings.TrimSpace(parts[0]), "`")
		if !strings.HasPrefix(id, "CLM-") {
			continue
		}
		surface := strings.TrimSpace(parts[1])
		claim := strings.TrimSpace(parts[2])
		status := strings.TrimSpace(parts[3])
		evidence := strings.TrimSpace(parts[4])

		var files []string
		fileSeen := make(map[string]bool)
		for _, m := range reMarkdownLink.FindAllStringSubmatch(evidence, -1) {
			if len(m) != 2 {
				continue
			}
			f := strings.TrimSpace(m[1])
			f = strings.TrimPrefix(f, "../")
			f = strings.TrimPrefix(f, "./")
			if f != "" && !fileSeen[f] {
				fileSeen[f] = true
				files = append(files, f)
			}
		}

		var symbols []string
		symSeen := make(map[string]bool)
		verifyCmd := defaultVerify
		for _, m := range reBacktickCode.FindAllStringSubmatch(evidence, -1) {
			if len(m) != 2 {
				continue
			}
			tok := strings.TrimSpace(m[1])
			if reTestSymbol.MatchString(tok) && !symSeen[tok] {
				symSeen[tok] = true
				symbols = append(symbols, tok)
			}
			if verifyCmd == defaultVerify && (strings.HasPrefix(tok, "go run ") || strings.HasPrefix(tok, "go test ") || strings.HasPrefix(tok, "node ")) {
				verifyCmd = tok
			}
		}

		out = append(out, claimEntry{
			ID:            id,
			Surface:       surface,
			Claim:         claim,
			Status:        status,
			Evidence:      evidence,
			Files:         files,
			Symbols:       symbols,
			VerifyCommand: verifyCmd,
		})
	}
	return out, defaultVerify
}

// --- fw_changelog helpers ---

type semver struct {
	major int
	minor int
	patch int
}

func parseSemver(s string) (semver, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}, fmt.Errorf("expected major.minor[.patch]")
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return semver{}, fmt.Errorf("invalid major version")
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return semver{}, fmt.Errorf("invalid minor version")
	}
	var pat int
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return semver{}, fmt.Errorf("invalid patch version")
		}
	}
	return semver{major: maj, minor: min, patch: pat}, nil
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	return 0
}

func packageMatchesFilter(entryPkg, filter string) bool {
	if filter == "" {
		return true
	}
	ep := normalizePkgFilter(entryPkg)
	return ep == filter || strings.HasPrefix(ep, filter+"/") || strings.HasSuffix(ep, "/"+filter) || path.Base(ep) == filter
}

// --- fw_budget_check helpers ---

type interactionSample struct {
	name       string
	medianMs   float64
	p95Ms      float64
	maxMs      float64
	ms         float64
	sourceHint string
}

func (im interactionSample) actualValue() (float64, string) {
	if im.p95Ms > 0 {
		return im.p95Ms, "p95Ms"
	}
	if im.medianMs > 0 {
		return im.medianMs, "medianMs"
	}
	if im.maxMs > 0 {
		return im.maxMs, "maxMs"
	}
	return im.ms, "ms"
}

func floatArg(args map[string]any, key string, def float64) float64 {
	raw, ok := args[key]
	if !ok || raw == nil {
		return def
	}
	switch v := raw.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

func extractReportWasmBytes(doc map[string]any) (int64, bool) {
	for _, k := range []string{"fwWasmBytes", "wasmRawBytes", "wasmBytes"} {
		if f, ok := asFloat(doc[k]); ok && f > 0 {
			return int64(f), true
		}
	}
	return 0, false
}

func extractInteractionMetrics(doc map[string]any, reportPath string) []interactionSample {
	var out []interactionSample

	// Shape 1: bench/vs-react/results-compare.json -> fw.scenarios.<name>
	if fwObj, ok := doc["fw"].(map[string]any); ok {
		if scMap, ok := fwObj["scenarios"].(map[string]any); ok {
			out = append(out, extractScenarioMap(scMap, reportPath)...)
		}
	}

	// Shape 2: top-level scenarios map or array
	switch sc := doc["scenarios"].(type) {
	case map[string]any:
		out = append(out, extractScenarioMap(sc, reportPath)...)
	case []any:
		out = append(out, extractScenarioSlice(sc, reportPath)...)
	}

	// Shape 3: generic arrays (interactions, actions, results)
	for _, key := range []string{"interactions", "actions", "results"} {
		if arr, ok := doc[key].([]any); ok {
			out = append(out, extractScenarioSlice(arr, reportPath)...)
		}
	}

	// Shape 4: bench/hydration/results-hydration.json -> metrics.<name>
	if mMap, ok := doc["metrics"].(map[string]any); ok {
		out = append(out, extractScenarioMap(mMap, reportPath)...)
	}

	// Shape 5: top-level soak summary fields if no granular scenarios were found
	if len(out) == 0 {
		for _, k := range []string{"maxFrameMs", "maxPauseMs", "gcMaxPauseMs", "p95Ms", "medianMs"} {
			if f, ok := asFloat(doc[k]); ok && f > 0 {
				out = append(out, interactionSample{
					name:       k,
					ms:         f,
					sourceHint: inferSourceHint(k, "", reportPath),
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].name < out[j].name
	})
	return out
}

func extractScenarioMap(m map[string]any, reportPath string) []interactionSample {
	var out []interactionSample
	for name, raw := range m {
		obj, ok := raw.(map[string]any)
		if !ok {
			if f, numOK := asFloat(raw); numOK && f >= 0 {
				out = append(out, interactionSample{
					name:       name,
					ms:         f,
					sourceHint: inferSourceHint(name, "", reportPath),
				})
			}
			continue
		}
		sample := parseInteractionObj(name, obj, reportPath)
		if sample.p95Ms > 0 || sample.medianMs > 0 || sample.maxMs > 0 || sample.ms > 0 {
			out = append(out, sample)
		}
	}
	return out
}

func extractScenarioSlice(arr []any, reportPath string) []interactionSample {
	var out []interactionSample
	for i, raw := range arr {
		obj, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name := firstString(obj, "name", "scenario", "action", "id")
		if name == "" {
			name = fmt.Sprintf("scenario-%d", i+1)
		}
		sample := parseInteractionObj(name, obj, reportPath)
		if sample.p95Ms > 0 || sample.medianMs > 0 || sample.maxMs > 0 || sample.ms > 0 {
			out = append(out, sample)
		}
	}
	return out
}

func parseInteractionObj(name string, obj map[string]any, reportPath string) interactionSample {
	s := interactionSample{
		name:     name,
		medianMs: firstFloat(obj, "medianMs", "median", "p50Ms", "p50"),
		p95Ms:    firstFloat(obj, "p95Ms", "p95"),
		maxMs:    firstFloat(obj, "maxMs", "max"),
		ms:       firstFloat(obj, "ms", "durationMs", "latencyMs", "meanMs", "mean"),
	}
	explicitHint := firstString(obj, "sourceHint", "source", "file", "location", "hint")
	s.sourceHint = inferSourceHint(name, explicitHint, reportPath)
	return s
}

func inferSourceHint(name, explicit, reportPath string) string {
	if explicit != "" {
		return explicit
	}
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "hydrate"):
		return "app/hydrate_wasm.go"
	case strings.Contains(low, "keystroke") || strings.Contains(low, "input"):
		return "app/events_wasm.go"
	case strings.HasPrefix(low, "krause-") || strings.HasPrefix(low, "core-") || strings.HasPrefix(low, "deep-") || strings.HasPrefix(low, "enterprise-"):
		return "bench/vs-react/ (" + reportPath + ")"
	case reportPath != "":
		return reportPath
	default:
		return ""
	}
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func firstFloat(obj map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if f, ok := asFloat(obj[k]); ok && f > 0 {
			return f
		}
	}
	return 0
}

func firstString(obj map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func round2(v float64) float64 {
	if v >= 0 {
		return float64(int64(v*100+0.5)) / 100
	}
	return float64(int64(v*100-0.5)) / 100
}

// readBuildManifestWasm reads <outDir>/fw-manifest.json and returns the manifest
// with the project-relative path of the Wasm file it names. When there is no
// manifest, ok is false and note says why, unless there was simply no build.
func readBuildManifestWasm(projectDir, outDir string) (config.Manifest, string, bool, string) {
	if outDir == "" {
		outDir = "dist"
	}
	rel := filepath.ToSlash(filepath.Join(outDir, "fw-manifest.json"))
	raw, err := os.ReadFile(filepath.Join(projectDir, filepath.FromSlash(rel)))
	if err != nil {
		return config.Manifest{}, "", false, fmt.Sprintf("no wasmPath given and no build manifest at %s; run fw build, or pass wasmPath", rel)
	}
	var m config.Manifest
	if err := json.Unmarshal(raw, &m); err != nil || m.Assets.Wasm == "" {
		return config.Manifest{}, "", false, fmt.Sprintf("%s has no assets.wasm; pass wasmPath", rel)
	}
	wasmRel := filepath.ToSlash(filepath.Join(outDir, m.Assets.Wasm))
	return m, wasmRel, true, fmt.Sprintf("measured %s from %s (profile %q)", wasmRel, rel, m.Profile)
}
