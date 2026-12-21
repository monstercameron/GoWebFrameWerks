package mcpserver

import (
	"context"
	"errors"
	"strings"
)

// BrowserViewport is the emulated window size of a managed browser, in CSS pixels.
type BrowserViewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// BrowserOpenRequest configures fw_browser_open.
type BrowserOpenRequest struct {
	// URL is a path on the dev server ("/about") or an absolute URL on the dev
	// server's own origin. Empty means "/".
	URL           string           `json:"url,omitempty"`
	Viewport      *BrowserViewport `json:"viewport,omitempty"`
	Locale        string           `json:"locale,omitempty"`
	ColorScheme   string           `json:"colorScheme,omitempty"`
	ReducedMotion bool             `json:"reducedMotion,omitempty"`
	// TimeoutMs bounds waiting for the page to connect to the agent hub (default 30000).
	TimeoutMs int `json:"timeoutMs,omitempty"`
	// SameContext is the session of a managed browser; the new page opens as a
	// second tab of that browser, sharing its cookies and storage.
	SameContext string `json:"sameContext,omitempty"`
}

// BrowserInfo describes one headless browser the dev server owns.
type BrowserInfo struct {
	// SessionID is the agent-hub session of the browser's page: pass it as
	// sessionId to fw_inspect, fw_snapshot, fw_drive and the other live tools.
	SessionID string           `json:"sessionId"`
	BrowserID string           `json:"browserId"`
	PID       int              `json:"pid"`
	URL       string           `json:"url"`
	Mode      string           `json:"mode"`
	Product   string           `json:"product,omitempty"`
	StartedAt string           `json:"startedAt"`
	Viewport  *BrowserViewport `json:"viewport,omitempty"`
	// SameContext is the session whose browser this tab shares; closing that
	// session closes this tab too.
	SameContext string `json:"sameContext,omitempty"`
}

// Starting and stopping a browser needs the write lease like any other tool
// that changes the dev session, but it is checked in the handler instead of
// flagging the tool Mutates: a Mutates tool makes the dev server rebuild the
// app afterwards, which would reload the very page the browser just opened.

// BrowserHub is the optional capability interface on RuntimeHub for the
// fw_browser_* tools. The dev server's hub and the stdio bridge implement it.
type BrowserHub interface {
	OpenBrowser(ctx context.Context, req BrowserOpenRequest) (BrowserInfo, error)
	CloseBrowser(ctx context.Context, sessionID string) error
	ListBrowsers(ctx context.Context) ([]BrowserInfo, error)
}

// browserToolErr turns err into a tool failure, keeping a canonical FW code
// the error carries (structurally, through FWCode) and using fallback otherwise.
func browserToolErr(fallback string, err error) mcpToolCallResult {
	var remote *RemoteToolError
	if errors.As(err, &remote) {
		return hubErr(fallback, err, "")
	}
	code := fallback
	var coded interface{ FWCode() string }
	if errors.As(err, &coded) && coded.FWCode() != "" {
		code = coded.FWCode()
	}
	return toolErr(code, err.Error(), "", false, nil)
}

func (s *Server) registerBrowserTools() {
	s.registerTool(toolDef{
		Name:        "fw_browser_open",
		Description: "Start a headless Chrome or Edge owned by the dev server, open the app in it and return its sessionId once the page has connected to the agent hub. Use that sessionId with fw_inspect, fw_snapshot (includeScreenshot works here), fw_drive and the other live tools, and close it with fw_browser_close. sameContext opens a second tab in an open managed browser for cross-tab tests (same cookies and storage); closing the first session closes its tabs too. Use a http://localhost:<port>/ url for passkeys, which refuse IP addresses",
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId"),
			"url":     strProp("Path on the dev server such as /about, or an absolute URL on the dev server origin (default /)"),
			"viewport": map[string]any{
				"type":        "object",
				"description": "Emulated viewport in CSS pixels",
				"properties": map[string]any{
					"width":  intProp("Viewport width"),
					"height": intProp("Viewport height"),
				},
			},
			"locale":        strProp("BCP 47 locale to emulate, for example de-DE"),
			"colorScheme":   map[string]any{"type": "string", "enum": []string{"light", "dark"}, "description": "Emulated prefers-color-scheme"},
			"reducedMotion": boolProp("Emulate prefers-reduced-motion: reduce"),
			"timeoutMs":     intProp("How long to wait for the page to connect (default 30000)"),
			"sameContext":   strProp("Session ID of a managed browser to open a second tab in"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_browser_open", args)
			}
			hub, ok := s.opts.Runtime.(BrowserHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_browser_open", "", false, nil), nil
			}
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			req := BrowserOpenRequest{
				ColorScheme:   strings.TrimSpace(strArg(args, "colorScheme")),
				Locale:        strings.TrimSpace(strArg(args, "locale")),
				URL:           strings.TrimSpace(strArg(args, "url")),
				TimeoutMs:     intArg(args, "timeoutMs", 0),
				ReducedMotion: boolArg(args, "reducedMotion"),
				SameContext:   strings.TrimSpace(strArg(args, "sameContext")),
			}
			if req.ColorScheme != "" && req.ColorScheme != "light" && req.ColorScheme != "dark" {
				return toolErr("FW-MCP-INVALID-PARAMS", "colorScheme must be light or dark", "", false, nil), nil
			}
			if vp, ok := args["viewport"].(map[string]any); ok {
				w, h := intArg(vp, "width", 0), intArg(vp, "height", 0)
				if w < 0 || h < 0 || (w > 0) != (h > 0) {
					return toolErr("FW-MCP-INVALID-PARAMS", "viewport needs a positive width and height", "", false, nil), nil
				}
				if w > 0 {
					req.Viewport = &BrowserViewport{Width: w, Height: h}
				}
			}
			info, err := hub.OpenBrowser(ctx, req)
			if err != nil {
				return browserToolErr("FW-BROWSER-LAUNCH", err), nil
			}
			return toolOK("", info), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_browser_close",
		Description: "Stop a headless browser the dev server owns (by the sessionId fw_browser_open returned) and delete its profile",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Session ID from fw_browser_open or fw_browser_list"),
		}, "sessionId"),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_browser_close", args)
			}
			hub, ok := s.opts.Runtime.(BrowserHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_browser_close", "", false, nil), nil
			}
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			sid := strings.TrimSpace(strArg(args, "sessionId"))
			if sid == "" {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_browser_close requires sessionId", "List sessions with fw_browser_list.", false, nil), nil
			}
			if err := hub.CloseBrowser(ctx, sid); err != nil {
				return browserToolErr("FW-BROWSER-UNKNOWN", err), nil
			}
			return toolOK("", map[string]any{"closed": true, "sessionId": sid}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_browser_list",
		Description: "List the headless browsers this dev server owns, with their agent-hub sessionIds",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_browser_list", args)
			}
			hub, ok := s.opts.Runtime.(BrowserHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_browser_list", "", false, nil), nil
			}
			list, err := hub.ListBrowsers(ctx)
			if err != nil {
				return browserToolErr("FW-BROWSER-LAUNCH", err), nil
			}
			if list == nil {
				list = []BrowserInfo{}
			}
			return toolOK("", map[string]any{"browsers": list}), nil
		},
	})
}

func boolArg(args map[string]any, key string) bool {
	b, _ := args[key].(bool)
	return b
}
