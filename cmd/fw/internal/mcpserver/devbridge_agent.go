package mcpserver

import (
	"context"
	"errors"
)

// Every capability a live-session tool asserts must be listed here or next to
// its implementation; TestRemoteHubForwardsEveryLiveSessionTool checks the tool
// side.
var (
	_ AgentObserveHub     = (*RemoteHub)(nil)
	_ AgentDebugHub       = (*RemoteHub)(nil)
	_ AgentComponentHub   = (*RemoteHub)(nil)
	_ BrowserHub          = (*RemoteHub)(nil)
	_ capturingComponents = (*RemoteHub)(nil)
)

// capturingComponents is the capability of a hub whose component details already
// carry the captures, because the process that owns the browser added them. The
// fw_component handler must not add them a second time.
type capturingComponents interface {
	componentWithCaptures(ctx context.Context, sessionID string, ref ComponentRef, screenshot, accessibility bool) (ComponentDetail, error)
}

// hubErr turns a hub error into a tool failure. A failure the dev server's own
// tool reported is returned as it was, so a stdio client sees the same code,
// message, hint and details as an HTTP client.
func hubErr(code string, err error, hint string) mcpToolCallResult {
	var remote *RemoteToolError
	if errors.As(err, &remote) {
		return toolErr(remote.Code, remote.Message, remote.Hint, remote.Retryable, remote.Details)
	}
	return toolErr(code, err.Error(), hint, false, nil)
}

// Breaks implements AgentBreaksHub through the dev server.
func (h *RemoteHub) Breaks(ctx context.Context, sessionID string, req BreaksRequest) (BreaksReport, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if req.Label != "" {
		args["label"] = req.Label
	}
	if req.Since > 0 {
		args["since"] = req.Since
	}
	if req.Limit > 0 {
		args["limit"] = req.Limit
	}
	var rep BreaksReport
	err := h.callToolWith(ctx, h.slow, "fw_breaks", args, &rep)
	return rep, err
}

// ConfigureBreak implements AgentBreakConfigHub through the dev server.
func (h *RemoteHub) ConfigureBreak(ctx context.Context, sessionID string, req BreakConfigRequest) (BreakConfigResult, error) {
	args := sessionArgs(sessionID, map[string]any{"label": req.Label, "mode": req.Mode})
	if req.Condition != "" {
		args["condition"] = req.Condition
	}
	if req.HitLimit > 0 {
		args["hitLimit"] = req.HitLimit
	}
	var res BreakConfigResult
	err := h.callMutatingToolWith(ctx, h.slow, "fw_break_config", args, &res)
	return res, err
}

// Probes implements AgentProbesHub through the dev server. A request that only
// reads takes no write lease.
func (h *RemoteHub) Probes(ctx context.Context, sessionID string, req ProbesRequest) (ProbesReport, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if req.Label != "" {
		args["label"] = req.Label
	}
	if req.Since > 0 {
		args["since"] = req.Since
	}
	if len(req.Enable) > 0 {
		args["enable"] = req.Enable
	}
	if len(req.Disable) > 0 {
		args["disable"] = req.Disable
	}
	if req.DisableAll {
		args["disableAll"] = true
	}
	if req.Reset {
		args["reset"] = true
	}
	var rep ProbesReport
	if req.Mutates() {
		err := h.callMutatingToolWith(ctx, h.slow, "fw_probes", args, &rep)
		return rep, err
	}
	err := h.callToolWith(ctx, h.slow, "fw_probes", args, &rep)
	return rep, err
}

// Stack implements AgentStackHub through the dev server.
func (h *RemoteHub) Stack(ctx context.Context, sessionID string) (StackReport, error) {
	var rep StackReport
	err := h.callToolWith(ctx, h.slow, "fw_stack", sessionArgs(sessionID, map[string]any{}), &rep)
	return rep, err
}

// ComponentTree implements AgentComponentHub through the dev server.
func (h *RemoteHub) ComponentTree(ctx context.Context, sessionID string, filter ComponentFilter) (ComponentTree, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if filter != (ComponentFilter{}) {
		args["filter"] = filter
	}
	var tree ComponentTree
	err := h.callToolWith(ctx, h.slow, "fw_component_tree", args, &tree)
	return tree, err
}

// componentRefArgs is the tool-argument form of ref.
func componentRefArgs(sessionID string, ref ComponentRef) map[string]any {
	args := sessionArgs(sessionID, map[string]any{})
	if ref.OwnerID > 0 {
		args["ownerId"] = ref.OwnerID
	}
	if ref.Ref != "" {
		args["ref"] = ref.Ref
	}
	if ref.Selector != "" {
		args["selector"] = ref.Selector
	}
	if ref.Name != "" {
		args["name"] = ref.Name
	}
	if ref.Key != "" {
		args["key"] = ref.Key
	}
	if ref.MaxHTMLBytes > 0 {
		args["maxHtmlBytes"] = ref.MaxHTMLBytes
	}
	return args
}

// Component implements AgentComponentHub through the dev server.
func (h *RemoteHub) Component(ctx context.Context, sessionID string, ref ComponentRef) (ComponentDetail, error) {
	return h.componentWithCaptures(ctx, sessionID, ref, true, true)
}

func (h *RemoteHub) componentWithCaptures(ctx context.Context, sessionID string, ref ComponentRef, screenshot, accessibility bool) (ComponentDetail, error) {
	args := componentRefArgs(sessionID, ref)
	args["includeScreenshot"] = screenshot
	args["includeAccessibility"] = accessibility
	var detail ComponentDetail
	err := h.callToolWith(ctx, h.slow, "fw_component", args, &detail)
	return detail, err
}

// Highlight implements AgentComponentHub through the dev server.
func (h *RemoteHub) Highlight(ctx context.Context, sessionID string, req HighlightRequest) (HighlightResult, error) {
	args := componentRefArgs(sessionID, req.ComponentRef)
	if req.DurationMs != nil {
		args["durationMs"] = *req.DurationMs
	}
	if req.Label != "" {
		args["label"] = req.Label
	}
	if req.Scroll != nil {
		args["scroll"] = *req.Scroll
	}
	if req.Clear {
		args["clear"] = true
	}
	var res HighlightResult
	err := h.callToolWith(ctx, h.slow, "fw_highlight", args, &res)
	return res, err
}
