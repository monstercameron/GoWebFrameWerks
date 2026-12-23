package router

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue253AppEffectOnLiveLocation verifies that an app-level effect
// tracking the live router location observes held query updates and that a
// navigation triggered by it during CommitMatch supersedes the initial page.
func TestBugfixIssue253AppEffectOnLiveLocation(t *testing.T) {
	t.Run("app effect appends query behind held build query", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		mux := New()
		builds := 0
		mux.Handle("/page", func(ctx context.Context, rc *Context) h.Node {
			builds++
			rc.SetQuery("x", "1", WithReplace(), WithScroll(false))
			return h.P(h.T("page"))
		})
		rc := mux.Bind(ctx, "/page", nil)

		var seen []string
		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
			loc := rc.Location(tr)
			seen = append(seen, loc.Path+"?"+loc.RawQuery)
			if loc.Pattern == "/page" && rc.PeekQuery("y") == "" {
				rc.SetQuery("y", "2", WithReplace(), WithScroll(false))
			}
		})

		res, err := mux.Resolve(WithContext(ctx, rc), "/page")
		if err != nil {
			t.Fatal(err)
		}
		pageOwner := owner.NewChild()
		res.SetPageOwner(pageOwner)
		if _, err := res.Render(rx.WithOwner(ctx, pageOwner)); err != nil {
			t.Fatal(err)
		}
		rt := owner.Runtime()
		rxinternal.BeginMount(rt)
		rc.CommitMatch(res)
		rxinternal.EndMount(rt)

		if builds != 1 {
			t.Fatalf("builds = %d, want 1", builds)
		}
		if got := rc.Location(rx.Untracked()).RawQuery; got != "x=1&y=2" {
			t.Fatalf("query = %q, want x=1&y=2", got)
		}
		if len(seen) == 0 || seen[len(seen)-1] != "/page?x=1&y=2" {
			t.Fatalf("app effect seen = %q, want last /page?x=1&y=2", seen)
		}
	})

	t.Run("app effect navigating away during CommitMatch wins", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var mounted []string
		mux := New()
		activated := false
		mux.Handle("/page", func(ctx context.Context, rc *Context) h.Node {
			rc.SetQuery("x", "1", WithReplace(), WithScroll(false))
			OnActivate(ctx, func() { activated = true })
			return h.P(h.T("page"))
		})
		mux.Handle("/other", func(context.Context, *Context) h.Node {
			return h.P(h.T("other"))
		})
		rc := mux.Bind(ctx, "/page", func(res *MatchResult, _ h.Node) {
			mounted = append(mounted, res.Location.Path)
		})

		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
			if rc.Location(tr).Pattern == "/page" {
				rc.Navigate("/other")
			}
		})

		res, err := mux.Resolve(WithContext(ctx, rc), "/page")
		if err != nil {
			t.Fatal(err)
		}
		pageOwner := owner.NewChild()
		res.SetPageOwner(pageOwner)
		if _, err := res.Render(rx.WithOwner(ctx, pageOwner)); err != nil {
			t.Fatal(err)
		}
		rt := owner.Runtime()
		rxinternal.BeginMount(rt)
		rc.CommitMatch(res)
		rxinternal.EndMount(rt)

		if activated {
			t.Fatalf("superseded /page OnActivate fired, want skipped")
		}
		if res.Context == rc {
			t.Fatalf("superseded res.Context == live rc, want request scope so caller skips mount")
		}
		if loc := rc.Location(rx.Untracked()); loc.Path != "/other" || loc.RawQuery != "" {
			t.Fatalf("location = %q ? %q, want /other without query", loc.Path, loc.RawQuery)
		}
		if !slices.Equal(mounted, []string{"/other"}) {
			t.Fatalf("mounted = %q, want [/other]", mounted)
		}
	})
}

// TestBugfixIssue253PrefetchDoesNotHold verifies that prefetch request scopes
// have no page owner and therefore never hold navigations.
func TestBugfixIssue253PrefetchDoesNotHold(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var prefetchHeld bool
	mux := New()
	mux.Handle("/start", func(context.Context, *Context) h.Node { return h.P(h.T("start")) })
	mux.Handle("/target", func(context.Context, *Context) h.Node { return h.P(h.T("target")) },
		WithPrefetch(func(_ context.Context, prc *Context) error {
			prefetchHeld = prc.holdNavigation("/target", func() {})
			return nil
		}))
	rc := mux.Bind(ctx, "/start", nil)
	Prefetch(WithContext(ctx, rc), "/target")
	if prefetchHeld {
		t.Fatalf("prefetch scope held navigation, want false")
	}
}

// TestBugfixIssue253SSRUnchanged verifies that resolving and rendering without a
// bound client router (as SSR does) never holds navigations.
func TestBugfixIssue253SSRUnchanged(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var held bool
	mux := New()
	mux.Handle("/page", func(_ context.Context, rc *Context) h.Node {
		held = rc.holdNavigation("/page", func() {})
		return h.P(h.T(rc.PeekQuery("x")))
	})
	res, err := mux.Resolve(ctx, "/page?x=42")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Render(ctx); err != nil {
		t.Fatal(err)
	}
	if held {
		t.Fatalf("SSR context held navigation, want false")
	}
}

// TestBugfixIssue253ConcurrentHoldAndCommit exercises holdNavigation and
// CommitMatch concurrently to guard against data races and lock inversions.
func TestBugfixIssue253ConcurrentHoldAndCommit(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	mux := New()
	mux.Handle("/page", func(context.Context, *Context) h.Node { return h.P(h.T("page")) })
	rc := mux.Bind(ctx, "/page", nil)

	res, err := mux.Resolve(WithContext(ctx, rc), "/page")
	if err != nil {
		t.Fatal(err)
	}
	pageOwner := owner.NewChild()
	res.SetPageOwner(pageOwner)
	scope := res.Context
	if _, err := res.Render(rx.WithOwner(ctx, pageOwner)); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 32 {
			scope.SetQuery("x", "1", WithReplace(), WithScroll(false))
		}
	}()
	go func() {
		defer wg.Done()
		rc.CommitMatch(res)
	}()
	wg.Wait()

	if got := rc.PeekQuery("x"); got != "1" {
		t.Fatalf("query x = %q, want 1", got)
	}
}
