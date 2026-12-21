package mcpserver

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// debugState is the debug-session half of Server: one lazily created
// delve.Manager. The sessions belong to this process and die with it.
type debugState struct {
	mu  sync.Mutex
	mgr *delve.Manager
}

// DebugManager returns the manager that owns this server's debug sessions,
// creating it on first use. Tests set Options.DebugManagerOptions to point it
// at a fake dlv.
func (s *Server) DebugManager() *delve.Manager {
	s.debug.mu.Lock()
	defer s.debug.mu.Unlock()
	if s.debug.mgr == nil {
		o := s.opts.Debug
		o.ProjectDir = s.effectiveProjectDir()
		o.Replay = RenderReplayTest
		s.debug.mgr = delve.NewManager(o)
	}
	return s.debug.mgr
}

// Close stops everything the server owns that outlives a request: the debug
// sessions. ServeStdio calls it on exit; the dev server calls it on shutdown.
func (s *Server) Close(ctx context.Context) {
	s.debug.mu.Lock()
	mgr := s.debug.mgr
	s.debug.mu.Unlock()
	if mgr != nil {
		mgr.Close(ctx)
	}
}

// debugToolErr turns err into a tool failure with the canonical code it
// carries and a hint for the codes that have an obvious next step.
func debugToolErr(err error, details map[string]any) mcpToolCallResult {
	code := "FW-DEBUG-RPC"
	var coded interface{ FWCode() string }
	if errors.As(err, &coded) && coded.FWCode() != "" {
		code = coded.FWCode()
	}
	hint := ""
	retryable := false
	switch code {
	case delve.CodeDlvMissing:
		hint = "Install Delve: " + delve.InstallHint + " (or set FW_DLV to the dlv executable)."
	case delve.CodeRunning:
		hint = "Wait for the running command to return, or call fw_debug_stop."
	case delve.CodeTimeout:
		hint = "The program was halted and the session is open: call fw_debug_state, or fw_debug_continue with a larger timeoutMs."
		retryable = true
	case delve.CodeUnknown:
		hint = "Start a session with fw_debug_start."
	case delve.CodeLimit:
		hint = "Stop a session with fw_debug_stop."
	case delve.CodeEvalRefused:
		hint = "fw_debug_eval is read-only: use variables, fields, indexes and arithmetic. len, cap and conversions to predeclared types are allowed."
	case delve.CodeExited:
		hint = "Start a new session with fw_debug_start."
	}
	return toolErr(code, err.Error(), hint, retryable, details)
}

func (s *Server) debugSession(args map[string]any) (*delve.Session, *mcpToolCallResult) {
	id := strings.TrimSpace(strArg(args, "id"))
	if id == "" {
		id = strings.TrimSpace(strArg(args, "debugSessionId"))
	}
	if id == "" {
		res := toolErr("FW-MCP-INVALID-PARAMS", "id is required", "Pass the debugSessionId fw_debug_start returned.", false, nil)
		return nil, &res
	}
	sess, err := s.DebugManager().Get(id)
	if err != nil {
		res := debugToolErr(err, nil)
		return nil, &res
	}
	return sess, nil
}

func loadArgs(args map[string]any) delve.LoadConfig {
	return delve.LoadConfig{
		MaxVariableRecurse: intArg(args, "depth", 0),
		MaxStringLen:       intArg(args, "maxString", 0),
		MaxArrayValues:     intArg(args, "maxItems", 0),
		MaxStructFields:    intArg(args, "maxFields", 0),
	}
}

var loadSchema = map[string]any{
	"depth":     intProp("How many levels of fields and elements to load (default 1, max 8)"),
	"maxString": intProp("Longest string value loaded in bytes (default 256, max 4096)"),
	"maxItems":  intProp("Most slice, array or map elements loaded (default 32, max 512)"),
	"maxFields": intProp("Most struct fields loaded (default 32, max 128)"),
}

