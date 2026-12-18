package h

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type fakeDOMNode struct {
	tag       string
	classes   []string
	attrs     map[string]string
	parent    *fakeDOMNode
	children  []*fakeDOMNode
	delegated []fakeDelegatedEntry
}

type fakeDelegatedEntry struct {
	event    string
	selector string
	fn       func(view.EventData, view.ElementHandle)
	removed  bool
}

func newFakeDOMNode(tag string, attrs map[string]string, classes ...string) *fakeDOMNode {
	if attrs == nil {
		attrs = make(map[string]string)
	}
	return &fakeDOMNode{
		tag:     tag,
		attrs:   attrs,
		classes: classes,
	}
}

func (n *fakeDOMNode) append(c *fakeDOMNode) *fakeDOMNode {
	c.parent = n
	n.children = append(n.children, c)
	return c
}

func (n *fakeDOMNode) Focus()                    {}
func (n *fakeDOMNode) Blur()                     {}
func (n *fakeDOMNode) ScrollIntoView(ScrollOpts) {}
func (n *fakeDOMNode) ShowModal()                {}
func (n *fakeDOMNode) Close()                    {}
func (n *fakeDOMNode) Select()                   {}
func (n *fakeDOMNode) BoundingRect() Rect        { return Rect{} }
func (n *fakeDOMNode) IsConnected() bool         { return true }
func (n *fakeDOMNode) RawJS() (any, bool)        { return nil, false }

var (
	_ view.ElementHandle  = (*fakeDOMNode)(nil)
	_ view.DOMQueryHandle = (*fakeDOMNode)(nil)
)

func (n *fakeDOMNode) AddClass(classes ...string) {
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" && !slices.Contains(n.classes, c) {
				n.classes = append(n.classes, c)
			}
		}
	}
}

func (n *fakeDOMNode) RemoveClass(classes ...string) {
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			n.classes = slices.DeleteFunc(n.classes, func(x string) bool { return x == c })
		}
	}
}

func (n *fakeDOMNode) ToggleClass(class string) {
	if slices.Contains(n.classes, class) {
		n.RemoveClass(class)
	} else {
		n.AddClass(class)
	}
}

func (n *fakeDOMNode) HasClass(class string) bool {
	return slices.Contains(n.classes, class)
}

func (n *fakeDOMNode) GetAttr(name string) (string, bool) {
	v, ok := n.attrs[name]
	return v, ok
}

func (n *fakeDOMNode) SetAttr(name, value string) {
	n.attrs[name] = value
}

func (n *fakeDOMNode) Dataset() map[string]string {
	var out map[string]string
	for k, v := range n.attrs {
		if strings.HasPrefix(k, "data-") {
			if out == nil {
				out = make(map[string]string)
			}
			out[strings.TrimPrefix(k, "data-")] = v
		}
	}
	return out
}

func (n *fakeDOMNode) Matches(selector string) bool {
	if strings.HasPrefix(selector, ".") {
		return slices.Contains(n.classes, selector[1:])
	}
	if strings.HasPrefix(selector, "#") {
		return n.attrs["id"] == selector[1:]
	}
	return n.tag == selector
}

func (n *fakeDOMNode) Closest(selector string) view.ElementHandle {
	for cur := n; cur != nil; cur = cur.parent {
		if cur.Matches(selector) {
			return cur
		}
	}
	return nil
}

func (n *fakeDOMNode) Find(selector string) view.ElementHandle {
	for _, c := range n.children {
		if c.Matches(selector) {
			return c
		}
		if found := c.Find(selector); found != nil {
			return found
		}
	}
	return nil
}

func (n *fakeDOMNode) FindAll(selector string) []view.ElementHandle {
	var out []view.ElementHandle
	var walk func(*fakeDOMNode)
	walk = func(cur *fakeDOMNode) {
		for _, c := range cur.children {
			if c.Matches(selector) {
				out = append(out, c)
			}
			walk(c)
		}
	}
	walk(n)
	return out
}

func (n *fakeDOMNode) AddListener(_ string, _ func(view.EventData), _ bool) func() {
	return func() {}
}

