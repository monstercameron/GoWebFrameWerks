package main

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

// Markup tables.
//
// In Go WebAssembly every call site costs code (and metadata), while string
// constants are almost free. Static copy and structure on this site are
// therefore written as small indented outlines and expanded at runtime into
// ordinary typed nodes with h.Elem, h.Attr and h.T: no innerHTML, no parsing
// of HTML, text is always escaped, and live parts are passed in as slots.
//
// Outline syntax, one node per line, two spaces of indent per level:
//
//	tag.class1.class2 key=value key=value Text content
//	@slot      inserts slots[n] where n is the slot's position (@0, @1, ...)
//	| text     adds a bare text node
//
// The tag defaults to div when the line starts with ".". Attribute values
// cannot contain spaces; write "~" for a space. Classes come from classReg.

var classReg = map[string]css.Sheet{}

// reg names a sheet for use in outlines and returns it unchanged.
func reg(name string, s css.Sheet) css.Sheet {
	classReg[name] = s
	return s
}

type mkNode struct {
	items []h.Item
	tag   string
	depth int
}

// mk expands an outline into nodes; slots fill the @n markers in order.
func mk(outline string, slots ...h.Item) h.Node {
	root := &mkNode{depth: -1}
	stack := []*mkNode{root}
	var build func(n *mkNode) h.Node
	build = func(n *mkNode) h.Node { return h.Elem(n.tag, n.items...) }
	closeTo := func(depth int) {
		for len(stack) > 1 && stack[len(stack)-1].depth >= depth {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			parent := stack[len(stack)-1]
			parent.items = append(parent.items, build(top))
		}
	}
	for _, line := range strings.Split(outline, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		depth := (len(line) - len(trimmed)) / 2
		closeTo(depth)
		parent := stack[len(stack)-1]
		switch trimmed[0] {
		case '@':
			if i := atoiSafe(trimmed[1:]); i >= 0 && i < len(slots) {
				parent.items = append(parent.items, slots[i])
			}
			continue
		case '|':
			parent.items = append(parent.items, h.T(strings.TrimSpace(trimmed[1:])))
			continue
		}
		head, text, _ := strings.Cut(trimmed, " ")
		n := &mkNode{depth: depth, tag: "div"}
		parts := strings.Split(head, ".")
		if parts[0] != "" {
			n.tag = parts[0]
		}
		for _, c := range parts[1:] {
			if s, ok := classReg[c]; ok {
				n.items = append(n.items, s)
			}
		}
		for text != "" {
			tok, rest, _ := strings.Cut(text, " ")
			eq := strings.IndexByte(tok, '=')
			if eq <= 0 || strings.ContainsAny(tok[:eq], ".,:!?") {
				break
			}
			n.items = append(n.items, h.Attr(tok[:eq], strings.ReplaceAll(tok[eq+1:], "~", " ")))
			text = rest
		}
		if text != "" {
			n.items = append(n.items, h.T(text))
		}
		stack = append(stack, n)
	}
	closeTo(0)
	if len(root.items) == 1 {
		if node, ok := root.items[0].(h.Node); ok {
			return node
		}
	}
	return h.Fragment(root.items...)
}

func atoiSafe(s string) int {
	n := 0
	if s == "" {
		return -1
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}
