---
name: adopt-cache-components
description: Adopt explicit, user-scoped app.CacheComponent caching, app.CacheHole partial prerendering with fw export --ppr, tag-based invalidation via app.RevalidateTag and rpc.Revalidate, app.WithProxy before cache, and app.After background tasks.
version: "1.3.0"
---

# Adopt Cache Components and PPR

Use this skill when adding explicit, safe-by-default SSR component caching, partial prerendering (PPR), tag-based revalidation, proxy ordering, and post-response background work.

## When to use

- Expensive SSR subtrees or public catalog fragments are re-rendered on every request.
- Personalized pages need a cached static shell with dynamic request-time holes exported via `fw export --ppr`.
- Mutations via RPC or forms must invalidate cached entries by tag without manual cache-key plumbing.
- Non-critical side effects (audit logs, analytics, webhooks) block HTTP response tail latency.

## Core safety rules

1. **Explicit scope**: Never cache personalized data under a shared key. Attach a per-user or per-tenant scope with `app.WithCacheScope(ctx, userOrSessionScope)`, or explicitly opt into `app.CachePublic()` only for strictly public, non-personalized fragments.
2. **Proxy before cache**: Wrap handlers with `app.WithProxy(fn)` before cache middleware so auth, locale, tenant, and header normalization execute before cache-key derivation and short-circuiting.
3. **Tag every cached unit**: Attach stable invalidation tags matching `[a-zA-Z0-9._:-]+` using `app.CacheTags(...)` and emit matching tags via `app.RevalidateTag(ctx, tags...)` and `rpc.Revalidate(ctx, tags...)`.
4. **Move side effects off the critical path**: Schedule post-response work with `app.After(ctx, fn)` so responses flush immediately.

## Step-by-step workflow

1. Attach `app.WithComponentCache(ctx, cache)` and `app.WithCacheScope(ctx, userID)` on request contexts, wrapping HTTP routes with `app.WithProxy` ahead of caching middleware.
2. Wrap cacheable SSR fragments with `app.CacheComponent(ctx, key, render, opts...)`:
   - Public fragment: pass `app.CachePublic()`, `app.CacheTTL(...)`, and `app.CacheTags(...)`.
   - User- or session-scoped fragment: pass `app.CachePrivate()` (paired with `app.WithCacheScope(ctx, userID)`).
3. Wrap dynamic, request-scoped regions inside otherwise static pages with `app.CacheHole(name, fallback, render)` so the surrounding shell can be prerendered with `fw export --ppr`.
4. In mutating RPC/form handlers, call `app.RevalidateTag(ctx, "tag")` for the server component cache and `rpc.Revalidate(ctx, "tag")` (which emits `X-FW-Revalidate` for connected client `rpc.QueryCache` instances). For HTTP-level `app.RouteCache` middleware, call `app.TagRouteCacheContext(ctx, "tag")` during render and `cache.InvalidateTag("tag")` on mutation.
5. Move post-response audit/notification work into `app.After(ctx, fn)`.
6. Run `fw export --ppr` and verify security/audit checks.

## Before / after

### Before: uncached render, inline side effects, and missing PPR hole

```go
package example

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func dashboardBefore(
	ctx context.Context,
	r *http.Request,
	renderCatalog func(context.Context) h.Node,
	renderCart func(context.Context) h.Node,
	recordView func(),
) h.Node {
	recordView()
	return h.Main(
		renderCatalog(ctx),
		renderCart(ctx),
	)
}
```

### After: explicit cache scope, PPR hole, proxy ordering, tag revalidation, and `app.After`

```go
package example

import (
	"context"
	"net/http"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func wrapWithProxyBeforeCache(next http.Handler) http.Handler {
	proxy := app.WithProxy(func(r *http.Request) app.ProxyDecision {
		if r.URL.Path == "/legacy" {
			return app.ProxyRedirect("/modern", http.StatusMovedPermanently)
		}
		return app.ProxyNext()
	})
	return proxy(next)
}

func dashboardAfter(
	ctx context.Context,
	cache *app.ComponentCache,
	userID string,
	renderCatalog func(context.Context) h.Node,
	renderRecommendations func(context.Context) h.Node,
	renderCart func(context.Context) h.Node,
	recordView func(context.Context),
) h.Node {
	ctx = app.WithComponentCache(ctx, cache)
	ctx = app.WithCacheScope(ctx, userID)

	app.After(ctx, func(bgCtx context.Context) {
		recordView(bgCtx)
	})

	catalog := app.CacheComponent(
		ctx,
		"catalog-grid",
		renderCatalog,
		app.CachePublic(),
		app.CacheTTL(5*time.Minute),
		app.CacheTags("catalog"),
	)

	recs := app.CacheComponent(
		ctx,
		"user-recs",
		renderRecommendations,
		app.CachePrivate(),
		app.CacheTTL(2*time.Minute),
		app.CacheTags("recs:"+userID),
	)

	cart := app.CacheHole(
		"live-cart",
		h.Div(h.Text("Loading cart...")),
		renderCart,
	)

	return h.Main(catalog, recs, cart)
}

func updateCatalogHandler(ctx context.Context) error {
	app.RevalidateTag(ctx, "catalog")
	rpc.Revalidate(ctx, "catalog")
	return nil
}
```

### Existing `app.RouteCache` pairing (HTTP-level SSR cache)

When using HTTP `app.RouteCache` middleware directly:

```go
package example

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func newCatalogRouteCache() *app.RouteCache {
	return app.NewRouteCache(app.RouteCacheConfig{
		DefaultTTL:           60 * time.Second,
		StaleWhileRevalidate: 30 * time.Second,
	})
}

func tagAndInvalidate(ctx context.Context, cache *app.RouteCache) {
	app.TagRouteCacheContext(ctx, "catalog")
	cache.InvalidateTag("catalog")
	rpc.Revalidate(ctx, "catalog")
}
```

## Verification commands

```sh
fw export --ppr
fw audit
fw vet
fw test
```

## References

- [docs/04-routing-ssr-http.md](../../docs/04-routing-ssr-http.md)
- [docs/05-rpc-grpcws-parallel.md](../../docs/05-rpc-grpcws-parallel.md)
- [app/component_cache.go](../../app/component_cache.go)
- [app/proxy.go](../../app/proxy.go)
- [app/after.go](../../app/after.go)
- [app/ssr_cache_native.go](../../app/ssr_cache_native.go)
- [rpc/revalidate.go](../../rpc/revalidate.go)
