package router_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestIssue280SetQueriesAtomic(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	m := router.New()
	commits := 0
	m.Handle("/items", func(context.Context, *router.Context) h.Node { return h.T("items") })
	rc := m.Bind(rootCtx, "/items?q=foo&status=open&page=3#top", func(*router.MatchResult, h.Node) {
		commits++
	})
	commits = 0

	// Update sort+dir and delete status+page atomically in one navigation.
	rc.SetQueries(map[string]string{
		"status": "",
		"page":   "",
		"sort":   "name",
		"dir":    "asc",
	})
	loc := rc.Location(rx.Untracked())
	if loc.RawQuery != "q=foo&dir=asc&sort=name" {
		t.Fatalf("RawQuery = %q, want %q", loc.RawQuery, "q=foo&dir=asc&sort=name")
	}
	if loc.Hash != "top" {
		t.Fatalf("Hash = %q, want %q", loc.Hash, "top")
	}
	if commits != 1 {
		t.Fatalf("expected 1 atomic commit, got %d", commits)
	}

	// No-op SetQueries skips navigating.
	rc.SetQueries(map[string]string{
		"q":      "foo",
		"dir":    "asc",
		"sort":   "name",
		"absent": "",
	})
	if commits != 1 {
		t.Fatalf("no-op SetQueries triggered commit: got %d, want 1", commits)
	}
}
