//go:build js && wasm

package app

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue25HydLi is the SSR markup of a plain row element with its text.
func bugfixIssue25HydLi(text string) string {
	return `<li data-r="1">` + text + `</li>`
}

// bugfixIssue25HydRow is the SSR markup of the row for key k in the given
// shape. Scope numbers follow the server renderer: a row's dynamic children
// are numbered from 0 under the row scope "0:K:<key>".
func bugfixIssue25HydRow(shape, k string, open bool) string {
	s := "0:K:" + k
	switch bugfixIssue25ShapeOf(shape, k) {
	case "el":
		return bugfixIssue25HydLi(k + ".a")
	case "frag":
		return bugfixIssue25HydLi(k+".a") + bugfixIssue25HydLi(k+".b")
	case "cond":
		var sb strings.Builder
		sb.WriteString(bugfixIssue25HydLi(k + ".a"))
		sb.WriteString("<!--$" + s + ".0-->")
		if open {
			sb.WriteString(bugfixIssue25HydLi(k + ".c"))
		}
		sb.WriteString("<!--/" + s + ".0-->")
		return sb.String()
	case "condonly":
		var sb strings.Builder
		sb.WriteString("<!--$" + s + ".0-->")
		if open {
			sb.WriteString(bugfixIssue25HydLi(k + ".c"))
		}
		sb.WriteString("<!--/" + s + ".0-->")
		return sb.String()
	case "nestedfor":
		return bugfixIssue25HydLi(k+".a") +
			"<!--$" + s + ".0-->" +
			"<!--$" + s + ".0:K:x-->" + bugfixIssue25HydLi(k+".n") + "<!--/" + s + ".0:K-->" +
			"<!--/" + s + ".0-->"
	}
	return bugfixIssue25HydLi(k + ".a")
}

// bugfixIssue25HydSSR returns the server markup of a keyed list of rows for
// the key list keys and the open state of each conditional.
func bugfixIssue25HydSSR(shape string, keys []string, open map[string]bool) string {
	var sb strings.Builder
	sb.WriteString("<ul><!--$0-->")
	for _, k := range keys {
		sb.WriteString("<!--$0:K:" + k + "-->")
		sb.WriteString(bugfixIssue25HydRow(shape, k, open[k]))
		sb.WriteString("<!--/0:K-->")
	}
	sb.WriteString("<!--/0--></ul>")
	return sb.String()
}

// bugfixIssue25HydEdit returns the next key list for one random edit.
func bugfixIssue25HydEdit(rng *rand.Rand, cur []string) []string {
	alphabet := bugfixIssue25Keys()
	next := append([]string(nil), cur...)
	switch rng.Intn(6) {
	case 0: // insert before a random row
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
	case 4: // clear
		next = nil
	case 5: // random distinct list
		next = nil
		for _, pi := range rng.Perm(len(alphabet))[:rng.Intn(len(alphabet)+1)] {
			next = append(next, alphabet[pi])
		}
	}
	return next
}

// bugfixIssue25HydRun hydrates server markup for a random list, then runs
// random edits with the conditionals toggled and compares the DOM text with
// the naive model after every step. It returns a non-empty description of the
// first failure, or "" when the sequence passes.
func bugfixIssue25HydRun(t *testing.T, shape string, seed int64) string {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	alphabet := bugfixIssue25Keys()
	d := newFakeDOM(t)
	if seed%2 == 0 {
		d.installDOMBridge()
	}
	var reported []error
	a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
	ctx, _, rt := newTestWasmRuntime(t, a)

	var curKeys []string
	ver := rx.New(0)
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

	// Initial list: a random non-empty subset in random order, each conditional
	// open or closed at random. The markup is adopted by hydration.
	perm := rng.Perm(len(alphabet))[:1+rng.Intn(4)]
	for _, pi := range perm {
		curKeys = append(curKeys, alphabet[pi])
	}
	for _, k := range alphabet {
		sigFor(k).Set(rng.Intn(2) == 0)
	}
	root := d.makeDiv("hyd-root")
	root.Set("innerHTML", bugfixIssue25HydSSR(shape, curKeys, openOf()))
	if err := hydrateRoot(ctx, rt, root, &view.ElementNode{Tag: "ul", Items: []view.Item{fn}}); err != nil {
		return fmt.Sprintf("hydrateRoot: %v", err)
	}
	if len(reported) > 0 {
		return fmt.Sprintf("hydration reported %d error(s), first: %v", len(reported), reported[0])
	}
	ul := root.Get("firstChild")

	cur := slices.Clone(curKeys)
	if got, want := bugfixIssue25DOMText(ul), bugfixIssue25Want(shape, cur, openOf()); !slices.Equal(got, want) {
		return fmt.Sprintf("after hydration: DOM text = %v, want %v", got, want)
	}
	flush := func() {
		if seed%2 == 0 {
			rt.flushDOMOps()
		}
	}
	for step := 0; step < 10; step++ {
		next := bugfixIssue25HydEdit(rng, cur)
		if rng.Intn(3) == 0 {
			k := alphabet[rng.Intn(len(alphabet))]
			s := sigFor(k)
			s.Set(!s.Peek())
		}
		curKeys = next
		ver.Set(ver.Peek() + 1)
		flush()
		if len(reported) > 0 {
			return fmt.Sprintf("step %d: reported %d error(s), first: %v", step, len(reported), reported[0])
		}
		got := bugfixIssue25DOMText(ul)
		want := bugfixIssue25Want(shape, next, openOf())
		if !slices.Equal(got, want) {
			return fmt.Sprintf("step %d: %v -> %v: DOM text = %v, want %v", step, cur, next, got, want)
		}
		cur = next
	}
	return ""
}

// TestBugfixIssue25HydratedMultiNodeRowsDifferential hydrates keyed lists of
// multi-node rows (fragments, conditionals, nested lists) and checks the DOM
// text against the naive model after random edits, including conditional
// toggles followed by moves and removals.
func TestBugfixIssue25HydratedMultiNodeRowsDifferential(t *testing.T) {
	const sequences = 80
	for _, shape := range bugfixIssue25Shapes {
		t.Run(shape, func(t *testing.T) {
			for seq := 0; seq < sequences; seq++ {
				seed := int64(seq + 1)
				if msg := bugfixIssue25HydRun(t, shape, seed); msg != "" {
					t.Fatalf("seed %d: %s", seed, msg)
				}
			}
		})
	}
}
