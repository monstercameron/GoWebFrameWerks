//go:build !js || !wasm

package testkit

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type nodeKind uint8

const (
	kindRoot nodeKind = iota
	kindElement
	kindText
	kindComment
	kindAnchor
)

type domNode struct {
	kind     nodeKind
	tag      string
	text     string
	scope    string // data-fw scope if any
	attrs    map[string]string
	bools    map[string]bool
	classes  []string
	cssVars  map[string]string
	value    string
	hasValue bool
	checked  bool
	events   map[string][]view.EventHandler
	bindVal  *view.BindValueItem
	bindChk  *view.BindCheckedItem
	bindSel  *view.BindSelectItem
	bindFile *view.BindFilesItem
	handle   *headlessHandle

	parent   *domNode
	children []*domNode
}

func newAnchorNode() *domNode {
	return &domNode{kind: kindAnchor}
}

type headlessHandle struct {
	dom *TestDOM
	el  *domNode
}

func (h *headlessHandle) Focus() {
	if h == nil || h.dom == nil {
		return
	}
	h.dom.mu.Lock()
	h.dom.focused = h.el
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Blur() {
	if h == nil || h.dom == nil {
		return
	}
	h.dom.mu.Lock()
	if h.dom.focused == h.el {
		h.dom.focused = nil
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) ScrollIntoView(_ view.ScrollOpts) {}

func (h *headlessHandle) ShowModal() {
	if h == nil || h.dom == nil || h.el == nil {
		return
	}
	h.dom.mu.Lock()
	if h.el.bools == nil {
		h.el.bools = make(map[string]bool)
	}
	h.el.bools["open"] = true
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Close() {
	if h == nil || h.dom == nil || h.el == nil {
		return
	}
	h.dom.mu.Lock()
	delete(h.el.bools, "open")
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Select() {}

func (h *headlessHandle) BoundingRect() view.Rect { return view.Rect{} }

func (h *headlessHandle) IsConnected() bool {
	if h == nil || h.dom == nil || h.el == nil {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	for cur := h.el; cur != nil; cur = cur.parent {
		if cur == h.dom.root {
			return true
		}
	}
	return false
}

func (h *headlessHandle) RawJS() (any, bool) { return nil, false }

var _ view.DOMQueryHandle = (*headlessHandle)(nil)

func nodeHandle(d *TestDOM, n *domNode) view.ElementHandle {
	if n == nil {
		return nil
	}
	if n.handle != nil {
		return n.handle
	}
	return &headlessHandle{dom: d, el: n}
}

func (h *headlessHandle) AddClass(classes ...string) {
	if h == nil || h.dom == nil || h.el == nil || len(classes) == 0 {
		return
	}
	h.dom.mu.Lock()
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" && !slices.Contains(h.el.classes, c) {
				h.el.classes = append(h.el.classes, c)
			}
		}
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) RemoveClass(classes ...string) {
	if h == nil || h.dom == nil || h.el == nil || len(classes) == 0 {
		return
	}
	h.dom.mu.Lock()
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" {
				h.el.classes = slices.DeleteFunc(h.el.classes, func(x string) bool { return x == c })
			}
		}
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) ToggleClass(class string) {
	if h == nil || h.dom == nil || h.el == nil || class == "" {
		return
	}
	h.dom.mu.Lock()
	if slices.Contains(h.el.classes, class) {
		h.el.classes = slices.DeleteFunc(h.el.classes, func(x string) bool { return x == class })
	} else {
		h.el.classes = append(h.el.classes, class)
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) HasClass(class string) bool {
	if h == nil || h.dom == nil || h.el == nil || class == "" {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return slices.Contains(h.el.classes, class)
}

func (h *headlessHandle) GetAttr(name string) (string, bool) {
	if h == nil || h.dom == nil || h.el == nil || name == "" {
		return "", false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	if strings.EqualFold(name, "class") {
		if len(h.el.classes) == 0 {
			return "", false
		}
		return strings.Join(h.el.classes, " "), true
	}
	if k, ok := foldKey(h.el.attrs, name); ok {
		return h.el.attrs[k], true
	}
	if _, ok := foldKey(h.el.bools, name); ok {
		return "", true
	}
	return "", false
}

func (h *headlessHandle) SetAttr(name, value string) {
	if h == nil || h.dom == nil || h.el == nil || name == "" {
		return
	}
	h.dom.mu.Lock()
	if h.el.attrs == nil {
		h.el.attrs = make(map[string]string)
	}
	if strings.EqualFold(name, "class") {
		h.el.classes = nil
		for _, c := range strings.Fields(value) {
			if c != "" && !slices.Contains(h.el.classes, c) {
				h.el.classes = append(h.el.classes, c)
			}
		}
	} else {
		h.el.putAttr(name, value)
		if name == "value" {
			h.el.value = value
			h.el.hasValue = true
		}
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Dataset() map[string]string {
	if h == nil || h.dom == nil || h.el == nil {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return nodeDatasetLocked(h.el)
}

func nodeDatasetLocked(n *domNode) map[string]string {
	if n == nil || len(n.attrs) == 0 {
		return nil
	}
	var out map[string]string
	for k, v := range n.attrs {
		if strings.HasPrefix(k, "data-") {
			if out == nil {
				out = make(map[string]string, 4)
			}
			out[strings.TrimPrefix(k, "data-")] = v
		}
	}
	return out
}

func (h *headlessHandle) Closest(selector string) view.ElementHandle {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	for cur := h.el; cur != nil; cur = cur.parent {
		if cur.kind == kindElement && matchSelectorOrRole(cur, selector) {
			return nodeHandle(h.dom, cur)
		}
	}
	return nil
}

func (h *headlessHandle) Matches(selector string) bool {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return h.el.kind == kindElement && matchSelectorOrRole(h.el, selector)
}

func (h *headlessHandle) Find(selector string) view.ElementHandle {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	for _, c := range h.el.children {
		if found := findNodeDFS(c, func(n *domNode) bool {
			return n.kind == kindElement && matchSelectorOrRole(n, selector)
		}); found != nil {
			return nodeHandle(h.dom, found)
		}
	}
	return nil
}

func (h *headlessHandle) FindAll(selector string) []view.ElementHandle {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	var matches []*domNode
	for _, c := range h.el.children {
		collectNodesDFS(c, func(n *domNode) bool {
			return n.kind == kindElement && matchSelectorOrRole(n, selector)
		}, &matches)
	}
	if len(matches) == 0 {
		return nil
	}
	out := make([]view.ElementHandle, len(matches))
	for i, m := range matches {
		out[i] = nodeHandle(h.dom, m)
	}
	return out
}

type testkitEventTarget struct {
	dom *TestDOM
	el  *domNode
}

func (t testkitEventTarget) EventDataset() map[string]string {
	if t.dom == nil || t.el == nil {
		return nil
	}
	t.dom.mu.RLock()
	defer t.dom.mu.RUnlock()
	return nodeDatasetLocked(t.el)
}

var _ view.DatasetProvider = testkitEventTarget{}

func (h *headlessHandle) AddListener(event string, fn func(view.EventData), capture bool) func() {
	if h == nil || h.dom == nil || h.el == nil || event == "" || fn == nil {
		return func() {}
	}
	ev := strings.ToLower(event)
	id := h.dom.nextID.Add(1)
	hnd := view.EventHandler{
		Event:   ev,
		Capture: capture,
		Fn: func(d view.EventData) {
			fn(d)
		},
	}
	h.dom.mu.Lock()
	if h.el.events == nil {
		h.el.events = make(map[string][]view.EventHandler)
	}
	idx := len(h.el.events[ev])
	h.el.events[ev] = append(h.el.events[ev], hnd)
	if h.dom.removableListeners == nil {
		h.dom.removableListeners = make(map[uint64]removableListenerRef)
	}
	h.dom.removableListeners[id] = removableListenerRef{node: h.el, event: ev, fnIdx: idx}
	h.dom.mu.Unlock()
	return h.dom.makeListenerRemover(id)
}

func (h *headlessHandle) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	if h == nil || h.dom == nil || h.el == nil || event == "" || selector == "" || fn == nil {
		return func() {}
	}
	container := h.el
	dom := h.dom
	return h.AddListener(event, func(d view.EventData) {
		var target *domNode
		if tet, ok := d.RawVal.(testkitEventTarget); ok && tet.el != nil {
			target = tet.el
		} else {
			return
		}
		dom.mu.RLock()
		var matched *domNode
		for cur := target; cur != nil; cur = cur.parent {
			if cur.kind == kindElement && matchSelectorOrRole(cur, selector) {
				matched = cur
				break
			}
			if cur == container {
				break
			}
		}
		dom.mu.RUnlock()
		if matched != nil {
			fn(d, nodeHandle(dom, matched))
		}
	}, false)
}

type removableListenerRef struct {
	node  *domNode
	event string
	fnIdx int
}

func (d *TestDOM) makeListenerRemover(id uint64) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			ref, ok := d.removableListeners[id]
			if ok {
				delete(d.removableListeners, id)
				if ref.node != nil && ref.fnIdx >= 0 && ref.fnIdx < len(ref.node.events[ref.event]) {
					// Zero out Fn in-place so sibling indices remain valid.
					ref.node.events[ref.event][ref.fnIdx].Fn = nil
				}
			}
			d.mu.Unlock()
		})
	}
}

type suspenseCtxKey struct{}

type suspenseTracker struct {
	mu      sync.Mutex
	pending map[uint64]bool
	onReady func(hasPending bool)
}

func (s *suspenseTracker) setPending(id uint64, isPending bool) {
	s.mu.Lock()
	if s.pending == nil {
		s.pending = make(map[uint64]bool)
	}
	if isPending {
		s.pending[id] = true
	} else {
		delete(s.pending, id)
	}
	hasPending := len(s.pending) > 0
	cb := s.onReady
	s.mu.Unlock()
	if cb != nil {
		cb(hasPending)
	}
}

type globalEventEntry struct {
	id      uint64
	handler view.EventHandler
}

// TestDOM is a reactive headless DOM tree for testing GoWebFrameWerks UIs
// without a browser.
type TestDOM struct {
	t                  testing.TB
	env                *Env
	ctx                context.Context
	owner              *rx.Owner
	mu                 sync.RWMutex
	root               *domNode
	focused            *domNode
	title              string
	titleTmpl          string
	meta               map[string]string
	globalEvents       map[string][]globalEventEntry
	removableListeners map[uint64]removableListenerRef
	nextID             atomic.Uint64
}

func newTestDOM(t testing.TB, env *Env, ctx context.Context, owner *rx.Owner) *TestDOM {
	d := &TestDOM{
		t:     t,
		env:   env,
		ctx:   ctx,
		owner: owner,
		root:  &domNode{kind: kindRoot, events: make(map[string][]view.EventHandler)},
		meta:  make(map[string]string),
	}
	d.root.handle = &headlessHandle{dom: d, el: d.root}
	return d
}

func (d *TestDOM) delegateDocument(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	if d == nil || d.root == nil || d.root.handle == nil {
		return func() {}
	}
	return d.root.handle.AddDelegatedListener(event, selector, fn)
}

// QueryAllHandles returns ElementHandles for all elements matching selector,
// satisfying app.EnhanceRoot so app.Enhance can run in native Go tests.
func (d *TestDOM) QueryAllHandles(selector string) []view.ElementHandle {
	if d == nil || selector == "" {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var matches []*domNode
	collectNodesDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && matchSelectorOrRole(n, selector)
	}, &matches)
	if len(matches) == 0 {
		return nil
	}
	out := make([]view.ElementHandle, len(matches))
	for i, m := range matches {
		out[i] = nodeHandle(d, m)
	}
	return out
}

func (d *TestDOM) dispose() {
	if d == nil || d.owner == nil {
		return
	}
	d.owner.Dispose()
	d.clearChildren(d.root)
}

// Flush drains all pending reactive computations on this TestDOM's runtime.
func (d *TestDOM) Flush() {
	if d == nil {
		return
	}
	if d.env != nil {
		d.env.Flush()
		return
	}
	rx.Flush(d.ctx)
}

// Title returns the resolved document title from head.* directives.
func (d *TestDOM) Title() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.titleTmpl != "" && d.title != "" {
		return strings.ReplaceAll(d.titleTmpl, "%s", d.title)
	}
	return d.title
}

