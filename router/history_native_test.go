//go:build !js || !wasm

package router

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func TestHistoryControllerDisposeBlocksFurtherOps(t *testing.T) {
	mux := New()
	mux.Handle("/", func(context.Context, *Context) h.Node { return h.T("home") })
	mux.Handle("/next", func(context.Context, *Context) h.Node { return h.T("next") })
	mux.Handle("/third", func(context.Context, *Context) h.Node { return h.T("third") })

	rc := NewContext(mux, Location{Path: "/"})
	commits := 0
	hc := newHistoryController(mux, rc, context.Background(), func(_ *MatchResult, _ h.Node) {
		commits++
	})

	hc.commit(Location{Path: "/next"}, &MatchResult{}, h.T("next"), navConfig{})
	if hc.idx != 1 || len(hc.entries) != 2 || commits != 1 {
		t.Fatalf("unexpected state before dispose: idx=%d entries=%v commits=%d", hc.idx, hc.entries, commits)
	}

	hc.dispose()
	if !hc.disposed {
		t.Fatal("expected hc.disposed == true after dispose()")
	}

	// Late history operations after dispose must be no-ops.
	hc.back()
	if hc.idx != 1 {
		t.Fatalf("disposed historyController.back() mutated idx to %d", hc.idx)
	}
	hc.recordQueryOnly(Location{Path: "/next", RawQuery: "a=1"}, navConfig{})
	if len(hc.entries) != 2 {
		t.Fatalf("disposed historyController.recordQueryOnly() mutated entries to %v", hc.entries)
	}
	hc.commit(Location{Path: "/third"}, &MatchResult{}, h.T("third"), navConfig{})
	if len(hc.entries) != 2 || commits != 1 {
		t.Fatalf("disposed historyController.commit() mutated state: entries=%v commits=%d", hc.entries, commits)
	}
	// Reset idx to 0 to also confirm forward() is ignored when disposed.
	hc.idx = 0
	hc.forward()
	if hc.idx != 0 {
		t.Fatalf("disposed historyController.forward() mutated idx to %d", hc.idx)
	}
}

func TestHistoryControllerEntriesBoundedOver600Navigations(t *testing.T) {
	mux := New()
	mux.Handle("/", func(context.Context, *Context) h.Node { return h.T("home") })
	mux.Handle("/p/{id}", func(context.Context, *Context) h.Node { return h.T("page") })

	rc := NewContext(mux, Location{Path: "/"})
	hc := newHistoryController(mux, rc, context.Background(), nil)
	defer hc.dispose()

	for i := 0; i < 600; i++ {
		path := "/p/a"
		if i%2 == 1 {
			path = "/p/b"
		}
		hc.commit(Location{Path: path}, &MatchResult{}, h.T("p"), navConfig{})
	}
	if len(hc.entries) > maxHistoryEntries {
		t.Fatalf("history entries grew unboundedly: got %d, want <= %d", len(hc.entries), maxHistoryEntries)
	}
	if hc.idx != len(hc.entries)-1 {
		t.Fatalf("idx = %d, want %d", hc.idx, len(hc.entries)-1)
	}
}
