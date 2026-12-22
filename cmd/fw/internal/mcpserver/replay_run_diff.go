package mcpserver

// This file mirrors replay/dom_diff.go. The fw CLI is built against the pinned
// framework release, which predates the structural diff, so the diff is kept
// here as well. Change both files together.

import (
	"strings"
)

// Limits for replayRunDiffHTML. They bound the work a replay file from someone else can
// cause: the HTML is parsed by a small tokenizer, so depth and node count are
// checked before any tree is built.
const (
	// rrMaxHTMLBytes is the largest HTML document replayRunDiffHTML accepts per side.
	rrMaxHTMLBytes = 1 << 20
	// rrMaxDepth is the deepest element nesting replayRunDiffHTML accepts.
	rrMaxDepth = 128
	// rrMaxNodes is the most nodes replayRunDiffHTML builds per side.
	rrMaxNodes = 20_000
	// rrMaxChanges is the default cap on the changes replayRunDiffHTML lists.
	rrMaxChanges = 20
	// rrMaxValueBytes caps each text, attribute and path value in a change.
	rrMaxValueBytes = 200
)

// replayRunChange is one structural difference between the expected and the actual DOM.
type replayRunChange struct {
	// Op is "added", "removed" or "changed".
	Op string `json:"op"`
	// Path is a CSS selector that locates the node in the actual DOM (or in the
	// expected DOM for "removed"), built from tag names and :nth-child indexes.
	Path string `json:"path"`
	// Node is the element tag for node-level changes, empty for text.
	Node string `json:"node,omitempty"`
	// Attr names the attribute for an attribute change.
	Attr string `json:"attr,omitempty"`
	// Want is the expected text, attribute value or outer tag.
	Want string `json:"want,omitempty"`
	// Got is the actual text, attribute value or outer tag.
	Got string `json:"got,omitempty"`
}

// replayRunDiff is a capped structural comparison of two serialized DOM trees.
type replayRunDiff struct {
	// Equal reports that the trees have the same structure, attributes and text.
	Equal bool `json:"equal"`
	// Added, Removed and Changed count every difference, including ones past the cap.
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Changed int `json:"changed"`
	// Changes lists the first differences in document order, at most the cap.
	Changes []replayRunChange `json:"changes,omitempty"`
	// Truncated reports that more differences exist than Changes holds.
	Truncated bool `json:"truncated,omitempty"`
	// Error explains why the trees could not be compared (for example, the
	// input exceeded a limit). When set, the other fields are zero.
	Error string `json:"error,omitempty"`
}

// rrNode is a parsed element or text node. Text nodes have an empty tag.
type rrNode struct {
	tag   string
	text  string
	attrs []rrAttr
	pos   int // 1-based index among element siblings, for :nth-child
	kids  []*rrNode
}

type rrAttr struct {
	name, value string
}

var rrVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// replayRunDiffHTML compares the expected HTML want with the actual HTML got and lists up
// to maxChanges structural differences. A maxChanges below 1 uses rrMaxChanges.
// It never executes anything in the input; it only tokenizes it.
func replayRunDiffHTML(want, got string, maxChanges int) replayRunDiff {
	if maxChanges < 1 {
		maxChanges = rrMaxChanges
	}
	wantRoot, err := rrParse(want)
	if err != nil {
		return replayRunDiff{Error: "expected HTML: " + err.Error()}
	}
	gotRoot, err := rrParse(got)
	if err != nil {
		return replayRunDiff{Error: "actual HTML: " + err.Error()}
	}
	d := &rrDiffer{max: maxChanges}
	d.compareChildren(wantRoot, gotRoot, "")
	d.res.Equal = d.res.Added == 0 && d.res.Removed == 0 && d.res.Changed == 0
	d.res.Truncated = len(d.res.Changes) < d.res.Added+d.res.Removed+d.res.Changed
	return d.res
}

type rrDiffer struct {
	max int
	res replayRunDiff
}

func (d *rrDiffer) add(c replayRunChange) {
	if len(d.res.Changes) < d.max {
		d.res.Changes = append(d.res.Changes, c)
	}
}

