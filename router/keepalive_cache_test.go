package router_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestKeepAliveCacheIncludeExcludeMatching(t *testing.T) {
	cache := router.NewKeepAliveCache(
		router.KeepAliveInclude("/board", "/stats/*", "/admin/**", "/users/*/profile"),
		router.KeepAliveExclude("/admin", "/stats/debug"),
		router.KeepAliveMax(3),
	)

	cases := []struct {
		pattern string
		want    bool
	}{
		{"/board", true},
		{"/board/details", true},
		{"/boards", false},
		{"/stats", true},
		{"/stats/daily", true},
		{"/stats/daily/v2", true},
		{"/stats/debug", false}, // Exclude overrides Include
		{"/stats/debug/raw", false},
		{"/admin", false}, // Exclude overrides Include
		{"/admin/users", false},
		{"/admin/users/1", false},
		{"/users/42/profile", true},
		{"/users/42/settings", false},
		{"/settings", false},
		{"/", false},
	}

	for _, tc := range cases {
		if got := cache.Matches(tc.pattern); got != tc.want {
			t.Errorf("Matches(%q) = %v, want %v", tc.pattern, got, tc.want)
		}
	}

	// Default Include (empty) caches everything except Exclude.
	allExcept := router.NewKeepAliveCache(router.KeepAliveExclude("/login", "/"))
	if !allExcept.Matches("/board") {
		t.Fatal("expected empty Include to match /board")
	}
	if allExcept.Matches("/login") {
		t.Fatal("expected Exclude /login to reject /login")
	}
	if allExcept.Matches("/{$}") {
		t.Fatal("expected Exclude / to reject /{$}")
	}
	if !allExcept.Matches("/stats") {
		t.Fatal("expected Exclude / not to reject /stats")
	}

	// Non-positive Max falls back to default (5).
	defCache := router.NewKeepAliveCache(router.KeepAliveMax(0))
	if defCache.Max() != 5 {
		t.Fatalf("default Max = %d, want 5", defCache.Max())
	}
}

