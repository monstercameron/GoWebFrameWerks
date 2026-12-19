//go:build js && wasm

package router

import (
	"context"
	"slices"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func saveJSGlobal(t *testing.T, name string) {
	t.Helper()
	g := js.Global()
	prev := g.Get(name)
	t.Cleanup(func() {
		g.Set(name, prev)
	})
}

func TestBugfixHistoryWasmForwardTruncation(t *testing.T) {
	saveJSGlobal(t, "window")
	js.Global().Set("window", js.Undefined())

	mux := New()
	mux.Handle("/", func(context.Context, *Context) h.Node { return h.T("home") })
	mux.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
	mux.Handle("/b", func(context.Context, *Context) h.Node { return h.T("b") })
	mux.Handle("/c", func(context.Context, *Context) h.Node { return h.T("c") })

	rc := NewContext(mux, Location{Path: "/"})
	hc := newHistoryController(mux, rc, context.Background(), nil)
	t.Cleanup(hc.dispose)

	t.Run("commit truncates forward stack after back", func(t *testing.T) {
		hc.commit(Location{Path: "/a"}, nil, nil, navConfig{})
		hc.commit(Location{Path: "/b"}, nil, nil, navConfig{})
		// Simulate back to /a (idx=1).
		hc.commit(Location{Path: "/a"}, nil, nil, navConfig{fromHistory: true, historyIdx: 1})
		hc.commit(Location{Path: "/c"}, nil, nil, navConfig{})

		want := []string{"/", "/a", "/c"}
		if !slices.Equal(hc.entries, want) || hc.idx != 2 {
			t.Fatalf("got entries=%v idx=%d, want entries=%v idx=2", hc.entries, hc.idx, want)
		}
	})

	t.Run("recordQueryOnly truncates forward stack after back", func(t *testing.T) {
		hc2 := newHistoryController(mux, NewContext(mux, Location{Path: "/"}), context.Background(), nil)
		t.Cleanup(hc2.dispose)

		hc2.recordQueryOnly(Location{Path: "/", RawQuery: "p=1"}, navConfig{})
		hc2.recordQueryOnly(Location{Path: "/", RawQuery: "p=2"}, navConfig{})
		hc2.recordQueryOnly(Location{Path: "/", RawQuery: "p=1"}, navConfig{fromHistory: true, historyIdx: 1})
		hc2.recordQueryOnly(Location{Path: "/", RawQuery: "p=3"}, navConfig{})

		want := []string{"/", "/?p=1", "/?p=3"}
		if !slices.Equal(hc2.entries, want) || hc2.idx != 2 {
			t.Fatalf("got entries=%v idx=%d, want entries=%v idx=2", hc2.entries, hc2.idx, want)
		}
	})
}
