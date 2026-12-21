//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/simdfast"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var devOwnerDOMSeq atomic.Uint64

func registerDevOwnerDOM(owner *rx.Owner, domNode js.Value, tag string) {
	if !devhook.Enabled || owner == nil || tag == "" || jsNil(domNode) {
		return
	}
	id := devOwnerDOMSeq.Add(1) + 1
	devhook.RegisterOwnerDOM(domNode, devhook.OwnerMeta{
		ID:   id,
		Name: "<" + tag + ">",
	})
	owner.OnCleanup(func() {
		devhook.UnregisterOwnerDOM(domNode)
	})
}

func notifyDevDOMUpdate(el js.Value, label string) {
	if !devhook.Enabled || jsNil(el) {
		return
	}
	if el.Get("nodeType").Int() == 3 {
		el = el.Get("parentElement")
		if jsNil(el) {
			return
		}
	}
	devhook.NotifyDOMUpdate(el, label)
}

// htmlBuf is a reusable byte buffer for synchronous template HTML serialization.
// Unlike strings.Builder.Reset() (which discards the backing slice on every reset),
// htmlBuf retains its capacity across mounts and exposes a temporary unsafe.String
// view solely for synchronous syscall/js DOM calls before returning to the free list.
type htmlBuf struct {
	buf []byte
}

func (b *htmlBuf) grow(need int) {
	if cap(b.buf)-len(b.buf) >= need {
		return
	}
	newCap := cap(b.buf)*2 + need
	if newCap < 4096 {
		newCap = 4096
	}
	nb := make([]byte, len(b.buf), newCap)
	copy(nb, b.buf)
	b.buf = nb
}

func (b *htmlBuf) writeByte(c byte) {
	b.buf = append(b.buf, c)
}

func (b *htmlBuf) writeString(s string) {
	b.buf = append(b.buf, s...)
}

func (b *htmlBuf) writeOpenTag(tag string) {
	n := len(b.buf)
	need := n + len(tag) + 1
	if need <= cap(b.buf) {
		buf := b.buf[:need]
		buf[n] = '<'
		copy(buf[n+1:], tag)
		b.buf = buf
		return
	}
	b.buf = append(append(b.buf, '<'), tag...)
}

func (b *htmlBuf) writeCloseTag(tag string) {
	n := len(b.buf)
	need := n + len(tag) + 3
	if need <= cap(b.buf) {
		buf := b.buf[:need]
		buf[n] = '<'
		buf[n+1] = '/'
		copy(buf[n+2:], tag)
		buf[need-1] = '>'
		b.buf = buf
		return
	}
	b.buf = append(append(append(b.buf, '<', '/'), tag...), '>')
}

// closeElement writes the end tag of el, whose start tag ends at openEnd. The
// HTML parser drops the one LF that directly follows <pre> or <listing>, so
// when the first byte of content is LF an extra LF is inserted after the start
// tag; the parsed text then matches the createElement path and SSR. Only that
// first byte is inspected, so the common case is one comparison.
func (b *htmlBuf) closeElement(tag string, openEnd int) {
	if (tag == "pre" || tag == "listing") && len(b.buf) > openEnd && b.buf[openEnd] == '\n' {
		b.buf = append(b.buf, '\n')
		copy(b.buf[openEnd+1:], b.buf[openEnd:])
		b.buf[openEnd] = '\n'
	}
	b.writeCloseTag(tag)
}

func (b *htmlBuf) unsafeString() string {
	if len(b.buf) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b.buf), len(b.buf))
}

func (rt *wasmRuntime) getHTMLBuf() *htmlBuf {
	rt.htmlBufMu.Lock()
	if rt.htmlBufN > 0 {
		rt.htmlBufN--
		b := rt.htmlBufFree[rt.htmlBufN]
		rt.htmlBufFree[rt.htmlBufN] = nil
		rt.htmlBufMu.Unlock()
		b.buf = b.buf[:0]
		return b
	}
	rt.htmlBufMu.Unlock()
	return &htmlBuf{buf: make([]byte, 0, 4096)}
}

func (rt *wasmRuntime) putHTMLBuf(b *htmlBuf) {
	if b == nil || cap(b.buf) > 1<<20 {
		return
	}
	b.buf = b.buf[:0]
	rt.htmlBufMu.Lock()
	if rt.htmlBufN < len(rt.htmlBufFree) {
		rt.htmlBufFree[rt.htmlBufN] = b
		rt.htmlBufN++
	}
	rt.htmlBufMu.Unlock()
}

// mountedRange tracks the live DOM nodes produced by a control-flow branch or node.
type mountedRange struct {
	nodes []js.Value
}

func (mr *mountedRange) removeAll() {
	for i := len(mr.nodes) - 1; i >= 0; i-- {
		n := mr.nodes[i]
		if !jsNil(n) {
			p := n.Get("parentNode")
			if !jsNil(p) {
				p.Call("removeChild", n)
			}
		}
	}
	mr.nodes = nil
}

func (mr *mountedRange) firstNode() js.Value {
	if len(mr.nodes) == 0 {
		return js.Undefined()
	}
	return mr.nodes[0]
}

// domBatch holds element references (either via domBridge batch ID or
// fallback static NodeList/Array) for lazy resolution on reactive updates,
// releasing them once all referencing Owners dispose.
type domBatch struct {
	rt      *wasmRuntime
	id      int32
	els     js.Value
	refs    int
	aborted bool
}

func (b *domBatch) getEl(idx int) js.Value {
	if b == nil {
		return js.Undefined()
	}
	if !jsNil(b.els) {
		return b.els.Index(idx)
	}
	if b.id != 0 && b.rt != nil && b.rt.domBridge.enabled {
		return b.rt.domBridge.getEl.Invoke(b.id, idx)
	}
	return js.Undefined()
}

func (b *domBatch) free() {
	if b == nil {
		return
	}
	b.els = js.Undefined()
	if b.id != 0 {
		if b.rt != nil && b.rt.domBridge.enabled {
			b.rt.domBridge.freeBatch.Invoke(b.id)
		}
		b.id = 0
	}
}

func (b *domBatch) retain(o *rx.Owner) {
	if b == nil || o == nil {
		return
	}
	b.refs++
	o.OnCleanup(func() {
		b.refs--
		if b.refs <= 0 {
			b.free()
		}
	})
}

type textAnchor struct {
	elemIdx      int
	childNodeIdx int
	openPtr      *js.Value
}

// eagerKind classifies bindings that need the DOM Element or child anchor at mount time.
type eagerKind uint8

const (
	eagerEvents eagerKind = iota
	eagerBindValue
	eagerBindChecked
	eagerBindSelect
	eagerBindFiles
	eagerRef
	eagerMountHook
	eagerUnmountHook
	eagerChildControl
	eagerChildRawHTML
)

type eagerItem struct {
	kind         eagerKind
	elemIdx      int
	childNodeIdx int
	ctx          context.Context
	owner        *rx.Owner
	elNode       *view.ElementNode
	handlers     []view.EventHandler
	bindVal      view.BindValueItem
	bindChk      view.BindCheckedItem
	bindSel      view.BindSelectItem
	bindFiles    view.BindFilesItem
	refBind      view.RefBinding
	mountHook    view.MountHook
	unmountHook  view.UnmountHook
	childNode    view.Node
	rawHTML      string
	inSVG        bool
}

type bridgeTextWatcher struct {
	batch   *domBatch
	db      *domBridge
	evalFn  func(view.TrackToken) string
	initB   *htmlBuf
	last    string
	elemIdx int32
}

type bridgeIntWatcher struct {
	batch   *domBatch
	db      *domBridge
	evalFn  func(view.TrackToken) int
	initB   *htmlBuf
	last    int
	elemIdx int32
}

type bridgeClassWatcher struct {
	batch     *domBatch
	db        *domBridge
	evalFn    func(view.TrackToken) string
	initB     *htmlBuf
	baseClass string
	last      string
	elemIdx   int32
}

type bridgeAttrWatcher struct {
	batch     *domBatch
	db        *domBridge
	evalFn    func(view.TrackToken) string
	initB     *htmlBuf
	attrName  string
	keepEmpty bool
	last      string
	elemIdx   int32
	kind      attrKind
}

type initCSSProp struct {
	elemIdx int32
	varName string
	val     string
}

type staticElEntry struct {
	html      string
	elemDelta int
}

type serializeState struct {
	rt              *wasmRuntime
	b               *htmlBuf
	batch           *domBatch
	owner           *rx.Owner
	batchManaged    bool
	captureStatic   bool
	batchOwner      *rx.Owner
	elemCount       int
	sideEffects     int
	needEls         bool
	hasChildMut     bool
	slabHint        int
	textSlab        []bridgeTextWatcher
	textSlabCap     int
	intSlab         []bridgeIntWatcher
	intSlabCap      int
	classSlab       []bridgeClassWatcher
	classSlabCap    int
	attrSlab        []bridgeAttrWatcher
	attrSlabCap     int
	initCSSProps    []initCSSProp
	eager           []eagerItem
	textAnchors     []textAnchor
	postMount       []func()
	inlineForOwners []*rx.Owner
	batchOwners     map[*rx.Owner]struct{}
	staticCache     map[*view.ElementNode]staticElEntry
}

func (st *serializeState) nextSlabSize(curCap int) int {
	if curCap == 0 {
		if st.slabHint > 16 {
			return st.slabHint
		}
		return 16
	}
	if st.slabHint == 0 && curCap < 256 {
		return curCap * 2
	}
	return curCap
}

func (st *serializeState) allocTextWatcher() *bridgeTextWatcher {
	if len(st.textSlab) == 0 {
		sz := st.nextSlabSize(st.textSlabCap)
		st.textSlabCap = sz
		st.textSlab = make([]bridgeTextWatcher, sz)
	}
	w := &st.textSlab[0]
	st.textSlab = st.textSlab[1:]
	return w
}

func (st *serializeState) allocIntWatcher() *bridgeIntWatcher {
	if len(st.intSlab) == 0 {
		sz := st.nextSlabSize(st.intSlabCap)
		st.intSlabCap = sz
		st.intSlab = make([]bridgeIntWatcher, sz)
	}
	w := &st.intSlab[0]
	st.intSlab = st.intSlab[1:]
	return w
}

func (st *serializeState) allocClassWatcher() *bridgeClassWatcher {
	if len(st.classSlab) == 0 {
		sz := st.nextSlabSize(st.classSlabCap)
		st.classSlabCap = sz
		st.classSlab = make([]bridgeClassWatcher, sz)
	}
	w := &st.classSlab[0]
	st.classSlab = st.classSlab[1:]
	return w
}

func (st *serializeState) allocAttrWatcher() *bridgeAttrWatcher {
	if len(st.attrSlab) == 0 {
		sz := st.nextSlabSize(st.attrSlabCap)
		st.attrSlabCap = sz
		st.attrSlab = make([]bridgeAttrWatcher, sz)
	}
	w := &st.attrSlab[0]
	st.attrSlab = st.attrSlab[1:]
	return w
}

func (st *serializeState) retainOwner(o *rx.Owner) {
	if st.batch == nil || st.batchManaged || o == nil {
		return
	}
	if st.batchOwner == nil {
		st.batchOwner = o
		st.batch.retain(o)
		return
	}
	if st.batchOwner == o {
		return
	}
	if st.batchOwners == nil {
		st.batchOwners = make(map[*rx.Owner]struct{}, 4)
		st.batchOwners[st.batchOwner] = struct{}{}
	}
	if _, exists := st.batchOwners[o]; exists {
		return
	}
	st.batchOwners[o] = struct{}{}
	st.batch.retain(o)
}

var htmlEscapeMask = [256]uint8{
	'&':  3,
	'<':  3,
	'>':  3,
	'"':  2,
	'\'': 2,
}

func isSpecialHTMLTagLower(tag string) bool {
	if len(tag) < 3 {
		return false
	}
	switch tag {
	case "html", "head", "body", "style", "title", "script", "template", "noscript", "textarea",
		"xmp", "iframe", "noembed", "noframes", "plaintext":
		// Raw-text and RCDATA elements: their content is not parsed as markup, so
		// serialising child elements into the innerHTML string would let a nested
		// tag terminate the parent early. They always take the createElement path.
		return true
	default:
		return false
	}
}

//go:noinline
func isSpecialHTMLTagSlow(tag string) bool {
	if len(tag) > 9 || !hasUpperASCII(tag) {
		return false
	}
	var buf [9]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return isSpecialHTMLTagLower(string(buf[:len(tag)]))
}

func isSpecialHTMLTag(tag string) bool {
	if isSpecialHTMLTagLower(tag) {
		return true
	}
	return len(tag) >= 3 && len(tag) <= 9 && isSpecialHTMLTagSlow(tag)
}

func isURLAttrFastSafe(name string) bool {
	if len(name) < 3 || len(name) > 10 {
		return false
	}
	switch name[0] {
	case 's', 'h', 'c', 'a', 'p', 'x', 'f':
		return isURLAttrLower(name)
	case 'S', 'H', 'C', 'A', 'P', 'X', 'F':
		return isURLAttrSlow(name)
	default:
		return false
	}
}

func isTableWithDirectTR(el *view.ElementNode) bool {
	if len(el.Tag) != 5 {
		return false
	}
	if el.Tag != "table" && (el.SafeTag || !eqFoldASCII(el.Tag, "table")) {
		return false
	}
	for _, it := range el.Items {
		if child, ok := it.(*view.ElementNode); ok && len(child.Tag) == 2 && (child.Tag == "tr" || (!child.SafeTag && eqFoldASCII(child.Tag, "tr"))) {
			return true
		}
	}
	return false
}

// parserOpen records which parser-sensitive elements are open around a node
// while a subtree is serialised. The HTML parser closes an open p when it meets a
// block start tag, and it closes an open a, button, form or li when it meets the
// same tag again, even through inline elements in between.
type parserOpen struct {
	p, a, button, form, li bool
}

// enter returns the open set for the children of an element named tag.
func (o parserOpen) enter(tag string) parserOpen {
	switch {
	case eqFoldASCII(tag, "p"):
		o.p = true
	case eqFoldASCII(tag, "a"):
		o.a = true
	case eqFoldASCII(tag, "button"):
		o.button = true
	case eqFoldASCII(tag, "form"):
		o.form = true
	case eqFoldASCII(tag, "li"):
		o.li = true
	}
	return o
}

// parserRestructures reports whether a child element named child, placed
// directly under parent, would be moved or dropped by the HTML parser when the
// subtree is serialised into one markup string. It covers the table insertion
// rules (foster parenting, implied tbody, dropped table parts) and select.
func parserRestructures(parent, child string) bool {
	switch {
	case eqFoldASCII(parent, "select"):
		return !(eqFoldASCII(child, "option") || eqFoldASCII(child, "optgroup") ||
			eqFoldASCII(child, "script") || eqFoldASCII(child, "template"))
	case eqFoldASCII(parent, "table"):
		return !(eqFoldASCII(child, "caption") || eqFoldASCII(child, "colgroup") ||
			eqFoldASCII(child, "tbody") || eqFoldASCII(child, "thead") ||
			eqFoldASCII(child, "tfoot") || eqFoldASCII(child, "script") ||
			eqFoldASCII(child, "template") || eqFoldASCII(child, "style"))
	case eqFoldASCII(parent, "tbody"), eqFoldASCII(parent, "thead"), eqFoldASCII(parent, "tfoot"):
		return !(eqFoldASCII(child, "tr") || eqFoldASCII(child, "script") ||
			eqFoldASCII(child, "template") || eqFoldASCII(child, "style"))
	case eqFoldASCII(parent, "tr"):
		return !(eqFoldASCII(child, "td") || eqFoldASCII(child, "th") ||
			eqFoldASCII(child, "script") || eqFoldASCII(child, "template") || eqFoldASCII(child, "style"))
	case eqFoldASCII(parent, "colgroup"):
		return !(eqFoldASCII(child, "col") || eqFoldASCII(child, "template"))
	}
	// Table parts outside a table context are dropped or foster-parented.
	switch strings.ToLower(child) {
	case "tr", "tbody", "thead", "tfoot", "caption", "colgroup", "col", "td", "th":
		return true
	}
	return false
}