func (n *fakeDOMNode) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	idx := len(n.delegated)
	n.delegated = append(n.delegated, fakeDelegatedEntry{
		event:    event,
		selector: selector,
		fn:       fn,
	})
	return func() {
		n.delegated[idx].removed = true
	}
}

func (n *fakeDOMNode) fireBubble(event string, data view.EventData) {
	target := n
	for cur := n; cur != nil; cur = cur.parent {
		for _, d := range cur.delegated {
			if d.removed || d.event != event {
				continue
			}
			for walk := target; walk != nil; walk = walk.parent {
				if walk.Matches(d.selector) {
					d.fn(data, walk)
					break
				}
				if walk == cur {
					break
				}
			}
		}
	}
}

type fakeDatasetProvider map[string]string

func (p fakeDatasetProvider) EventDataset() map[string]string { return p }

func TestElRefNilAndUnmountedSafety(t *testing.T) {
	var nilRef *ElRef
	if got := nilRef.AddClass("a").RemoveClass("b").ToggleClass("c").SetData("id", "1"); got != nil {
		t.Fatalf("expected nil receiver back, got %v", got)
	}
	if nilRef.HasClass("a") || nilRef.Data("id") != "" {
		t.Fatal("expected zero values on nil ElRef")
	}
	if _, ok := nilRef.DataInt("id"); ok {
		t.Fatal("expected DataInt ok=false on nil ElRef")
	}
	if nilRef.Closest(".x") != nil || nilRef.Find(".x") != nil || nilRef.FindAll(".x") != nil {
		t.Fatal("expected nil query results on nil ElRef")
	}

	unmounted := &ElRef{}
	if got := unmounted.AddClass("a").RemoveClass("b").ToggleClass("c").SetData("id", "1"); got != unmounted {
		t.Fatal("expected chaining to return receiver on unmounted ElRef")
	}
	if unmounted.HasClass("a") || unmounted.Data("id") != "" {
		t.Fatal("expected zero values on unmounted ElRef")
	}
	if _, ok := unmounted.DataInt("id"); ok {
		t.Fatal("expected DataInt ok=false on unmounted ElRef")
	}
	if unmounted.Closest(".x") != nil || unmounted.Find(".x") != nil || unmounted.FindAll(".x") != nil {
		t.Fatal("expected nil query results on unmounted ElRef")
	}
}

func TestElRefFluentEscapeHatches(t *testing.T) {
	root := newFakeDOMNode("div", map[string]string{"id": "root"}, "container")
	card := root.append(newFakeDOMNode("article", map[string]string{"data-item-id": "42", "data-bad": "nope"}, "card"))
	btn := card.append(newFakeDOMNode("button", nil, "action"))
	card.append(newFakeDOMNode("button", nil, "action"))

	ref := newElRef(card)
	ref.AddClass("active", "highlighted").RemoveClass("highlighted").ToggleClass("open")
	if !ref.HasClass("card") || !ref.HasClass("active") || !ref.HasClass("open") || ref.HasClass("highlighted") {
		t.Fatalf("unexpected classes: %v", card.classes)
	}
	ref.ToggleClass("open")
	if ref.HasClass("open") {
		t.Fatal("expected open class toggled off")
	}

	if got := ref.Data("item-id"); got != "42" {
		t.Fatalf("Data(item-id) = %q, want 42", got)
	}
	if n, ok := ref.DataInt("item-id"); !ok || n != 42 {
		t.Fatalf("DataInt(item-id) = (%d, %v), want (42, true)", n, ok)
	}
	if _, ok := ref.DataInt("bad"); ok {
		t.Fatal("expected DataInt(bad) ok=false")
	}
	if _, ok := ref.DataInt("missing"); ok {
		t.Fatal("expected DataInt(missing) ok=false")
	}

	ref.SetData("state", "ready")
	if got := ref.Data("state"); got != "ready" {
		t.Fatalf("SetData/Data = %q, want ready", got)
	}

	if found := ref.Closest(".container"); found == nil || !found.HasClass("container") {
		t.Fatal("Closest(.container) did not find root")
	}
	if ref.Closest(".missing") != nil {
		t.Fatal("expected Closest(.missing) to return nil")
	}
	if first := ref.Find(".action"); first == nil || !first.HasClass("action") {
		t.Fatal("Find(.action) did not find button")
	}
	all := ref.FindAll(".action")
	if len(all) != 2 {
		t.Fatalf("FindAll(.action) len = %d, want 2", len(all))
	}

	btnRef := newElRef(btn)
	if anc := btnRef.Closest(".card"); anc == nil || anc.Data("item-id") != "42" {
		t.Fatal("Closest(.card) from button did not find card")
	}
}

