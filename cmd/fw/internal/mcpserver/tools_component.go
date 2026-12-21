package mcpserver

import (
	"context"
	"strconv"
	"strings"
)

// componentRefFromArgs reads the shared ComponentRef selectors from tool arguments.
func componentRefFromArgs(args map[string]any) ComponentRef {
	ref := ComponentRef{
		Ref:          strings.TrimSpace(stringArg(args, "ref")),
		Selector:     strings.TrimSpace(stringArg(args, "selector")),
		Name:         strings.TrimSpace(stringArg(args, "name")),
		Key:          keyArg(args["key"]),
		MaxHTMLBytes: intArg(args, "maxHtmlBytes", 0),
	}
	if id := intArg(args, "ownerId", 0); id > 0 {
		ref.OwnerID = uint64(id)
	}
	return ref
}

func (r ComponentRef) empty() bool {
	return r.OwnerID == 0 && r.Ref == "" && r.Selector == "" && r.Name == ""
}

func stringArg(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

// keyArg renders a list row key given as a JSON string or number as the text the
// framework records for it ("42", not "42.0").
func keyArg(v any) string {
	switch k := v.(type) {
	case string:
		return k
	case float64:
		return strconv.FormatFloat(k, 'f', -1, 64)
	case int:
		return strconv.Itoa(k)
	case bool:
		return strconv.FormatBool(k)
	}
	return ""
}

func componentSelectorProps() map[string]any {
	return map[string]any{
		"sessionId": strProp("Browser session ID (optional if 1 active)"),
		"ownerId":   intProp("Component owner ID from fw_component_tree"),
		"name":      strProp("Component name (function name, or the name given to rx.DevName); pair with key to pick one h.For row"),
		"key":       map[string]any{"description": "h.For row key (string or number) when name matches several rows"},
		"ref":       strProp("Element ref ID from fw_snapshot; selects the component that renders the element"),
		"selector":  strProp("CSS selector of an element inside the component"),
	}
}

func mergeProps(base map[string]any, extra map[string]any) map[string]any {
	for k, v := range extra {
		base[k] = v
	}
	return base
}

func (s *Server) registerComponentTools() {
	s.registerTool(toolDef{
		Name:        "fw_component_tree",
		Description: "List the components of a connected browser session as a tree (name, source file:line, h.For row key, owner ID, child count, root element count). Needs the app built with -tags fwdev, which fw dev does. Filter by name pattern, route, kind or row key.",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"filter": objSchema(map[string]any{
				"name":  strProp("Case-insensitive substring, or a glob with * and ? (for example CartRow or *Row)"),
				"route": strProp("Route pattern of the page the component renders under (for example /cart or /products/*)"),
				"kind":  strProp("Component kind: root, page, layout, for-row, if, else, unless, switch, suspense, boundary, portal, await, named"),
				"key":   map[string]any{"description": "h.For row key to match exactly"},
				"limit": intProp("Maximum components to return (default and maximum 500)"),
			}),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_component_tree", args)
			}
			hub, ok := s.opts.Runtime.(AgentComponentHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_component_tree", "", false, nil), nil
			}
			var filter ComponentFilter
			if raw, ok := args["filter"].(map[string]any); ok {
				filter = ComponentFilter{
					Name:  stringArg(raw, "name"),
					Route: stringArg(raw, "route"),
					Kind:  stringArg(raw, "kind"),
					Key:   keyArg(raw["key"]),
					Limit: intArg(raw, "limit", 0),
				}
			}
			sid, _ := args["sessionId"].(string)
			tree, err := hub.ComponentTree(ctx, sid, filter)
			if err != nil {
				return hubErr("FW-MCP-COMPONENT", err, "Build the app with -tags fwdev (fw dev does) so components are recorded."), nil
			}
			if tree.Components == nil {
				tree.Components = []ComponentNode{}
			}
			return toolOK("", tree), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_component",
		Description: "Describe one component: the signals and derived values it reads (current values, read without tracking), its effects and last run, its outer HTML (capped and redacted), bounding box, recent causal events and source location. A cropped screenshot and Chrome's accessibility subtree are added when the session is a managed browser; otherwise the result names them under unavailable.",
		InputSchema: objSchema(mergeProps(componentSelectorProps(), map[string]any{
			"maxHtmlBytes":         intProp("Cap on returned outer HTML (default 4000, maximum 20000)"),
			"includeScreenshot":    boolProp("Request the cropped screenshot (default true; needs a managed browser session)"),
			"includeAccessibility": boolProp("Request Chrome's accessibility subtree (default true; needs a managed browser session)"),
		})),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_component", args)
			}
			hub, ok := s.opts.Runtime.(AgentComponentHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_component", "", false, nil), nil
			}
			ref := componentRefFromArgs(args)
			if ref.empty() {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_component requires ownerId, name, ref or selector", "Call fw_component_tree to find an ownerId, or pass name with key for a list row.", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			var detail ComponentDetail
			var err error
			captured, forwards := hub.(capturingComponents)
			if forwards {
				detail, err = captured.componentWithCaptures(ctx, sid, ref, boolDefault(args, "includeScreenshot", true), boolDefault(args, "includeAccessibility", true))
			} else {
				detail, err = hub.Component(ctx, sid, ref)
			}
			if err != nil {
				return hubErr("FW-MCP-COMPONENT", err, "Build the app with -tags fwdev (fw dev does) so components are recorded."), nil
			}
			if !detail.Found {
				return toolErr("FW-MCP-COMPONENT-NOT-FOUND", detail.Error, "Call fw_component_tree to list components; pass key (or ownerId) to pick one list row.", false, map[string]any{"candidates": detail.Candidates, "ownerId": detail.OwnerID}), nil
			}
			if !forwards {
				s.attachComponentCaptures(ctx, args, sid, hub, &detail)
			}
			if detail.Reads == nil {
				detail.Reads = []ComponentRead{}
			}
			if detail.Effects == nil {
				detail.Effects = []ComponentEffect{}
			}
			if detail.Causal == nil {
				detail.Causal = []CausalEvent{}
			}
			return toolOK("", detail), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_highlight",
		Description: "Draw an outline and name label around a component in the page, so a person watching the session sees which element the agent means. Scrolls it into view. Pass clear to remove the outline.",
		InputSchema: objSchema(mergeProps(componentSelectorProps(), map[string]any{
			"durationMs": intProp("Keep the outline this long (default 3000; 0 keeps it until cleared; maximum 60000)"),
			"label":      strProp("Label text (default: component name and owner ID)"),
			"scroll":     boolProp("Scroll the component into view first (default true)"),
			"clear":      boolProp("Remove the current outline instead of drawing one"),
		})),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_highlight", args)
			}
			hub, ok := s.opts.Runtime.(AgentComponentHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_highlight", "", false, nil), nil
			}
			req := HighlightRequest{ComponentRef: componentRefFromArgs(args), Label: stringArg(args, "label")}
			req.Clear, _ = args["clear"].(bool)
			if _, has := args["durationMs"]; has {
				d := intArg(args, "durationMs", 3000)
				req.DurationMs = &d
			}
			if sc, has := args["scroll"].(bool); has {
				req.Scroll = &sc
			}
			if !req.Clear && req.empty() {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_highlight requires ownerId, name, ref or selector (or clear)", "Call fw_component_tree to find an ownerId.", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			res, err := hub.Highlight(ctx, sid, req)
			if err != nil {
				return hubErr("FW-MCP-HIGHLIGHT", err, ""), nil
			}
			if !res.Highlighted && !res.Cleared {
				return toolErr("FW-MCP-COMPONENT-NOT-FOUND", res.Error, "Call fw_component_tree to list components; pass key (or ownerId) to pick one list row.", false, map[string]any{"candidates": res.Candidates, "ownerId": res.OwnerID}), nil
			}
			return toolOK("", res), nil
		},
	})
}

