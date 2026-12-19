//go:build js && wasm

package app

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue25Keys returns the key alphabet used by the keyed-list model.
func bugfixIssue25Keys() []string {
	return []string{"a", "b", "c", "d", "e", "f", "g", "h"}
}

// bugfixIssue25Shapes are the row shapes the model covers. A row of shape
// "el" is one element (the hot path); the others are multi-node rows whose
// DOM range is delimited by markers or spans several sibling nodes.
var bugfixIssue25Shapes = []string{"el", "frag", "cond", "condonly", "nestedfor", "mix"}

// bugfixIssue25MixShapes are the per-key shapes used by the "mix" shape.
var bugfixIssue25MixShapes = []string{"el", "frag", "cond", "condonly", "nestedfor"}

// bugfixIssue25ShapeOf returns the row shape rendered for key k.
func bugfixIssue25ShapeOf(shape, k string) string {
	if shape != "mix" {
		return shape
	}
	i := slices.Index(bugfixIssue25Keys(), k)
	return bugfixIssue25MixShapes[i%len(bugfixIssue25MixShapes)]
}

// bugfixIssue25Want is the naive reference: the text of every row node in DOM
// order, for the key list next and the open state of each key's conditional.
func bugfixIssue25Want(shape string, next []string, open map[string]bool) []string {
	var want []string
	for _, k := range next {
		switch bugfixIssue25ShapeOf(shape, k) {
		case "el":
			want = append(want, k+".a")
		case "frag":
			want = append(want, k+".a", k+".b")
		case "cond":
			want = append(want, k+".a")
			if open[k] {
				want = append(want, k+".c")
			}
		case "condonly":
			if open[k] {
				want = append(want, k+".c")
			}
		case "nestedfor":
			want = append(want, k+".a", k+".n")
		}
	}
	return want
}

// bugfixIssue25DOMText returns the text of the row elements (those carrying
// data-r) that are direct children of parent, in DOM order.
func bugfixIssue25DOMText(parent js.Value) []string {
	var out []string
	cn := parent.Get("childNodes")
	n := cn.Get("length").Int()
	for i := 0; i < n; i++ {
		c := cn.Index(i)
		if c.Get("nodeType").Int() != 1 || c.Call("getAttribute", "data-r").IsNull() {
			continue
		}
		out = append(out, c.Get("textContent").String())
	}
	return out
}

// bugfixIssue25Inst records the disposal count of one rendered row owner.
type bugfixIssue25Inst struct {
	key      string
	disposed int
}

