package mcpserver

import "context"

// A11yAuditRequest configures fw_a11y_audit.
type A11yAuditRequest struct {
	// Ref limits the findings to the element with this fw_snapshot ref and what it contains.
	Ref string `json:"ref,omitempty"`
}

// A11yFinding is one accessibility fault and where it is.
type A11yFinding struct {
	// Kind is missing-name, broken-aria-reference, not-focusable,
	// hidden-focusable, duplicate-id, low-contrast, form-label,
	// element-accessibility or focus-trap.
	Kind    string `json:"kind"`
	Ref     string `json:"ref,omitempty"`
	Element string `json:"element"`
	Message string `json:"message"`
	// Component, OwnerID and Source name the component that renders the element
	// and its source line; they need a -tags fwdev build.
	Component string         `json:"component,omitempty"`
	OwnerID   uint64         `json:"ownerId,omitempty"`
	Source    string         `json:"source,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
	// Via names where the finding came from: page-js (the dev client's scan),
	// chrome-ax (Chrome's accessibility tree), chrome-audits (Chrome's Audits
	// issues) or focus-walk (keys sent while walking Tab).
	Via string `json:"via,omitempty"`
}

// A11yFocusStop is one element the Tab key reached.
type A11yFocusStop struct {
	Ref     string `json:"ref,omitempty"`
	Element string `json:"element"`
	Role    string `json:"role,omitempty"`
	Name    string `json:"name,omitempty"`
}

// A11yEnvironment is the media state the audit ran in.
type A11yEnvironment struct {
	ColorScheme   string `json:"colorScheme"`
	ForcedColors  bool   `json:"forcedColors"`
	ReducedMotion bool   `json:"reducedMotion"`
}

// A11yAudit is the fw_a11y_audit payload.
type A11yAudit struct {
	SessionID   string          `json:"sessionId,omitempty"`
	Source      string          `json:"source"`
	Route       string          `json:"route"`
	Environment A11yEnvironment `json:"environment"`
	Findings    []A11yFinding   `json:"findings"`
	// FocusOrder lists what Tab reached from the top of the page, until it
	// wrapped or began to repeat.
	FocusOrder []A11yFocusStop `json:"focusOrder"`
	// Notes says what the audit could not check or changed in the page.
	Notes     []string `json:"notes,omitempty"`
	Timestamp string   `json:"timestamp,omitempty"`
}

// AgentA11yHub is the optional RuntimeHub capability behind fw_a11y_audit.
type AgentA11yHub interface {
	A11yAudit(ctx context.Context, sessionID string, req A11yAuditRequest) (A11yAudit, error)
}

var _ AgentA11yHub = (*RemoteHub)(nil)

// A11yAudit implements AgentA11yHub through the dev server.
func (h *RemoteHub) A11yAudit(ctx context.Context, sessionID string, req A11yAuditRequest) (A11yAudit, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if req.Ref != "" {
		args["ref"] = req.Ref
	}
	var out A11yAudit
	err := h.callToolWith(ctx, h.slow, "fw_a11y_audit", args, &out)
	return out, err
}

func (s *Server) registerA11yTools() {
	s.registerTool(toolDef{
		Name:        "fw_a11y_audit",
		Description: "Audit the accessibility of a page in a managed browser (fw_browser_open): low-contrast text and form labels from Chrome, interactive nodes with no name, broken aria-labelledby and aria-describedby, widgets the keyboard cannot reach, focusable elements hidden from assistive technology, duplicate IDs, the Tab focus order and focus traps with no exit. Each finding has the element ref, its component and source line. It checks the current media state (light, dark, forced colours). It moves focus with trusted Tab keys and gives it back; when it finds a focus loop it presses Escape to test for an exit, which can close a dialog.",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Managed browser session ID (optional if 1 active)"),
			"ref":       strProp("Element ref from fw_snapshot: report only findings in that element"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_a11y_audit", args)
			}
			hub, ok := s.opts.Runtime.(AgentA11yHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_a11y_audit", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			audit, err := hub.A11yAudit(ctx, sid, A11yAuditRequest{Ref: stringArg(args, "ref")})
			if err != nil {
				return browserToolErr("FW-MCP-A11Y", err), nil
			}
			return toolOK("", audit), nil
		},
	})
}
