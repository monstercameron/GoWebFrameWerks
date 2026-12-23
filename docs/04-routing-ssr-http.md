# 04 — Routing, SSR & HTTP

GoWebFrameWerks pairs a Go 1.22+ `net/http.ServeMux`-aligned client/server router (`router`) with an all-in-one SSR, streaming Suspense, hydration, and HTTP/2+3 runtime (`app`). One route tree drives both server HTML rendering and client-side navigation.

---

## Routing (`router`)

Create a router with `router.New(opts...)`. Supported `MuxOption`s:

- `router.WithViewTransition()` — wraps client navigations in the browser View Transitions API when available, and makes the SSR document emit `@view-transition { navigation: auto; }` so full page loads animate too.
- `router.WithA11yFocus()` — moves focus cleanly on route transitions.
- `router.WithHashMode()` — uses `#/path` hash routing for static hosts without SPA rewrites (cannot be combined with SSR; doing so raises `FW-ROUTER-HASH-WITH-SSR`).

A client navigation that changes only the `#fragment` of the current route (for example `<a href="/#pricing">` on `/`) scrolls to the element with that id, and clicking the same link again scrolls again. `router.WithScroll(false)` turns that off, and browser back and forward keep the saved position.

`rc.SetQuery` keeps the scroll position, also when the address has a fragment: it changes a filter, a tab or an open record on the page being read. `router.WithScroll(true)` makes it scroll, to the fragment if there is one and to the top otherwise. The same option makes `rc.Navigate` to the page that is already open scroll to the top. A page function, or an `rx.Effect` that it creates, may call `rc.SetQuery` too: the page is built once, and the change takes effect when it is on screen.

### Go 1.22+ ServeMux Precedence, Orthogonal Layouts & Prefixes

Route patterns follow `net/http.ServeMux` precedence (`/items/{id}`, `/files/{path...}`, exact `/{$}`). Ambiguous overlapping patterns fail fast at registration with `FW-ROUTER-CONFLICT`.

`Layout` and `Prefix` are **orthogonal** — a layout can wrap routes without changing URLs, and a prefix can group URLs without forcing a layout:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Item struct {
	ID   string
	Sort string
}

func buildApp() *app.App {
	mux := router.New(router.WithViewTransition(), router.WithA11yFocus())

	mux.NotFound(func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.H1(h.T("404 — Not Found")))
	})
	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.Main(h.H1(h.T("Error")), h.P(h.T(err.Error())))
	})

	mux.Layout(rootLayout, func(r *router.Mux) {
		r.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
			return h.Section(head.Title("Home"), h.H1(h.T("Welcome")))
		})

		// Blocking loader + KeepAlive + query-param revalidation:
		r.Handle(
			"/items/{id}",
			router.Loaded(
				func(_ context.Context, rc *router.Context) (Item, error) {
					return Item{ID: rc.PeekPathValue("id"), Sort: rc.PeekQuery("sort")}, nil
				},
				func(_ context.Context, _ *router.Context, data rx.Read[Item]) h.Node {
					return h.Article(
						h.H1(h.Text(func(t *rx.Track) string { return "Item " + data.Get(t).ID })),
					)
				},
			),
			router.KeepAlive(),
			router.RevalidateOnQuery("sort"),
		)

		// Route prefix + guard:
		r.Prefix("/admin", func(admin *router.Mux) {
			admin.HandleIndex(
				func(_ context.Context, _ *router.Context) h.Node {
					return h.H1(h.T("Admin Panel"))
				},
				router.WithGuard(func(_ context.Context, rc *router.Context) router.GuardResult {
					if rc.PeekQuery("role") != "admin" {
						return router.SafeLocalRedirect("/login", "/", 302)
					}
					return router.Allow()
				}),
			)
		})
	})

	return app.New(mux)
}

