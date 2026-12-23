//go:build js && wasm

package observers

import (
	"context"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// fakeObserversJS has recorders for the three observer constructors, which Node
// does not have. live is the number of observers that watch an element.
const fakeObserversJS = `
const s = { live: 0, made: [], warnings: [] };
const make = (kind) => class {
  constructor(cb, opts) { this.kind = kind; this.cb = cb; this.opts = opts; this.els = []; s.made.push(this); }
  observe(el, opts) { if (typeof el !== "object" || el === null) throw new TypeError("not an element"); this.els.push(el); if (opts) this.opts = opts; s.live++; }
  unobserve(el) { this.els = this.els.filter((e) => e !== el); s.live--; }
  disconnect() { s.live -= this.els.length; this.els = []; }
};
s.IntersectionObserver = make("intersection");
s.ResizeObserver = make("resize");
s.MutationObserver = make("mutation");
s.send = (el) => { for (const o of s.made) if (o.els.includes(el)) o.cb([{ target: el, isIntersecting: true, intersectionRatio: 0.5, contentRect: { width: 30, height: 40 } }]); };
s.console = Object.assign(Object.create(console), { warn(m) { s.warnings.push(m); } });
return s;`

func setGlobal(t *testing.T, name string, val any) {
	t.Helper()
	g := js.Global()
	had, old := g.Get("Object").Call("hasOwn", g, name).Bool(), g.Get(name)
	g.Set(name, val)
	t.Cleanup(func() {
		if had {
			g.Set(name, old)
		} else {
			g.Delete(name)
		}
	})
}

func fakeObservers(t *testing.T) js.Value {
	t.Helper()
	s := js.Global().Get("Function").New(fakeObserversJS).Invoke()
	for _, name := range []string{"IntersectionObserver", "ResizeObserver", "MutationObserver", "console"} {
		setGlobal(t, name, s.Get(name))
	}
	return s
}

func warnings(s js.Value) string { return s.Get("warnings").Call("join", "\n").String() }

// nextTask returns after the timers that are due now.
func nextTask() {
	done := make(chan struct{})
	cb := js.FuncOf(func(js.Value, []js.Value) any { close(done); return nil })
	defer cb.Release()
	js.Global().Call("setTimeout", cb, 2)
	<-done
}

func newObject() js.Value { return js.Global().Get("Object").New() }

type jsNode struct {
	view.ElementHandle
	el js.Value
}

func (n jsNode) RawJS() (any, bool) { return n.el, true }

func mountedRef(el js.Value) *h.ElRef {
	ref := new(h.ElRef)
	ref.Bind(jsNode{el: el})
	return ref
}

type plainJS struct{ el js.Value }

func (p plainJS) JS() js.Value { return p.el }

// watchAll starts every observer on el and reports what they delivered.
func watchAll(ctx context.Context, el any) (got func() string) {
	inter := ObserveIntersection(ctx, el, IntersectionOpts{})
	resize := ObserveResize(ctx, el)
	size := ElementSize(ctx, el)
	mutated := false
	ObserveMutation(ctx, el, MutationOpts{ChildList: true}, func() { mutated = true })
	return func() string {
		var out []string
		if inter(rx.Untracked()) == (IntersectionEntry{IsIntersecting: true, Ratio: 0.5}) {
			out = append(out, "intersection")
		}
		if want := (SizeEntry{Width: 30, Height: 40}); resize(rx.Untracked()) == want && size(rx.Untracked()) == want {
			out = append(out, "resize")
		}
		if mutated {
			out = append(out, "mutation")
		}
		return strings.Join(out, " ")
	}
}

const allDelivered = "intersection resize mutation"

func TestObserversAcceptElementValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(el js.Value) any
	}{
		{"js.Value", func(el js.Value) any { return el }},
		{"ElRef", func(el js.Value) any { return mountedRef(el) }},
		{"JS method", func(el js.Value) any { return plainJS{el} }},
		{"runtime handle", func(el js.Value) any { return jsNode{el: el} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeObservers(t)
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			el := newObject()
			got := watchAll(ctx, tc.make(el))
			g := ObserveResizeGroup(ctx, func([]ResizeGroupEntry) {})
			if g.Observe(tc.make(el)) == 0 {
				t.Error("ResizeGroup.Observe: got ID 0, want one")
			}
			if n := s.Get("live").Int(); n != 5 {
				t.Errorf("got %d observers before the call returned, want 5", n)
			}
			s.Call("send", el)
			if got() != allDelivered {
				t.Errorf("delivered: got %q, want %q", got(), allDelivered)
			}
			owner.Dispose()
			if n := s.Get("live").Int(); n != 0 {
				t.Errorf("got %d observers after disposal, want 0", n)
			}
			if w := warnings(s); w != "" {
				t.Errorf("warnings: %s", w)
			}
		})
	}
}

