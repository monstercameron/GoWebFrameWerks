//go:build js && wasm

package app

import (
	"context"
	"strings"
	"sync"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type fakeDOMNode struct {
	env      *fakeBrowserEnv
	nodeType int // 1=element, 3=text, 8=comment, 11=fragment
	tag      string
	text     string
	attrs    map[string]string
	parent   *fakeDOMNode
	children []*fakeDOMNode
	jsVal    js.Value
}

type fakeDocListener struct {
	fn      js.Value
	capture bool
}

type fakeBrowserEnv struct {
	mu              sync.Mutex
	doc             js.Value
	win             js.Value
	head            *fakeDOMNode
	body            *fakeDOMNode
	listeners       map[string][]fakeDocListener
	winListeners    map[string][]js.Value
	readyVal        js.Value
	readyWrites     []bool
	readyEventCount int
	readyAtEvent    bool
	hotswapAtEvent  bool
	consoleErrors   []string
	consoleWarns    []string
	funcs           []js.Func
	prevWin         js.Value
	prevDoc         js.Value
	prevConsole     js.Value
}

func installFakeBrowserDOM(t *testing.T) *fakeBrowserEnv {
	t.Helper()

	g := js.Global()
	objCtor := g.Get("Object")
	env := &fakeBrowserEnv{
		listeners:    make(map[string][]fakeDocListener),
		winListeners: make(map[string][]js.Value),
		readyVal:     js.Undefined(),
		prevWin:      g.Get("window"),
		prevDoc:      g.Get("document"),
		prevConsole:  g.Get("console"),
	}

	cons := objCtor.New()
	cons.Set("error", env.trackFunc(func(_ js.Value, args []js.Value) any {
		var parts []string
		for _, a := range args {
			parts = append(parts, jsString(a))
		}
		env.mu.Lock()
		env.consoleErrors = append(env.consoleErrors, strings.Join(parts, " "))
		env.mu.Unlock()
		return nil
	}))
	cons.Set("warn", env.trackFunc(func(_ js.Value, args []js.Value) any {
		var parts []string
		for _, a := range args {
			parts = append(parts, jsString(a))
		}
		env.mu.Lock()
		env.consoleWarns = append(env.consoleWarns, strings.Join(parts, " "))
		env.mu.Unlock()
		return nil
	}))
	g.Set("console", cons)

	win := objCtor.New()
	loc := objCtor.New()
	loc.Set("pathname", "/")
	loc.Set("search", "")
	loc.Set("hash", "")
	loc.Set("replace", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	win.Set("location", loc)

	hist := objCtor.New()
	hist.Set("state", js.Null())
	hist.Set("pushState", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	hist.Set("replaceState", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	win.Set("history", hist)

	win.Set("addEventListener", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			evType := args[0].String()
			env.mu.Lock()
			env.winListeners[evType] = append(env.winListeners[evType], args[1])
			env.mu.Unlock()
		}
		return nil
	}))
	win.Set("removeEventListener", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	win.Set("dispatchEvent", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || jsNil(args[0]) {
			return true
		}
		ev := args[0]
		evType := jsString(ev.Get("type"))
		env.mu.Lock()
		if evType == "fw:ready" {
			env.readyEventCount++
			env.readyAtEvent = env.readyVal.Truthy()
			hs := win.Get("__FW_HOTSWAP__")
			env.hotswapAtEvent = !hs.IsUndefined() && !hs.IsNull()
		}
		listeners := append([]js.Value(nil), env.winListeners[evType]...)
		env.mu.Unlock()
		for _, fn := range listeners {
			if fn.Type() == js.TypeFunction {
				fn.Invoke(ev)
			}
		}
		return true
	}))
	win.Set("scrollTo", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))

	// Spy on window.__FW_WASM_READY__ so tests can count exact writes.
	desc := objCtor.New()
	desc.Set("configurable", true)
	desc.Set("enumerable", true)
	desc.Set("get", env.trackFunc(func(_ js.Value, _ []js.Value) any {
		env.mu.Lock()
		v := env.readyVal
		env.mu.Unlock()
		return v
	}))
	desc.Set("set", env.trackFunc(func(_ js.Value, args []js.Value) any {
		var next js.Value
		if len(args) > 0 {
			next = args[0]
		} else {
			next = js.Undefined()
		}
		env.mu.Lock()
		env.readyVal = next
		env.readyWrites = append(env.readyWrites, next.Truthy())
		env.mu.Unlock()
		return nil
	}))
	objCtor.Call("defineProperty", win, wasmReadyGlobal, desc)

	env.head = env.newNode(1, "head", "")
	env.body = env.newNode(1, "body", "")

	doc := objCtor.New()
	doc.Set("readyState", "complete")
	doc.Set("title", "")
	doc.Set("head", env.head.jsVal)
	doc.Set("body", env.body.jsVal)

	doc.Set("createElement", env.trackFunc(func(_ js.Value, args []js.Value) any {
		tag := "div"
		if len(args) > 0 && args[0].Type() == js.TypeString {
			tag = args[0].String()
		}
		return env.newNode(1, tag, "").jsVal
	}))
	doc.Set("createElementNS", env.trackFunc(func(_ js.Value, args []js.Value) any {
		tag := "g"
		if len(args) > 1 && args[1].Type() == js.TypeString {
			tag = args[1].String()
		}
		return env.newNode(1, tag, "").jsVal
	}))
	doc.Set("createTextNode", env.trackFunc(func(_ js.Value, args []js.Value) any {
		s := ""
		if len(args) > 0 && args[0].Type() == js.TypeString {
			s = args[0].String()
		}
		return env.newNode(3, "", s).jsVal
	}))
	doc.Set("createComment", env.trackFunc(func(_ js.Value, args []js.Value) any {
		s := ""
		if len(args) > 0 && args[0].Type() == js.TypeString {
			s = args[0].String()
		}
		return env.newNode(8, "", s).jsVal
	}))
	doc.Set("createDocumentFragment", env.trackFunc(func(_ js.Value, _ []js.Value) any {
		return env.newNode(11, "", "").jsVal
	}))
	doc.Set("getElementById", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeString {
			return js.Null()
		}
		id := args[0].String()
		if n := env.findFirst(func(cur *fakeDOMNode) bool {
			return cur.nodeType == 1 && cur.attrs["id"] == id
		}); n != nil {
			return n.jsVal
		}
		return js.Null()
	}))
	doc.Set("querySelector", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeString {
			return js.Null()
		}
		matches := env.queryAllIn(nil, args[0].String())
		if len(matches) == 0 {
			return js.Null()
		}
		return matches[0].jsVal
	}))
	doc.Set("querySelectorAll", env.trackFunc(func(_ js.Value, args []js.Value) any {
		sel := ""
		if len(args) > 0 && args[0].Type() == js.TypeString {
			sel = args[0].String()
		}
		return env.nodesToJSArray(env.queryAllIn(nil, sel))
	}))
	doc.Set("addEventListener", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 {
			return nil
		}
		evType := args[0].String()
		capture := len(args) >= 3 && args[2].Truthy()
		env.mu.Lock()
		env.listeners[evType] = append(env.listeners[evType], fakeDocListener{
			fn:      args[1],
			capture: capture,
		})
		env.mu.Unlock()
		return nil
	}))
	doc.Set("removeEventListener", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 {
			return nil
		}
		evType := args[0].String()
		targetFn := args[1]
		capture := len(args) >= 3 && args[2].Truthy()
		env.mu.Lock()
		list := env.listeners[evType]
		out := list[:0]
		for _, l := range list {
			if l.capture == capture && l.fn.Equal(targetFn) {
				continue
			}
			out = append(out, l)
		}
		env.listeners[evType] = out
		env.mu.Unlock()
		return nil
	}))
	doc.Set("createTreeWalker", env.trackFunc(func(_ js.Value, args []js.Value) any {
		var comments []*fakeDOMNode
		if len(args) > 0 {
			if root := env.lookupNodeByJS(args[0]); root != nil {
				var walk func(*fakeDOMNode)
				walk = func(n *fakeDOMNode) {
					for _, ch := range n.children {
						if ch.nodeType == 8 {
							comments = append(comments, ch)
						}
						walk(ch)
					}
				}
				walk(root)
			}
		}
		idx := 0
		tw := objCtor.New()
		tw.Set("nextNode", env.trackFunc(func(_ js.Value, _ []js.Value) any {
			if idx >= len(comments) {
				return js.Null()
			}
			n := comments[idx]
			idx++
			return n.jsVal
		}))
		return tw
	}))

	env.win = win
	env.doc = doc
	g.Set("window", win)
	g.Set("document", doc)

	t.Cleanup(func() {
		g.Set("window", env.prevWin)
		g.Set("document", env.prevDoc)
		g.Set("console", env.prevConsole)
		for _, fn := range env.funcs {
			fn.Release()
		}
		fakeNodeRegistryMu.Lock()
		for id, n := range fakeNodeRegistry {
			if n.env == env {
				delete(fakeNodeRegistry, id)
			}
		}
		fakeNodeRegistryMu.Unlock()
	})
	return env
}