func (d *TestDOM) applyHeadDirective(hd view.HeadDirective, ctx context.Context) {
	switch hd.Kind {
	case "title":
		d.mu.Lock()
		d.title = hd.Value
		d.mu.Unlock()
	case "titleTemplate":
		d.mu.Lock()
		d.titleTmpl = hd.Value
		d.mu.Unlock()
	case "bindTitle":
		if hd.Eval != nil {
			rx.WatchSync(ctx, func(t *rx.Track) {
				v := hd.Eval(t)
				d.mu.Lock()
				d.title = v
				d.mu.Unlock()
			})
		}
	case "meta":
		d.mu.Lock()
		if d.meta == nil {
			d.meta = make(map[string]string)
		}
		d.meta[hd.Key] = hd.Value
		d.mu.Unlock()
	}
}

func (d *TestDOM) appendChild(parent, child *domNode) {
	if parent == nil || child == nil {
		return
	}
	d.mu.Lock()
	child.parent = parent
	parent.children = append(parent.children, child)
	d.mu.Unlock()
}

func (d *TestDOM) setChildren(parent *domNode, children []*domNode) {
	if parent == nil {
		return
	}
	d.mu.Lock()
	for _, old := range parent.children {
		old.parent = nil
	}
	parent.children = make([]*domNode, 0, len(children))
	for _, c := range children {
		if c != nil {
			c.parent = parent
			parent.children = append(parent.children, c)
		}
	}
	d.mu.Unlock()
}

func (d *TestDOM) commitStage(target, stage *domNode) {
	d.commitStageIf(target, stage, nil)
}

func (d *TestDOM) commitStageIf(target, stage *domNode, cond func() bool) bool {
	if target == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if cond != nil && !cond() {
		if stage != nil {
			for _, c := range stage.children {
				if c != nil {
					c.parent = nil
				}
			}
			stage.children = nil
		}
		return false
	}
	for _, old := range target.children {
		old.parent = nil
	}
	if stage == nil || len(stage.children) == 0 {
		target.children = nil
		return true
	}
	target.children = make([]*domNode, 0, len(stage.children))
	for _, c := range stage.children {
		if c != nil {
			c.parent = target
			target.children = append(target.children, c)
		}
	}
	stage.children = nil
	return true
}

func (d *TestDOM) appendStage(target, stage *domNode) {
	if target == nil || stage == nil {
		return
	}
	d.mu.Lock()
	for _, c := range stage.children {
		if c != nil {
			c.parent = target
			target.children = append(target.children, c)
		}
	}
	stage.children = nil
	d.mu.Unlock()
}

func (d *TestDOM) clearChildren(parent *domNode) {
	if parent == nil {
		return
	}
	d.mu.Lock()
	for _, old := range parent.children {
		old.parent = nil
	}
	parent.children = nil
	d.mu.Unlock()
}

func (d *TestDOM) removeNode(child *domNode) {
	if child == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p := child.parent
	if p == nil {
		return
	}
	for i, c := range p.children {
		if c == child {
			p.children = append(p.children[:i], p.children[i+1:]...)
			child.parent = nil
			return
		}
	}
}

func (d *TestDOM) mountNode(ctx context.Context, parent *domNode, node h.Node) {
	if node == nil {
		return
	}
	ctx = view.WithDocumentDelegator(ctx, d.delegateDocument)
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return

	case view.TextNode:
		d.appendChild(parent, &domNode{kind: kindText, text: n.Content})
	case *view.TextNode:
		if n != nil {
			d.appendChild(parent, &domNode{kind: kindText, text: n.Content})
		}

	case view.RawHTMLNode:
		for _, c := range parseHTMLFragment(n.HTML) {
			d.appendChild(parent, c)
		}
	case *view.RawHTMLNode:
		if n != nil {
			for _, c := range parseHTMLFragment(n.HTML) {
				d.appendChild(parent, c)
			}
		}

	case *view.BindTextNode:
		if n == nil {
			return
		}
		tn := &domNode{kind: kindText}
		d.appendChild(parent, tn)
		if n.Eval != nil {
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := n.Eval(t)
				d.mu.Lock()
				tn.text = val
				d.mu.Unlock()
			})
		}

	case *view.BindIntNode:
		if n == nil {
			return
		}
		tn := &domNode{kind: kindText}
		d.appendChild(parent, tn)
		if n.Eval != nil {
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := strconv.Itoa(n.Eval(t))
				d.mu.Lock()
				tn.text = val
				d.mu.Unlock()
			})
		}

	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				d.applyHeadDirective(hd, ctx)
				continue
			}
			if child, ok := item.(view.Node); ok {
				d.mountNode(ctx, parent, child)
			}
		}

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		d.mountElement(ctx, parent, n)

	case *view.CondNode:
		if n == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)

		parentOwner, _ := rx.OwnerFromContext(ctx)
		var (
			branchOwner *rx.Owner
			hasBranch   bool
			lastCond    bool
		)
		rx.WatchSync(ctx, func(t *rx.Track) {
			cond := false
			if n.When != nil {
				cond = n.When(t)
			}
			if hasBranch && cond == lastCond {
				return
			}
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			lastCond = cond
			hasBranch = true

			var childCtx context.Context
			if parentOwner != nil {
				branchOwner = parentOwner.NewChild()
				childCtx = rx.WithOwner(ctx, branchOwner)
			} else {
				childCtx, branchOwner = rx.NewRootContext(ctx)
			}
			stage := newAnchorNode()
			if cond && n.Then != nil {
				d.mountNode(childCtx, stage, n.Then(childCtx))
			} else if !cond && n.Otherwise != nil {
				d.mountNode(childCtx, stage, n.Otherwise(childCtx))
			}
			d.commitStage(anchor, stage)
		})

	case *view.SwitchNode:
		if n == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)

		parentOwner, _ := rx.OwnerFromContext(ctx)
		var (
			branchOwner *rx.Owner
			hasBranch   bool
			lastIdx     int
		)
		rx.WatchSync(ctx, func(t *rx.Track) {
			if n.Eval == nil {
				return
			}
			idx, renderFn := n.Eval(t)
			if hasBranch && idx == lastIdx {
				return
			}
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			lastIdx = idx
			hasBranch = true

			stage := newAnchorNode()
			if renderFn != nil {
				var childCtx context.Context
				if parentOwner != nil {
					branchOwner = parentOwner.NewChild()
					childCtx = rx.WithOwner(ctx, branchOwner)
				} else {
					childCtx, branchOwner = rx.NewRootContext(ctx)
				}
				d.mountNode(childCtx, stage, renderFn(childCtx))
			}
			d.commitStage(anchor, stage)
		})

	case *view.ForNode:
		if n == nil {
			return
		}
		d.mountFor(ctx, parent, n)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)
		awaitID := d.nextID.Add(1)
		tracker, _ := ctx.Value(suspenseCtxKey{}).(*suspenseTracker)
		owner, _ := rx.OwnerFromContext(ctx)
		if owner != nil && tracker != nil {
			owner.OnCleanup(func() {
				tracker.setPending(awaitID, false)
			})
		}

		var lastReady bool
		rx.WatchSync(ctx, func(t *rx.Track) {
			ready, err, resolved := n.Poll(ctx, t)
			if err != nil {
				if tracker != nil {
					tracker.setPending(awaitID, false)
				}
				if owner != nil {
					owner.ReportError(err)
				}
				return
			}
			if ready {
				if !lastReady {
					lastReady = true
					stage := newAnchorNode()
					d.mountNode(ctx, stage, resolved)
					d.commitStage(anchor, stage)
				}
				if tracker != nil {
					tracker.setPending(awaitID, false)
				}
				return
			}
			lastReady = false
			d.clearChildren(anchor)
			if tracker != nil {
				tracker.setPending(awaitID, true)
			}
		})

	case *view.SuspenseNode:
		if n == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)

		childHost := newAnchorNode()
		fallbackHost := newAnchorNode()

		if n.Fallback != nil {
			d.mountNode(ctx, fallbackHost, n.Fallback)
		}

		tracker := &suspenseTracker{}
		tracker.onReady = func(hasPending bool) {
			if hasPending {
				d.setChildren(anchor, []*domNode{fallbackHost})
			} else {
				d.setChildren(anchor, []*domNode{childHost})
			}
		}
		susCtx := context.WithValue(ctx, suspenseCtxKey{}, tracker)
		if n.Child != nil {
			d.mountNode(susCtx, childHost, n.Child(susCtx))
		}
		tracker.mu.Lock()
		hasPending := len(tracker.pending) > 0
		tracker.mu.Unlock()
		if hasPending {
			d.setChildren(anchor, []*domNode{fallbackHost})
		} else {
			d.setChildren(anchor, []*domNode{childHost})
		}

	case *view.ErrorBoundaryNode:
		if n == nil {
			return
		}
		d.mountErrorBoundary(ctx, parent, n)

	case *view.PortalNode:
		if n == nil {
			return
		}
		target := d.portalTarget(parent, n.TargetSelector)
		d.appendChild(parent, newAnchorNode())
		if n.Child != nil {
			stage := newAnchorNode()
			d.mountNode(ctx, stage, n.Child(ctx))
			d.appendStage(target, stage)
		}

	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		el := &domNode{
			kind: kindElement,
			tag:  "div",
			attrs: map[string]string{
				"id":                  n.ID,
				"data-fw-portal-slot": n.ID,
			},
		}
		d.appendChild(parent, el)
	}
}

