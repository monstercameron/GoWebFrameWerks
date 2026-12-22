// Command fw is the GoWebFrameWerks CLI for scaffolding, building, testing,
// vetting, sizing, exporting, and serving GoWebFrameWerks applications.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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
	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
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
	jsonOut, configPath, rest, flagErr := extractGlobalFlags(args)
	if flagErr != "" {
		fmt.Fprintln(stderr, "fw: "+flagErr)
		return exitUsageOrConfig
	}

	if len(rest) > 1 && rest[0] == "help" {
		h, ok := helpFor(rest[1])
		if !ok {
			fmt.Fprintf(stderr, "fw: no help for %q; run fw help for the commands\n", rest[1])
			return exitUsageOrConfig
		}
		printCommandHelp(stdout, rest[1], h)
		return exitOK
	}
	if len(rest) > 1 && wantsHelp(rest[1:]) {
		if h, ok := helpFor(rest[0]); ok {
			printCommandHelp(stdout, rest[0], h)
			return exitOK
		}
	}

	if len(rest) == 0 || rest[0] == "--help" || rest[0] == "-h" || rest[0] == "help" {
		printUsage(stderr)
		if len(rest) == 0 {
			return exitUsageOrConfig
		}
		return exitOK
	}

	cmdName := rest[0]
	if cmdName == "--version" {
		cmdName = "version"
	}
	cmdArgs := rest[1:]
	wd, _ := os.Getwd()

	emit := func(code int, data any, diags []diag.Diagnostic, warns []string) int {
		if diags == nil {
			diags = []diag.Diagnostic{}
		}
		for i := range diags {
			if diags[i].Code == "FW-CLI-USAGE" && !strings.Contains(diags[i].Message, "--help") {
				if _, ok := helpFor(cmdName); ok {
					diags[i].Message += "; " + usageHint(cmdName)
				}
			}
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
			// fw dev streams one JSON value per line, so its envelope is one line too.
			if cmdName != "dev" {
				enc.SetIndent("", "  ")
			}
			_ = enc.Encode(env)
		} else {
			for _, w := range warns {
				fmt.Fprintf(stderr, "warning: %s\n", w)
			}
			for _, d := range diags {
				fmt.Fprintln(stderr, diag.FormatLine(d))
			}
		}
		return code
	}

	// Commands that don't require an existing fw.json.
	switch cmdName {
	case "serve", "migrate", "status":
		return runWireCommand(ctx, cmdName, cmdArgs, jsonOut, configPath, stdout, stderr, emit)
	case "debug":
		return runDebugCommand(ctx, wd, cmdArgs, jsonOut, stdin, stdout, stderr, emit)
	case "replay":
		return runReplayCommand(ctx, wd, cmdArgs, jsonOut, stdout, stderr, emit)
	case "version":
		if len(cmdArgs) != 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "version takes no arguments"}}, nil)
		}
		return runVersion(wd, stdout, jsonOut, emit)

	case "new":
		projName, opts, errMsg := parseNewFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		res, err := tools.ScaffoldProjectWithOptions(wd, projName, opts)
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-CLI-NEW", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "created GoWebFrameWerks project %s (%d files; framework %s)\n", res.ProjectDir, len(res.Files), tools.PinnedFrameworkVersion())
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
				} else if d.Note != "" {
					status = "missing (" + d.Note + ")"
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

	case "audit":
		if len(cmdArgs) > 0 {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "fw audit accepts no positional args or unknown flags (use global --json for JSON output)"}}, nil)
		}
		rep, err := tools.RunAudit(wd)
		if err != nil {
			return emit(exitFailure, rep, []diag.Diagnostic{{Code: "FW-AUDIT", Severity: "error", Message: err.Error()}}, nil)
		}
		code := exitOK
		if !rep.OK {
			code = exitPolicyGate
		}
		if !jsonOut {
			for _, c := range rep.Checks {
				fmt.Fprintf(stderr, "[%-4s] %s — %s\n", strings.ToUpper(c.Status), c.Name, c.Message)
				for _, f := range c.Findings {
					fmt.Fprintf(stderr, "       - %s\n", f)
				}
				if c.Hint != "" && c.Status != "pass" {
					fmt.Fprintf(stderr, "       hint: %s\n", c.Hint)
				}
			}
			fmt.Fprintf(stderr, "score: %s (warn=%d fail=%d)\n", rep.Score, rep.Warned, rep.Failed)
			return code
		}
		return emit(code, rep, rep.Diagnostics, nil)

	case "browser":
		return runBrowserCommand(ctx, wd, cmdArgs, jsonOut, stderr, emit)

	case "soak":
		opts, errMsg := parseSoakFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		res, err := tools.RunSoak(ctx, opts)
		if !jsonOut {
			fmt.Fprintf(stderr, "fw soak %s: actions=%d duration=%dms errors=%d jsHeap=%d->%d goHeap=%d->%d goroutines=%d->%d domNodes=%d ok=%v\n",
				res.URL, res.Actions, res.DurationMs, len(res.Errors),
				res.JSHeapStartBytes, res.JSHeapEndBytes,
				res.GoHeapStartBytes, res.GoHeapEndBytes,
				res.GoroutinesStart, res.GoroutinesEnd,
				res.DOMNodesEnd, res.OK)
		}
		if errors.Is(err, tools.ErrMissingDependency) {
			return emit(exitMissingDep, res, res.Diagnostics, nil)
		}
		if err != nil || !res.OK {
			diags := res.Diagnostics
			if len(diags) == 0 && err != nil {
				diags = []diag.Diagnostic{{Code: "FW-SOAK-FAILED", Severity: "error", Message: err.Error()}}
			}
			return emit(exitFailure, res, diags, nil)
		}
		return emit(exitOK, res, res.Diagnostics, nil)

	case "extract-i18n":
		opts, errMsg := parseExtractI18nFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		res, err := tools.ExtractI18n(wd, opts)
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-EXTRACT-I18N", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "extracted %d i18n key(s) from %d file(s) -> %s (%s)\n", res.TotalKeys, res.FilesScanned, res.OutFile, res.Format)
		}
		return emit(exitOK, res, nil, nil)

	case "generate":
		force := len(cmdArgs) == 1 && cmdArgs[0] == "--force"
		if len(cmdArgs) > 0 && !force {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw generate [--force]"}}, nil)
		}
		res, err := tools.GenerateFeed(wd, force)
		if err != nil {
			code := exitUsageOrConfig
			if errors.Is(err, tools.ErrGeneratedEdited) {
				code = exitConflict
			}
			return emit(code, nil, []diag.Diagnostic{{Code: "FW-CONFIG", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "generated: %d written, %d removed, %d unchanged\n", len(res.Written), len(res.Removed), len(res.Unchanged))
		}
		return emit(exitOK, res, nil, nil)

	case "gen-routes":
		outFile, pkgName, errMsg := parseGenRoutesFlags(cmdArgs, wd)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		routes, err := tools.WriteTypedRoutes(wd, outFile, pkgName)
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-GEN-ROUTES", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "generated %d typed route(s) -> %s (package %s)\n", len(routes), outFile, pkgName)
		}
		return emit(exitOK, map[string]any{"out": outFile, "package": pkgName, "routes": routes}, nil, nil)

	case "update":
		opts, errMsg := parseUpdateFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		res, err := tools.UpdateProject(wd, opts)
		if err != nil {
			return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-UPDATE", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			mode := "updated"
			if res.DryRun {
				mode = "dry-run"
			}
			fmt.Fprintf(stderr, "fw update (%s): %s -> %s, %d edit(s) across %d file(s), %d hint(s)\n",
				mode, res.FromVersion, res.ToVersion, len(res.Edits), res.FilesModified, len(res.Hints))
			for _, h := range res.Hints {
				fmt.Fprintf(stderr, "hint: %s:%d %s [%s] %s\n", h.File, h.Line, h.Rule, h.Symbol, h.Message)
			}
			if len(res.UntypedFiles) > 0 {
				fmt.Fprintf(stderr, "fw update: type information was unavailable for %d file(s); their rules matched by name: %s\n", len(res.UntypedFiles), strings.Join(res.UntypedFiles, ", "))
			}
		}
		return emit(exitOK, res, nil, nil)
	}

	cfg, err := config.LoadProject(wd, configPath)
	if err != nil {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CONFIG", Severity: "error", Message: err.Error()}}, nil)
	}

	switch cmdName {
	case "dev", "build", "check", "vet":
		if w := staleCLIWarning(wd); w != "" {
			if jsonOut {
				inner := emit
				emit = func(code int, data any, diags []diag.Diagnostic, warns []string) int {
					return inner(code, data, diags, append([]string{w}, warns...))
				}
			} else {
				fmt.Fprintf(stderr, "warning: %s\n", w)
			}
		}
	}

	switch cmdName {
	case "build":
		profileStr, fastNoDwarf, simd, experimental, islandsOnly, elementTag, outDir, ok := parseBuildCommandFlags(cmdArgs)
		if !ok {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "invalid flags for fw build"}}, nil)
		}
		if elementTag != "" {
			if err := builder.ValidateCustomElementTag(elementTag); err != nil {
				return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: err.Error()}}, nil)
			}
		}
		if twVet, vetErr := tools.RunTWVet(wd); vetErr != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-VET-TW-CLASS", Severity: "error", Message: vetErr.Error()}}, nil)
		} else if len(twVet.Diagnostics) > 0 {
			return emit(exitFailure, nil, twVet.Diagnostics, nil)
		}
		if outDir == "" && builder.Profile(profileStr) == builder.ProfileDev {
			// A dev build never writes app.outDir, which the release build owns (#174).
			outDir = builder.DevOutDir(wd)
		}
		buildCfg := cfg
		if islandsOnly {
			modPath, err := builder.ResolveModulePath(wd)
			if err != nil {
				return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-BUILD-ISLANDS", Severity: "error", Message: err.Error()}}, nil)
			}
			islandEntry := filepath.Join(wd, ".fw", "islands_gen", "main.go")
			if _, err := builder.WriteIslandEntrypoint(wd, islandEntry, modPath); err != nil {
				return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-BUILD-ISLANDS", Severity: "error", Message: err.Error()}}, nil)
			}
			buildCfg.App.ClientPkg = "./.fw/islands_gen"
		}
		res, err := builder.BuildWasm(ctx, builder.BuildOptions{
			ProjectDir:   wd,
			Config:       buildCfg,
			Profile:      builder.Profile(profileStr),
			FastNoDwarf:  fastNoDwarf,
			SIMD:         simd || cfg.Build.SIMD,
			Experimental: experimental || cfg.Build.Experimental,
			OutDir:       outDir,
		})
		if err != nil {
			return emit(exitFailure, res, builder.FailureDiagnostics(res.Diagnostics, err), res.Warnings)
		}
		if elementTag != "" {
			targetOut := outDir
			if targetOut == "" {
				targetOut = res.OutDir
			}
			wasmURL := "/" + filepath.Base(res.WasmFile)
			if _, err := builder.WriteElementExport(targetOut, builder.ElementExportOptions{
				TagName: elementTag,
				WasmURL: wasmURL,
			}); err != nil {
				return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-BUILD-ELEMENT", Severity: "error", Message: err.Error()}}, res.Warnings)
			}
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "built %s (%d bytes raw)\n", res.WasmFile, res.RawBytes)
			for _, note := range res.Notes {
				fmt.Fprintln(stderr, note)
			}
		}
		return emit(exitOK, res, res.Diagnostics, res.Warnings)

	case "release":
		docker, force, experimental, dualSIMD, outBin, ok := parseReleaseCommandFlags(cmdArgs)
		if !ok {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "invalid flags for fw release"}}, nil)
		}
		if twVet, vetErr := tools.RunTWVet(wd); vetErr != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-VET-TW-CLASS", Severity: "error", Message: vetErr.Error()}}, nil)
		} else if len(twVet.Diagnostics) > 0 {
			return emit(exitFailure, nil, twVet.Diagnostics, nil)
		}
		res, err := builder.Release(ctx, builder.ReleaseOptions{
			ProjectDir:   wd,
			Config:       cfg,
			Docker:       docker,
			Force:        force,
			DualSIMD:     dualSIMD || cfg.Build.DualSIMD,
			Experimental: experimental || cfg.Build.Experimental,
			BinaryOut:    outBin,
		})
		if err != nil {
			return emit(exitFailure, res, builder.FailureDiagnostics(res.Wasm.Diagnostics, err), res.Wasm.Warnings)
		}
		report, reportWarns, repErr := builder.ReportRelease(res.Wasm.OutDir)
		warns := append(res.Wasm.Warnings, reportWarns...)
		if repErr != nil {
			warns = append(warns, repErr.Error())
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "release built: %s + %s\n", res.Wasm.WasmFile, res.ServerBin)
			for _, note := range res.Wasm.Notes {
				fmt.Fprintln(stderr, note)
			}
			fmt.Fprintf(stderr, "release output %s: %d files, %d bytes embedded in the server binary\n", report.Dir, report.Files, report.Bytes)
		}
		return emit(exitOK, struct {
			builder.ReleaseResult
			Dist builder.ReleaseReport `json:"dist"`
		}{res, report}, res.Wasm.Diagnostics, warns)

	case "export":
		opts, pprOpts, ok := parseExportFlagsWithPPR(cmdArgs, wd, cfg)
		if !ok {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "usage: fw export --out <dir> --target <host> [--ppr] | --out <dir> --target static --ssr"}}, nil)
		}
		res, err := builder.Export(opts)
		if err != nil {
			code := "FW-EXPORT"
			if strings.HasPrefix(err.Error(), "FW-EXPORT-COLLISION") {
				code = "FW-EXPORT-COLLISION"
			}
			return emit(exitFailure, res, []diag.Diagnostic{{Code: code, Severity: "error", Message: err.Error()}}, res.Warnings)
		}
		if pprOpts.Enabled {
			routes, collectErr := builder.CollectExportedHTMLRoutes(res.OutDir)
			if collectErr != nil {
				return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-EXPORT-PPR", Severity: "error", Message: collectErr.Error()}}, res.Warnings)
			}
			manifest, pprErr := builder.WritePPRExport(res.OutDir, routes)
			if pprErr != nil {
				return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-EXPORT-PPR", Severity: "error", Message: pprErr.Error()}}, res.Warnings)
			}
			shellPaths := make([]string, 0, len(manifest.Routes))
			for _, entry := range manifest.Routes {
				shellPaths = append(shellPaths, entry.ShellPath)
			}
			sort.Strings(shellPaths)
			res.Files = append(res.Files, shellPaths...)
			res.Files = append(res.Files, "ppr-manifest.json")
			if !jsonOut {
				fmt.Fprintf(stderr, "extracted %d PPR shell(s) -> %s/ppr-manifest.json\n", len(manifest.Routes), res.OutDir)
			}
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "exported %d files for %s into %s\n", len(res.Files), res.Target, res.OutDir)
		}
		return emit(exitOK, res, nil, res.Warnings)

	case "deploy":
		opts, errMsg := parseDeployFlags(cmdArgs, wd, cfg)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		res, err := builder.Deploy(ctx, opts)
		if err != nil {
			return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-DEPLOY", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			mode := "deployed"
			if res.DryRun {
				mode = "dry-run deploy plan"
			}
			fmt.Fprintf(stderr, "%s for %s (%d command(s))\n", mode, res.Target, len(res.Commands))
		}
		return emit(exitOK, res, nil, nil)

	case "add":
		opts, errMsg := tools.ParseAddFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		res, err := tools.RunAddRecipe(wd, opts)
		if err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-CLI-ADD", Severity: "error", Message: err.Error()}}, nil)
		}
		if !jsonOut {
			fmt.Fprintf(stderr, "added recipe %s (%s) into %s (%d file(s))\n", res.Recipe, res.Name, res.Dir, len(res.Files))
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
		if !jsonOut {
			_, _ = io.WriteString(stdout, tools.SizeTable(rep))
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
		return emit(exitOK, res, nil, res.Warnings)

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
		perfOnly := false
		var pattern string
		for _, a := range cmdArgs {
			switch {
			case a == "--perf":
				perfOnly = true
			case strings.HasPrefix(a, "-") || pattern != "":
				return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: "fw vet accepts --perf and at most one package pattern or directory"}}, nil)
			default:
				pattern = a
			}
		}
		vetRoot, targetErr := vetTargetDir(wd, pattern)
		if targetErr != nil {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: targetErr.Error()}}, nil)
		}
		var (
			rep tools.VetResult
			err error
		)
		if perfOnly {
			rep, err = tools.RunPerfVet(vetRoot)
		} else {
			rep, err = tools.RunVet(vetRoot)
		}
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
		testOpts, errMsg := parseTestFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		testOpts.Matrix = mcpserver.RunMatrixLane
		testOpts.Managed = mcpserver.RunManagedLane
		rep := tools.RunTestsWithOptions(ctx, wd, cfg, testOpts)
		var allDiags []diag.Diagnostic
		for _, l := range rep.Lanes {
			allDiags = append(allDiags, l.Diagnostics...)
		}
		if !rep.OK {
			return emit(exitFailure, rep, allDiags, nil)
		}
		return emit(exitOK, rep, allDiags, nil)

	case "check":
		checkOpts, errMsg := parseCheckFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		var report json.RawMessage
		if checkOpts.wirePath != "" {
			_, result, err := inspectWire(ctx, checkOpts.wirePath)
			if err != nil {
				return wireFailure(ctx, err, emit)
			}
			report = result
			if !jsonOut {
				fmt.Fprintln(stdout, string(report))
			}
		}
		checkOpts.Experimental = checkOpts.Experimental || cfg.Build.Experimental
		rep, code := tools.RunCheckWithOptions(ctx, wd, cfg, checkOpts.CheckOptions)
		return emit(code, wireCheckResult{CheckResult: rep, Wire: report}, checkEnvelopeDiagnostics(rep), nil)

	case "dev":
		devOpts, errMsg := parseDevFlags(cmdArgs)
		if errMsg != "" {
			return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
		}
		events := devserver.NewEventPrinter(stdout, stderr, jsonOut)
		err := devserver.Run(ctx, devserver.Options{ProjectDir: wd, Config: cfg, JSONStream: jsonOut, OnEvent: events.Print, ProdParity: devOpts.prodParity, PreviewAddr: devOpts.previewAddr, OpenBrowser: devOpts.browser})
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