// bugfixIssue25Run executes one random sequence of list edits and toggles
// against the DOM and the reference model after every step. It returns a
// non-empty description of the first mismatch, or "" when the sequence passes.
func bugfixIssue25Run(t *testing.T, shape string, bridge, sole bool, seed int64) string {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	alphabet := bugfixIssue25Keys()
	d := newFakeDOM(t)
	if bridge {
		d.installDOMBridge()
	}
	ctx, _, rt := newTestWasmRuntime(t, nil)

	ver := rx.New(0)
	var curKeys []string
	var insts []*bugfixIssue25Inst
	sigs := map[string]*rx.Signal[bool]{}
	sigFor := func(k string) *rx.Signal[bool] {
		if s, ok := sigs[k]; ok {
			return s
		}
		s := rx.New(false)
		sigs[k] = s
		return s
	}
	openOf := func() map[string]bool {
		m := map[string]bool{}
		for k, s := range sigs {
			m[k] = s.Peek()
		}
		return m
	}
	li := func(text string) *view.ElementNode {
		return h.Li(h.Data("r", "1"), h.T(text)).(*view.ElementNode)
	}
	cond := func(k string) *view.CondNode {
		s := sigFor(k)
		return &view.CondNode{
			When: func(tok view.TrackToken) bool { return s.Get(tok.(*rx.Track)) },
			Then: func(context.Context) view.Node { return li(k + ".c") },
		}
	}
	fn := &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			_ = ver.Get(tok.(*rx.Track))
			ks := curKeys
			rows := make([]view.ForRow, len(ks))
			for i, k := range ks {
				k := k
				rows[i] = view.ForRow{Key: k, Render: func(rc context.Context) view.Node {
					in := &bugfixIssue25Inst{key: k}
					insts = append(insts, in)
					if o, ok := rx.OwnerFromContext(rc); ok && o != nil {
						o.OnCleanup(func() { in.disposed++ })
					}
					switch bugfixIssue25ShapeOf(shape, k) {
					case "frag":
						return &view.FragmentNode{Items: []view.Item{li(k + ".a"), li(k + ".b")}}
					case "cond":
						return &view.FragmentNode{Items: []view.Item{li(k + ".a"), cond(k)}}
					case "condonly":
						return cond(k)
					case "nestedfor":
						return &view.FragmentNode{Items: []view.Item{li(k + ".a"),
							&view.ForNode{Rows: func(view.TrackToken) []view.ForRow {
								return []view.ForRow{{Key: "x", Render: func(context.Context) view.Node { return li(k + ".n") }}}
							}}}}
					}
					return li(k + ".a")
				}}
			}
			return rows
		},
	}

	ul := d.makeDiv("ul")
	if sole {
		mountFor(ctx, rt, ul, js.Undefined(), fn, true)
	} else {
		pre := d.doc.Call("createElement", "b")
		ul.Call("appendChild", pre)
		mountFor(ctx, rt, ul, js.Undefined(), fn, false)
		post := d.doc.Call("createElement", "i")
		ul.Call("appendChild", post)
	}
	flush := func() {
		if bridge {
			rt.flushDOMOps()
		}
	}

	var cur []string
	for step := 0; step < 10; step++ {
		next := append([]string(nil), cur...)
		switch rng.Intn(8) {
		case 0: // insert
			k := alphabet[rng.Intn(len(alphabet))]
			if !slices.Contains(next, k) {
				next = slices.Insert(next, rng.Intn(len(next)+1), k)
			}
		case 1: // remove
			if len(next) > 0 {
				ri := rng.Intn(len(next))
				next = slices.Delete(next, ri, ri+1)
			}
		case 2: // move
			if len(next) > 1 {
				i := rng.Intn(len(next))
				k := next[i]
				next = slices.Delete(next, i, i+1)
				next = slices.Insert(next, rng.Intn(len(next)+1), k)
			}
		case 3: // shuffle
			rng.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
		case 4: // replace all
			next = nil
			for _, k := range alphabet {
				if rng.Intn(2) == 0 {
					next = append(next, k)
				}
			}
		case 5: // clear
			next = nil
		case 6: // random distinct list
			next = nil
			for _, pi := range rng.Perm(len(alphabet))[:rng.Intn(len(alphabet)+1)] {
				next = append(next, alphabet[pi])
			}
		case 7: // duplicate key
			if len(next) > 0 {
				next = slices.Insert(next, rng.Intn(len(next)+1), next[rng.Intn(len(next))])
			}
		}
		// Toggle one conditional, possibly for a key that is not listed.
		if rng.Intn(3) == 0 {
			k := alphabet[rng.Intn(len(alphabet))]
			s := sigFor(k)
			s.Set(!s.Peek())
		}
		if bridge && rng.Intn(3) == 0 && len(next) > 1 {
			// An unflushed intermediate update, then the final one in the same batch.
			curKeys = next[:len(next)-1]
			ver.Set(ver.Peek() + 1)
		}
		curKeys = next
		ver.Set(ver.Peek() + 1)
		flush()

		got := bugfixIssue25DOMText(ul)
		want := bugfixIssue25Want(shape, next, openOf())
		if !slices.Equal(got, want) {
			return fmt.Sprintf("step %d: %v -> %v: DOM text = %v, want %v", step, cur, next, got, want)
		}
		live := 0
		for _, in := range insts {
			if in.disposed > 1 {
				return fmt.Sprintf("step %d: row %q owner disposed %d times, want at most 1", step, in.key, in.disposed)
			}
			if in.disposed == 0 {
				live++
			}
		}
		if live != len(next) {
			return fmt.Sprintf("step %d: %v -> %v: %d live row owners, want %d", step, cur, next, live, len(next))
		}
		cur = next
	}
	curKeys = nil
	ver.Set(ver.Peek() + 1)
	flush()
	for _, in := range insts {
		if in.disposed != 1 {
			return fmt.Sprintf("end: row %q owner disposed %d times, want 1", in.key, in.disposed)
		}
	}
	if got := bugfixIssue25DOMText(ul); len(got) != 0 {
		return fmt.Sprintf("end: DOM text after clear = %v, want none", got)
	}
	return ""
}

