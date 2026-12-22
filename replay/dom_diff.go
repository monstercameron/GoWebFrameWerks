package replay

import (
	"strings"
	"unicode/utf8"
)

// Limits for DiffHTML. They bound the work a replay file from someone else can
// cause: the HTML is parsed by a small tokenizer, so depth and node count are
// checked before any tree is built.
const (
	// MaxDiffHTMLBytes is the largest HTML document DiffHTML accepts per side.
	MaxDiffHTMLBytes = 1 << 20
	// MaxDiffDepth is the deepest element nesting DiffHTML accepts.
	MaxDiffDepth = 128
	// MaxDiffNodes is the most nodes DiffHTML builds per side.
	MaxDiffNodes = 20_000
	// MaxDiffChanges is the default cap on the changes DiffHTML lists.
	MaxDiffChanges = 20
	// maxDiffValueBytes caps each text, attribute and path value in a change.
	maxDiffValueBytes = 200
)

// DOMChange is one structural difference between the expected and the actual DOM.
type DOMChange struct {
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

// DOMDiff is a capped structural comparison of two serialized DOM trees.
type DOMDiff struct {
	// Equal reports that the trees have the same structure, attributes and text.
	Equal bool `json:"equal"`
	// Added, Removed and Changed count every difference, including ones past the cap.
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Changed int `json:"changed"`
	// Changes lists the first differences in document order, at most the cap.
	Changes []DOMChange `json:"changes,omitempty"`
	// Truncated reports that more differences exist than Changes holds.
	Truncated bool `json:"truncated,omitempty"`
	// Error explains why the trees could not be compared (for example, the
	// input exceeded a limit). When set, the other fields are zero.
	Error string `json:"error,omitempty"`
}

// domNode is a parsed element or text node. Text nodes have an empty tag.
type domNode struct {
	tag   string
	text  string
	attrs []domAttr
	pos   int // 1-based index among element siblings, for :nth-child
	kids  []*domNode
}

type domAttr struct {
	name, value string
}

var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// DiffHTML compares the expected HTML want with the actual HTML got and lists up
// to maxChanges structural differences. A maxChanges below 1 uses MaxDiffChanges.
// It never executes anything in the input; it only tokenizes it.
func DiffHTML(want, got string, maxChanges int) DOMDiff {
	if maxChanges < 1 {
		maxChanges = MaxDiffChanges
	}
	wantRoot, err := parseDOM(want)
	if err != nil {
		return DOMDiff{Error: "expected HTML: " + err.Error()}
	}
	gotRoot, err := parseDOM(got)
	if err != nil {
		return DOMDiff{Error: "actual HTML: " + err.Error()}
	}
	d := &domDiffer{max: maxChanges}
	d.compareChildren(wantRoot, gotRoot, "")
	d.res.Equal = d.res.Added == 0 && d.res.Removed == 0 && d.res.Changed == 0
	d.res.Truncated = len(d.res.Changes) < d.res.Added+d.res.Removed+d.res.Changed
	return d.res
}

type domDiffer struct {
	max int
	res DOMDiff
}

func (d *domDiffer) add(c DOMChange) {
	if len(d.res.Changes) < d.max {
		d.res.Changes = append(d.res.Changes, c)
	}
}

// compareChildren pairs children by position. A pair with the same tag is
// compared in place; a mismatch counts as one removal and one addition.
func (d *domDiffer) compareChildren(want, got *domNode, parent string) {
	wk, gk := elementKids(want), elementKids(got)
	n := min(len(wk), len(gk))
	for i := range n {
		w, g := wk[i], gk[i]
		path := childPath(parent, g.tag, g.pos)
		if w.tag != g.tag {
			d.res.Removed++
			d.add(DOMChange{Op: "removed", Path: childPath(parent, w.tag, w.pos), Node: w.tag, Want: outerTag(w)})
			d.res.Added++
			d.add(DOMChange{Op: "added", Path: path, Node: g.tag, Got: outerTag(g)})
			continue
		}
		d.compareAttrs(w, g, path)
		d.compareText(w, g, path)
		d.compareChildren(w, g, path)
	}
	for _, w := range wk[n:] {
		d.countSubtree(w, "removed", childPath(parent, w.tag, w.pos))
	}
	for _, g := range gk[n:] {
		d.countSubtree(g, "added", childPath(parent, g.tag, g.pos))
	}
}

// compareText compares the direct text of an element (its text children joined).
func (d *domDiffer) compareText(w, g *domNode, path string) {
	wt, gt := directText(w), directText(g)
	if wt == gt {
		return
	}
	d.res.Changed++
	d.add(DOMChange{Op: "changed", Path: path, Node: g.tag, Want: clip(wt), Got: clip(gt)})
}

func (d *domDiffer) compareAttrs(w, g *domNode, path string) {
	wa := attrMap(w)
	ga := attrMap(g)
	seen := make(map[string]bool, len(wa))
	for _, a := range w.attrs {
		seen[a.name] = true
		gv, ok := ga[a.name]
		if ok && gv == a.value {
			continue
		}
		d.res.Changed++
		d.add(DOMChange{Op: "changed", Path: path, Node: g.tag, Attr: a.name, Want: clip(a.value), Got: clip(gv)})
	}
	for _, a := range g.attrs {
		if seen[a.name] {
			continue
		}
		d.res.Changed++
		d.add(DOMChange{Op: "changed", Path: path, Node: g.tag, Attr: a.name, Got: clip(a.value)})
	}
}

// countSubtree reports every element under n as added or removed.
func (d *domDiffer) countSubtree(n *domNode, op, path string) {
	if op == "added" {
		d.res.Added++
	} else {
		d.res.Removed++
	}
	c := DOMChange{Op: op, Path: path, Node: n.tag}
	if op == "added" {
		c.Got = outerTag(n)
	} else {
		c.Want = outerTag(n)
	}
	d.add(c)
	for _, k := range elementKids(n) {
		d.countSubtree(k, op, childPath(path, k.tag, k.pos))
	}
}

// elementKids returns the element children of n, skipping text nodes so that
// whitespace between tags does not produce differences.
func elementKids(n *domNode) []*domNode {
	out := make([]*domNode, 0, len(n.kids))
	for _, k := range n.kids {
		if k.tag != "" {
			out = append(out, k)
		}
	}
	return out
}

func directText(n *domNode) string {
	var b strings.Builder
	for _, k := range n.kids {
		if k.tag == "" {
			b.WriteString(k.text)
		}
	}
	return b.String()
}

func attrMap(n *domNode) map[string]string {
	m := make(map[string]string, len(n.attrs))
	for _, a := range n.attrs {
		m[a.name] = a.value
	}
	return m
}

func childPath(parent, tag string, pos int) string {
	seg := tag + ":nth-child(" + itoa(pos) + ")"
	if parent == "" {
		return seg
	}
	return parent + " > " + seg
}

func outerTag(n *domNode) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(n.tag)
	b.WriteByte('>')
	return b.String()
}