// parserClosesOpen reports whether child, nested under open, makes the HTML
// parser close or rebuild an element that is still open.
func parserClosesOpen(open parserOpen, child string) bool {
	switch strings.ToLower(child) {
	case "address", "article", "aside", "blockquote", "details", "dialog", "dd", "div",
		"dl", "dt", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4",
		"h5", "h6", "header", "hgroup", "hr", "li", "main", "menu", "nav", "ol", "p",
		"pre", "section", "table", "ul":
		if open.p {
			return true
		}
	}
	switch {
	case open.a && eqFoldASCII(child, "a"):
		return true
	case open.button && eqFoldASCII(child, "button"):
		return true
	case open.form && eqFoldASCII(child, "form"):
		return true
	case open.li && eqFoldASCII(child, "li"):
		return true
	}
	return false
}

// parserFostersText reports whether the HTML parser moves non-whitespace text
// placed directly under an element named tag out in front of the table.
func parserFostersText(tag string) bool {
	return eqFoldASCII(tag, "table") || eqFoldASCII(tag, "tbody") || eqFoldASCII(tag, "thead") ||
		eqFoldASCII(tag, "tfoot") || eqFoldASCII(tag, "tr")
}

// hasNonSpace reports whether s holds a character other than the five ASCII
// whitespace characters the parser keeps in place inside table contexts.
func hasNonSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\f', '\r':
		default:
			return true
		}
	}
	return false
}

// parserSafeItems reports whether the children items of an element named
// parentTag, with the parser-sensitive elements in open already open, survive
// the HTML parser unchanged. Fragments are looked through because their children
// are serialised inline under parentTag.
func parserSafeItems(parentTag string, open parserOpen, items []view.Item) bool {
	for _, it := range items {
		switch c := it.(type) {
		case *view.ElementNode:
			if c == nil || c.Tag == "" {
				continue
			}
			if parserRestructures(parentTag, c.Tag) || parserClosesOpen(open, c.Tag) {
				return false
			}
			if !parserSafeItems(c.Tag, open.enter(c.Tag), c.Items) {
				return false
			}
		case *view.FragmentNode:
			if c == nil {
				continue
			}
			if !parserSafeItems(parentTag, open, c.Items) {
				return false
			}
		case view.TextNode:
			if parserFostersText(parentTag) && hasNonSpace(c.Content) {
				return false
			}
		case *view.TextNode:
			if c != nil && parserFostersText(parentTag) && hasNonSpace(c.Content) {
				return false
			}
		}
	}
	return true
}

// parserSafeSubtree reports whether serialising el into markup keeps every
// element where it was built. Callers use it before the string-based mount path.
func parserSafeSubtree(el *view.ElementNode) bool {
	var open parserOpen
	return parserSafeItems(el.Tag, open.enter(el.Tag), el.Items)
}

// canFastMountChild reports whether el, a child inside a subtree that
// canFastMountElement already accepted, can be serialised into the markup. The
// parser check is not repeated here: the root's walk covered every descendant
// with the right ancestor context, so repeating it per child would cost
// O(n*depth).
func canFastMountChild(el *view.ElementNode, inSVG bool) bool {
	if el == nil {
		return false
	}
	if el.SafeTag {
		if isSpecialHTMLTagLower(el.Tag) {
			return false
		}
	} else {
		if !isValidTagASCII(el.Tag) || isSpecialHTMLTag(el.Tag) {
			return false
		}
	}
	if inSVG && el.Tag != "svg" {
		return false
	}
	if len(el.Tag) == 5 && isTableWithDirectTR(el) {
		return false
	}
	return true
}

func isSVGTag(tag string) bool {
	switch tag {
	case "svg", "g", "path", "circle", "rect", "line", "polygon",
		"defs", "linearGradient", "stop", "clipPath", "foreignObject":
		return true
	default:
		return false
	}
}

func canFastMountElement(rt *wasmRuntime, el *view.ElementNode) bool {
	if !rt.js.canUseTemplateHTML || el == nil {
		return false
	}
	if !parserSafeSubtree(el) {
		return false
	}
	if el.SafeTag {
		if isSpecialHTMLTagLower(el.Tag) {
			return false
		}
	} else {
		if !isValidTagASCII(el.Tag) || isSpecialHTMLTag(el.Tag) {
			return false
		}
	}
	if rt.inSVG && el.Tag != "svg" {
		return false
	}
	if len(el.Tag) == 5 && isTableWithDirectTR(el) {
		return false
	}
	return true
}

func mountRootNode(ctx context.Context, rt *wasmRuntime, parent js.Value, node view.Node) (mountedRange, error) {
	return mountNode(ctx, rt, parent, js.Undefined(), node)
}

func mountNode(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, node view.Node) (mountedRange, error) {
	if node == nil {
		return mountedRange{}, nil
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return mountedRange{}, nil

	case view.TextNode:
		tn := rt.js.newText(n.Content)
		insertBeforeOrAppend(parent, tn, beforeNode)
		return mountedRange{nodes: []js.Value{tn}}, nil

	case *view.TextNode:
		if n == nil {
			return mountedRange{}, nil
		}
		tn := rt.js.newText(n.Content)
		insertBeforeOrAppend(parent, tn, beforeNode)
		return mountedRange{nodes: []js.Value{tn}}, nil

	case view.RawHTMLNode:
		return mountRawHTML(rt, parent, beforeNode, n.HTML), nil

	case *view.RawHTMLNode:
		if n == nil {
			return mountedRange{}, nil
		}
		return mountRawHTML(rt, parent, beforeNode, n.HTML), nil

	case *view.BindTextNode:
		if n == nil {
			return mountedRange{}, nil
		}
		tn := rt.js.newText("")
		insertBeforeOrAppend(parent, tn, beforeNode)
		last := ""
		first := true
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := ""
			if n.Eval != nil {
				next = n.Eval(t)
			}
			if first || next != last {
				wasFirst := first
				first = false
				last = next
				tn.Set("nodeValue", next)
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(tn, "text")
				}
			}
		})
		return mountedRange{nodes: []js.Value{tn}}, nil

	case *view.BindIntNode:
		if n == nil {
			return mountedRange{}, nil
		}
		tn := rt.js.newText("")
		insertBeforeOrAppend(parent, tn, beforeNode)
		last := 0
		first := true
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := 0
			if n.Eval != nil {
				next = n.Eval(t)
			}
			if first || next != last {
				wasFirst := first
				first = false
				last = next
				tn.Set("nodeValue", intToString(next))
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(tn, "int")
				}
			}
		})
		return mountedRange{nodes: []js.Value{tn}}, nil

	case *view.FragmentNode:
		if n == nil || len(n.Items) == 0 {
			return mountedRange{}, nil
		}
		owner, _ := rx.OwnerFromContext(ctx)
		var out mountedRange
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if owner != nil && owner.Disposed() {
				out.removeAll()
				return mountedRange{}, nil
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if child, ok := item.(view.Node); ok {
				r, err := mountNode(ctx, rt, parent, beforeNode, child)
				if owner != nil && owner.Disposed() {
					r.removeAll()
					out.removeAll()
					return mountedRange{}, nil
				}
				if err != nil {
					return out, err
				}
				out.nodes = append(out.nodes, r.nodes...)
			}
		}
		return out, nil

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return mountedRange{}, nil
		}
		if canFastMountElement(rt, n) {
			if el, ok := mountElementFast(ctx, rt, parent, beforeNode, n); ok {
				return mountedRange{nodes: []js.Value{el}}, nil
			}
		}
		el := mountElementDirect(ctx, rt, parent, beforeNode, n)
		return mountedRange{nodes: []js.Value{el}}, nil

	case *view.CondNode:
		return mountCond(ctx, rt, parent, beforeNode, n), nil

	case *view.SwitchNode:
		return mountSwitch(ctx, rt, parent, beforeNode, n), nil

	case *view.ForNode:
		return mountFor(ctx, rt, parent, beforeNode, n, false), nil

	case *view.AwaitNode:
		return mountAwait(ctx, rt, parent, beforeNode, n), nil

	case *view.SuspenseNode:
		return mountSuspense(ctx, rt, parent, beforeNode, n), nil

	case *view.ErrorBoundaryNode:
		return mountErrorBoundary(ctx, rt, parent, beforeNode, n), nil

	case *view.PortalNode:
		return mountPortal(ctx, rt, parent, beforeNode, n), nil
	}
	return mountedRange{}, nil
}

//go:noinline
func mountRawHTML(rt *wasmRuntime, parent, beforeNode js.Value, raw string) mountedRange {
	if raw == "" {
		return mountedRange{}
	}
	if rt.js.canUseTemplateHTML {
		var mr mountedRange
		ok := false
		func() {
			defer func() {
				if recover() != nil {
					ok = false
				}
			}()
			tpl := rt.js.newElement("template")
			setTemplateHTMLCached(rt.js, tpl, raw)
			frag := tpl.Get("content")
			children := frag.Get("childNodes")
			n := children.Get("length").Int()
			mr.nodes = make([]js.Value, n)
			for i := 0; i < n; i++ {
				mr.nodes[i] = children.Index(i)
			}
			insertBeforeOrAppend(parent, frag, beforeNode)
			ok = true
		}()
		if ok {
			return mr
		}
	}
	span := rt.js.newElement("span")
	span.Set("textContent", raw)
	insertBeforeOrAppend(parent, span, beforeNode)
	return mountedRange{nodes: []js.Value{span}}
}

func mountElementFast(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) (js.Value, bool) {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	v, fast := mountElementFastBuild(ctx, rt, parent, beforeNode, el)
	ok = true
	return v, fast
}

func mountElementFastBuild(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) (js.Value, bool) {
	var startMs float64
	if devhook.Enabled {
		startMs = devhook.NowMs()
	}
	b := rt.getHTMLBuf()

	batch := &domBatch{rt: rt}
	owner, _ := rx.OwnerFromContext(ctx)
	st := &serializeState{
		rt:       rt,
		b:        b,
		batch:    batch,
		owner:    owner,
		slabHint: 64,
	}

	var inlineForOwners []*rx.Owner
	bufReturned := false
	needRollback := false
	var (
		batchID int
		rootEl  js.Value
	)
	defer func() {
		if !bufReturned {
			rt.putHTMLBuf(b)
			batch.aborted = true
			disposeInlineForOwners(inlineForOwners)
			batch.free()
			return
		}
		if needRollback {
			removeBatchRootEl(rt, batchID, rootEl, st.needEls)
			if batch.refs == 0 {
				batch.free()
			}
		}
	}()

	st.serializeElement(ctx, owner, el, false)
	inlineForOwners = st.inlineForOwners

	htmlStr := b.unsafeString()
	if htmlStr == "" {
		bufReturned = true
		rt.putHTMLBuf(b)
		return js.Undefined(), true
	}

	if rt.domBridge.enabled {
		ok := true
		func() {
			defer func() {
				if recover() != nil {
					ok = false
				}
			}()
			batchID = rt.domBridge.mountHTML.Invoke(parent, beforeNode, htmlStr, st.needEls, false).Int()
		}()
		bufReturned = true
		rt.putHTMLBuf(b)
		if !ok {
			batch.aborted = true
			disposeInlineForOwners(inlineForOwners)
			rt.js.canUseTemplateHTML = false
			return js.Undefined(), false
		}
		batch.id = int32(batchID)
		needRollback = true
		st.applyInitCSSProps()
		rootEl = st.resolveEager()
		needRollback = false
		if owner != nil && owner.Disposed() {
			removeBatchRootEl(rt, batchID, rootEl, st.needEls)
			if batch.refs == 0 {
				batch.free()
			}
			return js.Undefined(), true
		}
		rt.afterAttach(st.runPostMount)
		if (jsNil(rootEl)) && st.needEls && batchID != 0 {
			rootEl = rt.domBridge.getEl.Invoke(batchID, 0)
		}
		if batch.refs == 0 {
			batch.free()
		}
		if jsNil(rootEl) {
			if !jsNil(beforeNode) {
				rootEl = beforeNode.Get("previousSibling")
			} else {
				rootEl = parent.Get("lastChild")
			}
		}
		if devhook.Enabled {
			if st.elemCount >= 50 || len(el.Items) >= 50 {
				devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(st.elemCount)+" elements")
			}
			registerDevOwnerDOM(owner, rootEl, el.Tag)
		}
		return rootEl, true
	}

	tpl := rt.js.newElement("template")
	ok := true
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		setTemplateHTMLCached(rt.js, tpl, htmlStr)
	}()
	bufReturned = true
	rt.putHTMLBuf(b)
	if !ok {
		batch.aborted = true
		disposeInlineForOwners(inlineForOwners)
		rt.js.canUseTemplateHTML = false
		return js.Undefined(), false
	}

	frag := tpl.Get("content")
	rootEl = frag.Get("firstChild")
	if st.needEls {
		batch.els = frag.Call("querySelectorAll", "*")
	}

	st.applyInitCSSProps()
	st.resolveEager()
	if owner != nil && owner.Disposed() {
		if batch.refs == 0 {
			batch.free()
		}
		return js.Undefined(), true
	}
	insertBeforeOrAppend(parent, frag, beforeNode)
	rt.afterAttach(st.runPostMount)

	if devhook.Enabled {
		if st.elemCount >= 50 || len(el.Items) >= 50 {
			devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(st.elemCount)+" elements")
		}
		registerDevOwnerDOM(owner, rootEl, el.Tag)
	}
	return rootEl, true
}

// disposeInlineForOwners disposes the sole-For owners created by an aborted
// fast mount so their watchers cannot touch a batch that was never mounted;
// the caller then re-mounts the element through the createElement fallback.
func disposeInlineForOwners(owners []*rx.Owner) {
	for _, fo := range owners {
		fo.Dispose()
	}
}

//go:noinline
func (st *serializeState) applyInitCSSProps() {
	if len(st.initCSSProps) == 0 || st.batch == nil || st.batch.aborted {
		st.initCSSProps = nil
		return
	}
	if st.rt != nil && st.rt.domBridge.enabled && st.batch.id != 0 {
		for i := range st.initCSSProps {
			p := st.initCSSProps[i]
			st.rt.domBridge.queueOpKV(opSetProp, st.batch.id, p.elemIdx, p.varName, p.val)
		}
		st.rt.flushDOMOps()
		st.initCSSProps = nil
		return
	}
	if !jsNil(st.batch.els) {
		var lastIdx int32 = -1
		var lastStyle js.Value
		for i := range st.initCSSProps {
			p := st.initCSSProps[i]
			if p.elemIdx != lastIdx {
				lastIdx = p.elemIdx
				el := st.batch.els.Index(int(p.elemIdx))
				if jsNil(el) {
					lastStyle = js.Undefined()
				} else {
					lastStyle = el.Get("style")
				}
			}
			if !jsNil(lastStyle) {
				lastStyle.Call("setProperty", p.varName, p.val)
			}
		}
	}
	st.initCSSProps = nil
}