func TestDelegateAndDelegateDocument(t *testing.T) {
	outer := newFakeDOMNode("div", nil, "outer")
	list := outer.append(newFakeDOMNode("ul", nil, "list"))
	item := list.append(newFakeDOMNode("li", map[string]string{"data-id": "99", "data-label": "alpha"}, "item"))
	icon := item.append(newFakeDOMNode("span", nil, "icon"))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var (
		gotID    int
		gotLabel string
		gotTag   bool
		calls    int
	)
	dItem := Delegate("click", ".item", func(e Event) {
		calls++
		id, ok := e.DataInt("id")
		if !ok {
			t.Errorf("expected DataInt(id) ok=true")
		}
		gotID = id
		gotLabel = e.Data("label")
		gotTag = e.MatchedEl() != nil && e.MatchedEl().HasClass("item")
	})
	mh, ok := dItem.(view.MountHook)
	if !ok {
		t.Fatalf("Delegate returned %T, want view.MountHook", dItem)
	}
	mh.Fn(ctx, list)

	icon.fireBubble("click", view.EventData{Type: "click"})
	if calls != 1 || gotID != 99 || gotLabel != "alpha" || !gotTag {
		t.Fatalf("unexpected delegate result: calls=%d id=%d label=%q matched=%v", calls, gotID, gotLabel, gotTag)
	}

	// Ancestor matching selector outside container must NOT trigger container delegate.
	outer.fireBubble("click", view.EventData{Type: "click"})
	if calls != 1 {
		t.Fatalf("expected outer click not to trigger list delegate, calls=%d", calls)
	}

	// Document-level delegation with scoped context delegator.
	docNode := newFakeDOMNode("document", nil)
	docCtx := view.WithDocumentDelegator(ctx, docNode.AddDelegatedListener)
	var docCalls int
	var docID int
	DelegateDocument(docCtx, "click", ".item", func(e Event) {
		docCalls++
		docID, _ = e.DataInt("id")
	})
	if len(docNode.delegated) != 1 {
		t.Fatalf("expected 1 document delegate listener, got %d", len(docNode.delegated))
	}
	// Wire docNode as ancestor and fire event.
	outer.parent = docNode
	icon.fireBubble("click", view.EventData{Type: "click"})
	if docCalls != 1 || docID != 99 {
		t.Fatalf("unexpected doc delegate result: calls=%d id=%d", docCalls, docID)
	}

	// Disposing owner cleans up both delegates.
	prevCalls, prevDocCalls := calls, docCalls
	owner.Dispose()
	icon.fireBubble("click", view.EventData{Type: "click"})
	if calls != prevCalls || docCalls != prevDocCalls {
		t.Fatalf("expected no calls after dispose, got calls=%d (want %d) docCalls=%d (want %d)", calls, prevCalls, docCalls, prevDocCalls)
	}
}

func TestEventDatasetProviderFallback(t *testing.T) {
	ev := NewEvent(view.EventData{
		Type:   "click",
		RawVal: fakeDatasetProvider{"count": "7", "name": "widget"},
	})
	if ev.Data("name") != "widget" {
		t.Fatalf("Data(name) = %q, want widget", ev.Data("name"))
	}
	if n, ok := ev.DataInt("count"); !ok || n != 7 {
		t.Fatalf("DataInt(count) = (%d, %v), want (7, true)", n, ok)
	}
	if ev.MatchedEl() != nil {
		t.Fatal("expected MatchedEl nil on non-delegated event")
	}
}
