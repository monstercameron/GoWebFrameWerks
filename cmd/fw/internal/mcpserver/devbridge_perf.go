package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

var _ AgentPerfHub = (*RemoteHub)(nil)

// perfArgs turns a request into tool arguments, keeping only the fields it sets.
func perfArgs(sessionID string, req any) (map[string]any, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	args := map[string]any{}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	return sessionArgs(sessionID, args), nil
}

// Trace implements AgentPerfHub through the dev server.
func (h *RemoteHub) Trace(ctx context.Context, sessionID string, req TraceRequest) (TraceReport, error) {
	var rep TraceReport
	args, err := perfArgs(sessionID, req)
	if err != nil {
		return rep, err
	}
	call := h.callToolWith
	if req.Changes() {
		call = h.callMutatingToolWith
	}
	err = call(ctx, h.slow, "fw_trace", args, &rep)
	return rep, err
}

// CPUProfile implements AgentPerfHub through the dev server.
func (h *RemoteHub) CPUProfile(ctx context.Context, sessionID string, req CPUProfileRequest) (CPUProfileReport, error) {
	var rep CPUProfileReport
	args, err := perfArgs(sessionID, req)
	if err != nil {
		return rep, err
	}
	call := h.callToolWith
	if req.Changes() {
		call = h.callMutatingToolWith
	}
	err = call(ctx, h.slow, "fw_cpu_profile", args, &rep)
	return rep, err
}

// Metrics implements AgentPerfHub through the dev server.
func (h *RemoteHub) Metrics(ctx context.Context, sessionID string) (perf.Metrics, error) {
	var m perf.Metrics
	err := h.callToolWith(ctx, h.slow, "fw_metrics", sessionArgs(sessionID, map[string]any{}), &m)
	return m, err
}

// WasmDebug implements AgentWasmDebugHub through the dev server.
func (h *RemoteHub) WasmDebug(ctx context.Context, sessionID string, req WasmDebugRequest) (WasmDebugReport, error) {
	var rep WasmDebugReport
	args := sessionArgs(sessionID, map[string]any{"file": req.File, "line": req.Line, "timeoutMs": req.TimeoutMs})
	if req.Step > 0 {
		args["step"], args["stepInto"] = req.Step, req.StepInto
	}
	if req.Memory != nil {
		args["memory"] = req.Memory
	}
	call := h.callToolWith
	if len(req.Actions) > 0 {
		args["actions"] = req.Actions
		call = h.callMutatingToolWith
	}
	err := call(ctx, h.slow, "fw_wasm_debug", args, &rep)
	return rep, err
}
