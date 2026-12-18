# Dogfood Engineering Log — Example 11 (`examples/11-fullstack-crud-app`)

**App Built:** TaskForge — end-to-end Auth + Persistent JSON CRUD + Filterable Dashboard (`shared/`, `ui/`, `client/`, `server/`, `Dockerfile`, `app_test.go`).  
**Date:** 2026-12-18  
**Goal:** Exercise the canonical GoWebFrameWerks v1.0 full-stack APIs end-to-end (SSR, Wasm, typed RPC, middleware, router guards, forms/validation, headless a11y dialog & tabs, keyed lists, typed CSS, health checks, HTTP/2, and `testkit` hydration + leak assertions) and record real developer-experience friction without sugarcoating.

---

## 1. What Worked Smoothly

- **Zero-codegen typed RPC (`rpc.NewRegistry`, `rpc.Query`, `rpc.Action`):** Declaring 7 procedures in `shared/rpc.go` and implementing them in `server/main.go` with `rpc.Handle` + `rpc.WithMiddleware` was concise and type-safe. Startup completeness validation caught unregistered handlers immediately.
- **Shared validation schemas (`validate.Schema[T]`):** Defining `CreateTaskSchema` and `LoginSchema` once in `shared/types.go` gave identical client-side inline validation (`validate.NewForm`) and server-side HTTP 422 field-error responses (`rpc.Error(..., errs.FieldErrors())` -> `form.ApplyRPCError(err)`).
- **In-process SSR RPC dispatch inside route guards:** `app.RenderToString` attaches `rpc.WithSSRDispatch` before `mux.Resolve`, so calling `shared.CurrentUser.Call(ctx, ...)` inside `router.WithGuard` seamlessly executed the exact server auth middleware with the incoming HTTP `Cookie` header.
- **Headless WAI-ARIA widgets (`a11y.NewDialog`, `a11y.NewTabs`):** Deterministic `UseID` wiring, `aria-modal`/`aria-labelledby`/`aria-describedby`, Escape-to-close, `aria-selected`, and roving `tabindex` (`ArrowRight`/`ArrowLeft`/`Home`/`End`) worked out of the box on both SSR and `testkit.TestDOM`.
- **Reactivity + typed CSS + Wasm cross-compile:** `rx.KeyedList` + `h.For` + `rx.NewMemo` KPI cards + `css.Style`/`css.RootVars`/`css.Theme`/`css.When` (zero inline `style`) compiled cleanly to both `GOOS=js GOARCH=wasm` and native binaries on the first build.
- **Production server batteries:** `app.WithHealthChecks("/healthz", "/readyz")`, `app.WithPreWasmStreamSwap()`, and `app.WithHTTP2(app.HTTP2Options{EnableH2C: true})` integrated cleanly with zero external dependencies, and `testkit.Env.AssertNoLeaks()` passed cleanly.

---

## 2. Friction Points Discovered

### F1 — `router.Link` without dynamic props causes SSR hydration mismatch (`[FW-HYDRATE-MISMATCH]`)
- **Where observed:** `TestInteractiveDashboardFormDialogTabsAndNoLeaks` calling `env.HydrateSSR("/")` failed on the brand link with `[FW-HYDRATE-MISMATCH] element mismatch at scope 1.0 (want <a>)`.
- **Root cause:** In `app/ssr.go:1157-1179`, `matchRes.Render(reqCtx)` binds `router.WithContext(ctx, rc)` only inside `MatchResult.Render`, returning `shellNode` containing `router.Link`'s `view.CondNode`. `app/ssr.go:1179` then passes the original `reqCtx` (without `*router.Context`) into `r1.renderNode(...)`. Inside `router.Link`'s `CondNode.Then` (`router/context.go:599-627`), `router.From(ctx)` evaluates to `nil` during SSR, omitting `aria-current` and the click listener so SSR renders a static `<a>` (no `data-fw`). During hydration, both `app/app_wasm.go:801` and `testkit/hydrate.go:223` bind `router.WithContext`, making `router.Link` emit a dynamic `<a>` and triggering a scope mismatch.
- **Workaround in Example 11:** Attach a reactive style (`css.When(isActive("/"), ...)`) to the brand `router.Link` so the `<a>` is deterministically dynamic in both SSR and CSR.
- **Status:** **FIXED in v1.0** (`app/ssr.go` and `app/stream.go` now bind `reqCtx = router.WithContext(reqCtx, matchRes.Context)` before rendering `shellNode`, eliminating `router.Link` SSR/hydration mismatch).

### F2 — `rpc.SetCookie` is SSR-only and silently no-ops during HTTP RPC Actions
- **Where observed:** Implementing `auth.login` and `auth.logout` RPC actions in `server/main.go`.
- **Root cause:** `rpc.SetCookie(ctx, c)` (`rpc/server_native.go:744-772`) writes to an `SSRHeaderBuffer` stored under `ssrHeaderBufKey{}`, which is attached by `app/ssr.go:1130` during SSR renders—never by `rpc.Registry.HTTPHandler` (`rpc/server_native.go:456-493`) on `POST /_fw/rpc/<name>`. Calling `rpc.SetCookie` in an HTTP `rpc.Action` (the exact place login/logout mutations must live, since actions are forbidden during SSR GET) silently discards the cookie.
- **Workaround in Example 11:** Wrap `a.Handler(...)` in a small HTTP middleware that stores `http.ResponseWriter` in `r.Context()`, allowing `setSessionCookie` to call `http.SetCookie(w, c)` on HTTP RPCs while falling back to `rpc.SetCookie(ctx, c)` during SSR.
- **Status:** **FIXED in v1.0** (`rpc/server_native.go` `HTTPHandler` now attaches `NewSSRHeaderBuffer` via `WithSSRHeaders` and calls `hdrBuf.FlushTo(w.Header())` before writing the 200 JSON response so `rpc.SetCookie` and `rpc.ResponseHeader` work identically on HTTP RPC actions and SSR!).