func (e *fakeBrowserEnv) trackFunc(fn func(js.Value, []js.Value) any) js.Func {
	f := js.FuncOf(fn)
	e.funcs = append(e.funcs, f)
	return f
}

func (e *fakeBrowserEnv) readyTrueCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, v := range e.readyWrites {
		if v {
			n++
		}
	}
	return n
}

func (e *fakeBrowserEnv) consoleErrorList() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.consoleErrors...)
}

func (e *fakeBrowserEnv) consoleWarnList() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.consoleWarns...)
}

func (e *fakeBrowserEnv) readyState() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.readyVal.Truthy()
}

func (e *fakeBrowserEnv) hotswapState() bool {
	hs := e.win.Get("__FW_HOTSWAP__")
	return !hs.IsUndefined() && !hs.IsNull()
}

func (e *fakeBrowserEnv) readyEventStats() (count int, readyAtEvent, hotswapAtEvent bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.readyEventCount, e.readyAtEvent, e.hotswapAtEvent
}

func (e *fakeBrowserEnv) newNode(nodeType int, tag, text string) *fakeDOMNode {
	objCtor := js.Global().Get("Object")
	n := &fakeDOMNode{
		env:      e,
		nodeType: nodeType,
		tag:      strings.ToLower(tag),
		text:     text,
		attrs:    make(map[string]string),
		jsVal:    objCtor.New(),
	}
	n.jsVal.Set("nodeType", nodeType)
	if nodeType == 1 {
		n.jsVal.Set("tagName", strings.ToUpper(n.tag))
	}

	defineProp := func(name string, get func() any, set func(js.Value)) {
		d := objCtor.New()
		d.Set("configurable", true)
		d.Set("enumerable", true)
		d.Set("get", e.trackFunc(func(_ js.Value, _ []js.Value) any { return get() }))
		if set != nil {
			d.Set("set", e.trackFunc(func(_ js.Value, args []js.Value) any {
				if len(args) > 0 {
					set(args[0])
				}
				return nil
			}))
		}
		objCtor.Call("defineProperty", n.jsVal, name, d)
	}

	defineProp("parentNode", func() any {
		if n.parent == nil {
			return js.Null()
		}
		return n.parent.jsVal
	}, nil)
	defineProp("firstChild", func() any {
		if len(n.children) == 0 {
			return js.Null()
		}
		return n.children[0].jsVal
	}, nil)
	defineProp("lastChild", func() any {
		if len(n.children) == 0 {
			return js.Null()
		}
		return n.children[len(n.children)-1].jsVal
	}, nil)
	defineProp("nextSibling", func() any {
		if n.parent == nil {
			return js.Null()
		}
		for i, ch := range n.parent.children {
			if ch == n {
				if i+1 < len(n.parent.children) {
					return n.parent.children[i+1].jsVal
				}
				return js.Null()
			}
		}
		return js.Null()
	}, nil)
	defineProp("nodeValue", func() any {
		if n.nodeType == 1 {
			return js.Null()
		}
		return n.text
	}, func(v js.Value) {
		n.text = jsString(v)
	})
	defineProp("textContent", func() any {
		return n.collectText()
	}, func(v js.Value) {
		s := jsString(v)
		for _, ch := range n.children {
			ch.parent = nil
		}
		n.children = nil
		if s != "" {
			if n.nodeType == 1 {
				tn := e.newNode(3, "", s)
				tn.parent = n
				n.children = []*fakeDOMNode{tn}
			} else {
				n.text = s
			}
		} else if n.nodeType != 1 {
			n.text = ""
		}
	})

	n.jsVal.Set("getAttribute", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeString {
			return js.Null()
		}
		v, ok := n.attrs[args[0].String()]
		if !ok {
			return js.Null()
		}
		return v
	}))
	n.jsVal.Set("hasAttribute", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeString {
			return false
		}
		_, ok := n.attrs[args[0].String()]
		return ok
	}))
	n.jsVal.Set("setAttribute", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 && args[0].Type() == js.TypeString {
			n.attrs[args[0].String()] = jsString(args[1])
		}
		return nil
	}))
	n.jsVal.Set("removeAttribute", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && args[0].Type() == js.TypeString {
			delete(n.attrs, args[0].String())
		}
		return nil
	}))
	n.jsVal.Set("appendChild", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return js.Null()
		}
		child := e.lookupNodeByJS(args[0])
		if child == nil {
			return args[0]
		}
		n.appendChild(child)
		return args[0]
	}))
	n.jsVal.Set("insertBefore", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return js.Null()
		}
		child := e.lookupNodeByJS(args[0])
		if child == nil {
			return args[0]
		}
		var ref *fakeDOMNode
		if len(args) >= 2 && !args[1].IsUndefined() && !args[1].IsNull() {
			ref = e.lookupNodeByJS(args[1])
		}
		n.insertBefore(child, ref)
		return args[0]
	}))
	n.jsVal.Set("removeChild", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return js.Null()
		}
		child := e.lookupNodeByJS(args[0])
		if child != nil {
			n.removeChild(child)
		}
		return args[0]
	}))
	n.jsVal.Set("querySelector", e.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeString {
			return js.Null()
		}
		matches := e.queryAllIn(n, args[0].String())
		if len(matches) == 0 {
			return js.Null()
		}
		return matches[0].jsVal
	}))
	n.jsVal.Set("querySelectorAll", e.trackFunc(func(_ js.Value, args []js.Value) any {
		sel := ""
		if len(args) > 0 && args[0].Type() == js.TypeString {
			sel = args[0].String()
		}
		return e.nodesToJSArray(e.queryAllIn(n, sel))
	}))
	n.jsVal.Set("addEventListener", e.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	n.jsVal.Set("removeEventListener", e.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))

	// Attach back-pointer in a lookup table via an internal numeric ID.
	e.registerNode(n)
	return n
}

