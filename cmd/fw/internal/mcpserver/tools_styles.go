package mcpserver

import (
	"context"
	"strconv"
	"strings"
)

// StylesRequest configures fw_styles. Exactly one of Ref, Selector and OwnerID names the element.
type StylesRequest struct {
	Ref      string `json:"ref,omitempty"`
	Selector string `json:"selector,omitempty"`
	OwnerID  uint64 `json:"ownerId,omitempty"`
	// Properties are the longhands to explain; empty means those the page's rules set.
	Properties []string `json:"properties,omitempty"`
	// Pseudo lists pseudo-classes to force, such as "hover" or "focus-visible".
	Pseudo []string `json:"pseudo,omitempty"`
}

// StyleClass traces a hashed class to the Go code that declared its style.
type StyleClass struct {
	Class  string `json:"class"`
	Name   string `json:"name,omitempty"`
	Source string `json:"source,omitempty"`
}

// StyleVar is one custom property a value resolved through.
type StyleVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Rule is the ID of the rule that set the property.
	Rule    int    `json:"rule,omitempty"`
	Layer   string `json:"layer,omitempty"`
	Media   string `json:"media,omitempty"`
	Source  string `json:"source,omitempty"`
	Element string `json:"element,omitempty"`
}

// StyleDeclaration is one declaration of a matched rule.
type StyleDeclaration struct {
	Property  string `json:"property"`
	Value     string `json:"value"`
	Important bool   `json:"important,omitempty"`
	// Status is "won" or "overridden".
	Status string `json:"status"`
	// OverriddenBy is the ID of the rule whose declaration won instead.
	OverriddenBy int `json:"overriddenBy,omitempty"`
	// Source is set when it differs from the rule's, as in a composed style.
	Source string `json:"source,omitempty"`
}

// StyleRule is one rule that applies to the element or passes a value down to it.
type StyleRule struct {
	ID       int      `json:"id"`
	Selector string   `json:"selector"`
	Layer    string   `json:"layer,omitempty"`
	Media    []string `json:"media,omitempty"`
	// Origin is "author", "inline" or "user-agent".
	Origin  string       `json:"origin"`
	Source  string       `json:"source,omitempty"`
	Name    string       `json:"name,omitempty"`
	Classes []StyleClass `json:"classes,omitempty"`
	// InheritedFrom describes the ancestor the rule matched.
	InheritedFrom string             `json:"inheritedFrom,omitempty"`
	Declarations  []StyleDeclaration `json:"declarations"`
}

// StyleProperty is the answer for one property: its computed value and the
// declaration that won the cascade.
type StyleProperty struct {
	Property string `json:"property"`
	Computed string `json:"computed"`
	// Unforced is the computed value without the forced pseudo-state, set when it differs.
	Unforced string `json:"unforced,omitempty"`
	// Rule is the ID of the winning rule, 0 when no rule sets the property.
	Rule     int    `json:"rule,omitempty"`
	Value    string `json:"value,omitempty"`
	Selector string `json:"selector,omitempty"`
	Layer    string `json:"layer,omitempty"`
	Name     string `json:"name,omitempty"`
	Source   string `json:"source,omitempty"`
	// Overrode lists the IDs of the rules that also set the property and lost.
	Overrode      []int      `json:"overrode,omitempty"`
	Vars          []StyleVar `json:"vars,omitempty"`
	InheritedFrom string     `json:"inheritedFrom,omitempty"`
}

// StylesReport is the fw_styles payload. Rules are in cascade order, highest
// precedence first, with inherited rules after the element's own.
type StylesReport struct {
	SessionID   string          `json:"sessionId,omitempty"`
	Element     string          `json:"element"`
	Route       string          `json:"route"`
	ColorScheme string          `json:"colorScheme"`
	Forced      []string        `json:"forced,omitempty"`
	Properties  []StyleProperty `json:"properties"`
	Rules       []StyleRule     `json:"rules"`
	Notes       []string        `json:"notes,omitempty"`
}