func rootLayout(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
	return h.Div(
		head.TitleTemplate("%s | Demo"),
		h.Nav(
			router.Link("/", h.T("Home")),
			router.Link("/items/42?sort=asc", h.T("Item 42")),
		),
		outlet,
	)
}
```

### Guards, Redirects & Reactive Navigation

- **Guard results:** `router.Allow()`, `router.Deny(err)` (if `err` implements `HTTPStatus() int`, SSR responds with that exact HTTP status), `router.SafeLocalRedirect(target, fallback, status)` (prevents open redirects), and `router.ExternalRedirect(rawURL, status)`. Cyclic redirects stop at depth 8 with `FW-ROUTER-REDIRECT-LOOP`. In the browser a local redirect replaces the current history entry with the target, including its query and fragment (hash mode keeps no fragment). This holds for a navigation and for the first page load, client-rendered or hydrated, so the address bar shows the target and Back skips the old address.
- **Unsaved changes guard:** Register `router.OnBeforeLeave(ctx, func(to router.Location) bool { ... })` inside a component to prompt before leaving.
- **Reactive links, lookup & params:** Retrieve the active `*router.Context` anywhere in a component subtree with `router.From(ctx)`. Use `router.Link(href, items...)`, `router.Active(ctx, "/items", false)`, `rx.At(rc.PathValue, "id")`, `rx.At(rc.Query, "sort")`, `rc.Navigate("/next", router.WithReplace())`, `rc.SetQuery("sort", "desc")`, `rc.Back()`, and `rc.Forward()`.
- **Reading the location in a page function:** `rc.Location(t)`, `rc.Path(t)`, `rc.PathValue(t, k)`, `rc.Query(t, k)`, `rc.QueryAll(t, k)`, `rc.IsModal(t)` and `rc.ModalBackgroundPath(t)` return the values of the page that is being built, and they are tracked. So `rx.NewResourceSource(ctx, func(t *rx.Track) string { return rc.Location(t).RawQuery }, load)` loads once for the page and again after each navigation on the same route that changes the query. One navigation is one change: a computation that follows several of these runs once for it and sees either the old address or the new one, never `from` of one and `to` of the other.
- **Targets without a path:** `router.Link`, `rc.Navigate`, `router.Go`, `router.Replace` and `router.Prefetch` read a target that starts with `?` or `#` as a browser does, relative to the current address. On `/budgets?month=1`, `?open=7` is `/budgets?open=7` and `#notes` is `/budgets?month=1#notes`; the empty target is the current page without its fragment. A shared row can link to `?open=<id>` without knowing its page. The rendered `href` is the full address, in SSR too, and follows the location. (Outside hash mode a link to `#notes` keeps `#notes`, which the browser resolves to the same place.) Such a link is on the page it is shown on, so it always has `aria-current="page"`.
- **Adding to the query:** the query of a target replaces the current one. With `rc.Navigate("?open=7", router.WithMergeQuery())` or `router.LinkWith("?open=7", router.LinkOptions{MergeQuery: true}, ...)` the other parameters stay, so a record opens over a list and the list keeps its filters. The target's value replaces every current value of its name, and `?open=` removes the parameter.
- **How the page was reached:** `rc.Arrival()` returns `router.ArrivedFirst`, `ArrivedByLink` (a link or `Navigate`), `ArrivedByHistory` (Back or Forward) or `ArrivedByReload`. Read it in the page function, for example to play an opening animation once and not on Back or after a refresh. A change of only the query keeps the value. The server always answers `ArrivedFirst`, so use it for motion, focus and analytics, not for content.
- **Sticky query parameters:** `router.New(router.StickyQuery("mode", "utm_*"))` keeps those query parameters across in-app navigations. Names ending in `*` match a prefix, and repeated values are kept. A `router.Link` renders the sticky parameters into its `href` (SSR and the client agree, and the href follows the query), and `rc.Navigate`, `router.Go`, `rc.SetQuery` and guard redirects add them when the target does not set the key. The target's own value wins. `router.Prefetch` adds them as well. External URLs, other schemes, hash-only links and back/forward entries are never changed. Opt out with `router.WithoutStickyQuery()` on a navigation or `router.LinkOptions{NoStickyQuery: true}` on a link.
- **Component lifecycle:** `router.Page` and `router.LoadedPage` wrap structs implementing `router.Component` (`Render(ctx) h.Node`), preserving component instances cleanly with `router.KeepAlive()`.
- **Multi-binary route splitting:** Use `router.LazyBinary(cfg)`, `router.PrefetchBinary(wasmURL)`, and `router.WriteHandoff` / `router.ConsumeHandoff` (guarded by `router.ValidateLazyBinaryURL`) to transition cleanly into standalone split `.wasm` binaries while preserving session handoff state (see [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md)).

See [examples/05-router-layouts-guards/ui.go](../examples/05-router-layouts-guards/ui.go) for a complete multi-layout example.

---

## Application Wiring & SSR (`app`)