func TestKeepAliveCacheStatePreservationAndLifecycleCounts(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())

	m := router.New(router.WithKeepAliveCache(
		router.KeepAliveInclude("/board", "/stats"),
		router.KeepAliveExclude("/stats"),
	))

	var (
		boardRenders     int
		boardActivates   int
		boardDeactivates int
		boardCleanups    int
		boardCount       *rx.Signal[int]
		boardNode        h.Node

		statsRenders     int
		statsActivates   int
		statsDeactivates int
		statsCleanups    int

		lastNode h.Node
	)

	m.Handle("/board", func(pageCtx context.Context, _ *router.Context) h.Node {
		boardRenders++
		boardCount = rx.New(1)
		router.OnActivate(pageCtx, func() { boardActivates++ })
		router.OnDeactivate(pageCtx, func() { boardDeactivates++ })
		rx.OnCleanup(pageCtx, func() { boardCleanups++ })
		boardNode = h.Div(h.ID("board"), h.TextInt(boardCount.Get))
		return boardNode
	})

	// Even with per-route KeepAlive(), KeepAliveExclude("/stats") must take precedence.
	m.Handle("/stats", func(pageCtx context.Context, _ *router.Context) h.Node {
		statsRenders++
		router.OnActivate(pageCtx, func() { statsActivates++ })
		router.OnDeactivate(pageCtx, func() { statsDeactivates++ })
		rx.OnCleanup(pageCtx, func() { statsCleanups++ })
		return h.Div(h.ID("stats"))
	}, router.KeepAlive())

	rc := m.Bind(ctx, "/start", func(_ *router.MatchResult, node h.Node) {
		lastNode = node
	})

	// /board mount
	rc.Navigate("/board")
	if boardRenders != 1 || boardActivates != 1 || boardDeactivates != 0 || boardCleanups != 0 {
		t.Fatalf("after /board: renders=%d act=%d deact=%d clean=%d", boardRenders, boardActivates, boardDeactivates, boardCleanups)
	}
	boardCount.Set(42)

	// /board -> /stats: /board deactivated & preserved; /stats mounted.
	rc.Navigate("/stats")
	if boardDeactivates != 1 || boardCleanups != 0 {
		t.Fatalf("after /stats: board deact=%d clean=%d, want 1,0", boardDeactivates, boardCleanups)
	}
	if statsRenders != 1 || statsActivates != 1 || statsCleanups != 0 {
		t.Fatalf("after /stats: stats renders=%d act=%d clean=%d", statsRenders, statsActivates, statsCleanups)
	}

	// /stats -> /board: /stats excluded so deactivated + disposed; /board restored without re-render!
	rc.Navigate("/board")
	if statsDeactivates != 1 || statsCleanups != 1 {
		t.Fatalf("excluded /stats not disposed: deact=%d clean=%d, want 1,1", statsDeactivates, statsCleanups)
	}
	if boardRenders != 1 || boardActivates != 2 || boardDeactivates != 1 || boardCleanups != 0 {
		t.Fatalf("after return /board: renders=%d act=%d deact=%d clean=%d, want 1,2,1,0",
			boardRenders, boardActivates, boardDeactivates, boardCleanups)
	}
	if lastNode != boardNode {
		t.Fatal("expected cached /board node to be restored")
	}
	if boardCount.Peek() != 42 {
		t.Fatalf("boardCount = %d, want 42", boardCount.Peek())
	}

	// Revisit excluded /stats: must re-run page constructor.
	rc.Navigate("/stats")
	if statsRenders != 2 {
		t.Fatalf("excluded /stats should re-render: renders=%d, want 2", statsRenders)
	}

	// Full cleanup on root owner dispose.
	owner.Dispose()
	if boardDeactivates != 2 || boardCleanups != 1 {
		t.Fatalf("after dispose: board deact=%d clean=%d, want 2,1", boardDeactivates, boardCleanups)
	}
	if statsDeactivates != 2 || statsCleanups != 2 {
		t.Fatalf("after dispose: stats deact=%d clean=%d, want 2,2", statsDeactivates, statsCleanups)
	}
}