var (
	fakeNodeRegistryMu sync.Mutex
	fakeNodeRegistry   = make(map[int]*fakeDOMNode)
	nextFakeNodeID     int
)

func (e *fakeBrowserEnv) registerNode(n *fakeDOMNode) {
	fakeNodeRegistryMu.Lock()
	nextFakeNodeID++
	id := nextFakeNodeID
	fakeNodeRegistry[id] = n
	fakeNodeRegistryMu.Unlock()
	n.jsVal.Set("__testNodeID", id)
}

func (e *fakeBrowserEnv) lookupNodeByJS(v js.Value) *fakeDOMNode {
	if v.IsUndefined() || v.IsNull() {
		return nil
	}
	idVal := v.Get("__testNodeID")
	if idVal.Type() != js.TypeNumber {
		return nil
	}
	fakeNodeRegistryMu.Lock()
	n := fakeNodeRegistry[idVal.Int()]
	fakeNodeRegistryMu.Unlock()
	return n
}

func (n *fakeDOMNode) appendChild(child *fakeDOMNode) *fakeDOMNode {
	if child.nodeType == 11 {
		kids := append([]*fakeDOMNode(nil), child.children...)
		child.children = nil
		for _, k := range kids {
			k.parent = nil
			n.appendChild(k)
		}
		return child
	}
	if child.parent != nil {
		child.parent.removeChild(child)
	}
	child.parent = n
	n.children = append(n.children, child)
	return child
}

func (n *fakeDOMNode) insertBefore(child, ref *fakeDOMNode) {
	if ref == nil {
		n.appendChild(child)
		return
	}
	if child.parent != nil {
		child.parent.removeChild(child)
	}
	for i, ch := range n.children {
		if ch == ref {
			child.parent = n
			n.children = append(n.children[:i], append([]*fakeDOMNode{child}, n.children[i:]...)...)
			return
		}
	}
	n.appendChild(child)
}

func (n *fakeDOMNode) removeChild(child *fakeDOMNode) {
	for i, ch := range n.children {
		if ch == child {
			child.parent = nil
			n.children = append(n.children[:i], n.children[i+1:]...)
			return
		}
	}
}

func (n *fakeDOMNode) setAttr(k, v string) *fakeDOMNode {
	n.attrs[k] = v
	return n
}

func (n *fakeDOMNode) collectText() string {
	if n.nodeType == 3 {
		return n.text
	}
	if n.nodeType == 8 {
		return ""
	}
	var b strings.Builder
	for _, ch := range n.children {
		b.WriteString(ch.collectText())
	}
	return b.String()
}

func (e *fakeBrowserEnv) findFirst(pred func(*fakeDOMNode) bool) *fakeDOMNode {
	var found *fakeDOMNode
	var walk func(*fakeDOMNode)
	walk = func(n *fakeDOMNode) {
		if n == nil || found != nil {
			return
		}
		if pred(n) {
			found = n
			return
		}
		for _, ch := range n.children {
			walk(ch)
		}
	}
	walk(e.head)
	walk(e.body)
	return found
}

func matchesSimpleSelector(n *fakeDOMNode, sel string) bool {
	if n.nodeType != 1 {
		return false
	}
	sel = strings.TrimSpace(sel)
	if sel == "" {
		return false
	}
	if strings.HasPrefix(sel, "#") {
		return n.attrs["id"] == sel[1:]
	}
	if strings.HasPrefix(sel, "[") && strings.HasSuffix(sel, "]") {
		attr := sel[1 : len(sel)-1]
		_, ok := n.attrs[attr]
		return ok
	}
	if br := strings.IndexByte(sel, '['); br > 0 && strings.HasSuffix(sel, "]") {
		tag := sel[:br]
		attr := sel[br+1 : len(sel)-1]
		if n.tag != strings.ToLower(tag) {
			return false
		}
		_, ok := n.attrs[attr]
		return ok
	}
	return n.tag == strings.ToLower(sel)
}

func (e *fakeBrowserEnv) queryAllIn(root *fakeDOMNode, sel string) []*fakeDOMNode {
	parts := strings.Split(sel, ",")
	var out []*fakeDOMNode
	var walk func(*fakeDOMNode)
	walk = func(n *fakeDOMNode) {
		if n == nil {
			return
		}
		for _, p := range parts {
			if matchesSimpleSelector(n, p) {
				out = append(out, n)
				break
			}
		}
		for _, ch := range n.children {
			walk(ch)
		}
	}
	if root != nil {
		for _, ch := range root.children {
			walk(ch)
		}
	} else {
		walk(e.head)
		walk(e.body)
	}
	return out
}

func (e *fakeBrowserEnv) nodesToJSArray(nodes []*fakeDOMNode) js.Value {
	arr := js.Global().Get("Array").New(len(nodes))
	for i, n := range nodes {
		arr.SetIndex(i, n.jsVal)
	}
	return arr
}

func (e *fakeBrowserEnv) dispatchClick(target *fakeDOMNode) {
	ev := js.Global().Get("Object").New()
	ev.Set("type", "click")
	ev.Set("target", target.jsVal)
	ev.Set("preventDefault", e.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	ev.Set("stopPropagation", e.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))

	e.mu.Lock()
	listeners := append([]fakeDocListener(nil), e.listeners["click"]...)
	e.mu.Unlock()
	for _, l := range listeners {
		if l.capture {
			l.fn.Invoke(ev)
		}
	}
	for _, l := range listeners {
		if !l.capture {
			l.fn.Invoke(ev)
		}
	}
}

