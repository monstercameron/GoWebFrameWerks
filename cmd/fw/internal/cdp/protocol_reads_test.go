package cdp

import (
	"context"
	"encoding/json"
	"testing"
)

// TestReadWrappersDecodeProtocolResults covers the accessibility, CSS and
// focus helpers against the fake endpoint, checking the decoded values.
func TestReadWrappersDecodeProtocolResults(t *testing.T) {
	results := map[string]any{
		"Accessibility.getFullAXTree": map[string]any{"nodes": []any{
			map[string]any{"nodeId": "1", "role": map[string]any{"value": "button"}, "name": map[string]any{"value": "Save"},
				"properties": []any{map[string]any{"name": "focusable", "value": map[string]any{"value": true}}}, "backendDOMNodeId": 7},
		}},
		"DOM.describeNode":            map[string]any{"node": map[string]any{"backendNodeId": 42}},
		"Runtime.callFunctionOn":      map[string]any{"result": map[string]any{"type": "object", "objectId": "O1"}},
		"DOM.requestNode":             map[string]any{"nodeId": 11},
		"CSS.getMatchedStylesForNode": map[string]any{"inlineStyle": map[string]any{"cssProperties": []any{}}},
		"CSS.getComputedStyleForNode": map[string]any{"computedStyle": []any{map[string]any{"name": "color", "value": "red"}}},
		"CSS.stopRuleUsageTracking":   map[string]any{"ruleUsage": []any{map[string]any{"styleSheetId": "SS1", "used": true}}},
		"CSS.getStyleSheetText":       map[string]any{"text": "a{}"},
		"DOM.focus":                   map[string]any{},
	}
	c := dialFake(t, scriptedServer(results, make(chan command, 64)))
	s := c.Session("S1")
	ctx := context.Background()

	nodes, err := s.AXTree(ctx)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("AXTree got %+v, %v", nodes, err)
	}
	if got := nodes[0].Role.String(); got != "button" {
		t.Fatalf("role %q", got)
	}
	if got := nodes[0].Property("focusable"); got != true {
		t.Fatalf("focusable property %v", got)
	}
	if nodes[0].Property("missing") != nil {
		t.Fatal("missing property should be nil")
	}
	if _, err := s.BackendNodeID(ctx, "O1"); err != nil {
		t.Fatalf("BackendNodeID: %v", err)
	}
	if err := s.EnableCSS(ctx); err != nil {
		t.Fatalf("EnableCSS: %v", err)
	}
	if _, err := s.RequestNode(ctx, "O1"); err != nil {
		t.Fatalf("RequestNode: %v", err)
	}
	if _, err := s.MatchedStyles(ctx, 11); err != nil {
		t.Fatalf("MatchedStyles: %v", err)
	}
	computed, err := s.ComputedStyle(ctx, 11)
	if err != nil || computed["color"] != "red" {
		t.Fatalf("ComputedStyle got %v, %v", computed, err)
	}
	if err := s.ForcePseudoState(ctx, 11, []string{"hover"}); err != nil {
		t.Fatalf("ForcePseudoState: %v", err)
	}
	if err := s.StartRuleUsage(ctx); err != nil {
		t.Fatalf("StartRuleUsage: %v", err)
	}
	usage, err := s.StopRuleUsage(ctx)
	if err != nil || len(usage) != 1 || usage[0].StyleSheetID != "SS1" {
		t.Fatalf("StopRuleUsage got %+v, %v", usage, err)
	}
	text, err := s.StyleSheetText(ctx, "SS1")
	if err != nil || text != "a{}" {
		t.Fatalf("StyleSheetText got %q, %v", text, err)
	}
	if err := s.Focus(ctx); err != nil {
		t.Fatalf("Focus: %v", err)
	}
}

func TestDecodeAuditIssueReadsTheIssueField(t *testing.T) {
	issue, err := DecodeAuditIssue(json.RawMessage(`{"issue":{"code":"ContentSecurityPolicyIssue"}}`))
	if err != nil || issue.Code != "ContentSecurityPolicyIssue" {
		t.Fatalf("DecodeAuditIssue got %+v, %v", issue, err)
	}
	if _, err := DecodeAuditIssue(json.RawMessage(`{"issue":`)); err == nil {
		t.Fatal("truncated params should fail to decode")
	}
}