// attachComponentCaptures fills the screenshot and accessibility subtree when the
// hub owns a managed browser, and otherwise records why they are missing.
func (s *Server) attachComponentCaptures(ctx context.Context, args map[string]any, sid string, hub AgentComponentHub, d *ComponentDetail) {
	wantShot := boolDefault(args, "includeScreenshot", true)
	wantA11y := boolDefault(args, "includeAccessibility", true)
	unavailable := map[string]string{}
	if wantShot {
		switch sh := hub.(type) {
		case ComponentScreenshotHub:
			if d.BoundingBox == nil {
				unavailable["screenshot"] = "component has no layout box"
			} else if png, err := sh.ComponentScreenshot(ctx, sid, *d.BoundingBox); err != nil {
				unavailable["screenshot"] = err.Error()
			} else {
				d.Screenshot = png
			}
		default:
			unavailable["screenshot"] = "requires managed session"
		}
	}
	if wantA11y {
		switch a := hub.(type) {
		case ComponentA11yHub:
			if tree, err := a.ComponentAccessibility(ctx, sid, d.OwnerID); err != nil {
				unavailable["accessibility"] = err.Error()
			} else {
				d.Accessibility = tree
			}
		default:
			unavailable["accessibility"] = "requires managed session"
		}
	}
	if len(unavailable) == 0 {
		d.Unavailable = nil
		return
	}
	d.Unavailable = unavailable
}

func boolDefault(args map[string]any, key string, def bool) bool {
	if v, ok := args[key].(bool); ok {
		return v
	}
	return def
}