func TestWasmMountSetsReadyOnceAfterFirstEffectFlush(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	env.body.appendChild(rootEl)

	var (
		effectRan            bool
		readyDuringEffect    bool
		hotswapDuringEffect  bool
		readyDuringOnMount   bool
		hotswapDuringOnMount bool
		effectRanBeforeMount bool
	)
	mountedCh := make(chan struct{})

	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
			effectRan = true
			readyDuringEffect = env.readyState()
			hotswapDuringEffect = env.hotswapState()
		})
		return h.Div(h.T("hello"))
	})

	a := New(mux, WithOnMount(func(_ context.Context) {
		effectRanBeforeMount = effectRan
		readyDuringOnMount = env.readyState()
		hotswapDuringOnMount = env.hotswapState()
		close(mountedCh)
	}))

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- a.MountContext(ctx, "#app")
	}()

	<-mountedCh

	if !effectRanBeforeMount {
		t.Fatal("first rx.Effect flush did not complete before WithOnMount")
	}
	if readyDuringEffect {
		t.Fatal("window.__FW_WASM_READY__ became true before first rx.Effect flush completed")
	}
	if hotswapDuringEffect {
		t.Fatal("window.__FW_HOTSWAP__ was installed before hydration and first rx.Effect flush completed")
	}
	if !readyDuringOnMount {
		t.Fatal("window.__FW_WASM_READY__ was not true when WithOnMount ran (OnMountReplayBootEvents would race)")
	}
	if hotswapDuringOnMount != hotswapHookInstalled {
		t.Fatalf("window.__FW_HOTSWAP__ installed when WithOnMount ran = %v, want %v", hotswapDuringOnMount, hotswapHookInstalled)
	}
	if got := env.readyTrueCount(); got != 1 {
		t.Fatalf("ready true write count = %d, want 1", got)
	}
	evCount, readyAtEv, hotswapAtEv := env.readyEventStats()
	if evCount != 1 {
		t.Fatalf("fw:ready dispatch count = %d, want 1", evCount)
	}
	if !readyAtEv {
		t.Fatal("window.__FW_WASM_READY__ was not true when fw:ready fired")
	}
	if hotswapAtEv != hotswapHookInstalled {
		t.Fatalf("window.__FW_HOTSWAP__ set when fw:ready fired = %v, want %v", hotswapAtEv, hotswapHookInstalled)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("MountContext returned %v, want nil", err)
	}
	if env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ remained true after MountContext disposed")
	}
	if env.hotswapState() {
		t.Fatal("window.__FW_HOTSWAP__ remained set after MountContext disposed")
	}
}

func TestWasmMountErrorNeverSetsReady(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, env *fakeBrowserEnv) error
	}{
		{
			name: "nil_app",
			run: func(_ *testing.T, _ *fakeBrowserEnv) error {
				var a *App
				return a.MountContext(context.Background(), "#app")
			},
		},
		{
			name: "missing_root_selector",
			run: func(_ *testing.T, _ *fakeBrowserEnv) error {
				mux := router.New()
				mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.Div() })
				return New(mux).MountContext(context.Background(), "#missing")
			},
		},
		{
			name: "pre_cancelled_context",
			run: func(_ *testing.T, env *fakeBrowserEnv) error {
				env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))
				mux := router.New()
				mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.Div() })
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return New(mux).MountContext(ctx, "#app")
			},
		},
		{
			name: "route_redirect_loop_error",
			run: func(_ *testing.T, env *fakeBrowserEnv) error {
				env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))
				mux := router.New()
				mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.Div() },
					router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
						return router.SafeLocalRedirect("/", "/", 302)
					}),
				)
				return New(mux).MountContext(context.Background(), "#app")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := installFakeBrowserDOM(t)
			err := tc.run(t, env)
			if err == nil {
				t.Fatalf("%s: MountContext returned nil, want error", tc.name)
			}
			if env.readyState() {
				t.Errorf("%s: window.__FW_WASM_READY__ = true after failed mount, want false", tc.name)
			}
			if env.hotswapState() {
				t.Errorf("%s: window.__FW_HOTSWAP__ set after failed mount, want nil/undefined", tc.name)
			}
			if got := env.readyTrueCount(); got != 0 {
				t.Errorf("%s: ready true write count = %d, want 0", tc.name, got)
			}
		})
	}

	t.Run("external_redirect_never_sets_ready", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))
		mux := router.New()
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.Div() },
			router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
				return router.ExternalRedirect("https://example.com", 302)
			}),
		)
		if err := New(mux).MountContext(context.Background(), "#app"); err != nil {
			t.Fatalf("external redirect MountContext returned %v, want nil", err)
		}
		if env.readyState() || env.readyTrueCount() != 0 {
			t.Fatalf("external redirect set ready: state=%v writes=%d", env.readyState(), env.readyTrueCount())
		}
	})
}

func TestWasmDoubleMountAndDisposeThenRemount(t *testing.T) {
	env := installFakeBrowserDOM(t)
	env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app1"))
	env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app2"))

	makeApp := func(mounted chan struct{}) *App {
		mux := router.New()
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.Div(h.T("ok")) })
		return New(mux, WithOnMount(func(context.Context) { close(mounted) }))
	}

	// Mount #1.
	m1 := make(chan struct{})
	ctx1, cancel1 := context.WithCancel(context.Background())
	err1 := make(chan error, 1)
	go func() { err1 <- makeApp(m1).MountContext(ctx1, "#app1") }()
	<-m1

	// Concurrent Mount #2 (double Mount).
	m2 := make(chan struct{})
	ctx2, cancel2 := context.WithCancel(context.Background())
	err2 := make(chan error, 1)
	go func() { err2 <- makeApp(m2).MountContext(ctx2, "#app2") }()
	<-m2

	if !env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ = false after double mount, want true")
	}
	if got := env.readyTrueCount(); got != 1 {
		t.Fatalf("double Mount true write count = %d, want 1", got)
	}

	// Dispose Mount #1: Mount #2 is still active so ready must stay true.
	cancel1()
	if err := <-err1; err != nil {
		t.Fatalf("Mount #1 returned %v, want nil", err)
	}
	if !env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ cleared while second Mount is still active")
	}

	// Dispose Mount #2: all mounts disposed so ready must clear to false.
	cancel2()
	if err := <-err2; err != nil {
		t.Fatalf("Mount #2 returned %v, want nil", err)
	}
	if env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ = true after all Mounts disposed, want false")
	}

	// Failed remount must keep ready false.
	if err := makeApp(make(chan struct{})).MountContext(context.Background(), "#nonexistent"); err == nil {
		t.Fatal("expected error for nonexistent remount target")
	}
	if env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ = true after failed remount, want false")
	}

	// Successful remount after dispose sets ready true again.
	m3 := make(chan struct{})
	ctx3, cancel3 := context.WithCancel(context.Background())
	err3 := make(chan error, 1)
	go func() { err3 <- makeApp(m3).MountContext(ctx3, "#app1") }()
	<-m3

	if !env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ = false after remount, want true")
	}
	if got := env.readyTrueCount(); got != 2 {
		t.Fatalf("ready true write count after dispose+remount = %d, want 2", got)
	}

	cancel3()
	if err := <-err3; err != nil {
		t.Fatalf("Mount #3 returned %v, want nil", err)
	}
	if env.readyState() {
		t.Fatal("window.__FW_WASM_READY__ = true after remount disposed, want false")
	}
}