Construct a shared full-stack application with `app.New(mux, opts...)`, or boot directly on the client with `app.Mount(selector, rootFn, opts...)` (single-component `app.Mount("#app", MyApp)` or router-backed `app.Mount("#app", nil, app.WithRouter(mux), app.WithOnMount(fn))`).

### Shared `app.Option`s

| Option | Purpose |
| --- | --- |
| `app.WithRouter(mux)` | Attach a `*router.Mux` when using `app.Mount("#app", nil, app.WithRouter(mux))` or `app.New(nil, app.WithRouter(mux))`. |
| `app.WithOnMount(fn)` | Run a callback synchronously right after initial DOM mount or hydration completes (for example, `app.WithOnMount(devtools.Install)`). |
| `app.WithDocument(fn)` | Customize the outer `<html>` shell (`app.DefaultDocument` is used by default). |
| `app.WithGlobalCSS(rules...)` | Attach `css.Reset`, `css.RootVars`, `css.Theme`, `css.Keyframes`, `css.FontFace`. |
| `app.WithExternalCSS()` | Move the global and token CSS into a content-hashed, immutable, gzip-precompressed stylesheet at `/_fw/assets/app.<hash>.css`, linked before the inline `<style>`. Off by default. |
| `app.WithRPC(reg)` | Bind a shared `*rpc.Registry` for SSR in-process dispatch and `/_fw/rpc/*` HTTP routing. |
| `app.WithParallel(pool)` | Attach a `*parallel.Pool` for same-binary Web Workers / native worker pool. |
| `app.WithI18n(cfg)` | Enable request-scoped locale negotiation and RTL direction (`i18n.Config`). |
| `app.WithFlags(provider)` | Inject a `flags.Provider` for feature-flag evaluation. |
| `app.WithBuildHash(hash)` | Pin the build fingerprint checked during hydration (`FW-HYDRATE-VERSION-SKEW`). |
| `app.WithOnError(fn)` | Central server/client error observation hook. |
| `app.WithExternalCSSAbove(minBytes)` | As `WithExternalCSS`, but only when the global CSS is at least `minBytes` raw bytes; smaller CSS stays inline. |

### External global stylesheet (`app.WithExternalCSS`)

By default every page inlines its global and token rules in one `<style>`, so a page with a large theme pays for those bytes on every load and no CDN can cache them. `app.WithExternalCSS` serves them from one hashed sheet instead:

```go
mux := router.New()
a := app.New(mux,
	app.WithGlobalCSS(css.RootVars(css.VarDecl{Name: "--accent", Value: "#111"})),
	app.WithExternalCSS(), // or app.WithExternalCSSAbove(8 << 10) to keep small sheets inline
)
_ = a
```

The sheet is named by its bytes, so a changed rule gets a new URL. It is served with `Cache-Control: public, max-age=31536000, immutable`, gzip when the client accepts it, and a `<link rel="stylesheet">` that comes before the inline `<style>`, so the browser loads it before first paint. Component CSS stays inline. The external sheet works with the strict CSP (`style-src 'self'`), hydration, client-side navigation and streaming. The sheet is held in memory by the build that renders the page. A page rendered by an older build links a sheet name the new build no longer serves, so during an overlapping (rolling) deploy those pages lose their global styles until they reload. Leave the option off for apps that run overlapping builds, or deploy them with the page and sheet served by the same build.

### Three SSR Modes (`app.WithSSRMode`)

1. **`app.SSRStream` (Default):** Flushes the HTML shell, `<head>`, and synchronous content immediately, then streams deferred `h.Suspense` / `h.Await` chunks concurrently before `</body>` (bounded by `app.WithStreamTimeout`). Add `app.WithPreWasmStreamSwap()` to allow streamed chunks to swap into place even before `app.wasm` finishes booting.
2. **`app.SSRBuffered`:** Buffers the entire rendered HTML document (useful for static generation or responses that must inspect status/headers after full render).
3. **`app.SSRCSR`:** Serves a minimal shell HTML document without executing route components on the server (required when using `router.WithHashMode()`).

> **Streaming Header & Head Rules:** Once the shell flushes in `app.SSRStream`, cookies/headers and `<head>` tags can no longer be mutated. Calling `rpc.SetCookie` / `rpc.ResponseHeader` after flush fails with `FW-SSR-HEADERS-FLUSHED`, calling `head.*` inside a deferred `Suspense` branch fails with `FW-SSR-HEAD-FLUSHED`, and chunk failures surface cleanly as `FW-SSR-STREAM-ERR`.

