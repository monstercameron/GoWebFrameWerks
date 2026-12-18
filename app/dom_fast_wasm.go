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
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/simdfast"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

var devOwnerDOMSeq atomic.Uint64

func registerDevOwnerDOM(owner *rx.Owner, domNode js.Value, tag string) {
	if !devhook.Enabled || owner == nil || tag == "" || domNode.IsUndefined() || domNode.IsNull() {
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
	if !devhook.Enabled || el.IsUndefined() || el.IsNull() {
		return
	}
	if el.Get("nodeType").Int() == 3 {
		el = el.Get("parentElement")
		if el.IsUndefined() || el.IsNull() {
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

func (b *htmlBuf) unsafeString() string {
	if len(b.buf) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b.buf), len(b.buf))
}

var (
	htmlBufMu   sync.Mutex
	htmlBufFree [4]*htmlBuf
	htmlBufN    int
)

func getHTMLBuf() *htmlBuf {
	htmlBufMu.Lock()
	if htmlBufN > 0 {
		htmlBufN--
		b := htmlBufFree[htmlBufN]
		htmlBufFree[htmlBufN] = nil
		htmlBufMu.Unlock()
		b.buf = b.buf[:0]
		return b
	}
	htmlBufMu.Unlock()
	return &htmlBuf{buf: make([]byte, 0, 4096)}
}

func putHTMLBuf(b *htmlBuf) {
	if b == nil || cap(b.buf) > 1<<20 {
		return
	}
	b.buf = b.buf[:0]
	htmlBufMu.Lock()
	if htmlBufN < len(htmlBufFree) {
		htmlBufFree[htmlBufN] = b
		htmlBufN++
	}
	htmlBufMu.Unlock()
}

// wasmElHandle implements view.ElementHandle over a browser js.Value element.
type wasmElHandle struct {
	el js.Value
}

func (h wasmElHandle) Focus() {
	if !h.el.IsUndefined() && !h.el.IsNull() {
		h.el.Call("focus")
	}
}

func (h wasmElHandle) Blur() {
	if !h.el.IsUndefined() && !h.el.IsNull() {
		h.el.Call("blur")
	}
}

func (h wasmElHandle) ScrollIntoView(opts view.ScrollOpts) {
	if h.el.IsUndefined() || h.el.IsNull() {
		return
	}
	if opts.Behavior == "" && opts.Block == "" && opts.Inline == "" {
		h.el.Call("scrollIntoView")
		return
	}
	o := js.Global().Get("Object").New()
	if opts.Behavior != "" {
		o.Set("behavior", opts.Behavior)
	}
	if opts.Block != "" {
		o.Set("block", opts.Block)
	}
	if opts.Inline != "" {
		o.Set("inline", opts.Inline)
	}
	h.el.Call("scrollIntoView", o)
}

func (h wasmElHandle) ShowModal() {
	if !h.el.IsUndefined() && !h.el.IsNull() {
		h.el.Call("showModal")
	}
}

func (h wasmElHandle) Close() {
	if !h.el.IsUndefined() && !h.el.IsNull() {
		h.el.Call("close")
	}
}

func (h wasmElHandle) Select() {
	if !h.el.IsUndefined() && !h.el.IsNull() {
		h.el.Call("select")
	}
}

func (h wasmElHandle) BoundingRect() view.Rect {
	if h.el.IsUndefined() || h.el.IsNull() {
		return view.Rect{}
	}
	r := h.el.Call("getBoundingClientRect")
	return view.Rect{
		Top:    jsFloat(r.Get("top")),
		Left:   jsFloat(r.Get("left")),
		Right:  jsFloat(r.Get("right")),
		Bottom: jsFloat(r.Get("bottom")),
		Width:  jsFloat(r.Get("width")),
		Height: jsFloat(r.Get("height")),
	}
}

func (h wasmElHandle) IsConnected() bool {
	if h.el.IsUndefined() || h.el.IsNull() {
		return false
	}
	return jsBool(h.el.Get("isConnected"))
}

func (h wasmElHandle) RawJS() (any, bool) {
	if h.el.IsUndefined() || h.el.IsNull() {
		return nil, false
	}
	return h.el, true
}

// mountedRange tracks the live DOM nodes produced by a control-flow branch or node.
type mountedRange struct {
	nodes []js.Value
}

func (mr *mountedRange) removeAll() {
	for i := len(mr.nodes) - 1; i >= 0; i-- {
		n := mr.nodes[i]
		if !n.IsUndefined() && !n.IsNull() {
			p := n.Get("parentNode")
			if !p.IsUndefined() && !p.IsNull() {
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
	if !b.els.IsUndefined() && !b.els.IsNull() {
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
	childNode    view.Node
	rawHTML      string
	inSVG        bool
}

type bridgeTextWatcher struct {
	batch   *domBatch
	evalFn  func(view.TrackToken) string
	initB   *htmlBuf
	last    string
	elemIdx int32
}

type bridgeIntWatcher struct {
	batch   *domBatch
	evalFn  func(view.TrackToken) int
	initB   *htmlBuf
	last    int
	elemIdx int32
}

type bridgeClassWatcher struct {
	batch   *domBatch
	evalFn  func(view.TrackToken) string
	initB   *htmlBuf
	last    string
	elemIdx int32
}

type bridgeAttrWatcher struct {
	batch    *domBatch
	evalFn   func(view.TrackToken) string
	initB    *htmlBuf
	attrName string
	last     string
	elemIdx  int32
	isURL    bool
}

type serializeState struct {
	rt           *wasmRuntime
	b            *htmlBuf
	batch        *domBatch
	batchManaged bool
	batchOwner   *rx.Owner
	elemCount    int
	needEls      bool
	hasChildMut  bool
	slabHint     int
	textSlab     []bridgeTextWatcher
	textSlabCap  int
	intSlab      []bridgeIntWatcher
	intSlabCap   int
	classSlab    []bridgeClassWatcher
	classSlabCap int
	attrSlab     []bridgeAttrWatcher
	attrSlabCap  int
	eager        []eagerItem
	textAnchors  []textAnchor
	postMount    []func()
	batchOwners  map[*rx.Owner]struct{}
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

var (
	validTagByte = func() [256]uint8 {
		var t [256]uint8
		for c := 'a'; c <= 'z'; c++ {
			t[c] = 3
		}
		for c := 'A'; c <= 'Z'; c++ {
			t[c] = 3
		}
		for c := '0'; c <= '9'; c++ {
			t[c] = 1
		}
		t['-'] = 1
		return t
	}()

	validAttrByte = func() [256]uint8 {
		var t [256]uint8
		for c := 'a'; c <= 'z'; c++ {
			t[c] = 3
		}
		for c := 'A'; c <= 'Z'; c++ {
			t[c] = 3
		}
		for c := '0'; c <= '9'; c++ {
			t[c] = 1
		}
		t['_'] = 3
		t[':'] = 3
		t['.'] = 1
		t['-'] = 1
		return t
	}()

	htmlEscapeMask = [256]uint8{
		'&':  3,
		'<':  3,
		'>':  3,
		'"':  2,
		'\'': 2,
	}
)

func isValidTagASCII(tag string) bool {
	if len(tag) == 0 || validTagByte[tag[0]]&2 == 0 {
		return false
	}
	for i := 1; i < len(tag); i++ {
		if validTagByte[tag[i]] == 0 {
			return false
		}
	}
	return true
}

func isValidAttrASCII(name string) bool {
	if len(name) == 0 || validAttrByte[name[0]]&2 == 0 {
		return false
	}
	for i := 1; i < len(name); i++ {
		if validAttrByte[name[i]] == 0 {
			return false
		}
	}
	return true
}

func eqFoldASCII(a, lowerB string) bool {
	if len(a) != len(lowerB) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerB[i] {
			return false
		}
	}
	return true
}

func isBlockedAttrFast(name string) bool {
	// Precondition: name passed isValidAttrASCII (len > 0, no spaces/controls).
	c0 := name[0]
	if c0 != 'o' && c0 != 'O' && c0 != 's' && c0 != 'S' {
		return false
	}
	if c0 == 'o' || c0 == 'O' {
		return len(name) >= 2 && (name[1] == 'n' || name[1] == 'N')
	}
	return len(name) == 6 && eqFoldASCII(name, "srcdoc")
}

func isClassAttrFast(name string) bool {
	if len(name) != 5 {
		return false
	}
	if name == "class" {
		return true
	}
	c0 := name[0]
	return (c0 == 'c' || c0 == 'C') && eqFoldASCII(name, "class")
}

func isStyleAttrFast(name string) bool {
	if len(name) != 5 {
		return false
	}
	if name == "style" {
		return true
	}
	c0 := name[0]
	return (c0 == 's' || c0 == 'S') && eqFoldASCII(name, "style")
}

func isURLAttrFast(name string) bool {
	switch len(name) {
	case 3:
		if name == "src" {
			return true
		}
		c0 := name[0]
		return (c0 == 's' || c0 == 'S') && eqFoldASCII(name, "src")
	case 4:
		if name == "href" || name == "cite" {
			return true
		}
		c0 := name[0]
		if c0 != 'h' && c0 != 'H' && c0 != 'c' && c0 != 'C' {
			return false
		}
		return eqFoldASCII(name, "href") || eqFoldASCII(name, "cite")
	case 6:
		if name == "action" || name == "poster" {
			return true
		}
		c0 := name[0]
		if c0 != 'a' && c0 != 'A' && c0 != 'p' && c0 != 'P' {
			return false
		}
		return eqFoldASCII(name, "action") || eqFoldASCII(name, "poster")
	case 10:
		if name == "xlink:href" || name == "formaction" {
			return true
		}
		c0 := name[0]
		if c0 != 'x' && c0 != 'X' && c0 != 'f' && c0 != 'F' {
			return false
		}
		return eqFoldASCII(name, "xlink:href") || eqFoldASCII(name, "formaction")
	default:
		return false
	}
}

func isVoidHTMLTag(tag string) bool {
	switch len(tag) {
	case 2:
		if tag == "br" || tag == "hr" {
			return true
		}
		c0 := tag[0]
		if c0 != 'b' && c0 != 'B' && c0 != 'h' && c0 != 'H' {
			return false
		}
		return eqFoldASCII(tag, "br") || eqFoldASCII(tag, "hr")
	case 3:
		if tag == "img" || tag == "col" || tag == "wbr" {
			return true
		}
		c0 := tag[0]
		if c0 != 'i' && c0 != 'I' && c0 != 'c' && c0 != 'C' && c0 != 'w' && c0 != 'W' {
			return false
		}
		return eqFoldASCII(tag, "img") || eqFoldASCII(tag, "col") || eqFoldASCII(tag, "wbr")
	case 4:
		if tag == "meta" || tag == "link" || tag == "area" || tag == "base" {
			return true
		}
		c0 := tag[0]
		if c0 != 'm' && c0 != 'M' && c0 != 'l' && c0 != 'L' && c0 != 'a' && c0 != 'A' && c0 != 'b' && c0 != 'B' {
			return false
		}
		return eqFoldASCII(tag, "meta") || eqFoldASCII(tag, "link") || eqFoldASCII(tag, "area") || eqFoldASCII(tag, "base")
	case 5:
		if tag == "input" || tag == "embed" || tag == "param" || tag == "track" {
			return true
		}
		c0 := tag[0]
		if c0 != 'i' && c0 != 'I' && c0 != 'e' && c0 != 'E' && c0 != 'p' && c0 != 'P' && c0 != 't' && c0 != 'T' {
			return false
		}
		return eqFoldASCII(tag, "input") || eqFoldASCII(tag, "embed") || eqFoldASCII(tag, "param") || eqFoldASCII(tag, "track")
	case 6:
		if tag == "source" {
			return true
		}
		c0 := tag[0]
		return (c0 == 's' || c0 == 'S') && eqFoldASCII(tag, "source")
	default:
		return false
	}
}

func isSpecialHTMLTag(tag string) bool {
	switch len(tag) {
	case 4:
		if tag == "html" || tag == "head" || tag == "body" {
			return true
		}
		c0 := tag[0]
		if c0 != 'h' && c0 != 'H' && c0 != 'b' && c0 != 'B' {
			return false
		}
		return eqFoldASCII(tag, "html") || eqFoldASCII(tag, "head") || eqFoldASCII(tag, "body")
	case 5:
		if tag == "style" || tag == "title" {
			return true
		}
		c0 := tag[0]
		if c0 != 's' && c0 != 'S' && c0 != 't' && c0 != 'T' {
			return false
		}
		return eqFoldASCII(tag, "style") || eqFoldASCII(tag, "title")
	case 6:
		if tag == "script" {
			return true
		}
		c0 := tag[0]
		return (c0 == 's' || c0 == 'S') && eqFoldASCII(tag, "script")
	case 8:
		if tag == "template" || tag == "noscript" || tag == "textarea" {
			return true
		}
		c0 := tag[0]
		if c0 != 't' && c0 != 'T' && c0 != 'n' && c0 != 'N' {
			return false
		}
		return eqFoldASCII(tag, "template") || eqFoldASCII(tag, "noscript") || eqFoldASCII(tag, "textarea")
	default:
		return false
	}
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
	if !rt.js.canUseTemplateHTML || el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return false
	}
	if isSpecialHTMLTag(el.Tag) {
		return false
	}
	if rt.inSVG && el.Tag != "svg" {
		return false
	}
	if len(el.Tag) == 5 && (el.Tag == "table" || ((el.Tag[0] == 't' || el.Tag[0] == 'T') && eqFoldASCII(el.Tag, "table"))) {
		for _, it := range el.Items {
			if child, ok := it.(*view.ElementNode); ok && len(child.Tag) == 2 && (child.Tag == "tr" || eqFoldASCII(child.Tag, "tr")) {
				return false
			}
		}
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
		var out mountedRange
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if child, ok := item.(view.Node); ok {
				r, err := mountNode(ctx, rt, parent, beforeNode, child)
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
			tpl.Set("innerHTML", raw)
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
	var startMs float64
	if devhook.Enabled {
		startMs = devhook.NowMs()
	}
	b := getHTMLBuf()

	batch := &domBatch{rt: rt}
	st := &serializeState{
		rt:    rt,
		b:     b,
		batch: batch,
	}

	owner, _ := rx.OwnerFromContext(ctx)
	st.serializeElement(ctx, owner, el, false)

	htmlStr := b.unsafeString()
	if htmlStr == "" {
		putHTMLBuf(b)
		return js.Undefined(), true
	}

	if rt.domBridge.enabled {
		var batchID int
		ok := true
		func() {
			defer func() {
				if recover() != nil {
					ok = false
				}
			}()
			batchID = rt.domBridge.mountHTML.Invoke(parent, beforeNode, htmlStr, st.needEls, false).Int()
		}()
		putHTMLBuf(b)
		if !ok {
			batch.aborted = true
			rt.js.canUseTemplateHTML = false
			return js.Undefined(), false
		}
		batch.id = int32(batchID)
		rootEl := st.resolveEager()
		st.runPostMount()
		if (rootEl.IsUndefined() || rootEl.IsNull()) && st.needEls && batchID != 0 {
			rootEl = rt.domBridge.getEl.Invoke(batchID, 0)
		}
		if batch.refs == 0 {
			batch.free()
		}
		if rootEl.IsUndefined() || rootEl.IsNull() {
			if !beforeNode.IsUndefined() && !beforeNode.IsNull() {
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
		tpl.Set("innerHTML", htmlStr)
	}()
	putHTMLBuf(b)
	if !ok {
		batch.aborted = true
		rt.js.canUseTemplateHTML = false
		return js.Undefined(), false
	}

	frag := tpl.Get("content")
	rootEl := frag.Get("firstChild")
	if st.needEls {
		batch.els = frag.Call("querySelectorAll", "*")
	}

	st.resolveEager()
	insertBeforeOrAppend(parent, frag, beforeNode)
	st.runPostMount()

	if devhook.Enabled {
		if st.elemCount >= 50 || len(el.Items) >= 50 {
			devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(st.elemCount)+" elements")
		}
		registerDevOwnerDOM(owner, rootEl, el.Tag)
	}
	return rootEl, true
}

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

	// Pass 1: capture all childNodes anchors and BindText/BindInt open comment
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
				rb.Bind(wasmElHandle{el: elCopy})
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
				mh.Fn(mCtx, wasmElHandle{el: elCopy})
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
	for _, fn := range st.postMount {
		fn()
	}
	st.postMount = nil
}

// serializeElement writes el into st.buf in exact DFS preorder matching querySelectorAll("*").
// Kept intentionally small with cold/reactive helpers outlined so V8 TurboFan
// keeps the hot element-serialization frame tiny and fully tier-up optimized.
func (st *serializeState) serializeElement(ctx context.Context, owner *rx.Owner, el *view.ElementNode, inSVG bool) int {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return -1
	}
	elemIdx := st.elemCount
	st.elemCount++

	rt := st.rt

	var (
		extClassStr   string
		staticClass   string
		hasStaticCls  bool
		dynClassItem  view.DynamicAttr
		hasDynClass   bool
		firstDynAttr  view.DynamicAttr
		dynAttrCount  int
		staticStyle   string
		hasStatStyle  bool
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
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) {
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
					if it.Set && it.Value != "" {
						staticStyle = it.Value
						hasStatStyle = true
					}
					continue
				}
			}
			if it.Set {
				b.writeByte(' ')
				b.writeString(it.Name)
				if !it.Bool {
					val := it.Value
					if !it.BypassURLSanitize && isURLAttrFast(it.Name) {
						val, _ = sanitize.URL(val)
					}
					b.writeString(`="`)
					writeEscapedAttr(b, val)
					b.writeByte('"')
				}
			}

		case view.DynamicAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				dynClassItem = it
				hasDynClass = true
				continue
			}
			if dynAttrCount == 0 {
				firstDynAttr = it
			}
			dynAttrCount++

		case view.DynamicBoolAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) {
				continue
			}
			hasDynBool = true

		case view.DynamicStyleItem:
			hasDynStyle = true

		case view.DynamicCSSVarItem:
			hasDynVar = true

		case view.EventHandler:
			hasHandler = true

		case view.BindValueItem, view.BindCheckedItem, view.BindSelectItem, view.BindFilesItem, view.RefBinding, view.MountHook:
			hasBindEager = true

		case view.HeadDirective:
			rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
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

	if dynAttrCount == 1 && !hasDynBool && !hasStatStyle && !hasDynVar {
		st.serializeSingleDynAttr(ctx, owner, elemIdx, firstDynAttr)
	} else if dynAttrCount > 0 || hasDynBool || hasStatStyle || hasDynVar {
		st.serializeElementDynamicAttrs(ctx, owner, elemIdx, el.Items, dynAttrCount > 0, hasDynBool, hasStatStyle, staticStyle, hasDynVar)
	}

	if hasHandler || hasBindEager {
		st.serializeElementEager(ctx, owner, elemIdx, el.Items, hasHandler, hasBindEager)
	}

	b.writeByte('>')
	if isVoidHTMLTag(el.Tag) {
		return elemIdx
	}

	if childCount == 0 {
		b.writeCloseTag(el.Tag)
		return elemIdx
	}

	childSVG := inSVG || el.Tag == "svg"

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
			if sole != nil && canFastMountElement(rt, sole) && !(childSVG && sole.Tag != "svg") {
				st.serializeElement(ctx, owner, sole, childSVG)
			} else {
				st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, sole)
			}

		default:
			st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, el.Items[firstChildIdx].(view.Node))
		}
		b.writeCloseTag(el.Tag)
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
			if canFastMountElement(rt, childEl) && !(childSVG && childEl.Tag != "svg") {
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

	b.writeCloseTag(el.Tag)
	return elemIdx
}

func (st *serializeState) serializeSingleFallbackChild(ctx context.Context, owner *rx.Owner, elemIdx int, childSVG bool, child view.Node) {
	prevHasChildMut := st.hasChildMut
	textStart := len(st.textAnchors)
	st.hasChildMut = false
	st.serializeChildNode(ctx, child, elemIdx, childSVG, owner, 0, false)
	if !st.hasChildMut {
		st.textAnchors = st.textAnchors[:textStart]
	}
	st.hasChildMut = prevHasChildMut
}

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

func (st *serializeState) serializeSoleBindText(ctx context.Context, owner *rx.Owner, elemIdx int, sole *view.BindTextNode) {
	evalFn := sole.Eval
	if evalFn == nil {
		return
	}
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	batch := st.batch
	elemIdx32 := int32(elemIdx)
	if st.rt.domBridge.enabled {
		w := st.allocTextWatcher()
		w.batch = batch
		w.evalFn = evalFn
		w.initB = st.b
		w.elemIdx = elemIdx32
		rx.WatchSync(ctx, func(t *rx.Track) {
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
			w.batch.rt.domBridge.queueOp(opSetText, w.batch.id, w.elemIdx, next)
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "text")
			}
		})
		return
	}
	var (
		mounted  bool
		last     string
		cachedEl js.Value
		initB    = st.b
	)
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := evalFn(t)
		if !mounted {
			mounted = true
			last = next
			writeEscapedText(initB, next)
			initB = nil
			return
		}
		if batch.aborted || next == last {
			return
		}
		last = next
		if cachedEl.IsUndefined() {
			if batch.els.IsUndefined() || batch.els.IsNull() {
				return
			}
			cachedEl = batch.els.Index(int(elemIdx32))
		}
		cachedEl.Set("textContent", next)
		if devhook.Enabled {
			notifyDevDOMUpdate(cachedEl, "text")
		}
	})
}