// extractGlobalFlags splits the global flags from the command line. A trailing
// --config with no value is reported in errMsg instead of reaching a command.
func extractGlobalFlags(args []string) (jsonOut bool, configPath string, rest []string, errMsg string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--config" && i+1 >= len(args):
			errMsg = "--config requires a path"
		case a == "--config":
			i++
			configPath = args[i]
		case strings.HasPrefix(a, "--config="):
			configPath = strings.TrimPrefix(a, "--config=")
		default:
			rest = append(rest, a)
		}
	}
	return jsonOut, configPath, rest, errMsg
}

func parseNewFlags(args []string) (projName string, opts tools.ScaffoldOptions, errMsg string) {
	const usage = "usage: fw new [--template=default|local-first|crud|feed] [--table=<name>] [--dir=<name>] [--experimental] <name> | fw new crud --table <name>"
	var (
		tmpl         string
		table        string
		dirFlag      string
		nameFlag     string
		posName      string
		experimental bool
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--experimental":
			experimental = true
		case strings.HasPrefix(a, "--template="):
			tmpl = strings.TrimPrefix(a, "--template=")
		case a == "--template" || a == "-t":
			if i+1 >= len(args) {
				return "", opts, usage
			}
			i++
			tmpl = args[i]
		case strings.HasPrefix(a, "--table="):
			table = strings.TrimPrefix(a, "--table=")
		case a == "--table":
			if i+1 >= len(args) {
				return "", opts, usage
			}
			i++
			table = args[i]
		case strings.HasPrefix(a, "--dir="):
			dirFlag = strings.TrimPrefix(a, "--dir=")
		case a == "--dir":
			if i+1 >= len(args) {
				return "", opts, usage
			}
			i++
			dirFlag = args[i]
		case strings.HasPrefix(a, "--name="):
			nameFlag = strings.TrimPrefix(a, "--name=")
		case a == "--name":
			if i+1 >= len(args) {
				return "", opts, usage
			}
			i++
			nameFlag = args[i]
		case strings.HasPrefix(a, "-"):
			return "", opts, usage
		default:
			if posName != "" {
				return "", opts, usage
			}
			posName = a
		}
	}

	explicitName := dirFlag
	if explicitName == "" {
		explicitName = nameFlag
	}

	// Shorthand: `fw new crud --table <name> [--dir <dir>|--name <name>]`
	if posName == tools.TemplateCRUD && (tmpl == "" || strings.EqualFold(strings.TrimSpace(tmpl), tools.TemplateCRUD)) && (table != "" || explicitName != "") {
		tmpl = tools.TemplateCRUD
		posName = ""
	}

	normTmpl := strings.ToLower(strings.TrimSpace(tmpl))
	if table != "" && normTmpl != tools.TemplateCRUD {
		return "", opts, "--table is only supported with --template=crud or `fw new crud --table <name>`"
	}

	if normTmpl == tools.TemplateCRUD {
		if strings.TrimSpace(table) == "" {
			table = "items"
		}
		sanitized, err := tools.SanitizeCRUDProjectName(table)
		if err != nil {
			return "", opts, err.Error()
		}
		projName = posName
		if explicitName != "" {
			projName = explicitName
		}
		if projName == "" {
			projName = sanitized
		}
		opts = tools.ScaffoldOptions{
			Template:     tools.TemplateCRUD,
			Table:        table,
			Experimental: experimental,
		}
		return projName, opts, ""
	}

	projName = posName
	if explicitName != "" {
		projName = explicitName
	}
	if projName == "" {
		return "", opts, usage
	}
	opts = tools.ScaffoldOptions{
		Template:     tmpl,
		Experimental: experimental,
	}
	return projName, opts, ""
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