### Reading the Request During SSR (`app.Cookie`, `app.Header`, `rpc.Cookie`)

The context a component renders with derives from the request context passed to `RenderToString` or `RenderToStream` (the HTTP handler passes `r.Context()`), so values middleware puts there are visible during render. The request itself is also attached, so the same component can read its data on both sides of the wire:

- `app.Cookie(ctx, name) (string, bool)` reads a request cookie during SSR and `document.cookie` in the browser. HttpOnly cookies are invisible in the browser.
- `app.Header(ctx, name) (string, bool)` reads a request header during SSR. In the browser it reports `false`, since request headers exist only on the server. Multiple values come back joined with `", "`. `Host` is not readable here; it is already part of the route cache key.
- `storage.Cookie`, `storage.CookieSignal` and `storage.StoredSignal` read the request's cookies during SSR (see [06 — Browser Platform](06-browser-platform-motion-i18n.md#server-side-storage-is-per-request-webstorage)).
- Inside an RPC handler, `rpc.CallFromContext(ctx)` returns a copy of the `*rpc.Call` (its `Headers` are never nil and are independent of the request), `rpc.Cookie(ctx, name) (*http.Cookie, bool)` returns a request cookie, and `rpc.RequestHeader(ctx, key) string` returns a request header. They behave the same over HTTP, SSR dispatch, forms, and streams. Like `rpc.SetCookie`, they are native-only.

All of these report false or empty outside a request. The buffered and streamed renders and the RPC dispatch read the same request data.

**Route cache:** `app.RouteCache` keys anonymous responses by host and URI only. A render that reads a cookie or header through `app.Cookie`, `app.Header`, `rpc.Cookie`, `rpc.RequestHeader` or `rpc.CallFromContext` is not stored, so one visitor's page is never served to another. Such a render is still returned to the visitor who made it, and routes that read nothing stay cacheable. Reads through `storage.Cookie` and the cookie signals are not tracked. They are safe with the default key, because anonymous requests carry no cookies and cookie-bearing requests are keyed by their cookies or not cached. A custom `keyFunc` must therefore include the cookies the page reads. The cache cannot see reads made through `r.Header` directly, so a custom key must cover those too.

---

### Public Files, Cache Policy & Revalidation (`app.WithPublicFiles`, `app.PublicCache`)

`app.WithPublicFiles(fsys)` serves files from `fsys` at the same path, except the
framework's own namespace, `index.html`, source maps and symbol maps. Each file gets
a strong `ETag` derived from its content and a `Last-Modified` when the file system
reports a modification time (`embed.FS` does not). A matching `If-None-Match` gets a
`304` with no body. `If-Modified-Since`, `HEAD` and `Range` with `If-Range` follow the
standard rules. A gzip response carries its own tag with a `-gzip` suffix, and a
conditional request with either tag matches the same content.

By default a public file is sent with `Cache-Control: public, max-age=0, must-revalidate`,
so every navigation costs a revalidation. Pass `app.PublicCache` to choose the header
per path:

```go
package example

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

func newPublicHandler(a *app.App, assets fs.FS) http.Handler {
	return a.Handler(
		app.WithPublicFiles(assets),
		app.PublicCache(func(path string) string {
			if strings.HasPrefix(path, "/fonts/") || strings.HasPrefix(path, "/img/") {
				return "public, max-age=604800, stale-while-revalidate=86400"
			}
			return "" // keep the default
		}),
	)
}
```

Use a long `max-age` only for files whose URL changes when their content does, or
where a stale copy for that long is acceptable. The public files are not fingerprinted,
so a changed file under the same URL is served from the browser cache until the
`max-age` runs out.

### Build-time prerender (`fw export`, SSR pages on the static target)

A site with no per-visitor data can be rendered once at build time. Build the client first, then export:

```sh
fw build --profile release
fw export --target static --ssr --out export
```

The command builds `app.serverPkg`, starts it on a loopback port that it passes as `ADDR` and `PORT`, and asks `app.Handler` to render each page. The app needs no new code for its static routes. The server must serve through `app.Handler` and listen on `ADDR` or `PORT`. Anything the server needs to start, such as a database, it needs during the export too.

