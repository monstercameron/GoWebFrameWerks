package mcpserver

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// maxWaitMs caps fw_wait_for so a wait always ends before the bridge's own request limit.
const maxWaitMs = 100_000

var consoleLevels = []string{"debug", "log", "info", "warn", "error"}

var consoleSources = []string{
	telemetry.SourceGo, telemetry.SourceFramework, telemetry.SourceJS,
	telemetry.SourceCSP, telemetry.SourceAudit, telemetry.SourceNetwork,
}

var waitConditions = []string{
	telemetry.WaitSelectorVisible, telemetry.WaitTextPresent, telemetry.WaitSignalEquals,
	telemetry.WaitNetworkIdle, telemetry.WaitNoPendingResources, telemetry.WaitConsoleMatch,
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// telemetryHub returns the runtime as an AgentTelemetryHub, or the tool error to send.
func (s *Server) telemetryHub(tool string) (AgentTelemetryHub, *mcpToolCallResult) {
	hub, ok := s.opts.Runtime.(AgentTelemetryHub)
	if !ok {
		res := toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support "+tool, "", false, nil)
		return nil, &res
	}
	return hub, nil
}

func (s *Server) registerAgentTelemetryTools() {
	s.registerTool(toolDef{
		Name: "fw_console",
		Description: "Read a session's console: console.* calls, Go output and panics, uncaught errors, unhandled promise rejections, CSP violations, FW-* framework warnings and browser audit issues. " +
			"Each entry has a seq, time, level, source (go, framework, js, csp, audit, network), the FW-* code when the text has one, and a stack whose Go frames use Wasm function names. " +
			"Managed browsers (fw_browser_open) are read through the DevTools protocol and keep capturing even when the page is broken; tabs a person opened are read from the dev client. The result's source says which (cdp or page)",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"level":     map[string]any{"type": "string", "enum": consoleLevels, "description": "Only entries at this severity or worse"},
			"source":    map[string]any{"type": "string", "enum": consoleSources, "description": "Only entries from this source"},
			"since":     intProp("Only entries with seq greater than this cursor (use lastSeq from the previous call)"),
			"limit":     intProp("Keep only the newest N entries"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_console", args)
			}
			hub, fail := s.telemetryHub("fw_console")
			if fail != nil {
				return *fail, nil
			}
			q := telemetry.ConsoleQuery{
				Level:  strings.TrimSpace(strArg(args, "level")),
				Source: strings.TrimSpace(strArg(args, "source")),
				Since:  uint64Arg(args, "since"),
				Limit:  intArg(args, "limit", 0),
			}
			if q.Level != "" && !contains(consoleLevels, q.Level) {
				return toolErr("FW-MCP-INVALID-PARAMS", "level must be one of "+strings.Join(consoleLevels, ", "), "", false, nil), nil
			}
			if q.Source != "" && !contains(consoleSources, q.Source) {
				return toolErr("FW-MCP-INVALID-PARAMS", "source must be one of "+strings.Join(consoleSources, ", "), "", false, nil), nil
			}
			res, err := hub.Console(ctx, strArg(args, "sessionId"), q)
			if err != nil {
				return browserToolErr("FW-MCP-CONSOLE", err), nil
			}
			if res.Entries == nil {
				res.Entries = []telemetry.ConsoleEntry{}
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name: "fw_network",
		Description: "Read a session's fetch and RPC traffic: method, URL path, RPC name for /_fw/rpc calls, status, timing, size and the error code of a failed RPC. " +
			"In managed browsers a WebSocket entry lists its frames (direction, opcode, size, and for gRPC-WS v1 the frame type, stream ID and method); frame payloads need includeBodies and are redacted, and binary payloads appear only when they are JSON. " +
			"Authorization, Cookie and Set-Cookie values, token-like query parameters and secrets in bodies are always redacted. Bodies and headers are left out unless includeBodies or includeHeaders is true (bodies are kept only for failed requests and RPC calls). " +
			"The result's source says whether it came from the DevTools protocol (cdp) or the dev client (page)",
		InputSchema: objSchema(map[string]any{
			"sessionId":      strProp("Browser session ID (optional if 1 active)"),
			"since":          intProp("Only entries with seq greater than this cursor"),
			"filter":         strProp("Keep entries whose URL, RPC name, status or error code contains this text"),
			"failed":         boolProp("Only failed requests and responses with status 400 or more"),
			"limit":          intProp("Keep only the newest N entries"),
			"includeBodies":  boolProp("Include redacted request and response bodies where captured"),
			"includeHeaders": boolProp("Include request and response headers, with secrets redacted"),
			"sinceFrame":     intProp("Only WebSocket frames with seq greater than this cursor (use lastFrameSeq); a socket with new frames is returned even when older than since"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_network", args)
			}
			hub, fail := s.telemetryHub("fw_network")
			if fail != nil {
				return *fail, nil
			}
			q := telemetry.NetworkQuery{
				Since:          uint64Arg(args, "since"),
				Filter:         strings.TrimSpace(strArg(args, "filter")),
				Failed:         boolArg(args, "failed"),
				Limit:          intArg(args, "limit", 0),
				IncludeBodies:  boolArg(args, "includeBodies"),
				IncludeHeaders: boolArg(args, "includeHeaders"),
				SinceFrame:     uint64Arg(args, "sinceFrame"),
			}
			res, err := hub.Network(ctx, strArg(args, "sessionId"), q)
			if err != nil {
				return browserToolErr("FW-MCP-NETWORK", err), nil
			}
			if res.Entries == nil {
				res.Entries = []telemetry.NetworkEntry{}
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name: "fw_wait_for",
		Description: "Block until a condition holds in a live session, instead of sleeping or polling: selectorVisible (selector), textPresent (text), signalEquals (key, value of a dev-keyed signal), " +
			"networkIdle (no request in flight for quietMs, default 500), noPendingResources (no request in flight right now) or consoleMatch (a console entry at level or worse whose text contains contains). " +
			"Returns what matched and how long it took, or FW-TELEMETRY-WAIT-TIMEOUT after timeoutMs (default 10000, at most 100000)",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"condition": map[string]any{"type": "string", "enum": waitConditions, "description": "What to wait for"},
			"selector":  strProp("CSS selector, for selectorVisible"),
			"text":      strProp("Text to find in the page, for textPresent"),
			"key":       strProp("Dev-keyed signal key, for signalEquals"),
			"value":     map[string]any{"description": "Expected signal value (JSON), for signalEquals"},
			"quietMs":   intProp("Silence required for networkIdle (default 500)"),
			"level":     map[string]any{"type": "string", "enum": consoleLevels, "description": "Minimum level for consoleMatch"},
			"contains":  strProp("Text a console entry must contain, for consoleMatch"),
			"source":    map[string]any{"type": "string", "enum": consoleSources, "description": "Only console entries from this source, for consoleMatch"},
			"since":     intProp("For consoleMatch: only entries with seq greater than this (default 0, the whole ring)"),
			"timeoutMs": intProp("Give up after this long (default 10000)"),
		}, "condition"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_wait_for", args)
			}
			hub, fail := s.telemetryHub("fw_wait_for")
			if fail != nil {
				return *fail, nil
			}
			req := telemetry.WaitRequest{
				Condition: strings.TrimSpace(strArg(args, "condition")),
				Selector:  strings.TrimSpace(strArg(args, "selector")),
				Text:      strArg(args, "text"),
				Key:       strings.TrimSpace(strArg(args, "key")),
				Value:     args["value"],
				QuietMs:   intArg(args, "quietMs", 0),
				Level:     strings.TrimSpace(strArg(args, "level")),
				Contains:  strArg(args, "contains"),
				Source:    strings.TrimSpace(strArg(args, "source")),
				Since:     uint64Arg(args, "since"),
				TimeoutMs: intArg(args, "timeoutMs", 0),
			}
			if err := ValidateWait(req); err != nil {
				return browserToolErr(telemetry.CodeWaitInvalid, err), nil
			}
			res, err := hub.WaitFor(ctx, strArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr("FW-MCP-WAIT", err), nil
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name: "fw_screenshot",
		Description: "Capture a PNG of a managed browser's page through the DevTools protocol (base64, no data: prefix). selector crops to that element, fullPage captures beyond the viewport. " +
			"Tabs a person opened cannot be captured: the call fails with FW-BROWSER-NOT-MANAGED, so open the app with fw_browser_open",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Session ID from fw_browser_open (optional if 1 active)"),
			"selector":  strProp("CSS selector of an element to crop to"),
			"fullPage":  boolProp("Capture the whole scrollable page"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_screenshot", args)
			}
			hub, fail := s.telemetryHub("fw_screenshot")
			if fail != nil {
				return *fail, nil
			}
			req := telemetry.ScreenshotRequest{Selector: strings.TrimSpace(strArg(args, "selector")), FullPage: boolArg(args, "fullPage")}
			res, err := hub.Screenshot(ctx, strArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr("FW-MCP-SCREENSHOT", err), nil
			}
			return toolOK("", res), nil
		},
	})
}

// ValidateWait checks a fw_wait_for request and reports what is missing, with
// the canonical telemetry code.
func ValidateWait(req telemetry.WaitRequest) error {
	bad := func(msg string) error { return &telemetry.Error{Code: telemetry.CodeWaitInvalid, Message: msg} }
	if !contains(waitConditions, req.Condition) {
		return bad("condition must be one of " + strings.Join(waitConditions, ", "))
	}
	switch req.Condition {
	case telemetry.WaitSelectorVisible:
		if req.Selector == "" {
			return bad("selectorVisible needs selector")
		}
	case telemetry.WaitTextPresent:
		if req.Text == "" {
			return bad("textPresent needs text")
		}
	case telemetry.WaitSignalEquals:
		if req.Key == "" {
			return bad("signalEquals needs key")
		}
	case telemetry.WaitConsoleMatch:
		if req.Level == "" && req.Contains == "" && req.Source == "" {
			return bad("consoleMatch needs level, contains or source")
		}
	}
	if req.Level != "" && !contains(consoleLevels, req.Level) {
		return bad("level must be one of " + strings.Join(consoleLevels, ", "))
	}
	if req.Source != "" && !contains(consoleSources, req.Source) {
		return bad("source must be one of " + strings.Join(consoleSources, ", "))
	}
	if req.TimeoutMs < 0 || req.QuietMs < 0 {
		return bad("timeoutMs and quietMs must not be negative")
	}
	if req.TimeoutMs > maxWaitMs {
		return bad("timeoutMs must be at most 100000")
	}
	return nil
}
