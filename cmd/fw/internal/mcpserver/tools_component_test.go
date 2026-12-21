package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

type mockComponentHub struct {
	baseOnlyRuntimeHub

	treeFn      func(ctx context.Context, sessionID string, f ComponentFilter) (ComponentTree, error)
	componentFn func(ctx context.Context, sessionID string, ref ComponentRef) (ComponentDetail, error)
	highlightFn func(ctx context.Context, sessionID string, req HighlightRequest) (HighlightResult, error)

	lastFilter    ComponentFilter
	lastRef       ComponentRef
	lastHighlight HighlightRequest
	lastSession   string
}

var _ AgentComponentHub = (*mockComponentHub)(nil)

func ptr[T any](v T) *T { return &v }

func (m *mockComponentHub) ComponentTree(ctx context.Context, sessionID string, f ComponentFilter) (ComponentTree, error) {
	m.lastFilter, m.lastSession = f, sessionID
	if m.treeFn != nil {
		return m.treeFn(ctx, sessionID, f)
	}
	return ComponentTree{
		SessionID: sessionID, Route: "/", Total: 2, Matched: 2,
		Components: []ComponentNode{{
			OwnerID: 10, Name: "ui.HomePage", Kind: "page", Source: "ui/app.go:22", Route: "/{$}", ChildCount: 1, Elements: 1,
			Children: []ComponentNode{{OwnerID: 11, Name: "CartRow", Kind: "for-row", Source: "ui/app.go:63", Key: ptr("42"), Elements: 1}},
		}},
	}, nil
}

func (m *mockComponentHub) Component(ctx context.Context, sessionID string, ref ComponentRef) (ComponentDetail, error) {
	m.lastRef, m.lastSession = ref, sessionID
	if m.componentFn != nil {
		return m.componentFn(ctx, sessionID, ref)
	}
	return ComponentDetail{
		SessionID: sessionID, Found: true, OwnerID: 11, ParentID: 10, Name: "CartRow", Kind: "for-row", Key: ptr("42"),
		Source:       ComponentSource{File: "ui/app.go", Line: 63, Text: "ui/app.go:63"},
		RootElements: 1,
		HTML:         `<li data-fw-owner="11">item 42</li>`,
		BoundingBox:  &ComponentBox{Rect: Rect{X: 8, Y: 40, Width: 300, Height: 20}, InViewport: true},
	}, nil
}

func (m *mockComponentHub) Highlight(ctx context.Context, sessionID string, req HighlightRequest) (HighlightResult, error) {
	m.lastHighlight, m.lastSession = req, sessionID
	if m.highlightFn != nil {
		return m.highlightFn(ctx, sessionID, req)
	}
	if req.Clear {
		return HighlightResult{SessionID: sessionID, Cleared: true}, nil
	}
	return HighlightResult{SessionID: sessionID, Highlighted: true, OwnerID: 11, Name: "CartRow", RootElements: 1, Rects: []Rect{{X: 8, Y: 40, Width: 300, Height: 20}}}, nil
}

// shotHub is a hub that owns a managed browser: it supplies the extension points.
type shotHub struct {
	mockComponentHub
	clip     ComponentBox
	a11yFor  uint64
	shotErr  error
	a11yTree any
}

func (s *shotHub) ComponentScreenshot(_ context.Context, _ string, clip ComponentBox) (string, error) {
	s.clip = clip
	if s.shotErr != nil {
		return "", s.shotErr
	}
	return "iVBORw0KGgo=", nil
}

func (s *shotHub) ComponentAccessibility(_ context.Context, _ string, ownerID uint64) (any, error) {
	s.a11yFor = ownerID
	return s.a11yTree, nil
}

func newComponentTestServer(t *testing.T, rt RuntimeHub) http.Handler {
	t.Helper()
	srv := New(Options{ProjectDir: t.TempDir(), Config: config.Default(), MCPToken: "obs-test-token", Runtime: rt})
	return srv.HTTPHandler()
}

