package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// debugUsage is the usage text of `fw debug`.
const debugUsage = "usage: fw debug test <pkg> [-run <regexp>] [--break <file:line[ if cond]>]... [--vscode] [--dry-run] | " +
	"fw debug replay <file.fwreplay.json> --app-factory <go expr> [--import <path>]... [--pkg <dir>] [--break <file:line>]... [--vscode] [--dry-run]"

// debugArgs is the parsed form of a `fw debug` command line.
type debugArgs struct {
	target delve.Target
	// breaks are the --break values.
	breaks []delve.BreakpointSpec
	// vscode writes .vscode/launch.json instead of starting dlv.
	vscode bool
	// dryRun prints the dlv command line instead of running it.
	dryRun bool
}

// parseDebugArgs parses `fw debug test|replay ...`. It returns a usage
// message when an action or flag is unknown or lacks a value.
func parseDebugArgs(args []string) (debugArgs, string) {
	var out debugArgs
	if len(args) == 0 {
		return out, debugUsage
	}
	action, rest := args[0], args[1:]
	if action != "test" && action != "replay" {
		return out, fmt.Sprintf("unknown fw debug action %q; %s", action, debugUsage)
	}
	var positional, imports []string
	var run, appFactory, pkg string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		name, inline, hasInline := strings.Cut(a, "=")
		if !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		value := func() (string, bool) {
			if hasInline {
				return inline, inline != ""
			}
			if i+1 >= len(rest) || rest[i+1] == "" {
				return "", false
			}
			i++
			return rest[i], true
		}
		switch name {
		case "--vscode":
			out.vscode = true
		case "--dry-run":
			out.dryRun = true
		case "-run", "--run", "--break", "--app-factory", "--import", "--pkg":
			v, ok := value()
			if !ok {
				return debugArgs{}, "missing value for " + name + " in fw debug"
			}
			switch name {
			case "-run", "--run":
				run = v
			case "--app-factory":
				appFactory = v
			case "--import":
				imports = append(imports, v)
			case "--pkg":
				pkg = v
			case "--break":
				spec, err := parseBreakFlag(v)
				if err != "" {
					return debugArgs{}, err
				}
				out.breaks = append(out.breaks, spec)
			}
		default:
			return debugArgs{}, fmt.Sprintf("unknown flag %s for fw debug %s; %s", name, action, debugUsage)
		}
	}
	if len(positional) != 1 {
		return debugArgs{}, fmt.Sprintf("fw debug %s needs exactly one %s; %s", action, map[string]string{"test": "package", "replay": "replay file"}[action], debugUsage)
	}
	switch action {
	case "test":
		if appFactory != "" || len(imports) > 0 || pkg != "" {
			return debugArgs{}, "--app-factory, --import and --pkg apply to fw debug replay only"
		}
		out.target.Test = &delve.TestTarget{Pkg: positional[0], Run: run}
	case "replay":
		if run != "" {
			return debugArgs{}, "-run applies to fw debug test only"
		}
		abs, err := filepath.Abs(positional[0])
		if err != nil {
			return debugArgs{}, err.Error()
		}
		out.target.Replay = &delve.ReplayTarget{File: abs, AppFactory: appFactory, Imports: imports, Pkg: pkg}
	}
	return out, ""
}

// parseBreakFlag parses file:line with an optional " if <condition>" tail.
func parseBreakFlag(v string) (delve.BreakpointSpec, string) {
	loc, cond, _ := strings.Cut(v, " if ")
	i := strings.LastIndex(loc, ":")
	if i <= 0 {
		return delve.BreakpointSpec{}, fmt.Sprintf("invalid --break %q (expected file:line, for example cart/cart.go:42)", v)
	}
	line, err := strconv.Atoi(strings.TrimSpace(loc[i+1:]))
	if err != nil || line <= 0 {
		return delve.BreakpointSpec{}, fmt.Sprintf("invalid --break %q (the line must be a number greater than 0)", v)
	}
	return delve.BreakpointSpec{File: loc[:i], Line: line, Condition: strings.TrimSpace(cond)}, ""
}

// debugResult is the JSON data of `fw debug`.
type debugResult struct {
	Target string `json:"target"`
	// Command is the dlv command line (--dry-run, and the launch printed for a person).
	Command []string `json:"command,omitempty"`
	// Generated is the replay test file written for the target.
	Generated string `json:"generated,omitempty"`
	// LaunchJSON is the launch.json updated by --vscode.
	LaunchJSON string `json:"launchJson,omitempty"`
	// Configuration is the name of the launch.json entry --vscode wrote.
	Configuration string `json:"configuration,omitempty"`
}

// debugDiag turns err into a diagnostic carrying its FW code.
func debugDiag(err error) diag.Diagnostic {
	code := "FW-DEBUG"
	var coded interface{ FWCode() string }
	if errors.As(err, &coded) && coded.FWCode() != "" {
		code = coded.FWCode()
	}
	return diag.Diagnostic{Code: code, Severity: "error", Message: err.Error()}
}