| Written | Content |
| --- | --- |
| `<route>/index.html`, `404.html`, `<locale>/404.html` | The rendered pages |
| `_fw/assets/`, public files | What the pages load |
| `.br` and `.gz` siblings | For every text, script and Wasm file |
| `fw-prerender.json` | The status and headers of each page, for a server or CDN to replay |

**Routes.** Every registered pattern without a wildcard is exported, and a leading `{lang}` or `{locale}` is filled from the i18n locales. Other dynamic routes are skipped with a warning until the app lists their paths:

```go
var _ = app.WithStaticPaths(func(context.Context) ([]string, error) {
	return []string{"/posts/hello", "/posts/goodbye"}, nil
})
```

Pass that option to `app.New`. A listed path that answers 404 fails the export.

**What is not exported.** A page that reads a cookie or header (`app.Cookie`, `app.Header`), sets a cookie, or is marked `private` or `no-store` is skipped with a warning and stays live. So is a route that answers 401 or 403. A redirect is recorded in the manifest only. Data that a loader takes from anywhere else is frozen at export time.

**Content-Security-Policy.** The export has no per-request nonce and no `fw-request-id` meta. Inline scripts that the framework emitted are allowed by `'sha256-…'` hashes, so `script-src` holds no nonce. Style elements carry one nonce per build, listed in `style-src` with their hashes, so styles added by the client still apply. That nonce is public.

**404 pages.** Each locale's `NotFound` page is rendered under two made-up paths. If it shows the path, or differs between them, it is exported as the client-rendered shell, and the browser renders it for the real location.

**Serving it from the app.** `app.WithPrerendered` serves the exported pages with their headers, `ETag`/304 and the precompressed siblings, and renders everything else live: paths that were not exported, URLs with a query string, and on an i18n app requests that negotiate another locale.

```go
package main

import (
	"embed"
	"io/fs"
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

//go:embed all:dist all:export
var files embed.FS

func main() {
	dist, _ := fs.Sub(files, "dist")
	export, _ := fs.Sub(files, "export")
	a := app.New(nil)
	handler := a.Handler(app.WithAssets(dist), app.WithPrerendered(export))
	log.Fatal(app.ListenAndServe(os.Getenv("ADDR"), handler))
}
```

An export made for another client build is ignored with a warning. A change to server content alone does not change the build hash, so export after every build. On a static host instead, apply the manifest's headers with the host's own configuration. Server islands, RPC calls and other dynamic endpoints need a server.

## Hydration & Browser Execution

On the client (`//go:build js && wasm`), `a.Mount("#app")` (or `a.MountContext(ctx, "#app")`) inspects the mount root:

- **Hydration path:** If SSR markup is present and the build hash matches, GoWebFrameWerks performs an O(N) `TreeWalker` pass that adopts existing DOM nodes in place, preserves pre-boot user input values on dirty `<input>` fields, hydrates `__fw_boot` JSON (escaped via `app.EscapeBootJSON`), and attaches fine-grained reactive watchers.
- **Events before boot:** A handler exists only once its element is hydrated, so what the user or the browser did earlier is lost unless the page buffers it. Put `app.BootReplayScript` ahead of the body (serve it with `app.BootReplayHandler` and add `h.Script(h.Src(...))` to `DocumentSlots.Head` in an `app.WithDocument` function, or inline it with the CSP nonce) and pass `app.WithOnMount(app.OnMountReplayBootEvents)`. `click`, `input`, `change`, `keydown` and `submit` are then replayed after hydration. So are `load` and `error` of a framework-managed element: without the replay, `h.On("load")` on a server-rendered `<img>` or `h.IFrame` that loaded before Wasm booted never runs, `loading="lazy"` or not, because the browser starts a lazy resource well ahead of the viewport.
- **Markers:** The server finds its places again through HTML comments. A bound value (`h.Text`, `h.TextInt`) that is the only child of its element has an opening comment alone, `<li><!--$3-->Ann</li>`, because the element's end tag already ends it. A bound value with siblings, and every conditional, list, list row, error boundary, suspense boundary, await and portal, keeps both comments: they are the range that later updates replace or move, and the server may write anything inside them. Hydration still accepts the closing comment on a sole value. Tests that compare server HTML byte for byte need the new form.
- **Safe fallbacks:** Build hash skew (`FW-HYDRATE-VERSION-SKEW`), corrupt boot JSON (`FW-HYDRATE-BOOT-CORRUPT`), or structural mismatches (`FW-HYDRATE-MISMATCH`) fall back cleanly to a fresh CSR mount rather than bricking the page. Missing mount targets return `FW-HYDRATE-MISSING-ROOT`.
- **Boot codec:** `router.Loaded` data is decoded from `__fw_boot` with the codec from `app.WithBootCodec`. An app built with `app.WithRPC` gets `rpc.JSONCodec()` by default, so loaders do not re-run on hydration. An explicit `WithBootCodec` always wins. In dev builds, a page with loader data but no codec logs `FW-APP-INVALID-CONFIG` once to the console.
- **Non-blocking DOM event discipline:** Never block on network or Promise awaits inside a synchronous DOM event callback (`FW-APP-BLOCKING-HANDLER`). Offload async work via `app.Go(ctx, fn)` (which owns cancellation and recovers panics as `FW-CONC-PANIC`) or `rx.Action`.