func (st *serializeState) serializeSoleBindInt(ctx context.Context, owner *rx.Owner, elemIdx int, sole *view.BindIntNode) {
	evalFn := sole.Eval
	if evalFn == nil {
		st.b.writeByte('0')
		return
	}
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	batch := st.batch
	elemIdx32 := int32(elemIdx)
	if st.rt.domBridge.enabled {
		w := st.allocIntWatcher()
		w.batch = batch
		w.evalFn = evalFn
		w.initB = st.b
		w.elemIdx = elemIdx32
		rx.WatchSync(ctx, func(t *rx.Track) {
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
			w.batch.rt.domBridge.queueOpInt(w.batch.id, w.elemIdx, next)
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "int")
			}
		})
		return
	}
	var (
		mounted  bool
		last     int
		cachedEl js.Value
		initB    = st.b
	)
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := evalFn(t)
		if !mounted {
			mounted = true
			last = next
			writeIntBuf(initB, next)
			initB = nil
			return
		}
		if batch.aborted || next == last {
			return
		}
		last = next
		if cachedEl.IsUndefined() {
			if batch.els.IsUndefined() || batch.els.IsNull() {
				return
			}
			cachedEl = batch.els.Index(int(elemIdx32))
		}
		cachedEl.Set("textContent", intToString(next))
		if devhook.Enabled {
			notifyDevDOMUpdate(cachedEl, "int")
		}
	})
}