func (d *TestDOM) mountErrorBoundary(ctx context.Context, parent *domNode, n *view.ErrorBoundaryNode) {
	anchor := newAnchorNode()
	d.appendChild(parent, anchor)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		ownerMu     sync.Mutex
		activeOwner *rx.Owner
		attemptSeq  atomic.Uint64
	)

	var mountChild func()
	showFallback := func(seq uint64, err error) {
		ownerMu.Lock()
		if attemptSeq.Load() != seq {
			ownerMu.Unlock()
			return
		}
		prev := activeOwner
		var fbCtx context.Context
		if parentOwner != nil {
			activeOwner = parentOwner.NewChild()
			fbCtx = rx.WithOwner(ctx, activeOwner)
		} else {
			fbCtx, activeOwner = rx.NewRootContext(ctx)
		}
		ownerMu.Unlock()

		if prev != nil {
			prev.Dispose()
		}

		// Stage the entire fallback subtree off-tree so concurrent TestDOM
		// readers never observe the fallback root before its children and
		// synchronous text bindings are populated.
		rx.Batch(fbCtx, func() {
			stage := newAnchorNode()
			if n.Fallback != nil {
				d.mountNode(fbCtx, stage, n.Fallback(err, func() {
					mountChild()
				}))
			}
			d.commitStageIf(anchor, stage, func() bool {
				return attemptSeq.Load() == seq
			})
		})
	}

	mountChild = func() {
		ownerMu.Lock()
		seq := attemptSeq.Add(1)
		prev := activeOwner
		var childCtx context.Context
		if parentOwner != nil {
			activeOwner = parentOwner.NewChild()
			childCtx = rx.WithOwner(ctx, activeOwner)
		} else {
			childCtx, activeOwner = rx.NewRootContext(ctx)
		}
		curOwner := activeOwner
		ownerMu.Unlock()

		if prev != nil {
			prev.Dispose()
		}

		var errHandled atomic.Bool
		curOwner.SetErrorHandler(func(err error) bool {
			if !errHandled.CompareAndSwap(false, true) {
				return true
			}
			showFallback(seq, err)
			return true
		})

		stage := newAnchorNode()
		var panicErr error
		rx.Batch(childCtx, func() {
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						panicErr = &app.PanicError{Value: rec}
					}
				}()
				if n.Child != nil {
					d.mountNode(childCtx, stage, n.Child(childCtx))
				}
			}()
			if panicErr != nil {
				if errHandled.CompareAndSwap(false, true) {
					showFallback(seq, panicErr)
				}
				return
			}
			if !errHandled.Load() {
				d.commitStageIf(anchor, stage, func() bool {
					return !errHandled.Load() && attemptSeq.Load() == seq
				})
			}
		})
	}

	mountChild()
}

type forRowState struct {
	key    string
	owner  *rx.Owner
	anchor *domNode
}

// forReconciler keeps the keyed row state shared by mountFor and hydrateFor so
// both reconcile reactive list updates identically to the real client: rows
// whose key is unchanged keep their owner and DOM nodes.
type forReconciler struct {
	d           *TestDOM
	ctx         context.Context
	parentOwner *rx.Owner
	n           *view.ForNode
	active      []*forRowState
}

func newForReconciler(d *TestDOM, ctx context.Context, n *view.ForNode) *forReconciler {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	return &forReconciler{d: d, ctx: ctx, parentOwner: parentOwner, n: n}
}

// reconcile diffs rows against the active rows, disposing rows that left,
// mounting rows that are new, and handing the ordered row anchors to commit.
// A key that appears more than once (duplicate keys, or distinct keys whose
// KeyString collides) is matched positionally; every previously active row
// that is not reused is disposed so no row owner is leaked.
func (fr *forReconciler) reconcile(rows []view.ForRow, commit func(children []*domNode)) {
	d, n := fr.d, fr.n

	oldByKey := make(map[string][]*forRowState, len(fr.active))
	for _, r := range fr.active {
		oldByKey[r.key] = append(oldByKey[r.key], r)
	}
	reused := make([]*forRowState, len(rows))
	kept := make(map[*forRowState]struct{}, len(rows))
	for i, row := range rows {
		queue := oldByKey[row.Key]
		if len(queue) == 0 {
			continue
		}
		reused[i] = queue[0]
		oldByKey[row.Key] = queue[1:]
		kept[reused[i]] = struct{}{}
	}

	// Dispose removed rows.
	for _, oldRow := range fr.active {
		if _, keep := kept[oldRow]; keep {
			continue
		}
		removeRow := func(row *forRowState) func() {
			return func() {
				row.owner.Dispose()
			}
		}(oldRow)
		if n.OnRowExit != nil {
			var firstEl *headlessHandle
			d.mu.RLock()
			for _, c := range oldRow.anchor.children {
				if c.kind == kindElement {
					firstEl = c.handle
					break
				}
			}
			d.mu.RUnlock()
			if !n.OnRowExit(oldRow.key, firstEl, removeRow) {
				removeRow()
			}
		} else {
			removeRow()
		}
	}

	if n.BeforeReorder != nil {
		n.BeforeReorder()
	}

	nextActive := make([]*forRowState, 0, len(rows))
	nextChildren := make([]*domNode, 0, len(rows))
	type mountedNew struct {
		key    string
		handle *headlessHandle
	}
	var newlyMounted []mountedNew

	for i, row := range rows {
		if existing := reused[i]; existing != nil {
			nextActive = append(nextActive, existing)
			nextChildren = append(nextChildren, existing.anchor)
			continue
		}

		var rowOwner *rx.Owner
		var rowCtx context.Context
		if fr.parentOwner != nil {
			rowOwner = fr.parentOwner.NewChild()
			rowCtx = rx.WithOwner(fr.ctx, rowOwner)
		} else {
			rowCtx, rowOwner = rx.NewRootContext(fr.ctx)
		}
		rowAnchor := newAnchorNode()
		if row.Render != nil {
			d.mountNode(rowCtx, rowAnchor, row.Render(rowCtx))
		}
		rs := &forRowState{
			key:    row.Key,
			owner:  rowOwner,
			anchor: rowAnchor,
		}
		nextActive = append(nextActive, rs)
		nextChildren = append(nextChildren, rowAnchor)

		if n.OnRowMount != nil {
			d.mu.RLock()
			for _, c := range rowAnchor.children {
				if c.kind == kindElement {
					newlyMounted = append(newlyMounted, mountedNew{key: row.Key, handle: c.handle})
					break
				}
			}
			d.mu.RUnlock()
		}
	}

	fr.active = nextActive
	commit(nextChildren)

	if n.AfterReorder != nil {
		n.AfterReorder()
	}
	for _, m := range newlyMounted {
		n.OnRowMount(m.key, m.handle)
	}
}

func (d *TestDOM) mountFor(ctx context.Context, parent *domNode, n *view.ForNode) {
	container := newAnchorNode()
	d.appendChild(parent, container)
	rec := newForReconciler(d, ctx, n)

	rx.WatchSync(ctx, func(t *rx.Track) {
		var rows []view.ForRow
		if n.Rows != nil {
			rows = n.Rows(t)
		}
		rec.reconcile(rows, func(children []*domNode) {
			d.setChildren(container, children)
		})
	})
}