func clip(s string) string {
	if len(s) <= maxDiffValueBytes {
		return s
	}
	end := maxDiffValueBytes
	for end > maxDiffValueBytes-utf8.UTFMax && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func itoa(n int) string {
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

// parseDOM builds a tree from HTML. It is deliberately small: it understands
// start and end tags, quoted and bare attributes, void elements, comments,
// doctypes and raw-text script and style blocks. Input produced by the
// framework's serializers and by browsers' outerHTML is well formed.
func parseDOM(html string) (*domNode, error) {
	if len(html) > MaxDiffHTMLBytes {
		return nil, domParseErr("input exceeds MaxDiffHTMLBytes")
	}
	root := &domNode{}
	stack := []*domNode{root}
	nodes := 0
	elemCount := make(map[*domNode]int)
	i := 0
	for i < len(html) {
		lt := strings.IndexByte(html[i:], '<')
		if lt < 0 {
			appendText(stack[len(stack)-1], html[i:])
			break
		}
		if lt > 0 {
			appendText(stack[len(stack)-1], html[i:i+lt])
		}
		i += lt
		rest := html[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			end := strings.Index(rest, "-->")
			if end < 0 {
				return nil, domParseErr("unterminated comment")
			}
			i += end + 3
		case strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return nil, domParseErr("unterminated declaration")
			}
			i += end + 1
		case strings.HasPrefix(rest, "</"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return nil, domParseErr("unterminated end tag")
			}
			name := strings.ToLower(strings.TrimSpace(rest[2:end]))
			i += end + 1
			stack = closeTag(stack, name)
		case len(rest) > 1 && isTagStart(rest[1]):
			n, selfClose, used, err := parseStartTag(rest)
			if err != nil {
				return nil, err
			}
			i += used
			nodes++
			if nodes > MaxDiffNodes {
				return nil, domParseErr("node count exceeds MaxDiffNodes")
			}
			parent := stack[len(stack)-1]
			elemCount[parent]++
			n.pos = elemCount[parent]
			parent.kids = append(parent.kids, n)
			if selfClose || voidElements[n.tag] {
				continue
			}
			if n.tag == "script" || n.tag == "style" {
				closing := indexEndTag(html[i:], n.tag)
				if closing < 0 {
					return nil, domParseErr("unterminated " + n.tag + " block")
				}
				appendText(n, html[i:i+closing])
				i += closing
				gt := strings.IndexByte(html[i:], '>')
				if gt < 0 {
					return nil, domParseErr("unterminated end tag")
				}
				i += gt + 1
				continue
			}
			if len(stack) >= MaxDiffDepth {
				return nil, domParseErr("element nesting exceeds MaxDiffDepth")
			}
			stack = append(stack, n)
		default:
			// A lone "<" is text.
			appendText(stack[len(stack)-1], "<")
			i++
		}
	}
	return root, nil
}

// indexEndTag returns the offset of the first "</tag" in s, ignoring ASCII case,
// or -1. It compares bytes in place: searching a lower-cased copy would give
// offsets into a string whose length can differ from s.
func indexEndTag(s, tag string) int {
	for off := 0; ; {
		i := strings.Index(s[off:], "</")
		if i < 0 {
			return -1
		}
		off += i
		if hasFoldPrefix(s[off+2:], tag) {
			return off
		}
		off += 2
	}
}

func isTagStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// closeTag pops the stack to the nearest open element named name. An end tag
// with no matching open element is ignored.
func closeTag(stack []*domNode, name string) []*domNode {
	for j := len(stack) - 1; j > 0; j-- {
		if stack[j].tag == name {
			return stack[:j]
		}
	}
	return stack
}

// appendText adds text to parent, merging adjacent text and trimming runs of
// whitespace so that serializer differences in whitespace do not count.
func appendText(parent *domNode, s string) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return
	}
	if k := len(parent.kids); k > 0 && parent.kids[k-1].tag == "" {
		parent.kids[k-1].text += " " + s
		return
	}
	parent.kids = append(parent.kids, &domNode{text: s})
}