func (st *serializeState) serializeDynClassOnly(ctx context.Context, owner *rx.Owner, elemIdx int, evalFn func(view.TrackToken) string) {
	if evalFn == nil {
		return
	}
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	batch := st.batch
	elemIdx32 := int32(elemIdx)
	if st.rt.domBridge.enabled {
		w := st.allocClassWatcher()
		w.batch = batch
		w.evalFn = evalFn
		w.initB = st.b
		w.elemIdx = elemIdx32
		rx.WatchSync(ctx, func(t *rx.Track) {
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
			if next == "" {
				w.batch.rt.domBridge.queueOp(opRemAttr, w.batch.id, w.elemIdx, "class")
			} else {
				w.batch.rt.domBridge.queueOp(opSetClass, w.batch.id, w.elemIdx, next)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "class")
			}
		})
		return
	}
	var (
		mounted bool
		last    string
		cached  js.Value
		initB   = st.b
	)
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := evalFn(t)
		if !mounted {
			mounted = true
			last = next
			if next != "" {
				initB.writeString(` class="`)
				writeEscapedAttr(initB, next)
				initB.writeByte('"')
			}
			initB = nil
			return
		}
		if batch.aborted || next == last {
			return
		}
		last = next
		if cached.IsUndefined() {
			if batch.els.IsUndefined() || batch.els.IsNull() {
				return
			}
			cached = batch.els.Index(int(elemIdx32))
		}
		if next == "" {
			cached.Call("removeAttribute", "class")
		} else {
			setElementClass(cached, next)
		}
		if devhook.Enabled {
			notifyDevDOMUpdate(cached, "class")
		}
	})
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
	batch := st.batch
	elemIdx32 := int32(elemIdx)
	isURL := isURLAttrFast(da.Name)
	if st.rt.domBridge.enabled {
		w := st.allocAttrWatcher()
		w.batch = batch
		w.evalFn = evalFn
		w.initB = st.b
		w.attrName = da.Name
		w.elemIdx = elemIdx32
		w.isURL = isURL
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := w.evalFn(t)
			if w.isURL && next != "" {
				next, _ = sanitize.URL(next)
			}
			if w.initB != nil {
				w.last = next
				if next != "" {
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
			if next == "" {
				w.batch.rt.domBridge.queueOp(opRemAttr, w.batch.id, w.elemIdx, w.attrName)
			} else {
				w.batch.rt.domBridge.queueOpKV(opSetAttr, w.batch.id, w.elemIdx, w.attrName, next)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "attr:"+w.attrName)
			}
		})
		return
	}
	attrName := da.Name
	var (
		mounted bool
		last    string
		cached  js.Value
		initB   = st.b
	)
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := evalFn(t)
		if isURL && next != "" {
			next, _ = sanitize.URL(next)
		}
		if !mounted {
			mounted = true
			last = next
			if next != "" {
				initB.writeByte(' ')
				initB.writeString(attrName)
				initB.writeString(`="`)
				writeEscapedAttr(initB, next)
				initB.writeByte('"')
			}
			initB = nil
			return
		}
		if batch.aborted || next == last {
			return
		}
		last = next
		if cached.IsUndefined() {
			if batch.els.IsUndefined() || batch.els.IsNull() {
				return
			}
			cached = batch.els.Index(int(elemIdx32))
		}
		if next == "" {
			cached.Call("removeAttribute", attrName)
		} else {
			cached.Call("setAttribute", attrName, next)
		}
		if devhook.Enabled {
			notifyDevDOMUpdate(cached, "attr:"+attrName)
		}
	})
}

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
	useBridge := rt.domBridge.enabled
	elemIdx32 := int32(elemIdx)

	if hasDynClass {
		if baseClassStr == "" && !hasDynStyle {
			st.serializeDynClassOnly(ctx, owner, elemIdx, dynClassItem.Eval)
			return
		}
		st.needEls = true
		if !st.batchManaged {
			st.retainOwner(owner)
		}
		evalFn := dynClassItem.Eval
		if !hasDynStyle {
			var (
				mounted bool
				last    string
				cached  js.Value
				initB   = st.b
			)
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if !mounted {
					mounted = true
					last = next
					combined := joinNonEmpty(baseClassStr, next)
					if combined != "" {
						initB.writeString(` class="`)
						writeEscapedAttr(initB, combined)
						initB.writeByte('"')
					}
					initB = nil
					return
				}
				if batch.aborted || next == last {
					return
				}
				last = next
				combined := joinNonEmpty(baseClassStr, next)
				if useBridge {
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
					if batch.els.IsUndefined() || batch.els.IsNull() {
						return
					}
					cached = batch.els.Index(int(elemIdx32))
				}
				if combined == "" {
					cached.Call("removeAttribute", "class")
				} else {
					setElementClass(cached, combined)
				}
				if devhook.Enabled {
					notifyDevDOMUpdate(cached, "class")
				}
			})
			return
		}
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
					if useBridge {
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
						if batch.els.IsUndefined() || batch.els.IsNull() {
							return
						}
						cached = batch.els.Index(int(elemIdx32))
					}
					cached.Get("classList").Call("toggle", cls, on)
					if devhook.Enabled {
						notifyDevDOMUpdate(cached, "class")
					}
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
			combined := computeCombined(next)
			if useBridge {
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
				if batch.els.IsUndefined() || batch.els.IsNull() {
					return
				}
				cached = batch.els.Index(int(elemIdx32))
			}
			if combined == "" {
				cached.Call("removeAttribute", "class")
			} else {
				setElementClass(cached, combined)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(cached, "class")
			}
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
				if useBridge {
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
					if batch.els.IsUndefined() || batch.els.IsNull() {
						return
					}
					cached = batch.els.Index(int(elemIdx32))
				}
				cached.Get("classList").Call("toggle", cls, on)
				if devhook.Enabled {
					notifyDevDOMUpdate(cached, "class")
				}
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

