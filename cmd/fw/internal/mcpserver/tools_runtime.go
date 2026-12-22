package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"
)

func (s *Server) registerRuntimeTools() {
	s.registerTool(toolDef{
		Name:        "fw_session_list",
		Description: "List active browser sessions connected to AgentHub",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(ctx context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_session_list", map[string]any{})
			}
			sessions := s.opts.Runtime.Sessions()
			if sessions == nil {
				sessions = []SessionInfo{}
			}
			return toolOK("", map[string]any{"sessions": sessions}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_signal_list",
		Description: "List registered reactive signals for a browser session",
		InputSchema: objSchema(map[string]any{"sessionId": strProp("Browser session ID (optional if 1 active)")}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sid, _ := args["sessionId"].(string)
			sigs, rpcErr := s.runtimeSignals(ctx, sid)
			if rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			signals := redactSignals(sigs)
			if signals == nil {
				signals = []SignalSnapshot{}
			}
			data := map[string]any{"signals": signals}
			if len(signals) == 0 {
				data["hint"] = signalListEmptyHint
			}
			return toolOK("", data), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_signal_get",
		Description: "Get a specific signal value from a browser session",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID"),
			"key":       strProp("Signal key"),
		}, "key"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_signal_get", args)
			}
			sid, _ := args["sessionId"].(string)
			key, _ := args["key"].(string)
			sig, err := s.opts.Runtime.GetSignal(sid, runtimeSignalKey(key))
			if err != nil {
				return hubErr("FW-MCP-SIGNAL", err, ""), nil
			}
			return toolOK("", redactSignal(s.nameSignals([]SignalSnapshot{sig})[0])), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_signal_set",
		Description: "Update a dev-keyed signal value in a connected browser session",
		// Not Mutates: that flag schedules a source rebuild and hot swap after the
		// call (OnMutate), which would reload the page this tool just changed. The
		// handler requires the write lease itself.
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Browser session ID"),
			"key":       strProp("Signal key"),
			"value":     map[string]any{"description": "New JSON value"},
		}, "key", "value"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_signal_set", args)
			}
			sid, _ := args["sessionId"].(string)
			key, _ := args["key"].(string)
			sig, err := s.opts.Runtime.SetSignal(ctx, sid, runtimeSignalKey(key), args["value"])
			if err != nil {
				return hubErr("FW-MCP-SIGNAL", err, ""), nil
			}
			return toolOK("", redactSignal(s.nameSignals([]SignalSnapshot{sig})[0])), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_owner_tree",
		Description: "Inspect the reactive rx.Owner hierarchy of a browser session",
		InputSchema: objSchema(map[string]any{"sessionId": strProp("Browser session ID")}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sid, _ := args["sessionId"].(string)
			tree, rpcErr := s.runtimeOwners(ctx, sid)
			if rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			return toolOK("", tree), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_navigate",
		Description: "Navigate a connected browser session to a URL path",
		// Not Mutates, like fw_signal_set: the handler requires the write lease.
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Browser session ID"),
			"url":       strProp("Target URL or path"),
		}, "url"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_navigate", args)
			}
			sid, _ := args["sessionId"].(string)
			u, _ := args["url"].(string)
			if err := s.opts.Runtime.Navigate(ctx, sid, u); err != nil {
				return hubErr("FW-MCP-NAVIGATE", err, ""), nil
			}
			return toolOK("", map[string]any{"navigated": u}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_reload",
		Description: "Trigger a hot-swap or hard reload on a connected browser session",
		// Not Mutates, like fw_signal_set: the handler requires the write lease.
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Browser session ID"),
			"hard":      boolProp("Force full location.reload()"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_reload", args)
			}
			sid, _ := args["sessionId"].(string)
			hard, _ := args["hard"].(bool)
			if err := s.opts.Runtime.Reload(ctx, sid, hard); err != nil {
				return hubErr("FW-MCP-RELOAD", err, ""), nil
			}
			return toolOK("", map[string]any{"reloaded": true, "hard": hard}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_trace_causal",
		Description: "Read the 16-entry reactive causal ring buffer for a browser session",
		InputSchema: objSchema(map[string]any{"sessionId": strProp("Browser session ID")}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_trace_causal", args)
			}
			sid, _ := args["sessionId"].(string)
			events, err := s.opts.Runtime.CausalTrace(sid)
			if err != nil {
				return hubErr("FW-MCP-TRACE", err, ""), nil
			}
			return toolOK("", map[string]any{"events": events}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_crash_report",
		Description: "Read the latest symbolicated crash report for a browser session",
		InputSchema: objSchema(map[string]any{"sessionId": strProp("Browser session ID")}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_crash_report", args)
			}
			sid, _ := args["sessionId"].(string)
			rep, err := s.opts.Runtime.CrashReport(sid)
			if err != nil {
				return hubErr("FW-MCP-CRASH", err, ""), nil
			}
			// The app server's output says whether the crash was on the server side (#161).
			return toolOK("", map[string]any{"crash": rep, "server": s.serverOutput(ctx, serverLogDefaultLines)}), nil
		},
	})
}