//go:noinline
func (st *serializeState) resolveEager() js.Value {
	if len(st.eager) == 0 && len(st.textAnchors) == 0 {
		return js.Undefined()
	}
	lastIdx := -1
	var lastEl js.Value
	var elem0 js.Value

	getEl := func(idx int) js.Value {
		if idx == lastIdx {
			return lastEl
		}
		lastIdx = idx
		lastEl = st.batch.getEl(idx)
		if idx == 0 {
			elem0 = lastEl
		}
		return lastEl
	}

	// Pass 1: capture all childNodes anchors and Text/TextInt open comment
	// handles BEFORE any child mutation shifts sibling indices.
	var anchors []js.Value
	for i := range st.eager {
		eb := &st.eager[i]
		if (eb.kind == eagerChildControl || eb.kind == eagerChildRawHTML) && eb.childNodeIdx >= 0 {
			if anchors == nil {
				anchors = make([]js.Value, len(st.eager))
			}
			el := getEl(eb.elemIdx)
			anchors[i] = el.Get("childNodes").Index(eb.childNodeIdx)
		}
	}
	for i := range st.textAnchors {
		ta := &st.textAnchors[i]
		el := getEl(ta.elemIdx)
		*ta.openPtr = el.Get("childNodes").Index(ta.childNodeIdx)
	}

	// Pass 2: attach eager bindings, mount child controls/RawHTML, and remove <!--$--> anchors.
	for i := range st.eager {
		eb := &st.eager[i]
		if (st.owner != nil && st.owner.Disposed()) || (eb.owner != nil && eb.owner.Disposed()) {
			return elem0
		}
		el := getEl(eb.elemIdx)

		switch eb.kind {
		case eagerEvents:
			for _, h := range eb.handlers {
				st.rt.events.attachHandler(eb.ctx, el, h)
			}

		case eagerBindValue:
			st.bindValueOnElement(eb.ctx, el, eb.bindVal, false)

		case eagerBindChecked:
			st.bindCheckedOnElement(eb.ctx, el, eb.bindChk, false)

		case eagerBindSelect:
			st.bindSelectOnElement(eb.ctx, el, eb.bindSel, false, st)

		case eagerBindFiles:
			bf := eb.bindFiles
			if bf.OnFiles != nil {
				st.rt.events.attachBindChange(eb.ctx, el, func(target js.Value) {
					bf.OnFiles(target.Get("files"))
				})
			}

		case eagerRef:
			rb := eb.refBind
			elCopy := el
			st.postMount = append(st.postMount, func() {
				rb.Bind(wasmel.New(elCopy))
			})
			if eb.owner != nil {
				eb.owner.OnCleanup(func() {
					rb.Bind(nil)
				})
			}

		case eagerMountHook:
			mh := eb.mountHook
			mCtx := eb.ctx
			elCopy := el
			st.postMount = append(st.postMount, func() {
				mh.Fn(mCtx, wasmel.New(elCopy))
			})

		case eagerUnmountHook:
			uh := eb.unmountHook
			uCtx := eb.ctx
			uOwner := eb.owner
			elCopy := el
			st.postMount = append(st.postMount, func() {
				registerUnmountHook(uCtx, st.rt, uOwner, elCopy, uh)
			})

		case eagerChildRawHTML:
			anchor := anchors[i]
			mountRawHTML(st.rt, el, anchor, eb.rawHTML)
			el.Call("removeChild", anchor)

		case eagerChildControl:
			prevInSVG := st.rt.inSVG
			st.rt.inSVG = eb.inSVG
			switch cn := eb.childNode.(type) {
			case *view.ForNode:
				if eb.childNodeIdx == -1 {
					// Sole child optimization: parent has no other child nodes.
					mountFor(eb.ctx, st.rt, el, js.Undefined(), cn, true)
				} else {
					anchor := anchors[i]
					_, _ = mountNode(eb.ctx, st.rt, el, anchor, cn)
					el.Call("removeChild", anchor)
				}
			default:
				anchor := anchors[i]
				_, _ = mountNode(eb.ctx, st.rt, el, anchor, eb.childNode)
				el.Call("removeChild", anchor)
			}
			st.rt.inSVG = prevInSVG
		}
	}
	return elem0
}

func (st *serializeState) runPostMount() {
	if st.owner != nil && st.owner.Disposed() {
		st.postMount = nil
		return
	}
	for _, fn := range st.postMount {
		if st.owner != nil && st.owner.Disposed() {
			break
		}
		fn()
	}
	st.postMount = nil
}

func removeBatchRootEl(rt *wasmRuntime, batchID int, rootEl js.Value, needEls bool) {
	if jsNil(rootEl) && needEls && batchID != 0 && rt != nil && rt.domBridge.enabled {
		rootEl = rt.domBridge.getEl.Invoke(batchID, 0)
	}
	if !jsNil(rootEl) {
		if p := rootEl.Get("parentNode"); !jsNil(p) {
			p.Call("removeChild", rootEl)
		}
	}
}

//go:noinline
func (st *serializeState) saveStaticEl(el *view.ElementNode, startOff, startElemIdx int) {
	nBytes := len(st.b.buf) - startOff
	if nBytes <= 0 || nBytes > 1024 {
		return
	}
	if st.staticCache == nil {
		st.staticCache = make(map[*view.ElementNode]staticElEntry, 8)
	}
	st.staticCache[el] = staticElEntry{
		html:      string(st.b.buf[startOff:]),
		elemDelta: st.elemCount - startElemIdx,
	}
}

// serializeElement writes el into st.buf in exact DFS preorder matching querySelectorAll("*").
// Kept intentionally small with cold/reactive helpers outlined so V8 TurboFan
// keeps the hot element-serialization frame tiny and fully tier-up optimized.
func (st *serializeState) serializeElement(ctx context.Context, owner *rx.Owner, el *view.ElementNode, inSVG bool) int {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return -1
	}
	if !inSVG && st.staticCache != nil {
		if entry, ok := st.staticCache[el]; ok {
			elemIdx := st.elemCount
			st.elemCount += entry.elemDelta
			st.b.writeString(entry.html)
			return elemIdx
		}
	}
	elemIdx := st.elemCount
	st.elemCount++

	rt := st.rt
	// -tags fwdev writes each owner's ID into the nodes it builds, so a hoisted
	// node serializes differently for each owner and cannot be cached by pointer.
	capture := !devhook.Enabled && st.captureStatic && !inSVG && el.SafeTag
	startOff := 0
	startSide := 0
	if capture {
		startOff = len(st.b.buf)
		startSide = st.sideEffects
	}

	var (
		extClassStr   string
		staticClass   string
		hasStaticCls  bool
		dynClassItem  view.DynamicAttr
		hasDynClass   bool
		firstDynAttr  view.DynamicAttr
		dynAttrCount  int
		hasStaticSty  bool
		hasDynStyle   bool
		hasDynVar     bool
		hasDynBool    bool
		hasHandler    bool
		hasBindEager  bool
		childCount    int
		firstChildIdx int
	)

	b := st.b
	b.writeOpenTag(el.Tag)

	// Pass 1: lightweight metadata scan over el.Items with zero slice allocations;
	// static non-class/non-style attributes are written directly in-pass.
	// Concrete Node types are matched explicitly before interface cases to avoid
	// runtime.assertI2I2 checks on the hot path.
	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case *view.ElementNode, *view.BindTextNode, *view.BindIntNode, view.TextNode, *view.TextNode, *view.ForNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++

		case view.ExternalClassItem:
			if it.ClassName != "" {
				if extClassStr == "" {
					extClassStr = it.ClassName
				} else {
					extClassStr += " " + it.ClassName
				}
			}

		case view.Attr:
			if !isValidAttrASCII(it.Name) {
				continue
			}
			if len(it.Name) > 5 && it.Name[0] == 'd' && it.Name[:5] == "data-" {
				if it.Set && !attrShadowed(el.Items, i, it.Name) {
					b.writeByte(' ')
					b.writeString(it.Name)
					if !it.Bool {
						b.writeString(`="`)
						writeEscapedAttr(b, it.Value)
						b.writeByte('"')
					}
				}
				continue
			}
			if isBlockedAttrFast(it.Name) {
				continue
			}
			if len(it.Name) == 5 {
				if isClassAttrFast(it.Name) {
					if it.Set && it.Value != "" {
						if hasStaticCls {
							staticClass += " " + it.Value
						} else {
							staticClass = it.Value
							hasStaticCls = true
						}
					}
					continue
				}
				if isStyleAttrFast(it.Name) {
					// Strict CSP forbids inline style="..." attributes; drop raw style attrs.
					continue
				}
			}
			if attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if it.Set {
				val := it.Value
				if !it.Bool {
					if kind := attrKindOf(it.Name); kind != attrKindPlain {
						var keep bool
						if val, keep = sanitizeAttrValue(kind, val, it.BypassURLSanitize); !keep {
							continue
						}
					}
				}
				b.writeByte(' ')
				b.writeString(it.Name)
				if !it.Bool {
					b.writeString(`="`)
					writeEscapedAttr(b, val)
					b.writeByte('"')
				}
			}

		case view.DynamicAttr:
			if it.Name == "class" {
				dynClassItem = it
				hasDynClass = true
				continue
			}
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				dynClassItem = it
				hasDynClass = true
				continue
			}
			if attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if dynAttrCount == 0 {
				firstDynAttr = it
			}
			dynAttrCount++

		case view.DynamicBoolAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) || attrShadowed(el.Items, i, it.Name) {
				continue
			}
			hasDynBool = true

		case view.DynamicStyleItem:
			hasDynStyle = true

		case view.DynamicCSSVarItem:
			hasDynVar = true

		case view.EventHandler:
			hasHandler = true

		case view.BindValueItem, view.BindCheckedItem, view.BindSelectItem, view.BindFilesItem, view.RefBinding, view.MountHook, view.UnmountHook:
			hasBindEager = true

		case view.HeadDirective:
			st.sideEffects++
			rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
			st.sideEffects++
			rt.events.attachGlobal(ctx, it)

		case view.StyleItem:
			hasStaticSty = true

		case view.Node:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
		}
	}

	if hasStaticSty || hasDynClass || hasDynStyle || dynAttrCount > 0 || hasDynBool || hasDynVar || hasHandler || hasBindEager {
		st.sideEffects++
	}
	baseClassStr := joinNonEmpty(extClassStr, staticClass)
	if hasStaticSty {
		baseClassStr = st.mergeStaticStyles(el.Items, baseClassStr)
	}

	if hasDynClass && !hasDynStyle && baseClassStr == "" {
		st.serializeDynClassOnly(ctx, owner, elemIdx, dynClassItem.Eval)
	} else if hasDynClass || hasDynStyle {
		st.serializeElementClasses(ctx, owner, elemIdx, el.Items, baseClassStr, hasDynClass, dynClassItem, hasDynStyle)
	} else if baseClassStr != "" {
		b.writeString(` class="`)
		writeEscapedAttr(b, baseClassStr)
		b.writeByte('"')
	}

	if dynAttrCount == 1 && !hasDynBool && !hasDynVar {
		st.serializeSingleDynAttr(ctx, owner, elemIdx, firstDynAttr)
	} else if dynAttrCount > 0 || hasDynBool || hasDynVar {
		st.serializeElementDynamicAttrs(ctx, owner, elemIdx, el.Items, dynAttrCount > 0, hasDynBool, hasDynVar)
	}

	if hasHandler || hasBindEager {
		st.serializeElementEager(ctx, owner, elemIdx, el.Items, hasHandler, hasBindEager)
	}

	b.writeByte('>')
	openEnd := len(b.buf)
	if el.SafeTag {
		if isVoidHTMLTagLower(el.Tag) {
			if capture && st.sideEffects == startSide {
				st.saveStaticEl(el, startOff, elemIdx)
			}
			return elemIdx
		}
	} else if isVoidHTMLTag(el.Tag) {
		return elemIdx
	}

	if childCount == 0 {
		b.closeElement(el.Tag, openEnd)
		if capture && st.sideEffects == startSide {
			st.saveStaticEl(el, startOff, elemIdx)
		}
		return elemIdx
	}

	// foreignObject children are HTML (its SVG parent is an HTML integration
	// point), so they must not inherit the SVG namespace.
	childSVG := (inSVG || el.Tag == "svg") && el.Tag != "foreignObject"

	if childCount == 1 {
		// Fast path 1: Sole child -> zero slice/closure allocation!
		switch sole := el.Items[firstChildIdx].(type) {
		case *view.BindTextNode:
			if sole != nil {
				st.serializeSoleBindText(ctx, owner, elemIdx, sole)
			}

		case *view.BindIntNode:
			if sole != nil {
				st.serializeSoleBindInt(ctx, owner, elemIdx, sole)
			}

		case *view.ForNode:
			if sole != nil && !childSVG {
				if st.trySerializeSoleFor(ctx, owner, elemIdx, sole) {
					break
				}
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:         eagerChildControl,
					elemIdx:      elemIdx,
					childNodeIdx: -1, // Sole child flag for bulk clear / replace.
					ctx:          ctx,
					owner:        owner,
					childNode:    sole,
				})
			} else if sole != nil {
				st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, sole)
			}

		case view.TextNode:
			if sole.Content != "" {
				writeEscapedText(b, sole.Content)
			}

		case *view.TextNode:
			if sole != nil && sole.Content != "" {
				writeEscapedText(b, sole.Content)
			}

		case *view.ElementNode:
			if canFastMountChild(sole, childSVG) {
				st.serializeElement(ctx, owner, sole, childSVG)
			} else {
				st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, sole)
			}

		default:
			st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, el.Items[firstChildIdx].(view.Node))
		}
		b.closeElement(el.Tag, openEnd)
		if capture && st.sideEffects == startSide {
			st.saveStaticEl(el, startOff, elemIdx)
		}
		return elemIdx
	}

	// Pass 2: multiple children -> iterate from firstChildIdx in place without allocating a children slice.
	prevHasChildMut := st.hasChildMut
	textStart := len(st.textAnchors)
	st.hasChildMut = false
	childNodeIdx := 0
	prevWasText := false
	for i := firstChildIdx; i < len(el.Items); i++ {
		item := el.Items[i]
		if childEl, ok := item.(*view.ElementNode); ok {
			if childEl == nil || (!childEl.SafeTag && !isValidTagASCII(childEl.Tag)) {
				continue
			}
			if (childEl.SafeTag && !childSVG && len(childEl.Tag) < 3) || canFastMountChild(childEl, childSVG) {
				prevWasText = false
				childNodeIdx++
				st.serializeElement(ctx, owner, childEl, childSVG)
				continue
			}
		}
		if cn, ok := item.(view.Node); ok {
			childNodeIdx, prevWasText = st.serializeChildNode(ctx, cn, elemIdx, childSVG, owner, childNodeIdx, prevWasText)
		}
	}
	if !st.hasChildMut {
		st.textAnchors = st.textAnchors[:textStart]
	}
	st.hasChildMut = prevHasChildMut

	b.closeElement(el.Tag, openEnd)
	if capture && st.sideEffects == startSide {
		st.saveStaticEl(el, startOff, elemIdx)
	}
	return elemIdx
}

