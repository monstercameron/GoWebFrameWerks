package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

var _ AgentTelemetryHub = (*RemoteHub)(nil)

// Console implements AgentTelemetryHub through the dev server.
func (h *RemoteHub) Console(ctx context.Context, sessionID string, q telemetry.ConsoleQuery) (telemetry.ConsoleResult, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if q.Level != "" {
		args["level"] = q.Level
	}
	if q.Source != "" {
		args["source"] = q.Source
	}
	if q.Since > 0 {
		args["since"] = q.Since
	}
	if q.Limit > 0 {
		args["limit"] = q.Limit
	}
	var res telemetry.ConsoleResult
	err := h.callToolWith(ctx, h.slow, "fw_console", args, &res)
	return res, err
}

// Network implements AgentTelemetryHub through the dev server.
func (h *RemoteHub) Network(ctx context.Context, sessionID string, q telemetry.NetworkQuery) (telemetry.NetworkResult, error) {
	args := sessionArgs(sessionID, map[string]any{"includeBodies": q.IncludeBodies, "includeHeaders": q.IncludeHeaders, "failed": q.Failed})
	if q.Filter != "" {
		args["filter"] = q.Filter
	}
	if q.Since > 0 {
		args["since"] = q.Since
	}
	if q.Limit > 0 {
		args["limit"] = q.Limit
	}
	if q.SinceFrame > 0 {
		args["sinceFrame"] = q.SinceFrame
	}
	var res telemetry.NetworkResult
	err := h.callToolWith(ctx, h.slow, "fw_network", args, &res)
	return res, err
}

// WaitFor implements AgentTelemetryHub through the dev server.
func (h *RemoteHub) WaitFor(ctx context.Context, sessionID string, req telemetry.WaitRequest) (telemetry.WaitResult, error) {
	args := sessionArgs(sessionID, map[string]any{"condition": req.Condition})
	set := func(key, v string) {
		if v != "" {
			args[key] = v
		}
	}
	set("selector", req.Selector)
	set("text", req.Text)
	set("key", req.Key)
	set("level", req.Level)
	set("contains", req.Contains)
	set("source", req.Source)
	if req.Value != nil {
		args["value"] = req.Value
	}
	if req.QuietMs > 0 {
		args["quietMs"] = req.QuietMs
	}
	if req.Since > 0 {
		args["since"] = req.Since
	}
	if req.TimeoutMs > 0 {
		args["timeoutMs"] = req.TimeoutMs
	}
	var res telemetry.WaitResult
	err := h.callToolWith(ctx, h.slow, "fw_wait_for", args, &res)
	return res, err
}

// Screenshot implements AgentTelemetryHub through the dev server.
func (h *RemoteHub) Screenshot(ctx context.Context, sessionID string, req telemetry.ScreenshotRequest) (telemetry.ScreenshotResult, error) {
	args := sessionArgs(sessionID, map[string]any{"fullPage": req.FullPage})
	if req.Selector != "" {
		args["selector"] = req.Selector
	}
	var res telemetry.ScreenshotResult
	err := h.callToolWith(ctx, h.slow, "fw_screenshot", args, &res)
	return res, err
}
