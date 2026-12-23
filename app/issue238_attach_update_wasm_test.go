//go:build js && wasm

package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Issue #238: h.Key is a list of one row, and a list built the rows of an update
// away from the page. OnMount hooks below such a row ran there, and an entrance
// animation that starts on a detached element never plays, so the content stayed
// invisible.
func TestIssue238MountHooksOfUpdatedRowsSeeThePage(t *testing.T) {
	env := installFakeBrowserDOM(t)
	env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))

	var mu sync.Mutex
	var log []string
	probe := func(name string) h.Item {
		return h.OnMount(func(_ context.Context, el *h.ElRef) {
			v, _ := el.JS()
			mu.Lock()
			defer mu.Unlock()
			if domConnected(env, v) {
				log = append(log, name+" in page")
			} else {
				log = append(log, name+" detached")
			}
		})
	}
	always := func(*rx.Track) bool { return true }
	inner := func(name string) h.Node {
		return h.If(always, func(context.Context) h.Node { return h.Span(probe(name)) })
	}

	key := rx.New(0)
	rows := rx.NewKeyedListEqual([]string{"a", "b"}, func(s string) string { return s }, func(x, y string) bool { return x == y })
	row := func(prefix string) func(context.Context, rx.Read[string], rx.Read[int]) h.Node {
		return func(_ context.Context, r rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Div(probe(prefix+r.Peek()), inner(prefix+"in "+r.Peek()))
		}
	}
	var appRT *rx.Runtime
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		appRT, _ = rx.RuntimeFromContext(ctx)
		return h.Div(
			h.Div(h.Key(key.Get, func(_ context.Context, _ int) h.Node {
				return h.Div(probe("key"), h.Key(key.Get, func(context.Context, int) h.Node { return h.Div(inner("key in key")) }))
			})),
			h.Div(h.For(rows, row("sole "))),
			h.Div(h.Span(), h.For(rows, row("mixed ")), h.Span()),
		)
	})

	mounted := make(chan struct{})
	a := New(mux, WithOnMount(func(context.Context) { close(mounted) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.MountContext(ctx, "#app") }()
	select {
	case <-mounted:
	case <-time.After(10 * time.Second):
		t.Fatal("app did not mount")
	}

	steps := []struct {
		name string
		do   func()
		want []string // hooks that must have run, in any order
	}{
		{"h.Key changes", func() { key.Set(1) }, []string{"key", "key in key"}},
		{"rows appended", func() { rows.Append("c") }, []string{"sole c", "sole in c", "mixed c", "mixed in c"}},
		{"a row inserted and others moved", func() { rows.SetAll([]string{"d", "c", "a", "b"}) }, []string{"sole d", "sole in d", "mixed d", "mixed in d"}},
		{"every row replaced", func() { rows.SetAll([]string{"x", "y"}) }, []string{"sole x", "sole in x", "mixed y", "mixed in y"}},
		{"cleared and filled", func() { rows.Clear(); appRT.Flush(); rows.SetAll([]string{"z"}) }, []string{"sole z", "sole in z", "mixed z", "mixed in z"}},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			mu.Lock()
			log = nil
			mu.Unlock()
			s.do()
			appRT.Flush()
			mu.Lock()
			defer mu.Unlock()
			for _, l := range log {
				if strings.HasSuffix(l, "detached") {
					t.Errorf("OnMount ran before its element was in the page: %s", l)
				}
			}
			for _, w := range s.want {
				if !slices.Contains(log, w+" in page") {
					t.Errorf("no hook %q in the page, got %v", w, log)
				}
			}
		})
	}
}
