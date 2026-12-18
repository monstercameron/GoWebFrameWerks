---
name: adopt-instant-nav
description: Adopt instant navigation patterns including router.PrefetchOnIntent, router.WithKeepAliveCache, router.AsModalFrom, route loading/error/not-found slots, h.Activity, and router.LastNavTiming.
version: "1.3.0"
---

# Adopt Instant Navigation

Use this skill when making client-side navigation feel instantaneous while preserving view state, modal overlays, explicit route boundary states, and navigation timing telemetry.

## When to use

- Links wait for click before fetching route data or lazy Wasm bundles.
- Switching between tabs or workspace routes resets scroll position, filter state, or form drafts.
- Detail views need to open as intercepted modals from a list page while remaining full pages on direct navigation.
- Routes lack consistent loading, error, or not-found slots, or you need measured navigation latency via `router.LastNavTiming`.

## Step-by-step workflow

1. **Prefetch on intent**: Attach `router.PrefetchOnIntent(ctx, path)` (hover/focus) or `router.PrefetchOnViewport(ctx, path)` to navigation links so route loaders and lazy binaries warm before click.
2. **Keep hot routes alive**: Add `router.WithKeepAliveCache(router.KeepAliveInclude(...), router.KeepAliveExclude(...), router.KeepAliveMax(n))` to your `router.Mux` so frequently revisited routes preserve their `*rx.Owner` and DOM state with bounded LRU eviction.
3. **Preserve off-screen UI state**: Wrap tabbed panels or drawers with `h.Activity` (eager mount) or `h.ActivityLazy` (mount on first show) so hidden panels toggle `hidden` and `inert` (Strict CSP safe, no inline styles) without destroying signals.
4. **Intercept contextual modals**: Mark detail routes with `router.AsModalFrom(parentPatterns...)` so in-app navigation from the list opens a modal overlay while hard reloads render the standalone page.
5. **Define route boundary slots**: Attach `router.WithLoadingSlot`, `router.WithErrorSlot`, and `router.WithNotFoundSlot` as `router.RouteOption`s for predictable pending, failure, and missing-resource UX.
6. **Measure real navigation latency**: Read `router.LastNavTiming(rc, t)` (or `router.NavHistory(rc)`) in tests, telemetry, or diagnostics to inspect `TotalMs`, `CodeLoadMs`, `DataLoadMs`, `RenderMs`, `PrefetchHit`, and `Bottleneck`.

## Before / after

### Before: cold clicks, torn-down views, and no boundary slots

```go
package example

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func navBefore(listPage router.Handler, itemPage router.Handler) *router.Mux {
	mux := router.NewMux()
	mux.Handle("/items", listPage)
	mux.Handle("/items/{id}", itemPage)
	return mux
}

func linkBefore(href string, label string) h.Node {
	return h.A(h.Href(href), h.Text(label))
}
```

### After: prefetch on intent, LRU KeepAlive cache, modal interception, boundary slots, `h.Activity`, and timing

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func navAfter(
	listPage router.Handler,
	itemPage router.Handler,
	loadingView func(context.Context) h.Node,
	errorView func(context.Context, error) h.Node,
	notFoundView func(context.Context) h.Node,
) *router.Mux {
	mux := router.NewMux(
		router.WithKeepAliveCache(
			router.KeepAliveInclude("/items", "/dashboard"),
			router.KeepAliveExclude("/checkout/**"),
			router.KeepAliveMax(5),
		),
	)
	mux.Handle(
		"/items",
		listPage,
		router.WithLoadingSlot(loadingView),
		router.WithErrorSlot(errorView),
		router.WithNotFoundSlot(notFoundView),
	)
	mux.Handle(
		"/items/{id}",
		itemPage,
		router.AsModalFrom("/items"),
		router.WithLoadingSlot(loadingView),
		router.WithErrorSlot(errorView),
		router.WithNotFoundSlot(notFoundView),
	)
	return mux
}

func linkAfter(ctx context.Context, href string, label string) h.Node {
	return h.A(
		h.Href(href),
		router.PrefetchOnIntent(ctx, href),
		h.Text(label),
	)
}

func tabbedWorkspace(
	activeTab *rx.Signal[string],
	renderOverview func(context.Context) h.Node,
	renderLogs func(context.Context) h.Node,
) h.Node {
	return h.Div(
		h.Activity(func(t *rx.Track) bool {
			return activeTab.Get(t) == "overview"
		}, renderOverview),
		h.ActivityLazy(func(t *rx.Track) bool {
			return activeTab.Get(t) == "logs"
		}, renderLogs),
	)
}

func lastNavSummary(rc *router.Context, t *rx.Track) (float64, string) {
	timing := router.LastNavTiming(rc, t)
	return timing.TotalMs, timing.Bottleneck
}
```

## Notes

- Inside an `h.Activity` or `h.ActivityLazy` subtree, read `h.ActivityVisible(ctx)` to pause polling or animations while the panel is hidden.
- `router.KeepAliveExclude` always takes precedence over `router.KeepAliveInclude` and per-route `router.KeepAlive()`.
- For typed routes, call `route.PrefetchOnIntent(ctx, params)` instead of building path strings manually.

## Verification commands

```sh
fw vet --perf
fw test
fw check
```

## References

- [docs/04-routing-ssr-http.md](../../docs/04-routing-ssr-http.md)
- [router/instant_nav.go](../../router/instant_nav.go)
- [router/modal_route.go](../../router/modal_route.go)
- [router/route_slots.go](../../router/route_slots.go)
- [router/keepalive_cache.go](../../router/keepalive_cache.go)
- [router/prefetch.go](../../router/prefetch.go)
- [h/activity.go](../../h/activity.go)
