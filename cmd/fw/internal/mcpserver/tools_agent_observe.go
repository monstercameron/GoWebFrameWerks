package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

func (s *Server) registerAgentObserveTools() {
	s.registerTool(toolDef{
		Name:        "fw_inspect",
		Description: "Inspect live route, reactive owners, signals, scale profile hotspots, memory stats, and app invariants for a connected browser session",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_inspect", args)
			}
			hub, ok := s.opts.Runtime.(AgentInspectHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_inspect", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			snap, err := hub.Inspect(ctx, sid)
			if err != nil {
				return hubErr("FW-MCP-INSPECT", err, ""), nil
			}
			snap.Signals = redactSignals(s.nameSignals(snap.Signals))
			return toolOK("", snap), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_snapshot",
		Description: "Capture a compact accessibility tree with stable ref IDs (stored in window.__FW_REFS__) for subsequent fw_why and fw_drive calls. In a managed browser it is Chrome's accessibility tree (source chrome), with computed names, descriptions and states; in a tab a person opened the page builds it from tags and attributes (source page)",
		InputSchema: objSchema(map[string]any{
			"sessionId":         strProp("Browser session ID (optional if 1 active)"),
			"includeScreenshot": boolProp("Ask for screenshot data; fails with FW-MCP-SCREENSHOT-UNSUPPORTED when the runtime returns none"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_snapshot", args)
			}
			hub, ok := s.opts.Runtime.(AgentSnapshotHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_snapshot", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			includeScreenshot, _ := args["includeScreenshot"].(bool)
			snap, err := hub.Snapshot(ctx, sid, includeScreenshot)
			if err != nil {
				// A coded error such as FW-BROWSER-NOT-MANAGED keeps its own code.
				return browserToolErr("FW-MCP-SNAPSHOT", err), nil
			}
			if includeScreenshot && snap.Screenshot == "" {
				return toolErr("FW-MCP-SCREENSHOT-UNSUPPORTED", "fw_snapshot was asked for includeScreenshot=true but the runtime returned no screenshot", "Call fw_snapshot without includeScreenshot, or use a browser session that captures screenshots.", false, nil), nil
			}
			return toolOK("", snap), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_why",
		Description: "Explain why a DOM element has its current state by combining reactive owner metadata and recent causal events",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"selector":  strProp("CSS selector targeting the element"),
			"ref":       strProp("Stable ref ID from fw_snapshot (e.g., e1)"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_why", args)
			}
			hub, ok := s.opts.Runtime.(AgentWhyHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_why", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			selector, _ := args["selector"].(string)
			ref, _ := args["ref"].(string)
			target := strings.TrimSpace(selector)
			if target == "" && strings.TrimSpace(ref) != "" {
				target = "ref:" + strings.TrimSpace(ref)
			}
			if target == "" {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_why requires selector or ref", "Pass either a CSS selector or a ref ID from fw_snapshot.", false, nil), nil
			}
			exp, err := hub.Why(ctx, sid, target)
			if err != nil {
				return hubErr("FW-MCP-WHY", err, ""), nil
			}
			return toolOK("", exp), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_drive",
		Description: "Execute an ordered sequence of browser actions and assertions against ref IDs or CSS selectors. In a managed browser (fw_browser_open) input goes through the DevTools protocol: events are trusted (isTrusted true), pointer actions are hit tested (a covered target is reported and not sent), and each step reports the element hit, the focus change, console errors and causal events. Actions: click, doubleClick, hover, drag, tap, swipe, wheel, focus, type, clear, key, pressChord, paste, navigate, scroll, assertText, assertVisible, assertNoErrors, waitFor. waitFor blocks until a fw_wait_for condition holds (selectorVisible, textPresent, signalEquals, networkIdle or consoleMatch) and fails the step with FW-TELEMETRY-WAIT-TIMEOUT after timeoutMs (default 5000); put it after an action that updates the page later. A tab a person opened keeps the in-page driver (result trusted:false), which supports click, type, clear, key, navigate, scroll, the asserts and waitFor. Driving the page is not a source change: it needs the write lease but does not rebuild the app",
		// Not Mutates: that flag schedules a source rebuild and hot swap after the call
		// (OnMutate), which reloads the page and loses the state the action just made.
		// The handler requires the write lease itself, like fw_browser_open.
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"actions": map[string]any{
				"type":        "array",
				"description": "Ordered list of drive actions to execute. Fields: type, ref or selector (target), text or value (type, paste, assertText), key (key, pressChord such as Control+K), url (navigate), x and y (viewport point or scroll position), toRef, toSelector, toX, toY or dx and dy (drag end, swipe and wheel distance), steps (drag and swipe path points), perKey (type one key at a time), ime (type through IME composition), append (type without replacing), button (left, right, middle), force (send even if the target is covered). waitFor takes condition plus selector (selectorVisible), text (textPresent), signalKey and value as JSON text (signalEquals), quietMs (networkIdle), level and contains (consoleMatch), and timeoutMs (at most 100000)",
				"items": map[string]any{
					"type": "object",
				},
			},
		}, "actions"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_drive", args)
			}
			hub, ok := s.opts.Runtime.(AgentDriveHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_drive", "", false, nil), nil
			}
			actions, err := decodeDriveActions(args["actions"])
			if err != nil {
				return toolErr("FW-MCP-INVALID-PARAMS", err.Error(), "Pass actions as a non-empty array of action objects with a valid type.", false, nil), nil
			}
			if len(actions) == 0 {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_drive requires at least one action", "Provide one or more actions in the actions array.", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			res, err := hub.Drive(ctx, sid, actions)
			if err != nil {
				return browserToolErr("FW-MCP-DRIVE", err), nil
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_profile",
		Description: "Profile reactive watcher recompute timings and KeyedList.All copy hotspots; read-only unless actions are supplied (which require an active write lease)",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId (required when actions are supplied)"),
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"reset":     boolProp("Reset scale profile counters before profiling"),
			"topN":      intProp("Maximum number of top watchers and list copy entries to return (default 10)"),
			"actions": map[string]any{
				"type":        "array",
				"description": "Optional ordered drive actions to execute while profiling (requires write lease)",
				"items": map[string]any{
					"type": "object",
				},
			},
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_profile", args)
			}
			hub, ok := s.opts.Runtime.(AgentProfileHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_profile", "", false, nil), nil
			}
			var actions []DriveAction
			if rawActions, has := args["actions"]; has && rawActions != nil {
				parsed, err := decodeDriveActions(rawActions)
				if err != nil {
					return toolErr("FW-MCP-INVALID-PARAMS", err.Error(), "Pass actions as an array of action objects with a valid type.", false, nil), nil
				}
				actions = parsed
			}
			if len(actions) > 0 {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			sid, _ := args["sessionId"].(string)
			reset, _ := args["reset"].(bool)
			topN := intArg(args, "topN", 10)
			if topN <= 0 {
				topN = 10
			}
			rep, err := hub.Profile(ctx, sid, ProfileRequest{
				Reset:   reset,
				Actions: actions,
				TopN:    topN,
			})
			if err != nil {
				return hubErr("FW-MCP-PROFILE", err, ""), nil
			}
			if rep.TopWatchers == nil {
				rep.TopWatchers = []RecomputeStat{}
			}
			if rep.TopListCopies == nil {
				rep.TopListCopies = []ListCopyStat{}
			}
			for i := range rep.TopListCopies {
				if rep.TopListCopies[i].Hint == "" {
					rep.TopListCopies[i].Hint = defaultListCopyHint(rep.TopListCopies[i])
				}
			}
			if strings.TrimSpace(rep.Summary) == "" {
				rep.Summary = formatProfileSummary(rep)
			}
			res := toolOK("", rep)
			res.Content = append(res.Content, mcpTextContent{
				Type: "text",
				Text: rep.Summary,
			})
			return res, nil
		},
	})
}

func (s *Server) requireWriteLease(args map[string]any) *rpcError {
	leaseID, _ := args["leaseId"].(string)
	s.mu.Lock()
	stdioLeaseID := s.stdioLease
	s.mu.Unlock()
	if leaseID == "" && stdioLeaseID != "" {
		leaseID = stdioLeaseID
		if _, err, code := s.leases.Renew(leaseID, maxLeaseTTLSec); err != nil && code == CodeLeaseRequired {
			if renewed, acqErr, _ := s.leases.Acquire("stdio", "fw mcp stdio session", maxLeaseTTLSec); acqErr == nil {
				s.mu.Lock()
				s.stdioLease = renewed.LeaseID
				s.mu.Unlock()
				leaseID = renewed.LeaseID
			}
		}
	}
	if code, err := s.leases.Require(leaseID); err != nil {
		return &rpcError{Code: code, Message: err.Error()}
	}
	return nil
}

func decodeDriveActions(raw any) ([]DriveAction, error) {
	if raw == nil {
		return nil, fmt.Errorf("missing actions array")
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid actions payload: %w", err)
	}
	var actions []DriveAction
	if err := json.Unmarshal(b, &actions); err != nil {
		return nil, fmt.Errorf("invalid actions array: %w", err)
	}
	for i, act := range actions {
		if strings.TrimSpace(act.Type) == "" {
			return nil, fmt.Errorf("action[%d] missing type", i)
		}
	}
	return actions, nil
}

func defaultListCopyHint(lc ListCopyStat) string {
	if lc.MaxRows >= 100 {
		return "Replace KeyedList.All() with keyed/windowed iteration or memoize the slice outside hot watchers."
	}
	if lc.Copies >= 5 {
		return "Avoid calling KeyedList.All() repeatedly inside reactive recomputes; cache derived views in a Memo."
	}
	return "Monitor KeyedList.All() copy frequency if list size grows."
}

func formatProfileSummary(rep ProfileReport) string {
	var b strings.Builder
	route := rep.Route
	if route == "" {
		route = "/"
	}
	fmt.Fprintf(&b, "Scale Profile @ %s", route)
	if rep.Reset {
		b.WriteString(" (reset)")
	}
	if len(rep.TopWatchers) == 0 {
		b.WriteString("\nTop watchers: none recorded.")
	} else {
		b.WriteString("\nTop watchers (by maxMs):")
		for i, w := range rep.TopWatchers {
			fmt.Fprintf(&b, "\n  %d. %s — max %.2fms, total %.2fms, runs=%d", i+1, w.Name, w.MaxMs, w.TotalMs, w.Runs)
		}
	}
	if len(rep.TopListCopies) == 0 {
		b.WriteString("\nKeyedList.All copies: none recorded.")
	} else {
		b.WriteString("\nTop KeyedList.All copies:")
		for i, lc := range rep.TopListCopies {
			hint := lc.Hint
			if hint == "" {
				hint = defaultListCopyHint(lc)
			}
			fmt.Fprintf(&b, "\n  %d. %s — copies=%d, maxRows=%d, totalRows=%d (Hint: %s)", i+1, lc.Key, lc.Copies, lc.MaxRows, lc.TotalRows, hint)
		}
	}
	return b.String()
}
