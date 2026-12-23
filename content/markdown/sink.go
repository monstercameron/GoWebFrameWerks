package markdown

import (
	"html"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// tagAttr is one attribute of an element, with its value unescaped.
type tagAttr struct{ name, value string }

// sink receives a document in order. open and close always come in pairs.
type sink interface {
	open(tag string, attrs []tagAttr)
	close(tag string)
	// void writes an element that has no content.
	void(tag string, attrs []tagAttr)
	text(s string)
	// newline separates blocks in HTML source. It is not content.
	newline()
}

// htmlSink writes the raw HTML that Render passes through sanitize.HTML. Every
// piece of text is escaped here, so raw HTML from the source is always shown as
// text.
type htmlSink struct{ sb strings.Builder }

func (s *htmlSink) open(tag string, attrs []tagAttr) {
	s.sb.WriteString("<" + tag)
	for _, a := range attrs {
		s.sb.WriteString(" " + a.name + `="` + html.EscapeString(a.value) + `"`)
	}
	s.sb.WriteByte('>')
}

func (s *htmlSink) close(tag string)                 { s.sb.WriteString("</" + tag + ">") }
func (s *htmlSink) void(tag string, attrs []tagAttr) { s.open(tag, attrs) }
func (s *htmlSink) text(t string)                    { s.sb.WriteString(html.EscapeString(t)) }
func (s *htmlSink) newline()                         { s.sb.WriteByte('\n') }

// maxTreeDepth bounds how deeply the elements of Nodes nest. Browsers stop at 512
// for a whole page. Deeper formatting is dropped and its text is kept.
const maxTreeDepth = 256

// node is one element, or a run of text when tag is empty. A node never changes
// after the sink has built it.
type node struct {
	tag   string
	text  string
	attrs []tagAttr
	kids  []*node
}

// nodeSink builds a tree of nodes. Neighboring pieces of text become one node.
type nodeSink struct {
	root    node
	stack   []*node // open elements, without the root
	skipped int     // open elements below maxTreeDepth
	buf     []byte
}

func (s *nodeSink) top() *node {
	if n := len(s.stack); n > 0 {
		return s.stack[n-1]
	}
	return &s.root
}

func (s *nodeSink) flush() {
	if len(s.buf) > 0 {
		s.add(&node{text: string(s.buf)})
		s.buf = s.buf[:0]
	}
}

func (s *nodeSink) add(n *node) {
	top := s.top()
	top.kids = append(top.kids, n)
}

func (s *nodeSink) open(tag string, attrs []tagAttr) {
	if len(s.stack) >= maxTreeDepth {
		s.skipped++
		return
	}
	s.flush()
	n := &node{tag: tag, attrs: attrs}
	s.add(n)
	s.stack = append(s.stack, n)
}

func (s *nodeSink) close(string) {
	if s.skipped > 0 {
		s.skipped--
		return
	}
	s.flush()
	s.stack = s.stack[:len(s.stack)-1]
}

func (s *nodeSink) void(tag string, attrs []tagAttr) {
	s.flush()
	s.add(&node{tag: tag, attrs: attrs})
}

func (s *nodeSink) text(t string) { s.buf = append(s.buf, t...) }
func (s *nodeSink) newline()      {}

// finish returns the top-level nodes.
func (s *nodeSink) finish() []*node {
	s.flush()
	return s.root.kids
}

// staticNode returns n and everything in it as h nodes.
func staticNode(n *node) h.Node {
	if n.tag == "" {
		return h.T(n.text)
	}
	items := make([]h.Item, 0, len(n.attrs)+len(n.kids))
	items = appendAttrs(items, n)
	for _, k := range n.kids {
		items = append(items, staticNode(k))
	}
	return h.Elem(n.tag, items...)
}

// appendAttrs adds the attributes of n to items. An image gets its src last: a
// browser may start to load it as soon as src is set, so loading="lazy" must be
// there first.
func appendAttrs(items []h.Item, n *node) []h.Item {
	var src h.Item
	for _, a := range n.attrs {
		if a.name == "src" {
			src = h.Attr(a.name, a.value)
			continue
		}
		items = append(items, h.Attr(a.name, a.value))
	}
	if src != nil {
		items = append(items, src)
	}
	return items
}