// parseStartTag parses "<name attr=value ...>" at the start of s. It returns the
// node, whether the tag was self-closing, and how many bytes it consumed.
func parseStartTag(s string) (*domNode, bool, int, error) {
	j := 1
	for j < len(s) && isNameChar(s[j]) {
		j++
	}
	n := &domNode{tag: strings.ToLower(s[1:j])}
	for {
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		if j >= len(s) {
			return nil, false, 0, domParseErr("unterminated start tag")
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
		for j < len(s) && !isSpace(s[j]) && s[j] != '=' && s[j] != '>' && s[j] != '/' {
			j++
		}
		name := strings.ToLower(s[start:j])
		value := ""
		k := j
		for k < len(s) && isSpace(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '=' {
			k++
			for k < len(s) && isSpace(s[k]) {
				k++
			}
			if k < len(s) && (s[k] == '"' || s[k] == '\'') {
				q := s[k]
				end := strings.IndexByte(s[k+1:], q)
				if end < 0 {
					return nil, false, 0, domParseErr("unterminated attribute value")
				}
				value = s[k+1 : k+1+end]
				j = k + 1 + end + 1
			} else {
				vs := k
				for k < len(s) && !isSpace(s[k]) && s[k] != '>' {
					k++
				}
				value = s[vs:k]
				j = k
			}
		}
		if name != "" {
			n.attrs = append(n.attrs, domAttr{name: name, value: value})
		}
	}
}

func isNameChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == ':'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

type domParseErr string

func (e domParseErr) Error() string { return string(e) }