func TestWasmMountIslandsReadyFlagAndLifecycle(t *testing.T) {
	t.Run("failure_cases_never_set_ready", func(t *testing.T) {
		env := installFakeBrowserDOM(t)

		// Nil registry.
		disposeNil := MountIslands(context.Background(), nil)
		disposeNil()
		if env.readyState() || env.readyTrueCount() != 0 {
			t.Fatalf("nil registry set ready: state=%v writes=%d", env.readyState(), env.readyTrueCount())
		}

		// Cancelled context.
		reg := NewIslandRegistry()
		reg.Register("boom", func(context.Context, string) h.Node {
			panic("island exploded")
		})
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		disposeCanceled := MountIslands(cctx, reg)
		disposeCanceled()
		if env.readyState() || env.readyTrueCount() != 0 {
			t.Fatalf("cancelled ctx set ready: state=%v writes=%d", env.readyState(), env.readyTrueCount())
		}

		// Sole IslandLoad panics -> mount failed -> must not set ready.
		islandEl := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "boom").
			setAttr(IslandAttrTrigger, string(IslandLoad))
		env.body.appendChild(islandEl)

		disposeBoom := MountIslands(context.Background(), reg)
		defer disposeBoom()
		if env.readyState() || env.readyTrueCount() != 0 {
			t.Fatalf("panicking sole island set ready: state=%v writes=%d", env.readyState(), env.readyTrueCount())
		}
	})

	t.Run("effect_order_double_call_and_dispose_remount", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		islandEl := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "counter").
			setAttr(IslandAttrTrigger, string(IslandLoad)).
			setAttr(IslandAttrProps, "start=7")
		env.body.appendChild(islandEl)

		var (
			mountCalls        int
			effectRan         bool
			readyDuringEffect bool
		)
		reg := NewIslandRegistry()
		reg.Register("counter", func(ctx context.Context, props string) h.Node {
			mountCalls++
			rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
				effectRan = true
				readyDuringEffect = env.readyState()
			})
			return h.Span(h.T(props))
		})

		dispose1 := MountIslands(context.Background(), reg)
		if !effectRan {
			t.Fatal("island rx.Effect did not flush during MountIslands")
		}
		if readyDuringEffect {
			t.Fatal("window.__FW_WASM_READY__ became true before island rx.Effect flushed")
		}
		if !env.readyState() {
			t.Fatal("window.__FW_WASM_READY__ = false after MountIslands, want true")
		}
		if got := env.readyTrueCount(); got != 1 {
			t.Fatalf("ready true write count = %d, want 1", got)
		}
		if mountCalls != 1 {
			t.Fatalf("mountCalls = %d, want 1", mountCalls)
		}

		// Second MountIslands while active must neither re-mount the island nor re-write ready.
		dispose2 := MountIslands(context.Background(), reg)
		if mountCalls != 1 {
			t.Fatalf("double MountIslands re-mounted island: mountCalls = %d, want 1", mountCalls)
		}
		if got := env.readyTrueCount(); got != 1 {
			t.Fatalf("double MountIslands true write count = %d, want 1", got)
		}

		dispose2()
		if !env.readyState() {
			t.Fatal("ready cleared while first MountIslands is still active")
		}
		dispose1()
		if env.readyState() {
			t.Fatal("ready remained true after all MountIslands disposed")
		}

		// Remount after dispose must re-hydrate the island and set ready true again.
		dispose3 := MountIslands(context.Background(), reg)
		defer dispose3()
		if mountCalls != 2 {
			t.Fatalf("remount after dispose mountCalls = %d, want 2", mountCalls)
		}
		if !env.readyState() {
			t.Fatal("window.__FW_WASM_READY__ = false after island remount, want true")
		}
		if got := env.readyTrueCount(); got != 2 {
			t.Fatalf("ready true write count after island dispose+remount = %d, want 2", got)
		}
	})
}

