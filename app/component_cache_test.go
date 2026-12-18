//go:build !js || !wasm

package app

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func TestComponentCacheUserIsolationAndStats(t *testing.T) {
	cache := NewComponentCache(16)
	var renders atomic.Int64

	renderProfile := func(name string) func(context.Context) h.Node {
		return func(_ context.Context) h.Node {
			renders.Add(1)
			return h.Div(h.T("hello " + name))
		}
	}

	ctxA := WithCacheScope(WithComponentCache(context.Background(), cache), "user-A")
	ctxB := WithCacheScope(WithComponentCache(context.Background(), cache), "user-B")
	ctxPublicLiteral := WithCacheScope(WithComponentCache(context.Background(), cache), "public")

	outA1 := RenderNodeSSR(ctxA, CacheComponent(ctxA, "profile", renderProfile("Alice"), CacheTags("profiles")), nil, nil, nil)
	outA2 := RenderNodeSSR(ctxA, CacheComponent(ctxA, "profile", renderProfile("Alice-2"), CacheTags("profiles")), nil, nil, nil)
	outB1 := RenderNodeSSR(ctxB, CacheComponent(ctxB, "profile", renderProfile("Bob"), CacheTags("profiles")), nil, nil, nil)

	if outA1 != "<div>hello Alice</div>" || outA2 != "<div>hello Alice</div>" {
		t.Fatalf("unexpected user-A output: %q / %q", outA1, outA2)
	}
	if outB1 != "<div>hello Bob</div>" {
		t.Fatalf("cross-user leak or wrong user-B output: %q", outB1)
	}

	// A private user literally named "public" must not collide with CachePublic().
	outPub := RenderNodeSSR(ctxA, CacheComponent(ctxA, "profile", renderProfile("PUBLIC-SHARED"), CachePublic()), nil, nil, nil)
	outPrivLiteral := RenderNodeSSR(ctxPublicLiteral, CacheComponent(ctxPublicLiteral, "profile", renderProfile("LiteralPublicUser")), nil, nil, nil)
	if outPub != "<div>hello PUBLIC-SHARED</div>" {
		t.Fatalf("unexpected public output: %q", outPub)
	}
	if outPrivLiteral != "<div>hello LiteralPublicUser</div>" {
		t.Fatalf("private scope \"public\" collided with CachePublic: %q", outPrivLiteral)
	}

	if got := renders.Load(); got != 4 {
		t.Fatalf("expected 4 renders (A miss, B miss, public miss, literal-public miss), got %d", got)
	}

	st := cache.Stats()
	if st.Hits != 1 || st.Misses != 4 || st.Entries != 4 || st.BypassedUnscoped != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestComponentCacheUnscopedPrivateBypass(t *testing.T) {
	cache := NewComponentCache(8)
	var renders atomic.Int64

	ctx := WithComponentCache(context.Background(), cache)
	out1 := RenderNodeSSR(ctx, CacheComponent(ctx, "secret", func(_ context.Context) h.Node {
		n := renders.Add(1)
		if n == 1 {
			return h.Span(h.T("secret-1"))
		}
		return h.Span(h.T("secret-2"))
	}), nil, nil, nil)
	out2 := RenderNodeSSR(ctx, CacheComponent(ctx, "secret", func(_ context.Context) h.Node {
		n := renders.Add(1)
		if n == 1 {
			return h.Span(h.T("secret-1"))
		}
		return h.Span(h.T("secret-2"))
	}), nil, nil, nil)

	if out1 != "<span>secret-1</span>" || out2 != "<span>secret-2</span>" {
		t.Fatalf("expected unscoped private component to bypass cache, got %q and %q", out1, out2)
	}
	if got := renders.Load(); got != 2 {
		t.Fatalf("expected 2 renders, got %d", got)
	}

	st := cache.Stats()
	if st.BypassedUnscoped != 2 || st.Entries != 0 {
		t.Fatalf("expected BypassedUnscoped=2 Entries=0, got %+v", st)
	}

	// Clearing inherited scope with empty string also forces bypass.
	clearedCtx := WithCacheScope(WithCacheScope(ctx, "user-A"), "   ")
	if _, ok := CacheScopeFromContext(clearedCtx); ok {
		t.Fatalf("expected empty scope to clear CacheScopeFromContext")
	}
	_ = RenderNodeSSR(clearedCtx, CacheComponent(clearedCtx, "secret", func(_ context.Context) h.Node {
		renders.Add(1)
		return h.Span(h.T("secret-3"))
	}, CachePrivate()), nil, nil, nil)
	if st := cache.Stats(); st.BypassedUnscoped != 3 {
		t.Fatalf("expected BypassedUnscoped=3 after cleared scope, got %+v", st)
	}
}

func TestComponentCachePublicSharingAndRevalidateTag(t *testing.T) {
	cache := NewComponentCache(8)
	var renders atomic.Int64

	ctxA := WithCacheScope(WithComponentCache(context.Background(), cache), "user-A")
	ctxB := WithComponentCache(context.Background(), cache) // unscoped still hits CachePublic

	out1 := RenderNodeSSR(ctxA, CacheComponent(ctxA, "nav", func(_ context.Context) h.Node {
		renders.Add(1)
		return h.Nav(h.T("v1"))
	}, CachePublic(), CacheTags("layout", "nav")), nil, nil, nil)
	out2 := RenderNodeSSR(ctxB, CacheComponent(ctxB, "nav", func(_ context.Context) h.Node {
		renders.Add(1)
		return h.Nav(h.T("v2"))
	}, CachePublic(), CacheTags("layout", "nav")), nil, nil, nil)

	if out1 != "<nav>v1</nav>" || out2 != "<nav>v1</nav>" {
		t.Fatalf("expected shared public entry v1, got %q / %q", out1, out2)
	}
	if renders.Load() != 1 {
		t.Fatalf("expected 1 render before invalidation, got %d", renders.Load())
	}

	removed := RevalidateTag(ctxA, "layout", "nav")
	if removed != 1 {
		t.Fatalf("expected 1 distinct entry removed, got %d", removed)
	}
	if st := cache.Stats(); st.Invalidations != 1 || st.Entries != 0 {
		t.Fatalf("unexpected stats after invalidation: %+v", st)
	}

	out3 := RenderNodeSSR(ctxB, CacheComponent(ctxB, "nav", func(_ context.Context) h.Node {
		renders.Add(1)
		return h.Nav(h.T("v3"))
	}, CachePublic(), CacheTags("layout")), nil, nil, nil)
	if out3 != "<nav>v3</nav>" {
		t.Fatalf("expected refreshed v3 after tag invalidation, got %q", out3)
	}
}

func TestComponentCacheTTLExpiryAndLRUEviction(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := NewComponentCache(2)
	cache.now = func() time.Time { return now }

	ctx := WithCacheScope(WithComponentCache(context.Background(), cache), "user-1")

	RenderNodeSSR(ctx, CacheComponent(ctx, "k1", func(_ context.Context) h.Node { return h.T("v1") }, CacheTTL(5*time.Second)), nil, nil, nil)
	RenderNodeSSR(ctx, CacheComponent(ctx, "k2", func(_ context.Context) h.Node { return h.T("v2") }, CacheTTL(30*time.Second)), nil, nil, nil)
	// Touch k1 so k2 is LRU, then insert k3 to evict k2.
	RenderNodeSSR(ctx, CacheComponent(ctx, "k1", func(_ context.Context) h.Node { return h.T("v1-new") }, CacheTTL(5*time.Second)), nil, nil, nil)
	RenderNodeSSR(ctx, CacheComponent(ctx, "k3", func(_ context.Context) h.Node { return h.T("v3") }, CacheTTL(30*time.Second)), nil, nil, nil)

	st := cache.Stats()
	if st.Evictions != 1 || st.Entries != 2 {
		t.Fatalf("expected 1 LRU eviction and 2 entries, got %+v", st)
	}

	// Advance past k1 TTL; k1 should re-render.
	now = now.Add(6 * time.Second)
	out := RenderNodeSSR(ctx, CacheComponent(ctx, "k1", func(_ context.Context) h.Node { return h.T("v1-expired") }, CacheTTL(5*time.Second)), nil, nil, nil)
	if out != "v1-expired" {
		t.Fatalf("expected expired k1 to re-render, got %q", out)
	}
}

func TestComponentCacheNoCacheInContext(t *testing.T) {
	ctx := context.Background()
	out := RenderNodeSSR(ctx, CacheComponent(ctx, "x", func(_ context.Context) h.Node {
		return h.P(h.T("direct"))
	}), nil, nil, nil)
	if out != "<p>direct</p>" {
		t.Fatalf("expected direct render without cache in ctx, got %q", out)
	}
}

func TestCacheHoleInsideAndOutsideComponentCache(t *testing.T) {
	cache := NewComponentCache(8)
	ctx := WithComponentCache(context.Background(), cache)

	shellNode := CacheComponent(ctx, "page-shell", func(_ context.Context) h.Node {
		return h.Div(
			h.Header(h.T("Static Header")),
			CacheHole(`stats" --><script>`, h.Span(h.T("Loading...")), func(_ context.Context) h.Node {
				return h.Span(h.T("Live 42"))
			}),
		)
	}, CachePublic())

	shellHTML := RenderNodeSSR(ctx, shellNode, nil, nil, nil)

	// Verify exact marker format compatible with builder.BuildPPRShell.
	reHole := regexp.MustCompile(`<!--fw:ppr:hole name="([^"]+)"-->(.*?)<!--/fw:ppr:hole-->`)
	m := reHole.FindStringSubmatch(shellHTML)
	if m == nil {
		t.Fatalf("expected PPR hole marker in cached shell, got %q", shellHTML)
	}
	if strings.Contains(m[1], `"`) || strings.Contains(m[1], `-->`) || strings.Contains(m[1], `<script>`) {
		t.Fatalf("expected hole name to be escaped, got %q", m[1])
	}
	if m[2] != "<span>Loading...</span>" {
		t.Fatalf("expected fallback HTML inside hole, got %q", m[2])
	}
	if strings.Contains(shellHTML, "Live 42") {
		t.Fatalf("cached shell must not bake dynamic hole content: %q", shellHTML)
	}

	// Outside CacheComponent, CacheHole renders its live render(ctx) directly.
	liveHTML := RenderNodeSSR(ctx, CacheHole("stats", h.Span(h.T("Loading...")), func(c context.Context) h.Node {
		return h.Span(h.T("Live 42"))
	}), nil, nil, nil)
	if !strings.Contains(liveHTML, "<span>Live 42</span>") {
		t.Fatalf("expected live content outside CacheComponent, got %q", liveHTML)
	}
	if strings.Contains(liveHTML, "fw:ppr:hole") {
		t.Fatalf("unexpected PPR hole marker outside CacheComponent, got %q", liveHTML)
	}

	// Unscoped private CacheComponent bypasses cache and therefore renders CacheHole live.
	bypassHTML := RenderNodeSSR(ctx, CacheComponent(ctx, "priv-shell", func(_ context.Context) h.Node {
		return CacheHole("stats", h.Span(h.T("Loading...")), func(_ context.Context) h.Node {
			return h.Span(h.T("Live Unscoped"))
		})
	}), nil, nil, nil)
	if !strings.Contains(bypassHTML, "<span>Live Unscoped</span>") || strings.Contains(bypassHTML, "fw:ppr:hole") {
		t.Fatalf("expected unscoped bypass to render hole live, got %q", bypassHTML)
	}
}
