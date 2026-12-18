// Command fw is the GoWebFrameWerks CLI for scaffolding, building, testing,
// vetting, sizing, exporting, and serving GoWebFrameWerks applications.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/devserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

const (
	exitOK            = 0
	exitFailure       = 1
	exitUsageOrConfig = 2
	exitPolicyGate    = 3
	exitMissingDep    = 4
	exitConflict      = 5
	exitInterrupted   = 130
)

// Envelope is the universal `--json` stdout payload for finite `fw` commands.
type Envelope struct {
	SchemaVersion int               `json:"schemaVersion"`
	Command       string            `json:"command"`
	OK            bool              `json:"ok"`
	ExitCode      int               `json:"exitCode"`
	DurationMs    int64             `json:"durationMs"`
	Data          any               `json:"data,omitempty"`
	Diagnostics   []diag.Diagnostic `json:"diagnostics"`
	Warnings      []string          `json:"warnings"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if ctx.Err() != nil && code != exitOK {
		os.Exit(exitInterrupted)
	}
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runWithIO(ctx, args, os.Stdin, stdout, stderr)
}

func runWithIO(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	start := time.Now()
	jsonOut, configPath, rest := extractGlobalFlags(args)

	if len(rest) == 0 || rest[0] == "--help" || rest[0] == "-h" || rest[0] == "help" {
		printUsage(stderr)
		if len(rest) == 0 {
			return exitUsageOrConfig
		}
		return exitOK
	}

	cmdName := rest[0]
	cmdArgs := rest[1:]
	wd, _ := os.Getwd()

	emit := func(code int, data any, diags []diag.Diagnostic, warns []string) int {
		if diags == nil {
			diags = []diag.Diagnostic{}
		}
		if warns == nil {
			warns = []string{}
		}
		if jsonOut {
			env := Envelope{
				SchemaVersion: config.SchemaVersionV1,
				Command:       cmdName,
				OK:            code == exitOK,
				ExitCode:      code,
				DurationMs:    time.Since(start).Milliseconds(),
				Data:          data,
				Diagnostics:   diags,
				Warnings:      warns,
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(env)
		} else {
			for _, w := range warns {
				fmt.Fprintf(stderr, "warning: %s\n", w)
			}
			for _, d := range diags {
				loc := d.File
				if d.Line > 0 {
					loc = fmt.Sprintf("%s:%d", d.File, d.Line)
				}
				if loc != "" {
					fmt.Fprintf(stderr, "[%s] %s: %s\n", d.Code, loc, d.Message)
				} else {
					fmt.Fprintf(stderr, "[%s] %s\n", d.Code, d.Message)
				}
			}
		}
		return code
	}

	// Commands that don't require an existing fw.json.
	switch cmdName {
	case "new":
		var tmpl, projName string
		for i := 0; i < len(cmdArgs); i++ {
			a := cmdArgs[i]
			switch {
			case strings.HasPrefix(a, "--template="):
				tmpl = strings.TrimPrefix(a, "--template=")
			case a == "--template" || a == "-t":
				if i+1 >= len(cmdArgs) {
					return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw new [--template=default|local-first] <name>"}}, nil)
				}
				i++
				tmpl = cmdArgs[i]
			case strings.HasPrefix(a, "-"):
				return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw new [--template=default|local-first] <name>"}}, nil)
			default:
				if projName != "" {
					return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw new [--template=default|local-first] <name>"}}, nil)
				}
				projName = a
			}
		}
		if projName == "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw new [--template=default|local-first] <name>"}}, nil)
		}
		res, err := tools.ScaffoldProjectWithOptions(wd, projName, tools.ScaffoldOptions{Template: tmpl})
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-CLI-NEW", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "created GoWebFrameWerks project %s (%d files)\n", res.ProjectDir, len(res.Files))
		}
		return emit(exitOK, res, nil, nil)

	case "doctor":
		fix, errMsg := parseDoctorFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		rep := tools.RunDoctorWithOptions(ctx, wd, configPath, fix)
		code := exitOK
		if !rep.OK {
			code = exitMissingDep
		}
		if !jsonOut {
			for _, fx := range rep.Fixes {
				fmt.Fprintf(stderr, "fixed: %s\n", fx)
			}
			for _, d := range rep.Dependencies {
				status := "missing"
				if d.Found {
					status = d.Path
				}
				fmt.Fprintf(stderr, "%-12s required=%-5v %s\n", d.Name, d.Required, status)
			}
		}
		return emit(code, rep, nil, nil)

	case "import":
		if len(cmdArgs) != 1 || strings.HasPrefix(cmdArgs[0], "-") {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw import <file.html|jsx>"}}, nil)
		}
		res, err := tools.ImportHTMLOrJSX(cmdArgs[0])
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-IMPORT", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			_, _ = io.WriteString(stdout, res.GoCode)
		}
		return emit(exitOK, res, nil, nil)
	}

	cfg, err := config.LoadProject(wd, configPath)
	if err != nil {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CONFIG", Severity: "error", Message: err.Error()}}, nil)
	}

	switch cmdName {
	case "build":
		profileStr, fastNoDwarf, simd, outDir, ok := parseBuildFlags(cmdArgs)
		if !ok {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "invalid flags for fw build"}}, nil)
		}
		res, err := builder.BuildWasm(ctx, builder.BuildOptions{
			ProjectDir:  wd,
			Config:      cfg,
			Profile:     builder.Profile(profileStr),
			FastNoDwarf: fastNoDwarf,
			SIMD:        simd || cfg.Build.SIMD,
			OutDir:      outDir,
		})
		if err != nil {
			return emit(exitFailure, res, res.Diagnostics, res.Warnings)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "built %s (%d bytes raw)\n", res.WasmFile, res.RawBytes)
		}
		return emit(exitOK, res, res.Diagnostics, res.Warnings)

	case "release":
		docker, force, outBin, ok := parseReleaseFlags(cmdArgs)
		if !ok {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "invalid flags for fw release"}}, nil)
		}
		res, err := builder.Release(ctx, builder.ReleaseOptions{
			ProjectDir: wd,
			Config:     cfg,
			Docker:     docker,
			Force:      force,
			BinaryOut:  outBin,
		})
		if err != nil {
			return emit(exitFailure, res, res.Wasm.Diagnostics, res.Wasm.Warnings)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "release built: %s + %s\n", res.Wasm.WasmFile, res.ServerBin)
		}
		return emit(exitOK, res, res.Wasm.Diagnostics, res.Wasm.Warnings)

	case "export":
		opts, ok := parseExportFlags(cmdArgs, wd, cfg)
		if !ok {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw export --out <dir> --target <host>"}}, nil)
		}
		res, err := builder.Export(opts)
		if err != nil {
			return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-EXPORT", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "exported %d files for %s into %s\n", len(res.Files), res.Target, res.OutDir)
		}
		return emit(exitOK, res, nil, nil)

	case "size":
		opts, errMsg := parseSizeFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		rep, err := tools.AnalyzeSizeWithOptions(ctx, wd, cfg, opts)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-SIZE", Severity: "error", Message: err.Error()}}, rep.Warnings)
		}
		if !rep.BudgetPassed {
			return emit(exitPolicyGate, rep, rep.Diagnostics, rep.Warnings)
		}
		return emit(exitOK, rep, rep.Diagnostics, rep.Warnings)

	case "symbolicate":
		wasmOrSym, stackArg, errMsg := parseSymbolicateFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		trace, traceErr := resolveStackTraceInput(stackArg, stdin)
		if traceErr != nil {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: traceErr.Error()}}, nil)
		}
		res, err := tools.Symbolicate(wd, cfg, wasmOrSym, trace)
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-SYMBOLICATE", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			outText := res.SymbolicatedTrace
			if !strings.HasSuffix(outText, "\n") {
				outText += "\n"
			}
			_, _ = io.WriteString(stdout, outText)
		}
		return emit(exitOK, res, nil, nil)

	case "buildreport":
		if len(cmdArgs) > 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "fw buildreport accepts no positional args or unknown flags"}}, nil)
		}
		rep, err := tools.RunBuildReport(ctx, wd, cfg)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-BUILDREPORT", Severity: "error", Message: err.Error()}}, nil)
		}
		return emit(exitOK, rep, nil, nil)

	case "reprobuild":
		if len(cmdArgs) > 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "fw reprobuild accepts no positional args or unknown flags"}}, nil)
		}
		rep, err := tools.RunReproBuild(ctx, wd, cfg)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-REPROBUILD", Severity: "error", Message: err.Error()}}, nil)
		}
		if !rep.Reproducible {
			return emit(exitPolicyGate, rep, []diag.Diagnostic{{Code: "FW-REPROBUILD-MISMATCH", Severity: "error", Message: "builds produced different SHA-256 hashes"}}, nil)
		}
		return emit(exitOK, rep, nil, nil)

	case "doclint":
		pos, errMsg := parseDocLintArgs(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		rep, err := tools.RunDocLint(wd, pos)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-DOCLINT", Severity: "error", Message: err.Error()}}, nil)
		}
		for _, d := range rep.Diagnostics {
			if d.Severity == "error" {
				return emit(exitPolicyGate, rep, rep.Diagnostics, nil)
			}
		}
		return emit(exitOK, rep, rep.Diagnostics, nil)

	case "vet":
		if len(cmdArgs) > 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "fw vet accepts no positional args or unknown flags"}}, nil)
		}
		rep, err := tools.RunVet(wd)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-VET", Severity: "error", Message: err.Error()}}, nil)
		}
		for _, d := range rep.Diagnostics {
			if d.Severity == "error" {
				return emit(exitPolicyGate, rep, rep.Diagnostics, nil)
			}
		}
		return emit(exitOK, rep, rep.Diagnostics, nil)

	case "fix":
		writeMode, targetDir, errMsg := parseFixFlags(cmdArgs, wd)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		rep, err := tools.RunFix(targetDir, writeMode)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-FIX", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			modeLabel := "dry-run"
			if rep.Write {
				modeLabel = "write"
			}
			fmt.Fprintf(stderr, "fw fix (%s): scanned %d files, %d replacements in %d files\n", modeLabel, rep.FilesScanned, rep.TotalReplacements, rep.FilesModified)
		}
		return emit(exitOK, rep, rep.Diagnostics, nil)

	case "workbench":
		addr, listOnly, targetDir, errMsg := parseWorkbenchFlags(cmdArgs, wd)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		if listOnly {
			cat, err := tools.DiscoverStories(targetDir)
			if err != nil {
				return emit(exitFailure, cat, []diag.Diagnostic{{Code: "FW-WORKBENCH", Severity: "error", Message: err.Error()}}, nil)
			}
			if !jsonOut {
				for _, s := range cat.Stories {
					fmt.Fprintf(stdout, "%s\t%s\t%s:%d\n", s.ID, s.Name, s.File, s.Line)
				}
			}
			return emit(exitOK, cat, nil, nil)
		}
		err := tools.RunWorkbenchServer(ctx, tools.WorkbenchOptions{
			RootDir: targetDir,
			Addr:    addr,
			OnReady: func(bound string) {
				if !jsonOut {
					fmt.Fprintf(stderr, "fw workbench listening on http://%s\n", bound)
				}
			},
		})
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-WORKBENCH", Severity: "error", Message: err.Error()}}, nil)
		}
		return exitOK

	case "test":
		lanesRaw, errMsg := parseTestFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		lanes := parseLanes(lanesRaw)
		rep := tools.RunTests(ctx, wd, cfg, lanes)
		var allDiags []diag.Diagnostic
		for _, l := range rep.Lanes {
			allDiags = append(allDiags, l.Diagnostics...)
		}
		if !rep.OK {
			return emit(exitFailure, rep, allDiags, nil)
		}
		return emit(exitOK, rep, allDiags, nil)

	case "check":
		wasmPath, errMsg := parseOptionalWasmFlag(cmdArgs, "fw check")
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		rep, code := tools.RunCheck(ctx, wd, cfg, wasmPath)
		var allDiags []diag.Diagnostic
		allDiags = append(allDiags, rep.Vet.Diagnostics...)
		allDiags = append(allDiags, rep.DocLint.Diagnostics...)
		for _, l := range rep.Tests.Lanes {
			allDiags = append(allDiags, l.Diagnostics...)
		}
		if rep.Size != nil {
			allDiags = append(allDiags, rep.Size.Diagnostics...)
		}
		return emit(code, rep, allDiags, nil)

	case "dev":
		if len(cmdArgs) > 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "invalid flags for fw dev"}}, nil)
		}
		err := devserver.Run(ctx, devserver.Options{ProjectDir: wd, Config: cfg, JSONStream: jsonOut})
		if errors.Is(err, devserver.ErrPortOrLockConflict) {
			return emit(exitConflict, nil, []diag.Diagnostic{{Code: "FW-DEV-CONFLICT", Severity: "error", Message: err.Error()}}, nil)
		}
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-DEV", Severity: "error", Message: err.Error()}}, nil)
		}
		return exitOK

	case "mcp":
		if len(cmdArgs) > 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "invalid flags for fw mcp"}}, nil)
		}
		err := mcpserver.ServeStdio(ctx, mcpserver.Options{ProjectDir: wd, Config: cfg, In: stdin, Out: stdout})
		if errors.Is(err, mcpserver.ErrLeaseConflict) {
			return emit(exitConflict, nil, []diag.Diagnostic{{Code: "FW-MCP-LEASE", Severity: "error", Message: err.Error()}}, nil)
		}
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-MCP", Severity: "error", Message: err.Error()}}, nil)
		}
		return exitOK

	default:
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: fmt.Sprintf("unknown command %q", cmdName)}}, nil)
	}
}

func extractGlobalFlags(args []string) (jsonOut bool, configPath string, rest []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--config" && i+1 < len(args):
			i++
			configPath = args[i]
		case strings.HasPrefix(a, "--config="):
			configPath = strings.TrimPrefix(a, "--config=")
		default:
			rest = append(rest, a)
		}
	}
	return jsonOut, configPath, rest
}

func parseDoctorFlags(args []string) (fix bool, errMsg string) {
	for _, a := range args {
		switch a {
		case "--fix":
			fix = true
		default:
			return false, fmt.Sprintf("unsupported flag or argument %q for fw doctor", a)
		}
	}
	return fix, ""
}

func parseFixFlags(args []string, wd string) (write bool, targetDir string, errMsg string) {
	seenWrite := false
	seenDryRun := false
	targetDir = wd
	hasTarget := false
	for _, a := range args {
		switch {
		case a == "--write":
			seenWrite = true
			write = true
		case a == "--dry-run":
			seenDryRun = true
		case strings.HasPrefix(a, "-"):
			return false, "", fmt.Sprintf("unsupported flag %q for fw fix", a)
		default:
			if hasTarget {
				return false, "", "fw fix accepts at most one target directory"
			}
			hasTarget = true
			if filepath.IsAbs(a) {
				targetDir = a
			} else {
				targetDir = filepath.Join(wd, a)
			}
		}
	}
	if seenWrite && seenDryRun {
		return false, "", "cannot combine --write and --dry-run for fw fix"
	}
	return write, targetDir, ""
}

func parseWorkbenchFlags(args []string, wd string) (addr string, listOnly bool, targetDir string, errMsg string) {
	addr = "127.0.0.1:3030"
	targetDir = wd
	hasTarget := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--list":
			listOnly = true
		case a == "--addr" && i+1 < len(args):
			i++
			addr = args[i]
		case strings.HasPrefix(a, "--addr="):
			addr = strings.TrimPrefix(a, "--addr=")
		case strings.HasPrefix(a, "-"):
			return "", false, "", fmt.Sprintf("unsupported flag %q for fw workbench", a)
		default:
			if hasTarget {
				return "", false, "", "fw workbench accepts at most one target directory"
			}
			hasTarget = true
			if filepath.IsAbs(a) {
				targetDir = a
			} else {
				targetDir = filepath.Join(wd, a)
			}
		}
	}
	return addr, listOnly, targetDir, ""
}

func parseTestFlags(args []string) (lane string, errMsg string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--lane" && i+1 < len(args):
			i++
			lane = args[i]
		case strings.HasPrefix(a, "--lane="):
			lane = strings.TrimPrefix(a, "--lane=")
		case a == "--watch":
			return "", "--watch is not supported by fw test; run `fw test --lane ...` or use `fw dev`"
		default:
			return "", fmt.Sprintf("unsupported flag or argument %q for fw test", a)
		}
	}
	return lane, ""
}

func parseSizeFlags(args []string) (tools.SizeOptions, string) {
	var opts tools.SizeOptions
	addRouteBudgetSpec := func(raw string) string {
		if strings.TrimSpace(raw) == "" {
			return "empty value for --route-budget (expected <route>=<bytes>)"
		}
		for _, item := range strings.Split(raw, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			eq := strings.LastIndexByte(item, '=')
			if eq <= 0 || eq == len(item)-1 {
				return fmt.Sprintf("invalid --route-budget %q (expected <route>=<bytes>)", item)
			}
			route := strings.TrimSpace(item[:eq])
			valStr := strings.TrimSpace(item[eq+1:])
			if err := config.ValidateRouteBudgetKey(route); err != nil {
				return fmt.Sprintf("invalid --route-budget route %q: %v", route, err)
			}
			limit, err := strconv.ParseInt(valStr, 10, 64)
			if err != nil || limit < 0 {
				return fmt.Sprintf("invalid --route-budget byte limit %q for route %q (expected non-negative integer)", valStr, route)
			}
			if opts.RouteBudgets == nil {
				opts.RouteBudgets = make(map[string]int64)
			}
			opts.RouteBudgets[route] = limit
		}
		return ""
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--wasm" && i+1 < len(args):
			i++
			opts.WasmPath = args[i]
		case strings.HasPrefix(a, "--wasm="):
			opts.WasmPath = strings.TrimPrefix(a, "--wasm=")
		case a == "--routes-dir" && i+1 < len(args):
			i++
			opts.RoutesDir = args[i]
		case strings.HasPrefix(a, "--routes-dir="):
			opts.RoutesDir = strings.TrimPrefix(a, "--routes-dir=")
		case a == "--route-budget" && i+1 < len(args):
			i++
			if errMsg := addRouteBudgetSpec(args[i]); errMsg != "" {
				return opts, errMsg
			}
		case strings.HasPrefix(a, "--route-budget="):
			if errMsg := addRouteBudgetSpec(strings.TrimPrefix(a, "--route-budget=")); errMsg != "" {
				return opts, errMsg
			}
		default:
			return opts, fmt.Sprintf("unsupported flag or argument %q for fw size", a)
		}
	}
	return opts, ""
}

func parseOptionalWasmFlag(args []string, cmdLabel string) (wasmPath string, errMsg string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--wasm" && i+1 < len(args):
			i++
			wasmPath = args[i]
		case strings.HasPrefix(a, "--wasm="):
			wasmPath = strings.TrimPrefix(a, "--wasm=")
		default:
			return "", fmt.Sprintf("unsupported flag or argument %q for %s", a, cmdLabel)
		}
	}
	return wasmPath, ""
}

func parseSymbolicateFlags(args []string) (wasmOrSym string, stackArg string, errMsg string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--wasm" && i+1 < len(args):
			i++
			wasmOrSym = args[i]
		case strings.HasPrefix(a, "--wasm="):
			wasmOrSym = strings.TrimPrefix(a, "--wasm=")
		case a == "--sym" && i+1 < len(args):
			i++
			wasmOrSym = args[i]
		case strings.HasPrefix(a, "--sym="):
			wasmOrSym = strings.TrimPrefix(a, "--sym=")
		case a == "--stack" && i+1 < len(args):
			i++
			stackArg = args[i]
		case strings.HasPrefix(a, "--stack="):
			stackArg = strings.TrimPrefix(a, "--stack=")
		default:
			return "", "", fmt.Sprintf("unsupported flag or argument %q for fw symbolicate", a)
		}
	}
	return wasmOrSym, stackArg, ""
}

func resolveStackTraceInput(stackArg string, stdin io.Reader) (string, error) {
	if stackArg != "" && stackArg != "-" {
		if !strings.ContainsAny(stackArg, "\r\n") {
			if info, err := os.Stat(stackArg); err == nil && !info.IsDir() {
				raw, readErr := os.ReadFile(stackArg)
				if readErr != nil {
					return "", fmt.Errorf("read stack file %q: %w", stackArg, readErr)
				}
				return string(raw), nil
			}
		}
		return stackArg, nil
	}
	if stdin == nil {
		return "", errors.New("stack trace required via --stack or stdin")
	}
	if f, ok := stdin.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
			return "", errors.New("stack trace required via --stack <trace|file> or piped stdin")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		return "", fmt.Errorf("read stack trace from stdin: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "", errors.New("stack trace on stdin is empty (or pass --stack)")
	}
	return string(raw), nil
}

func parseDocLintArgs(args []string) ([]string, string) {
	var pos []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			return nil, fmt.Sprintf("unsupported flag %q for fw doclint", a)
		}
		pos = append(pos, a)
	}
	return pos, ""
}

func parseBuildFlags(args []string) (profile string, fastNoDwarf bool, simd bool, outDir string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--fast-no-dwarf":
			fastNoDwarf = true
		case a == "--simd":
			simd = true
		case a == "--profile" && i+1 < len(args):
			i++
			profile = args[i]
		case strings.HasPrefix(a, "--profile="):
			profile = strings.TrimPrefix(a, "--profile=")
		case a == "--out" && i+1 < len(args):
			i++
			outDir = args[i]
		case strings.HasPrefix(a, "--out="):
			outDir = strings.TrimPrefix(a, "--out=")
		default:
			return "", false, false, "", false
		}
	}
	return profile, fastNoDwarf, simd, outDir, true
}

func parseReleaseFlags(args []string) (docker bool, force bool, outBin string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--docker":
			docker = true
		case a == "--force":
			force = true
		case a == "--out" && i+1 < len(args):
			i++
			outBin = args[i]
		case strings.HasPrefix(a, "--out="):
			outBin = strings.TrimPrefix(a, "--out=")
		default:
			return false, false, "", false
		}
	}
	return docker, force, outBin, true
}

func parseExportFlags(args []string, wd string, cfg config.Config) (builder.ExportOptions, bool) {
	opts := builder.ExportOptions{
		DistDir: cfg.App.OutDir,
		Config:  cfg,
	}
	if opts.DistDir == "" {
		opts.DistDir = "./dist"
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--out" && i+1 < len(args):
			i++
			opts.OutDir = args[i]
		case strings.HasPrefix(a, "--out="):
			opts.OutDir = strings.TrimPrefix(a, "--out=")
		case a == "--target" && i+1 < len(args):
			i++
			opts.Target = args[i]
		case strings.HasPrefix(a, "--target="):
			opts.Target = strings.TrimPrefix(a, "--target=")
		case a == "--precompressed-edge":
			opts.PrecompressedEdge = true
		case a == "--allow-csr-fallback":
			opts.AllowCSRFallback = true
		case a == "--api-origin" && i+1 < len(args):
			i++
			opts.APIOrigin = args[i]
		case strings.HasPrefix(a, "--api-origin="):
			opts.APIOrigin = strings.TrimPrefix(a, "--api-origin=")
		default:
			return opts, false
		}
	}
	if opts.OutDir == "" || opts.Target == "" {
		return opts, false
	}
	return opts, true
}

func parseLanes(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `fw — GoWebFrameWerks CLI

Usage:
  fw <command> [--json] [--config <path>] [options]

Commands:
  new <name>          Scaffold a new GoWebFrameWerks project
  build               Build client Wasm bundle (--profile release|dev|tinygo [--simd])
  release             Build production Wasm + static server binary (--docker [--force])
  export              Export static/CDN bundle (--out <dir> --target <host>)
  test                Run test lanes (--lane unit,race,wasm,tinygo,hydration,browser,perf)
  vet                 Run GoWebFrameWerks static AST checks
  fix                 Run automated AST codemods (--dry-run | --write)
  workbench           Start isolated component story workbench (--addr :3030 | --list)
  doclint             Run 5-pillar documentation linter
  size                Analyze Wasm size, heavy imports, and per-route budgets (--wasm <path> --route-budget <route>=<bytes>)
  symbolicate         Symbolicate a Wasm stack trace (--wasm <path> --stack <trace|file>)
  buildreport         Analyze compiler actiongraph timings
  reprobuild          Verify reproducible SHA-256 Wasm builds
  doctor              Verify toolchain dependencies (--fix)
  import <file>       Convert static HTML5/JSX to Go h.* + css.Style
  check               Run aggregate CI gate (vet + doclint + unit + size)
  dev                 Start in-process dev server (hook)
  mcp                 Start stdio MCP server (hook)`)
}