func (s *Server) runtimeStatus(ctx context.Context) (RuntimeStatus, *rpcError) {
	if s.opts.Runtime != nil {
		return s.opts.Runtime.Status(), nil
	}
	return RuntimeStatus{}, &rpcError{Code: CodeDevServerOffline, Message: "dev server is offline (start `fw dev`)"}
}

func (s *Server) runtimeSignals(ctx context.Context, sessionID string) ([]SignalSnapshot, *rpcError) {
	if s.opts.Runtime == nil {
		return nil, &rpcError{Code: CodeDevServerOffline, Message: "dev server is offline (start `fw dev`)"}
	}
	sigs, err := s.opts.Runtime.Signals(sessionID)
	if err != nil {
		return nil, &rpcError{Code: CodeInvalidParams, Message: err.Error()}
	}
	return s.nameSignals(sigs), nil
}

func (s *Server) runtimeOwners(ctx context.Context, sessionID string) (OwnerNode, *rpcError) {
	if s.opts.Runtime == nil {
		return OwnerNode{}, &rpcError{Code: CodeDevServerOffline, Message: "dev server is offline (start `fw dev`)"}
	}
	tree, err := s.opts.Runtime.OwnerTree(sessionID)
	if err != nil {
		return OwnerNode{}, &rpcError{Code: CodeInvalidParams, Message: err.Error()}
	}
	return tree, nil
}

func (s *Server) forwardRuntimeTool(ctx context.Context, name string, args map[string]any) (mcpToolCallResult, *rpcError) {
	disc, err := DiscoverDevFile(s.opts.ProjectDir)
	if err != nil {
		return mcpToolCallResult{}, &rpcError{Code: CodeDevServerOffline, Message: err.Error()}
	}

	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.MCPURL, bytes.NewReader(reqBody))
	if err != nil {
		return mcpToolCallResult{}, &rpcError{Code: CodeDevServerOffline, Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+disc.MCPToken)

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return mcpToolCallResult{}, &rpcError{Code: CodeDevServerOffline, Message: "dev server unreachable: " + err.Error()}
	}
	defer resp.Body.Close()

	var rpcResp struct {
		Result *mcpToolCallResult `json:"result"`
		Error  *rpcError          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return mcpToolCallResult{}, &rpcError{Code: CodeInternalError, Message: err.Error()}
	}
	if rpcResp.Error != nil {
		return mcpToolCallResult{}, rpcResp.Error
	}
	if rpcResp.Result == nil {
		return toolOK("", map[string]any{}), nil
	}
	return *rpcResp.Result, nil
}

// signalListEmptyHint explains an empty fw_signal_list. A dev build names every
// signal, so an empty list means a release build or a page with no signals.
const signalListEmptyHint = "fw_signal_list lists the signals of a dev build (-tags fwdev). Each signal without a DevKey is named from its source location (auto: true, for example ui/app.go:16, followed by the variable name when the source gives one: ui/app.go:16 open); add DevKey to choose a name. Signals of a release build are not listed, so an empty list means a release build or a page with no signals."