func TestComponentToolsHappyPaths(t *testing.T) {
	hub := &mockComponentHub{}
	h := newComponentTestServer(t, hub)

	t.Run("tree passes the filter and returns nodes", func(t *testing.T) {
		resp, _, env := callObserveTool(t, h, 1, "fw_component_tree", map[string]any{
			"sessionId": "tab-1",
			"filter":    map[string]any{"name": "Cart*", "route": "/", "kind": "for-row", "key": 42, "limit": 5},
		})
		if resp.Error != nil || env["ok"] != true {
			t.Fatalf("fw_component_tree failed: respErr=%+v env=%+v", resp.Error, env)
		}
		want := ComponentFilter{Name: "Cart*", Route: "/", Kind: "for-row", Key: "42", Limit: 5}
		if hub.lastFilter != want || hub.lastSession != "tab-1" {
			t.Errorf("hub got filter %+v session %q, want %+v session tab-1", hub.lastFilter, hub.lastSession, want)
		}
		data := env["data"].(map[string]any)
		comps := data["components"].([]any)
		root := comps[0].(map[string]any)
		child := root["children"].([]any)[0].(map[string]any)
		if root["name"] != "ui.HomePage" || root["source"] != "ui/app.go:22" || child["key"] != "42" || child["ownerId"] != float64(11) {
			t.Errorf("unexpected tree: %+v", data)
		}
	})

	t.Run("an empty tree is an empty list", func(t *testing.T) {
		hub.treeFn = func(context.Context, string, ComponentFilter) (ComponentTree, error) {
			return ComponentTree{Route: "/"}, nil
		}
		t.Cleanup(func() { hub.treeFn = nil })
		_, _, env := callObserveTool(t, h, 2, "fw_component_tree", map[string]any{})
		data := env["data"].(map[string]any)
		if comps, ok := data["components"].([]any); !ok || len(comps) != 0 {
			t.Errorf("components = %#v, want an empty array", data["components"])
		}
	})

	t.Run("component by name and key", func(t *testing.T) {
		resp, _, env := callObserveTool(t, h, 3, "fw_component", map[string]any{"name": "CartRow", "key": float64(42), "maxHtmlBytes": 500})
		if resp.Error != nil || env["ok"] != true {
			t.Fatalf("fw_component failed: respErr=%+v env=%+v", resp.Error, env)
		}
		want := ComponentRef{Name: "CartRow", Key: "42", MaxHTMLBytes: 500}
		if hub.lastRef != want {
			t.Errorf("hub got ref %+v, want %+v", hub.lastRef, want)
		}
		data := env["data"].(map[string]any)
		if data["ownerId"] != float64(11) || data["key"] != "42" || data["parentId"] != float64(10) {
			t.Errorf("unexpected detail: %+v", data)
		}
		for _, k := range []string{"reads", "effects", "causal"} {
			if arr, ok := data[k].([]any); !ok || len(arr) != 0 {
				t.Errorf("%s = %#v, want an empty array", k, data[k])
			}
		}
	})

	t.Run("highlight and clear", func(t *testing.T) {
		resp, _, env := callObserveTool(t, h, 4, "fw_highlight", map[string]any{"ownerId": 11, "durationMs": 0, "label": "here", "scroll": false})
		if resp.Error != nil || env["ok"] != true {
			t.Fatalf("fw_highlight failed: respErr=%+v env=%+v", resp.Error, env)
		}
		got := hub.lastHighlight
		if got.OwnerID != 11 || got.Label != "here" || got.DurationMs == nil || *got.DurationMs != 0 || got.Scroll == nil || *got.Scroll {
			t.Errorf("hub got highlight %+v, want owner 11, label here, duration 0, no scroll", got)
		}
		resp, _, env = callObserveTool(t, h, 5, "fw_highlight", map[string]any{"clear": true})
		if resp.Error != nil || env["ok"] != true || !hub.lastHighlight.Clear {
			t.Fatalf("fw_highlight clear failed: respErr=%+v env=%+v hub=%+v", resp.Error, env, hub.lastHighlight)
		}
	})
}

func TestComponentToolsErrorPaths(t *testing.T) {
	boom := errors.New("session offline")
	hub := &mockComponentHub{
		treeFn: func(context.Context, string, ComponentFilter) (ComponentTree, error) { return ComponentTree{}, boom },
		componentFn: func(_ context.Context, _ string, ref ComponentRef) (ComponentDetail, error) {
			if ref.Name == "boom" {
				return ComponentDetail{}, boom
			}
			return ComponentDetail{
				Error:      "3 components match CartRow; pass key or ownerId",
				Candidates: []ComponentNode{{OwnerID: 1, Name: "CartRow"}, {OwnerID: 2, Name: "CartRow"}},
			}, nil
		},
		highlightFn: func(_ context.Context, _ string, req HighlightRequest) (HighlightResult, error) {
			if req.Name == "boom" {
				return HighlightResult{}, boom
			}
			return HighlightResult{Error: "no component named x"}, nil
		},
	}
	h := newComponentTestServer(t, hub)

	tests := []struct {
		name     string
		tool     string
		args     map[string]any
		wantCode string
		details  bool
	}{
		{name: "tree hub error", tool: "fw_component_tree", args: map[string]any{}, wantCode: "FW-MCP-COMPONENT"},
		{name: "component without a selector", tool: "fw_component", args: map[string]any{}, wantCode: "FW-MCP-INVALID-PARAMS"},
		{name: "component hub error", tool: "fw_component", args: map[string]any{"name": "boom"}, wantCode: "FW-MCP-COMPONENT"},
		{name: "component ambiguous or missing", tool: "fw_component", args: map[string]any{"name": "CartRow"}, wantCode: "FW-MCP-COMPONENT-NOT-FOUND", details: true},
		{name: "highlight without a selector", tool: "fw_highlight", args: map[string]any{}, wantCode: "FW-MCP-INVALID-PARAMS"},
		{name: "highlight hub error", tool: "fw_highlight", args: map[string]any{"name": "boom"}, wantCode: "FW-MCP-HIGHLIGHT"},
		{name: "highlight missing", tool: "fw_highlight", args: map[string]any{"name": "x"}, wantCode: "FW-MCP-COMPONENT-NOT-FOUND"},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, _, env := callObserveTool(t, h, 100+i, tc.tool, tc.args)
			if resp.Error != nil {
				t.Fatalf("rpc error = %+v, want a tool error envelope", resp.Error)
			}
			if env["ok"] != false || env["code"] != tc.wantCode {
				t.Fatalf("envelope = %+v, want ok=false code=%s", env, tc.wantCode)
			}
			if tc.details {
				d, _ := env["details"].(map[string]any)
				if cands, _ := d["candidates"].([]any); len(cands) != 2 {
					t.Errorf("details = %+v, want two candidates", d)
				}
			}
		})
	}
}