func (d *TestDOM) mountElement(ctx context.Context, parent *domNode, el *view.ElementNode) {
	if isScriptOrStyleTag(el.Tag) && insideRawTextScript(parent) {
		return
	}
	node := &domNode{
		kind:    kindElement,
		tag:     strings.ToLower(el.Tag),
		attrs:   make(map[string]string),
		bools:   make(map[string]bool),
		cssVars: make(map[string]string),
		events:  make(map[string][]view.EventHandler),
	}
	node.handle = &headlessHandle{dom: d, el: node}

	var (
		staticStyles []view.StyleItem
		children     []view.Node
		refs         []view.RefBinding
		mountHooks   []view.MountHook
		unmountHooks []view.UnmountHook
	)

	addClass := func(cls string) {
		for _, c := range strings.Fields(cls) {
			if c != "" && !slices.Contains(node.classes, c) {
				node.classes = append(node.classes, c)
			}
		}
	}
	removeClass := func(cls string) {
		for _, c := range strings.Fields(cls) {
			node.classes = slices.DeleteFunc(node.classes, func(x string) bool { return x == c })
		}
	}

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if isBlockedHarnessAttr(it.Name) {
				continue
			}
			val := it.Value
			if kind := attrKindOf(it.Name); kind != attrKindPlain {
				var keep bool
				if val, keep = sanitizeAttrValue(kind, it.Name, val, it.BypassURLSanitize); !keep {
					continue
				}
			}
			if strings.EqualFold(it.Name, "class") {
				addClass(val)
				continue
			}
			if it.Bool {
				if it.Set {
					node.putBool(it.Name, true)
				}
				continue
			}
			if it.Set {
				node.putAttr(it.Name, val)
				if it.Name == "value" {
					node.value = val
					node.hasValue = true
				}
			}

		case view.DynamicAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			kind := attrKindOf(name)
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := eval(t)
				if kind != attrKindPlain {
					val, _ = sanitizeAttrValue(kind, name, val, false)
				}
				d.mu.Lock()
				if strings.EqualFold(name, "class") {
					node.classes = nil
					addClass(val)
				} else if val == "" {
					node.dropAttr(name)
				} else {
					node.putAttr(name, val)
					if name == "value" {
						node.value = val
						node.hasValue = true
					}
				}
				d.mu.Unlock()
			})

		case view.DynamicBoolAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := eval(t)
				d.mu.Lock()
				node.putBool(name, on)
				d.mu.Unlock()
			})

		case view.BindValueItem:
			cp := it
			node.bindVal = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					d.mu.Lock()
					node.value = v
					node.hasValue = true
					node.attrs["value"] = v
					d.mu.Unlock()
				})
			}

		case view.BindCheckedItem:
			cp := it
			node.bindChk = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					chk := cp.Read(t)
					d.mu.Lock()
					node.checked = chk
					if chk {
						node.bools["checked"] = true
					} else {
						delete(node.bools, "checked")
					}
					d.mu.Unlock()
				})
			}

		case view.BindSelectItem:
			cp := it
			node.bindSel = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					d.mu.Lock()
					node.value = v
					node.hasValue = true
					d.mu.Unlock()
				})
			}

		case view.BindFilesItem:
			cp := it
			node.bindFile = &cp

		case view.StyleItem:
			staticStyles = append(staticStyles, it)

		case view.DynamicStyleItem:
			if it.When != nil && it.ClassName != "" {
				cls := it.ClassName
				when := it.When
				rx.WatchSync(ctx, func(t *rx.Track) {
					on := when(t)
					d.mu.Lock()
					if on {
						addClass(cls)
					} else {
						removeClass(cls)
					}
					d.mu.Unlock()
				})
			}

		case view.DynamicCSSVarItem:
			if it.Eval != nil && it.VarName != "" {
				name := it.VarName
				eval := it.Eval
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := eval(t)
					d.mu.Lock()
					node.cssVars[name] = v
					d.mu.Unlock()
				})
			}

		case view.ExternalClassItem:
			if it.ClassName != "" {
				addClass(it.ClassName)
			}

		case view.EventHandler:
			ev := strings.ToLower(it.Event)
			node.events[ev] = append(node.events[ev], d.bindEventHandler(ctx, it))

		case view.RefBinding:
			refs = append(refs, it)

		case view.MountHook:
			mountHooks = append(mountHooks, it)

		case view.UnmountHook:
			unmountHooks = append(unmountHooks, it)

		case view.HeadDirective:
			d.applyHeadDirective(it, ctx)

		case view.GlobalEventHandler:
			d.attachGlobalEvent(ctx, it)

		case view.Node:
			children = append(children, it)
		}
	}

	if len(staticStyles) > 0 {
		if cls, _ := css.MergeSheets(staticStyles...); cls != "" {
			d.mu.Lock()
			if !slices.Contains(node.classes, cls) {
				node.classes = append([]string{cls}, node.classes...)
			}
			d.mu.Unlock()
		}
	}

	d.appendChild(parent, node)

	for _, child := range children {
		d.mountNode(ctx, node, child)
	}

	owner, _ := rx.OwnerFromContext(ctx)
	for _, ref := range refs {
		if ref.Bind != nil {
			rb := ref
			rb.Bind(node.handle)
			if owner != nil {
				owner.OnCleanup(func() {
					rb.Bind(nil)
				})
			}
		}
	}
	for _, uh := range unmountHooks {
		if uh.Fn != nil && owner != nil {
			fn := uh.Fn
			owner.OnCleanup(func() {
				defer func() {
					if rec := recover(); rec != nil {
						owner.ReportError(&app.PanicError{Value: rec})
					}
				}()
				fn(node.handle)
			})
		}
	}
	for _, mh := range mountHooks {
		if mh.Fn != nil {
			fn := mh.Fn
			rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
				fn(effCtx, node.handle)
			})
		}
	}
}

func (d *TestDOM) findByID(id string) *domNode {
	return d.findByIDFrom(nil, id)
}

// portalTarget resolves an h.Portal selector the way the client does
// (app/dom_fast_wasm.go mountPortal): the first element matching the selector,
// searched in the mounted tree and then the tree parent belongs to. "body" and
// a missing target fall back to the root, the testkit stand-in for body.
func (d *TestDOM) portalTarget(parent *domNode, selector string) *domNode {
	if selector == "" || selector == "body" {
		return d.root
	}
	d.requireSupportedPortalSelector(selector)
	if found := d.findSelectorFrom(parent, selector); found != nil {
		return found
	}
	d.t.Logf("testkit: h.Portal target %q not found; rendering into body", selector)
	return d.root
}

// requireSupportedPortalSelector fails the test when a portal selector uses
// syntax the testkit matcher cannot evaluate. Such a selector would match
// nothing and the portal would render into the root without any signal.
func (d *TestDOM) requireSupportedPortalSelector(selector string) {
	if supportedSelector(selector) {
		return
	}
	d.t.Errorf("testkit: h.Portal target %q uses a selector testkit cannot resolve; supported are tags, *, #id, .class, [attr], [attr=value], compounds of these, and descendant or child combinators", selector)
}

// findSelectorFrom returns the first element matching selector, searching d's
// tree and then the tree that parent belongs to, like findByIDFrom.
func (d *TestDOM) findSelectorFrom(parent *domNode, selector string) *domNode {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if found := findSelectorNode(d.root, selector); found != nil {
		return found
	}
	if parent == nil {
		return nil
	}
	root := parent
	for root.parent != nil {
		root = root.parent
	}
	if root == d.root {
		return nil
	}
	return findSelectorNode(root, selector)
}

// findSelectorNode returns the first element in document order under root
// matching a CSS selector understood by matchSelectorOrRole.
func findSelectorNode(root *domNode, selector string) *domNode {
	return findNodeDFS(root, func(n *domNode) bool {
		return n.kind == kindElement && matchSelectorOrRole(n, selector)
	})
}

func (d *TestDOM) findByIDFrom(parent *domNode, id string) *domNode {
	if id == "" {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if found := findNodeDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["id"] == id
	}); found != nil {
		return found
	}
	if parent == nil {
		return nil
	}
	root := parent
	for root.parent != nil {
		root = root.parent
	}
	if root == d.root {
		return nil
	}
	return findNodeDFS(root, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["id"] == id
	})
}

func findNodeDFS(n *domNode, pred func(*domNode) bool) *domNode {
	if n == nil {
		return nil
	}
	if pred(n) {
		return n
	}
	for _, c := range n.children {
		if found := findNodeDFS(c, pred); found != nil {
			return found
		}
	}
	return nil
}

func collectNodesDFS(n *domNode, pred func(*domNode) bool, out *[]*domNode) {
	if n == nil {
		return
	}
	if pred(n) {
		*out = append(*out, n)
	}
	for _, c := range n.children {
		collectNodesDFS(c, pred, out)
	}
}

func nodeText(n *domNode) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	writeNodeText(n, &b)
	return b.String()
}

func writeNodeText(n *domNode, b *strings.Builder) {
	if n == nil {
		return
	}
	switch n.kind {
	case kindText:
		b.WriteString(n.text)
	case kindElement, kindRoot, kindAnchor:
		for _, c := range n.children {
			writeNodeText(c, b)
		}
	}
}

func isVoidHTMLTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