// devFlags holds the parsed options of `fw dev`.
type devFlags struct {
	prodParity  bool
	previewAddr string
	browser     bool
}

// parseDevFlags parses `fw dev` arguments: --prod-parity, and --preview <addr>
// or --preview=<addr> to start the opt-in preview listener. It returns a usage
// message when a flag is unknown or --preview has no address.
func parseDevFlags(args []string) (devFlags, string) {
	const usage = "invalid flags for fw dev"
	var f devFlags
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--prod-parity":
			f.prodParity = true
		case a == "--browser":
			f.browser = true
		case a == "--preview":
			if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "--") {
				return devFlags{}, "--preview needs an address, for example --preview 0.0.0.0:3001"
			}
			i++
			f.previewAddr = args[i]
		case strings.HasPrefix(a, "--preview="):
			addr := strings.TrimPrefix(a, "--preview=")
			if addr == "" {
				return devFlags{}, "--preview needs an address, for example --preview=0.0.0.0:3001"
			}
			f.previewAddr = addr
		default:
			return devFlags{}, usage
		}
	}
	return f, ""
}

func parseTestFlags(args []string) (tools.TestOptions, string) {
	var (
		opts       tools.TestOptions
		lanesRaw   string
		useBrowser bool
		useSoak    bool
	)
	opts.Browser.Timeout = 60 * time.Second

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--lane":
			if i+1 >= len(args) {
				return opts, "missing value for --lane in fw test"
			}
			i++
			lanesRaw = args[i]
		case strings.HasPrefix(a, "--lane="):
			lanesRaw = strings.TrimPrefix(a, "--lane=")
		case a == "--browser":
			useBrowser = true
		case a == "--experimental":
			opts.Experimental = true
		case a == "--soak":
			if i+1 >= len(args) {
				return opts, "missing value for --soak in fw test"
			}
			i++
			d, err := time.ParseDuration(args[i])
			if err != nil || d <= 0 {
				return opts, fmt.Sprintf("invalid --soak %q for fw test (expected positive Go duration, e.g. 30s)", args[i])
			}
			opts.SoakDuration = d
			useSoak = true
		case strings.HasPrefix(a, "--soak="):
			rawDur := strings.TrimPrefix(a, "--soak=")
			d, err := time.ParseDuration(rawDur)
			if err != nil || d <= 0 {
				return opts, fmt.Sprintf("invalid --soak %q for fw test (expected positive Go duration, e.g. 30s)", rawDur)
			}
			opts.SoakDuration = d
			useSoak = true
		case a == "--seed":
			if i+1 >= len(args) {
				return opts, "missing value for --seed in fw test"
			}
			i++
			n, err := strconv.ParseInt(args[i], 10, 64)
			if err != nil {
				return opts, fmt.Sprintf("invalid --seed %q for fw test (expected integer)", args[i])
			}
			opts.SoakSeed = n
		case strings.HasPrefix(a, "--seed="):
			rawN := strings.TrimPrefix(a, "--seed=")
			n, err := strconv.ParseInt(rawN, 10, 64)
			if err != nil {
				return opts, fmt.Sprintf("invalid --seed %q for fw test (expected integer)", rawN)
			}
			opts.SoakSeed = n
		case a == "--url":
			if i+1 >= len(args) {
				return opts, "missing value for --url in fw test"
			}
			i++
			opts.Browser.URL = args[i]
		case strings.HasPrefix(a, "--url="):
			opts.Browser.URL = strings.TrimPrefix(a, "--url=")
		case a == "--script":
			if i+1 >= len(args) {
				return opts, "missing value for --script in fw test"
			}
			i++
			opts.Browser.Script = args[i]
		case strings.HasPrefix(a, "--script="):
			opts.Browser.Script = strings.TrimPrefix(a, "--script=")
		case a == "--timeout":
			if i+1 >= len(args) {
				return opts, "missing value for --timeout in fw test"
			}
			i++
			d, err := time.ParseDuration(args[i])
			if err != nil || d <= 0 {
				return opts, fmt.Sprintf("invalid --timeout %q for fw test (expected positive Go duration, e.g. 60s)", args[i])
			}
			opts.Browser.Timeout = d
		case strings.HasPrefix(a, "--timeout="):
			rawDur := strings.TrimPrefix(a, "--timeout=")
			d, err := time.ParseDuration(rawDur)
			if err != nil || d <= 0 {
				return opts, fmt.Sprintf("invalid --timeout %q for fw test (expected positive Go duration, e.g. 60s)", rawDur)
			}
			opts.Browser.Timeout = d
		case a == "--watch":
			return opts, "--watch is not supported by fw test; run `fw test --lane ...` or use `fw dev`"
		default:
			return opts, fmt.Sprintf("unsupported flag or argument %q for fw test", a)
		}
	}

	if opts.Browser.URL != "" {
		parsed, err := url.Parse(strings.TrimSpace(opts.Browser.URL))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return opts, fmt.Sprintf("invalid --url %q for fw test (expected http:// or https:// URL)", opts.Browser.URL)
		}
	}

	lanes := parseLanes(lanesRaw)
	hasLane := func(name string) bool {
		for _, l := range lanes {
			if l == name {
				return true
			}
		}
		return false
	}
	if useBrowser || (len(lanes) == 0 && !useSoak && (opts.Browser.URL != "" || opts.Browser.Script != "")) {
		if !hasLane("browser") {
			lanes = append(lanes, "browser")
		}
	}
	if useSoak {
		if !hasLane("soak") {
			lanes = append(lanes, "soak")
		}
	}
	if hasLane("soak") && strings.TrimSpace(opts.Browser.URL) == "" {
		return opts, "--url is required for fw test --soak (e.g. --soak 30s --url http://127.0.0.1:8080)"
	}
	opts.Lanes = lanes
	return opts, ""
}

