package mcpserver

import (
	"context"
	"maps"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

// maxRecordMs bounds one recording.
const maxRecordMs = 60_000

// recordOptionsFromArgs decodes and validates the arguments fw_trace and
// fw_cpu_profile share.
func recordOptionsFromArgs(args map[string]any) (RecordOptions, error) {
	o := RecordOptions{DurationMs: intArg(args, "durationMs", 0), Network: strings.TrimSpace(strArg(args, "network"))}
	o.CPUThrottle, _ = args["cpuThrottle"].(float64)
	if raw, has := args["actions"]; has && raw != nil {
		actions, err := decodeDriveActions(raw)
		if err != nil {
			return o, err
		}
		o.Actions = actions
	}
	if o.DurationMs < 0 || o.DurationMs > maxRecordMs {
		return o, &perf.Error{Code: perf.CodeRecord, Message: "durationMs must be between 0 and 60000"}
	}
	return o, perf.ValidateThrottle(o.CPUThrottle, o.Network)
}

// recordSchema is the input schema fw_trace and fw_cpu_profile share, plus extra.
func recordSchema(extra map[string]any) map[string]any {
	props := map[string]any{
		"leaseId":   strProp("Active write leaseId (needed with actions or throttling)"),
		"sessionId": strProp("Session ID from fw_browser_open (optional if 1 active)"),
		"actions": map[string]any{
			"type":        "array",
			"description": "fw_drive actions to run while recording",
			"items":       map[string]any{"type": "object"},
		},
		"durationMs":  intProp("Record at least this long, at most 60000 (default: until the actions end, or 3000 without actions)"),
		"cpuThrottle": map[string]any{"type": "number", "description": "Slow the CPU by this factor, 1 to 100, while recording; the fw_emulate rate comes back afterwards"},
		"network":     map[string]any{"type": "string", "enum": []string{cdp.NetworkOnline, cdp.NetworkOffline, cdp.NetworkSlow3G, cdp.NetworkFast3G, cdp.NetworkSlow4G, cdp.NetworkFast4G}, "description": "Network conditions while recording; the fw_emulate and fw_offline settings come back afterwards"},
	}
	maps.Copy(props, extra)
	return objSchema(props)
}

// perfHandler wraps the parts every performance tool shares: forwarding, the
// capability check and, for a recording that changes the page, the write lease.
func (s *Server) perfHandler(name string, run func(context.Context, AgentPerfHub, map[string]any) (mcpToolCallResult, *rpcError)) func(context.Context, map[string]any) (mcpToolCallResult, *rpcError) {
	return func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
		if s.opts.Runtime == nil {
			return s.forwardRuntimeTool(ctx, name, args)
		}
		hub, ok := s.opts.Runtime.(AgentPerfHub)
		if !ok {
			return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support "+name, "", false, nil), nil
		}
		return run(ctx, hub, args)
	}
}

func (s *Server) registerPerfTools() {
	s.registerWasmDebugTool()

	s.registerTool(toolDef{
		Name: "fw_trace",
		Description: "Record a Chrome performance trace in a managed browser while running optional fw_drive actions. Writes the full trace to .fw/traces/ (opens in Chrome's Performance panel) and returns long animation frames and long tasks with the reactive flush or event handler inside them, layout, style recalculation, paint, layout shifts, GC and the GoWebFrameWerks track spans. " +
			"For the Go function behind a slow span use fw_cpu_profile. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: recordSchema(map[string]any{
			"categories": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Trace categories instead of the default set"},
		}),
		Handler: s.perfHandler("fw_trace", func(ctx context.Context, hub AgentPerfHub, args map[string]any) (mcpToolCallResult, *rpcError) {
			opts, err := recordOptionsFromArgs(args)
			if err != nil {
				return browserToolErr("FW-MCP-INVALID-PARAMS", err), nil
			}
			req := TraceRequest{RecordOptions: opts}
			if list, ok := args["categories"].([]any); ok {
				for _, v := range list {
					if c, ok := v.(string); ok && c != "" {
						req.Categories = append(req.Categories, c)
					}
				}
			}
			if opts.Changes() {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			rep, err := hub.Trace(ctx, strArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr(perf.CodeRecord, err), nil
			}
			return toolOK("", rep), nil
		}),
	})

	s.registerTool(toolDef{
		Name: "fw_cpu_profile",
		Description: "Sample the CPU of a managed browser while running optional fw_drive actions. Writes a pprof file to .fw/profiles/ (open it with go tool pprof) and returns the top functions by self time and the application's own functions by total time, with Go names for WebAssembly frames. " +
			"This is the CPU view; fw_profile reports reactive watcher timings. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: recordSchema(map[string]any{
			"topN": intProp("Maximum functions per list (default 10)"),
		}),
		Handler: s.perfHandler("fw_cpu_profile", func(ctx context.Context, hub AgentPerfHub, args map[string]any) (mcpToolCallResult, *rpcError) {
			opts, err := recordOptionsFromArgs(args)
			if err != nil {
				return browserToolErr("FW-MCP-INVALID-PARAMS", err), nil
			}
			if opts.Changes() {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			rep, err := hub.CPUProfile(ctx, strArg(args, "sessionId"), CPUProfileRequest{RecordOptions: opts, TopN: intArg(args, "topN", 10)})
			if err != nil {
				return browserToolErr(perf.CodeRecord, err), nil
			}
			return toolOK("", rep), nil
		}),
	})

	s.registerTool(toolDef{
		Name:        "fw_metrics",
		Description: "Read a managed browser's Web Vitals (LCP, FCP, TTFB, CLS, and INP once trusted input such as fw_drive has interacted with the page) and Performance.getMetrics (heap, DOM nodes, listeners, layout, style and script time). Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Session ID from fw_browser_open (optional if 1 active)"),
		}),
		Handler: s.perfHandler("fw_metrics", func(ctx context.Context, hub AgentPerfHub, args map[string]any) (mcpToolCallResult, *rpcError) {
			m, err := hub.Metrics(ctx, strArg(args, "sessionId"))
			if err != nil {
				return browserToolErr(perf.CodeRecord, err), nil
			}
			return toolOK("", m), nil
		}),
	})
}
