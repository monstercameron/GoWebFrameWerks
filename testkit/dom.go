//go:build !js || !wasm

package testkit

import (
	"context"

	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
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
	kind                                  nodeKind
	tag                                   string
	text                                  string
	scope                                 string // data-fw scope if any
	attrs                                 map[string]string
	bools                                 map[string]bool
	classes                               []string
	cssVars                               map[string]string
	value                                 string
	hasValue                              bool
	selStart                              int  // UTF-16 selection start; valid when selSet
	selEnd                                int  // UTF-16 selection end; valid when selSet
	selSet                                bool // false means a collapsed caret at the end of value
	checked                               bool
	scrollTop, clientHeight, scrollHeight float64
	events                                map[string][]view.EventHandler
	bindVal                               *view.BindValueItem
	bindChk                               *view.BindCheckedItem
	bindSel                               *view.BindSelectItem
	bindFile                              *view.BindFilesItem
	handle                                *headlessHandle

	parent   *domNode
	children []*domNode
}

func newAnchorNode() *domNode {
	return &domNode{kind: kindAnchor}
}

type headStackEntry struct {
	seq   uint64
	value string
}

// TestDOM is a reactive headless DOM tree for testing GoWebFrameWerks UIs
// without a browser.
type TestDOM struct {
	t                  testing.TB
	env                *Env
	ctx                context.Context
	owner              *rx.Owner
	router             *router.Context
	mu                 sync.RWMutex
	root               *domNode
	focused            *domNode
	captures           map[int]*domNode // pointerID -> element holding pointer capture
	title              string
	titleTmpl          string
	headSeq            uint64
	titleStack         []headStackEntry
	titleTmplStack     []headStackEntry
	metaStacks         map[string][]headStackEntry
	headStacks         map[string][]headStackEntry
	jsonldStacks       map[string][]uint64
	dropEffect         string // last effect set by a drag handler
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
	if !d.requireSupportedSelector("QueryAllHandles", selector) {
		return nil
	}
	d.settle()
	d.mu.RLock()
	defer d.mu.RUnlock()
	matches := d.matchAllLocked(selector)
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