func parseSoakFlags(args []string) (tools.SoakOptions, string) {
	opts := tools.SoakOptions{
		Seed:       1,
		IntervalMs: 25,
	}
	seenDuration := false

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--url":
			if i+1 >= len(args) {
				return opts, "missing value for --url in fw soak"
			}
			i++
			opts.URL = args[i]
		case strings.HasPrefix(a, "--url="):
			opts.URL = strings.TrimPrefix(a, "--url=")
		case a == "--duration":
			if i+1 >= len(args) {
				return opts, "missing value for --duration in fw soak"
			}
			i++
			d, err := time.ParseDuration(args[i])
			if err != nil || d < 0 {
				return opts, fmt.Sprintf("invalid --duration %q for fw soak (expected Go duration, e.g. 30s)", args[i])
			}
			opts.Duration = d
			seenDuration = true
		case strings.HasPrefix(a, "--duration="):
			rawDur := strings.TrimPrefix(a, "--duration=")
			d, err := time.ParseDuration(rawDur)
			if err != nil || d < 0 {
				return opts, fmt.Sprintf("invalid --duration %q for fw soak (expected Go duration, e.g. 30s)", rawDur)
			}
			opts.Duration = d
			seenDuration = true
		case a == "--actions":
			if i+1 >= len(args) {
				return opts, "missing value for --actions in fw soak"
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return opts, fmt.Sprintf("invalid --actions %q for fw soak (expected non-negative integer)", args[i])
			}
			opts.Actions = n
		case strings.HasPrefix(a, "--actions="):
			rawN := strings.TrimPrefix(a, "--actions=")
			n, err := strconv.Atoi(rawN)
			if err != nil || n < 0 {
				return opts, fmt.Sprintf("invalid --actions %q for fw soak (expected non-negative integer)", rawN)
			}
			opts.Actions = n
		case a == "--seed":
			if i+1 >= len(args) {
				return opts, "missing value for --seed in fw soak"
			}
			i++
			n, err := strconv.ParseInt(args[i], 10, 64)
			if err != nil {
				return opts, fmt.Sprintf("invalid --seed %q for fw soak (expected integer)", args[i])
			}
			opts.Seed = n
		case strings.HasPrefix(a, "--seed="):
			rawN := strings.TrimPrefix(a, "--seed=")
			n, err := strconv.ParseInt(rawN, 10, 64)
			if err != nil {
				return opts, fmt.Sprintf("invalid --seed %q for fw soak (expected integer)", rawN)
			}
			opts.Seed = n
		case a == "--interval-ms":
			if i+1 >= len(args) {
				return opts, "missing value for --interval-ms in fw soak"
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return opts, fmt.Sprintf("invalid --interval-ms %q for fw soak (expected non-negative integer)", args[i])
			}
			opts.IntervalMs = n
		case strings.HasPrefix(a, "--interval-ms="):
			rawN := strings.TrimPrefix(a, "--interval-ms=")
			n, err := strconv.Atoi(rawN)
			if err != nil || n < 0 {
				return opts, fmt.Sprintf("invalid --interval-ms %q for fw soak (expected non-negative integer)", rawN)
			}
			opts.IntervalMs = n
		default:
			return opts, fmt.Sprintf("unsupported flag or argument %q for fw soak", a)
		}
	}

	if !seenDuration && opts.Actions == 0 {
		opts.Duration = 30 * time.Second
	}
	validated, err := tools.ValidateSoakOptions(opts)
	if err != nil {
		return opts, err.Error()
	}
	return validated, ""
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
		case a == "--page" && i+1 < len(args):
			i++
			opts.Page = args[i]
		case strings.HasPrefix(a, "--page="):
			opts.Page = strings.TrimPrefix(a, "--page=")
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

