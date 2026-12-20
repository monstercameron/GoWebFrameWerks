//go:build js && wasm

package app

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestAttachGate(t *testing.T) {
	t.Run("runs at once when no mount is in progress", func(t *testing.T) {
		rt := &wasmRuntime{}
		ran := false
		rt.afterAttach(func() { ran = true })
		if !ran {
			t.Fatal("hook did not run at once outside a mount")
		}
	})

	t.Run("holds hooks until the outermost mount ends, in order", func(t *testing.T) {
		rt := &wasmRuntime{}
		var got []string
		rt.beginBuild()
		rt.afterAttach(func() { got = append(got, "outer-1") })
		rt.beginBuild()
		rt.afterAttach(func() { got = append(got, "inner") })
		rt.endBuild(true)
		if len(got) != 0 {
			t.Fatalf("hooks ran before the outermost mount ended: %v", got)
		}
		rt.afterAttach(func() { got = append(got, "outer-2") })
		rt.endBuild(true)
		if want := []string{"outer-1", "inner", "outer-2"}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("a hook that mounts more content flushes it on its own", func(t *testing.T) {
		rt := &wasmRuntime{}
		var got []string
		rt.beginBuild()
		rt.afterAttach(func() {
			got = append(got, "first")
			rt.beginBuild()
			rt.afterAttach(func() { got = append(got, "nested") })
			rt.endBuild(true)
			got = append(got, "after nested")
		})
		rt.endBuild(true)
		if want := []string{"first", "nested", "after nested"}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("a panicking mount drops its hooks and leaves the gate usable", func(t *testing.T) {
		rt := &wasmRuntime{}
		ran := false
		func() {
			defer func() { _ = recover() }()
			rt.beginBuild()
			ok := false
			defer func() { rt.endBuild(ok) }()
			rt.afterAttach(func() { ran = true })
			panic("render failed")
		}()
		if ran {
			t.Fatal("a hook of a half-built tree ran")
		}
		if rt.attach.depth != 0 || len(rt.attach.queue) != 0 {
			t.Fatalf("gate not reset: depth %d, queued %d", rt.attach.depth, len(rt.attach.queue))
		}
		rt.afterAttach(func() { ran = true })
		if !ran {
			t.Fatal("hooks stopped running after a panicking mount")
		}
	})
}

// domConnected reports whether el is under the fake document body.
func domConnected(env *fakeBrowserEnv, el js.Value) bool {
	for cur := el; !cur.IsNull() && !cur.IsUndefined(); cur = cur.Get("parentNode") {
		if cur.Equal(env.body.jsVal) {
			return true
		}
	}
	return false
}

// OnMount hooks of elements that a conditional or a list builds while a page is
// first mounted must see their element in the page, not in a tree that is still
// being assembled: a Web Animation started on a detached element never plays.
func TestMountHooksSeeTheElementInThePage(t *testing.T) {
	env := installFakeBrowserDOM(t)
	env.body.appendChild(env.newNode(1, "div", "").setAttr("id", "app"))

	var mu sync.Mutex
	connected := map[string]bool{}
	probe := func(name string) h.Item {
		return h.OnMount(func(_ context.Context, el *h.ElRef) {
			v, _ := el.JS()
			mu.Lock()
			connected[name] = domConnected(env, v)
			mu.Unlock()
		})
	}

	rows := rx.NewKeyedListEqual([]string{"a", "b"}, func(s string) string { return s }, func(x, y string) bool { return x == y })
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(probe("root"),
			h.If(func(*rx.Track) bool { return true }, func(context.Context) h.Node {
				return h.Div(probe("if"), h.If(func(*rx.Track) bool { return true }, func(context.Context) h.Node {
					return h.Span(probe("nested if"))
				}))
			}),
			h.Div(h.For(rows, func(_ context.Context, row rx.Read[string], _ rx.Read[int]) h.Node {
				return h.Div(probe("row "+row.Peek()), h.Span(probe("row child "+row.Peek())))
			})),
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

	mu.Lock()
	defer mu.Unlock()
	want := map[string]bool{
		"root": true, "if": true, "nested if": true,
		"row a": true, "row child a": true, "row b": true, "row child b": true,
	}
	if !reflect.DeepEqual(connected, want) {
		t.Fatalf("hook saw its element in the page: got %v, want %v", connected, want)
	}
}