// debugInitScript returns dlv init-file commands that set the breakpoints and
// run to the first one; dlv numbers user breakpoints from 1 in creation order.
func debugInitScript(breaks []delve.BreakpointSpec) string {
	var b strings.Builder
	for i, bp := range breaks {
		fmt.Fprintf(&b, "break %s:%d\n", filepath.ToSlash(bp.File), bp.Line)
		if bp.Condition != "" {
			fmt.Fprintf(&b, "condition %d %s\n", i+1, bp.Condition)
		}
	}
	if len(breaks) > 0 {
		b.WriteString("continue\n")
	}
	return b.String()
}

// replayStableID derives a launch.json replay id from the file path, so that
// repeating --vscode rewrites one generated package.
func replayStableID(file string) string {
	sum := sha256.Sum256([]byte(filepath.ToSlash(file)))
	return hex.EncodeToString(sum[:4])
}

// runDebugCommand runs `fw debug`: it starts dlv in the foreground for a
// person to drive, prints the dlv command line (--dry-run), or writes a VS Code
// launch configuration (--vscode). Agents drive Delve through the fw_debug_*
// MCP tools instead.
func runDebugCommand(_ context.Context, wd string, args []string, jsonOut bool, stdin io.Reader, stdout, stderr io.Writer, emit func(int, any, []diag.Diagnostic, []string) int) int {
	parsed, errMsg := parseDebugArgs(args)
	if errMsg != "" {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
	}
	fail := func(err error) int {
		code := exitFailure
		d := debugDiag(err)
		switch d.Code {
		case delve.CodeDlvMissing:
			code = exitMissingDep
		case delve.CodeTarget, delve.CodeVSCode:
			code = exitUsageOrConfig
		}
		return emit(code, nil, []diag.Diagnostic{d}, nil)
	}
	if parsed.vscode && parsed.target.Replay != nil && parsed.target.Replay.ID == "" {
		parsed.target.Replay.ID = replayStableID(parsed.target.Replay.File)
	}
	plan, err := parsed.target.Prepare(wd, mcpserver.RenderReplayTest, parsed.vscode)
	if err != nil {
		return fail(err)
	}
	cleanup := func() {
		for _, fn := range plan.Cleanup {
			fn()
		}
	}
	defer cleanup()
	res := debugResult{Target: plan.Description, Generated: plan.Generated}

	if parsed.vscode {
		return writeLaunchJSON(wd, plan, jsonOut, stderr, res, fail, emit)
	}

	dlv, err := delve.FindDlv()
	if err != nil {
		return fail(err)
	}
	argv := append([]string(nil), plan.Subcommand...)
	// The test binary lives in a temp directory, never in the project.
	binDir, err := os.MkdirTemp("", "fw-debug-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(binDir)
	argv = append(argv, "--output="+delve.OutputPath(binDir))
	if !stdinIsTerminal(stdin) {
		// Scripted use (a pipe or a test): dlv reads its commands from stdin.
		argv = append(argv, "--allow-non-terminal-interactive=true")
	}
	var initFile string
	if script := debugInitScript(parsed.breaks); script != "" {
		f, err := os.CreateTemp("", "fw-debug-init-*.dlv")
		if err != nil {
			return fail(err)
		}
		initFile = f.Name()
		defer os.Remove(initFile)
		_, werr := f.WriteString(script)
		if cerr := f.Close(); werr != nil || cerr != nil {
			return fail(errors.Join(werr, cerr))
		}
		argv = append(argv, "--init", initFile)
	}
	if len(plan.ProgramArgs) > 0 {
		argv = append(argv, "--")
		argv = append(argv, plan.ProgramArgs...)
	}
	res.Command = append([]string{dlv}, argv...)
	if parsed.dryRun || jsonOut {
		if !jsonOut {
			fmt.Fprintln(stdout, strings.Join(res.Command, " "))
		}
		return emit(exitOK, res, nil, nil)
	}

	// dlv is interactive: it gets the terminal. It is not tied to ctx, so an
	// interrupt reaches dlv (which handles it) and this process waits for it,
	// then removes the generated files.
	cmd := exec.Command(dlv, argv...)
	cmd.Dir = wd
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return emit(exitFailure, res, []diag.Diagnostic{{Code: "FW-DEBUG", Severity: "error", Message: "dlv exited with " + exit.ProcessState.String()}}, nil)
		}
		return fail(err)
	}
	return emit(exitOK, res, nil, nil)
}

// stdinIsTerminal reports whether r is an interactive terminal. dlv refuses to
// read commands from anything else unless told to.
func stdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// writeLaunchJSON merges the configuration for plan into .vscode/launch.json.
func writeLaunchJSON(wd string, plan *delve.Plan, jsonOut bool, stderr io.Writer, res debugResult, fail func(error) int, emit func(int, any, []diag.Diagnostic, []string) int) int {
	path := filepath.Join(wd, ".vscode", "launch.json")
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fail(err)
	}
	cfg := delve.LaunchConfig(plan)
	merged, err := delve.MergeLaunchJSON(existing, cfg)
	if err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(path, merged, 0o644); err != nil {
		return fail(err)
	}
	res.LaunchJSON, res.Configuration = path, delve.LaunchName(plan)
	if !jsonOut {
		fmt.Fprintf(stderr, "wrote configuration %q to %s\n", res.Configuration, path)
		if plan.Generated != "" {
			fmt.Fprintf(stderr, "the replay test it debugs is %s (regenerated by rerunning this command)\n", plan.Generated)
		}
	}
	return emit(exitOK, res, nil, nil)
}