func TestObserversWarnOncePerCall(t *testing.T) {
	for _, tc := range []struct {
		name string
		el   any
		want string
		id   bool // ResizeGroup.Observe warns too
	}{
		{"nil", nil, "cannot observe this value", true},
		{"string", "row-1", "cannot observe this value", true},
		{"undefined", js.Undefined(), "cannot observe this value", true},
		{"js string", js.ValueOf("row-1"), "cannot observe this value", true},
		{"never mounted", new(h.ElRef), "no mounted element", false},
		{"nil ElRef", (*h.ElRef)(nil), "no mounted element", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeObservers(t)
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ObserveIntersection(ctx, tc.el, IntersectionOpts{})
			ObserveResize(ctx, tc.el)
			ObserveMutation(ctx, tc.el, MutationOpts{ChildList: true}, func() {})
			names := []string{"ObserveIntersection", "ObserveResize", "ObserveMutation"}
			if id := ObserveResizeGroup(ctx, func([]ResizeGroupEntry) {}).Observe(tc.el); id != 0 {
				t.Errorf("ResizeGroup.Observe: got ID %d, want 0", id)
			}
			if tc.id {
				names = append(names, "ResizeGroup.Observe")
			}
			nextTask()
			nextTask()
			w := warnings(s)
			if n := s.Get("warnings").Length(); n != len(names) {
				t.Errorf("got %d warnings, want %d:\n%s", n, len(names), w)
			}
			for _, name := range names {
				if !strings.Contains(w, "observers."+name+": ") || !strings.Contains(w, tc.want) {
					t.Errorf("warnings miss %q for %s:\n%s", tc.want, name, w)
				}
			}
			if n := s.Get("live").Int(); n != 0 {
				t.Errorf("got %d observers, want 0", n)
			}
		})
	}
}

func TestObserversWaitForTheMount(t *testing.T) {
	s := fakeObservers(t)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	el, rootEl := newObject(), newObject()
	ref, root := new(h.ElRef), new(h.ElRef)
	got := watchAll(ctx, ref)
	ObserveIntersection(ctx, el, IntersectionOpts{Root: root})
	ref.Bind(jsNode{el: el})
	root.Bind(jsNode{el: rootEl})
	nextTask()
	s.Call("send", el)
	if got() != allDelivered || warnings(s) != "" {
		t.Errorf("delivered: got %q with warnings %q, want %q and none", got(), warnings(s), allDelivered)
	}
	made := s.Get("made")
	if last := made.Index(made.Length() - 1); !last.Get("opts").Get("root").Equal(rootEl) {
		t.Error("the observer does not have the root that was mounted later")
	}
	owner.Dispose()
	if n := s.Get("live").Int(); n != 0 {
		t.Errorf("got %d observers after disposal, want 0", n)
	}
}

func TestObserversStoppedBeforeTheMount(t *testing.T) {
	s := fakeObservers(t)
	ctx, owner := rx.NewRootContext(context.Background())
	ref := new(h.ElRef)
	watchAll(ctx, ref)
	ObserveMutation(context.Background(), ref, MutationOpts{ChildList: true}, func() {})() // stopped at once
	owner.Dispose()
	ref.Bind(jsNode{el: newObject()})
	nextTask()
	if n := s.Get("made").Length(); n != 0 || warnings(s) != "" {
		t.Errorf("got %d observers and warnings %q, want none", n, warnings(s))
	}
}

func TestObserveIntersectionRoot(t *testing.T) {
	rootEl := newObject()
	for _, tc := range []struct {
		name string
		root any
		want js.Value
		warn string
	}{
		{"ElRef", mountedRef(rootEl), rootEl, ""},
		{"js.Value", rootEl, rootEl, ""},
		{"string", "#list", js.Undefined(), "cannot use this value as Root"},
		{"never mounted", new(h.ElRef), js.Undefined(), "Root has no mounted element"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeObservers(t)
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ObserveIntersection(ctx, newObject(), IntersectionOpts{Root: tc.root})
			nextTask()
			if n := s.Get("made").Length(); n != 1 {
				t.Fatalf("got %d observers, want 1", n)
			}
			if got := s.Get("made").Index(0).Get("opts").Get("root"); !got.Equal(tc.want) {
				t.Errorf("root: got %v, want %v", got, tc.want)
			}
			if w := warnings(s); (tc.warn == "") != (w == "") || !strings.Contains(w, tc.warn) {
				t.Errorf("warnings: got %q, want %q", w, tc.warn)
			}
		})
	}
}