// writeNodeHTMLRaw serialises n. Text under script and style is written raw,
// like app/ssr.go writeSafeRAWTEXT, so HTML() matches the server bytes; rawTag
// is the enclosing RAWTEXT element tag ("script" or "style"), or "" outside one.
func writeNodeHTMLRaw(n *domNode, b *strings.Builder, rawTag string) {
	if n == nil {
		return
	}
	switch n.kind {
	case kindText:
		if rawTag != "" {
			writeRawTextBody(b, n.text, rawTag)
			return
		}
		b.WriteString(html.EscapeString(n.text))
	case kindComment:
		b.WriteString("<!--")
		b.WriteString(n.text)
		b.WriteString("-->")
	case kindRoot, kindAnchor:
		for _, c := range n.children {
			writeNodeHTMLRaw(c, b, rawTag)
		}
	case kindElement:
		b.WriteByte('<')
		b.WriteString(n.tag)
		if len(n.classes) > 0 {
			b.WriteString(` class="`)
			b.WriteString(html.EscapeString(strings.Join(n.classes, " ")))
			b.WriteByte('"')
		}
		if len(n.attrs) > 0 {
			keys := make([]string, 0, len(n.attrs))
			for k := range n.attrs {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				b.WriteByte(' ')
				b.WriteString(k)
				b.WriteString(`="`)
				b.WriteString(html.EscapeString(n.attrs[k]))
				b.WriteByte('"')
			}
		}
		if len(n.bools) > 0 {
			keys := make([]string, 0, len(n.bools))
			for k, on := range n.bools {
				if on {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			for _, k := range keys {
				b.WriteByte(' ')
				b.WriteString(k)
			}
		}
		b.WriteByte('>')
		if isVoidHTMLTag(n.tag) {
			return
		}
		childRaw := ""
		if n.tag == "script" || n.tag == "style" {
			childRaw = n.tag
		}
		for _, c := range n.children {
			writeNodeHTMLRaw(c, b, childRaw)
		}
		if n.tag == "textarea" && n.hasValue && len(n.children) == 0 {
			b.WriteString(html.EscapeString(n.value))
		}
		b.WriteString("</")
		b.WriteString(n.tag)
		b.WriteByte('>')
	}
}

// writeRawTextBody writes script/style text without entity escaping, turning a
// "</tag" breakout into "<\/tag" exactly as app/ssr.go writeSafeRAWTEXT does.
func writeRawTextBody(b *strings.Builder, s, tag string) {
	start := 0
	for i := 0; i+2+len(tag) <= len(s); i++ {
		if s[i] == '<' && s[i+1] == '/' && strings.EqualFold(s[i+2:i+2+len(tag)], tag) {
			b.WriteString(s[start : i+1])
			b.WriteByte('\\')
			start = i + 1
			i += 1 + len(tag)
		}
	}
	b.WriteString(s[start:])
}

// HTML returns the serialized inner HTML of the mounted headless DOM.
func (d *TestDOM) HTML() string {
	if d == nil {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var b strings.Builder
	writeNodeHTMLRaw(d.root, &b, "")
	return b.String()
}

// Text returns the concatenated text content of the mounted headless DOM.
func (d *TestDOM) Text() string {
	if d == nil {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return nodeText(d.root)
}

func implicitRole(n *domNode) string {
	if n == nil || n.kind != kindElement {
		return ""
	}
	if r, ok := n.attrs["role"]; ok && r != "" {
		return r
	}
	switch n.tag {
	case "button":
		return "button"
	case "a":
		if _, hasHref := n.attrs["href"]; hasHref {
			return "link"
		}
	case "input":
		typ := strings.ToLower(n.attrs["type"])
		switch typ {
		case "", "text", "email", "password", "search", "tel", "url":
			return "textbox"
		case "checkbox":
			return "checkbox"
		case "radio":
			return "radio"
		case "number":
			return "spinbutton"
		case "range":
			return "slider"
		case "submit", "button", "reset":
			return "button"
		}
	case "textarea":
		return "textbox"
	case "select":
		return "combobox"
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return "heading"
	case "main":
		return "main"
	case "nav":
		return "navigation"
	case "dialog":
		return "dialog"
	case "ul", "ol":
		return "list"
	case "li":
		return "listitem"
	case "form":
		return "form"
	case "img":
		return "img"
	}
	return ""
}

func accessibleNameLocked(root, n *domNode) string {
	if n == nil {
		return ""
	}
	if lbl := strings.TrimSpace(n.attrs["aria-label"]); lbl != "" {
		return lbl
	}
	if id := n.attrs["id"]; id != "" && root != nil {
		lblNode := findNodeDFS(root, func(cand *domNode) bool {
			return cand.kind == kindElement && cand.tag == "label" && cand.attrs["for"] == id
		})
		if lblNode != nil {
			return strings.TrimSpace(nodeText(lblNode))
		}
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "label" {
			return strings.TrimSpace(nodeText(p))
		}
	}
	if n.tag == "img" {
		return strings.TrimSpace(n.attrs["alt"])
	}
	return strings.TrimSpace(nodeText(n))
}

// ByRole finds the first element matching the ARIA or semantic HTML role and
// optional accessible name.
func (d *TestDOM) ByRole(role string, name ...string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "role " + role}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	wantName := ""
	hasName := len(name) > 0 && name[0] != ""
	if hasName {
		wantName = name[0]
	}

	found := findNodeDFS(d.root, func(n *domNode) bool {
		if n.kind != kindElement || implicitRole(n) != role {
			return false
		}
		if !hasName {
			return true
		}
		return accessibleNameLocked(d.root, n) == wantName
	})

	desc := fmt.Sprintf("role=%q", role)
	if hasName {
		desc = fmt.Sprintf("role=%q name=%q", role, wantName)
	}
	return &TestEl{t: d.t, dom: d, node: found, desc: desc}
}

// ByTestID finds the first element with data-testid equal to id.
func (d *TestDOM) ByTestID(id string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "testid " + id}
	}
	d.mu.RLock()
	found := findNodeDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["data-testid"] == id
	})
	d.mu.RUnlock()
	return &TestEl{t: d.t, dom: d, node: found, desc: fmt.Sprintf("data-testid=%q", id)}
}

// ByLabel finds the form control associated with label via <label for="id">,
// wrapped <label><input></label>, or aria-label.
func (d *TestDOM) ByLabel(label string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "label " + label}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	var found *domNode
	// 1. <label for="id"> or wrapped <label>
	lblNode := findNodeDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && n.tag == "label" && strings.TrimSpace(nodeText(n)) == label
	})
	if lblNode != nil {
		if forID := lblNode.attrs["for"]; forID != "" {
			found = findNodeDFS(d.root, func(n *domNode) bool {
				return n.kind == kindElement && n.attrs["id"] == forID
			})
		}
		if found == nil {
			found = findNodeDFS(lblNode, func(n *domNode) bool {
				return n.kind == kindElement && (n.tag == "input" || n.tag == "textarea" || n.tag == "select" || n.tag == "button")
			})
		}
	}
	// 2. aria-label fallback
	if found == nil {
		found = findNodeDFS(d.root, func(n *domNode) bool {
			return n.kind == kindElement && strings.TrimSpace(n.attrs["aria-label"]) == label
		})
	}
	return &TestEl{t: d.t, dom: d, node: found, desc: fmt.Sprintf("label=%q", label)}
}