func debugSchema(props map[string]any, required ...string) map[string]any {
	all := map[string]any{"id": strProp("debugSessionId from fw_debug_start")}
	for k, v := range props {
		all[k] = v
	}
	return objSchema(all, append([]string{"id"}, required...)...)
}

func parseBreakpointSpec(raw any) (delve.BreakpointSpec, string) {
	m, ok := raw.(map[string]any)
	if !ok {
		return delve.BreakpointSpec{}, "each breakpoint must be an object {file, line, condition?}"
	}
	spec := delve.BreakpointSpec{File: strArg(m, "file"), Line: intArg(m, "line", 0), Condition: strArg(m, "condition")}
	if strings.TrimSpace(spec.File) == "" || spec.Line <= 0 {
		return spec, "each breakpoint needs a file and a line greater than 0"
	}
	return spec, ""
}

// parseDebugTarget reads the target argument of fw_debug_start.
func (s *Server) parseDebugTarget(args map[string]any) (delve.Target, *mcpToolCallResult) {
	fail := func(msg string) (delve.Target, *mcpToolCallResult) {
		res := toolErr(delve.CodeTarget, msg, "Pass target as {test:{pkg,run}} or {replay:{file,appFactory,imports?,pkg?}}.", false, nil)
		return delve.Target{}, &res
	}
	raw, ok := args["target"].(map[string]any)
	if !ok {
		return fail("target is required")
	}
	var t delve.Target
	if m, ok := raw["test"].(map[string]any); ok {
		t.Test = &delve.TestTarget{Pkg: strArg(m, "pkg"), Run: strArg(m, "run")}
	}
	if m, ok := raw["replay"].(map[string]any); ok {
		file := strArg(m, "file")
		if strings.TrimSpace(file) == "" {
			return fail("replay.file is required")
		}
		abs, rel, err := s.resolveProjectPath(file)
		if err != nil {
			return fail(err.Error())
		}
		if !strings.HasSuffix(strings.ToLower(rel), ".fwreplay.json") {
			return fail("replay file " + rel + " must end with .fwreplay.json")
		}
		r := &delve.ReplayTarget{File: abs, AppFactory: strArg(m, "appFactory"), Pkg: strArg(m, "pkg")}
		if imps, ok := m["imports"].([]any); ok {
			for _, v := range imps {
				if str, ok := v.(string); ok {
					r.Imports = append(r.Imports, str)
				}
			}
		}
		t.Replay = r
	}
	return t, nil
}