type checkFlags struct {
	tools.CheckOptions
	wirePath string
}

func parseCheckFlags(args []string) (checkFlags, string) {
	var opts checkFlags
	const usage = "usage: fw check [--experimental] [--wasm <file>] [--wire <file>]"
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		if name == "--experimental" && !inline && !opts.Experimental {
			opts.Experimental = true
			continue
		}
		if name != "--wasm" && name != "--wire" {
			return opts, usage
		}
		if !inline {
			i++
			if i >= len(args) {
				return opts, usage
			}
			value = args[i]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return opts, usage
		}
		switch {
		case name == "--wire" && opts.wirePath == "":
			opts.wirePath = value
		case name == "--wasm" && opts.WasmPath == "":
			opts.WasmPath = value
		default:
			return opts, usage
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

func parseExtractI18nFlags(args []string) (tools.ExtractI18nOptions, string) {
	const usage = "usage: fw extract-i18n [--format xliff|json] [--out <path>] [--locale <tag>]"
	var opts tools.ExtractI18nOptions
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--format":
			if i+1 >= len(args) {
				return opts, usage
			}
			i++
			opts.Format = args[i]
		case strings.HasPrefix(a, "--format="):
			opts.Format = strings.TrimPrefix(a, "--format=")
		case a == "--out":
			if i+1 >= len(args) {
				return opts, usage
			}
			i++
			opts.OutPath = args[i]
		case strings.HasPrefix(a, "--out="):
			opts.OutPath = strings.TrimPrefix(a, "--out=")
		case a == "--locale":
			if i+1 >= len(args) {
				return opts, usage
			}
			i++
			opts.Locale = args[i]
		case strings.HasPrefix(a, "--locale="):
			opts.Locale = strings.TrimPrefix(a, "--locale=")
		default:
			return opts, usage
		}
	}
	return opts, ""
}

