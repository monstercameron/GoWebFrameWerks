package mcpserver

import (
	"context"
	"fmt"
	"strings"
)

// maxStringListArgs bounds the patterns one fw_probes call can enable or disable.
const maxStringListArgs = 16

// Break modes accepted by fw_break_config; they match the devtools package.
var breakModes = map[string]bool{"off": true, "record": true, "pause": true}

// debugErrCode picks the code for a failed debug tool call. The dev client forwards the
// page's own error text, and a devtools error there starts with its canonical code in
// brackets, such as "[FW-DEVTOOLS-BREAK-CONDITION] condition has no value after ==".
// That code is used when it is well formed (FW- then upper-case letters, digits and
// hyphens), so a caller sees the devtools code and not a generic FW-MCP one; any other
// failure keeps the tool's fallback code. The cmd/fw module does not import the root
// module's registry, so the shape is all it can check.
func debugErrCode(err error, fallback string) string {
	msg := err.Error()
	if !strings.HasPrefix(msg, "[FW-") {
		return fallback
	}
	end := strings.IndexByte(msg, ']')
	if end < 0 {
		return fallback
	}
	code := msg[1:end]
	if len(code) <= len("FW-") {
		return fallback
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return fallback
		}
	}
	return code
}

func (s *Server) registerAgentDebugTools() {
	s.registerTool(toolDef{
		Name:        "fw_breaks",
		Description: "List the pause snapshots recorded by devtools.Break in a live fwdev page: label, fields, Go stack of the calling goroutine, owner chain, dev-keyed signals and the last causal events, plus every break point's mode and hit counts. The page keeps running",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"label":     strProp("Only snapshots from this exact break label"),
			"since":     intProp("Only snapshots with seq greater than this cursor"),
			"limit":     intProp("Keep only the newest N snapshots"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_breaks", args)
			}
			hub, ok := s.opts.Runtime.(AgentBreaksHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_breaks", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			label, _ := args["label"].(string)
			req := BreaksRequest{Label: label, Since: uint64Arg(args, "since"), Limit: intArg(args, "limit", 0)}
			rep, err := hub.Breaks(ctx, sid, req)
			if err != nil {
				return toolErr(debugErrCode(err, "FW-MCP-BREAKS"), err.Error(), "Build the app with -tags fwdev (fw dev does) and add devtools.Break calls.", false, nil), nil
			}
			if rep.Breaks == nil {
				rep.Breaks = []BreakSnapshot{}
			}
			if rep.BreakPoints == nil {
				rep.BreakPoints = []BreakPointInfo{}
			}
			return toolOK("", rep), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_break_config",
		Description: "Turn one devtools.Break label off, record or pause in a live page without a rebuild. Optional condition is 'field op literal' (==, !=, <, >, <=, >=) over a field passed to the Break call; hitLimit stops recording after N snapshots. Pause stops Chrome only when DevTools is open",
		// Not Mutates: that flag schedules a source rebuild and page reload after the call
		// (OnMutate), which would wipe the page state this tool configures. The handler
		// asks for the write lease itself.
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"label":     strProp("Break label as written in the devtools.Break call"),
			"mode": map[string]any{
				"type":        "string",
				"enum":        []string{"off", "record", "pause"},
				"description": "off ignores the break, record stores a snapshot and keeps running, pause also runs the debugger statement",
			},
			"condition": strProp("Optional 'field op literal' condition, for example qty > 2 or name == \"ada\"; omit to clear"),
			"hitLimit":  intProp("Optional: stop recording after this many snapshots"),
		}, "label", "mode"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_break_config", args)
			}
			hub, ok := s.opts.Runtime.(AgentBreakConfigHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_break_config", "", false, nil), nil
			}
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			label, _ := args["label"].(string)
			mode, _ := args["mode"].(string)
			condition, _ := args["condition"].(string)
			if strings.TrimSpace(label) == "" {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_break_config requires label", "Pass the label string used in the devtools.Break call.", false, nil), nil
			}
			if !breakModes[mode] {
				return toolErr("FW-MCP-INVALID-PARAMS", fmt.Sprintf("fw_break_config mode %q is not off, record or pause", mode), "Pass mode as off, record or pause.", false, nil), nil
			}
			hitLimit := intArg(args, "hitLimit", 0)
			if hitLimit < 0 {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_break_config hitLimit must not be negative", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			res, err := hub.ConfigureBreak(ctx, sid, BreakConfigRequest{Label: label, Mode: mode, Condition: condition, HitLimit: hitLimit})
			if err != nil {
				return toolErr(debugErrCode(err, "FW-MCP-BREAK-CONFIG"), err.Error(), "Conditions look like 'qty > 2': one field name, one operator, one literal.", false, nil), nil
			}
			if res.BreakPoints == nil {
				res.BreakPoints = []BreakPointInfo{}
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_probes",
		Description: "Read the logpoint records written by devtools.Probe in a live fwdev page. Probes are off until enabled with a label glob such as cart.*; enable, disable and reset need a write lease, reads do not. Pass the returned lastSeq as since to read only new records",
		InputSchema: objSchema(map[string]any{
			"leaseId":    strProp("Active write leaseId (required with enable, disable, disableAll or reset)"),
			"sessionId":  strProp("Browser session ID (optional if 1 active)"),
			"label":      strProp("Only records whose label matches this glob"),
			"since":      intProp("Only records with seq greater than this cursor"),
			"enable":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Label globs to turn on, for example [\"cart.*\"]"},
			"disable":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Label globs to turn off"},
			"disableAll": boolProp("Turn every probe off"),
			"reset":      boolProp("Drop stored records before reading"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_probes", args)
			}
			hub, ok := s.opts.Runtime.(AgentProbesHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_probes", "", false, nil), nil
			}
			label, _ := args["label"].(string)
			disableAll, _ := args["disableAll"].(bool)
			reset, _ := args["reset"].(bool)
			enable, err := stringListArg(args, "enable")
			if err != nil {
				return toolErr("FW-MCP-INVALID-PARAMS", err.Error(), "Pass label globs as a string or an array of strings.", false, nil), nil
			}
			disable, err := stringListArg(args, "disable")
			if err != nil {
				return toolErr("FW-MCP-INVALID-PARAMS", err.Error(), "Pass label globs as a string or an array of strings.", false, nil), nil
			}
			req := ProbesRequest{Label: label, Since: uint64Arg(args, "since"), Enable: enable, Disable: disable, DisableAll: disableAll, Reset: reset}
			if req.Mutates() {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			sid, _ := args["sessionId"].(string)
			rep, err := hub.Probes(ctx, sid, req)
			if err != nil {
				return toolErr(debugErrCode(err, "FW-MCP-PROBES"), err.Error(), "Build the app with -tags fwdev (fw dev does) and add devtools.Probe calls.", false, nil), nil
			}
			if rep.Patterns == nil {
				rep.Patterns = []string{}
			}
			if rep.Records == nil {
				rep.Records = []ProbeRecord{}
			}
			return toolOK("", rep), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_stack",
		Description: "Dump the stacks of every goroutine in a live fwdev page (runtime.Stack, symbolicated with Go function names and file:line): the raw text and parsed frames. Use it to see what a hung page is waiting on",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_stack", args)
			}
			hub, ok := s.opts.Runtime.(AgentStackHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_stack", "", false, nil), nil
			}
			sid, _ := args["sessionId"].(string)
			rep, err := hub.Stack(ctx, sid)
			if err != nil {
				return toolErr(debugErrCode(err, "FW-MCP-STACK"), err.Error(), "Build the app with -tags fwdev (fw dev does).", false, nil), nil
			}
			if rep.Goroutines == nil {
				rep.Goroutines = []GoroutineStack{}
			}
			return toolOK("", rep), nil
		},
	})
}

// uint64Arg reads a non-negative integer argument, returning 0 when absent or invalid.
func uint64Arg(args map[string]any, key string) uint64 {
	if n := intArg(args, key, 0); n > 0 {
		return uint64(n)
	}
	return 0
}

// stringListArg reads a string or an array of strings, dropping blanks and capping the
// list at maxStringListArgs entries.
func stringListArg(args map[string]any, key string) ([]string, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, nil
	}
	var in []any
	switch v := raw.(type) {
	case string:
		in = []any{v}
	case []any:
		in = v
	case []string:
		for _, s := range v {
			in = append(in, s)
		}
	default:
		return nil, fmt.Errorf("%s must be a string or an array of strings", key)
	}
	out := make([]string, 0, len(in))
	for _, item := range in {
		str, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s must hold only strings", key)
		}
		if str = strings.TrimSpace(str); str != "" {
			out = append(out, str)
		}
	}
	if len(out) > maxStringListArgs {
		return nil, fmt.Errorf("%s accepts at most %d patterns", key, maxStringListArgs)
	}
	return out, nil
}