func TestWasmAppMountSkipsIslandAndMountIslandsHydratesOnce(t *testing.T) {
	env := installFakeBrowserDOM(t)

	// Build exact SSR DOM matching:
	//   <main>
	//     <button data-fw="0">Before</button>
	//     <div data-fw-island="counter" data-fw-island-trigger="load" data-fw-island-props="start=5">
	//       <div>
	//         <span><!--$1-->5<!--/1--></span>
	//         <button data-fw="2">+</button>
	//         <div data-fw-static="1"><button data-fw="3">StaticInIsland</button></div>
	//       </div>
	//     </div>
	//     <button data-fw="4">After</button>
	//   </main>
	appRoot := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "1")
	mainEl := env.newNode(1, "main", "")
	beforeBtn := env.newNode(1, "button", "").setAttr("data-fw", "0")
	beforeBtn.appendChild(env.newNode(3, "", "Before"))

	islandEl := env.newNode(1, "div", "").
		setAttr(IslandAttrName, "counter").
		setAttr(IslandAttrTrigger, string(IslandLoad)).
		setAttr(IslandAttrProps, "start=5")
	islandInner := env.newNode(1, "div", "")
	countSpan := env.newNode(1, "span", "")
	countSpan.appendChild(env.newNode(8, "", "$1"))
	countText := env.newNode(3, "", "5")
	countSpan.appendChild(countText)
	countSpan.appendChild(env.newNode(8, "", "/1"))
	islandBtn := env.newNode(1, "button", "").setAttr("data-fw", "2")
	islandBtn.appendChild(env.newNode(3, "", "+"))
	staticInIsland := env.newNode(1, "div", "").setAttr(RenderStaticAttr, "1")
	staticInIslandBtn := env.newNode(1, "button", "").setAttr("data-fw", "3")
	staticInIslandBtn.appendChild(env.newNode(3, "", "StaticInIsland"))
	staticInIsland.appendChild(staticInIslandBtn)
	islandInner.appendChild(countSpan)
	islandInner.appendChild(islandBtn)
	islandInner.appendChild(staticInIsland)
	islandEl.appendChild(islandInner)

	afterBtn := env.newNode(1, "button", "").setAttr("data-fw", "4")
	afterBtn.appendChild(env.newNode(3, "", "After"))

	mainEl.appendChild(beforeBtn)
	mainEl.appendChild(islandEl)
	mainEl.appendChild(afterBtn)
	appRoot.appendChild(mainEl)
	env.body.appendChild(appRoot)

	var (
		beforeClicks        int
		afterClicks         int
		islandClicks        int
		staticInIslandClick int
		hydrationErrors     []error
	)
	countSig := rx.New(5)

	islandContent := func() h.Node {
		return h.Div(
			h.Span(h.TextInt(countSig.Get)),
			h.Button(h.Click(func() {
				islandClicks++
				countSig.Set(countSig.Peek() + 1)
			}), h.T("+")),
			h.Static(
				h.Div(
					h.Button(h.Click(func() { staticInIslandClick++ }), h.T("StaticInIsland")),
				),
			),
		)
	}

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(
			h.Button(h.Click(func() { beforeClicks++ }), h.T("Before")),
			Island("counter", IslandLoad, "start=5", islandContent()),
			h.Button(h.Click(func() { afterClicks++ }), h.T("After")),
		)
	})

	mountedCh := make(chan struct{})
	a := New(mux,
		WithOnError(func(_ context.Context, err error) {
			hydrationErrors = append(hydrationErrors, err)
		}),
		WithOnMount(func(context.Context) {
			close(mountedCh)
		}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- a.MountContext(ctx, "#app")
	}()
	<-mountedCh

	// Before MountIslands runs: app.Mount must have skipped the island completely,
	// while hydrating both outer buttons without any hydration mismatch.
	if len(hydrationErrors) != 0 {
		t.Fatalf("app.Mount reported hydration errors: %v", hydrationErrors)
	}
	env.dispatchClick(islandBtn)
	if islandClicks != 0 {
		t.Fatalf("app.Mount hydrated island click handler: islandClicks = %d, want 0", islandClicks)
	}
	env.dispatchClick(beforeBtn)
	env.dispatchClick(afterBtn)
	if beforeClicks != 1 || afterClicks != 1 {
		t.Fatalf("outer button clicks = (%d, %d), want (1, 1)", beforeClicks, afterClicks)
	}

	// Now run MountIslands: island must hydrate in place at scope 1 without
	// double-binding and without writing __FW_WASM_READY__ a second time.
	reg := NewIslandRegistry()
	reg.Register("counter", func(_ context.Context, _ string) h.Node {
		return islandContent()
	})
	disposeIslands := MountIslands(ctx, reg)

	if got := env.readyTrueCount(); got != 1 {
		t.Fatalf("ready true write count after Mount + MountIslands = %d, want 1", got)
	}

	// Clicking island button fires exactly once and updates the existing SSR text node in place.
	env.dispatchClick(islandBtn)
	if islandClicks != 1 {
		t.Fatalf("islandClicks = %d, want 1 (must not double-hydrate)", islandClicks)
	}
	if got := countSpan.collectText(); got != "6" {
		t.Fatalf("island count text = %q, want %q", got, "6")
	}

	// Nested static button inside the island must remain unhydrated.
	env.dispatchClick(staticInIslandBtn)
	if staticInIslandClick != 0 {
		t.Fatalf("staticInIslandClick = %d, want 0", staticInIslandClick)
	}

	disposeIslands()
	if !env.readyState() {
		t.Fatal("ready cleared after disposeIslands while app.Mount is still active")
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("MountContext returned %v, want nil", err)
	}
	if env.readyState() {
		t.Fatal("ready remained true after both MountIslands and MountContext disposed")
	}
}

func TestWasmIslandInsideStaticHydratesViaMountIslandsOnly(t *testing.T) {
	env := installFakeBrowserDOM(t)

	// SSR DOM:
	//   <main>
	//     <section data-fw-static="1">
	//       <div data-fw-island="nested" data-fw-island-trigger="load" data-fw-island-props="k=v">
	//         <button data-fw="0">NestedIsland</button>
	//       </div>
	//     </section>
	//     <button data-fw="1">OuterAfter</button>
	//   </main>
	appRoot := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "1")
	mainEl := env.newNode(1, "main", "")
	staticSec := env.newNode(1, "section", "").setAttr(RenderStaticAttr, "1")
	islandEl := env.newNode(1, "div", "").
		setAttr(IslandAttrName, "nested").
		setAttr(IslandAttrTrigger, string(IslandLoad)).
		setAttr(IslandAttrProps, "k=v")
	islandBtn := env.newNode(1, "button", "").setAttr("data-fw", "0")
	islandBtn.appendChild(env.newNode(3, "", "NestedIsland"))
	islandEl.appendChild(islandBtn)
	staticSec.appendChild(islandEl)

	afterBtn := env.newNode(1, "button", "").setAttr("data-fw", "1")
	afterBtn.appendChild(env.newNode(3, "", "OuterAfter"))

	mainEl.appendChild(staticSec)
	mainEl.appendChild(afterBtn)
	appRoot.appendChild(mainEl)
	env.body.appendChild(appRoot)

	var (
		nestedClicks int
		afterClicks  int
		hydrateErrs  []error
	)
	islandBody := func() h.Node {
		return h.Button(h.Click(func() { nestedClicks++ }), h.T("NestedIsland"))
	}

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(
			h.Static(
				h.Section(
					Island("nested", IslandLoad, "k=v", islandBody()),
				),
			),
			h.Button(h.Click(func() { afterClicks++ }), h.T("OuterAfter")),
		)
	})

	mountedCh := make(chan struct{})
	a := New(mux,
		WithOnError(func(_ context.Context, err error) { hydrateErrs = append(hydrateErrs, err) }),
		WithOnMount(func(context.Context) { close(mountedCh) }),
	)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- a.MountContext(ctx, "#app") }()
	<-mountedCh

	if len(hydrateErrs) != 0 {
		t.Fatalf("app.Mount reported hydration errors: %v", hydrateErrs)
	}
	env.dispatchClick(islandBtn)
	if nestedClicks != 0 {
		t.Fatalf("app.Mount hydrated island inside static: nestedClicks = %d, want 0", nestedClicks)
	}
	env.dispatchClick(afterBtn)
	if afterClicks != 1 {
		t.Fatalf("afterClicks = %d, want 1", afterClicks)
	}

	// MountIslands discovers the island inside data-fw-static="1" and hydrates it once.
	reg := NewIslandRegistry()
	reg.Register("nested", func(_ context.Context, _ string) h.Node { return islandBody() })
	disposeIslands := MountIslands(ctx, reg)

	env.dispatchClick(islandBtn)
	if nestedClicks != 1 {
		t.Fatalf("nestedClicks after MountIslands = %d, want 1", nestedClicks)
	}

	disposeIslands()
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("MountContext returned %v, want nil", err)
	}
}