func (st *serializeState) trySerializeSoleFor(ctx context.Context, parentOwner *rx.Owner, parentElemIdx int, n *view.ForNode) bool {
	if st.batchManaged || parentOwner == nil || n == nil || (n.Rows == nil && n.RowsFast == nil) {
		return false
	}
	rt := st.rt
	batch := st.batch
	st.sideEffects++
	st.needEls = true
	st.retainOwner(parentOwner)

	forOwner := parentOwner.NewChild()
	forCtx := rx.WithOwner(ctx, forOwner)
	var rowsOwner *rx.Owner

	var rows []*mountedForRow
	var parentEl js.Value
	mounted := false
	inlinedOK := true

	forOwner.OnCleanup(func() {
		for _, r := range rows {
			r.releaseBatch(false)
		}
		rows = nil
		rowsOwner = nil
	})

	watchSafe(forCtx, rt, func(t *rx.Track) {
		var next view.ForCursor
		if n.RowsFast != nil {
			next = n.RowsFast(t)
		} else {
			next = forRowSlice(n.Rows(t))
		}
		if !mounted {
			mounted = true
			nextLen := 0
			if next != nil {
				nextLen = next.Len()
			}
			if nextLen == 0 {
				return
			}
			if n.BeforeReorder != nil {
				n.BeforeReorder()
			}
			savedBLen := len(st.b.buf)
			savedElemCount := st.elemCount
			savedEagerLen := len(st.eager)
			savedTextLen := len(st.textAnchors)
			savedPostLen := len(st.postMount)

			if st.slabHint < nextLen {
				st.slabHint = nextLen
			}
			st.b.grow(nextLen * 256)
			rowsOwner = forOwner.NewChild()
			owners := rxinternal.NewChildOwners(rowsOwner, nextLen).([]rx.Owner)
			rowSlab := make([]mountedForRow, nextLen)
			candRows := make([]*mountedForRow, nextLen)
			allOK := true
			prevCapture := st.captureStatic
			for i := 0; i < nextLen; i++ {
				st.captureStatic = i < 8
				ro := &owners[i]
				rCtx := rx.WithOwner(forCtx, ro)
				rNode := next.Render(i, rCtx)
				elNode, ok := rNode.(*view.ElementNode)
				if !ok || !canFastMountElement(rt, elNode) {
					allOK = false
					break
				}
				row := &rowSlab[i]
				row.key = next.Key(i)
				row.owner = ro
				row.batch = batch
				row.rootElemIdx = int32(st.serializeElement(rCtx, ro, elNode, false))
				row.elemEnd = int32(st.elemCount)
				candRows[i] = row
			}
			st.captureStatic = prevCapture
			if !allOK {
				rowsOwner.Dispose()
				rowsOwner = nil
				st.staticCache = nil
				st.b.buf = st.b.buf[:savedBLen]
				st.elemCount = savedElemCount
				st.eager = st.eager[:savedEagerLen]
				st.textAnchors = st.textAnchors[:savedTextLen]
				st.postMount = st.postMount[:savedPostLen]
				inlinedOK = false
				return
			}
			batch.refs += nextLen
			rows = candRows
			if n.OnRowMount != nil {
				rowsCopy := candRows
				st.postMount = append(st.postMount, func() {
					for _, r := range rowsCopy {
						n.OnRowMount(r.key, r.handle())
					}
				})
			}
			if n.AfterReorder != nil {
				st.postMount = append(st.postMount, n.AfterReorder)
			}
			return
		}
		if !inlinedOK {
			return
		}
		if jsNil(parentEl) {
			parentEl = batch.getEl(parentElemIdx)
		}
		rows = reconcileForWithRowsOwner(forCtx, rt, forOwner, &rowsOwner, parentEl, js.Undefined(), true, n, rows, next)
	})
	if !inlinedOK {
		forOwner.Dispose()
		return false
	}
	st.inlineForOwners = append(st.inlineForOwners, forOwner)
	return true
}

func (st *serializeState) serializeSingleFallbackChild(ctx context.Context, owner *rx.Owner, elemIdx int, childSVG bool, child view.Node) {
	st.sideEffects++
	prevHasChildMut := st.hasChildMut
	textStart := len(st.textAnchors)
	st.hasChildMut = false
	st.serializeChildNode(ctx, child, elemIdx, childSVG, owner, 0, false)
	if !st.hasChildMut {
		st.textAnchors = st.textAnchors[:textStart]
	}
	st.hasChildMut = prevHasChildMut
}

//go:noinline
func (st *serializeState) mergeStaticStyles(items []view.Item, baseClassStr string) string {
	var staticStyles []view.StyleItem
	for _, item := range items {
		if si, ok := item.(view.StyleItem); ok {
			staticStyles = append(staticStyles, si)
		}
	}
	cls, entries := css.MergeSheets(staticStyles...)
	st.rt.css.ensureEntries(entries)
	return joinNonEmpty(cls, baseClassStr)
}

//go:noinline
func applyFallbackBatchText(b *domBatch, elemIdx int32, val, label string) {
	if jsNil(b.els) {
		return
	}
	el := b.els.Index(int(elemIdx))
	el.Set("textContent", val)
	if devhook.Enabled {
		notifyDevDOMUpdate(el, label)
	}
}

//go:noinline
func applyFallbackBatchClass(b *domBatch, elemIdx int32, cls string) {
	if jsNil(b.els) {
		return
	}
	el := b.els.Index(int(elemIdx))
	if cls == "" {
		el.Call("removeAttribute", "class")
	} else {
		setElementClass(el, cls)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(el, "class")
	}
}

// applyFallbackBatchAttr writes or removes an attribute on the batch's element
// when no bridge is available. An empty value removes the attribute unless
// keepEmpty is set, which mirrors h.BindEmptyAttr.
//
//go:noinline
func applyFallbackBatchAttr(b *domBatch, elemIdx int32, name, val string, keepEmpty bool) {
	if jsNil(b.els) {
		return
	}
	el := b.els.Index(int(elemIdx))
	if val == "" && !keepEmpty {
		el.Call("removeAttribute", name)
	} else {
		el.Call("setAttribute", name, val)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(el, "attr:"+name)
	}
}

func (st *serializeState) serializeSoleBindText(ctx context.Context, owner *rx.Owner, elemIdx int, sole *view.BindTextNode) {
	evalFn := sole.Eval
	if evalFn == nil {
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocTextWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			writeEscapedText(w.initB, next)
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			w.db.queueOp(opSetText, w.batch.id, w.elemIdx, next)
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "text")
			}
			return
		}
		applyFallbackBatchText(w.batch, w.elemIdx, next, "text")
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeSoleBindInt(ctx context.Context, owner *rx.Owner, elemIdx int, sole *view.BindIntNode) {
	evalFn := sole.Eval
	if evalFn == nil {
		st.b.writeByte('0')
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocIntWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			writeIntBuf(w.initB, next)
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			w.db.queueOpInt(w.batch.id, w.elemIdx, next)
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "int")
			}
			return
		}
		applyFallbackBatchText(w.batch, w.elemIdx, intToString(next), "int")
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeDynClassOnly(ctx context.Context, owner *rx.Owner, elemIdx int, evalFn func(view.TrackToken) string) {
	if evalFn == nil {
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocClassWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			if next != "" {
				w.initB.writeString(` class="`)
				writeEscapedAttr(w.initB, next)
				w.initB.writeByte('"')
			}
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			if next == "" {
				w.db.queueOp(opRemAttr, w.batch.id, w.elemIdx, "class")
			} else {
				w.db.queueOp(opSetClass, w.batch.id, w.elemIdx, next)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "class")
			}
			return
		}
		applyFallbackBatchClass(w.batch, w.elemIdx, next)
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeDynClassWithBase(ctx context.Context, owner *rx.Owner, elemIdx int, baseClass string, evalFn func(view.TrackToken) string) {
	if baseClass == "" {
		st.serializeDynClassOnly(ctx, owner, elemIdx, evalFn)
		return
	}
	if evalFn == nil {
		st.b.writeString(` class="`)
		writeEscapedAttr(st.b, baseClass)
		st.b.writeByte('"')
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocClassWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.baseClass = baseClass
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			combined := joinNonEmpty(w.baseClass, next)
			if combined != "" {
				w.initB.writeString(` class="`)
				writeEscapedAttr(w.initB, combined)
				w.initB.writeByte('"')
			}
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		combined := joinNonEmpty(w.baseClass, next)
		if w.db != nil {
			if combined == "" {
				w.db.queueOp(opRemAttr, w.batch.id, w.elemIdx, "class")
			} else {
				w.db.queueOp(opSetClass, w.batch.id, w.elemIdx, combined)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "class")
			}
			return
		}
		applyFallbackBatchClass(w.batch, w.elemIdx, combined)
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeSingleDynAttr(ctx context.Context, owner *rx.Owner, elemIdx int, da view.DynamicAttr) {
	evalFn := da.Eval
	if evalFn == nil {
		return
	}
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocAttrWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.attrName = da.Name
	w.keepEmpty = da.KeepEmpty
	w.elemIdx = int32(elemIdx)
	w.kind = attrKindOf(da.Name)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.kind != attrKindPlain && next != "" {
			next, _ = sanitizeAttrValue(w.kind, next, false)
		}
		if w.initB != nil {
			w.last = next
			if next != "" || w.keepEmpty {
				w.initB.writeByte(' ')
				w.initB.writeString(w.attrName)
				w.initB.writeString(`="`)
				writeEscapedAttr(w.initB, next)
				w.initB.writeByte('"')
			}
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			if next == "" && !w.keepEmpty {
				w.db.queueOp(opRemAttr, w.batch.id, w.elemIdx, w.attrName)
			} else {
				w.db.queueOpKV(opSetAttr, w.batch.id, w.elemIdx, w.attrName, next)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "attr:"+w.attrName)
			}
			return
		}
		applyFallbackBatchAttr(w.batch, w.elemIdx, w.attrName, next, w.keepEmpty)
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func applyBatchClass(rt *wasmRuntime, batch *domBatch, elemIdx32 int32, cached *js.Value, combined string) {
	if rt.domBridge.enabled {
		if combined == "" {
			rt.domBridge.queueOp(opRemAttr, batch.id, elemIdx32, "class")
		} else {
			rt.domBridge.queueOp(opSetClass, batch.id, elemIdx32, combined)
		}
		if devhook.Enabled {
			notifyDevDOMUpdate(batch.getEl(int(elemIdx32)), "class")
		}
		return
	}
	if cached.IsUndefined() {
		if jsNil(batch.els) {
			return
		}
		*cached = batch.els.Index(int(elemIdx32))
	}
	if combined == "" {
		cached.Call("removeAttribute", "class")
	} else {
		setElementClass(*cached, combined)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(*cached, "class")
	}
}

func toggleBatchClass(rt *wasmRuntime, batch *domBatch, elemIdx32 int32, cached *js.Value, cls string, on bool) {
	if rt.domBridge.enabled {
		if on {
			rt.domBridge.queueOp(opToggleClassOn, batch.id, elemIdx32, cls)
		} else {
			rt.domBridge.queueOp(opToggleClassOff, batch.id, elemIdx32, cls)
		}
		if devhook.Enabled {
			notifyDevDOMUpdate(batch.getEl(int(elemIdx32)), "class")
		}
		return
	}
	if cached.IsUndefined() {
		if jsNil(batch.els) {
			return
		}
		*cached = batch.els.Index(int(elemIdx32))
	}
	cached.Get("classList").Call("toggle", cls, on)
	if devhook.Enabled {
		notifyDevDOMUpdate(*cached, "class")
	}
}

//go:noinline
func (st *serializeState) serializeElementClasses(
	ctx context.Context,
	owner *rx.Owner,
	elemIdx int,
	items []view.Item,
	baseClassStr string,
	hasDynClass bool,
	dynClassItem view.DynamicAttr,
	hasDynStyle bool,
) {
	rt := st.rt
	batch := st.batch
	elemIdx32 := int32(elemIdx)

	if hasDynClass {
		if !hasDynStyle {
			st.serializeDynClassWithBase(ctx, owner, elemIdx, baseClassStr, dynClassItem.Eval)
			return
		}
		st.needEls = true
		if !st.batchManaged {
			st.retainOwner(owner)
		}
		evalFn := dynClassItem.Eval
		var dynStyles []view.DynamicStyleItem
		for _, item := range items {
			if ds, ok := item.(view.DynamicStyleItem); ok {
				dynStyles = append(dynStyles, ds)
			}
		}
		var (
			mounted bool
			lastDyn string
			cached  js.Value
			initB   = st.b
		)
		whenFlags := make([]bool, len(dynStyles))
		whenClasses := make([]string, len(dynStyles))
		for idx := range dynStyles {
			ds := dynStyles[idx]
			entries := css.WithWhenSublayer(ds.Entries, idx)
			rt.css.ensureEntries(entries)
			whenClasses[idx] = ds.ClassName
		}
		computeCombined := func(dyn string) string {
			all := joinNonEmpty(baseClassStr, dyn)
			for i, on := range whenFlags {
				if on && whenClasses[i] != "" {
					all = joinNonEmpty(all, whenClasses[i])
				}
			}
			return all
		}
		for idx := range dynStyles {
			i := idx
			whenFn := dynStyles[i].When
			cls := dynStyles[i].ClassName
			var dsMounted bool
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				on := false
				if whenFn != nil {
					on = whenFn(t)
				}
				if !dsMounted {
					dsMounted = true
					whenFlags[i] = on
					return
				}
				if batch.aborted || on == whenFlags[i] {
					return
				}
				whenFlags[i] = on
				if cls != "" {
					toggleBatchClass(rt, batch, elemIdx32, &cached, cls, on)
				}
			})
		}
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if !mounted {
				mounted = true
				lastDyn = next
				combined := computeCombined(next)
				if combined != "" {
					initB.writeString(` class="`)
					writeEscapedAttr(initB, combined)
					initB.writeByte('"')
				}
				initB = nil
				return
			}
			if batch.aborted || next == lastDyn {
				return
			}
			lastDyn = next
			applyBatchClass(rt, batch, elemIdx32, &cached, computeCombined(next))
		})
		return
	}

	var whenInitial []string
	elWhenIdx := 0
	for _, item := range items {
		ds, ok := item.(view.DynamicStyleItem)
		if !ok {
			continue
		}
		entries := css.WithWhenSublayer(ds.Entries, elWhenIdx)
		elWhenIdx++
		rt.css.ensureEntries(entries)
		st.needEls = true
		st.retainOwner(owner)

		var (
			mounted bool
			lastOn  bool
			cached  js.Value
		)
		cls := ds.ClassName
		whenFn := ds.When
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			on := false
			if whenFn != nil {
				on = whenFn(t)
			}
			if !mounted {
				mounted = true
				lastOn = on
				if on && cls != "" {
					whenInitial = append(whenInitial, cls)
				}
				return
			}
			if batch.aborted || on == lastOn {
				return
			}
			lastOn = on
			if cls != "" {
				toggleBatchClass(rt, batch, elemIdx32, &cached, cls, on)
			}
		})
	}
	allCls := baseClassStr
	if len(whenInitial) > 0 {
		allCls = joinNonEmpty(baseClassStr, strings.Join(whenInitial, " "))
	}
	if allCls != "" {
		b := st.b
		b.writeString(` class="`)
		writeEscapedAttr(b, allCls)
		b.writeByte('"')
	}
}

