package markdown

import (
	"context"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Live renders the Markdown that src returns, and follows it as it changes. It is
// for text that arrives in pieces, such as an answer while it streams in, and
// for a preview of text while it is edited:
//
//	answer := rx.New("")
//	view := markdown.Live(ctx, answer.Get, markdown.WithHeadingLevel(3))
//	// for each piece: answer.Update(func(s string) string { return s + piece })
//
// The elements are those of Nodes. A block that has not changed keeps its
// elements, so a selection, the focus and a scroll position inside it survive.
// The block that is growing is updated in place as well: a list keeps its earlier
// items, a table its earlier rows, and a code block that is not closed yet its
// pre element. Later text can also change what a block is, as "---" below a
// paragraph makes it a heading. Then that block is replaced, and the others stay.
//
// When src only gets longer, only its last blocks are parsed again. ctx must
// carry an rx.Owner, as the context of a component or a render callback does.
//
// When src exceeds 4 MiB, Live keeps showing the last text within the limit and
// reports ErrTooLarge once to the nearest error handler above it, such as
// h.ErrorBoundary. Live does not return Meta; call Nodes on the finished text
// for a table of contents.
func Live(ctx context.Context, src rx.Getter[string], opts ...Option) h.Node {
	if src == nil {
		return h.None()
	}
	doc := &liveDoc{cfg: newNodesConfig(opts), ids: newIDSet(nil)}
	list := newLiveList()
	tooLarge := false
	rx.WatchSync(ctx, func(t *rx.Track) {
		text := src(t)
		if len(text) > maxSourceBytes {
			if owner, ok := rx.OwnerFromContext(ctx); ok && !tooLarge {
				tooLarge = true
				owner.ReportError(ErrTooLarge)
			}
			return
		}
		tooLarge = false
		nodes, final := doc.update(text)
		list.set(nodes, final)
	})
	return list.node()
}

// liveDoc parses a source that mostly grows at its end. Blocks that no added text
// can change are parsed once.
type liveDoc struct {
	cfg  config
	src  string
	done []*node // elements of the final blocks
	off  int     // where the source of the other blocks starts
	ids  *idSet  // heading IDs of the final blocks
}

// update returns the top-level elements for src and how many of them, from the
// start, are final.
func (d *liveDoc) update(src string) ([]*node, int) {
	if !strings.HasPrefix(src, d.src) {
		*d = liveDoc{cfg: d.cfg, ids: newIDSet(nil)}
	}
	d.src = src
	tail := src[d.off:]
	lines := normalizeLines(tail)
	blocks := parseBlocks(lines, 0)
	final := finalBlocks(blocks, len(lines))
	if final > 0 {
		// The full slice expression keeps the slice of an earlier update intact.
		d.done = append(d.done[:len(d.done):len(d.done)], d.render(blocks[:final], d.ids)...)
		d.off += lineOffset(tail, blocks[final].line)
	}
	// Headings after the final blocks may still change, so their IDs are taken in
	// a set of their own.
	open := d.render(blocks[final:], newIDSet(d.ids))
	return append(d.done[:len(d.done):len(d.done)], open...), len(d.done)
}

func (d *liveDoc) render(blocks []*block, ids *idSet) []*node {
	out := &nodeSink{}
	r := &renderer{cfg: d.cfg, out: out, ids: ids}
	r.renderBlocks(blocks, false)
	return out.finish()
}

// finalBlocks returns how many blocks, from the start, stay the same whatever is
// added to the source. The parser looks no further than the first line of what
// follows a block, so a block is final once that line is complete, which is when
// another line follows it. Blocks that came from one parser step share a line and
// stay together.
func finalBlocks(blocks []*block, lines int) int {
	for i := len(blocks) - 1; i > 0; i-- {
		if blocks[i].line != blocks[i-1].line && blocks[i].line < lines-1 {
			return i
		}
	}
	return 0
}

// lineOffset returns the byte offset of line n of src, with the line endings that
// normalizeLines knows.
func lineOffset(src string, n int) int {
	i := 0
	for ; n > 0; n-- {
		i += strings.IndexAny(src[i:], "\r\n") + 1
		if src[i-1] == '\r' && i < len(src) && src[i] == '\n' {
			i++
		}
	}
	return i
}

// liveNode is one element or text of a liveList. Its id is its key: a changed
// node that keeps its id is updated in place, and one with a new id is replaced.
type liveNode struct {
	id uint64
	n  *node
	// live nodes are bound to their row, so they can be updated. The others are
	// rendered once, which costs less, and are replaced if they change after all.
	live bool
}

// liveList keeps the children of one element, or the top-level elements.
type liveList struct {
	items  []liveNode
	lastID uint64
	rows   *rx.KeyedList[uint64, liveNode]
}

func newLiveList() *liveList {
	return &liveList{rows: rx.NewKeyedListEqual(nil,
		func(it liveNode) uint64 { return it.id },
		func(a, b liveNode) bool { return a.n == b.n },
	)}
}

// set replaces the nodes of the list. Nodes that are equal to the ones before
// keep their id, from both ends, so an edit in the middle leaves what follows it
// alone. Nodes between them keep their id when they can be updated in place. New
// nodes from index final on are live.
func (l *liveList) set(nodes []*node, final int) {
	old := l.items
	limit := min(len(old), len(nodes))
	head := 0
	for head < limit && equalNodes(old[head].n, nodes[head]) {
		head++
	}
	if head == len(old) && head == len(nodes) {
		return
	}
	tail := 0
	for tail < limit-head && equalNodes(old[len(old)-1-tail].n, nodes[len(nodes)-1-tail]) {
		tail++
	}
	items := make([]liveNode, 0, len(nodes))
	items = append(items, old[:head]...)
	for i := head; i < len(nodes)-tail; i++ {
		if i < len(old)-tail && old[i].live && sameShape(old[i].n, nodes[i]) {
			items = append(items, liveNode{id: old[i].id, n: nodes[i], live: true})
			continue
		}
		l.lastID++
		items = append(items, liveNode{id: l.lastID, n: nodes[i], live: i >= final})
	}
	l.items = append(items, old[len(old)-tail:]...)
	l.rows.SetAll(l.items)
}

func (l *liveList) node() h.Node {
	return h.For(l.rows, func(ctx context.Context, item rx.Read[liveNode], _ rx.Read[int]) h.Node {
		return renderLiveNode(ctx, item)
	})
}

func renderLiveNode(ctx context.Context, item rx.Read[liveNode]) h.Node {
	first := item.Peek()
	n := first.n
	if !first.live || isVoid(n.tag) {
		return staticNode(n)
	}
	if n.tag == "" {
		return h.Text(func(t *rx.Track) string { return item.Get(t).n.text })
	}
	items := make([]h.Item, 0, len(n.attrs)+1)
	for _, a := range n.attrs {
		if !isBoundAttr(a.name) {
			items = append(items, h.Attr(a.name, a.value))
			continue
		}
		items = append(items, h.BindAttr(a.name, func(t *rx.Track) string {
			return item.Get(t).n.attr(a.name)
		}))
	}
	if n.tag == "code" {
		// Code holds nothing but text, so one text node is enough.
		items = append(items, h.Text(func(t *rx.Track) string { return item.Get(t).n.onlyText() }))
		return h.Elem(n.tag, items...)
	}
	kids := newLiveList()
	rx.WatchSync(ctx, func(t *rx.Track) { kids.set(item.Get(t).n.kids, 0) })
	return h.Elem(n.tag, append(items, kids.node())...)
}

// attr returns the value of the named attribute, or "".
func (n *node) attr(name string) string {
	for _, a := range n.attrs {
		if a.name == name {
			return a.value
		}
	}
	return ""
}

// onlyText returns the text of a node that holds no elements.
func (n *node) onlyText() string {
	if len(n.kids) == 0 {
		return ""
	}
	return n.kids[0].text
}

func isVoid(tag string) bool { return tag == "br" || tag == "hr" || tag == "img" }

// isBoundAttr lists the attributes that follow the text of a growing block: the
// ID of a heading and the link to it, the address of a bare link, and the name of
// a code block whose info string is not complete yet.
func isBoundAttr(name string) bool {
	return name == "id" || name == "href" || name == "aria-label"
}

func equalNodes(a, b *node) bool {
	return a == b || a.tag == b.tag && a.text == b.text &&
		slices.Equal(a.attrs, b.attrs) && slices.EqualFunc(a.kids, b.kids, equalNodes)
}

// sameShape reports whether a rendered as a live node can be updated to b.
func sameShape(a, b *node) bool {
	return a.tag == b.tag && !isVoid(a.tag) && slices.EqualFunc(a.attrs, b.attrs, func(x, y tagAttr) bool {
		return x.name == y.name && (x.value == y.value || isBoundAttr(x.name))
	})
}
