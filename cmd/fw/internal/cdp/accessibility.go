package cdp

import (
	"context"
	"encoding/json"
)

// AXValue is one value of the Accessibility domain: a role, a name or a property value.
type AXValue struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// String returns the value when it is a string, and "" otherwise.
func (v AXValue) String() string {
	s, _ := v.Value.(string)
	return s
}

// AXProperty is a state or property of an accessibility node, such as
// "focusable" or "expanded".
type AXProperty struct {
	Name  string  `json:"name"`
	Value AXValue `json:"value"`
}

// AXNode is one node of Chrome's accessibility tree. An ignored node is not
// exposed to assistive technology, but its children may be.
type AXNode struct {
	NodeID      string       `json:"nodeId"`
	Ignored     bool         `json:"ignored"`
	Role        AXValue      `json:"role"`
	Name        AXValue      `json:"name"`
	Description AXValue      `json:"description"`
	Value       AXValue      `json:"value"`
	Properties  []AXProperty `json:"properties"`
	ParentID    string       `json:"parentId"`
	ChildIDs    []string     `json:"childIds"`
	// BackendDOMNodeID names the DOM node, or is 0 when the node has none.
	BackendDOMNodeID int `json:"backendDOMNodeId"`
}

// Property returns the value of the named property, or nil when the node has none.
func (n *AXNode) Property(name string) any {
	for i := range n.Properties {
		if n.Properties[i].Name == name {
			return n.Properties[i].Value.Value
		}
	}
	return nil
}

// AXTree returns Chrome's accessibility tree of the page, root first.
func (s *Session) AXTree(ctx context.Context) ([]AXNode, error) {
	raw, err := s.FullAXTree(ctx)
	if err != nil {
		return nil, err
	}
	var nodes []AXNode
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return nil, newError(CodeProtocol, "decode the accessibility tree", err)
	}
	return nodes, nil
}

// BackendNodeID returns the backend node ID of the element behind objectID.
func (s *Session) BackendNodeID(ctx context.Context, objectID string) (int, error) {
	var out struct {
		Node struct {
			BackendNodeID int `json:"backendNodeId"`
		} `json:"node"`
	}
	if err := s.Call(ctx, "DOM.describeNode", map[string]any{"objectId": objectID}, &out); err != nil {
		return 0, err
	}
	return out.Node.BackendNodeID, nil
}

// AuditIssue is the payload of an Audits.issueAdded event, reduced to the
// accessibility-related details.
type AuditIssue struct {
	Code    string `json:"code"`
	Details struct {
		Generic *struct {
			ErrorType       string `json:"errorType"`
			ViolatingNodeID int    `json:"violatingNodeId"`
		} `json:"genericIssueDetails"`
		ElementAccessibility *struct {
			NodeID int    `json:"nodeId"`
			Reason string `json:"elementAccessibilityIssueReason"`
		} `json:"elementAccessibilityIssueDetails"`
	} `json:"details"`
}

// DecodeAuditIssue decodes the parameters of an Audits.issueAdded event.
func DecodeAuditIssue(params json.RawMessage) (AuditIssue, error) {
	var out struct {
		Issue AuditIssue `json:"issue"`
	}
	if err := json.Unmarshal(params, &out); err != nil {
		return AuditIssue{}, newError(CodeProtocol, "decode an Audits.issueAdded event", err)
	}
	return out.Issue, nil
}