func (st *serializeState) serializeElementDynamicAttrs(
	ctx context.Context,
	owner *rx.Owner,
	elemIdx int,
	items []view.Item,
	hasDynAttr bool,
	hasDynBool bool,
	hasStatStyle bool,
	staticStyle string,
	hasDynVar bool,
) {
	rt := st.rt
	batch := st.batch
	useBridge := rt.domBridge.enabled
	elemIdx32 := int32(elemIdx)

	if hasDynAttr {
		for _, item := range items {
			da, ok := item.(view.DynamicAttr)
			if !ok || !isValidAttrASCII(da.Name) || isClassAttrFast(da.Name) || isBlockedAttrFast(da.Name) {
				continue
			}
			st.serializeSingleDynAttr(ctx, owner, elemIdx, da)
		}
	}

	if hasDynBool {
		for _, item := range items {
			db, ok := item.(view.DynamicBoolAttr)
			if !ok || !isValidAttrASCII(db.Name) || isBlockedAttrFast(db.Name) {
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
					if cached.IsUndefined() || cached.IsNull() {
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

	if hasStatStyle || hasDynVar {
		if !hasDynVar {
			b := st.b
			b.writeString(` style="`)
			writeEscapedAttr(b, staticStyle)
			b.writeByte('"')
			return
		}
		var styleParts []string
		if hasStatStyle {
			styleParts = append(styleParts, staticStyle)
		}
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
						styleParts = append(styleParts, varName+":"+next)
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
					if batch.els.IsUndefined() || batch.els.IsNull() {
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
		if len(styleParts) > 0 {
			b := st.b
			b.writeString(` style="`)
			writeEscapedAttr(b, strings.Join(styleParts, ";"))
			b.writeByte('"')
		}
	}
}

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
			if cachedText.IsUndefined() && cachedEnd.IsUndefined() {
				openC := cachedOpen
				if openC.IsUndefined() {
					elJS := batch.getEl(elemIdx)
					if elJS.IsUndefined() || elJS.IsNull() {
						return
					}
					openC = elJS.Get("childNodes").Index(openIdx)
				}
				sib := openC.Get("nextSibling")
				if !sib.IsUndefined() && !sib.IsNull() && sib.Get("nodeType").Int() == 3 {
					cachedText = sib
					cachedEnd = sib.Get("nextSibling")
				} else {
					cachedEnd = sib
				}
			}
			if !cachedText.IsUndefined() {
				cachedText.Set("nodeValue", next)
				if devhook.Enabled {
					notifyDevDOMUpdate(cachedText, "text")
				}
			} else if !cachedEnd.IsUndefined() && !cachedEnd.IsNull() {
				tn := rt.js.newText(next)
				p := cachedEnd.Get("parentNode")
				if !p.IsUndefined() && !p.IsNull() {
					p.Call("insertBefore", tn, cachedEnd)
					cachedText = tn
					if devhook.Enabled {
						notifyDevDOMUpdate(tn, "text")
					}
				}
			}
		})

	case *view.BindIntNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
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
			s := intToString(next)
			if cachedText.IsUndefined() && cachedEnd.IsUndefined() {
				openC := cachedOpen
				if openC.IsUndefined() {
					elJS := batch.getEl(elemIdx)
					if elJS.IsUndefined() || elJS.IsNull() {
						return
					}
					openC = elJS.Get("childNodes").Index(openIdx)
				}
				sib := openC.Get("nextSibling")
				if !sib.IsUndefined() && !sib.IsNull() && sib.Get("nodeType").Int() == 3 {
					cachedText = sib
					cachedEnd = sib.Get("nextSibling")
				} else {
					cachedEnd = sib
				}
			}
			if !cachedText.IsUndefined() {
				cachedText.Set("nodeValue", s)
				if devhook.Enabled {
					notifyDevDOMUpdate(cachedText, "int")
				}
			} else if !cachedEnd.IsUndefined() && !cachedEnd.IsNull() {
				tn := rt.js.newText(s)
				p := cachedEnd.Get("parentNode")
				if !p.IsUndefined() && !p.IsNull() {
					p.Call("insertBefore", tn, cachedEnd)
					cachedText = tn
					if devhook.Enabled {
						notifyDevDOMUpdate(tn, "int")
					}
				}
			}
		})

	default:
		prevWasText = false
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

func mountElementDirect(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) js.Value {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return js.Undefined()
	}
	childSVG := rt.inSVG || el.Tag == "svg" || isSVGTag(el.Tag)
	var domEl js.Value
	if childSVG {
		domEl = rt.js.newElementNS(svgNamespace, el.Tag)
	} else {
		domEl = rt.js.newElement(el.Tag)
	}

	owner, _ := rx.OwnerFromContext(ctx)
	var (
		staticStyles []view.StyleItem
		extClasses   []string
		staticClass  string
		hasStaticCls bool
		dynClassItem *view.DynamicAttr
		dynStyles    []view.DynamicStyleItem
		children     []view.Node
		refs         []view.RefBinding
		mounts       []view.MountHook
		bindSels     []view.BindSelectItem
	)

	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) {
				continue
			}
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
			if !it.Set {
				continue
			}
			if it.Bool {
				setBoolDOMAttr(domEl, it.Name, true)
			} else {
				val := it.Value
				if !it.BypassURLSanitize && isURLAttrFast(it.Name) {
					val, _ = sanitize.URL(val)
				}
				domEl.Call("setAttribute", it.Name, val)
			}

		case view.DynamicAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				copyIt := it
				dynClassItem = &copyIt
				continue
			}
			attrName := it.Name
			evalFn := it.Eval
			isURL := isURLAttrFast(attrName)
			last := ""
			first := true
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if isURL && next != "" {
					next, _ = sanitize.URL(next)
				}
				if first || next != last {
					wasFirst := first
					first = false
					last = next
					if next == "" {
						domEl.Call("removeAttribute", attrName)
					} else {
						domEl.Call("setAttribute", attrName, next)
					}
					if devhook.Enabled && !wasFirst {
						notifyDevDOMUpdate(domEl, "attr:"+attrName)
					}
				}
			})

		case view.DynamicBoolAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) {
				continue
			}
			attrName := it.Name
			evalFn := it.Eval
			last := false
			first := true
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := false
				if evalFn != nil {
					on = evalFn(t)
				}
				if first || on != last {
					wasFirst := first
					first = false
					last = on
					setBoolDOMAttr(domEl, attrName, on)
					if devhook.Enabled && !wasFirst {
						notifyDevDOMUpdate(domEl, "attr:"+attrName)
					}
				}
			})

		case view.StyleItem:
			staticStyles = append(staticStyles, it)

		case view.ExternalClassItem:
			if it.ClassName != "" {
				extClasses = append(extClasses, it.ClassName)
			}

		case view.DynamicStyleItem:
			dynStyles = append(dynStyles, it)

		case view.DynamicCSSVarItem:
			varName := it.VarName
			evalFn := it.Eval
			last := ""
			first := true
			styleObj := domEl.Get("style")
			rx.WatchSync(ctx, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if first || next != last {
					wasFirst := first
					first = false
					last = next
					styleObj.Call("setProperty", varName, next)
					if devhook.Enabled && !wasFirst {
						notifyDevDOMUpdate(domEl, "cssvar:"+varName)
					}
				}
			})

		case view.EventHandler:
			rt.events.attachHandler(ctx, domEl, it)

		case view.BindValueItem:
			bindValueDirect(ctx, rt, domEl, it, false)

		case view.BindCheckedItem:
			bindCheckedDirect(ctx, rt, domEl, it, false)

		case view.BindSelectItem:
			bindSels = append(bindSels, it)

		case view.BindFilesItem:
			bf := it
			if bf.OnFiles != nil {
				rt.events.attachBindChange(ctx, domEl, func(target js.Value) {
					bf.OnFiles(target.Get("files"))
				})
			}

		case view.RefBinding:
			refs = append(refs, it)

		case view.MountHook:
			mounts = append(mounts, it)

		case view.HeadDirective:
			rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
			rt.events.attachGlobal(ctx, it)

		case view.Node:
			children = append(children, it)
		}
	}

	var baseClasses []string
	if len(staticStyles) > 0 {
		cls, entries := css.MergeSheets(staticStyles...)
		rt.css.ensureEntries(entries)
		if cls != "" {
			baseClasses = append(baseClasses, cls)
		}
	}
	baseClasses = append(baseClasses, extClasses...)
	if hasStaticCls {
		baseClasses = append(baseClasses, staticClass)
	}
	baseClassStr := strings.Join(baseClasses, " ")

	var (
		whenFlags   []bool
		whenClasses []string
	)
	if len(dynStyles) > 0 {
		whenFlags = make([]bool, len(dynStyles))
		whenClasses = make([]string, len(dynStyles))
		if dynClassItem == nil && baseClassStr != "" {
			setElementClass(domEl, baseClassStr)
		}
		for idx, ds := range dynStyles {
			i := idx
			entries := css.WithWhenSublayer(ds.Entries, idx)
			rt.css.ensureEntries(entries)
			cls := ds.ClassName
			whenClasses[i] = cls
			whenFn := ds.When
			last := false
			first := true
			cl := domEl.Get("classList")
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				on := false
				if whenFn != nil {
					on = whenFn(t)
				}
				if first {
					first = false
					last = on
					whenFlags[i] = on
					if dynClassItem == nil && on && cls != "" {
						cl.Call("toggle", cls, true)
					}
					return
				}
				if on == last {
					return
				}
				last = on
				whenFlags[i] = on
				if cls != "" {
					cl.Call("toggle", cls, on)
					if devhook.Enabled {
						notifyDevDOMUpdate(domEl, "class")
					}
				}
			})
		}
	} else if dynClassItem == nil && baseClassStr != "" {
		setElementClass(domEl, baseClassStr)
	}

	if dynClassItem != nil {
		last := ""
		first := true
		evalFn := dynClassItem.Eval
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if first || next != last {
				wasFirst := first
				first = false
				last = next
				combined := joinNonEmpty(baseClassStr, next)
				for i, on := range whenFlags {
					if on && whenClasses[i] != "" {
						combined = joinNonEmpty(combined, whenClasses[i])
					}
				}
				if combined == "" {
					domEl.Call("removeAttribute", "class")
				} else {
					setElementClass(domEl, combined)
				}
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(domEl, "class")
				}
			}
		})
	}

	prevSVG := rt.inSVG
	rt.inSVG = childSVG
	if len(children) == 1 {
		if fn, ok := children[0].(*view.ForNode); ok && fn != nil && !childSVG {
			mountFor(ctx, rt, domEl, js.Undefined(), fn, true)
			children = nil
		}
	}
	for _, ch := range children {
		_, _ = mountNode(ctx, rt, domEl, js.Undefined(), ch)
	}
	rt.inSVG = prevSVG

	for _, bs := range bindSels {
		bindSelectDirect(ctx, rt, domEl, bs, false)
	}

	insertBeforeOrAppend(parent, domEl, beforeNode)

	for _, rb := range refs {
		rb.Bind(wasmElHandle{el: domEl})
		if owner != nil {
			r := rb
			owner.OnCleanup(func() {
				r.Bind(nil)
			})
		}
	}
	for _, mh := range mounts {
		mh.Fn(ctx, wasmElHandle{el: domEl})
	}
	if devhook.Enabled {
		registerDevOwnerDOM(owner, domEl, el.Tag)
	}
	return domEl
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

