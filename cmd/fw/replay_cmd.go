package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// replayUsage is the usage text of `fw replay run`.
const replayUsage = "usage: fw replay run <file.fwreplay.json> [--testkit | --session <id>] [--app-factory <go expr>] " +
	"[--import <path>]... [--stop-at <n>] [--stamp <out.fwreplay.json>] [--with-html]"

// replayRunFlags is the parsed form of `fw replay run`.
type replayRunFlags struct {
	file, session, appFactory, stamp string
	testkit, withHTML                bool
	imports                          []string
	stopAt                           int
}

// parseReplayRunFlags parses the arguments after `fw replay run`. It returns a
// usage message for an unknown flag or a missing value.
func parseReplayRunFlags(args []string) (replayRunFlags, string) {
	var out replayRunFlags
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if out.file != "" {
				return out, "fw replay run takes one file; " + replayUsage
			}
			out.file = a
			continue
		}
		name, inline, hasInline := strings.Cut(a, "=")
		value := func() (string, string) {
			if hasInline {
				return inline, ""
			}
			if i+1 >= len(args) {
				return "", "--" + strings.TrimPrefix(name, "--") + " needs a value"
			}
			i++
			return args[i], ""
		}
		var v, errMsg string
		switch name {
		case "--testkit", "--with-html":
			if hasInline {
				return out, name + " takes no value"
			}
			if name == "--testkit" {
				out.testkit = true
			} else {
				out.withHTML = true
			}
		case "--session", "--app-factory", "--import", "--stop-at", "--stamp":
			v, errMsg = value()
			if errMsg != "" {
				return out, errMsg
			}
			switch name {
			case "--session":
				out.session = v
			case "--app-factory":
				out.appFactory = v
			case "--import":
				out.imports = append(out.imports, v)
			case "--stamp":
				out.stamp = v
			case "--stop-at":
				n, err := strconv.Atoi(v)
				if err != nil || n < 1 {
					return out, "--stop-at needs a step number of 1 or more"
				}
				out.stopAt = n
			}
		default:
			return out, fmt.Sprintf("unknown flag %s; %s", name, replayUsage)
		}
	}
	if out.file == "" {
		return out, replayUsage
	}
	if out.testkit && out.session != "" {
		return out, "--testkit and --session are different targets"
	}
	return out, ""
}

// runReplayCommand implements `fw replay run`. The file is project-scoped; the
// testkit target compiles and runs a generated test, and --session replays into
// a managed browser through the dev server.
func runReplayCommand(ctx context.Context, wd string, args []string, jsonOut bool, stdout, stderr io.Writer, emit func(int, any, []diag.Diagnostic, []string) int) int {
	if len(args) == 0 || args[0] != "run" {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: replayUsage}}, nil)
	}
	fl, errMsg := parseReplayRunFlags(args[1:])
	if errMsg != "" {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
	}
	toolArgs := map[string]any{"path": fl.file}
	if fl.testkit || fl.session == "" {
		toolArgs["target"] = "testkit"
		toolArgs["appFactory"] = fl.appFactory
		imports := make([]any, 0, len(fl.imports))
		for _, imp := range fl.imports {
			imports = append(imports, imp)
		}
		toolArgs["imports"] = imports
	} else {
		toolArgs["target"] = "browser"
		toolArgs["sessionId"] = fl.session
	}
	if fl.stopAt > 0 {
		toolArgs["stopAtStep"] = float64(fl.stopAt)
	}
	if fl.stamp != "" {
		toolArgs["stampHashes"] = true
		toolArgs["withHTML"] = fl.withHTML
	}
	data, err := mcpserver.RunReplay(ctx, wd, toolArgs)
	if err != nil {
		return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-REPLAY-RUN", Severity: "error", Message: err.Error()}}, nil)
	}
	var diags []diag.Diagnostic
	if dv, ok := data["divergence"].(map[string]any); ok {
		why, _ := dv["why"].(string)
		diags = append(diags, diag.Diagnostic{Code: "FW-REPLAY-DIVERGED", Severity: "error", Message: why})
	}
	if stepsOK, _ := data["ok"].(bool); !stepsOK && len(diags) == 0 {
		msg, _ := data["error"].(string)
		if msg == "" {
			msg = "replay did not match every step"
		}
		diags = append(diags, diag.Diagnostic{Code: "FW-REPLAY-RUN", Severity: "error", Message: msg})
	}
	if fl.stamp != "" {
		if err := writeStampedSession(wd, fl.stamp, data["session"]); err != nil {
			return emit(exitFailure, nil, []diag.Diagnostic{{Code: "FW-REPLAY-RUN", Severity: "error", Message: err.Error()}}, nil)
		}
	}
	if !jsonOut {
		printReplaySteps(stdout, data)
	}
	code := exitOK
	if ok, _ := data["ok"].(bool); !ok {
		code = exitFailure
	}
	return emit(code, data, diags, nil)
}

// writeStampedSession writes the stamped session to a path inside the project.
func writeStampedSession(wd, rel string, session any) error {
	if session == nil {
		return fmt.Errorf("the run returned no session to stamp")
	}
	abs := filepath.Join(wd, rel)
	back, err := filepath.Rel(wd, abs)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("--stamp %q must stay inside the project", rel)
	}
	raw, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(abs, append(raw, '\n'), 0o600)
}

// printReplaySteps writes one line per step for people reading the terminal.
func printReplaySteps(w io.Writer, data map[string]any) {
	steps, _ := data["steps"].([]any)
	for _, raw := range steps {
		st, _ := raw.(map[string]any)
		seq, _ := st["seq"].(float64)
		fmt.Fprintf(w, "step %d %v %v: %v (%v ms)\n", int(seq), st["kind"], firstNonNil(st["selector"], st["target"]), st["status"], st["durationMs"])
	}
}

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil && v != "" {
			return v
		}
	}
	return ""
}