//go:noinline
func (st *serializeState) serializeElementDynamicAttrs(
	ctx context.Context,
	owner *rx.Owner,
	elemIdx int,
	items []view.Item,
	hasDynAttr bool,
	hasDynBool bool,
	hasDynVar bool,
) {
	rt := st.rt
	batch := st.batch
	useBridge := rt.domBridge.enabled
	elemIdx32 := int32(elemIdx)

	if hasDynAttr {
		for i, item := range items {
			da, ok := item.(view.DynamicAttr)
			if !ok || !isValidAttrASCII(da.Name) || isClassAttrFast(da.Name) || isStyleAttrFast(da.Name) || isBlockedAttrFast(da.Name) || attrShadowed(items, i, da.Name) {
				continue
			}
			st.serializeSingleDynAttr(ctx, owner, elemIdx, da)
		}
	}

	if hasDynBool {
		for i, item := range items {
			db, ok := item.(view.DynamicBoolAttr)
			if !ok || !isValidAttrASCII(db.Name) || isStyleAttrFast(db.Name) || isBlockedAttrFast(db.Name) || attrShadowed(items, i, db.Name) {
				continue
			}
			st.needEls = true
			if !st.batchManaged {
				st.retainOwner(owner)
			}
			attrName := db.Name
			evalFn := db.Eval

			var (
				mounted bool
				last    bool
				cached  js.Value
				initB   = st.b
			)
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				on := false
				if evalFn != nil {
					on = evalFn(t)
				}
				if !mounted {
					mounted = true
					last = on
					if on {
						initB.writeByte(' ')
						initB.writeString(attrName)
					}
					initB = nil
					return
				}
				if batch.aborted || on == last {
					return
				}
				last = on
				if cached.IsUndefined() {
					cached = batch.getEl(int(elemIdx32))
					if jsNil(cached) {
						return
					}
				}
				setBoolDOMAttr(cached, attrName, on)
				if devhook.Enabled {
					notifyDevDOMUpdate(cached, "attr:"+attrName)
				}
			})
		}
	}

	if hasDynVar {
		for _, item := range items {
			dv, ok := item.(view.DynamicCSSVarItem)
			if !ok {
				continue
			}
			st.needEls = true
			if !st.batchManaged {
				st.retainOwner(owner)
			}
			varName := dv.VarName
			evalFn := dv.Eval

			var (
				mounted bool
				last    string
				cached  js.Value
			)
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if !mounted {
					mounted = true
					last = next
					if next != "" {
						// Apply via CSSOM (style.setProperty / opSetProp) after mountHTML
						// instead of serializing an inline style="..." attribute, which
						// Strict CSP style-src 'self' 'nonce-...' blocks.
						st.initCSSProps = append(st.initCSSProps, initCSSProp{
							elemIdx: elemIdx32,
							varName: varName,
							val:     next,
						})
					}
					return
				}
				if batch.aborted || next == last {
					return
				}
				last = next
				if useBridge {
					rt.domBridge.queueOpKV(opSetProp, batch.id, elemIdx32, varName, next)
					if devhook.Enabled {
						notifyDevDOMUpdate(batch.getEl(int(elemIdx32)), "cssvar:"+varName)
					}
					return
				}
				if cached.IsUndefined() {
					if jsNil(batch.els) {
						return
					}
					cached = batch.els.Index(int(elemIdx32))
				}
				cached.Get("style").Call("setProperty", varName, next)
				if devhook.Enabled {
					notifyDevDOMUpdate(cached, "cssvar:"+varName)
				}
			})
		}
	}
}

//go:noinline
func (st *serializeState) serializeElementEager(ctx context.Context, owner *rx.Owner, elemIdx int, items []view.Item, hasHandler, hasBindEager bool) {
	if hasHandler {
		var handlers []view.EventHandler
		for _, item := range items {
			if eh, ok := item.(view.EventHandler); ok {
				handlers = append(handlers, eh)
			}
		}
		if len(handlers) > 0 {
			st.needEls = true
			st.eager = append(st.eager, eagerItem{
				kind:     eagerEvents,
				elemIdx:  elemIdx,
				ctx:      ctx,
				owner:    owner,
				handlers: handlers,
			})
		}
	}
	if hasBindEager {
		for _, item := range items {
			switch it := item.(type) {
			case view.BindValueItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerBindValue,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					bindVal: it,
				})
			case view.BindCheckedItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerBindChecked,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					bindChk: it,
				})
			case view.BindSelectItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerBindSelect,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					bindSel: it,
				})
			case view.BindFilesItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:      eagerBindFiles,
					elemIdx:   elemIdx,
					ctx:       ctx,
					owner:     owner,
					bindFiles: it,
				})
			case view.RefBinding:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerRef,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					refBind: it,
				})
			case view.MountHook:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:      eagerMountHook,
					elemIdx:   elemIdx,
					ctx:       ctx,
					owner:     owner,
					mountHook: it,
				})
			case view.UnmountHook:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:        eagerUnmountHook,
					elemIdx:     elemIdx,
					ctx:         ctx,
					owner:       owner,
					unmountHook: it,
				})
			}
		}
	}
}

func updateBatchTextSlot(
	rt *wasmRuntime,
	batch *domBatch,
	elemIdx, openIdx int,
	cachedOpen, cachedText, cachedEnd *js.Value,
	val, label string,
) {
	if cachedText.IsUndefined() && cachedEnd.IsUndefined() {
		openC := *cachedOpen
		if openC.IsUndefined() {
			elJS := batch.getEl(elemIdx)
			if jsNil(elJS) {
				return
			}
			openC = elJS.Get("childNodes").Index(openIdx)
		}
		sib := openC.Get("nextSibling")
		if !jsNil(sib) && sib.Get("nodeType").Int() == 3 {
			*cachedText = sib
			*cachedEnd = sib.Get("nextSibling")
		} else {
			*cachedEnd = sib
		}
	}
	if !cachedText.IsUndefined() {
		cachedText.Set("nodeValue", val)
		if devhook.Enabled {
			notifyDevDOMUpdate(*cachedText, label)
		}
	} else if !jsNil(*cachedEnd) {
		tn := rt.js.newText(val)
		p := cachedEnd.Get("parentNode")
		if !jsNil(p) {
			p.Call("insertBefore", tn, *cachedEnd)
			*cachedText = tn
			if devhook.Enabled {
				notifyDevDOMUpdate(tn, label)
			}
		}
	}
}

func (st *serializeState) serializeChildNode(
	ctx context.Context,
	n view.Node,
	elemIdx int,
	childSVG bool,
	owner *rx.Owner,
	childNodeIdx int,
	prevWasText bool,
) (int, bool) {
	if n == nil {
		return childNodeIdx, prevWasText
	}
	rt := st.rt
	batch := st.batch
	switch cn := n.(type) {
	case view.NoneNode, *view.NoneNode:
		return childNodeIdx, prevWasText

	case view.TextNode:
		if cn.Content != "" {
			writeEscapedText(st.b, cn.Content)
			if !prevWasText {
				childNodeIdx++
				prevWasText = true
			}
		}

	case *view.TextNode:
		if cn != nil && cn.Content != "" {
			writeEscapedText(st.b, cn.Content)
			if !prevWasText {
				childNodeIdx++
				prevWasText = true
			}
		}

	case *view.FragmentNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		for _, item := range cn.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if sub, ok := item.(view.Node); ok {
				childNodeIdx, prevWasText = st.serializeChildNode(ctx, sub, elemIdx, childSVG, owner, childNodeIdx, prevWasText)
			}
		}

	case *view.ElementNode:
		if cn == nil || (!cn.SafeTag && !isValidTagASCII(cn.Tag)) {
			return childNodeIdx, prevWasText
		}
		if canFastMountElement(rt, cn) && !(childSVG && cn.Tag != "svg") {
			prevWasText = false
			childNodeIdx++
			st.serializeElement(ctx, owner, cn, childSVG)
		} else {
			prevWasText = false
			st.sideEffects++
			st.b.writeString("<!--$-->")
			st.needEls = true
			st.hasChildMut = true
			st.eager = append(st.eager, eagerItem{
				kind:         eagerChildControl,
				elemIdx:      elemIdx,
				childNodeIdx: childNodeIdx,
				ctx:          ctx,
				owner:        owner,
				childNode:    cn,
				inSVG:        childSVG,
			})
			childNodeIdx++
		}

	case view.RawHTMLNode:
		prevWasText = false
		st.sideEffects++
		st.b.writeString("<!--$-->")
		st.needEls = true
		st.hasChildMut = true
		st.eager = append(st.eager, eagerItem{
			kind:         eagerChildRawHTML,
			elemIdx:      elemIdx,
			childNodeIdx: childNodeIdx,
			rawHTML:      cn.HTML,
		})
		childNodeIdx++

	case *view.RawHTMLNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
		st.sideEffects++
		st.b.writeString("<!--$-->")
		st.needEls = true
		st.hasChildMut = true
		st.eager = append(st.eager, eagerItem{
			kind:         eagerChildRawHTML,
			elemIdx:      elemIdx,
			childNodeIdx: childNodeIdx,
			rawHTML:      cn.HTML,
		})
		childNodeIdx++

	case *view.BindTextNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
		st.sideEffects++
		openIdx := childNodeIdx
		st.b.writeString("<!--$t-->")
		childNodeIdx++

		st.needEls = true
		st.retainOwner(owner)
		evalFn := cn.Eval
		var (
			mounted    bool
			last       string
			cachedOpen js.Value
			cachedText js.Value
			cachedEnd  js.Value
			initB      = st.b
		)
		st.textAnchors = append(st.textAnchors, textAnchor{
			elemIdx:      elemIdx,
			childNodeIdx: openIdx,
			openPtr:      &cachedOpen,
		})
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if !mounted {
				mounted = true
				last = next
				if next != "" {
					writeEscapedText(initB, next)
					childNodeIdx++
				}
				initB.writeString("<!--/$t-->")
				childNodeIdx++
				initB = nil
				return
			}
			if batch.aborted || next == last {
				return
			}
			last = next
			updateBatchTextSlot(rt, batch, elemIdx, openIdx, &cachedOpen, &cachedText, &cachedEnd, next, "text")
		})

	case *view.BindIntNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
		st.sideEffects++
		openIdx := childNodeIdx
		st.b.writeString("<!--$t-->")
		childNodeIdx++

		st.needEls = true
		st.retainOwner(owner)
		evalFn := cn.Eval
		var (
			mounted    bool
			last       int
			cachedOpen js.Value
			cachedText js.Value
			cachedEnd  js.Value
			initB      = st.b
		)
		st.textAnchors = append(st.textAnchors, textAnchor{
			elemIdx:      elemIdx,
			childNodeIdx: openIdx,
			openPtr:      &cachedOpen,
		})
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := 0
			if evalFn != nil {
				next = evalFn(t)
			}
			if !mounted {
				mounted = true
				last = next
				writeIntBuf(initB, next)
				childNodeIdx++
				initB.writeString("<!--/$t-->")
				childNodeIdx++
				initB = nil
				return
			}
			if batch.aborted || next == last {
				return
			}
			last = next
			updateBatchTextSlot(rt, batch, elemIdx, openIdx, &cachedOpen, &cachedText, &cachedEnd, intToString(next), "int")
		})

	default:
		prevWasText = false
		st.sideEffects++
		st.b.writeString("<!--$-->")
		st.needEls = true
		st.hasChildMut = true
		st.eager = append(st.eager, eagerItem{
			kind:         eagerChildControl,
			elemIdx:      elemIdx,
			childNodeIdx: childNodeIdx,
			ctx:          ctx,
			owner:        owner,
			childNode:    cn,
			inSVG:        childSVG,
		})
		childNodeIdx++
	}
	return childNodeIdx, prevWasText
}

//go:noinline
func mountElementDirect(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) js.Value {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	v := mountElementDirectBuild(ctx, rt, parent, beforeNode, el)
	ok = true
	return v
}

func mountElementDirectBuild(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) js.Value {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return js.Undefined()
	}
	// Same rule as serializeElement: foreignObject is created in SVG but its
	// children are HTML.
	elemSVG := rt.inSVG || el.Tag == "svg" || isSVGTag(el.Tag)
	childSVG := elemSVG && el.Tag != "foreignObject"
	var domEl js.Value
	if elemSVG {
		domEl = rt.js.newElementNS(svgNamespace, el.Tag)
	} else {
		domEl = rt.js.newElement(el.Tag)
	}

	owner, _ := rx.OwnerFromContext(ctx)
	var (
		items    hydrateElemItems
		unmounts []view.UnmountHook
		children []view.Node
	)

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				if it.Set && it.Value != "" {
					if items.hasStaticCls {
						items.staticClass += " " + it.Value
					} else {
						items.staticClass = it.Value
						items.hasStaticCls = true
					}
				}
				continue
			}
			if !it.Set || attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if it.Bool {
				setBoolDOMAttr(domEl, it.Name, true)
			} else {
				val, keep := sanitizeAttrValue(attrKindOf(it.Name), it.Value, it.BypassURLSanitize)
				if !keep {
					continue
				}
				domEl.Call("setAttribute", it.Name, val)
			}

		case view.DynamicAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				copyIt := it
				items.dynClassItem = &copyIt
			} else if !attrShadowed(el.Items, i, it.Name) {
				// URL values are sanitised by the shared binder; srcset and SMIL
				// animation values are screened here before they reach it.
				if k := attrKindOf(it.Name); k == attrKindSrcset || k == attrKindAnim || k == attrKindAnimValues {
					it.Eval = sanitizedAttrEval(it.Eval, k)
				}
				items.dynAttrs = append(items.dynAttrs, it)
			}

		case view.DynamicBoolAttr:
			if isValidAttrASCII(it.Name) && !isBlockedAttrFast(it.Name) && !isStyleAttrFast(it.Name) && !attrShadowed(el.Items, i, it.Name) {
				items.dynBools = append(items.dynBools, it)
			}

		case view.StyleItem:
			items.staticStyles = append(items.staticStyles, it)

		case view.ExternalClassItem:
			if it.ClassName != "" {
				items.extClasses = append(items.extClasses, it.ClassName)
			}

		case view.DynamicStyleItem:
			items.dynStyles = append(items.dynStyles, it)

		case view.DynamicCSSVarItem:
			items.dynVars = append(items.dynVars, it)

		case view.EventHandler:
			rt.events.attachHandler(ctx, domEl, it)

		case view.BindValueItem:
			bindValueDirect(ctx, rt, domEl, it, false)

		case view.BindCheckedItem:
			bindCheckedDirect(ctx, rt, domEl, it, false)

		case view.BindSelectItem:
			items.bindSels = append(items.bindSels, it)

		case view.BindFilesItem:
			bf := it
			if bf.OnFiles != nil {
				rt.events.attachBindChange(ctx, domEl, func(target js.Value) {
					bf.OnFiles(target.Get("files"))
				})
			}

		case view.RefBinding:
			items.refs = append(items.refs, it)

		case view.MountHook:
			items.mounts = append(items.mounts, it)

		case view.UnmountHook:
			unmounts = append(unmounts, it)

		case view.HeadDirective:
			rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
			rt.events.attachGlobal(ctx, it)

		case view.Node:
			children = append(children, it)
		}
	}

	bindElemDynProperties(ctx, owner, rt, nil, &lazyHydrateElem{el: domEl}, &items, false)

	prevSVG := rt.inSVG
	rt.inSVG = childSVG
	if len(children) == 1 {
		if fn, ok := children[0].(*view.ForNode); ok && fn != nil && !childSVG {
			mountFor(ctx, rt, domEl, js.Undefined(), fn, true)
			children = nil
		}
	}
	for _, ch := range children {
		if owner != nil && owner.Disposed() {
			rt.inSVG = prevSVG
			return js.Undefined()
		}
		_, _ = mountNode(ctx, rt, domEl, js.Undefined(), ch)
	}
	rt.inSVG = prevSVG

	if owner != nil && owner.Disposed() {
		return js.Undefined()
	}
	for _, bs := range items.bindSels {
		bindSelectDirect(ctx, rt, domEl, bs, false)
	}

	insertBeforeOrAppend(parent, domEl, beforeNode)
	attachRefsAndMounts(ctx, owner, domEl, el.Tag, items.refs, nil)
	rt.afterAttachMounts(ctx, owner, items.mounts, func(c context.Context, mh view.MountHook) { mh.Fn(c, wasmel.New(domEl)) })
	for _, uh := range unmounts {
		registerUnmountHook(ctx, rt, owner, domEl, uh)
	}
	return domEl
}