// CSSCoverageRequest configures fw_css_coverage.
type CSSCoverageRequest struct {
	// Routes are paths to visit; empty checks the current page only.
	Routes []string `json:"routes,omitempty"`
}

// CSSUnusedRule is a style or global rule that was not used.
type CSSUnusedRule struct {
	// Kind is "class" for a css.Style or css.When, and "global" for a rule written for a selector.
	Kind         string            `json:"kind"`
	Class        string            `json:"class,omitempty"`
	Selector     string            `json:"selector,omitempty"`
	Layer        string            `json:"layer,omitempty"`
	Media        string            `json:"media,omitempty"`
	Name         string            `json:"name,omitempty"`
	Source       string            `json:"source,omitempty"`
	Declarations map[string]string `json:"declarations,omitempty"`
}

// CSSCoverageReport is the fw_css_coverage payload.
type CSSCoverageReport struct {
	SessionID string   `json:"sessionId,omitempty"`
	Routes    []string `json:"routes"`
	// Unused lists what nothing on the visited routes used, with its Go source.
	Unused []CSSUnusedRule `json:"unused"`
	// NeverApplied lists global rules whose elements exist but whose state or
	// media condition did not occur, so they are not dead.
	NeverApplied []CSSUnusedRule `json:"neverApplied,omitempty"`
	// Unmapped lists unused rules with no Go source, such as the framework's resets.
	Unmapped []string `json:"unmapped,omitempty"`
	Used     int      `json:"used"`
	Total    int      `json:"total"`
	Notes    []string `json:"notes,omitempty"`
}

// AgentStylesHub is the optional RuntimeHub capability behind fw_styles and
// fw_css_coverage. Both need a browser the dev server owns.
type AgentStylesHub interface {
	Styles(ctx context.Context, sessionID string, req StylesRequest) (StylesReport, error)
	CSSCoverage(ctx context.Context, sessionID string, req CSSCoverageRequest) (CSSCoverageReport, error)
}

var _ AgentStylesHub = (*RemoteHub)(nil)

// Styles implements AgentStylesHub through the dev server.
func (h *RemoteHub) Styles(ctx context.Context, sessionID string, req StylesRequest) (StylesReport, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if req.Ref != "" {
		args["ref"] = req.Ref
	}
	if req.Selector != "" {
		args["selector"] = req.Selector
	}
	if req.OwnerID != 0 {
		args["ownerId"] = req.OwnerID
	}
	if len(req.Properties) > 0 {
		args["properties"] = req.Properties
	}
	if len(req.Pseudo) > 0 {
		args["pseudo"] = req.Pseudo
	}
	var out StylesReport
	err := h.callToolWith(ctx, h.slow, "fw_styles", args, &out)
	return out, err
}

// CSSCoverage implements AgentStylesHub through the dev server. Visiting routes
// takes the write lease.
func (h *RemoteHub) CSSCoverage(ctx context.Context, sessionID string, req CSSCoverageRequest) (CSSCoverageReport, error) {
	args := sessionArgs(sessionID, map[string]any{})
	call := h.callToolWith
	if len(req.Routes) > 0 {
		args["routes"] = req.Routes
		call = h.callMutatingToolWith
	}
	var out CSSCoverageReport
	err := call(ctx, h.slow, "fw_css_coverage", args, &out)
	return out, err
}

// forceablePseudo are the pseudo-classes fw_styles can force.
var forceablePseudo = []string{"active", "checked", "focus", "focus-visible", "focus-within", "hover"}