// ByText finds the most specific element whose trimmed text equals text
// (falling back to substring match if no exact match exists).
func (d *TestDOM) ByText(text string) *TestEl {
	d.t.Helper()
	if d == nil {
		return &TestEl{desc: "text " + text}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	var exact, partial []*domNode
	collectNodesDFS(d.root, func(n *domNode) bool {
		if n.kind != kindElement {
			return false
		}
		trimmed := strings.TrimSpace(nodeText(n))
		if trimmed == text {
			exact = append(exact, n)
			return false
		}
		if strings.Contains(trimmed, text) {
			partial = append(partial, n)
		}
		return false
	}, &[]*domNode{})

	var found *domNode
	if len(exact) > 0 {
		// Deepest match (last in pre-order DFS among equal-text ancestors).
		found = exact[len(exact)-1]
	} else if len(partial) > 0 {
		found = partial[len(partial)-1]
	}
	return &TestEl{t: d.t, dom: d, node: found, desc: fmt.Sprintf("text=%q", text)}
}

// QueryAll returns all elements matching a simple selector (#id, .class,
// [attr], [attr=val], tag) or ARIA/semantic role.
func (d *TestDOM) QueryAll(selectorOrRole string) []*TestEl {
	d.t.Helper()
	if d == nil || selectorOrRole == "" {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	var matches []*domNode
	collectNodesDFS(d.root, func(n *domNode) bool {
		if n.kind != kindElement {
			return false
		}
		return matchSelectorOrRole(n, selectorOrRole)
	}, &matches)

	out := make([]*TestEl, len(matches))
	for i, m := range matches {
		out[i] = &TestEl{t: d.t, dom: d, node: m, desc: selectorOrRole}
	}
	return out
}

func matchSelectorOrRole(n *domNode, q string) bool {
	q = strings.TrimSpace(q)
	if q == "" {
		return false
	}
	if strings.ContainsRune(q, ',') {
		for _, part := range strings.Split(q, ",") {
			if matchComplexCSS(n, strings.TrimSpace(part)) {
				return true
			}
		}
		return false
	}
	return matchComplexCSS(n, q)
}

func matchSimpleCSS(n *domNode, q string) bool {
	if q == "" {
		return false
	}
	// Fast path for single-token selectors (no compound combinators).
	i := 0
	matchedAny := false
	for i < len(q) {
		switch q[i] {
		case '#':
			i++
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '#' && q[i] != '[' {
				i++
			}
			id := q[start:i]
			if id == "" || n.attrs["id"] != id {
				return false
			}
			matchedAny = true
		case '.':
			i++
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '#' && q[i] != '[' {
				i++
			}
			cls := q[start:i]
			if cls == "" || !slices.Contains(n.classes, cls) {
				return false
			}
			matchedAny = true
		case '[':
			end := strings.IndexByte(q[i:], ']')
			if end < 0 {
				return false
			}
			inner := q[i+1 : i+end]
			i += end + 1
			if k, v, ok := strings.Cut(inner, "="); ok {
				k = strings.TrimSpace(k)
				v = strings.Trim(strings.TrimSpace(v), `"'`)
				if n.attrs[k] != v {
					return false
				}
			} else {
				k = strings.TrimSpace(inner)
				if _, ok := n.attrs[k]; !ok && !n.bools[k] {
					return false
				}
			}
			matchedAny = true
		default:
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '#' && q[i] != '[' {
				i++
			}
			tok := q[start:i]
			if tok == "" {
				return false
			}
			if tok == "*" {
				matchedAny = true
				continue
			}
			if n.tag != strings.ToLower(tok) && implicitRole(n) != tok {
				return false
			}
			matchedAny = true
		}
	}
	return matchedAny
}

// TestEl wraps a queried headless DOM element for assertions and interactions.
type TestEl struct {
	t    testing.TB
	dom  *TestDOM
	node *domNode
	desc string
}

func (e *TestEl) mustExist(op string) {
	e.t.Helper()
	if e == nil || e.node == nil {
		if e != nil && e.t != nil {
			e.t.Fatalf("testkit: %s on missing element (%s)", op, e.desc)
		}
	}
}

// Exists reports whether the queried element was found in the DOM.
func (e *TestEl) Exists() bool {
	return e != nil && e.node != nil
}

// Text returns the element's text content.
func (e *TestEl) Text() string {
	if !e.Exists() {
		return ""
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	return nodeText(e.node)
}

// Attr returns the named attribute value and whether it is present.
func (e *TestEl) Attr(name string) (string, bool) {
	if !e.Exists() {
		return "", false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	if strings.EqualFold(name, "class") {
		if len(e.node.classes) == 0 {
			return "", false
		}
		return strings.Join(e.node.classes, " "), true
	}
	if k, ok := foldKey(e.node.attrs, name); ok {
		return e.node.attrs[k], true
	}
	if k, ok := foldKey(e.node.bools, name); ok && e.node.bools[k] {
		return "", true
	}
	return "", false
}

// HasClass reports whether the element has CSS class cls.
func (e *TestEl) HasClass(cls string) bool {
	if !e.Exists() {
		return false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	return slices.Contains(e.node.classes, cls)
}

// Value returns the current value of an input, textarea, or select element.
func (e *TestEl) Value() string {
	if !e.Exists() {
		return ""
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	if e.node.hasValue {
		return e.node.value
	}
	return e.node.attrs["value"]
}

// Checked returns the current checked state of a checkbox or radio input.
func (e *TestEl) Checked() bool {
	if !e.Exists() {
		return false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	return e.node.checked || e.node.bools["checked"]
}

// CSSVar returns the value of a bound CSS custom property (e.g. "--bar-w")
// on the element and whether it is present.
func (e *TestEl) CSSVar(name string) (string, bool) {
	if !e.Exists() {
		return "", false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	v, ok := e.node.cssVars[name]
	return v, ok
}

func isNonBubblingEvent(name string) bool {
	switch name {
	case "mouseenter", "mouseleave", "pointerenter", "pointerleave",
		"focus", "blur",
		"close", "cancel", "invalid", "scroll", "scrollend", "resize", "selectionchange",
		"load", "error", "abort", "loadstart", "loadend", "progress",
		"toggle", "beforetoggle",
		"play", "pause", "ended", "playing", "waiting", "seeking", "seeked",
		"timeupdate", "durationchange", "loadedmetadata", "loadeddata",
		"canplay", "canplaythrough", "ratechange", "volumechange",
		"stalled", "suspend", "emptied":
		return true
	default:
		return false
	}
}

func mouseButtonsMask(button int) int {
	switch button {
	case h.MouseButtonPrimary:
		return h.MouseButtonsPrimary
	case h.MouseButtonAuxiliary:
		return h.MouseButtonsAuxiliary
	case h.MouseButtonSecondary:
		return h.MouseButtonsSecondary
	case h.MouseButtonBack:
		return h.MouseButtonsBack
	case h.MouseButtonForward:
		return h.MouseButtonsForward
	default:
		return 0
	}
}

func (e *TestEl) dispatchEvent(name string, data view.EventData) (prevented bool) {
	name = strings.ToLower(name)
	if data.Type == "" {
		data.Type = name
	}

	var stopped bool
	data.PreventFn = func() {
		prevented = true
		data.DefaultPrevented = true
	}
	data.StopFn = func() {
		stopped = true
	}

	e.dom.mu.RLock()
	var chain []*domNode
	for cur := e.node; cur != nil; cur = cur.parent {
		if cur.kind == kindElement {
			chain = append(chain, cur)
		}
	}
	e.dom.mu.RUnlock()

	if len(chain) == 0 {
		return false
	}
	if data.RawVal == nil {
		data.RawVal = testkitEventTarget{dom: e.dom, el: chain[0]}
	}

	invokeNode := func(target *domNode, captureOnly, bubbleOnly bool) {
		e.dom.mu.RLock()
		handlers := append([]view.EventHandler(nil), target.events[name]...)
		e.dom.mu.RUnlock()

		for _, hnd := range handlers {
			if captureOnly && !hnd.Capture {
				continue
			}
			if bubbleOnly && hnd.Capture {
				continue
			}
			if hnd.Fn == nil {
				continue // the client attaches nothing for a handler without a function
			}
			if hnd.Prevent {
				prevented = true
				data.DefaultPrevented = true
			}
			if hnd.Stop {
				stopped = true
			}
			if hnd.Fn != nil {
				hnd.Fn(data)
			}
		}
	}

	// Capture phase: ancestors from root down to target's parent.
	for i := len(chain) - 1; i >= 1 && !stopped; i-- {
		invokeNode(chain[i], true, false)
	}

	// Target phase: all handlers attached directly to the target element.
	if !stopped {
		invokeNode(chain[0], false, false)
	}

	// Bubble phase: ancestors from target's parent up to root (only for bubbling events).
	if !stopped && !isNonBubblingEvent(name) {
		for i := 1; i < len(chain) && !stopped; i++ {
			invokeNode(chain[i], false, true)
		}
		if !stopped && e.dom.root != nil {
			invokeNode(e.dom.root, false, true)
		}
	}

	return prevented
}

// DispatchEvent dispatches an arbitrary DOM event on the element with the
// provided snapshot data, flushes reactive updates, and reports whether
// PreventDefault was invoked.
func (e *TestEl) DispatchEvent(name string, data view.EventData) bool {
	e.t.Helper()
	e.mustExist("DispatchEvent")

	prevented := e.dispatchEvent(name, data)
	e.dom.Flush()
	return prevented
}

// Click dispatches a click event on the element and flushes reactive updates.
// It follows the browser's activation behaviour: a checkbox or radio changes
// state before the handlers run (reverted if the click is prevented), a click
// inside an enabled <label> activates its control, and a click that activates a
// submit button submits the owning form when validation passes.
func (e *TestEl) Click() {
	e.t.Helper()
	e.mustExist("Click")

	e.dom.mu.RLock()
	kind := checkableKind(e.node)
	disabled := disabledLocked(e.node)
	chkBind := e.node.bindChk
	submitter := submitButtonOf(e.node)
	var form, labelCtrl *domNode
	if submitter != nil && !disabledLocked(submitter) {
		form = e.dom.ownerFormLocked(submitter)
	}
	labelCtrl = e.dom.labelTargetLocked(e.node)
	e.dom.mu.RUnlock()

	if disabled {
		return
	}

	var (
		restore func()
		changed bool
	)
	if kind != "" {
		e.dom.mu.Lock()
		restore, changed = e.dom.preActivateLocked(e.node, kind)
		e.dom.mu.Unlock()
	}
	var checkedNow bool
	if kind != "" {
		e.dom.mu.RLock()
		checkedNow = isCheckedLocked(e.node)
		e.dom.mu.RUnlock()
	}

	prevented := e.dispatchEvent("click", view.EventData{
		Type:    "click",
		Button:  h.MouseButtonPrimary,
		Detail:  1,
		Checked: checkedNow,
	})

	if kind != "" {
		if prevented {
			restore()
		} else if changed {
			if chkBind != nil && chkBind.Write != nil {
				chkBind.Write(checkedNow)
			}
			e.dispatchEvent("change", view.EventData{Checked: checkedNow})
		}
	}

	if labelCtrl != nil && !prevented {
		(&TestEl{t: e.t, dom: e.dom, node: labelCtrl, desc: "label control"}).Click()
	}

	if form != nil && !prevented {
		e.dom.submitForm(form, submitter)
	}

	e.dom.Flush()
}

// RightClick dispatches a bubbling contextmenu event with Button=2 and Buttons=2,
// flushes reactive updates, and reports whether the default context menu was prevented.
func (e *TestEl) RightClick() bool {
	e.t.Helper()
	e.mustExist("RightClick")

	prevented := e.dispatchEvent("contextmenu", view.EventData{
		Type:    "contextmenu",
		Button:  h.MouseButtonSecondary,
		Buttons: h.MouseButtonsSecondary,
	})
	e.dom.Flush()
	return prevented
}

// RightClickAt dispatches a bubbling contextmenu event at the specified viewport
// coordinates with Button=2 and Buttons=2, flushes reactive updates, and reports
// whether the default context menu was prevented.
func (e *TestEl) RightClickAt(clientX, clientY float64) bool {
	e.t.Helper()
	e.mustExist("RightClickAt")

	prevented := e.dispatchEvent("contextmenu", view.EventData{
		Type:    "contextmenu",
		Button:  h.MouseButtonSecondary,
		Buttons: h.MouseButtonsSecondary,
		ClientX: clientX,
		ClientY: clientY,
		PageX:   clientX,
		PageY:   clientY,
		OffsetX: clientX,
		OffsetY: clientY,
		ScreenX: clientX,
		ScreenY: clientY,
	})
	e.dom.Flush()
	return prevented
}

// DblClick dispatches a bubbling dblclick event with Detail=2, flushes reactive
// updates, and reports whether PreventDefault was invoked.
func (e *TestEl) DblClick() bool {
	e.t.Helper()
	e.mustExist("DblClick")

	prevented := e.dispatchEvent("dblclick", view.EventData{
		Type:   "dblclick",
		Button: h.MouseButtonPrimary,
		Detail: 2,
	})
	e.dom.Flush()
	return prevented
}

// MiddleClick dispatches a bubbling auxclick event with Button=1 (auxiliary/middle
// button), flushes reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MiddleClick() bool {
	e.t.Helper()
	e.mustExist("MiddleClick")

	prevented := e.dispatchEvent("auxclick", view.EventData{
		Type:    "auxclick",
		Button:  h.MouseButtonAuxiliary,
		Buttons: h.MouseButtonsAuxiliary,
		Detail:  1,
	})
	e.dom.Flush()
	return prevented
}

// MouseDown dispatches a bubbling mousedown event for the given W3C button index,
// flushes reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseDown(button int) bool {
	e.t.Helper()
	e.mustExist("MouseDown")

	prevented := e.dispatchEvent("mousedown", view.EventData{
		Type:    "mousedown",
		Button:  button,
		Buttons: mouseButtonsMask(button),
		Detail:  1,
	})
	e.dom.Flush()
	return prevented
}

// MouseUp dispatches a bubbling mouseup event for the given W3C button index,
// flushes reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseUp(button int) bool {
	e.t.Helper()
	e.mustExist("MouseUp")

	prevented := e.dispatchEvent("mouseup", view.EventData{
		Type:   "mouseup",
		Button: button,
		Detail: 1,
	})
	e.dom.Flush()
	return prevented
}

// MouseMove dispatches a bubbling mousemove event at (x, y), flushes reactive
// updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseMove(x, y float64) bool {
	e.t.Helper()
	e.mustExist("MouseMove")

	prevented := e.dispatchEvent("mousemove", view.EventData{
		Type:    "mousemove",
		ClientX: x,
		ClientY: y,
		PageX:   x,
		PageY:   y,
		OffsetX: x,
		OffsetY: y,
		ScreenX: x,
		ScreenY: y,
	})
	e.dom.Flush()
	return prevented
}

// MouseEnter dispatches a non-bubbling mouseenter event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseEnter() bool {
	e.t.Helper()
	e.mustExist("MouseEnter")

	prevented := e.dispatchEvent("mouseenter", view.EventData{Type: "mouseenter"})
	e.dom.Flush()
	return prevented
}

// MouseLeave dispatches a non-bubbling mouseleave event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseLeave() bool {
	e.t.Helper()
	e.mustExist("MouseLeave")

	prevented := e.dispatchEvent("mouseleave", view.EventData{Type: "mouseleave"})
	e.dom.Flush()
	return prevented
}

// MouseOver dispatches a bubbling mouseover event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseOver() bool {
	e.t.Helper()
	e.mustExist("MouseOver")

	prevented := e.dispatchEvent("mouseover", view.EventData{Type: "mouseover"})
	e.dom.Flush()
	return prevented
}

// MouseOut dispatches a bubbling mouseout event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseOut() bool {
	e.t.Helper()
	e.mustExist("MouseOut")

	prevented := e.dispatchEvent("mouseout", view.EventData{Type: "mouseout"})
	e.dom.Flush()
	return prevented
}