func setBoolDOMAttr(el js.Value, name string, on bool) {
	switch strings.ToLower(name) {
	case "disabled":
		el.Set("disabled", on)
	case "checked":
		el.Set("checked", on)
	case "selected":
		el.Set("selected", on)
	case "readonly":
		el.Set("readOnly", on)
	case "hidden":
		el.Set("hidden", on)
	case "open":
		el.Set("open", on)
	case "multiple":
		el.Set("multiple", on)
	case "required":
		el.Set("required", on)
	default:
		if on {
			el.Call("setAttribute", name, "")
		} else {
			el.Call("removeAttribute", name)
		}
	}
}

func insertBeforeOrAppend(parent, child, beforeNode js.Value) {
	if !beforeNode.IsUndefined() && !beforeNode.IsNull() {
		parent.Call("insertBefore", child, beforeNode)
		return
	}
	parent.Call("appendChild", child)
}

// Control flow implementations: CondNode, SwitchNode, ErrorBoundaryNode, SuspenseNode, AwaitNode, PortalNode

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
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			branchRange.removeAll()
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

		if branchOwner != nil {
			branchOwner.Dispose()
			branchOwner = nil
		}
		branchRange.removeAll()

		var renderFn func(context.Context) view.Node
		if next {
			renderFn = n.Then
		} else {
			renderFn = n.Otherwise
		}
		if renderFn == nil {
			return
		}
		branchOwner = parentOwner.NewChild()
		branchCtx := rx.WithOwner(ctx, branchOwner)
		node := renderFn(branchCtx)
		p := endMarker.Get("parentNode")
		if p.IsUndefined() || p.IsNull() {
			p = parent
		}
		branchRange, _ = mountNode(branchCtx, rt, p, endMarker, node)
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
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			branchRange.removeAll()
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		idx, renderFn := n.Eval(t)
		if hasMounted && idx == lastIdx {
			return
		}
		hasMounted = true
		lastIdx = idx

		if branchOwner != nil {
			branchOwner.Dispose()
			branchOwner = nil
		}
		branchRange.removeAll()

		if renderFn == nil {
			return
		}
		branchOwner = parentOwner.NewChild()
		branchCtx := rx.WithOwner(ctx, branchOwner)
		node := renderFn(branchCtx)
		p := endMarker.Get("parentNode")
		if p.IsUndefined() || p.IsNull() {
			p = parent
		}
		branchRange, _ = mountNode(branchCtx, rt, p, endMarker, node)
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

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
		if p.IsUndefined() || p.IsNull() {
			return
		}
		for cur := startMarker.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(endMarker); {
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
		fbCtx := rx.WithOwner(ctx, subOwner)
		var fbPanic error
		func() {
			defer func() {
				if r := recover(); r != nil {
					fbPanic = recoverToPanicError(r)
				}
			}()
			fbNode := n.Fallback(err, resetFn)
			p := endMarker.Get("parentNode")
			if p.IsUndefined() || p.IsNull() {
				p = parent
			}
			subRange, _ = mountNode(fbCtx, rt, p, endMarker, fbNode)
		}()
		if fbPanic != nil {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			clearBetween()
			if parentOwner == nil || !parentOwner.ReportError(fbPanic) {
				rt.reportError(ctx, fbPanic)
			}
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
		subOwner.SetErrorHandler(func(err error) bool {
			showFallback(err)
			return true
		})
		childCtx := rx.WithOwner(ctx, subOwner)

		var caught error
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			childNode := n.Child(childCtx)
			p := endMarker.Get("parentNode")
			if p.IsUndefined() || p.IsNull() {
				p = parent
			}
			subRange, _ = mountNode(childCtx, rt, p, endMarker, childNode)
		}()
		if caught != nil {
			showFallback(caught)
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
				for cur := startMarker; !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(endMarker); {
					next := cur.Get("nextSibling")
					if p := cur.Get("parentNode"); !p.IsUndefined() && !p.IsNull() {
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
		if p.IsUndefined() || p.IsNull() {
			p = parent
		}
		if pendingCount > 0 {
			if attached {
				for cur := startMarker; !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(endMarker); {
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
		if p.IsUndefined() || p.IsNull() {
			p = parent
		}
		subRange, _ = mountNode(subCtx, rt, p, endMarker, resolved)
		if hasTracker && tracker != nil {
			tracker.setPending(awaitID, false)
		}
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

func mountPortal(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.PortalNode) mountedRange {
	if n == nil || n.Child == nil {
		return mountedRange{}
	}
	var target js.Value
	if n.TargetSelector != "" {
		target = rt.js.query(n.TargetSelector)
	}
	if target.IsUndefined() || target.IsNull() {
		target = rt.js.doc.Get("body")
	}
	if target.IsUndefined() || target.IsNull() {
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
	owner       *rx.Owner
	batch       *domBatch
	nodes       []js.Value // populated for non-single-element rows
	key         string
	rootEl      js.Value
	rootElemIdx int32
	elemEnd     int32
	exiting     bool
}

func (r *mountedForRow) ensureRootEl() js.Value {
	if !r.rootEl.IsUndefined() && !r.rootEl.IsNull() {
		return r.rootEl
	}
	if r.batch != nil && r.rootElemIdx >= 0 {
		el := r.batch.getEl(int(r.rootElemIdx))
		if !el.IsUndefined() && !el.IsNull() {
			r.rootEl = el
			return r.rootEl
		}
	}
	if len(r.nodes) > 0 {
		return r.nodes[0]
	}
	return js.Undefined()
}

func (r *mountedForRow) firstNode() js.Value {
	if len(r.nodes) > 0 {
		return r.nodes[0]
	}
	return r.ensureRootEl()
}

func (r *mountedForRow) removeDOM() {
	if len(r.nodes) > 0 {
		for i := len(r.nodes) - 1; i >= 0; i-- {
			n := r.nodes[i]
			if !n.IsUndefined() && !n.IsNull() {
				p := n.Get("parentNode")
				if !p.IsUndefined() && !p.IsNull() {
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
	if !el.IsUndefined() && !el.IsNull() {
		p := el.Get("parentNode")
		if !p.IsUndefined() && !p.IsNull() {
			p.Call("removeChild", el)
		}
	}
	r.rootEl = js.Undefined()
}

func (r *mountedForRow) insertBefore(parent, refNode js.Value) {
	if len(r.nodes) > 0 {
		for i := 0; i < len(r.nodes); i++ {
			insertBeforeOrAppend(parent, r.nodes[i], refNode)
		}
		return
	}
	el := r.ensureRootEl()
	if !el.IsUndefined() && !el.IsNull() {
		insertBeforeOrAppend(parent, el, refNode)
	}
}

func (r *mountedForRow) handle() view.ElementHandle {
	el := r.firstNode()
	if el.IsUndefined() || el.IsNull() {
		return nil
	}
	return wasmElHandle{el: el}
}

func (r *mountedForRow) releaseBatch(clearSlots bool) {
	if r.batch != nil {
		r.batch.refs--
		if r.batch.refs <= 0 {
			r.batch.free()
		} else if clearSlots && !r.batch.els.IsUndefined() && !r.batch.els.IsNull() && r.rootElemIdx >= 0 {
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
	if n == nil || (n.Rows == nil && n.RowsFast == nil) {
		return mountedRange{}
	}
	var endMarker js.Value
	if !soleChild {
		endMarker = rt.js.newComment("/$f")
		insertBeforeOrAppend(parent, endMarker, beforeNode)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var rows []*mountedForRow

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			for _, r := range rows {
				if r.owner != nil {
					r.owner.Dispose()
				}
				if !soleChild {
					r.removeDOM()
				}
				r.releaseBatch(false)
			}
			rows = nil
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
			if p := endMarker.Get("parentNode"); !p.IsUndefined() && !p.IsNull() {
				curParent = p
			}
		}
		rows = reconcileFor(ctx, rt, parentOwner, curParent, endMarker, soleChild, n, rows, next)
	})

	if soleChild {
		return mountedRange{}
	}
	return mountedRange{nodes: []js.Value{endMarker}}
}

func bulkClearForRows(rt *wasmRuntime, parent js.Value, prev []*mountedForRow) {
	if rt.domBridge.enabled {
		var firstBatchID int32
		if len(prev) > 0 && prev[0].batch != nil && prev[0].batch.id != 0 {
			firstBatchID = prev[0].batch.id
		}
		for _, r := range prev {
			if r.owner != nil {
				r.owner.Dispose()
			}
			if r.batch != nil {
				r.batch.refs--
				if r.batch.refs <= 0 {
					if r.batch.id != 0 && r.batch.id == firstBatchID {
						r.batch.id = 0
					} else {
						r.batch.free()
					}
				}
				r.batch = nil
			}
			r.rootEl = js.Undefined()
		}
		rt.domBridge.clearParent.Invoke(parent, firstBatchID)
		return
	}
	for _, r := range prev {
		if r.owner != nil {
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
			bulkClearForRows(rt, parent, prev)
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
		created, postMount := batchCreateForRowsRange(ctx, rt, parentOwner, parent, endMarker, soleChild, fn, next, 0, nextLen, nil, nil, true)
		for _, pm := range postMount {
			pm()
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
			_, postMount := batchCreateForRowsRange(ctx, rt, parentOwner, parent, endMarker, soleChild, fn, next, oldLen, nextLen-oldLen, nil, out[oldLen:], true)
			for _, pm := range postMount {
				pm()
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
				if refA := ra.firstNode(); !refA.IsUndefined() && !refA.IsNull() {
					rb.insertBefore(parent, refA)
				}
			} else {
				findRefAfter := func(start int) js.Value {
					for k := start; k < len(prev); k++ {
						if first := prev[k].firstNode(); !first.IsUndefined() && !first.IsNull() {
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
			removeForRow(fn, prev[idx])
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
		if soleChild {
			bulkClearForRows(rt, parent, prev)
		} else {
			for _, r := range prev {
				if r.owner != nil {
					r.owner.Dispose()
				}
				r.removeDOM()
				r.releaseBatch(false)
			}
		}
		created, postMount := batchCreateForRowsRange(ctx, rt, parentOwner, parent, endMarker, soleChild, fn, next, 0, nextLen, nextKeys, nil, true)
		for _, pm := range postMount {
			pm()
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
		created, postMount = batchCreateForRowsRange(ctx, rt, parentOwner, parent, endMarker, soleChild, fn, sub, 0, len(newIndices), nil, nil, false)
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
				fn.OnRowMount(r.key, r.handle())
			}
			if first := r.firstNode(); !first.IsUndefined() && !first.IsNull() {
				nextSibling = first
			}
			continue
		}
		if !inLIS[i] {
			r.insertBefore(parent, nextSibling)
		}
		if first := r.firstNode(); !first.IsUndefined() && !first.IsNull() {
			nextSibling = first
		}
	}

	for _, pm := range postMount {
		pm()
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
		rt.domBridge.queueOpRaw(opRemoveEl, bid, int32(r.rootElemIdx))
		r.rootEl = js.Undefined()
		if r.owner != nil {
			r.owner.Dispose()
		}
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
				r.removeDOM()
				if r.owner != nil {
					r.owner.Dispose()
				}
				r.releaseBatch(true)
			})
			if handled {
				return
			}
			r.exiting = false
		}
	}
	r.removeDOM()
	if r.owner != nil {
		r.owner.Dispose()
	}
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
		pm()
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
		b := getHTMLBuf()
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

		if allSingleElem {
			htmlStr := b.unsafeString()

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
				putHTMLBuf(b)
				if ok {
					batch.id = int32(batchID)
					if !st.needEls {
						for i := range rowSlab {
							rowSlab[i].rootElemIdx = int32(i)
							rowSlab[i].elemEnd = int32(i + 1)
						}
					}
					st.resolveEager()
					if commitToParent {
						st.runPostMount()
						if fn.OnRowMount != nil {
							for _, r := range out {
								fn.OnRowMount(r.key, r.handle())
							}
						}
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
				tpl := rt.js.newElement("template")
				ok := true
				func() {
					defer func() {
						if recover() != nil {
							ok = false
						}
					}()
					tpl.Set("innerHTML", htmlStr)
				}()
				putHTMLBuf(b)
				if ok {
					frag := tpl.Get("content")
					if st.needEls {
						batch.els = rt.js.arrayObj.Call("from", frag.Call("querySelectorAll", "*"))
					} else {
						batch.els = rt.js.arrayObj.Call("from", frag.Get("children"))
						for i := range rowSlab {
							rowSlab[i].rootElemIdx = int32(i)
							rowSlab[i].elemEnd = int32(i + 1)
						}
					}
					st.resolveEager()

					if commitToParent {
						if soleChild {
							parent.Call("appendChild", frag)
						} else {
							insertBeforeOrAppend(parent, frag, endMarker)
						}
						st.runPostMount()
						if fn.OnRowMount != nil {
							for _, r := range out {
								fn.OnRowMount(r.key, r.handle())
							}
						}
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
			}
		} else {
			putHTMLBuf(b)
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
		}
		r := &rowSlab[i]
		if commitToParent && fn.OnRowMount != nil {
			fn.OnRowMount(r.key, r.handle())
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
