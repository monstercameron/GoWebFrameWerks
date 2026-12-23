//go:build !js || !wasm

package testkit

import (
	"fmt"

	"slices"

	"strings"
)

func (d *TestDOM) findByID(id string) *domNode {
	return d.findByIDFrom(nil, id)
}

// portalTarget resolves an h.Portal selector the way the client does
// (app/dom_flow_wasm.go mountPortal): the first element matching the selector,
// searched in the mounted tree and then the tree parent belongs to. "body" and
// a missing target fall back to the root, the testkit stand-in for body.
func (d *TestDOM) portalTarget(parent *domNode, selector string) *domNode {
	if selector == "" || selector == "body" {
		return d.root
	}
	d.requireSupportedPortalSelector(selector)
	if found := d.findSelectorFrom(parent, selector); found != nil {
		return found
	}
	d.t.Logf("testkit: h.Portal target %q not found; rendering into body", selector)
	return d.root
}

// requireSupportedPortalSelector fails the test when a portal selector uses
// syntax the testkit matcher cannot evaluate. Such a selector would match
// nothing and the portal would render into the root without any signal.
func (d *TestDOM) requireSupportedPortalSelector(selector string) {
	d.requireSupportedSelector("h.Portal target", selector)
}

// requireSupportedSelector fails the test, and returns false, when selector uses
// syntax the testkit matcher cannot evaluate.
func (d *TestDOM) requireSupportedSelector(what, selector string) bool {
	d.t.Helper()
	if supportedSelector(selector) {
		return true
	}
	d.t.Errorf("testkit: %s %q uses a selector testkit cannot resolve; supported are tags, roles, *, #id, .class, [attr], [attr=value] with =, ^=, $=, *=, ~= or |=, compounds of these, descendant or child combinators, and commas", what, selector)
	return false
}

// findSelectorFrom returns the first element matching selector, searching d's
// tree and then the tree that parent belongs to, like findByIDFrom.
func (d *TestDOM) findSelectorFrom(parent *domNode, selector string) *domNode {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if found := findSelectorNode(d.root, selector); found != nil {
		return found
	}
	if parent == nil {
		return nil
	}
	root := parent
	for root.parent != nil {
		root = root.parent
	}
	if root == d.root {
		return nil
	}
	return findSelectorNode(root, selector)
}

// findSelectorNode returns the first element in document order under root
// matching a CSS selector understood by matchSelectorOrRole.
func findSelectorNode(root *domNode, selector string) *domNode {
	return findNodeDFS(root, func(n *domNode) bool {
		return n.kind == kindElement && matchSelectorOrRole(n, selector)
	})
}

func (d *TestDOM) findByIDFrom(parent *domNode, id string) *domNode {
	if id == "" {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if found := findNodeDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["id"] == id
	}); found != nil {
		return found
	}
	if parent == nil {
		return nil
	}
	root := parent
	for root.parent != nil {
		root = root.parent
	}
	if root == d.root {
		return nil
	}
	return findNodeDFS(root, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["id"] == id
	})
}

func findNodeDFS(n *domNode, pred func(*domNode) bool) *domNode {
	if n == nil {
		return nil
	}
	if pred(n) {
		return n
	}
	for _, c := range n.children {
		if found := findNodeDFS(c, pred); found != nil {
			return found
		}
	}
	return nil
}

func collectNodesDFS(n *domNode, pred func(*domNode) bool, out *[]*domNode) {
	if n == nil {
		return
	}
	if pred(n) {
		*out = append(*out, n)
	}
	for _, c := range n.children {
		collectNodesDFS(c, pred, out)
	}
}

// ByRole finds the first element matching the ARIA or semantic HTML role and
// optional accessible name.
//
// The name follows accname 1.2, as a screen reader hears it: aria-labelledby,
// then aria-label, then the text of the element's label, then its content.
// Text inside aria-hidden="true", hidden or inert is not part of the name, and
// an aria-label inside the content replaces the text it labels. An element that
// aria-labelledby names is read even when it is hidden. Runs of white space in
// the name and in the query count as one space. Hiding done by CSS is not seen.
//
// An element that is itself in a hidden part of the page is still found, by the
// name it has when that part is shown.
func (d *TestDOM) ByRole(role string, name ...string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "role " + role}
	}
	wantName := ""
	hasName := len(name) > 0 && name[0] != ""
	if hasName {
		wantName = collapseSpace(name[0])
	}

	desc := fmt.Sprintf("role=%q", role)
	if hasName {
		desc = fmt.Sprintf("role=%q name=%q", role, name[0])
	}
	return d.query(desc, func() *domNode {
		return findNodeDFS(d.root, func(n *domNode) bool {
			if n.kind != kindElement || implicitRole(n) != role {
				return false
			}
			return !hasName || accessibleNameLocked(d.root, n) == wantName
		})
	})
}

// ByTestID finds the first element with data-testid equal to id.
func (d *TestDOM) ByTestID(id string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "testid " + id}
	}
	return d.query(fmt.Sprintf("data-testid=%q", id), func() *domNode {
		return findNodeDFS(d.root, func(n *domNode) bool {
			return n.kind == kindElement && n.attrs["data-testid"] == id
		})
	})
}

// ByLabel finds the form control associated with label via <label for="id">,
// wrapped <label><input></label>, or aria-label. Label text is read as ByRole
// reads it: hidden text and the control's own text are left out, and a hidden
// label labels nothing.
func (d *TestDOM) ByLabel(label string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "label " + label}
	}
	return d.query(fmt.Sprintf("label=%q", label), func() *domNode { return d.findByLabelLocked(label) })
}