### F3 — `router.SafeLocalRedirect` resolves internally during SSR (HTTP 200) instead of emitting HTTP 303
- **Where observed:** Guarding `/` with `router.WithGuard` returning `router.SafeLocalRedirect("/login", "/login", 303)`.
- **Root cause:** `router.SafeLocalRedirect` records `Status: 303` (`router/router.go:99-116`), but `Mux.Resolve` (`router/resolve.go:177-223`) follows `GuardRedirectLocal` internally in a loop and returns `Status: 200` with `Redirected: true` and `Location.Path: "/login"`, leaving `MatchResult.Redirect == nil`. Only `GuardRedirectExternal` causes `app/ssr.go:1147-1155` to emit an HTTP 3xx + `Location` response. Consequently, an unauthenticated HTTP `GET /` receives 200 with `/login` HTML while the browser URL remains `/` until Wasm boots.
- **Workaround in Example 11:** Retain `router.WithGuard` (`router.SafeLocalRedirect("/login", "/login", 303)`) for client SPA routing and `Mux.Resolve`, and add an explicit HTTP `303 See Other` -> `/login` check for unauthenticated `GET /` in `server/main.go`.
- **Status:** Documented behavior; consider an opt-in or default HTTP 3xx emission on SSR `GuardRedirectLocal` so browser address bars and HTTP clients always see canonical redirects.

### F4 — `validate.Form` requires mirror `*rx.Signal[string]` fields for two-way `h.BindValue` / `h.BindSelect`
- **Where observed:** Building both the login form and the create-task modal form in `ui/app.go`.
- **Root cause:** `validate.Form.FieldValue(name)` returns `rx.Read[string]` (`validate/validate.go:373`), whereas `h.BindValue` and `h.BindSelect` require writable `*rx.Signal[string]`. Each form field therefore needs a duplicate `*rx.Signal[string]`, manual `OnInput`/`OnChange` sync calls (`form.SetField(...)`), and manual signal reset alongside `form.Reset()`.
- **Workaround in Example 11:** Maintain per-field `*rx.Signal[string]` values alongside `validate.Form` and sync them on input/change/submit/reset (matching `examples/03-forms-validation`).
- **Status:** DX improvement opportunity (e.g., `form.FieldSignal(name) *rx.Signal[string]` or `form.BindInput(name)` helper).

### F5 — `testkit.DeferredCall.Resolve` can race with multi-node reactive flushes
- **Where observed:** `TestInteractiveDashboardFormDialogTabsAndNoLeaks` initially failed asserting `!dom.ByRole("dialog").Exists()` right after `dom.ByTestID("kpi-total").Text() == "4"`.
- **Root cause:** `DeferredCall.Resolve` (`testkit/mocks.go:216-229`) sends on the mock channel and immediately calls `runtime.Gosched()` + `env.Flush()`, which may run before the `rx.Action` goroutine enters `publishRxBatch`. Polling a single earlier-created DOM node (`kpi-total`) can observe `"4"` while `rt.flushLocked()` is still mid-flush before later-created sibling watchers (the modal `h.If`) execute.
- **Workaround in Example 11:** Wait for the expected state predicates and call a trailing `env.Flush()` (which synchronizes on `rt.mu`) before asserting across sibling subtrees.
- **Status:** Minor test ergonomics gap (a `testkit.WaitFor` helper or flush barrier after `DeferredCall.Resolve` would eliminate test polling loops).

### F6 — `testkit.HydrateSSR` seeds `route.loaders` into `rx.Runtime` instead of `router.Context`
- **Where observed:** Inspecting `testkit/hydrate.go:187-189` while wiring `router.Loaded(loadDashboard, dashboardPage)`.
- **Root cause:** `app/app_wasm.go:851-853` forwards `boot.routeLoaders` to `rc.SetBootData(...)`, whereas `testkit/hydrate.go:187-189` calls `rxinternal.SetBootData(e.rt, k, v)`. As a result, `router.Loaded` re-runs its loader once during `HydrateSSR` instead of consuming the serialized SSR loader payload.
- **Workaround in Example 11:** None required when `testkit.MockQuery` returns deterministic data, though SSR-vs-client loader call counts differ from real Wasm hydration.
- **Status:** **FIXED in v1.0** (`testkit/hydrate.go` now forwards `bp.Route.Loaders` to `matchRes.Context.SetBootData` in addition to `rxinternal.SetBootData`, matching real Wasm hydration 1:1).

---

## 3. Summary Assessment

Building a realistic full-stack app with persistent storage, HMAC cookie auth, SSR + hydration, accessible modals/tabs, and full-stack tests took a single clean pass and verified that the core v1.0 architecture (reactive engine, zero-codegen RPC, typed CSS, a11y widgets, and `testkit`) composes cleanly without third-party dependencies. Fixing **F1** (`router.WithContext` during SSR render) and **F2** (`rpc.SetCookie` in HTTP RPC handlers) are the two highest-leverage post-dogfood improvements for real-world auth apps.