// Input updates the element's value, invokes BindValueItem.Write if present,
// dispatches an input event, and flushes reactive updates.
func (e *TestEl) Input(val string) {
	e.t.Helper()
	e.mustExist("Input")

	e.dom.mu.Lock()
	e.node.value = val
	e.node.hasValue = true
	e.node.attrs["value"] = val
	bv := e.node.bindVal
	e.dom.mu.Unlock()

	if bv != nil && bv.Write != nil {
		bv.Write(val)
	}
	e.dispatchEvent("input", view.EventData{Value: val})
	e.dom.Flush()
}

// Change updates the element's value, invokes BindValueItem/BindSelectItem
// Write if present, dispatches a change event, and flushes reactive updates.
func (e *TestEl) Change(val string) {
	e.t.Helper()
	e.mustExist("Change")

	e.dom.mu.Lock()
	e.node.value = val
	e.node.hasValue = true
	e.node.attrs["value"] = val
	bv := e.node.bindVal
	bs := e.node.bindSel
	e.dom.mu.Unlock()

	if bv != nil && bv.Write != nil {
		bv.Write(val)
	}
	if bs != nil && bs.Write != nil {
		bs.Write(val)
	}
	e.dispatchEvent("change", view.EventData{Value: val})
	e.dom.Flush()
}

// Check sets the checkbox/radio checked state, invokes BindCheckedItem.Write,
// dispatches a change event, and flushes reactive updates.
func (e *TestEl) Check(checked bool) {
	e.t.Helper()
	e.mustExist("Check")

	e.dom.mu.Lock()
	e.node.checked = checked
	if checked {
		e.node.bools["checked"] = true
	} else {
		delete(e.node.bools, "checked")
	}
	bc := e.node.bindChk
	e.dom.mu.Unlock()

	if bc != nil && bc.Write != nil {
		bc.Write(checked)
	}
	e.dispatchEvent("change", view.EventData{Checked: checked})
	e.dom.Flush()
}

// Submit dispatches a submit event on the element (or its enclosing form) and
// flushes reactive updates.
func (e *TestEl) Submit() {
	e.t.Helper()
	e.mustExist("Submit")

	var form *domNode
	e.dom.mu.RLock()
	for p := e.node; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "form" {
			form = p
			break
		}
	}
	e.dom.mu.RUnlock()

	target := e
	if form != nil {
		target = &TestEl{t: e.t, dom: e.dom, node: form, desc: "form"}
	}
	target.dispatchEvent("submit", view.EventData{})
	e.dom.Flush()
}

// KeyDown dispatches a keydown event with key and flushes reactive updates.
func (e *TestEl) KeyDown(key string) {
	e.t.Helper()
	e.mustExist("KeyDown")

	e.dispatchEvent("keydown", view.EventData{Key: key})
	e.dom.Flush()
}

func (d *TestDOM) attachGlobalEvent(ctx context.Context, gh view.GlobalEventHandler) {
	if gh.Handler.Event == "" || gh.Handler.Fn == nil {
		return
	}
	key := gh.Target + ":" + strings.ToLower(gh.Handler.Event)
	id := d.nextID.Add(1)
	d.mu.Lock()
	if d.globalEvents == nil {
		d.globalEvents = make(map[string][]globalEventEntry)
	}
	d.globalEvents[key] = append(d.globalEvents[key], globalEventEntry{id: id, handler: gh.Handler})
	d.mu.Unlock()

	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			d.mu.Lock()
			list := d.globalEvents[key]
			for i := range list {
				if list[i].id == id {
					d.globalEvents[key] = append(list[:i], list[i+1:]...)
					break
				}
			}
			d.mu.Unlock()
		})
	}
}

// DispatchDocumentEvent dispatches a document-level event registered via
// h.OnDocument and flushes reactive updates.
func (d *TestDOM) DispatchDocumentEvent(name string, data view.EventData) bool {
	return d.dispatchGlobalEvent("document", name, data)
}

// DispatchWindowEvent dispatches a window-level event registered via
// h.OnWindow and flushes reactive updates.
func (d *TestDOM) DispatchWindowEvent(name string, data view.EventData) bool {
	return d.dispatchGlobalEvent("window", name, data)
}

func (d *TestDOM) dispatchGlobalEvent(target, name string, data view.EventData) bool {
	var prevented, stopped bool
	data.Type = strings.ToLower(name)
	data.PreventFn = func() {
		prevented = true
		data.DefaultPrevented = true
	}
	data.StopFn = func() {
		stopped = true
	}
	key := target + ":" + strings.ToLower(name)
	d.mu.RLock()
	entries := append([]globalEventEntry(nil), d.globalEvents[key]...)
	d.mu.RUnlock()
	for _, ent := range entries {
		if ent.handler.Fn == nil {
			continue // the client attaches nothing for a handler without a function
		}
		if ent.handler.Prevent {
			prevented = true
			data.DefaultPrevented = true
		}
		if ent.handler.Stop {
			stopped = true
		}
		if ent.handler.Fn != nil {
			ent.handler.Fn(data)
		}
		if stopped {
			break
		}
	}
	d.Flush()
	return prevented
}

// FocusedID returns the id attribute of the currently focused element in
// TestDOM, or "" if no element is focused.
func (d *TestDOM) FocusedID() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.focused == nil {
		return ""
	}
	return d.focused.attrs["id"]
}

// parseHTMLFragment parses an HTML5 fragment into headless domNodes (handling
// void tags, comments, attributes, and text).
func parseHTMLFragment(raw string) []*domNode {
	root := &domNode{kind: kindRoot}
	stack := []*domNode{root}
	i := 0
	n := len(raw)

	appendToTop := func(child *domNode) {
		top := stack[len(stack)-1]
		child.parent = top
		top.children = append(top.children, child)
	}

	for i < n {
		if raw[i] != '<' {
			next := strings.IndexByte(raw[i:], '<')
			if next < 0 {
				text := html.UnescapeString(raw[i:])
				if text != "" {
					appendToTop(&domNode{kind: kindText, text: text})
				}
				break
			}
			if next > 0 {
				text := html.UnescapeString(raw[i : i+next])
				if text != "" {
					appendToTop(&domNode{kind: kindText, text: text})
				}
				i += next
				continue
			}
		}

		// Comment <!-- ... -->
		if strings.HasPrefix(raw[i:], "<!--") {
			end := strings.Index(raw[i+4:], "-->")
			if end < 0 {
				appendToTop(&domNode{kind: kindComment, text: raw[i+4:]})
				break
			}
			appendToTop(&domNode{kind: kindComment, text: raw[i+4 : i+4+end]})
			i += 4 + end + 3
			continue
		}

		// DOCTYPE or processing instruction
		if strings.HasPrefix(raw[i:], "<!") || strings.HasPrefix(raw[i:], "<?") {
			end := strings.IndexByte(raw[i:], '>')
			if end < 0 {
				break
			}
			i += end + 1
			continue
		}

		// Closing tag </tag>
		if strings.HasPrefix(raw[i:], "</") {
			end := strings.IndexByte(raw[i:], '>')
			if end < 0 {
				break
			}
			tag := strings.ToLower(strings.TrimSpace(raw[i+2 : i+end]))
			for idx := len(stack) - 1; idx >= 1; idx-- {
				if stack[idx].tag == tag {
					stack = stack[:idx]
					break
				}
			}
			i += end + 1
			continue
		}

		// Opening tag <tag ...>
		tagEnd := findTagEnd(raw, i+1)
		if tagEnd < 0 {
			break
		}
		tagContent := raw[i+1 : tagEnd]
		selfClosing := false
		if strings.HasSuffix(tagContent, "/") {
			selfClosing = true
			tagContent = strings.TrimSpace(tagContent[:len(tagContent)-1])
		}
		tagName, attrs, bools, classes := parseTagAndAttrs(tagContent)
		i = tagEnd + 1
		if tagName == "" {
			continue
		}

		el := &domNode{
			kind:    kindElement,
			tag:     tagName,
			attrs:   attrs,
			bools:   bools,
			classes: classes,
			cssVars: make(map[string]string),
			events:  make(map[string][]view.EventHandler),
			scope:   attrs["data-fw"],
		}
		if v, ok := attrs["value"]; ok {
			el.value = v
			el.hasValue = true
		}
		if bools["checked"] {
			el.checked = true
		}
		appendToTop(el)

		if selfClosing || isVoidHTMLTag(tagName) {
			continue
		}

		if tagName == "script" || tagName == "style" || tagName == "textarea" || tagName == "title" {
			closeTag := "</" + tagName
			closeIdx := indexCaseInsensitive(raw[i:], closeTag)
			if closeIdx >= 0 {
				content := raw[i : i+closeIdx]
				if tagName == "textarea" || tagName == "title" {
					content = html.UnescapeString(content)
				}
				if content != "" {
					el.children = append(el.children, &domNode{kind: kindText, text: content, parent: el})
					if tagName == "textarea" {
						el.value = content
						el.hasValue = true
					}
				}
				gt := strings.IndexByte(raw[i+closeIdx:], '>')
				if gt >= 0 {
					i += closeIdx + gt + 1
				} else {
					i = n
				}
				continue
			}
		}

		stack = append(stack, el)
	}

	for _, c := range root.children {
		c.parent = nil
	}
	return root.children
}

