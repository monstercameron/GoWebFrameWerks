package mcpserver

import (
	"context"
	"encoding/json"
)

var _ AgentEmulateHub = (*RemoteHub)(nil)

// Emulate implements AgentEmulateHub through the dev server.
func (h *RemoteHub) Emulate(ctx context.Context, sessionID string, req EmulateRequest) (EmulateResult, error) {
	var res EmulateResult
	raw, err := json.Marshal(req)
	if err != nil {
		return res, err
	}
	args := map[string]any{}
	if err := json.Unmarshal(raw, &args); err != nil {
		return res, err
	}
	err = h.callMutatingToolWith(ctx, h.slow, "fw_emulate", sessionArgs(sessionID, args), &res)
	return res, err
}

// Matrix implements AgentEmulateHub through the dev server.
func (h *RemoteHub) Matrix(ctx context.Context, req MatrixRequest) (MatrixResult, error) {
	axes := make(map[string][]json.RawMessage, len(req.Axes))
	for _, a := range req.Axes {
		axes[a.Name] = a.Values
	}
	args := sessionArgs(req.SessionID, map[string]any{
		"axes":      axes,
		"checks":    req.Checks,
		"reload":    req.Reload,
		"fullPage":  req.FullPage,
		"timeoutMs": req.TimeoutMs,
	})
	if req.URL != "" {
		args["url"] = req.URL
	}
	var res MatrixResult
	err := h.callMutatingToolWith(ctx, h.slow, "fw_matrix", args, &res)
	return res, err
}
