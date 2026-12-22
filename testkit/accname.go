//go:build !js || !wasm

package testkit

import "strings"

// This file computes accessible names as accname 1.2 does, for the parts a
// headless DOM can know. Placeholder, title and nested alt text are not read.

// accessibleNameLocked returns the accessible name of n: aria-labelledby,
// aria-label, a label element, alt, then content.
func accessibleNameLocked(root, n *domNode) string {
	if n == nil {
		return ""
	}
	if name := labelledByText(root, n); name != "" {
		return name
	}
	if name := collapseSpace(n.attrs["aria-label"]); name != "" {
		return name
	}
	if label, labelled := labelFor(root, n); labelled {
		if label == nil {
			return ""
		}
		return labelText(root, label, n)
	}
	if n.tag == "img" {
		return collapseSpace(n.attrs["alt"])
	}
	w := nameWalk{root: root}
	w.children(n)
	return w.text()
}

// labelFor returns the first label of n that is not hidden: one whose for names
// n, or else one around it. labelled reports whether n has any label at all.
// Browsers give a control whose labels are all hidden no name.
func labelFor(root, n *domNode) (label *domNode, labelled bool) {
	if id := n.attrs["id"]; id != "" {
		label = findNodeDFS(root, func(cand *domNode) bool {
			if cand.kind != kindElement || cand.tag != "label" || cand.attrs["for"] != id {
				return false
			}
			labelled = true
			return !hiddenLabel(cand, n)
		})
		if label != nil {
			return label, true
		}
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "label" {
			return p, true
		}
	}
	return nil, labelled
}

// labelledControl returns the control label names with for, or else the first
// one inside it.
func labelledControl(root, label *domNode) *domNode {
	if id := label.attrs["for"]; id != "" {
		if c := findNodeDFS(root, func(n *domNode) bool {
			return n.kind == kindElement && n.attrs["id"] == id
		}); c != nil {
			return c
		}
	}
	return findNodeDFS(label, func(n *domNode) bool {
		return n.kind == kindElement && (n.tag == "input" || n.tag == "textarea" || n.tag == "select" || n.tag == "button")
	})
}

// labelText returns the text label gives control. The control itself is left
// out, so a select inside its label does not add its options to its name.
func labelText(root, label, control *domNode) string {
	w := nameWalk{root: root, skip: control}
	w.element(label)
	return w.text()
}

// labelledByText joins the text of the elements n's aria-labelledby names. A
// hidden one is read in full, with the hidden text in it (accname step 2A).
func labelledByText(root, n *domNode) string {
	var parts []string
	for _, id := range strings.Fields(n.attrs["aria-labelledby"]) {
		target := findNodeDFS(root, func(cand *domNode) bool {
			return cand.kind == kindElement && cand.attrs["id"] == id
		})
		if target == nil {
			continue
		}
		w := nameWalk{root: root, labelledBy: true, readHidden: hiddenFrom(target, n)}
		w.element(target)
		if text := w.text(); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " ")
}

// nameWalk collects the text a subtree adds to an accessible name.
type nameWalk struct {
	root       *domNode
	skip       *domNode // the control being named, inside its own label
	labelledBy bool     // aria-labelledby is followed only once, so it cannot loop
	readHidden bool     // the walk began at a hidden element aria-labelledby names
	b          strings.Builder
}

func (w *nameWalk) text() string { return collapseSpace(w.b.String()) }

func (w *nameWalk) children(n *domNode) {
	for _, c := range n.children {
		w.node(c)
	}
}

func (w *nameWalk) node(n *domNode) {
	switch n.kind {
	case kindText:
		w.b.WriteString(n.text)
	case kindRoot, kindAnchor:
		w.children(n)
	case kindElement:
		if n == w.skip || neverRendered(n.tag) || (!w.readHidden && hiddenNode(n)) {
			return
		}
		w.element(n)
	}
}

// element adds n's own name or its content, without asking whether n is hidden.
func (w *nameWalk) element(n *domNode) {
	name := ""
	if !w.labelledBy {
		name = labelledByText(w.root, n)
	}
	if name == "" {
		name = collapseSpace(n.attrs["aria-label"])
	}
	if name == "" {
		w.children(n)
		return
	}
	// Chrome sets a name apart from the text around it.
	w.b.WriteByte(' ')
	w.b.WriteString(name)
	w.b.WriteByte(' ')
}

// hiddenNode reports whether n itself hides its subtree from assistive
// technology. hidden is a boolean attribute, so any value of it counts.
func hiddenNode(n *domNode) bool {
	if n.kind != kindElement {
		return false
	}
	return hasFlag(n, "hidden") || hasFlag(n, "inert") || strings.EqualFold(n.attrs["aria-hidden"], "true")
}

func hasFlag(n *domNode, name string) bool {
	_, ok := n.attrs[name]
	return ok || n.bools[name]
}

// hiddenLabel reports whether label gives control no name because it is hidden.
// aria-hidden and inert count only on the label itself: Chrome still takes the
// name from a label whose parent has them. Under a hidden parent it does not.
func hiddenLabel(label, control *domNode) bool {
	if containsNode(label, control) {
		return false
	}
	if hiddenNode(label) {
		return true
	}
	for n := label.parent; n != nil && !containsNode(n, control); n = n.parent {
		if hasFlag(n, "hidden") {
			return true
		}
	}
	return false
}

// hiddenFrom reports whether n is hidden while subject is not: n or an ancestor
// that does not also hold subject is hidden.
func hiddenFrom(n, subject *domNode) bool {
	for ; n != nil && !containsNode(n, subject); n = n.parent {
		if hiddenNode(n) {
			return true
		}
	}
	return false
}

func containsNode(n, inner *domNode) bool {
	for ; inner != nil; inner = inner.parent {
		if inner == n {
			return true
		}
	}
	return false
}

// neverRendered reports whether browsers never draw the content of tag.
func neverRendered(tag string) bool {
	switch tag {
	case "script", "style", "template", "noscript":
		return true
	}
	return false
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }
