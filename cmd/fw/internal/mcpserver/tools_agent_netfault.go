package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
)

// faultRequestFromArgs decodes and validates the fw_net_fault arguments.
// Unknown rule fields are refused, so a misspelled fault is not silently dropped.
func faultRequestFromArgs(args map[string]any) (netfault.Request, error) {
	in := map[string]any{}
	for _, key := range []string{"rules", "clear", "closeSockets"} {
		if v, ok := args[key]; ok {
			in[key] = v
		}
	}
	bad := func(err error) (netfault.Request, error) {
		return netfault.Request{}, &netfault.Error{Code: netfault.CodeInvalid, Message: "invalid fault request: " + err.Error()}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return bad(err)
	}
	var req netfault.Request
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return bad(err)
	}
	return req, netfault.Validate(req)
}

func (s *Server) registerNetFaultTools() {
	s.registerTool(toolDef{
		Name: "fw_net_fault",
		Description: "Make a managed browser's requests misbehave. rules replace the rules in force; each matches url (substring, or glob with *) and/or rpc (procedure name of /_fw/rpc/<name>) and does one of status (with optional body and headers, answered without reaching the server), abort (network error), hang (until the page cancels it or clear) or only delayMs; once or times limit how often. " +
			"Give an RPC a typed error with a body like {\"code\":\"FW-RPC-CSRF\",\"message\":\"...\"}, or a binary codec's output with bodyBase64. clear removes all rules and releases held requests. closeSockets closes open WebSockets with a code, the socket of a gRPC-WS method, or the ones matching url. " +
			"With no argument it reports the rules, their hit counts and whether the page is offline. Faults end with the browser session. Batched RPC calls (/_rpc/batch) and WebSocket frames cannot be faulted. " +
			"Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId (needed to change anything)"),
			"sessionId": strProp("Session ID from fw_browser_open (optional if 1 active)"),
			"rules": map[string]any{
				"type":        "array",
				"description": "Fault rules, first match wins",
				"items": objSchema(map[string]any{
					"url":        strProp("Substring of the request URL, or a glob with *"),
					"rpc":        strProp("RPC procedure name"),
					"status":     intProp("Answer with this HTTP status (200-599)"),
					"body":       map[string]any{"description": "Response body: a string as is, anything else as JSON"},
					"bodyBase64": strProp("Response body as exact bytes, base64: encode the value with the app's codec for a binary procedure (instead of body)"),
					"headers":    map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Response headers"},
					"delayMs":    intProp("Hold the request this long (at most 60000)"),
					"abort":      boolProp("Fail with a network error"),
					"hang":       boolProp("Never answer"),
					"once":       boolProp("Apply to one request"),
					"times":      intProp("Apply to this many requests"),
				}),
			},
			"clear": boolProp("Remove every rule first and release held requests"),
			"closeSockets": objSchema(map[string]any{
				"url":    strProp("Close sockets whose URL matches (default all the app's sockets)"),
				"method": strProp("Close the socket that carried a gRPC-WS call of this method, e.g. /pkg.Service/Call (instead of url)"),
				"code":   intProp("Close code: 1000 (default) or 3000-4999"),
				"reason": strProp("Close reason"),
			}),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_net_fault", args)
			}
			hub, ok := s.opts.Runtime.(AgentFaultHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_net_fault", "", false, nil), nil
			}
			req, err := faultRequestFromArgs(args)
			if err != nil {
				return browserToolErr(netfault.CodeInvalid, err), nil
			}
			if req.Changes() {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
			}
			st, err := hub.NetFault(ctx, strArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr("FW-MCP-NETFAULT", err), nil
			}
			return toolOK("", st), nil
		},
	})

	s.registerTool(toolDef{
		Name: "fw_offline",
		Description: "Take a managed browser offline or back online through the DevTools protocol: new requests fail, navigator.onLine changes and the page gets offline and online events. " +
			"Requests and sockets already open may stay open; close sockets with fw_net_fault closeSockets. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Session ID from fw_browser_open (optional if 1 active)"),
			"offline":   boolProp("true to go offline, false to come back"),
		}, "offline"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_offline", args)
			}
			hub, ok := s.opts.Runtime.(AgentFaultHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_offline", "", false, nil), nil
			}
			offline, given := args["offline"].(bool)
			if !given {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_offline requires offline true or false", "", false, nil), nil
			}
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			st, err := hub.SetOffline(ctx, strArg(args, "sessionId"), offline)
			if err != nil {
				return browserToolErr("FW-MCP-NETFAULT", err), nil
			}
			return toolOK("", st), nil
		},
	})
}