func registerUnmountHook(ctx context.Context, rt *wasmRuntime, owner *rx.Owner, domEl js.Value, uh view.UnmountHook) {
	if owner == nil || uh.Fn == nil {
		return
	}
	fn := uh.Fn
	elCopy := domEl
	owner.OnCleanup(func() {
		defer func() {
			if r := recover(); r != nil {
				handleRecoveredPanic(ctx, rt, owner, r)
			}
		}()
		fn(wasmel.New(elCopy))
	})
}

func (st *serializeState) bindValueOnElement(ctx context.Context, el js.Value, bv view.BindValueItem, adopted bool) {
	bindValueDirect(ctx, st.rt, el, bv, adopted)
}

func (st *serializeState) bindCheckedOnElement(ctx context.Context, el js.Value, bc view.BindCheckedItem, adopted bool) {
	bindCheckedDirect(ctx, st.rt, el, bc, adopted)
}

func (st *serializeState) bindSelectOnElement(ctx context.Context, el js.Value, bs view.BindSelectItem, adopted bool, batchSt *serializeState) {
	if batchSt != nil {
		batchSt.postMount = append(batchSt.postMount, func() {
			bindSelectDirect(ctx, st.rt, el, bs, adopted)
		})
		return
	}
	bindSelectDirect(ctx, st.rt, el, bs, adopted)
}

func bindValueDirect(ctx context.Context, rt *wasmRuntime, el js.Value, bv view.BindValueItem, adopted bool) {
	composing := false
	rt.events.attachBindValue(
		ctx,
		el,
		func(target js.Value) {
			if composing || bv.Write == nil {
				return
			}
			bv.Write(jsString(target.Get("value")))
		},
		func() {
			composing = true
		},
		func(target js.Value) {
			composing = false
			if bv.Write != nil {
				bv.Write(jsString(target.Get("value")))
			}
		},
	)

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		if bv.Read == nil {
			return
		}
		next := bv.Read(t)
		if first && adopted {
			first = false
			return
		}
		wasFirst := first
		first = false
		if composing {
			return
		}
		if jsString(el.Get("value")) != next {
			el.Set("value", next)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(el, "value")
			}
		}
	})
}

func bindCheckedDirect(ctx context.Context, rt *wasmRuntime, el js.Value, bc view.BindCheckedItem, adopted bool) {
	rt.events.attachBindChange(ctx, el, func(target js.Value) {
		if bc.Write != nil {
			bc.Write(jsBool(target.Get("checked")))
		}
	})

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		if bc.Read == nil {
			return
		}
		next := bc.Read(t)
		if first && adopted {
			first = false
			return
		}
		wasFirst := first
		first = false
		if jsBool(el.Get("checked")) != next {
			el.Set("checked", next)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(el, "checked")
			}
		}
	})
}

func bindSelectDirect(ctx context.Context, rt *wasmRuntime, el js.Value, bs view.BindSelectItem, adopted bool) {
	rt.events.attachBindChange(ctx, el, func(target js.Value) {
		if bs.Write != nil {
			bs.Write(jsString(target.Get("value")))
		}
	})

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		if bs.Read == nil {
			return
		}
		next := bs.Read(t)
		if first && adopted {
			first = false
			return
		}
		wasFirst := first
		first = false
		if jsString(el.Get("value")) != next {
			el.Set("value", next)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(el, "select")
			}
		}
	})
}

func setElementClass(el js.Value, cls string) {
	if !el.Get("namespaceURI").IsUndefined() && el.Get("namespaceURI").String() == svgNamespace {
		el.Call("setAttribute", "class", cls)
		return
	}
	el.Set("className", cls)
}

//go:noinline
func setBoolDOMAttr(el js.Value, name string, on bool) {
	prop := ""
	switch len(name) {
	case 4:
		if name == "open" || eqFoldASCII(name, "open") {
			prop = "open"
		}
	case 6:
		if name == "hidden" || eqFoldASCII(name, "hidden") {
			prop = "hidden"
		}
	case 7:
		if name == "checked" || eqFoldASCII(name, "checked") {
			prop = "checked"
		}
	case 8:
		switch {
		case name == "disabled" || eqFoldASCII(name, "disabled"):
			prop = "disabled"
		case name == "selected" || eqFoldASCII(name, "selected"):
			prop = "selected"
		case name == "readonly" || eqFoldASCII(name, "readonly"):
			prop = "readOnly"
		case name == "multiple" || eqFoldASCII(name, "multiple"):
			prop = "multiple"
		case name == "required" || eqFoldASCII(name, "required"):
			prop = "required"
		}
	}
	if prop != "" {
		el.Set(prop, on)
		return
	}
	if on {
		el.Call("setAttribute", name, "")
	} else {
		el.Call("removeAttribute", name)
	}
}

func insertBeforeOrAppend(parent, child, beforeNode js.Value) {
	if !jsNil(beforeNode) {
		parent.Call("insertBefore", child, beforeNode)
		return
	}
	parent.Call("appendChild", child)
}

// Control flow implementations: CondNode, SwitchNode, ErrorBoundaryNode, SuspenseNode, AwaitNode, PortalNode

func swapMountedBranch(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent, endMarker js.Value,
	branchOwner **rx.Owner,
	branchRange *mountedRange,
	renderFn func(context.Context) view.Node,
) {
	if *branchOwner != nil {
		(*branchOwner).Dispose()
		*branchOwner = nil
	}
	branchRange.removeAll()
	if renderFn == nil {
		return
	}
	*branchOwner = parentOwner.NewChild()
	branchCtx := rx.WithOwner(ctx, *branchOwner)
	p := endMarker.Get("parentNode")
	if jsNil(p) {
		p = parent
	}
	*branchRange, _ = mountNode(branchCtx, rt, p, endMarker, renderFn(branchCtx))
}

func mountCond(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.CondNode) mountedRange {
	if n == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		branchRange mountedRange
		hasMounted  bool
		lastCond    bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, nil)
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		next := false
		if n.When != nil {
			next = n.When(t)
		}
		if hasMounted && next == lastCond {
			return
		}
		hasMounted = true
		lastCond = next
		var renderFn func(context.Context) view.Node
		if next {
			renderFn = n.Then
		} else {
			renderFn = n.Otherwise
		}
		swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, renderFn)
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

func mountSwitch(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.SwitchNode) mountedRange {
	if n == nil || n.Eval == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$s")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		branchRange mountedRange
		hasMounted  bool
		lastIdx     = -2
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, nil)
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		idx, renderFn := n.Eval(t)
		if hasMounted && idx == lastIdx {
			return
		}
		hasMounted = true
		lastIdx = idx
		swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, renderFn)
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

//go:noinline
func mountErrorBoundary(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.ErrorBoundaryNode) mountedRange {
	if n == nil {
		return mountedRange{}
	}
	startMarker := rt.js.newComment("$eb")
	endMarker := rt.js.newComment("/$eb")
	insertBeforeOrAppend(parent, startMarker, beforeNode)
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	resetSig := rx.New(0)

	var (
		subOwner *rx.Owner
		subRange mountedRange
		inError  bool
	)

	clearBetween := func() {
		p := startMarker.Get("parentNode")
		if jsNil(p) {
			return
		}
		for cur := startMarker.Get("nextSibling"); !jsNil(cur) && !cur.Equal(endMarker); {
			next := cur.Get("nextSibling")
			p.Call("removeChild", cur)
			cur = next
		}
	}

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			clearBetween()
		})
	}

	var showFallback func(err error)
	resetFn := func() {
		resetSig.Update(func(v int) int { return v + 1 })
	}

	showFallback = func(err error) {
		if inError {
			return
		}
		inError = true
		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		subRange.removeAll()
		clearBetween()

		rt.reportError(ctx, err)
		if n.Fallback == nil {
			return
		}
		subOwner = parentOwner.NewChild()
		fbOwner := subOwner
		fbCtx := rx.WithOwner(ctx, subOwner)
		var (
			fbPanic error
			fbRange mountedRange
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					fbPanic = recoverToPanicError(r)
				}
			}()
			fbNode := n.Fallback(err, resetFn)
			p := endMarker.Get("parentNode")
			if jsNil(p) {
				p = parent
			}
			fbRange, _ = mountNode(fbCtx, rt, p, endMarker, fbNode)
		}()
		if fbPanic != nil {
			fbRange.removeAll()
			if subOwner == fbOwner && subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			clearBetween()
			if parentOwner == nil || !parentOwner.ReportError(fbPanic) {
				rt.reportError(ctx, fbPanic)
			}
		} else if subOwner == fbOwner {
			subRange = fbRange
		} else {
			fbRange.removeAll()
		}
	}

	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = resetSig.Get(t)
		inError = false
		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		subRange.removeAll()
		clearBetween()

		if n.Child == nil {
			return
		}
		subOwner = parentOwner.NewChild()
		attemptOwner := subOwner
		subOwner.SetErrorHandler(func(err error) bool {
			showFallback(err)
			return true
		})
		childCtx := rx.WithOwner(ctx, subOwner)

		var (
			caught       error
			attemptRange mountedRange
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			childNode := n.Child(childCtx)
			p := endMarker.Get("parentNode")
			if jsNil(p) {
				p = parent
			}
			attemptRange, _ = mountNode(childCtx, rt, p, endMarker, childNode)
		}()
		if caught != nil {
			attemptRange.removeAll()
			showFallback(caught)
		} else if inError || subOwner != attemptOwner {
			attemptRange.removeAll()
		} else {
			subRange = attemptRange
		}
	})

	return mountedRange{nodes: []js.Value{startMarker, endMarker}}
}

var suspenseTrackerKey = rx.NewKey[*suspenseTracker]()

type suspenseTracker struct {
	mu      sync.Mutex
	pending map[uint64]struct{}
	nextID  uint64
	sig     *rx.Signal[int]
}

func newSuspenseTracker() *suspenseTracker {
	return &suspenseTracker{
		pending: make(map[uint64]struct{}),
		sig:     rx.New(0),
	}
}

func (st *suspenseTracker) alloc() uint64 {
	st.mu.Lock()
	st.nextID++
	id := st.nextID
	st.mu.Unlock()
	return id
}

func (st *suspenseTracker) setPending(id uint64, isPending bool) {
	st.mu.Lock()
	if isPending {
		st.pending[id] = struct{}{}
	} else {
		delete(st.pending, id)
	}
	n := len(st.pending)
	st.mu.Unlock()
	st.sig.Set(n)
}