func (d *TestDOM) findByLabelLocked(label string) *domNode {
	want := collapseSpace(label)
	var found *domNode
	// 1. <label for="id"> or wrapped <label>
	findNodeDFS(d.root, func(n *domNode) bool {
		if n.kind != kindElement || n.tag != "label" {
			return false
		}
		control := labelledControl(d.root, n)
		if control == nil || hiddenLabel(n, control) || labelText(d.root, n, control) != want {
			return false
		}
		found = control
		return true
	})
	// 2. aria-label fallback
	if found == nil {
		found = findNodeDFS(d.root, func(n *domNode) bool {
			return n.kind == kindElement && collapseSpace(n.attrs["aria-label"]) == want
		})
	}
	return found
}

// ByText finds the most specific element whose trimmed text equals text
// (falling back to substring match if no exact match exists).
func (d *TestDOM) ByText(text string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "text " + text}
	}
	return d.query(fmt.Sprintf("text=%q", text), func() *domNode { return d.findByTextLocked(text) })
}

func (d *TestDOM) findByTextLocked(text string) *domNode {
	var exact, partial []*domNode
	collectNodesDFS(d.root, func(n *domNode) bool {
		if n.kind != kindElement {
			return false
		}
		trimmed := strings.TrimSpace(nodeText(n))
		if trimmed == text {
			exact = append(exact, n)
			return false
		}
		if strings.Contains(trimmed, text) {
			partial = append(partial, n)
		}
		return false
	}, &[]*domNode{})

	var found *domNode
	if len(exact) > 0 {
		// Deepest match (last in pre-order DFS among equal-text ancestors).
		found = exact[len(exact)-1]
	} else if len(partial) > 0 {
		found = partial[len(partial)-1]
	}
	return found
}

// QueryAll returns all elements matching a CSS selector or an ARIA or semantic
// role, in document order.
//
// A selector is made of tags, *, #id, .class, [attr], and [attr=value] with the
// operators =, ^=, $=, *=, ~= and |=, joined by descendant and child (>)
// combinators, with commas between alternatives. Anything else, such as a
// pseudo-class, fails the test: it would find nothing, and a check that
// something is absent would always pass.
func (d *TestDOM) QueryAll(selectorOrRole string) []*TestEl {
	d.t.Helper()
	if d == nil || selectorOrRole == "" {
		return nil
	}
	if !d.requireSupportedSelector("QueryAll", selectorOrRole) {
		return nil
	}
	d.settle()
	gen := d.foreignDrawings()
	d.mu.RLock()
	defer d.mu.RUnlock()

	matches := d.matchAllLocked(selectorOrRole)
	out := make([]*TestEl, len(matches))
	for i, m := range matches {
		out[i] = &TestEl{t: d.t, dom: d, node: m, desc: selectorOrRole, drawings: gen, again: func() *domNode {
			// With another number of matches the same place may hold another thing.
			if now := d.matchAllLocked(selectorOrRole); len(now) == len(matches) {
				return now[i]
			}
			return nil
		}}
	}
	return out
}

func (d *TestDOM) matchAllLocked(selector string) []*domNode {
	var matches []*domNode
	collectNodesDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && matchSelectorOrRole(n, selector)
	}, &matches)
	return matches
}

// query finds one element with find, which runs under d.mu, once no other
// goroutine is drawing the page.
func (d *TestDOM) query(desc string, find func() *domNode) *TestEl {
	d.settle()
	gen := d.foreignDrawings()
	d.mu.RLock()
	defer d.mu.RUnlock()
	return &TestEl{t: d.t, dom: d, node: find(), desc: desc, drawings: gen, again: find}
}

// settle waits until no other goroutine is drawing the page; see Env.Flush.
func (d *TestDOM) settle() {
	if d != nil && d.env != nil {
		d.env.gate.wait(drawWaitLimit)
	}
}

func (d *TestDOM) foreignDrawings() uint64 {
	if d.env == nil {
		return 0
	}
	return d.env.gate.foreignDrawings()
}

func matchSelectorOrRole(n *domNode, q string) bool {
	q = strings.TrimSpace(q)
	if q == "" {
		return false
	}
	if strings.ContainsRune(q, ',') {
		for _, part := range splitSelectorList(q) {
			if matchComplexCSS(n, strings.TrimSpace(part)) {
				return true
			}
		}
		return false
	}
	return matchComplexCSS(n, q)
}

func matchSimpleCSS(n *domNode, q string) bool {
	if q == "" {
		return false
	}
	// Fast path for single-token selectors (no compound combinators).
	i := 0
	matchedAny := false
	for i < len(q) {
		switch q[i] {
		case '#':
			i++
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '#' && q[i] != '[' {
				i++
			}
			id := q[start:i]
			if id == "" || n.attrs["id"] != id {
				return false
			}
			matchedAny = true
		case '.':
			i++
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '#' && q[i] != '[' {
				i++
			}
			cls := q[start:i]
			if cls == "" || !slices.Contains(n.classes, cls) {
				return false
			}
			matchedAny = true
		case '[':
			sel, n2, ok := parseAttrSelector(q[i:])
			if !ok || !sel.matches(n) {
				return false
			}
			i += n2
			matchedAny = true
		default:
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '#' && q[i] != '[' {
				i++
			}
			tok := q[start:i]
			if tok == "" {
				return false
			}
			if tok == "*" {
				matchedAny = true
				continue
			}
			if n.tag != strings.ToLower(tok) && implicitRole(n) != tok {
				return false
			}
			matchedAny = true
		}
	}
	return matchedAny
}