---

## Production HTTP Server, HTTP/2 & HTTP/3

`a.Handler(opts...)` produces a hardened `http.Handler` with Strict CSP, automatic `zstd`/`br`/`gzip` precompressed asset negotiation (`Vary: Accept-Encoding`, representation `ETag`), and optional operational endpoints (add `//go:build !js || !wasm` to `server/main.go`):

```go
package main

import (
	"context"
	"embed"
	"log"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

//go:embed dist/*
var distFS embed.FS

func main() {
	a := app.New(router.New())
	handler := a.Handler(
		app.WithAssets(distFS),
		app.WithSSRMode(app.SSRStream),
		app.WithStreamTimeout(5*time.Second),
		app.WithPreWasmStreamSwap(),
		app.WithHealthChecks("/healthz", "/readyz"),
		app.WithCrossOriginIsolation(app.COEPCredentialless),
		app.WithTrustedOrigins("https://app.example.com"),
		app.WithPayloadHandling(),
		app.WithHTTP3AltSvc(443, 24*time.Hour),
	)

	if err := app.ListenAndServeContext(
		context.Background(),
		":8080",
		handler,
		app.WithHTTP2(),
		app.WithShutdownTimeout(10*time.Second),
	); err != nil {
		log.Fatal(err)
	}
}
```

### Extending the Content-Security-Policy

The default policy is strict: `default-src 'self'`, a nonce for script and style, `object-src 'none'`, and `frame-ancestors 'none'`. An app that embeds a video player, loads media from a CDN, or shows remote images adds sources with `app.CSP`. Sources merge into the defaults and do not replace them. The nonce stays.

```go
func newHandler(a *app.App) http.Handler {
	return a.Handler(
		app.CSP(app.CSPSources{
			Frame: []string{"https://www.youtube-nocookie.com", "https://player.vimeo.com"},
			Media: []string{"'self'", "https:"},
			Img:   []string{"https:", "data:"},
		}),
		// Only the blog and editor get the player sources.
		app.CSPForPath("/blog", app.CSPSources{Frame: []string{"https://www.youtube-nocookie.com"}}),
		app.CSPForPath("/editor/", app.CSPSources{Connect: []string{"https://api.example.com"}}),
	)
}
```

- **Fallback.** A directive that the defaults do not set (`img-src`, `media-src`, `font-src`, `connect-src`, `frame-src`) falls back to `default-src 'self'`. Adding `Img: []string{"https:"}` produces `img-src 'self' https:`, so same-origin images stay allowed.
- **`'none'` defaults.** `object-src` defaults to `'none'`. Adding a source to `Object` replaces the `'none'` and does not sit beside it.
- **Per path.** `app.CSPForPath(prefix, src)` applies to the path, or to every path under a prefix that ends in `/`. The router does not carry the policy, so this is how one route gets its own sources. Path options merge in the order given.
- **Validation.** Each source is one token. A source with `;`, `,`, whitespace, a control character, a non-ASCII byte, or an empty value panics with `FW-APP-CSP-SOURCE` when the option is applied. `CSPSources.Validate` returns the same error without panicking, which suits sources read from configuration.
- **Image previews.** `app.WithImagePreviews()` adds `blob:` to `img-src` as part of the same merge, so it combines with `Img` sources.
- **Streamed, buffered, and cached pages.** The policy is rendered per request with the nonce, so streamed and buffered SSR and the SSR cache all send it. The cache replaces the nonce with a placeholder and renders a fresh one on each hit, and it finds the nonce in every directive.
- **Error responses.** The policy is set before the render begins, so an `http.Error` page or an SSR overload response carries it too. The maintenance page (`app.WithMaintenanceMode`) keeps the default policy, since it is a fixed page.