func parseGenRoutesFlags(args []string, wd string) (outFile, pkgName, errMsg string) {
	const usage = "usage: fw gen-routes [--out <path>] [--package <name>]"
	outFile = filepath.Join(wd, "routes_gen.go")
	pkgName = "routes"
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--out":
			if i+1 >= len(args) {
				return "", "", usage
			}
			i++
			outFile = args[i]
		case strings.HasPrefix(a, "--out="):
			outFile = strings.TrimPrefix(a, "--out=")
		case a == "--package":
			if i+1 >= len(args) {
				return "", "", usage
			}
			i++
			pkgName = args[i]
		case strings.HasPrefix(a, "--package="):
			pkgName = strings.TrimPrefix(a, "--package=")
		default:
			return "", "", usage
		}
	}
	return outFile, pkgName, ""
}

// splitBuildTags splits a comma- or space-separated list of build tags.
func splitBuildTags(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}

func parseUpdateFlags(args []string) (tools.UpdateOptions, string) {
	const usage = "usage: fw update [--to <version>] [--dry-run] [--tags <tag,...>]"
	var opts tools.UpdateOptions
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--to":
			if i+1 >= len(args) {
				return opts, usage
			}
			i++
			opts.TargetVersion = args[i]
		case strings.HasPrefix(a, "--to="):
			opts.TargetVersion = strings.TrimPrefix(a, "--to=")
		case a == "--dry-run":
			opts.DryRun = true
		case a == "--tags":
			if i+1 >= len(args) {
				return opts, usage
			}
			i++
			opts.BuildTags = splitBuildTags(args[i])
		case strings.HasPrefix(a, "--tags="):
			opts.BuildTags = splitBuildTags(strings.TrimPrefix(a, "--tags="))
		default:
			return opts, usage
		}
	}
	return opts, ""
}

