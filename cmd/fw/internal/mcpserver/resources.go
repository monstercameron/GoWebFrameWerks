package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

func (s *Server) listResources() []mcpResource {
	return []mcpResource{
		{URI: "fw://config", Name: "Project Config", Description: "Resolved fw.json configuration", MimeType: "application/json"},
		{URI: "fw://features", Name: "Feature Flags", Description: "Runtime and build feature configuration", MimeType: "application/json"},
		{URI: "fw://routes", Name: "Routes", Description: "Discovered router routes from AST", MimeType: "application/json"},
		{URI: "fw://rpcs", Name: "RPC Endpoints", Description: "Discovered rpc.Query/Action/Stream endpoints", MimeType: "application/json"},
		{URI: "fw://styles", Name: "Theme Tokens", Description: "Theme and CSS token definitions", MimeType: "application/json"},
		{URI: "fw://status", Name: "Dev Server Status", Description: "Live dev server, build, and session status", MimeType: "application/json"},
		{URI: "fw://sessions/{id}/signals", Name: "Session Signals", Description: "Live signal snapshots for a browser session", MimeType: "application/json"},
		{URI: "fw://sessions/{id}/owners", Name: "Session Owner Tree", Description: "Reactive rx.Owner hierarchy for a browser session", MimeType: "application/json"},
	}
}

func (s *Server) readResource(ctx context.Context, uri string) (any, *rpcError) {
	var payload any
	switch {
	case uri == "fw://config":
		cfg, rev, err := s.currentConfig()
		if err != nil {
			return nil, &rpcError{Code: CodeInternalError, Message: err.Error()}
		}
		payload = map[string]any{"revision": rev, "config": cfg}

	case uri == "fw://features":
		cfg, rev, err := s.currentConfig()
		if err != nil {
			return nil, &rpcError{Code: CodeInternalError, Message: err.Error()}
		}
		payload = map[string]any{"revision": rev, "features": cfg.Features}

	case uri == "fw://routes":
		routes, _, err := s.scanRoutes()
		if err != nil {
			return nil, &rpcError{Code: CodeInternalError, Message: err.Error()}
		}
		payload = map[string]any{"routes": routes}

	case uri == "fw://rpcs":
		rpcs, err := s.scanRPCs()
		if err != nil {
			return nil, &rpcError{Code: CodeInternalError, Message: err.Error()}
		}
		payload = map[string]any{"rpcs": rpcs}

	case uri == "fw://styles":
		tokens, err := s.scanThemeTokens()
		if err != nil {
			return nil, &rpcError{Code: CodeInternalError, Message: err.Error()}
		}
		payload = map[string]any{"tokens": tokens}

	case uri == "fw://status":
		st, rpcErr := s.runtimeStatus(ctx)
		if rpcErr != nil {
			return nil, rpcErr
		}
		payload = st

	case strings.HasPrefix(uri, "fw://sessions/") && strings.HasSuffix(uri, "/signals"):
		sid := strings.TrimSuffix(strings.TrimPrefix(uri, "fw://sessions/"), "/signals")
		sigs, rpcErr := s.runtimeSignals(ctx, sid)
		if rpcErr != nil {
			return nil, rpcErr
		}
		payload = map[string]any{"sessionId": sid, "signals": sigs}

	case strings.HasPrefix(uri, "fw://sessions/") && strings.HasSuffix(uri, "/owners"):
		sid := strings.TrimSuffix(strings.TrimPrefix(uri, "fw://sessions/"), "/owners")
		tree, rpcErr := s.runtimeOwners(ctx, sid)
		if rpcErr != nil {
			return nil, rpcErr
		}
		payload = map[string]any{"sessionId": sid, "owners": tree}

	default:
		return nil, &rpcError{Code: CodeInvalidParams, Message: fmt.Sprintf("unknown resource URI %q", uri)}
	}

	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, &rpcError{Code: CodeInternalError, Message: err.Error()}
	}
	return map[string]any{
		"contents": []map[string]any{
			{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(b),
			},
		},
	}, nil
}
