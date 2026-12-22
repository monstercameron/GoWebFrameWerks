package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

// maxWasmDebugWaitMs bounds how long fw_wasm_debug waits for the pause.
const maxWasmDebugWaitMs = 30_000

// WasmDebugRequest configures fw_wasm_debug.
type WasmDebugRequest struct {
	// File and Line are the Go source position to break at. File matches the
	// end of the path, such as ui/app.go.
	File string `json:"file"`
	Line int    `json:"line"`
	// Actions run while the breakpoints are set, such as a click that calls
	// the function.
	Actions []DriveAction `json:"actions,omitempty"`
	// TimeoutMs is how long to wait for the pause (default 5000).
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// WasmFrame is one frame of the stack at a pause. A Go frame has its
// function, file and line; any other frame has only its function name.
type WasmFrame struct {
	Function string `json:"function"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Wasm     bool   `json:"wasm"`
}

// WasmDebugReport is the answer of fw_wasm_debug.
type WasmDebugReport struct {
	SessionID string `json:"sessionId"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	// Breakpoints is the number of Wasm positions the line was set at.
	Breakpoints int `json:"breakpoints"`
	// Paused reports whether the page paused at a breakpoint in time. Stack is
	// the page's stack at the pause, innermost first.
	Paused bool        `json:"paused"`
	Stack  []WasmFrame `json:"stack"`
	// Resumed reports that the page was resumed after the pause. The page is
	// always resumed and the breakpoints removed before the tool returns.
	Resumed  bool         `json:"resumed"`
	Drive    *DriveResult `json:"drive,omitempty"`
	Warnings []string     `json:"warnings,omitempty"`
}

// AgentWasmDebugHub is the optional hub method fw_wasm_debug needs. A hub
// without it answers FW-MCP-UNSUPPORTED.
type AgentWasmDebugHub interface {
	WasmDebug(ctx context.Context, sessionID string, req WasmDebugRequest) (WasmDebugReport, error)
}

// registerWasmDebugTool registers fw_wasm_debug.
func (s *Server) registerWasmDebugTool() {
	s.registerTool(toolDef{
		Name: "fw_wasm_debug",
		Description: "Break at a Go source line in a managed browser's Go WebAssembly code, run optional fw_drive actions, and report the Go stack at the pause. " +
			"The breakpoints are set at the Wasm positions of the line (from the module that fw dev built), so a pause reports the line's block: the innermost frame's line is exact when the pause is at a call, and otherwise one of the block's lines. " +
			"The call waits up to timeoutMs for the pause, then removes the breakpoints and resumes the page, so the page is never left paused. It does not step and does not read variables. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId (needed with actions)"),
			"sessionId": strProp("Session ID from fw_browser_open (optional if 1 active)"),
			"file":      strProp("Go source file, matched from the end of its path, such as ui/app.go"),
			"line":      intProp("Go source line to break at"),
			"actions": map[string]any{
				"type":        "array",
				"description": "fw_drive actions to run while the breakpoints are set",
				"items":       map[string]any{"type": "object"},
			},
			"timeoutMs": intProp("How long to wait for the pause, at most 30000 (default 5000)"),
		}, "file", "line"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_wasm_debug", args)
			}
			hub, ok := s.opts.Runtime.(AgentWasmDebugHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_wasm_debug", "", false, nil), nil
			}
			req := WasmDebugRequest{File: strArg(args, "file"), Line: intArg(args, "line", 0), TimeoutMs: intArg(args, "timeoutMs", 5000)}
			if req.File == "" || req.Line <= 0 {
				return browserToolErr("FW-MCP-INVALID-PARAMS", &perf.Error{Code: perf.CodeRecord, Message: "file and a positive line are required"}), nil
			}
			if req.TimeoutMs <= 0 || req.TimeoutMs > maxWasmDebugWaitMs {
				return browserToolErr("FW-MCP-INVALID-PARAMS", &perf.Error{Code: perf.CodeRecord, Message: "timeoutMs must be between 1 and 30000"}), nil
			}
			if raw, has := args["actions"]; has && raw != nil {
				actions, err := decodeDriveActions(raw)
				if err != nil {
					return browserToolErr("FW-MCP-INVALID-PARAMS", err), nil
				}
				req.Actions = actions
			}
			if len(req.Actions) > 0 {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			rep, err := hub.WasmDebug(ctx, strArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr(perf.CodeRecord, err), nil
			}
			return toolOK("", rep), nil
		},
	})
}