func (s *Server) registerDebugTools() {
	s.registerTool(toolDef{
		Name: "fw_debug_start",
		Description: "Start a native Delve debug session on a Go test or on a .fwreplay.json bug recording and return its debugSessionId. " +
			"Target {test:{pkg,run}} debugs one test; {replay:{file,appFactory,imports?,pkg?}} turns the recording into a testkit regression test (the same generator as fw_replay_to_test) and debugs that, " +
			"where appFactory is a Go expression returning the *app.App (for example newApp(), usable when pkg names the package that defines it, or myapp.New() with imports). " +
			"The program starts stopped; set breakpoints (here or with fw_debug_break), then fw_debug_continue. Needs dlv (go install github.com/go-delve/delve/cmd/dlv@latest). At most 2 sessions run at once and idle ones are stopped after 20 minutes.",
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId"),
			"target": map[string]any{
				"type":        "object",
				"description": "Exactly one of test or replay",
				"properties": map[string]any{
					"test": map[string]any{"type": "object", "properties": map[string]any{
						"pkg": strProp("Package directory or import path, for example ./internal/cart"),
						"run": strProp("go test -run regular expression, for example ^TestAdd$"),
					}},
					"replay": map[string]any{"type": "object", "properties": map[string]any{
						"file":       strProp("Project-scoped .fwreplay.json path"),
						"appFactory": strProp("Go expression returning the fixture *app.App"),
						"imports":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Import paths the appFactory expression needs"},
						"pkg":        strProp("Existing package directory to put the generated test in, so appFactory may use its unexported names"),
					}},
				},
			},
			"breakpoints": map[string]any{
				"type":        "array",
				"description": "Initial breakpoints",
				"items": map[string]any{"type": "object", "properties": map[string]any{
					"file":      strProp("Source file, project-relative or absolute"),
					"line":      intProp("Line number"),
					"condition": strProp("Optional Go condition"),
				}},
			},
			"timeoutMs": intProp("How long compiling and starting may take (default 180000)"),
		}, "target"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			target, errRes := s.parseDebugTarget(args)
			if errRes != nil {
				return *errRes, nil
			}
			req := delve.StartRequest{Target: target, StartTimeout: time.Duration(intArg(args, "timeoutMs", 0)) * time.Millisecond}
			if raw, ok := args["breakpoints"].([]any); ok {
				for _, b := range raw {
					spec, msg := parseBreakpointSpec(b)
					if msg != "" {
						return toolErr("FW-MCP-INVALID-PARAMS", msg, "", false, nil), nil
					}
					req.Breakpoints = append(req.Breakpoints, spec)
				}
			}
			sess, err := s.DebugManager().Start(ctx, req)
			if err != nil {
				return debugToolErr(err, nil), nil
			}
			info := sess.Info()
			return toolOK("", map[string]any{
				"debugSessionId": info.ID,
				"target":         info.Target,
				"dlvPid":         info.DlvPID,
				"debuggeePid":    info.DebuggeePID,
				"breakpoints":    info.Breakpoints,
				"status":         "stopped at the program entry; call fw_debug_continue to run to the first breakpoint",
			}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_debug_break",
		Description: "Set a breakpoint at file:line in a debug session, with an optional Go condition. Returns the breakpoint id for fw_debug_clear",
		InputSchema: debugSchema(map[string]any{
			"file":      strProp("Source file, project-relative or absolute"),
			"line":      intProp("Line number"),
			"condition": strProp("Optional Go condition, for example qty > 1"),
		}, "file", "line"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sess, errRes := s.debugSession(args)
			if errRes != nil {
				return *errRes, nil
			}
			bp, err := sess.Break(ctx, strArg(args, "file"), intArg(args, "line", 0), strArg(args, "condition"))
			if err != nil {
				return debugToolErr(err, nil), nil
			}
			return toolOK("", map[string]any{"breakpoint": bp}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_debug_clear",
		Description: "Delete a breakpoint of a debug session by the id fw_debug_break or fw_debug_start returned",
		InputSchema: debugSchema(map[string]any{"breakpointId": intProp("Breakpoint id")}, "breakpointId"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sess, errRes := s.debugSession(args)
			if errRes != nil {
				return *errRes, nil
			}
			id := intArg(args, "breakpointId", 0)
			if err := sess.Clear(ctx, id); err != nil {
				return debugToolErr(err, nil), nil
			}
			return toolOK("", map[string]any{"cleared": id, "breakpoints": sess.Breakpoints()}), nil
		},
	})

	stopResult := func(info delve.StopInfo, err error) (mcpToolCallResult, *rpcError) {
		if err != nil {
			details := map[string]any{}
			if info.Location != nil || info.Reason != "" {
				details["stop"] = info
			}
			return debugToolErr(err, details), nil
		}
		return toolOK("", map[string]any{"stop": info}), nil
	}

	s.registerTool(toolDef{
		Name:        "fw_debug_continue",
		Description: "Resume a debug session until the next breakpoint, a panic or the end of the program, and report where it stopped. After timeoutMs (default 60000) the program is halted where it is and the session stays open",
		InputSchema: debugSchema(map[string]any{"timeoutMs": intProp("How long to wait for a stop (default 60000, max 600000)")}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sess, errRes := s.debugSession(args)
			if errRes != nil {
				return *errRes, nil
			}
			return stopResult(sess.Command(ctx, "continue", time.Duration(intArg(args, "timeoutMs", 0))*time.Millisecond))
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_debug_step",
		Description: "Step a debug session by one line: over runs a call without entering it, into enters it, out runs to the caller. Reports where it stopped",
		InputSchema: debugSchema(map[string]any{
			"kind":      map[string]any{"type": "string", "enum": []string{"over", "into", "out"}, "description": "over, into or out"},
			"timeoutMs": intProp("How long to wait for a stop (default 60000)"),
		}, "kind"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			var cmd string
			switch strArg(args, "kind") {
			case "over":
				cmd = "next"
			case "into":
				cmd = "step"
			case "out":
				cmd = "stepOut"
			default:
				return toolErr("FW-MCP-INVALID-PARAMS", "kind must be over, into or out", "", false, nil), nil
			}
			sess, errRes := s.debugSession(args)
			if errRes != nil {
				return *errRes, nil
			}
			return stopResult(sess.Command(ctx, cmd, time.Duration(intArg(args, "timeoutMs", 0))*time.Millisecond))
		},
	})

	stateProps := map[string]any{
		"frame":         intProp("Stack frame whose locals and arguments are loaded (default 0, the top)"),
		"stackDepth":    intProp("Frames to return (default 10, max 100)"),
		"maxGoroutines": intProp("Goroutines to list (default 20, max 200)"),
	}
	for k, v := range loadSchema {
		stateProps[k] = v
	}
	s.registerTool(toolDef{
		Name:        "fw_debug_state",
		Description: "Where a debug session is stopped: the location, the stack, the locals and arguments of one frame (bounded by depth, maxString, maxItems, maxFields; truncated values are flagged) and the goroutine list. After the program ends it reports status exited with the output tail",
		InputSchema: debugSchema(stateProps),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sess, errRes := s.debugSession(args)
			if errRes != nil {
				return *errRes, nil
			}
			snap, err := sess.Snapshot(ctx, delve.SnapshotRequest{
				Frame:         intArg(args, "frame", 0),
				StackDepth:    intArg(args, "stackDepth", 0),
				MaxGoroutines: intArg(args, "maxGoroutines", 0),
				Load:          loadArgs(args),
			})
			if err != nil {
				return debugToolErr(err, nil), nil
			}
			return toolOK("", snap), nil
		},
	})

	evalProps := map[string]any{
		"expr":  strProp("Go expression: variables, fields, indexes, slices, pointer dereference, arithmetic, comparisons, len, cap and conversions to predeclared types"),
		"frame": intProp("Stack frame to evaluate in (default 0)"),
	}
	for k, v := range loadSchema {
		evalProps[k] = v
	}
	s.registerTool(toolDef{
		Name: "fw_debug_eval",
		Description: "Evaluate a read-only Go expression in a stopped debug session. It never runs program code: any call, including a method call, is refused with FW-DEBUG-EVAL-REFUSED " +
			"(only len, cap and conversions to predeclared types such as int(x) are allowed), and assignments are refused too",
		InputSchema: debugSchema(evalProps, "expr"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sess, errRes := s.debugSession(args)
			if errRes != nil {
				return *errRes, nil
			}
			v, err := sess.Eval(ctx, strArg(args, "expr"), intArg(args, "frame", 0), loadArgs(args))
			if err != nil {
				return debugToolErr(err, nil), nil
			}
			return toolOK("", map[string]any{"value": v}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_debug_stop",
		Description: "End a debug session: kills the debugged program, stops dlv by its PID and removes any generated replay test. Always call it when done",
		InputSchema: debugSchema(map[string]any{"leaseId": strProp("Active write leaseId")}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			id := strings.TrimSpace(strArg(args, "id"))
			if id == "" {
				id = strings.TrimSpace(strArg(args, "debugSessionId"))
			}
			res, err := s.DebugManager().Stop(ctx, id)
			if err != nil {
				return debugToolErr(err, nil), nil
			}
			return toolOK("", map[string]any{"stopped": true, "session": res}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_debug_list",
		Description: "List this server's debug sessions with their ids, targets, PIDs and breakpoints",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			return toolOK("", map[string]any{"sessions": s.DebugManager().List()}), nil
		},
	})
}