func TestWasmMountIslandsDiagnosticsAndTriggersWhenDocComplete(t *testing.T) {
	t.Run("unregistered_invalid_and_panicking_islands_emit_coded_diagnostics", func(t *testing.T) {
		env := installFakeBrowserDOM(t)

		env.body.appendChild(env.newNode(1, "div", "").
			setAttr(IslandAttrName, "not-registered").
			setAttr(IslandAttrTrigger, string(IslandLoad)))
		env.body.appendChild(env.newNode(1, "div", "").
			setAttr(IslandAttrName, "bad name").
			setAttr(IslandAttrTrigger, string(IslandLoad)))
		env.body.appendChild(env.newNode(1, "div", "").
			setAttr(IslandAttrName, "panicker").
			setAttr(IslandAttrTrigger, string(IslandLoad)))

		reg := NewIslandRegistry()
		reg.Register("panicker", func(context.Context, string) h.Node {
			panic("island init failure")
		})

		dispose := MountIslands(context.Background(), reg)
		defer dispose()

		errs := env.consoleErrorList()
		joined := strings.Join(errs, "\n")
		for _, want := range []string{
			"[FW-APP-INVALID-CONFIG]",
			"not-registered",
			"bad name",
			"[FW-CONC-PANIC]",
			"panicker",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("console.error diagnostics missing %q:\n%s", want, joined)
			}
		}
	})

	t.Run("load_idle_visible_triggers_inside_auto_mode_with_static_placeholder", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		g := js.Global()
		objCtor := g.Get("Object")

		// Install fake requestIdleCallback & IntersectionObserver that fire synchronously
		// when observed/scheduled so we verify both triggers work under readyState="complete".
		prevRIC := env.win.Get("requestIdleCallback")
		prevIO := g.Get("IntersectionObserver")
		t.Cleanup(func() {
			env.win.Set("requestIdleCallback", prevRIC)
			g.Set("IntersectionObserver", prevIO)
		})

		env.win.Set("requestIdleCallback", env.trackFunc(func(_ js.Value, args []js.Value) any {
			if len(args) > 0 && args[0].Type() == js.TypeFunction {
				args[0].Invoke()
			}
			return 1
		}))
		ioCtor := env.trackFunc(func(this js.Value, args []js.Value) any {
			cb := args[0]
			inst := objCtor.New()
			inst.Set("observe", env.trackFunc(func(_ js.Value, _ []js.Value) any {
				entry := objCtor.New()
				entry.Set("isIntersecting", true)
				entries := g.Get("Array").New(1)
				entries.SetIndex(0, entry)
				cb.Invoke(entries)
				return nil
			}))
			inst.Set("disconnect", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))
			return inst
		})
		g.Set("IntersectionObserver", ioCtor)

		autoWrap := env.newNode(1, "div", "").
			setAttr(RenderModeAttr, "auto").
			setAttr(RenderComponentAttr, "catalogue")

		// Exact example 14 island placeholder: data-fw-island wrapping a data-fw-static="1" div.
		loadIsland := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "cart-counter").
			setAttr(IslandAttrTrigger, string(IslandLoad)).
			setAttr(IslandAttrProps, "initial=0")
		placeholder := env.newNode(1, "div", "").setAttr(RenderStaticAttr, "1")
		placeholder.appendChild(env.newNode(3, "", "Cart: 0"))
		loadIsland.appendChild(placeholder)

		idleIsland := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "idle-box").
			setAttr(IslandAttrTrigger, string(IslandIdle))
		visIsland := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "vis-box").
			setAttr(IslandAttrTrigger, string(IslandVisible))

		autoWrap.appendChild(loadIsland)
		autoWrap.appendChild(idleIsland)
		autoWrap.appendChild(visIsland)
		env.body.appendChild(autoWrap)

		var incClicks int
		reg := NewIslandRegistry()
		reg.Register("cart-counter", func(_ context.Context, props string) h.Node {
			return h.Div(
				h.Span(h.T("mounted:"+props)),
				h.Button(h.ID("cart-inc"), h.Click(func() { incClicks++ }), h.T("+")),
			)
		})
		reg.Register("idle-box", func(_ context.Context, _ string) h.Node {
			return h.Span(h.T("idle-ready"))
		})
		reg.Register("vis-box", func(_ context.Context, _ string) h.Node {
			return h.Span(h.T("visible-ready"))
		})

		dispose := MountIslands(context.Background(), reg)
		defer dispose()

		if errs := env.consoleErrorList(); len(errs) != 0 {
			t.Fatalf("unexpected console.error during valid MountIslands: %v", errs)
		}
		if got := loadIsland.collectText(); got != "mounted:initial=0+" {
			t.Errorf("load island text = %q, want %q", got, "mounted:initial=0+")
		}
		if got := idleIsland.collectText(); got != "idle-ready" {
			t.Errorf("idle island text = %q, want %q", got, "idle-ready")
		}
		if got := visIsland.collectText(); got != "visible-ready" {
			t.Errorf("visible island text = %q, want %q", got, "visible-ready")
		}

		incBtn := env.findFirst(func(n *fakeDOMNode) bool { return n.attrs["id"] == "cart-inc" })
		if incBtn == nil {
			t.Fatal("cart-inc button not mounted")
		}
		env.dispatchClick(incBtn)
		if incClicks != 1 {
			t.Fatalf("incClicks = %d, want 1", incClicks)
		}
	})
}