// TestBugfixIssue25ForMultiNodeDifferential runs random keyed-list sequences
// over element, fragment, conditional, nested-list and mixed rows, with the
// bridge on and off and sole-child and marker-delimited lists, and compares
// the DOM with the naive model after every edit.
func TestBugfixIssue25ForMultiNodeDifferential(t *testing.T) {
	const sequences = 150
	for _, shape := range bugfixIssue25Shapes {
		for _, bridge := range []bool{false, true} {
			for _, sole := range []bool{true, false} {
				name := fmt.Sprintf("%s/bridge=%v/sole=%v", shape, bridge, sole)
				t.Run(name, func(t *testing.T) {
					for seq := 0; seq < sequences; seq++ {
						seed := int64(seq + 1)
						if msg := bugfixIssue25Run(t, shape, bridge, sole, seed); msg != "" {
							t.Fatalf("seed %d: %s", seed, msg)
						}
					}
				})
			}
		}
	}
}

// TestBugfixIssue25ForRowWithIfReorder is the direct reproduction: a row that
// is a fragment with a conditional keeps its detail with the row when a row is
// inserted before it or the rows are reordered.
func TestBugfixIssue25ForRowWithIfReorder(t *testing.T) {
	type row struct{ ID string }
	tests := []struct {
		name    string
		bridge  bool
		updates [][]row
		want    [][]string
	}{
		{
			name:   "insert before and reorder",
			bridge: false,
			updates: [][]row{
				{{"c"}, {"a"}},
				{{"a"}, {"c"}},
				{{"a"}},
			},
			want: [][]string{
				{"row c", "detail c", "row a", "detail a"},
				{"row a", "detail a", "row c", "detail c"},
				{"row a", "detail a"},
			},
		},
		{
			name:   "insert before and reorder with bridge",
			bridge: true,
			updates: [][]row{
				{{"c"}, {"a"}},
				{{"a"}, {"c"}},
			},
			want: [][]string{
				{"row c", "detail c", "row a", "detail a"},
				{"row a", "detail a", "row c", "detail c"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			if tc.bridge {
				d.installDOMBridge()
			}
			ctx, _, rt := newTestWasmRuntime(t, nil)
			list := rx.NewKeyedList([]row{{"a"}}, func(r row) string { return r.ID })
			open := rx.New(true)
			node := h.Ul(h.For(list, func(rc context.Context, it rx.Read[row], _ rx.Read[int]) h.Node {
				id := it.Peek().ID
				return h.Fragment(
					h.Li(h.T("row "+id)),
					h.If(func(t *rx.Track) bool { return open.Get(t) }, func(context.Context) h.Node {
						return h.Li(h.T("detail " + id))
					}),
				)
			}))
			root := d.makeDiv("root")
			if _, err := mountRootNode(ctx, rt, root, node); err != nil {
				t.Fatal(err)
			}
			for i, upd := range tc.updates {
				list.SetAll(upd)
				if tc.bridge {
					rt.flushDOMOps()
				}
				got := childTexts(root.Get("firstChild"))
				if !slices.Equal(got, tc.want[i]) {
					t.Fatalf("update %d: DOM text = %v, want %v", i, got, tc.want[i])
				}
			}
		})
	}
}