`fw vet` warns with `FW-VET-CSP-WILDCARD` about a bare scheme or `*` in a `CSPSources` literal. A wildcard is sometimes intended, but it allows any host of that scheme.

### Security Response Headers on SSR Pages

`a.Handler` sends these headers on every SSR page. Each one can be changed or switched off with an option in `app` (`app/security_headers_native.go`). An empty string omits a header.

| Header | Default | Why this default | Option |
|---|---|---|---|
| `X-Content-Type-Options` | `nosniff` | Stops MIME sniffing | none |
| `Referrer-Policy` | `strict-origin-when-cross-origin` | Keeps paths out of cross-site referrers | none |
| `Permissions-Policy` | `hid=(), midi=(), serial=(), usb=(), xr-spatial-tracking=()` | No `web/*` package and no common app uses these features. `browsing-topics` and `bluetooth` are left out on purpose: Chrome 159 does not recognize them and logs `Unrecognized feature` on every page, so they would break a clean console. Geolocation, camera, microphone, sensors, fullscreen, clipboard, notifications and payment are left enabled, because `web/device`, `web/media`, `web/push` and `web/graphics` ask for them | `app.WithPermissionsPolicy` | Geolocation, camera, microphone, sensors, fullscreen, clipboard, notifications and payment are left enabled, because `web/device`, `web/media`, `web/push` and `web/graphics` ask for them | `app.WithPermissionsPolicy` |
| `Cross-Origin-Resource-Policy` | `same-origin` on the HTML page | Stops another site from loading the page as a no-cors subresource. Browsers do not apply CORP to iframe navigations, so embedding still works. Public files from `WithPublicFiles` are not sent CORP, so other origins can keep using them | `app.WithCrossOriginResourcePolicy` |
| `Cross-Origin-Opener-Policy` | Not sent, unless cross-origin isolation is on (then `same-origin`, which browsers require) | `same-origin` cuts the `window.opener` link that OAuth and payment popups use to return a result. Choose `same-origin-allow-popups` to keep that link | `app.WithCrossOriginOpenerPolicy` |
| `Content-Language` | The locale the render negotiated, sent only when `app.WithI18n` is configured | Without i18n the app has no way to know the language of its content, so the header is left out. The value is the same locale the `html lang` attribute uses | `app.WithContentLanguage(false)` |
| `Strict-Transport-Security` | `max-age=31536000`, without `includeSubDomains` or `preload` | One year is the minimum for the preload list. Both flags are left off because browsers keep them until `max-age` runs out, and preload needs a removal request, so they are hard to undo. The header is sent only over TLS: `r.TLS`, or an `https` scheme that `app.ResolvePeer` validated from a trusted proxy. A raw `X-Forwarded-Proto` is never used. It is never sent for `localhost`, `*.localhost` or an IP literal, because one HSTS header there would block plain HTTP on that host for the whole max-age | `app.WithHSTS(maxAge, includeSubDomains, preload)`. A negative `maxAge` omits it. `maxAge` of `0` sends `max-age=0`, which clears a policy that browsers stored |

```go
func newHandler(a *app.App) http.Handler {
	return a.Handler(
		app.WithCrossOriginOpenerPolicy("same-origin-allow-popups"), // OAuth and payment popups keep their opener
		app.WithHSTS(2*time.Hour, false, false),
		app.WithPermissionsPolicy("camera=(), geolocation=(self), usb=(), serial=(), hid=(), midi=(), xr-spatial-tracking=()"),
		app.WithContentLanguage(true),
	)
}
```

A value with a control character panics with `FW-APP-INVALID-CONFIG` when the option is applied. An unknown COOP or CORP keyword also panics with that code. Behind a TLS-terminating proxy, HSTS is sent only when `app.ResolvePeer(trustedCIDRs...)` wraps the handler and the proxy's address is in the trusted list. Without that, the app sees plain HTTP and sends no HSTS.

The maintenance page (`app.WithMaintenanceMode`) gets the default security headers. It is a fixed page, so it does not carry any per-app changes.

### Load Shedding with `app.NewConcurrencyGate`

`NewConcurrencyGate(app.ConcurrencyGateConfig{...}).Wrap(handler)` caps in-flight requests, queues a bounded burst for `QueueTimeout`, and sheds the rest with `503 Service Unavailable` and `Retry-After`.