func TestWasmEffectiveClientBuildHashAndMountBeforeIslands(t *testing.T) {
	t.Run("extractWasmBuildHash_handles_scalar_and_simd", func(t *testing.T) {
		cases := []struct {
			href string
			want string
		}{
			{href: "/_fw/assets/app.1aa3ebc1ed1f.wasm", want: "1aa3ebc1ed1f"},
			{href: "/_fw/assets/app.deadbeef0123.simd.wasm?v=1", want: "deadbeef0123"},
			{href: "/_fw/assets/app.wasm", want: ""},
			{href: "", want: ""},
		}
		for _, tc := range cases {
			if got := extractWasmBuildHash(tc.href); got != tc.want {
				t.Errorf("extractWasmBuildHash(%q) = %q, want %q", tc.href, got, tc.want)
			}
		}
	})

	t.Run("manifest_wasm_hash_avoids_false_skew_and_preserves_mounted_island", func(t *testing.T) {
		for _, wrapStatic := range []bool{true, false} {
			name := "without_static_child"
			if wrapStatic {
				name = "with_static_child"
			}
			t.Run(name, func(t *testing.T) {
				env := installFakeBrowserDOM(t)
				objCtor := js.Global().Get("Object")
				loader := objCtor.New()
				loader.Set("wasmURL", "/_fw/assets/app.1aa3ebc1ed1f.wasm")
				loader.Set("buildHash", "1aa3ebc1ed1f")
				env.win.Set("__FW_LOADER__", loader)

				bootScript := env.newNode(1, "script", "").setAttr("id", "__fw_boot")
				bootScript.appendChild(env.newNode(3, "", `{"v":1,"build":"1aa3ebc1ed1f","route":{"pattern":"/","path":"/","status":200}}`))
				env.body.appendChild(bootScript)

				rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "app")
				shell := env.newNode(1, "div", "")
				outerBtn := env.newNode(1, "button", "").setAttr("id", "outer-btn").setAttr("data-fw", "0")
				outerBtn.appendChild(env.newNode(3, "", "Outer"))
				shell.appendChild(outerBtn)

				islandEl := env.newNode(1, "div", "").
					setAttr(IslandAttrName, "cart-counter").
					setAttr(IslandAttrTrigger, string(IslandLoad)).
					setAttr(IslandAttrProps, "initial=0")
				ph := env.newNode(1, "div", "")
				if wrapStatic {
					ph.setAttr("data-fw-static", "1")
				}
				ph.appendChild(env.newNode(3, "", "Cart:0"))
				islandEl.appendChild(ph)
				shell.appendChild(islandEl)
				rootEl.appendChild(shell)
				env.body.appendChild(rootEl)

				var outerClicks, cartClicks int
				reg := NewIslandRegistry()
				reg.Register("cart-counter", func(_ context.Context, _ string) h.Node {
					return h.Div(
						h.Button(h.ID("cart-add"), h.Click(func() { cartClicks++ }), h.T("+")),
					)
				})

				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				// Mount islands before Mount (valid non-blocking call order).
				disposeIslands := MountIslands(ctx, reg)
				defer disposeIslands()

				mux := router.New()
				mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
					placeholder := h.Div(h.T("Cart:0"))
					if wrapStatic {
						placeholder = h.Static(placeholder)
					}
					return h.Div(
						h.Button(h.ID("outer-btn"), h.Click(func() { outerClicks++ }), h.T("Outer")),
						Island("cart-counter", IslandLoad, "initial=0", placeholder),
					)
				})

				var gotSkewErr error
				mountedCh := make(chan struct{})
				a := New(
					mux,
					WithBuildHash("ex14-islands-auto-v1"),
					WithOnError(func(_ context.Context, err error) {
						gotSkewErr = err
					}),
					WithOnMount(func(_ context.Context) {
						close(mountedCh)
					}),
				)

				errCh := make(chan error, 1)
				go func() {
					errCh <- a.MountContext(ctx, "#app")
				}()
				<-mountedCh

				if gotSkewErr != nil {
					t.Fatalf("unexpected version skew / mount error: %v", gotSkewErr)
				}
				if !islandEl.jsVal.Get("__fwIslandMounted").Truthy() {
					t.Fatal("island element was wiped or unmounted during app.Mount hydration")
				}
				cartBtn := env.findFirst(func(n *fakeDOMNode) bool { return n.attrs["id"] == "cart-add" })
				if cartBtn == nil {
					t.Fatal("cart-add button missing after app.Mount hydration")
				}
				env.dispatchClick(cartBtn)
				env.dispatchClick(outerBtn)
				if cartClicks != 1 || outerClicks != 1 {
					t.Fatalf("clicks = (cart=%d, outer=%d), want (1, 1)", cartClicks, outerClicks)
				}

				cancel()
				if err := <-errCh; err != nil {
					t.Fatalf("MountContext returned %v, want nil", err)
				}
			})
		}
	})

	t.Run("real_rolling_deploy_skew_still_detected", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		objCtor := js.Global().Get("Object")
		loader := objCtor.New()
		loader.Set("wasmURL", "/_fw/assets/app.oldhash1234.wasm")
		env.win.Set("__FW_LOADER__", loader)

		bootScript := env.newNode(1, "script", "").setAttr("id", "__fw_boot")
		bootScript.appendChild(env.newNode(3, "", `{"v":1,"build":"newhash5678","route":{"pattern":"/","path":"/","status":200}}`))
		env.body.appendChild(bootScript)

		rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "app")
		env.body.appendChild(rootEl)

		var gotErr error
		mountedCh := make(chan struct{})
		mux := router.New()
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.Div(h.T("ok")) })
		a := New(
			mux,
			WithBuildHash("newhash5678"),
			WithOnError(func(_ context.Context, err error) { gotErr = err }),
			WithOnMount(func(_ context.Context) { close(mountedCh) }),
		)

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() { errCh <- a.MountContext(ctx, "#app") }()
		<-mountedCh
		cancel()
		<-errCh

		if gotErr == nil || !strings.Contains(gotErr.Error(), "FW-HYDRATE-VERSION-SKEW") {
			t.Fatalf("skew error = %v, want FW-HYDRATE-VERSION-SKEW", gotErr)
		}
	})
}

func TestWasmIslandNilReturnAndUnmountedAfterMountDiagnostics(t *testing.T) {
	t.Run("registered_island_returning_nil_emits_coded_diagnostic", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		islandEl := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "empty-island").
			setAttr(IslandAttrTrigger, string(IslandLoad))
		env.body.appendChild(islandEl)

		reg := NewIslandRegistry()
		reg.Register("empty-island", func(_ context.Context, _ string) h.Node { return nil })

		dispose := MountIslands(context.Background(), reg)
		defer dispose()

		if islandEl.jsVal.Get("__fwIslandMounted").Truthy() {
			t.Fatal("nil-returning island unexpectedly left __fwIslandMounted = true")
		}
		if env.readyState() {
			t.Fatal("window.__FW_WASM_READY__ = true when only immediate island returned nil, want false")
		}
		errs := strings.Join(env.consoleErrorList(), "\n")
		if !strings.Contains(errs, "FW-APP-INVALID-CONFIG") || !strings.Contains(errs, "empty-island") {
			t.Errorf("console errors = %q, want FW-APP-INVALID-CONFIG for empty-island", errs)
		}
	})

	t.Run("unmounted_island_after_mount_reports_coded_diagnostic", func(t *testing.T) {
		env := installFakeBrowserDOM(t)
		rootEl := env.newNode(1, "div", "").setAttr("id", "app")
		islandEl := env.newNode(1, "div", "").
			setAttr(IslandAttrName, "cart-counter").
			setAttr(IslandAttrTrigger, string(IslandLoad))
		rootEl.appendChild(islandEl)
		env.body.appendChild(rootEl)

		var pendingCB js.Value
		env.win.Set("setTimeout", env.trackFunc(func(_ js.Value, args []js.Value) any {
			if len(args) > 0 {
				pendingCB = args[0]
			}
			return 1
		}))
		env.win.Set("clearTimeout", env.trackFunc(func(_ js.Value, _ []js.Value) any { return nil }))

		_, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		rt := newWasmRuntime(nil, owner)

		scheduleUnmountedIslandCheck(rt, owner, rootEl.jsVal)
		if pendingCB.Type() != js.TypeFunction {
			t.Fatal("scheduleUnmountedIslandCheck did not schedule timer for unmounted island")
		}
		pendingCB.Invoke()

		errs := strings.Join(env.consoleErrorList(), "\n")
		if !strings.Contains(errs, "FW-APP-INVALID-CONFIG") || !strings.Contains(errs, "cart-counter") {
			t.Errorf("console errors = %q, want FW-APP-INVALID-CONFIG mentioning cart-counter", errs)
		}
	})
}
