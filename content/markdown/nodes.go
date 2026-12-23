package markdown

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// Nodes converts Markdown source to elements and document metadata. It works in
// the browser and on the server, and it needs no raw HTML: HTML in the source is
// shown as text.
//
// The syntax, the link rules, the heading IDs, the size limit and Meta are those
// of Render, with these differences. Bare URLs become links unless
// WithBareLinks turns that off. A code block can be reached with the keyboard, so
// that a reader can scroll a long line into view: it has tabindex="0",
// role="group" and a name, see WithCodeLabel. Formatting nested more than 256
// elements deep is dropped and its text is kept.
//
// Source larger than 4 MiB returns ErrTooLarge. The error of a ctx that is done
// is returned as it is. With an error the node renders nothing.
//
// The nodes do not change once they are built. Use Live for text that grows or
// is edited while it is shown.
func Nodes(ctx context.Context, src []byte, opts ...Option) (h.Node, Meta, error) {
	if err := ctx.Err(); err != nil {
		return h.None(), Meta{}, err
	}
	if len(src) > maxSourceBytes {
		return h.None(), Meta{}, ErrTooLarge
	}
	out := &nodeSink{}
	r := &renderer{cfg: newNodesConfig(opts), out: out, ids: newIDSet(nil)}
	for _, b := range parseBlocks(normalizeLines(string(src)), 0) {
		if err := ctx.Err(); err != nil {
			return h.None(), Meta{}, err
		}
		r.renderBlocks([]*block{b}, false)
	}
	nodes := out.finish()
	items := make([]h.Item, len(nodes))
	for i, n := range nodes {
		items[i] = staticNode(n)
	}
	return h.Fragment(items...), r.meta(), nil
}

// newNodesConfig returns the configuration of Nodes and Live, which link bare
// URLs unless an option says otherwise.
func newNodesConfig(opts []Option) config {
	cfg := newConfig(append([]Option{WithBareLinks(true)}, opts...))
	cfg.focusCode = true
	return cfg
}