// stringList reads an argument given as one string or a list of strings.
func stringList(args map[string]any, key string) []string {
	var raw []any
	switch v := args[key].(type) {
	case string:
		raw = []any{v}
	case []any:
		raw = v
	case []string:
		return v
	}
	var out []string
	for _, item := range raw {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

// stylesRequestFromArgs decodes and validates the fw_styles arguments. The
// second result says what is wrong.
func stylesRequestFromArgs(args map[string]any) (StylesRequest, string) {
	req := StylesRequest{
		Ref:        stringArg(args, "ref"),
		Selector:   stringArg(args, "selector"),
		Properties: stringList(args, "properties"),
	}
	switch v := args["ownerId"].(type) {
	case float64:
		if v > 0 {
			req.OwnerID = uint64(v)
		}
	case string:
		req.OwnerID, _ = strconv.ParseUint(v, 10, 64)
	}
	named := 0
	for _, set := range []bool{req.Ref != "", req.Selector != "", req.OwnerID != 0} {
		if set {
			named++
		}
	}
	if named != 1 {
		return req, "fw_styles requires exactly one of ref, selector and ownerId"
	}
	for _, p := range stringList(args, "pseudo") {
		p = strings.TrimLeft(p, ":")
		found := false
		for _, ok := range forceablePseudo {
			found = found || p == ok
		}
		if !found {
			return req, "pseudo must be one of " + strings.Join(forceablePseudo, ", ") + ", not " + strconv.Quote(p)
		}
		req.Pseudo = append(req.Pseudo, p)
	}
	return req, ""
}

func (s *Server) registerStylesTools() {
	stringsProp := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}
	s.registerTool(toolDef{
		Name: "fw_styles",
		Description: "Explain the styles of an element in a managed browser (fw_browser_open): computed values, and for each property the winning rule, its @layer, selector, the Go file:line of the css.Style or global rule that wrote it, the rules it overrode, and each var(--...) it resolved through with that token's source. " +
			"All matched rules follow in cascade order, hashed classes traced to Go. pseudo forces :hover, :focus-visible, :active, :focus, :focus-within or :checked for this call without moving a pointer. Go sources need a -tags fwdev build (fw dev does this). Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"sessionId":  strProp("Managed browser session ID (optional if 1 active)"),
			"ref":        strProp("Element ref from fw_snapshot"),
			"selector":   strProp("CSS selector of the element, instead of ref"),
			"ownerId":    intProp("Component owner ID from fw_component_tree, for its first root element"),
			"properties": stringsProp("CSS properties to explain, such as background-color (default: those the page's rules set)"),
			"pseudo":     stringsProp("Pseudo-classes to force: hover, focus, focus-visible, focus-within, active, checked"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_styles", args)
			}
			hub, ok := s.opts.Runtime.(AgentStylesHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_styles", "", false, nil), nil
			}
			req, problem := stylesRequestFromArgs(args)
			if problem != "" {
				return toolErr("FW-MCP-INVALID-PARAMS", problem, "", false, nil), nil
			}
			report, err := hub.Styles(ctx, stringArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr("FW-MCP-STYLES", err), nil
			}
			return toolOK("", report), nil
		},
	})

	s.registerTool(toolDef{
		Name: "fw_css_coverage",
		Description: "List the styles a managed browser never used, each with its Go file:line: css.Style values no element on the visited routes took, and global rules that match nothing there. Global rules that only wait for a state or media condition are listed apart as neverApplied. " +
			"routes are visited by client-side navigation (needs the write lease) and the starting route is restored; without routes only what the page has shown so far counts. Styles count as used if the page used them at any time since it loaded. Needs a -tags fwdev build. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId (needed with routes)"),
			"sessionId": strProp("Managed browser session ID (optional if 1 active)"),
			"routes":    stringsProp("Paths to visit, such as / and /settings"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_css_coverage", args)
			}
			hub, ok := s.opts.Runtime.(AgentStylesHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_css_coverage", "", false, nil), nil
			}
			req := CSSCoverageRequest{Routes: stringList(args, "routes")}
			for _, r := range req.Routes {
				if !strings.HasPrefix(r, "/") || strings.HasPrefix(r, "//") {
					return toolErr("FW-MCP-INVALID-PARAMS", "each route must be a path starting with a single /, not "+strconv.Quote(r), "", false, nil), nil
				}
			}
			if len(req.Routes) > 0 {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			report, err := hub.CSSCoverage(ctx, stringArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr("FW-MCP-STYLES", err), nil
			}
			return toolOK("", report), nil
		},
	})
}
