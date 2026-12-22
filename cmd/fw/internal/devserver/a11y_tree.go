package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// Snapshot sources and the note a page-built snapshot carries.
const (
	sourceChrome = "chrome"
	sourcePage   = "page"

	pageSnapshotNote = "built by the page from tags and attributes; Chrome's accessibility tree needs a managed browser (fw_browser_open)"
)

const (
	a11yObjectGroup  = "fw-a11y"
	a11yTimeout      = 30 * time.Second
	snapshotMaxNodes = 500
	snapshotMaxDepth = 200
	// annotateBatch bounds the elements passed to one Runtime.callFunctionOn.
	annotateBatch = 500
)

// axTextRoles hold text, not elements.
var axTextRoles = map[string]bool{"StaticText": true, "InlineTextBox": true, "LineBreak": true, "ListMarker": true}

// axPlainRoles say nothing by themselves, so such a node is kept only for its
// name, description, text or focusability.
var axPlainRoles = map[string]bool{"": true, "generic": true, "none": true, "presentation": true, "RootWebArea": true}

// axInteractiveRoles are the roles a user operates, which therefore need a name.
var axInteractiveRoles = map[string]bool{
	"button": true, "link": true, "textbox": true, "searchbox": true, "checkbox": true,
	"radio": true, "combobox": true, "listbox": true, "slider": true, "spinbutton": true,
	"switch": true, "tab": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "option": true, "treeitem": true, "DisclosureTriangle": true,
}

// axRelationProperties point at other nodes and are not reported as states.
var axRelationProperties = map[string]bool{
	"labelledby": true, "describedby": true, "controls": true, "owns": true, "flowto": true,
	"activedescendant": true, "details": true, "errormessage": true, "url": true,
}

// elementInfo is what jsElementInfo reports about one element.
type elementInfo struct {
	Skip      bool   `json:"skip"`
	Tag       string `json:"tag"`
	Element   string `json:"element"`
	Ref       string `json:"ref"`
	Name      string `json:"name"`
	Text      string `json:"text"` // all of its text, hidden or not; focus stops only
	Role      string `json:"role"`
	OwnerID   uint64 `json:"ownerId"`
	Component string `json:"component"`
	Source    string `json:"source"`
	Overlay   bool   `json:"overlay"`
	InScope   bool   `json:"inScope"`
	Body      bool   `json:"body"`
}

// evalInto evaluates a page expression and decodes its value into out.
func evalInto(ctx context.Context, page *cdp.Session, expression string, out any) error {
	ev, err := page.Evaluate(ctx, expression, false)
	if err != nil {
		return err
	}
	if ev.Exception != "" {
		return errors.New(ev.Exception)
	}
	if out == nil || len(ev.Value) == 0 {
		return nil
	}
	return json.Unmarshal(ev.Value, out)
}

// callOnDocument runs a function declaration with the document as this.
func callOnDocument(ctx context.Context, page *cdp.Session, out any, declaration string, args ...any) error {
	doc, err := page.EvaluateObject(ctx, "document", a11yObjectGroup)
	if err != nil {
		return err
	}
	res, err := page.CallFunctionOn(ctx, doc.ObjectID, declaration, false, args...)
	if err != nil {
		return err
	}
	if res.Exception != "" {
		return errors.New(res.Exception)
	}
	return json.Unmarshal(res.Value, out)
}

// describeNodes resolves backend DOM node IDs to elements, gives the wanted
// ones refs and returns what is known about each. A node that left the page
// since the tree was read is simply absent.
func describeNodes(ctx context.Context, page *cdp.Session, ids []int, want []bool, scopeRef string) (map[int]elementInfo, error) {
	out := make(map[int]elementInfo, len(ids))
	for start := 0; start < len(ids); start += annotateBatch {
		end := min(start+annotateBatch, len(ids))
		kept := make([]int, 0, end-start)
		flags := make([]bool, 0, end-start)
		args := make([]any, 2, end-start+2)
		for i := start; i < end; i++ {
			obj, err := page.ResolveNode(ctx, ids[i], a11yObjectGroup)
			if err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				continue
			}
			kept = append(kept, ids[i])
			flags = append(flags, want[i])
			args = append(args, cdp.ObjectArg(obj))
		}
		args[0], args[1] = flags, scopeRef
		var infos []elementInfo
		if err := callOnDocument(ctx, page, &infos, annotateFn, args...); err != nil {
			return nil, err
		}
		for i := range infos {
			if i < len(kept) && !infos[i].Skip {
				out[kept[i]] = infos[i]
			}
		}
	}
	return out, nil
}

