package cdp

import "context"

// The types and calls here cover the parts of the CSS and DOM domains that
// fw_styles and fw_css_coverage use. Both domains keep state per session, so a
// caller attaches a session of its own and detaches it when done, which also
// drops any forced pseudo-state.

// CSSProperty is one entry of a rule's declaration block.
type CSSProperty struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Important bool   `json:"important"`
	Disabled  bool   `json:"disabled"`
	// ParsedOk is absent when the browser accepted the declaration.
	ParsedOk *bool `json:"parsedOk"`
	// Range is set for a declaration written in a style sheet or style
	// attribute, and nil for the longhands the browser expands from one.
	Range              *struct{}     `json:"range"`
	LonghandProperties []CSSProperty `json:"longhandProperties"`
}

// CSSStyle is a declaration block.
type CSSStyle struct {
	CSSProperties []CSSProperty `json:"cssProperties"`
}

// CSSRule is a style rule that matched an element.
type CSSRule struct {
	SelectorList struct {
		Text string `json:"text"`
	} `json:"selectorList"`
	// Origin is "regular" for author rules and "user-agent" for the browser's.
	Origin string   `json:"origin"`
	Style  CSSStyle `json:"style"`
	// Media and Layers run from the innermost outwards.
	Media []struct {
		Text string `json:"text"`
	} `json:"media"`
	Layers []struct {
		Text string `json:"text"`
	} `json:"layers"`
}

// CSSRuleMatch is a matched rule.
type CSSRuleMatch struct {
	Rule CSSRule `json:"rule"`
}

// CSSInheritedStyle is what one ancestor element contributes.
type CSSInheritedStyle struct {
	InlineStyle     *CSSStyle      `json:"inlineStyle"`
	MatchedCSSRules []CSSRuleMatch `json:"matchedCSSRules"`
}

// MatchedStyles is the reply of CSS.getMatchedStylesForNode. MatchedCSSRules
// is in cascade order, lowest precedence first; Inherited starts at the parent.
type MatchedStyles struct {
	InlineStyle     *CSSStyle           `json:"inlineStyle"`
	MatchedCSSRules []CSSRuleMatch      `json:"matchedCSSRules"`
	Inherited       []CSSInheritedStyle `json:"inherited"`
}

// RuleUsage is one style sheet range the page applied while usage was tracked.
type RuleUsage struct {
	StyleSheetID string  `json:"styleSheetId"`
	StartOffset  float64 `json:"startOffset"`
	EndOffset    float64 `json:"endOffset"`
	Used         bool    `json:"used"`
}

// EnableCSS enables the DOM and CSS domains and reads the document, which node
// lookups need.
func (s *Session) EnableCSS(ctx context.Context) error {
	if err := s.Enable(ctx, "DOM"); err != nil {
		return err
	}
	if err := s.Enable(ctx, "CSS"); err != nil {
		return err
	}
	return s.Call(ctx, "DOM.getDocument", map[string]any{"depth": 0}, nil)
}

// RequestNode returns the DOM node ID of the element behind a remote object.
func (s *Session) RequestNode(ctx context.Context, objectID string) (int, error) {
	var out struct {
		NodeID int `json:"nodeId"`
	}
	err := s.Call(ctx, "DOM.requestNode", map[string]any{"objectId": objectID}, &out)
	return out.NodeID, err
}

// MatchedStyles returns the rules that match a node and its ancestors.
func (s *Session) MatchedStyles(ctx context.Context, nodeID int) (MatchedStyles, error) {
	var out MatchedStyles
	err := s.Call(ctx, "CSS.getMatchedStylesForNode", map[string]any{"nodeId": nodeID}, &out)
	return out, err
}

// ComputedStyle returns the computed properties of a node.
func (s *Session) ComputedStyle(ctx context.Context, nodeID int) (map[string]string, error) {
	var out struct {
		ComputedStyle []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"computedStyle"`
	}
	if err := s.Call(ctx, "CSS.getComputedStyleForNode", map[string]any{"nodeId": nodeID}, &out); err != nil {
		return nil, err
	}
	m := make(map[string]string, len(out.ComputedStyle))
	for _, p := range out.ComputedStyle {
		m[p.Name] = p.Value
	}
	return m, nil
}

// ForcePseudoState makes a node match the pseudo-classes, given without their
// colon, until it is called again or the session detaches.
func (s *Session) ForcePseudoState(ctx context.Context, nodeID int, states []string) error {
	if states == nil {
		states = []string{}
	}
	return s.Call(ctx, "CSS.forcePseudoState", map[string]any{"nodeId": nodeID, "forcedPseudoClasses": states}, nil)
}

// StartRuleUsage starts recording which style rules the page applies.
func (s *Session) StartRuleUsage(ctx context.Context) error {
	return s.Call(ctx, "CSS.startRuleUsageTracking", nil, nil)
}

// StopRuleUsage stops recording and returns the applied ranges.
func (s *Session) StopRuleUsage(ctx context.Context) ([]RuleUsage, error) {
	var out struct {
		RuleUsage []RuleUsage `json:"ruleUsage"`
	}
	err := s.Call(ctx, "CSS.stopRuleUsageTracking", nil, &out)
	return out.RuleUsage, err
}

// StyleSheetText returns the text of a style sheet, including rules added
// through the CSS object model.
func (s *Session) StyleSheetText(ctx context.Context, styleSheetID string) (string, error) {
	var out struct {
		Text string `json:"text"`
	}
	err := s.Call(ctx, "CSS.getStyleSheetText", map[string]any{"styleSheetId": styleSheetID}, &out)
	return out.Text, err
}