func TestKeepAliveCacheLRUEvictionAndFullDispose(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())

	m := router.New(router.WithKeepAliveCache(
		router.KeepAliveMax(2),
	))

	type routeStats struct {
		renders     int
		activates   int
		deactivates int
		cleanups    int
		owner       *rx.Owner
		val         *rx.Signal[int]
	}
	stats := map[string]*routeStats{
		"/a": {},
		"/b": {},
		"/c": {},
		"/d": {},
	}
	var evictedOrder []string

	for _, path := range []string{"/a", "/b", "/c", "/d"} {
		p := path
		m.Handle(p, func(pageCtx context.Context, _ *router.Context) h.Node {
			st := stats[p]
			st.renders++
			st.owner, _ = rx.OwnerFromContext(pageCtx)
			st.val = rx.New(st.renders * 10)
			router.OnActivate(pageCtx, func() { st.activates++ })
			router.OnDeactivate(pageCtx, func() { st.deactivates++ })
			rx.OnCleanup(pageCtx, func() {
				st.cleanups++
				evictedOrder = append(evictedOrder, p)
			})
			return h.Div(h.ID(p))
		})
	}

	rc := m.Bind(ctx, "/start", func(*router.MatchResult, h.Node) {})

	// /a -> /b -> /c: inactive cache = [/a, /b] (size 2 == Max)
	rc.Navigate("/a")
	rc.Navigate("/b")
	rc.Navigate("/c")
	if len(evictedOrder) != 0 {
		t.Fatalf("unexpected eviction at capacity 2: %v", evictedOrder)
	}
	if stats["/a"].owner.Disposed() || stats["/b"].owner.Disposed() {
		t.Fatal("expected /a and /b owners to remain alive at inactive count 2")
	}

	// Touch /a (restore from cache): inactive cache becomes [/b, /c] (/b is now LRU!).
	rc.Navigate("/a")
	if stats["/a"].renders != 1 || stats["/a"].activates != 2 {
		t.Fatalf("expected /a cache hit, got renders=%d act=%d", stats["/a"].renders, stats["/a"].activates)
	}
	if len(evictedOrder) != 0 {
		t.Fatalf("unexpected eviction on cache hit: %v", evictedOrder)
	}

	// Navigate to /d: /a pushed to inactive -> [/b, /c, /a] -> evicts /b!
	rc.Navigate("/d")
	assertSliceEqual(t, "evicted after /d", evictedOrder, []string{"/b"})
	if !stats["/b"].owner.Disposed() {
		t.Fatal("expected LRU entry /b owner to be disposed")
	}
	if stats["/c"].owner.Disposed() || stats["/a"].owner.Disposed() || stats["/d"].owner.Disposed() {
		t.Fatal("expected /c, /a, and active /d to remain alive")
	}

	// Returning to evicted /b re-renders fresh; pushes /d -> inactive [/c, /a, /d] -> evicts /c!
	rc.Navigate("/b")
	if stats["/b"].renders != 2 {
		t.Fatalf("expected evicted /b to re-render, got renders=%d", stats["/b"].renders)
	}
	assertSliceEqual(t, "evicted after revisit /b", evictedOrder, []string{"/b", "/c"})
	if !stats["/c"].owner.Disposed() {
		t.Fatal("expected LRU entry /c owner to be disposed")
	}

	// Dispose root owner: remaining active (/b) and cached (/a, /d) must all clean up with zero leaks.
	owner.Dispose()
	for _, p := range []string{"/a", "/b", "/c", "/d"} {
		st := stats[p]
		if !st.owner.Disposed() {
			t.Fatalf("route %s owner leaked after root dispose", p)
		}
		if st.cleanups != st.renders {
			t.Fatalf("route %s cleanups=%d != renders=%d", p, st.cleanups, st.renders)
		}
		if st.deactivates != st.activates {
			t.Fatalf("route %s deactivates=%d != activates=%d", p, st.deactivates, st.activates)
		}
	}
}

func TestKeepAliveCacheParamSignalsUpdateOnRestore(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New(router.WithKeepAliveCache(
		router.KeepAliveInclude("/users/*"),
		router.KeepAliveMax(2),
	))

	var (
		renders   int
		activates int
		idSig     rx.Getter[string]
		pageRC    *router.Context
		pathWatch string
	)
	m.Handle("/users/{id}", func(pageCtx context.Context, rc *router.Context) h.Node {
		renders++
		pageRC = rc
		idSig = rx.At(rc.PathValue, "id")
		router.OnActivate(pageCtx, func() { activates++ })
		return h.Div(h.ID("user"))
	})
	m.Handle("/other", func(context.Context, *router.Context) h.Node {
		return h.Div(h.ID("other"))
	})

	rc := m.Bind(ctx, "/start", func(*router.MatchResult, h.Node) {})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		pathWatch = rc.Path(tr)
	})
	rc.Navigate("/users/alice")
	if renders != 1 || idSig(rx.Untracked()) != "alice" || pathWatch != "/users/alice" || pageRC.PeekPathValue("id") != "alice" {
		t.Fatalf("initial /users/alice: renders=%d id=%q pathWatch=%q pageParam=%q", renders, idSig(rx.Untracked()), pathWatch, pageRC.PeekPathValue("id"))
	}

	rc.Navigate("/other")
	rc.Navigate("/users/bob")
	if renders != 1 {
		t.Fatalf("expected cached /users/{id} without re-render, got renders=%d", renders)
	}
	if activates != 2 {
		t.Fatalf("expected activates=2, got %d", activates)
	}
	if idSig(rx.Untracked()) != "bob" || pathWatch != "/users/bob" || pageRC.PeekPathValue("id") != "bob" {
		t.Fatalf("expected updated location/param signals on restore, got id=%q pathWatch=%q pageParam=%q", idSig(rx.Untracked()), pathWatch, pageRC.PeekPathValue("id"))
	}
}
