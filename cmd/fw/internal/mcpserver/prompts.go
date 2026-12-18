package mcpserver

import "fmt"

type mcpPromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required,omitempty"`
}

type mcpPrompt struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Arguments   []mcpPromptArg `json:"arguments,omitempty"`
}

func listPrompts() []mcpPrompt {
	return []mcpPrompt{
		{
			Name:        "fw/scaffold-page",
			Description: "Scaffold a new GoWebFrameWerks routed page using h.*, rx.*, and css.Style",
			Arguments: []mcpPromptArg{
				{Name: "route", Description: "URL path pattern (e.g. /users/{id})", Required: true},
				{Name: "component", Description: "Exported Go component name", Required: true},
			},
		},
		{
			Name:        "fw/add-rpc-endpoint",
			Description: "Add a typed rpc.Query or rpc.Action contract and server handler",
			Arguments: []mcpPromptArg{
				{Name: "name", Description: "RPC endpoint name", Required: true},
				{Name: "kind", Description: "query, action, or stream", Required: false},
			},
		},
		{
			Name:        "fw/diagnose-error",
			Description: "Analyze a GoWebFrameWerks build or runtime diagnostic (FW-*) and propose a minimal fix",
			Arguments: []mcpPromptArg{
				{Name: "code", Description: "Canonical FW-* error code", Required: false},
			},
		},
		{
			Name:        "fw/audit-wasm-size",
			Description: "Audit client Wasm bundle size, heavy imports, and TinyGo compatibility",
		},
		{
			Name:        "fw/write-hydration-test",
			Description: "Write a testkit SSR + hydration round-trip test verifying zero mismatches and zero leaks",
			Arguments: []mcpPromptArg{
				{Name: "component", Description: "Component function name to test", Required: true},
			},
		},
	}
}

func getPrompt(name string, args map[string]string) (any, *rpcError) {
	var desc, text string
	switch name {
	case "fw/scaffold-page":
		route := args["route"]
		if route == "" {
			route = "/page"
		}
		comp := args["component"]
		if comp == "" {
			comp = "Page"
		}
		desc = "Scaffold a GoWebFrameWerks page"
		text = fmt.Sprintf("Create component %s for route %s using pure-Go h.*, rx.*, and css.Style, then register it with fw_route_create (use dryRun: true first).", comp, route)

	case "fw/add-rpc-endpoint":
		ep := args["name"]
		if ep == "" {
			ep = "getData"
		}
		kind := args["kind"]
		if kind == "" {
			kind = "Query"
		}
		desc = "Add a typed RPC endpoint"
		text = fmt.Sprintf("Add typed rpc.%s endpoint %q using fw_rpc_create (with dryRun: true first), keeping shared contract and cmd/server handler in sync.", kind, ep)

	case "fw/diagnose-error":
		code := args["code"]
		desc = "Diagnose GoWebFrameWerks error"
		text = fmt.Sprintf("Inspect fw://status and fw_crash_report / fw_build_report for %s, check docs/error-codes.md, and propose the minimal fix.", code)

	case "fw/audit-wasm-size":
		desc = "Audit client Wasm bundle size"
		text = "Run fw_size_analyze and fw_vet to check raw/brotli budgets and banned client Wasm imports (reflect, net/http, fmt, regexp)."

	case "fw/write-hydration-test":
		comp := args["component"]
		if comp == "" {
			comp = "App"
		}
		desc = "Write SSR + hydration test"
		text = fmt.Sprintf("Write a Go test using testkit to render %s via SSR, hydrate, and assert zero hydration mismatches and zero goroutine/owner leaks.", comp)

	default:
		return nil, &rpcError{Code: CodeInvalidParams, Message: fmt.Sprintf("unknown prompt %q", name)}
	}

	return map[string]any{
		"description": desc,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": map[string]any{
					"type": "text",
					"text": text,
				},
			},
		},
	}, nil
}