// compareChildren pairs children by position. A pair with the same tag is
// compared in place; a mismatch counts as one removal and one addition.
func (d *rrDiffer) compareChildren(want, got *rrNode, parent string) {
	wk, gk := rrElementKids(want), rrElementKids(got)
	n := min(len(wk), len(gk))
	for i := range n {
		w, g := wk[i], gk[i]
		path := rrChildPath(parent, g.tag, g.pos)
		if w.tag != g.tag {
			d.res.Removed++
			d.add(replayRunChange{Op: "removed", Path: rrChildPath(parent, w.tag, w.pos), Node: w.tag, Want: rrOuterTag(w)})
			d.res.Added++
			d.add(replayRunChange{Op: "added", Path: path, Node: g.tag, Got: rrOuterTag(g)})
			continue
		}
		d.compareAttrs(w, g, path)
		d.compareText(w, g, path)
		d.compareChildren(w, g, path)
	}
	for _, w := range wk[n:] {
		d.countSubtree(w, "removed", rrChildPath(parent, w.tag, w.pos))
	}
	for _, g := range gk[n:] {
		d.countSubtree(g, "added", rrChildPath(parent, g.tag, g.pos))
	}
}

// compareText compares the direct text of an element (its text children joined).
func (d *rrDiffer) compareText(w, g *rrNode, path string) {
	wt, gt := rrDirectText(w), rrDirectText(g)
	if wt == gt {
		return
	}
	d.res.Changed++
	d.add(replayRunChange{Op: "changed", Path: path, Node: g.tag, Want: rrClip(wt), Got: rrClip(gt)})
}

func (d *rrDiffer) compareAttrs(w, g *rrNode, path string) {
	wa := rrAttrMap(w)
	ga := rrAttrMap(g)
	seen := make(map[string]bool, len(wa))
	for _, a := range w.attrs {
		seen[a.name] = true
		gv, ok := ga[a.name]
		if ok && gv == a.value {
			continue
		}
		d.res.Changed++
		d.add(replayRunChange{Op: "changed", Path: path, Node: g.tag, Attr: a.name, Want: rrClip(a.value), Got: rrClip(gv)})
	}
	for _, a := range g.attrs {
		if seen[a.name] {
			continue
		}
		d.res.Changed++
		d.add(replayRunChange{Op: "changed", Path: path, Node: g.tag, Attr: a.name, Got: rrClip(a.value)})
	}
}

// countSubtree reports every element under n as added or removed.
func (d *rrDiffer) countSubtree(n *rrNode, op, path string) {
	if op == "added" {
		d.res.Added++
	} else {
		d.res.Removed++
	}
	c := replayRunChange{Op: op, Path: path, Node: n.tag}
	if op == "added" {
		c.Got = rrOuterTag(n)
	} else {
		c.Want = rrOuterTag(n)
	}
	d.add(c)
	for _, k := range rrElementKids(n) {
		d.countSubtree(k, op, rrChildPath(path, k.tag, k.pos))
	}
}

// rrElementKids returns the element children of n, skipping text nodes so that
// whitespace between tags does not produce differences.
func rrElementKids(n *rrNode) []*rrNode {
	out := make([]*rrNode, 0, len(n.kids))
	for _, k := range n.kids {
		if k.tag != "" {
			out = append(out, k)
		}
	}
	return out
}

func rrDirectText(n *rrNode) string {
	var b strings.Builder
	for _, k := range n.kids {
		if k.tag == "" {
			b.WriteString(k.text)
		}
	}
	return b.String()
}

func rrAttrMap(n *rrNode) map[string]string {
	m := make(map[string]string, len(n.attrs))
	for _, a := range n.attrs {
		m[a.name] = a.value
	}
	return m
}

func rrChildPath(parent, tag string, pos int) string {
	seg := tag + ":nth-child(" + rrItoa(pos) + ")"
	if parent == "" {
		return seg
	}
	return parent + " > " + seg
}

func rrOuterTag(n *rrNode) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(n.tag)
	b.WriteByte('>')
	return b.String()
}

func rrClip(s string) string {
	if len(s) <= rrMaxValueBytes {
		return s
	}
	return s[:rrMaxValueBytes]
}

func rrItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// rrParse builds a tree from HTML. It is deliberately small: it understands
// start and end tags, quoted and bare attributes, void elements, comments,
// doctypes and raw-text script and style blocks. Input produced by the
// framework's serializers and by browsers' outerHTML is well formed.
func rrParse(html string) (*rrNode, error) {
	if len(html) > rrMaxHTMLBytes {
		return nil, rrParseErr("input exceeds rrMaxHTMLBytes")
	}
	root := &rrNode{}
	stack := []*rrNode{root}
	nodes := 0
	elemCount := make(map[*rrNode]int)
	i := 0
	for i < len(html) {
		lt := strings.IndexByte(html[i:], '<')
		if lt < 0 {
			rrAppendText(stack[len(stack)-1], html[i:])
			break
		}
		if lt > 0 {
			rrAppendText(stack[len(stack)-1], html[i:i+lt])
		}
		i += lt
		rest := html[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			end := strings.Index(rest, "-->")
			if end < 0 {
				return nil, rrParseErr("unterminated comment")
			}
			i += end + 3
		case strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return nil, rrParseErr("unterminated declaration")
			}
			i += end + 1
		case strings.HasPrefix(rest, "</"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return nil, rrParseErr("unterminated end tag")
			}
			name := strings.ToLower(strings.TrimSpace(rest[2:end]))
			i += end + 1
			stack = rrCloseTag(stack, name)
		case len(rest) > 1 && rrIsTagStart(rest[1]):
			n, selfClose, used, err := rrParseStartTag(rest)
			if err != nil {
				return nil, err
			}
			i += used
			nodes++
			if nodes > rrMaxNodes {
				return nil, rrParseErr("node count exceeds rrMaxNodes")
			}
			parent := stack[len(stack)-1]
			elemCount[parent]++
			n.pos = elemCount[parent]
			parent.kids = append(parent.kids, n)
			if selfClose || rrVoidElements[n.tag] {
				continue
			}
			if n.tag == "script" || n.tag == "style" {
				closing := strings.Index(strings.ToLower(html[i:]), "</"+n.tag)
				if closing < 0 {
					return nil, rrParseErr("unterminated " + n.tag + " block")
				}
				rrAppendText(n, html[i:i+closing])
				i += closing
				gt := strings.IndexByte(html[i:], '>')
				if gt < 0 {
					return nil, rrParseErr("unterminated end tag")
				}
				i += gt + 1
				continue
			}
			if len(stack) >= rrMaxDepth {
				return nil, rrParseErr("element nesting exceeds rrMaxDepth")
			}
			stack = append(stack, n)
		default:
			// A lone "<" is text.
			rrAppendText(stack[len(stack)-1], "<")
			i++
		}
	}
	return root, nil
}

func rrIsTagStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// rrCloseTag pops the stack to the nearest open element named name. An end tag
// with no matching open element is ignored.
func rrCloseTag(stack []*rrNode, name string) []*rrNode {
	for j := len(stack) - 1; j > 0; j-- {
		if stack[j].tag == name {
			return stack[:j]
		}
	}
	return stack
}

// rrAppendText adds text to parent, merging adjacent text and trimming runs of
// whitespace so that serializer differences in whitespace do not count.
func rrAppendText(parent *rrNode, s string) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return
	}
	if k := len(parent.kids); k > 0 && parent.kids[k-1].tag == "" {
		parent.kids[k-1].text += " " + s
		return
	}
	parent.kids = append(parent.kids, &rrNode{text: s})
}

// rrParseStartTag parses "<name attr=value ...>" at the start of s. It returns the
// node, whether the tag was self-closing, and how many bytes it consumed.
func rrParseStartTag(s string) (*rrNode, bool, int, error) {
	j := 1
	for j < len(s) && rrIsNameChar(s[j]) {
		j++
	}
	n := &rrNode{tag: strings.ToLower(s[1:j])}
	for {
		for j < len(s) && rrIsSpace(s[j]) {
			j++
		}
		if j >= len(s) {
			return nil, false, 0, rrParseErr("unterminated start tag")
		}
		switch s[j] {
		case '>':
			return n, false, j + 1, nil
		case '/':
			if j+1 < len(s) && s[j+1] == '>' {
				return n, true, j + 2, nil
			}
			j++
			continue
		}
		start := j
		for j < len(s) && !rrIsSpace(s[j]) && s[j] != '=' && s[j] != '>' && s[j] != '/' {
			j++
		}
		name := strings.ToLower(s[start:j])
		value := ""
		k := j
		for k < len(s) && rrIsSpace(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '=' {
			k++
			for k < len(s) && rrIsSpace(s[k]) {
				k++
			}
			if k < len(s) && (s[k] == '"' || s[k] == '\'') {
				q := s[k]
				end := strings.IndexByte(s[k+1:], q)
				if end < 0 {
					return nil, false, 0, rrParseErr("unterminated attribute value")
				}
				value = s[k+1 : k+1+end]
				j = k + 1 + end + 1
			} else {
				vs := k
				for k < len(s) && !rrIsSpace(s[k]) && s[k] != '>' {
					k++
				}
				value = s[vs:k]
				j = k
			}
		}
		if name != "" {
			n.attrs = append(n.attrs, rrAttr{name: name, value: value})
		}
	}
}

func rrIsNameChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == ':'
}

func rrIsSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

type rrParseErr string

func (e rrParseErr) Error() string { return string(e) }