- **`app.GateExempt(fn func(*http.Request) bool)`** lets a request skip the gate. It takes no slot, queues for none and is never shed. Use it for health and readiness probes and for `/_fw/` assets, so a probe that is shed does not take the instance out of the load balancer at the moment it is needed most. The hook runs before the gate, with no lock held.
- **`app.GateOnShed(h http.Handler)`** writes the response for a shed request in place of the plain-text 503, for example the app's own busy page. `Retry-After` and `Cache-Control: no-store` are set before it runs, and it may replace them. A shared cache must never keep a busy response.
- **`app.GateOnShedFunc(fn func(*http.Request))`** runs once for each rejected request, for logging or metrics. Use it in place of polling `ShedCount()`.

The hooks are options to `app.NewConcurrencyGateWith`, not `ConcurrencyGateConfig` fields. A struct that holds a func is not comparable, so a field there would break existing code that compares configs. `NewConcurrencyGate` keeps its signature.

The default 503 also carries `Cache-Control: no-store`. The hooks run after the gate has released its lock and any slot, so a slow hook does not hold up other requests. Calling `InFlight()` or `ShedCount()` from a hook is safe.

```go
func newGatedHandler(a *app.App) http.Handler {
	gate := app.NewConcurrencyGateWith(app.ConcurrencyGateConfig{
		MaxInFlight:  64,
		MaxQueue:     128,
		QueueTimeout: 2 * time.Second,
	},
		app.GateExempt(func(r *http.Request) bool {
			return r.URL.Path == "/readyz" || r.URL.Path == "/livez" || strings.HasPrefix(r.URL.Path, "/_fw/")
		}),
		app.GateOnShedFunc(func(r *http.Request) { log.Printf("shed %s", r.URL.Path) }),
	)
	return gate.Wrap(a.Handler())
}
```

### Modern HTTP Features Built In

- **Slowloris-safe defaults:** `app.NewServer` / `app.ListenAndServe` configure bounded `ReadHeaderTimeout`, `IdleTimeout`, and graceful shutdown via `app.WithShutdownTimeout`.
- **HTTP/2 (`h2` & `h2c`) and HTTP/3:** Configure HTTP/2 with `app.WithHTTP2(...)`. Advertise HTTP/3 with `app.WithHTTP3AltSvc(port, maxAge)`, or with `app.AltSvc(port, maxAge)` as the outermost middleware so public files and probes carry the header too. `WithHTTP3AltSvc` follows the listener's liveness when you pass it `app.WithHTTP3Liveness(listener)`. It sends `Alt-Svc: clear` while HTTP/3 is down. Serve HTTP/3 with `app.ListenAndServeHTTP3`, where `app.HTTP3Options{Retry: &app.HTTP3RetryPolicy{}}` retries a busy UDP port with backoff instead of failing. Drain with `app.ShutdownHTTP3` before cancelling the context. The `app/h3quic` nested module (quic-go) is a ready `app.HTTP3Listener`. Its `Shutdown` sends GOAWAY, refuses new connections and requests, and lets requests in flight, streaming responses included, finish until the context you give it is done. Then it closes what is left. The UDP port is free when it returns, and `ListenAndServeHTTP3` returns only after the drain. Cancelling the serving context instead stops at once. A client that keeps its connection open after GOAWAY makes `Shutdown` wait for the deadline. A single UDP socket cannot use SO_REUSEPORT handover as TCP can, so a restart briefly drops HTTP/3.
- **Zip-bomb-safe payload decompression:** `app.WithPayloadHandling(...)` (or standalone `app.PayloadMiddleware`) enforces bounded `gzip`/`deflate` request decompression (`DefaultMaxCompressedBytes` 2 MiB, `DefaultMaxDecompressedBytes` 4 MiB, returning `413` on overflow).
- **Streaming & hints helpers:** `app.WriteEarlyHints`, `app.EnableFullDuplexPayload`, `app.DeclareTrailers`, `app.SetTrailer`, `app.DetectHTTPProtocol`, and `app.IsExtendedConnect` (RFC 8441/9220).

---

**Previous:** [&larr; 03 — HTML, Typed CSS &amp; Accessibility](03-html-css-a11y.md) &middot; **Next:** [05 — RPC, gRPC-WS &amp; Multi-Core Parallelism &rarr;](05-rpc-grpcws-parallel.md)