// axTree indexes Chrome's accessibility tree and converts it to snapshot nodes.
type axTree struct {
	nodes     map[string]*cdp.AXNode
	list      []cdp.AXNode
	infos     map[int]elementInfo
	count     int
	truncated bool
}

func newAXTree(list []cdp.AXNode) *axTree {
	t := &axTree{list: list, nodes: make(map[string]*cdp.AXNode, len(list))}
	for i := range list {
		t.nodes[list[i].NodeID] = &list[i]
	}
	return t
}

// wantsRef reports whether a kept node is one an agent may act on or ask about.
func wantsRef(n *cdp.AXNode) bool {
	role := n.Role.String()
	return !n.Ignored && (axInteractiveRoles[role] || role == "heading" || role == "dialog" || role == "alertdialog" ||
		n.Name.String() != "" || n.Property("focusable") == true)
}

// elements returns the DOM nodes behind the subtrees at roots and whether each
// should get a ref.
func (t *axTree) elements(roots []string) (ids []int, want []bool) {
	stack := append([]string(nil), roots...)
	seen := make(map[string]bool, len(t.list))
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := t.nodes[id]
		if n == nil || seen[id] {
			continue
		}
		seen[id] = true
		if axTextRoles[n.Role.String()] {
			continue
		}
		if n.BackendDOMNodeID != 0 && n.Role.String() != "RootWebArea" {
			ids = append(ids, n.BackendDOMNodeID)
			want = append(want, wantsRef(n))
		}
		stack = append(stack, n.ChildIDs...)
	}
	return ids, want
}

// build converts the subtree at id. A node that says nothing is replaced by its
// children, and its text moves up to the nearest node that is kept.
func (t *axTree) build(id string, depth int) (nodes []mcpserver.DOMSnapshotNode, text string) {
	n := t.nodes[id]
	if n == nil || depth > snapshotMaxDepth {
		return nil, ""
	}
	role := n.Role.String()
	if axTextRoles[role] {
		if role == "StaticText" && !n.Ignored {
			return nil, n.Name.String()
		}
		return nil, ""
	}
	info := t.infos[n.BackendDOMNodeID]
	if info.Overlay {
		return nil, ""
	}
	var children []mcpserver.DOMSnapshotNode
	var parts []string
	for _, child := range n.ChildIDs {
		sub, s := t.build(child, depth+1)
		children = append(children, sub...)
		if s != "" {
			parts = append(parts, s)
		}
	}
	text = clipRunes(strings.Join(strings.Fields(strings.Join(parts, " ")), " "), 120)
	name := n.Name.String()
	desc := n.Description.String()
	focusable := n.Property("focusable") == true
	if n.Ignored || role == "RootWebArea" || (axPlainRoles[role] && name == "" && desc == "" && text == "" && !focusable) {
		return children, text
	}
	if t.count >= snapshotMaxNodes {
		t.truncated = true
		return children, text
	}
	t.count++
	node := mcpserver.DOMSnapshotNode{Tag: info.Tag, Name: name, Children: children}
	if wantsRef(n) || info.Ref != "" {
		node.Ref = info.Ref
	}
	if !axPlainRoles[role] {
		node.Role = role
	}
	if text != name {
		node.Text = text
	}
	if desc != name {
		node.Description = desc
	}
	node.Value = axScalarText(n.Value.Value)
	setAXStates(&node, n.Properties)
	return []mcpserver.DOMSnapshotNode{node}, ""
}

// roots converts the subtrees at ids, keeping text that no node claimed.
func (t *axTree) roots(ids []string) []mcpserver.DOMSnapshotNode {
	out := []mcpserver.DOMSnapshotNode{}
	for _, id := range ids {
		nodes, text := t.build(id, 0)
		out = append(out, nodes...)
		if text != "" {
			out = append(out, mcpserver.DOMSnapshotNode{Text: text})
		}
	}
	return out
}

func setAXStates(node *mcpserver.DOMSnapshotNode, props []cdp.AXProperty) {
	for i := range props {
		name, v := props[i].Name, props[i].Value.Value
		if axRelationProperties[name] || v == nil || (name == "invalid" && v == "false") {
			continue
		}
		b, isBool := v.(bool)
		if name == "checked" {
			if s, ok := v.(string); ok && (s == "true" || s == "false") {
				b, isBool = s == "true", true
			}
		}
		if isBool {
			flag := b
			switch name {
			case "checked":
				node.Checked = &flag
				continue
			case "disabled":
				node.Disabled = &flag
				continue
			case "expanded":
				node.Expanded = &flag
				continue
			case "selected":
				node.Selected = &flag
				continue
			}
		}
		if node.Properties == nil {
			node.Properties = make(map[string]any, len(props))
		}
		node.Properties[name] = v
	}
}

func axScalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// chromeSnapshot builds fw_snapshot from Chrome's accessibility tree.
func (h *AgentHub) chromeSnapshot(ctx context.Context, mb *ManagedBrowser) (mcpserver.DOMSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, a11yTimeout)
	defer cancel()
	defer func() { _ = mb.page.ReleaseObjectGroup(ctx, a11yObjectGroup) }() // handles also go when the page navigates
	list, err := mb.page.AXTree(ctx)
	if err != nil {
		return mcpserver.DOMSnapshot{}, err
	}
	tree := newAXTree(list)
	var roots []string
	for i := range list {
		if list[i].ParentID == "" {
			roots = append(roots, list[i].NodeID)
		}
	}
	ids, want := tree.elements(roots)
	if tree.infos, err = describeNodes(ctx, mb.page, ids, want, ""); err != nil {
		return mcpserver.DOMSnapshot{}, err
	}
	var state struct {
		Route string `json:"route"`
		Refs  int    `json:"refs"`
	}
	if err := evalInto(ctx, mb.page, `({route: location.pathname + location.search + location.hash, refs: window.__FW_REFS__ ? window.__FW_REFS__.size : 0})`, &state); err != nil {
		return mcpserver.DOMSnapshot{}, err
	}
	snap := mcpserver.DOMSnapshot{Source: sourceChrome, Route: state.Route, RefCount: state.Refs, Timestamp: time.Now().UTC().Format(time.RFC3339)}
	snap.Nodes = tree.roots(roots)
	snap.Truncated = tree.truncated
	return snap, nil
}

// componentA11y is the accessibility subtree fw_component returns.
type componentA11y struct {
	Source    string                      `json:"source"`
	Nodes     []mcpserver.DOMSnapshotNode `json:"nodes"`
	Truncated bool                        `json:"truncated,omitempty"`
}

// ComponentAccessibility implements mcpserver.ComponentA11yHub for managed
// browsers: Chrome's subtree under each element the component renders.
func (h *AgentHub) ComponentAccessibility(ctx context.Context, sessionID string, ownerID uint64) (any, error) {
	h.awaitSessionGap(ctx, sessionID)
	_, mb, err := h.sessionBrowser(sessionID)
	if err != nil {
		return nil, err
	}
	if mb == nil {
		return nil, errors.New("requires managed session")
	}
	ctx, cancel := context.WithTimeout(ctx, a11yTimeout)
	defer cancel()
	defer func() { _ = mb.page.ReleaseObjectGroup(ctx, a11yObjectGroup) }() // handles also go when the page navigates

	query := `document.querySelectorAll('[data-fw-owner="` + strconv.FormatUint(ownerID, 10) + `"]')`
	var count int
	if err := evalInto(ctx, mb.page, query+".length", &count); err != nil {
		return nil, err
	}
	elements := make([]int, 0, count)
	for i := range count {
		obj, err := mb.page.EvaluateObject(ctx, query+"["+strconv.Itoa(i)+"]", a11yObjectGroup)
		if err != nil {
			return nil, err
		}
		id, err := mb.page.BackendNodeID(ctx, obj.ObjectID)
		if err != nil {
			return nil, err
		}
		elements = append(elements, id)
	}
	list, err := mb.page.AXTree(ctx)
	if err != nil {
		return nil, err
	}
	tree := newAXTree(list)
	byElement := make(map[int]string, len(list))
	for i := range list {
		if id := list[i].BackendDOMNodeID; id != 0 && byElement[id] == "" {
			byElement[id] = list[i].NodeID
		}
	}
	roots := make([]string, 0, len(elements))
	for _, id := range elements {
		if node := byElement[id]; node != "" {
			roots = append(roots, node)
		}
	}
	ids, want := tree.elements(roots)
	if tree.infos, err = describeNodes(ctx, mb.page, ids, want, ""); err != nil {
		return nil, err
	}
	nodes := tree.roots(roots)
	return componentA11y{Source: sourceChrome, Nodes: nodes, Truncated: tree.truncated}, nil
}