func parseBuildFlags(args []string) (profile string, fastNoDwarf bool, simd bool, experimental bool, outDir string, ok bool) {
	profile, fastNoDwarf, simd, experimental, _, _, outDir, ok = parseBuildCommandFlags(args)
	return profile, fastNoDwarf, simd, experimental, outDir, ok
}

func parseBuildCommandFlags(args []string) (profile string, fastNoDwarf bool, simd bool, experimental bool, islandsOnly bool, elementTag string, outDir string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--fast-no-dwarf":
			fastNoDwarf = true
		case a == "--simd":
			simd = true
		case a == "--experimental":
			experimental = true
		case a == "--islands":
			islandsOnly = true
		case a == "--element" && i+1 < len(args):
			i++
			elementTag = args[i]
		case strings.HasPrefix(a, "--element="):
			elementTag = strings.TrimPrefix(a, "--element=")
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
			return "", false, false, false, false, "", "", false
		}
	}
	return profile, fastNoDwarf, simd, experimental, islandsOnly, elementTag, outDir, true
}

func parseReleaseFlags(args []string) (docker bool, force bool, outBin string, ok bool) {
	docker, force, _, outBin, ok = parseReleaseOptions(args)
	return docker, force, outBin, ok
}

func parseReleaseOptions(args []string) (docker bool, force bool, experimental bool, outBin string, ok bool) {
	docker, force, experimental, _, outBin, ok = parseReleaseCommandFlags(args)
	return docker, force, experimental, outBin, ok
}

func parseReleaseCommandFlags(args []string) (docker bool, force bool, experimental bool, dualSIMD bool, outBin string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--docker":
			docker = true
		case a == "--force":
			force = true
		case a == "--experimental":
			experimental = true
		case a == "--dual-simd":
			dualSIMD = true
		case a == "--out" && i+1 < len(args):
			i++
			outBin = args[i]
		case strings.HasPrefix(a, "--out="):
			outBin = strings.TrimPrefix(a, "--out=")
		default:
			return false, false, false, false, "", false
		}
	}
	return docker, force, experimental, dualSIMD, outBin, true
}

func parseExportFlags(args []string, wd string, cfg config.Config) (builder.ExportOptions, bool) {
	opts, _, ok := parseExportFlagsWithPPR(args, wd, cfg)
	return opts, ok
}

func parseExportFlagsWithPPR(args []string, wd string, cfg config.Config) (builder.ExportOptions, builder.PPROptions, bool) {
	opts := builder.ExportOptions{
		DistDir:   cfg.App.OutDir,
		PublicDir: cfg.App.PublicDir,
		Config:    cfg,
	}
	var pprOpts builder.PPROptions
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
		case a == "--ssr":
			opts.SSR = true
			opts.ProjectDir = wd
		case a == "--ppr":
			pprOpts.Enabled = true
		case a == "--base" && i+1 < len(args):
			i++
			opts.BasePath = args[i]
		case strings.HasPrefix(a, "--base="):
			opts.BasePath = strings.TrimPrefix(a, "--base=")
		case a == "--api-origin" && i+1 < len(args):
			i++
			opts.APIOrigin = args[i]
		case strings.HasPrefix(a, "--api-origin="):
			opts.APIOrigin = strings.TrimPrefix(a, "--api-origin=")
		default:
			return opts, pprOpts, false
		}
	}
	if opts.OutDir == "" || opts.Target == "" || (opts.SSR && pprOpts.Enabled) {
		return opts, pprOpts, false
	}
	return opts, pprOpts, true
}

