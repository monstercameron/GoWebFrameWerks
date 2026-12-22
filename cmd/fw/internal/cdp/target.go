package cdp

import "context"

// CurrentTarget returns the target the session is attached to.
func (s *Session) CurrentTarget(ctx context.Context) (TargetInfo, error) {
	var out struct {
		TargetInfo TargetInfo `json:"targetInfo"`
	}
	if err := s.Call(ctx, "Target.getTargetInfo", nil, &out); err != nil {
		return TargetInfo{}, err
	}
	return out.TargetInfo, nil
}

// SetAutoAttach makes the target attach to its child targets with a flattened
// session each. waitForDebuggerOnStart pauses each child until it is resumed;
// targetTypes, when given, limits the children attached.
func (s *Session) SetAutoAttach(ctx context.Context, waitForDebuggerOnStart bool, targetTypes ...string) error {
	return s.Call(ctx, "Target.setAutoAttach", autoAttachArgs(waitForDebuggerOnStart, targetTypes), nil)
}

// RunIfWaitingForDebugger resumes a child target that auto-attach paused.
func (s *Session) RunIfWaitingForDebugger(ctx context.Context) error {
	return s.Call(ctx, "Runtime.runIfWaitingForDebugger", nil, nil)
}

// SetBrowserAutoAttach is SetAutoAttach on the browser session.
func (c *Client) SetBrowserAutoAttach(ctx context.Context, waitForDebuggerOnStart bool, targetTypes ...string) error {
	return c.Browser().Call(ctx, "Target.setAutoAttach", autoAttachArgs(waitForDebuggerOnStart, targetTypes), nil)
}

// CreateTarget opens a new target at url, in a new window when newWindow is set,
// and returns its ID.
func (c *Client) CreateTarget(ctx context.Context, url string, newWindow bool) (string, error) {
	var out struct {
		TargetID string `json:"targetId"`
	}
	if err := c.Browser().Call(ctx, "Target.createTarget", map[string]any{"url": url, "newWindow": newWindow}, &out); err != nil {
		return "", err
	}
	return out.TargetID, nil
}

// CloseTarget closes a target by ID.
func (c *Client) CloseTarget(ctx context.Context, targetID string) error {
	return c.Browser().Call(ctx, "Target.closeTarget", map[string]any{"targetId": targetID}, nil)
}

// DetachFromTarget detaches the browser from a flattened session.
func (c *Client) DetachFromTarget(ctx context.Context, sessionID string) error {
	return c.Browser().Call(ctx, "Target.detachFromTarget", map[string]any{"sessionId": sessionID}, nil)
}

// autoAttachArgs is the Target.setAutoAttach parameter set; a filter is sent
// only when targetTypes names some.
func autoAttachArgs(waitForDebuggerOnStart bool, targetTypes []string) map[string]any {
	params := map[string]any{"autoAttach": true, "waitForDebuggerOnStart": waitForDebuggerOnStart, "flatten": true}
	if len(targetTypes) > 0 {
		filter := make([]map[string]any, 0, len(targetTypes))
		for _, typ := range targetTypes {
			filter = append(filter, map[string]any{"type": typ})
		}
		params["filter"] = filter
	}
	return params
}