//go:noinline
func mountSuspense(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.SuspenseNode) mountedRange {
	if n == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$sus")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	tracker := newSuspenseTracker()

	childOwner := parentOwner.NewChild()
	childCtx := rx.Provide(rx.WithOwner(ctx, childOwner), suspenseTrackerKey, tracker)

	// Mount Child into an offscreen staging fragment first so pending AwaitNodes
	// register synchronously without flashing unready content.
	stage := rt.js.createDocFrag.Invoke()
	startMarker := rt.js.newComment("$sus")
	stage.Call("appendChild", startMarker)
	var childRange mountedRange
	if n.Child != nil {
		childRange, _ = mountNode(childCtx, rt, stage, js.Undefined(), n.Child(childCtx))
	}

	var (
		fbOwner  *rx.Owner
		fbRange  mountedRange
		attached bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if fbOwner != nil {
				fbOwner.Dispose()
				fbOwner = nil
			}
			fbRange.removeAll()
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
			if attached {
				for cur := startMarker; !jsNil(cur) && !cur.Equal(endMarker); {
					next := cur.Get("nextSibling")
					if p := cur.Get("parentNode"); !jsNil(p) {
						p.Call("removeChild", cur)
					}
					cur = next
				}
				attached = false
			}
			childRange.removeAll()
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		pendingCount := tracker.sig.Get(t)
		p := endMarker.Get("parentNode")
		if jsNil(p) {
			p = parent
		}
		if pendingCount > 0 {
			if attached {
				for cur := startMarker; !jsNil(cur) && !cur.Equal(endMarker); {
					next := cur.Get("nextSibling")
					stage.Call("appendChild", cur)
					cur = next
				}
				attached = false
			}
			if fbOwner == nil && n.Fallback != nil {
				fbOwner = parentOwner.NewChild()
				fbCtx := rx.WithOwner(ctx, fbOwner)
				fbRange, _ = mountNode(fbCtx, rt, p, endMarker, n.Fallback)
			}
			return
		}
		if fbOwner != nil {
			fbOwner.Dispose()
			fbOwner = nil
		}
		fbRange.removeAll()
		if !attached {
			insertBeforeOrAppend(p, stage, endMarker)
			attached = true
		}
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

//go:noinline
func mountAwait(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.AwaitNode) mountedRange {
	if n == nil || n.Poll == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$aw")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	tracker, hasTracker := rx.Use(ctx, suspenseTrackerKey)
	var awaitID uint64
	if hasTracker && tracker != nil {
		awaitID = tracker.alloc()
		if parentOwner != nil {
			parentOwner.OnCleanup(func() {
				tracker.setPending(awaitID, false)
			})
		}
	}

	var (
		subOwner *rx.Owner
		subRange mountedRange
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			if hasTracker && tracker != nil {
				tracker.setPending(awaitID, false)
			}
			if parentOwner != nil && parentOwner.ReportError(err) {
				return
			}
			rt.reportError(ctx, err)
			return
		}
		if !ready {
			if hasTracker && tracker != nil {
				tracker.setPending(awaitID, true)
			}
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			return
		}

		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		subRange.removeAll()

		subOwner = parentOwner.NewChild()
		subCtx := rx.WithOwner(ctx, subOwner)
		p := endMarker.Get("parentNode")
		if jsNil(p) {
			p = parent
		}
		subRange, _ = mountNode(subCtx, rt, p, endMarker, resolved)
		if hasTracker && tracker != nil {
			tracker.setPending(awaitID, false)
		}
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

//go:noinline
func mountPortal(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.PortalNode) mountedRange {
	if n == nil || n.Child == nil {
		return mountedRange{}
	}
	var target js.Value
	if n.TargetSelector != "" {
		target = rt.js.query(n.TargetSelector)
	}
	if jsNil(target) {
		target = rt.js.doc.Get("body")
	}
	if jsNil(target) {
		return mountedRange{}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	childOwner := parentOwner.NewChild()
	childCtx := rx.WithOwner(ctx, childOwner)
	portalRange, _ := mountNode(childCtx, rt, target, js.Undefined(), n.Child(childCtx))

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if childOwner != nil {
				childOwner.Dispose()
			}
			portalRange.removeAll()
		})
	}

	anchor := rt.js.newComment("$portal")
	insertBeforeOrAppend(parent, anchor, beforeNode)
	return mountedRange{nodes: []js.Value{anchor}}
}

// Keyed h.For Reconciler with 4 Fast Paths + O(N log N) LIS

type mountedForRow struct {
	owner *rx.Owner
	batch *domBatch
	// nodes holds the last top-level node of a multi-node row, plus the nodes
	// of the row built by the direct fallback (or hydration).
	nodes []js.Value
	// mark is a comment that starts the DOM range of a multi-node row built by
	// the direct fallback. The range runs from mark to the last node in nodes,
	// and it moves as one unit. It is undefined for single-element rows.
	mark        js.Value
	key         string
	rootEl      js.Value
	rootElemIdx int32
	elemEnd     int32
	exiting     bool
}

func (r *mountedForRow) ensureRootEl() js.Value {
	if !jsNil(r.rootEl) {
		return r.rootEl
	}
	if r.batch != nil && r.rootElemIdx >= 0 {
		el := r.batch.getEl(int(r.rootElemIdx))
		if !jsNil(el) {
			r.rootEl = el
			return r.rootEl
		}
	}
	if len(r.nodes) > 0 {
		return r.nodes[0]
	}
	return js.Undefined()
}

// firstNode returns the first DOM node of the row, which is where a move
// places the row. For a multi-node row that is its start mark.
func (r *mountedForRow) firstNode() js.Value {
	if !jsNil(r.mark) {
		return r.mark
	}
	return r.contentFirst()
}

// contentFirst returns the row's first top-level node, excluding any mark.
func (r *mountedForRow) contentFirst() js.Value {
	if len(r.nodes) > 0 {
		return r.nodes[0]
	}
	return r.ensureRootEl()
}

// moveRange moves the DOM range of a multi-node row before refNode, or removes
// it when remove is set. The range runs from the mark to the last top-level
// node, which is stable while the branch content before it changes. Each next
// sibling is read before its node moves, so no slice is needed.
func (r *mountedForRow) moveRange(parent, refNode js.Value, remove bool) {
	last := r.mark
	if len(r.nodes) > 0 {
		last = r.nodes[len(r.nodes)-1]
	}
	for n := r.mark; !jsNil(n); {
		next := n.Get("nextSibling")
		if remove {
			if p := n.Get("parentNode"); !jsNil(p) {
				p.Call("removeChild", n)
			}
		} else {
			insertBeforeOrAppend(parent, n, refNode)
		}
		if n.Equal(last) {
			return
		}
		n = next
	}
}

func (r *mountedForRow) removeDOM() {
	if !jsNil(r.mark) {
		r.moveRange(js.Undefined(), js.Undefined(), true)
		r.mark = js.Undefined()
		r.nodes = nil
		r.rootEl = js.Undefined()
		return
	}
	if len(r.nodes) > 0 {
		for i := len(r.nodes) - 1; i >= 0; i-- {
			n := r.nodes[i]
			if !jsNil(n) {
				p := n.Get("parentNode")
				if !jsNil(p) {
					p.Call("removeChild", n)
				}
			}
		}
		r.nodes = nil
		r.rootEl = js.Undefined()
		return
	}
	if r.batch != nil && r.batch.id != 0 && r.batch.rt != nil && r.batch.rt.domBridge.enabled {
		count := r.elemEnd - r.rootElemIdx
		if count < 1 {
			count = 1
		}
		r.batch.rt.domBridge.removeRow.Invoke(r.batch.id, r.rootElemIdx, count)
		r.rootEl = js.Undefined()
		return
	}
	el := r.ensureRootEl()
	if !jsNil(el) {
		p := el.Get("parentNode")
		if !jsNil(p) {
			p.Call("removeChild", el)
		}
	}
	r.rootEl = js.Undefined()
}

func (r *mountedForRow) insertBefore(parent, refNode js.Value) {
	if !jsNil(r.mark) {
		r.moveRange(parent, refNode, false)
		return
	}
	if len(r.nodes) > 0 {
		for i := 0; i < len(r.nodes); i++ {
			insertBeforeOrAppend(parent, r.nodes[i], refNode)
		}
		return
	}
	el := r.ensureRootEl()
	if !jsNil(el) {
		insertBeforeOrAppend(parent, el, refNode)
	}
}

func (r *mountedForRow) handle() view.ElementHandle {
	el := r.contentFirst()
	if jsNil(el) {
		return nil
	}
	return wasmel.New(el)
}

func (r *mountedForRow) releaseBatch(clearSlots bool) {
	if r.batch != nil {
		r.batch.refs--
		if r.batch.refs <= 0 {
			r.batch.free()
		} else if clearSlots && !jsNil(r.batch.els) && r.rootElemIdx >= 0 {
			end := r.elemEnd
			if end <= r.rootElemIdx {
				end = r.rootElemIdx + 1
			}
			for k := int(r.rootElemIdx); k < int(end); k++ {
				r.batch.els.SetIndex(k, js.Null())
			}
		}
		r.batch = nil
	}
	r.rootEl = js.Undefined()
}

type forRowSlice []view.ForRow

func (s forRowSlice) Len() int { return len(s) }
func (s forRowSlice) Key(i int) string {
	return s[i].Key
}
func (s forRowSlice) Render(i int, rowCtx context.Context) view.Node {
	if s[i].Render == nil {
		return nil
	}
	return s[i].Render(rowCtx)
}

type forCursorIndexed struct {
	base    view.ForCursor
	indices []int
	keys    []string
}

func (s forCursorIndexed) Len() int { return len(s.indices) }
func (s forCursorIndexed) Key(i int) string {
	return s.keys[s.indices[i]]
}
func (s forCursorIndexed) Render(i int, rowCtx context.Context) view.Node {
	return s.base.Render(s.indices[i], rowCtx)
}

func mountFor(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.ForNode, soleChild bool) mountedRange {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	r := mountForBuild(ctx, rt, parent, beforeNode, n, soleChild)
	ok = true
	return r
}

func mountForBuild(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.ForNode, soleChild bool) mountedRange {
	if n == nil || (n.Rows == nil && n.RowsFast == nil) {
		return mountedRange{}
	}
	var endMarker js.Value
	if !soleChild {
		endMarker = rt.js.newComment("/$f")
		insertBeforeOrAppend(parent, endMarker, beforeNode)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var rowsOwner *rx.Owner
	var rows []*mountedForRow

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			for _, r := range rows {
				if rowsOwner == nil && r.owner != nil {
					r.owner.Dispose()
				}
				if !soleChild {
					r.removeDOM()
				}
				r.releaseBatch(false)
			}
			rows = nil
			rowsOwner = nil
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		var next view.ForCursor
		if n.RowsFast != nil {
			next = n.RowsFast(t)
		} else {
			next = forRowSlice(n.Rows(t))
		}
		curParent := parent
		if !soleChild {
			if p := endMarker.Get("parentNode"); !jsNil(p) {
				curParent = p
			}
		}
		rows = reconcileForWithRowsOwner(ctx, rt, parentOwner, &rowsOwner, curParent, endMarker, soleChild, n, rows, next)
	})

	if soleChild {
		return mountedRange{}
	}
	return mountedRange{nodes: []js.Value{endMarker}}
}

func ensureRowsOwner(parentOwner *rx.Owner, rowsOwner **rx.Owner) *rx.Owner {
	if rowsOwner == nil {
		return parentOwner
	}
	if *rowsOwner == nil && parentOwner != nil {
		*rowsOwner = parentOwner.NewChild()
	}
	if *rowsOwner != nil {
		return *rowsOwner
	}
	return parentOwner
}

func bulkClearForRows(rt *wasmRuntime, parent js.Value, prev []*mountedForRow, rowsOwner **rx.Owner) {
	hasGroupOwner := rowsOwner != nil && *rowsOwner != nil
	if hasGroupOwner {
		(*rowsOwner).Dispose()
		*rowsOwner = nil
	}
	if rt.domBridge.enabled {
		var firstBatchID int32
		var firstBatchFreed bool
		if len(prev) > 0 && prev[0].batch != nil && prev[0].batch.id != 0 {
			firstBatchID = prev[0].batch.id
		}
		for _, r := range prev {
			if !hasGroupOwner && r.owner != nil {
				r.owner.Dispose()
			}
			if r.batch != nil {
				r.batch.refs--
				if r.batch.refs <= 0 {
					if r.batch.id != 0 && r.batch.id == firstBatchID {
						r.batch.id = 0
						firstBatchFreed = true
					} else {
						r.batch.free()
					}
				}
				r.batch = nil
			}
			r.rootEl = js.Undefined()
		}
		if !firstBatchFreed {
			firstBatchID = 0
		}
		rt.domBridge.clearParent.Invoke(parent, firstBatchID)
		return
	}
	for _, r := range prev {
		if !hasGroupOwner && r.owner != nil {
			r.owner.Dispose()
		}
		r.releaseBatch(false)
	}
	parent.Set("textContent", "")
}

func reconcileFor(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	prev []*mountedForRow,
	next view.ForCursor,
) []*mountedForRow {
	return reconcileForWithRowsOwner(ctx, rt, parentOwner, nil, parent, endMarker, soleChild, fn, prev, next)
}

func reconcileForWithRowsOwner(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	rowsOwner **rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	prev []*mountedForRow,
	next view.ForCursor,
) []*mountedForRow {
	nextLen := 0
	if next != nil {
		nextLen = next.Len()
	}

	// Fast Path 1: Bulk Clear.
	if nextLen == 0 {
		if len(prev) == 0 {
			return nil
		}
		if fn.BeforeReorder != nil {
			fn.BeforeReorder()
		}
		if soleChild && fn.OnRowExit == nil {
			bulkClearForRows(rt, parent, prev, rowsOwner)
		} else {
			for _, r := range prev {
				removeForRow(fn, r)
			}
		}
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return nil
	}

	// Fast Path 2a: Initial Mount (prev empty).
	if len(prev) == 0 {
		if fn.BeforeReorder != nil {
			fn.BeforeReorder()
		}
		rowParent := ensureRowsOwner(parentOwner, rowsOwner)
		created, postMount := batchCreateForRowsRange(ctx, rt, rowParent, parent, endMarker, soleChild, fn, next, 0, nextLen, nil, nil, true)
		for _, pm := range postMount {
			rt.afterAttach(pm)
		}
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return created
	}

	// Fast Path 3a: Bulk Append (all prev keys match prefix of next).
	if nextLen > len(prev) {
		isPrefix := true
		for i := range prev {
			if prev[i].key != next.Key(i) {
				isPrefix = false
				break
			}
		}
		if isPrefix {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			oldLen := len(prev)
			var out []*mountedForRow
			if cap(prev) >= nextLen {
				out = prev[:nextLen]
			} else {
				out = make([]*mountedForRow, nextLen)
				copy(out, prev)
			}
			rowParent := ensureRowsOwner(parentOwner, rowsOwner)
			_, postMount := batchCreateForRowsRange(ctx, rt, rowParent, parent, endMarker, soleChild, fn, next, oldLen, nextLen-oldLen, nil, out[oldLen:], true)
			for _, pm := range postMount {
				rt.afterAttach(pm)
			}
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return out
		}
	}

	// Fast Path 3b: Prefix Shrink (all next keys match prefix of prev).
	if nextLen < len(prev) {
		isPrefix := true
		for i := 0; i < nextLen; i++ {
			if prev[i].key != next.Key(i) {
				isPrefix = false
				break
			}
		}
		if isPrefix {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			useQueued := fn.OnRowExit == nil && rt.domBridge.enabled
			queuedAny := false
			for i := nextLen; i < len(prev); i++ {
				if useQueued && queueRemoveForRow(rt, prev[i]) {
					queuedAny = true
				} else {
					removeForRow(fn, prev[i])
				}
				prev[i] = nil
			}
			if queuedAny && fn.AfterReorder != nil {
				rt.flushDOMOps()
			}
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return prev[:nextLen]
		}
	}

	// Fast Path 3c: Same-length no-op or 2-Row Swap (zero map/LIS allocations).
	if nextLen == len(prev) {
		mismatchA, mismatchB := -1, -1
		var keyA, keyB string
		mismatches := 0
		for i := range prev {
			nk := next.Key(i)
			if prev[i].key != nk {
				mismatches++
				if mismatches == 1 {
					mismatchA = i
					keyA = nk
				} else if mismatches == 2 {
					mismatchB = i
					keyB = nk
				} else {
					break
				}
			}
		}
		if mismatches == 0 {
			return prev
		}
		if mismatches == 2 && prev[mismatchA].key == keyB && prev[mismatchB].key == keyA {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			ra := prev[mismatchA]
			rb := prev[mismatchB]
			if rt.domBridge.enabled &&
				len(ra.nodes) == 0 && len(rb.nodes) == 0 &&
				ra.batch != nil && ra.batch.id != 0 &&
				rb.batch != nil && rb.batch.id != 0 {
				rt.domBridge.swapRows.Invoke(ra.batch.id, ra.rootElemIdx, rb.batch.id, rb.rootElemIdx)
			} else if mismatchB == mismatchA+1 {
				if refA := ra.firstNode(); !jsNil(refA) {
					rb.insertBefore(parent, refA)
				}
			} else {
				findRefAfter := func(start int) js.Value {
					for k := start; k < len(prev); k++ {
						if first := prev[k].firstNode(); !jsNil(first) {
							return first
						}
					}
					if !soleChild {
						return endMarker
					}
					return js.Null()
				}
				refA := findRefAfter(mismatchA + 1)
				refB := findRefAfter(mismatchB + 1)
				rb.insertBefore(parent, refA)
				ra.insertBefore(parent, refB)
			}
			prev[mismatchA], prev[mismatchB] = rb, ra
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return prev
		}
	}

	// Fast Path 3d: Single-Row Remove (zero map/LIS allocations).
	if nextLen == len(prev)-1 {
		idx := 0
		for idx < nextLen && prev[idx].key == next.Key(idx) {
			idx++
		}
		match := true
		for j := idx; j < nextLen; j++ {
			if prev[j+1].key != next.Key(j) {
				match = false
				break
			}
		}
		if match {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			if fn.OnRowExit == nil && rt.domBridge.enabled && queueRemoveForRow(rt, prev[idx]) {
				if fn.AfterReorder != nil {
					rt.flushDOMOps()
				}
			} else {
				removeForRow(fn, prev[idx])
			}
			copy(prev[idx:], prev[idx+1:])
			prev[len(prev)-1] = nil
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return prev[:nextLen]
		}
	}

	// Map old rows by key for overlap detection & LIS reconciliation.
	oldByKey := make(map[string]int, len(prev))
	for i, r := range prev {
		oldByKey[r.key] = i
	}

	nextKeys := make([]string, nextLen)
	overlap := 0
	for i := 0; i < nextLen; i++ {
		k := next.Key(i)
		nextKeys[i] = k
		if _, ok := oldByKey[k]; ok {
			overlap++
		}
	}

	// Fast Path 2b: Bulk Replace (0 overlapping keys).
	if overlap == 0 && fn.OnRowExit == nil && fn.BeforeReorder == nil {
		oldByKey = nil
		if soleChild {
			bulkClearForRows(rt, parent, prev, rowsOwner)
		} else {
			hadGroup := rowsOwner != nil && *rowsOwner != nil
			if hadGroup {
				(*rowsOwner).Dispose()
				*rowsOwner = nil
			}
			for _, r := range prev {
				if !hadGroup && r.owner != nil {
					r.owner.Dispose()
				}
				r.removeDOM()
				r.releaseBatch(false)
			}
		}
		rowParent := ensureRowsOwner(parentOwner, rowsOwner)
		created, postMount := batchCreateForRowsRange(ctx, rt, rowParent, parent, endMarker, soleChild, fn, next, 0, nextLen, nextKeys, nil, true)
		for _, pm := range postMount {
			rt.afterAttach(pm)
		}
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return created
	}

	// Fast Path 4: General Update / Filter / Swap / Remove with LIS minimal moves.
	if fn.BeforeReorder != nil {
		fn.BeforeReorder()
	}

	// Identify which old indices survive and whether they are already in order.
	surviving := make([]bool, len(prev))
	newIndices := make([]int, 0, nextLen-overlap)
	nextRows := make([]*mountedForRow, nextLen)
	oldIdxPerNext := make([]int, nextLen)
	allInOrder := true
	lastOldIdx := -1

	for i := 0; i < nextLen; i++ {
		if oldIdx, ok := oldByKey[nextKeys[i]]; ok && !surviving[oldIdx] {
			surviving[oldIdx] = true
			nextRows[i] = prev[oldIdx]
			oldIdxPerNext[i] = oldIdx
			if oldIdx < lastOldIdx {
				allInOrder = false
			}
			lastOldIdx = oldIdx
		} else {
			oldIdxPerNext[i] = -1
			newIndices = append(newIndices, i)
		}
	}

	// Remove deleted rows before reordering.
	useQueued := fn.OnRowExit == nil && rt.domBridge.enabled
	queuedAny := false
	for i, r := range prev {
		if !surviving[i] {
			if useQueued && queueRemoveForRow(rt, r) {
				queuedAny = true
			} else {
				removeForRow(fn, r)
			}
		}
	}

	// Pure filter fast path: zero new rows and all surviving rows already in DOM order.
	if len(newIndices) == 0 && allInOrder {
		if queuedAny && fn.AfterReorder != nil {
			rt.flushDOMOps()
		}
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return nextRows
	}

	if queuedAny {
		rt.flushDOMOps()
	}

	// Batch-create any newly inserted rows without committing yet.
	var postMount []func()
	if len(newIndices) > 0 {
		sub := forCursorIndexed{base: next, indices: newIndices, keys: nextKeys}
		var created []*mountedForRow
		rowParent := ensureRowsOwner(parentOwner, rowsOwner)
		created, postMount = batchCreateForRowsRange(ctx, rt, rowParent, parent, endMarker, soleChild, fn, sub, 0, len(newIndices), nil, nil, false)
		for k, idx := range newIndices {
			nextRows[idx] = created[k]
		}
	}

	// Compute LIS on surviving old indices.
	inLIS := computeLISFlags(oldIdxPerNext)

	// Walk backwards from end to start, issuing minimal insertBefore calls.
	nextSibling := endMarker
	if soleChild {
		nextSibling = js.Null()
	}
	for i := len(nextRows) - 1; i >= 0; i-- {
		r := nextRows[i]
		if oldIdxPerNext[i] == -1 {
			r.insertBefore(parent, nextSibling)
			if fn.OnRowMount != nil {
				rt.afterAttach(func() { fn.OnRowMount(r.key, r.handle()) })
			}
			if first := r.firstNode(); !jsNil(first) {
				nextSibling = first
			}
			continue
		}
		if !inLIS[i] {
			r.insertBefore(parent, nextSibling)
		}
		if first := r.firstNode(); !jsNil(first) {
			nextSibling = first
		}
	}

	for _, pm := range postMount {
		rt.afterAttach(pm)
	}

	if fn.AfterReorder != nil {
		fn.AfterReorder()
	}
	return nextRows
}