func parseDeployFlags(args []string, wd string, cfg config.Config) (builder.DeployOptions, string) {
	opts := builder.DeployOptions{
		ProjectDir: wd,
		DistDir:    filepath.Join(wd, cfg.App.OutDir),
		Config:     cfg,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--target" && i+1 < len(args):
			i++
			opts.Target = args[i]
		case strings.HasPrefix(a, "--target="):
			opts.Target = strings.TrimPrefix(a, "--target=")
		case a == "--app" && i+1 < len(args):
			i++
			opts.AppName = args[i]
		case strings.HasPrefix(a, "--app="):
			opts.AppName = strings.TrimPrefix(a, "--app=")
		case a == "--branch" && i+1 < len(args):
			i++
			opts.Branch = args[i]
		case strings.HasPrefix(a, "--branch="):
			opts.Branch = strings.TrimPrefix(a, "--branch=")
		case a == "--out" && i+1 < len(args):
			i++
			opts.OutDir = args[i]
		case strings.HasPrefix(a, "--out="):
			opts.OutDir = strings.TrimPrefix(a, "--out=")
		case a == "--dry-run":
			opts.DryRun = true
		case a == "--allow-csr-fallback":
			opts.AllowCSRFallback = true
		default:
			return opts, "usage: fw deploy --target fly|cloudflare|github-pages|k8s|systemd [--app <name>] [--branch <name>] [--out <dir>] [--dry-run]"
		}
	}
	if strings.TrimSpace(opts.Target) == "" {
		return opts, "fw deploy requires --target fly|cloudflare|github-pages|k8s|systemd"
	}
	return opts, ""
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
  new <name>          Scaffold a new GoWebFrameWerks project (--template=default|local-first|crud|feed [--table=<name>] [--experimental] | new crud --table <name>)
  add <recipe>        Scaffold a proven pattern into an existing project (filtered-view|synced-collection|crud-screen|dialog-form)
  build               Build client Wasm bundle (--profile release|dev|tinygo [--fast-no-dwarf] [--simd] [--experimental] [--islands] [--element <tag>]; --fast-no-dwarf adds -ldflags=-w to dev builds, which does not strip the Wasm name section)
  release             Build production Wasm + static server binary (--docker [--force] [--dual-simd] [--experimental])
  export              Export static/CDN bundle (--out <dir> --target <host> [--ppr] | --target static --ssr to prerender pages)
  deploy              Deploy to fly, cloudflare, github-pages, k8s, or systemd (--target <host> [--app <name>] [--dry-run])
  audit               Run security scorecard audit (--json)
  test                Run test lanes (--lane unit,race,wasm,tinygo,hydration,browser,soak,perf,matrix [--experimental] | --browser [--url <url>] [--script <file.mjs>] [--timeout 60s] | --soak <dur> [--seed 1] --url <url>)
  soak                Run headless Chromium randomized UI soak test (--url <url> [--duration 30s] [--actions 0] [--seed 1] [--interval-ms 25])
  vet                 Run GoWebFrameWerks static AST checks ([dir|./...] [--perf for scaling trap audit])
  fix                 Run automated AST codemods (--dry-run | --write)
  workbench           Start isolated component story workbench (--addr :3030 | --list)
  doclint             Run 5-pillar documentation linter
  size                Analyze Wasm size, heavy imports, per-route budgets, and CSS by source (--wasm <path> --page <dist dir, html file or URL> --route-budget <route>=<bytes>)
  symbolicate         Symbolicate a Wasm stack trace (--wasm <path> --stack <trace|file>)
  buildreport         Analyze compiler actiongraph timings
  reprobuild          Verify reproducible SHA-256 Wasm builds
  doctor              Verify toolchain dependencies (--fix)
  import <file>       Convert static HTML5/JSX to Go h.* + css.Style
  extract-i18n        Extract i18n translation keys (--format xliff|json --out <path> --locale en)
  generate            Write the forms, tables and tool examples fw.gen.json selects from the shared contract [--force]
  gen-routes          Generate compile-time type-checked route constructors (--out routes_gen.go --package routes)
  update              Upgrade go.mod version and run AST migrations (--to <version> [--dry-run], default the version this fw pins)
  version             Print the fw CLI version and the framework version the project requires (also --version)
  check               Run aggregate CI gate (vet + dev Wasm check + doclint + unit + size) [--experimental] [--wire <file>]
  serve               Validate Wire settings and start an app (--wire <file> --app <absolute executable>)
  status              Read protected Wire status (--url <https-url> --app <application-id>)
  migrate             Plan or apply a reviewed Wire SQL history (plan|apply <file>)
  dev                 Start in-process dev server ([--prod-parity] [--preview <addr>] for an opt-in LAN preview of app pages, [--browser] to open a managed headless browser)
  browser             Open, close or list the dev server's managed headless browsers (open [--url <path>] [--viewport <W>x<H>] | close <sessionId> | list)
  debug               Step through a Go test or a .fwreplay.json recording in Delve (test <pkg> [-run <re>] | replay <file> --app-factory <expr>; [--break file:line] [--vscode] [--dry-run]; needs dlv)
  mcp                 Start stdio MCP server (hook)`)
}

// checkEnvelopeDiagnostics gathers every diagnostic a `fw check` run produced
// for the JSON envelope, including the development Wasm build failure that
// the envelope would otherwise drop.
func checkEnvelopeDiagnostics(rep tools.CheckResult) []diag.Diagnostic {
	var all []diag.Diagnostic
	all = append(all, rep.Framework.Diagnostics...)
	all = append(all, rep.Vet.Diagnostics...)
	all = append(all, rep.DocLint.Diagnostics...)
	all = append(all, rep.DevBuildErr...)
	for _, l := range rep.Tests.Lanes {
		all = append(all, l.Diagnostics...)
	}
	if rep.Size != nil {
		all = append(all, rep.Size.Diagnostics...)
	}
	return all
}

// versionReport is the data payload of fw version.
type versionReport struct {
	CLI     string `json:"cli"`
	Project string `json:"project,omitempty"`
}

// runVersion prints the CLI version and, when a go.mod above wd requires the
// framework, that version. A mismatch is a warning, not a failure, so fw
// version stays usable for diagnosing a stale install.
func runVersion(wd string, stdout io.Writer, jsonOut bool, emit func(int, any, []diag.Diagnostic, []string) int) int {
	rep := versionReport{CLI: tools.FrameworkModuleVersion}
	var warns []string
	projVersion, found, err := tools.ProjectFrameworkVersion(wd)
	switch {
	case err != nil:
		warns = append(warns, err.Error())
	case found:
		rep.Project = projVersion
		if projVersion != rep.CLI {
			warns = append(warns, fmt.Sprintf("project requires GoWebFrameWerks %s but this fw is %s; run fw update or install the matching fw", projVersion, rep.CLI))
		}
	}
	if !jsonOut {
		fmt.Fprintf(stdout, "fw %s\n", rep.CLI)
		if found {
			fmt.Fprintf(stdout, "project framework %s\n", rep.Project)
		}
	}
	return emit(exitOK, rep, nil, warns)
}

// vetTargetDir maps a fw vet package pattern to the directory tree it scans.
// An empty pattern, "." and "./..." mean the working directory; a trailing
// "/..." is accepted and dropped, so "./sub/..." and "sub" both scan sub.
func vetTargetDir(wd, pattern string) (string, error) {
	p := strings.TrimSuffix(strings.TrimSuffix(pattern, "..."), "/")
	p = filepath.Clean(p)
	if p == "" || p == "." {
		return wd, nil
	}
	dir := p
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(wd, p)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("fw vet: %q is not a directory", pattern)
	}
	return dir, nil
}

// staleCLIWarning returns the stale-CLI warning for the project at wd, or ""
// when the check is disabled or nothing is stale.
func staleCLIWarning(wd string) string {
	if tools.VersionCheckSkipped() {
		return ""
	}
	return tools.StaleCLIWarning(wd, tools.FrameworkModuleVersion)
}
