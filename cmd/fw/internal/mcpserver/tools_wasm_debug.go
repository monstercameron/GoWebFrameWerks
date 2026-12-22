package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

const (
	// maxWasmDebugWaitMs bounds how long fw_wasm_debug waits for the pause.
	maxWasmDebugWaitMs = 30_000
	// maxWasmSteps bounds the Go lines one call steps over.
	maxWasmSteps = 20
	// maxWasmMemory bounds the bytes of linear memory one call reads.
	maxWasmMemory = 4096
)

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
	// Step is how many Go lines to step after the pause. StepInto enters the
	// functions the line calls; without it they run to their return.
	Step     int  `json:"step,omitempty"`
	StepInto bool `json:"stepInto,omitempty"`
	// Memory asks for bytes of linear memory, read at the pause.
	Memory *WasmMemoryRange `json:"memory,omitempty"`
}

// WasmMemoryRange is a range of a module's linear memory.
type WasmMemoryRange struct {
	Addr int64 `json:"addr"`
	Len  int   `json:"len"`
}

// WasmStep is where one step stopped.
type WasmStep struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	// Exact reports a stop at a call, whose line is certain. Otherwise Lines
	// lists the lines of the block the page stopped in, and when it has more
	// than one the page may be on any of them: Line is the last.
	Exact bool  `json:"exact"`
	Lines []int `json:"lines,omitempty"`
	// Instructions is how many Wasm instruction steps reached this stop.
	Instructions int `json:"instructions"`
}

// WasmMemory is raw page memory: Len bytes from Addr, as hexadecimal.
type WasmMemory struct {
	Addr int64  `json:"addr"`
	Len  int    `json:"len"`
	Hex  string `json:"hex"`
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
	// Steps are the stops of Step, in order, and StepStopped says why fewer
	// than asked were made. Stack is the stack before the first step.
	Steps       []WasmStep  `json:"steps,omitempty"`
	StepStopped string      `json:"stepStopped,omitempty"`
	Memory      *WasmMemory `json:"memory,omitempty"`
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
			"step then steps that many Go lines (stepInto enters calls), by stepping Wasm instructions until the position cannot be on the previous line; a stop that is not at a call is block-granular, and a block of several lines cannot be stepped line by line. " +
			"memory {addr, len} returns raw page memory at the pause, at most 4096 bytes: whatever the Go heap holds there, secrets included, and nothing redacts it. " +
			"The call waits up to timeoutMs for the pause, then removes the breakpoints and resumes the page, so the page is never left paused. It does not read variables. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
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
			"step":      intProp("Go lines to step after the pause, at most 20"),
			"stepInto":  map[string]any{"type": "boolean", "description": "Enter the functions a line calls while stepping (default: step over them)"},
			"memory": map[string]any{
				"type":        "object",
				"description": "Raw page memory to read at the pause",
				"properties": map[string]any{
					"addr": intProp("Byte address in linear memory"),
					"len":  intProp("Bytes to read, at most 4096"),
				},
				"required": []string{"addr", "len"},
			},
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
			req.Step = intArg(args, "step", 0)
			req.StepInto, _ = args["stepInto"].(bool)
			if req.Step < 0 || req.Step > maxWasmSteps {
				return browserToolErr("FW-MCP-INVALID-PARAMS", &perf.Error{Code: perf.CodeRecord, Message: "step must be between 0 and 20"}), nil
			}
			if raw, has := args["memory"]; has && raw != nil {
				m, _ := raw.(map[string]any)
				r := WasmMemoryRange{Addr: int64(intArg(m, "addr", -1)), Len: intArg(m, "len", 0)}
				if r.Addr < 0 || r.Len <= 0 || r.Len > maxWasmMemory {
					return browserToolErr("FW-MCP-INVALID-PARAMS", &perf.Error{Code: perf.CodeRecord, Message: "memory needs an addr of 0 or more and a len between 1 and 4096"}), nil
				}
				req.Memory = &r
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