func TestComponentToolsUnsupportedHub(t *testing.T) {
	h := newComponentTestServer(t, &baseOnlyRuntimeHub{})
	tests := []struct {
		tool string
		args map[string]any
	}{
		{"fw_component_tree", map[string]any{}},
		{"fw_component", map[string]any{"ownerId": 1}},
		{"fw_highlight", map[string]any{"ownerId": 1}},
	}
	for i, tc := range tests {
		t.Run(tc.tool, func(t *testing.T) {
			_, _, env := callObserveTool(t, h, 200+i, tc.tool, tc.args)
			if env["ok"] != false || env["code"] != "FW-MCP-UNSUPPORTED" {
				t.Errorf("envelope = %+v, want FW-MCP-UNSUPPORTED", env)
			}
		})
	}
}

func TestComponentCaptureExtensionPoints(t *testing.T) {
	tests := []struct {
		name            string
		hub             RuntimeHub
		args            map[string]any
		wantUnavailable map[string]string
		wantShot        bool
		wantA11y        bool
	}{
		{
			name:            "no managed session names both as unavailable",
			hub:             &mockComponentHub{},
			args:            map[string]any{"ownerId": 11},
			wantUnavailable: map[string]string{"screenshot": "requires managed session", "accessibility": "requires managed session"},
		},
		{
			name:            "screenshot opt-out leaves only accessibility",
			hub:             &mockComponentHub{},
			args:            map[string]any{"ownerId": 11, "includeScreenshot": false},
			wantUnavailable: map[string]string{"accessibility": "requires managed session"},
		},
		{
			name: "both opted out leaves no note",
			hub:  &mockComponentHub{},
			args: map[string]any{"ownerId": 11, "includeScreenshot": false, "includeAccessibility": false},
		},
		{
			name:     "managed session fills both",
			hub:      &shotHub{a11yTree: map[string]any{"role": "listitem"}},
			args:     map[string]any{"ownerId": 11},
			wantShot: true,
			wantA11y: true,
		},
		{
			name:            "a failing screenshot is reported, not fatal",
			hub:             &shotHub{shotErr: errors.New("target closed"), a11yTree: "tree"},
			args:            map[string]any{"ownerId": 11},
			wantUnavailable: map[string]string{"screenshot": "target closed"},
			wantA11y:        true,
		},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newComponentTestServer(t, tc.hub)
			resp, _, env := callObserveTool(t, h, 300+i, "fw_component", tc.args)
			if resp.Error != nil || env["ok"] != true {
				t.Fatalf("fw_component failed: respErr=%+v env=%+v", resp.Error, env)
			}
			data := env["data"].(map[string]any)
			if _, has := data["screenshot"]; has != tc.wantShot {
				t.Errorf("screenshot present = %v, want %v", has, tc.wantShot)
			}
			if _, has := data["accessibility"]; has != tc.wantA11y {
				t.Errorf("accessibility present = %v, want %v", has, tc.wantA11y)
			}
			got, _ := data["unavailable"].(map[string]any)
			if len(got) != len(tc.wantUnavailable) {
				t.Fatalf("unavailable = %+v, want %+v", got, tc.wantUnavailable)
			}
			for k, v := range tc.wantUnavailable {
				if got[k] != v {
					t.Errorf("unavailable[%s] = %v, want %q", k, got[k], v)
				}
			}
			if sh, ok := tc.hub.(*shotHub); ok && tc.wantA11y && sh.a11yFor != 11 {
				t.Errorf("accessibility asked for owner %d, want 11", sh.a11yFor)
			}
			if sh, ok := tc.hub.(*shotHub); ok && sh.clip.Width != 300 {
				t.Errorf("screenshot clip = %+v, want the component's bounding box", sh.clip)
			}
		})
	}
}

func TestComponentToolsListed(t *testing.T) {
	h := newComponentTestServer(t, &mockComponentHub{})
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer obs-test-token", "/_fw/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list HTTP status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, name := range []string{"fw_component_tree", "fw_component", "fw_highlight"} {
		if !strings.Contains(body, `"`+name+`"`) {
			t.Errorf("tools/list is missing %s", name)
		}
	}
}

func TestKeyArg(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{
		{"abc", "abc"}, {float64(42), "42"}, {float64(1.5), "1.5"}, {7, "7"}, {true, "true"}, {nil, ""}, {[]int{1}, ""},
	}
	for _, tc := range tests {
		if got := keyArg(tc.in); got != tc.want {
			t.Errorf("keyArg(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