func queueRemoveForRow(rt *wasmRuntime, r *mountedForRow) bool {
	if r == nil || r.exiting {
		return false
	}
	if len(r.nodes) == 0 && r.batch != nil && r.batch.id != 0 && rt.domBridge.enabled {
		bid := r.batch.id
		if r.owner != nil {
			r.owner.Dispose()
		}
		cnt := r.elemEnd - r.rootElemIdx
		if cnt < 1 {
			cnt = 1
		}
		rt.domBridge.appendOpRecord(opRemoveEl, bid, r.rootElemIdx, cnt, 0)
		r.rootEl = js.Undefined()
		r.batch.refs--
		if r.batch.refs <= 0 {
			rt.domBridge.queueOpRaw(opFreeBatch, bid, 0)
			r.batch.els = js.Undefined()
			r.batch.id = 0
		}
		r.batch = nil
		return true
	}
	return false
}

func removeForRow(fn *view.ForNode, r *mountedForRow) {
	if r == nil || r.exiting {
		return
	}
	if fn.OnRowExit != nil {
		h := r.handle()
		if h != nil {
			r.exiting = true
			handled := fn.OnRowExit(r.key, h, func() {
				if r.owner != nil {
					r.owner.Dispose()
				}
				r.removeDOM()
				r.releaseBatch(true)
			})
			if handled {
				return
			}
			r.exiting = false
		}
	}
	if r.owner != nil {
		r.owner.Dispose()
	}
	r.removeDOM()
	r.releaseBatch(true)
}

func batchCreateForRows(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	specs view.ForCursor,
	commitToParent bool,
) []*mountedForRow {
	n := 0
	if specs != nil {
		n = specs.Len()
	}
	rows, postMount := batchCreateForRowsRange(ctx, rt, parentOwner, parent, endMarker, soleChild, fn, specs, 0, n, nil, nil, commitToParent)
	for _, pm := range postMount {
		rt.afterAttach(pm)
	}
	return rows
}

func batchCreateForRowsRange(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	specs view.ForCursor,
	start int,
	n int,
	preKeys []string,
	dst []*mountedForRow,
	commitToParent bool,
) ([]*mountedForRow, []func()) {
	out := dst
	if out == nil {
		out = make([]*mountedForRow, n)
	}
	if n == 0 || specs == nil {
		return out, nil
	}
	if devhook.Enabled && n >= 20 {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(n)+" rows")
		}()
	}
	rowSlab := make([]mountedForRow, n)

	if rt.js.canUseTemplateHTML && !rt.inSVG {
		b := rt.getHTMLBuf()
		b.grow(n * 256)
		batch := &domBatch{rt: rt, refs: n}
		st := &serializeState{
			rt:           rt,
			b:            b,
			batch:        batch,
			batchManaged: true,
			slabHint:     n,
			needEls:      fn.OnRowMount != nil,
		}
		allSingleElem := true
		owners := rxinternal.NewChildOwners(parentOwner, n).([]rx.Owner)

		// Stream row-by-row: render and serialize each row immediately so temporary
		// *view.ElementNode trees die right away instead of pinning N trees live in GC.
		for i := 0; i < n; i++ {
			st.captureStatic = i < 8
			ro := &owners[i]
			rCtx := rx.WithOwner(ctx, ro)
			rNode := specs.Render(start+i, rCtx)
			elNode, ok := rNode.(*view.ElementNode)
			if !ok || !canFastMountElement(rt, elNode) {
				allSingleElem = false
				break
			}
			row := &rowSlab[i]
			if preKeys != nil {
				row.key = preKeys[i]
			} else {
				row.key = specs.Key(start + i)
			}
			row.owner = ro
			row.batch = batch
			row.rootElemIdx = int32(st.serializeElement(rCtx, ro, elNode, false))
			row.elemEnd = int32(st.elemCount)
			out[i] = row
		}
		st.captureStatic = false

		if allSingleElem {
			htmlStr := b.unsafeString()
			mountedOK := false
			var frag js.Value
			if rt.domBridge.enabled {
				var targetParent, targetBefore js.Value
				if commitToParent {
					targetParent = parent
					if !soleChild {
						targetBefore = endMarker
					}
				}
				var batchID int
				ok := true
				func() {
					defer func() {
						if recover() != nil {
							ok = false
						}
					}()
					batchID = rt.domBridge.mountHTML.Invoke(targetParent, targetBefore, htmlStr, st.needEls, !st.needEls).Int()
				}()
				rt.putHTMLBuf(b)
				if ok {
					batch.id = int32(batchID)
					mountedOK = true
				}
			} else {
				tpl := rt.js.newElement("template")
				ok := true
				func() {
					defer func() {
						if recover() != nil {
							ok = false
						}
					}()
					setTemplateHTMLCached(rt.js, tpl, htmlStr)
				}()
				rt.putHTMLBuf(b)
				if ok {
					frag = tpl.Get("content")
					if st.needEls {
						batch.els = rt.js.arrayObj.Call("from", frag.Call("querySelectorAll", "*"))
					} else {
						batch.els = rt.js.arrayObj.Call("from", frag.Get("children"))
					}
					mountedOK = true
				}
			}

			if mountedOK {
				if !st.needEls {
					for i := range rowSlab {
						rowSlab[i].rootElemIdx = int32(i)
						rowSlab[i].elemEnd = int32(i + 1)
					}
				}
				st.applyInitCSSProps()
				st.resolveEager()
				if commitToParent {
					if !jsNil(frag) {
						if soleChild {
							parent.Call("appendChild", frag)
						} else {
							insertBeforeOrAppend(parent, frag, endMarker)
						}
					}
					rt.afterAttach(func() {
						st.runPostMount()
						if fn.OnRowMount != nil {
							for _, r := range out {
								fn.OnRowMount(r.key, r.handle())
							}
						}
					})
					return out, nil
				}
				for _, r := range out {
					r.ensureRootEl()
				}
				pm := st.postMount
				st.postMount = nil
				return out, pm
			}
			batch.aborted = true
			rt.js.canUseTemplateHTML = false
		} else {
			rt.putHTMLBuf(b)
		}

		// Partial owners created before fallback must be cleaned up.
		for i := range owners {
			owners[i].Dispose()
		}
		for i := range rowSlab {
			rowSlab[i] = mountedForRow{}
		}
	}

	// Direct DOM fallback per row.
	for i := 0; i < n; i++ {
		ro := parentOwner.NewChild()
		rCtx := rx.WithOwner(ctx, ro)
		rNode := specs.Render(start+i, rCtx)
		var targetParent js.Value
		var targetBefore js.Value
		if commitToParent {
			targetParent = parent
			if !soleChild {
				targetBefore = endMarker
			}
		} else {
			targetParent = rt.js.createDocFrag.Invoke()
		}
		// A row that is not a single element gets a start mark, so its whole
		// range can be moved and removed (see moveRange).
		var mark js.Value
		if _, single := rNode.(*view.ElementNode); !single {
			mark = rt.js.newComment("$fr")
			insertBeforeOrAppend(targetParent, mark, targetBefore)
		}
		mr, _ := mountNode(rCtx, rt, targetParent, targetBefore, rNode)
		key := ""
		if preKeys != nil {
			key = preKeys[i]
		} else {
			key = specs.Key(start + i)
		}
		rowSlab[i] = mountedForRow{
			key:   key,
			owner: ro,
			nodes: mr.nodes,
			mark:  mark,
		}
		r := &rowSlab[i]
		if commitToParent && fn.OnRowMount != nil {
			rt.afterAttach(func() { fn.OnRowMount(r.key, r.handle()) })
		}
		out[i] = r
	}
	return out, nil
}

// computeLISFlags returns a boolean slice marking indices in oldIdxPerNext that
// belong to the Longest Increasing Subsequence of surviving old indices.
func computeLISFlags(oldIdxPerNext []int) []bool {
	n := len(oldIdxPerNext)
	inLIS := make([]bool, n)
	if n == 0 {
		return inLIS
	}

	tails := make([]int, 0, n)
	tailPos := make([]int, 0, n)
	prevPos := make([]int, n)
	for i := range prevPos {
		prevPos[i] = -1
	}

	for i, val := range oldIdxPerNext {
		if val < 0 {
			continue
		}
		lo, hi := 0, len(tails)
		for lo < hi {
			mid := (lo + hi) >> 1
			if tails[mid] < val {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		if lo > 0 {
			prevPos[i] = tailPos[lo-1]
		}
		if lo == len(tails) {
			tails = append(tails, val)
			tailPos = append(tailPos, i)
		} else {
			tails[lo] = val
			tailPos[lo] = i
		}
	}

	if len(tailPos) > 0 {
		for k := tailPos[len(tailPos)-1]; k >= 0; k = prevPos[k] {
			inLIS[k] = true
		}
	}
	return inLIS
}

// Fast HTML escaping & integer formatting helpers (zero fmt/html overhead)

func writeEscapedText(b *htmlBuf, s string) {
	if simdfast.Enabled && len(s) >= 16 {
		idx := simdfast.FindHTMLEscapeText(s)
		if idx < 0 {
			b.writeString(s)
			return
		}
		writeEscapedTextSlow(b, s, idx)
		return
	}
	for i := 0; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&1 != 0 {
			writeEscapedTextSlow(b, s, i)
			return
		}
	}
	b.writeString(s)
}

//go:noinline
func writeEscapedTextSlow(b *htmlBuf, s string, first int) {
	start := 0
	for i := first; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&1 == 0 {
			continue
		}
		if i > start {
			b.writeString(s[start:i])
		}
		switch s[i] {
		case '&':
			b.writeString("&amp;")
		case '<':
			b.writeString("&lt;")
		case '>':
			b.writeString("&gt;")
		}
		start = i + 1
	}
	if start < len(s) {
		b.writeString(s[start:])
	}
}

func writeEscapedAttr(b *htmlBuf, s string) {
	if simdfast.Enabled && len(s) >= 16 {
		idx := simdfast.FindHTMLEscapeAttr(s)
		if idx < 0 {
			b.writeString(s)
			return
		}
		writeEscapedAttrSlow(b, s, idx)
		return
	}
	for i := 0; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&2 != 0 {
			writeEscapedAttrSlow(b, s, i)
			return
		}
	}
	b.writeString(s)
}

//go:noinline
func writeEscapedAttrSlow(b *htmlBuf, s string, first int) {
	start := 0
	for i := first; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&2 == 0 {
			continue
		}
		if i > start {
			b.writeString(s[start:i])
		}
		switch s[i] {
		case '&':
			b.writeString("&amp;")
		case '<':
			b.writeString("&lt;")
		case '>':
			b.writeString("&gt;")
		case '"':
			b.writeString("&#34;")
		case '\'':
			b.writeString("&#39;")
		}
		start = i + 1
	}
	if start < len(s) {
		b.writeString(s[start:])
	}
}

func watchSafe(ctx context.Context, rt *wasmRuntime, fn func(t *rx.Track)) {
	owner, _ := rx.OwnerFromContext(ctx)
	rx.WatchSync(ctx, func(t *rx.Track) {
		defer func() {
			if r := recover(); r != nil {
				pe := recoverToPanicError(r)
				if owner != nil && owner.ReportError(pe) {
					return
				}
				rt.reportError(ctx, pe)
			}
		}()
		fn(t)
	})
}

func intToString(v int) string {
	return strconv.Itoa(v)
}

func writeInt(b *strings.Builder, v int) {
	var buf [24]byte
	b.Write(strconv.AppendInt(buf[:0], int64(v), 10))
}

func writeIntBuf(b *htmlBuf, v int) {
	b.buf = strconv.AppendInt(b.buf, int64(v), 10)
}

func joinNonEmpty(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + " " + b
}

// retagOwnerDOM makes the data-fw-owner attribute of a hydrated element carry
// the client-side component ID. The server renders its own owner IDs into the
// HTML, which mean nothing to the page; the component inspector finds a
// component's elements by the client ID. Without -tags fwdev it does nothing.
func retagOwnerDOM(el *view.ElementNode, dom js.Value) {
	if !devhook.Enabled || el == nil || jsNil(dom) {
		return
	}
	for _, it := range el.Items {
		a, ok := it.(view.Attr)
		if !ok || a.Name != devcomp.OwnerAttr {
			continue
		}
		if jsString(dom.Call("getAttribute", a.Name)) != a.Value {
			dom.Call("setAttribute", a.Name, a.Value)
		}
		return
	}
}
