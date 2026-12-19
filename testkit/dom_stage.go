//go:build !js || !wasm

package testkit

import (
	"context"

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