func findTagEnd(raw string, start int) int {
	var quote byte
	for i := start; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

func indexCaseInsensitive(s, sub string) int {
	if len(sub) == 0 {
		return 0
	}
	// Byte-wise ASCII folding keeps offsets valid for s itself; strings.ToLower
	// can change byte length (U+0130) or rewrite invalid UTF-8.
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			if lowerASCII(s[i+j]) != lowerASCII(sub[j]) {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func parseTagAndAttrs(src string) (tag string, attrs map[string]string, bools map[string]bool, classes []string) {
	attrs = make(map[string]string)
	bools = make(map[string]bool)

	src = strings.TrimSpace(src)
	if src == "" {
		return "", attrs, bools, nil
	}

	i := 0
	for i < len(src) && !isSpace(src[i]) {
		i++
	}
	tag = strings.ToLower(src[:i])

	for i < len(src) {
		for i < len(src) && isSpace(src[i]) {
			i++
		}
		if i >= len(src) {
			break
		}
		kStart := i
		for i < len(src) && !isSpace(src[i]) && src[i] != '=' {
			i++
		}
		name := strings.ToLower(src[kStart:i])
		for i < len(src) && isSpace(src[i]) {
			i++
		}
		if i < len(src) && src[i] == '=' {
			i++
			for i < len(src) && isSpace(src[i]) {
				i++
			}
			var val string
			if i < len(src) && (src[i] == '"' || src[i] == '\'') {
				q := src[i]
				i++
				vStart := i
				for i < len(src) && src[i] != q {
					i++
				}
				val = html.UnescapeString(src[vStart:i])
				if i < len(src) {
					i++
				}
			} else {
				vStart := i
				for i < len(src) && !isSpace(src[i]) {
					i++
				}
				val = html.UnescapeString(src[vStart:i])
			}
			if name == "class" {
				for _, c := range strings.Fields(val) {
					if c != "" && !slices.Contains(classes, c) {
						classes = append(classes, c)
					}
				}
			} else if name != "" {
				attrs[name] = val
			}
		} else if name != "" {
			bools[name] = true
		}
	}
	return tag, attrs, bools, classes
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

// attrKind classifies attributes whose values the SSR renderer sanitises, so
// the harness DOM carries exactly the attribute values a server render emits.
type attrKind uint8

const (
	attrKindPlain  attrKind = iota
	attrKindURL             // href, src, action, ...: sanitize.URL
	attrKindSrcset          // srcset: sanitize.Srcset, dropped when empty
	attrKindAnim            // SVG animation values/to/from/by: unsafe scheme neutralised
)

// attrKindOf returns the sanitisation class of an attribute name.
func attrKindOf(name string) attrKind {
	switch len(name) {
	case 2:
		if strings.EqualFold(name, "to") || strings.EqualFold(name, "by") {
			return attrKindAnim
		}
	case 4:
		if strings.EqualFold(name, "from") {
			return attrKindAnim
		}
	case 6:
		if strings.EqualFold(name, "srcset") {
			return attrKindSrcset
		}
		if strings.EqualFold(name, "values") {
			return attrKindAnim
		}
	}
	if sanitize.IsURLAttr(name) {
		return attrKindURL
	}
	return attrKindPlain
}

// sanitizeAttrValue applies the SSR sanitiser for kind to val. keep is false
// when the attribute must be omitted (an empty sanitised srcset). bypass is
// view.Attr.BypassURLSanitize, which never exempts srcset or animation values.
func sanitizeAttrValue(kind attrKind, name, val string, bypass bool) (out string, keep bool) {
	switch kind {
	case attrKindURL:
		if bypass {
			return val, true
		}
		out, _ = sanitize.URL(val)
		return out, true
	case attrKindSrcset:
		out = sanitize.Srcset(val)
		return out, out != ""
	case attrKindAnim:
		return sanitizeAnimValue(name, val), true
	}
	return val, true
}

// hasUnsafeAnimScheme reports whether candidate starts (ignoring control
// characters and leading spaces, ASCII case-insensitively) with a
// javascript:, vbscript: or data: scheme.
func hasUnsafeAnimScheme(candidate string) bool {
	var buf [11]byte
	n := 0
	started := false
	for i := 0; i < len(candidate) && n < len(buf); i++ {
		c := candidate[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		if !started && c == ' ' {
			continue
		}
		started = true
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[n] = c
		n++
	}
	s := string(buf[:n])
	return strings.HasPrefix(s, "javascript:") || strings.HasPrefix(s, "vbscript:") || strings.HasPrefix(s, "data:")
}

// sanitizeAnimValue mirrors the SSR renderer: an unsafe animation value, or an
// unsafe ';'-separated segment of values, becomes about:blank.
func sanitizeAnimValue(name, val string) string {
	if hasUnsafeAnimScheme(val) {
		return "about:blank"
	}
	if !strings.EqualFold(name, "values") || !strings.ContainsRune(val, ';') {
		return val
	}
	parts := strings.Split(val, ";")
	changed := false
	for i, p := range parts {
		if hasUnsafeAnimScheme(p) {
			parts[i] = "about:blank"
			changed = true
		}
	}
	if !changed {
		return val
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, "; ")
}

// isStyleAttrName reports whether name is the inline style attribute, which
// the strict CSP forbids; the framework styles through css instead.
func isStyleAttrName(name string) bool { return strings.EqualFold(name, "style") }

// isBlockedHarnessAttr reports whether a view attribute is never rendered.
func isBlockedHarnessAttr(name string) bool {
	return sanitize.IsBlockedAttr(name) || isStyleAttrName(name)
}

// foldKey returns the key in m equal to name ignoring ASCII case, so HTML
// attribute names that differ only by case address one entry like in a browser.
func foldKey[V any](m map[string]V, name string) (string, bool) {
	if _, ok := m[name]; ok {
		return name, true
	}
	for k := range m {
		if strings.EqualFold(k, name) {
			return k, true
		}
	}
	return name, false
}

// putAttr stores a value attribute case-insensitively (last writer wins, first
// spelling kept like SSR) and clears a same-named boolean attribute.
func (n *domNode) putAttr(name, val string) {
	if k, ok := foldKey(n.bools, name); ok {
		delete(n.bools, k)
	}
	k, _ := foldKey(n.attrs, name)
	n.attrs[k] = val
}

// putBool sets or clears a boolean attribute case-insensitively and clears a
// same-named value attribute when it turns on.
func (n *domNode) putBool(name string, on bool) {
	if on {
		if k, ok := foldKey(n.attrs, name); ok {
			delete(n.attrs, k)
		}
	}
	k, ok := foldKey(n.bools, name)
	if !on {
		if ok {
			delete(n.bools, k)
		}
		return
	}
	n.bools[k] = true
}

// dropAttr removes a value attribute case-insensitively.
func (n *domNode) dropAttr(name string) {
	if k, ok := foldKey(n.attrs, name); ok {
		delete(n.attrs, k)
	}
}

// laterAttrShadows reports whether a later attribute item in items (after
// index i) has the same name ignoring case, in which case the earlier item is
// skipped so only the last writer reaches the DOM. class merges instead.
func laterAttrShadows(items []view.Item, i int, name string) bool {
	if strings.EqualFold(name, "class") {
		return false
	}
	for j := i + 1; j < len(items); j++ {
		var other string
		switch it := items[j].(type) {
		case view.Attr:
			other = it.Name
		case view.DynamicAttr:
			other = it.Name
		case view.DynamicBoolAttr:
			other = it.Name
		default:
			continue
		}
		if strings.EqualFold(other, name) {
			return true
		}
	}
	return false
}

// isScriptOrStyleTag reports whether tag is script or style, ASCII case-insensitively.
func isScriptOrStyleTag(tag string) bool {
	return strings.EqualFold(tag, "script") || strings.EqualFold(tag, "style")
}

// insideRawTextScript reports whether n or an ancestor is a script or style
// element. SSR never renders a script/style nested in one, because it would end
// the outer raw-text element.
func insideRawTextScript(n *domNode) bool {
	for ; n != nil; n = n.parent {
		if n.kind == kindElement && (n.tag == "script" || n.tag == "style") {
			return true
		}
	}
	return false
}
