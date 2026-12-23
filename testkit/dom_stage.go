//go:build !js || !wasm

package testkit

import (
	"context"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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

func topHeadStackVal(stack []headStackEntry) string {
	if len(stack) == 0 {
		return ""
	}
	return stack[len(stack)-1].value
}

func upsertHeadStackEntry(stack *[]headStackEntry, seq uint64, val string) {
	s := *stack
	for i := range s {
		if s[i].seq == seq {
			s[i].value = val
			return
		}
	}
	*stack = append(s, headStackEntry{seq: seq, value: val})
}

func removeHeadStackEntry(stack *[]headStackEntry, seq uint64) bool {
	s := *stack
	for i := range s {
		if s[i].seq == seq {
			copy(s[i:], s[i+1:])
			s[len(s)-1] = headStackEntry{}
			*stack = s[:len(s)-1]
			return true
		}
	}
	return false
}

func (d *TestDOM) pushHeadStackKey(owner *rx.Owner, key, val string) {
	d.mu.Lock()
	if d.headStacks == nil {
		d.headStacks = make(map[string][]headStackEntry)
	}
	d.headSeq++
	seq := d.headSeq
	stack := d.headStacks[key]
	upsertHeadStackEntry(&stack, seq, val)
	d.headStacks[key] = stack
	d.mu.Unlock()
	if owner != nil {
		owner.OnCleanup(func() {
			d.mu.Lock()
			s := d.headStacks[key]
			if removeHeadStackEntry(&s, seq) {
				if len(s) == 0 {
					delete(d.headStacks, key)
				} else {
					d.headStacks[key] = s
				}
			}
			d.mu.Unlock()
		})
	}
}

func (d *TestDOM) applyMetaHead(owner *rx.Owner, key, val string) {
	d.mu.Lock()
	if d.meta == nil {
		d.meta = make(map[string]string)
	}
	if d.metaStacks == nil {
		d.metaStacks = make(map[string][]headStackEntry)
	}
	d.headSeq++
	seq := d.headSeq
	stack := d.metaStacks[key]
	upsertHeadStackEntry(&stack, seq, val)
	d.metaStacks[key] = stack
	d.meta[key] = topHeadStackVal(stack)
	d.mu.Unlock()
	if owner != nil {
		owner.OnCleanup(func() {
			d.mu.Lock()
			s := d.metaStacks[key]
			if removeHeadStackEntry(&s, seq) {
				if len(s) == 0 {
					delete(d.metaStacks, key)
					delete(d.meta, key)
				} else {
					d.metaStacks[key] = s
					d.meta[key] = topHeadStackVal(s)
				}
			}
			d.mu.Unlock()
		})
	}
}

func (d *TestDOM) applyHeadDirective(hd view.HeadDirective, ctx context.Context) {
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if !hasOwner {
		owner = nil
	}
	switch hd.Kind {
	case "title":
		d.mu.Lock()
		d.headSeq++
		seq := d.headSeq
		upsertHeadStackEntry(&d.titleStack, seq, hd.Value)
		d.title = topHeadStackVal(d.titleStack)
		d.mu.Unlock()
		if owner != nil {
			owner.OnCleanup(func() {
				d.mu.Lock()
				if removeHeadStackEntry(&d.titleStack, seq) {
					d.title = topHeadStackVal(d.titleStack)
				}
				d.mu.Unlock()
			})
		}
	case "titleTemplate":
		d.mu.Lock()
		d.headSeq++
		seq := d.headSeq
		upsertHeadStackEntry(&d.titleTmplStack, seq, hd.Value)
		d.titleTmpl = topHeadStackVal(d.titleTmplStack)
		d.mu.Unlock()
		if owner != nil {
			owner.OnCleanup(func() {
				d.mu.Lock()
				if removeHeadStackEntry(&d.titleTmplStack, seq) {
					d.titleTmpl = topHeadStackVal(d.titleTmplStack)
				}
				d.mu.Unlock()
			})
		}
	case "bindTitle":
		if hd.Eval != nil {
			d.mu.Lock()
			d.headSeq++
			seq := d.headSeq
			d.mu.Unlock()
			rx.WatchSync(ctx, func(t *rx.Track) {
				v := hd.Eval(t)
				d.mu.Lock()
				upsertHeadStackEntry(&d.titleStack, seq, v)
				d.title = topHeadStackVal(d.titleStack)
				d.mu.Unlock()
			})
			if owner != nil {
				owner.OnCleanup(func() {
					d.mu.Lock()
					if removeHeadStackEntry(&d.titleStack, seq) {
						d.title = topHeadStackVal(d.titleStack)
					}
					d.mu.Unlock()
				})
			}
		}
	case "meta":
		if hd.Key == "" {
			return
		}
		d.applyMetaHead(owner, hd.Key, hd.Value)
	case "property":
		if hd.Key == "" {
			return
		}
		d.pushHeadStackKey(owner, "property:"+hd.Key, hd.Value)
	case "canonical":
		if hd.Value == "" {
			return
		}
		d.pushHeadStackKey(owner, "canonical", hd.Value)
	case "alternate":
		if hd.Key == "" {
			return
		}
		d.pushHeadStackKey(owner, "alternate:"+hd.Key, hd.Value)
	case "link":
		if hd.Key == "" {
			return
		}
		d.pushHeadStackKey(owner, "link:"+hd.Key, hd.Value)
	case "metaMedia":
		name, media, _ := strings.Cut(hd.Key, "\x00")
		if name == "" {
			return
		}
		if media == "" {
			d.applyMetaHead(owner, name, hd.Value)
			return
		}
		d.pushHeadStackKey(owner, "metaMedia:"+hd.Key, hd.Value)
	case "preload":
		if hd.Key == "" {
			return
		}
		as, _, _ := strings.Cut(hd.Value, "\x00")
		d.pushHeadStackKey(owner, "preload:"+hd.Key+"\x00"+as, hd.Value)
	case "jsonld":
		if hd.Value == "" {
			return
		}
		d.mu.Lock()
		if d.jsonldStacks == nil {
			d.jsonldStacks = make(map[string][]uint64)
		}
		d.headSeq++
		seq := d.headSeq
		d.jsonldStacks[hd.Value] = append(d.jsonldStacks[hd.Value], seq)
		d.mu.Unlock()
		if owner != nil {
			val := hd.Value
			owner.OnCleanup(func() {
				d.mu.Lock()
				seqs := d.jsonldStacks[val]
				for i, s := range seqs {
					if s == seq {
						seqs = append(seqs[:i], seqs[i+1:]...)
						if len(seqs) == 0 {
							delete(d.jsonldStacks, val)
						} else {
							d.jsonldStacks[val] = seqs
						}
						break
					}
				}
				d.mu.Unlock()
			})
		}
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
	d.setChildrenLocked(parent, children)
	d.mu.Unlock()
}

// setChildrenLocked replaces parent's children using raw DOM insertion semantics:
// if the currently focused element lives inside a child that is removed or moved
// to a different index, focus is dropped to nil (matching browsers without
// Element.prototype.moveBefore).
func (d *TestDOM) setChildrenLocked(parent *domNode, children []*domNode) {
	if d.focused != nil {
		for oldIdx, old := range parent.children {
			if old != nil && isSameOrDescendantLocked(old, d.focused) {
				newIdx := -1
				for i, c := range children {
					if c == old {
						newIdx = i
						break
					}
				}
				if newIdx != oldIdx {
					d.focused = nil
				}
				break
			}
		}
	}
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
}

// moveChildren reconciles a keyed list's children while preserving focus inside
// moved rows, matching the client runtime's moveBefore / focus-restore behavior.
// If the focused row is removed from the list, focus is dropped to nil.
func (d *TestDOM) moveChildren(parent *domNode, children []*domNode) {
	if parent == nil {
		return
	}
	d.mu.Lock()
	prevFocused := d.focused
	d.setChildrenLocked(parent, children)
	if prevFocused != nil && d.focused == nil && connectedLocked(prevFocused, d.root) {
		d.focused = prevFocused
	}
	d.mu.Unlock()
}

func isSameOrDescendantLocked(root, target *domNode) bool {
	for cur := target; cur != nil; cur = cur.parent {
		if cur == root {
			return true
		}
	}
	return false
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
