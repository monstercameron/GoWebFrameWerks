# 07 — CLI, MCP, Testing & Security

GoWebFrameWerks ships a complete, LLM-first developer toolchain in `cmd/fw` (separate `cmd/fw/go.mod`), zero-cost production `devtools`, a headless full-stack test harness (`testkit`), a shell-free Wasm test executor (`tools/gowasmexec`), and Strict-CSP security invariants verified in real Chromium.

---

## `fw` CLI Reference

Every finite `fw` command supports `--json` (emitting a universal `schemaVersion: 1` JSON envelope with `ok`, `exitCode`, `durationMs`, `data`, `diagnostics`, and `warnings`) and `--config <path>`.

### Exit Codes

| Code | Meaning |
| --- | --- |
| `0` | Success (`OK`) |
| `1` | Build, test, or runtime failure |
| `2` | CLI usage or `fw.json` configuration error |
| `3` | Policy gate failure (size budget, vet, or doclint) |
| `4` | Missing required toolchain dependency (`fw doctor`) |
| `5` | Resource/lock conflict |
| `130` | Interrupted (`SIGINT` / `SIGTERM`) |

### Subcommands & Valid Flags

| Command | Purpose & Common Flags |
| --- | --- |
| `fw new <name>` | Scaffold a new GoWebFrameWerks workspace (`fw.json`, shared UI, Wasm client, SSR server, tests). |
| `fw dev` | Run the in-process dev server with `fsnotify` debounced rebuilds, in-flight cancel, and 3-step `.wasm` hot swap (`__FW_HOTSWAP__`). A failed build is printed as `fw build` prints it; see [Failed builds under `fw dev`](#failed-builds-under-fw-dev). |
| `fw browser open\|close\|list` | Start, stop or list the headless browsers of the running `fw dev` (`--url`, `--viewport`, `--locale`, `--color-scheme`, `--reduced-motion`, `--timeout`). `fw dev --browser` opens one at start. |
| `fw debug test\|replay` | Step through a test or a `.fwreplay.json` session with Delve (`-run`, `--break`, `--app-factory`, `--import`, `--pkg`, `--vscode`, `--dry-run`). |
| `fw build` | Build client `.wasm` bundle (`--profile` `dev` / `release` / `tinygo`, `--fast-no-dwarf`, `--simd`, `--out`). |
| `fw release` | Build production `.wasm` (with 2-pass `wasm-opt` + Brotli q11 / Gzip L9 / Zstd precompression) + static native server binary (`--docker`, `--force`, `--out`). |
| `fw export` | Export static/CDN bundle (`--out`, `--target`, `--precompressed-edge`, `--allow-csr-fallback`, `--api-origin`). `--target static --ssr` prerenders the server-rendered pages: see [04 — Routing, SSR & HTTP](04-routing-ssr-http.md#build-time-prerender-fw-export-ssr-pages-on-the-static-target). |
| `fw test` | Execute test lanes (`--lane` `unit,race,wasm,tinygo,hydration,browser,perf`). `--watch` is refused; use `fw dev`. `browser` and `perf` run in managed browsers of a running `fw dev`; see docs/14. Windows and macOS are not verified for these lanes. |
| `fw vet` | Run GoWebFrameWerks static AST checks (8 rules below). |
| `fw doclint` | Run the 5-pillar documentation linter across repository Markdown files. |
| `fw size` | Analyze `.wasm` raw/compressed size, heavy imports, and configured budgets. Prints a per-package table whose rows add up to the module size: packages from function names, a `data section` row, and an `other` row for headers, tables, and unnamed code. A stripped binary has no names, so only `data section` and `other` are filled. Each heavy import is reported once, naming the framework package that links it in. With `--page <dist directory, HTML file, or URL>` it also splits the CSS the page serves into tokens, widgets, app globals and other, with raw and gzip bytes per source, and follows the external sheet from `app.WithExternalCSS`. Without `--page` no CSS is measured and the output says what to pass. |
| `fw buildreport` | Inspect Go compiler actiongraph timings for slow build bottlenecks. |
| `fw reprobuild` | Verify reproducible SHA-256 `.wasm` builds across repeated invocations. |
| `fw symbolicate` | Symbolicate a Wasm stack trace (`--wasm`, `--sym`, `--stack`). |
| `fw doctor` | Verify Go, TinyGo, `wasm-opt`, and Node toolchain dependencies (`--fix`). |
| `fw import <file>` | Convert static HTML5 or JSX snippets into typed `h.*` + `css.Style` Go code. |
| `fw update` | Bump the framework version in `go.mod` and run the AST migration rules over the project's `.go` files (`--to <version>`, `--dry-run`, `--tags <tag,...>` for the build tags the project builds with, such as `fwexp`). The rules type-check the project with `go/types` first, so a method on your own type that shares a framework method's name is left alone; a file whose types cannot be resolved falls back to name matching and is listed in `untypedFiles`. `_wasm.go` files are type-checked for `GOOS=js GOARCH=wasm`. An edit is kept unless it raises the file's type-error count, so a project that does not compile yet mid-migration keeps its correct rewrites; an edit that would add errors is reverted on its own and reported with `FW-UPDATE-TYPECHECK`, its line and the error. |
| `fw check` | Check the project with vet, doclint, the dev Wasm build when available, unit tests and optional size checks. Add `--wire <file>` to validate a Wire application first. Before any gate, it reads `go.mod` and the Wire provider imports: a framework or Wire requirement that names no release, a Wire release whose minimum GoWebFrameWerks is newer than the one required, a provider at another release than Wire, or a provider import without its module fails the check with `FW-CHECK-VERSION` or `FW-CHECK-PROVIDER`. The report lists them under `framework.diagnostics`. The same step reads the project source: a typed procedure the client calls with no `rpc.Handle` for it is a `FW-CHECK-BINDING` error, and a procedure nothing in the project calls is a warning. A procedure passed to any other function is not judged, and a project with no `rpc.Handle` at all is taken as a client of a server elsewhere. `FW-CHECK-DEPLOY` reports a package that builds both `wire.New` and `gateway.New`, a Wire document that carries `gateway` together with `drainDelay` or `secrets` (also refused by `fw serve`), and any production build or Wire document that refers to the development MCP endpoint `/_fw/mcp`. |
| `fw generate` | Write what `fw.gen.json` selects from the shared contract package: form fields and table columns into `<ui>/fw_gen.go`, and tool examples, disabled unless the entry says `"enabled": true`, into `<contract>/fw_tools_gen.go`. A second run with no change writes nothing. A generated file edited by hand, or a file `fw` did not write, is not overwritten without `--force` (exit code for a conflict). The files are ordinary Go, so a build never needs the command. `fw new --template=feed` ships with a selection and its output. |
| `fw serve` | Validate a Wire document and start an explicitly chosen application. |
| `fw status` | Fetch the protected snapshot for one application over HTTPS. |
| `fw migrate` | Review an offline plan or explicitly apply a migration history. |
| `fw mcp` | Start the hardened stdio / loopback MCP server for AI coding agents. |

### Content Security Policy under `fw dev`

The dev client of a page connects to the dev server, so `fw dev` adds to the page's policy what that needs: `'self'`, the dev server's address, `ws://localhost:*` and `ws://127.0.0.1:*`. They are appended to the `connect-src` the app sent, in every `Content-Security-Policy` and `Content-Security-Policy-Report-Only` header, and the hosts the app allows stay. Only `'none'` goes, because it does not combine with other sources. When a policy has no `connect-src`, the new one starts with the sources of its `default-src`. Nothing else in a policy changes. A page without a policy gets a strict default while `security.strictCSP` is on; when `features.ssrMode` is `"csr"` and the app server sends no `Content-Security-Policy` header, that default sets `style-src 'self' 'unsafe-inline'` so styles injected by the `css` package in the browser are not refused (an app that sends its own `Content-Security-Policy` keeps it as sent, and SSR modes keep strict `style-src 'self'`).

Some HTML must be the same in dev and in production, such as untrusted content in a frame or a page whose lock-down a test checks. `fw dev` leaves these responses as the app sent them, with no dev client, no session token and no change to the policy:

- a response whose policy has a `sandbox` directive;
- a response with the header `X-FW-Dev: off`:

<!-- docsnippets:skip fragment of a handler -->
```go
w.Header().Set("X-FW-Dev", "off")
w.Header().Set("Content-Security-Policy", "default-src 'none'")
```

The header reaches the browser in dev as it does in production, where nothing reads it. Such a page does not reload by itself after a build.

### Failed builds under `fw dev`

- **Terminal.** Every failed build is printed on stderr in the format of `fw build`: `[CODE] file:line: message`. This covers the client, the app server, invalid `css/tw` classes, and errors outside the source, such as a full disk or a missing `TMPDIR`. A server that builds but does not start is reported as `[FW-DEV-SERVER]`. The first good build after a failure prints `fw dev: build ok`.
- **Page.** While no app server is up, pages answer `500` with the error and load the app once it builds. If an earlier build still runs, it keeps serving and the page shows the error over it.
- **JSON.** `fw dev --json` writes one JSON event per line on stdout (`build-start`, `build-error` with `diagnostics`, `build-ok` and others).
- **What starts a build.** Go and HTML files, C and assembly sources, `fw.json`, `go.mod`, `go.sum`, `go.work`, and every file that a `//go:embed` pattern names, also when the pattern matched nothing before. After a failed build, a stylesheet or a source picture of the `images` section starts one too.
- **What does not.** `.git`, `.fw` and `app.outDir` are never watched. Directories named `dist`, `node_modules` or `vendor` are watched only where a `//go:embed` pattern reaches into them.

---

## Migrating to v1.27.0

Application code builds as before: no exported symbol was removed or changed.

- **Fallback declarations in `css.DeclsFallback`.** `css.Decls` preserves its existing last-wins contract. Use `css.DeclsFallback` to keep distinct repeated declarations of the same property (for example `min-height: 100vh; min-height: 100dvh`) in source order. Separate rules overriding a property continue to replace earlier declarations.
- **New typed CSS helpers.** `css/props.go` adds logical sizing, logical padding and borders, table, text-decoration, flex, and overflow helpers so component styles can avoid raw `css.Decls` strings.
- **`FW-SEC-UNSAFE-ATTR` wording.** The error message now mentions `style` alongside `on*` and `srcdoc` and points to `css.Style`, `css.CustomProp`, and `data-*`.

---

## Migrating to v1.26.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed.

- **Client-readable SSR cookies.** `rpc.SetCookie` continues to force `HttpOnly: true`. Use `rpc.SetClientCookie` for non-sensitive UI hint cookies that client-side Wasm reads.
- **Expiring cookies with matching attributes.** `web/storage.DeleteCookie` keeps its existing signature. Use `web/storage.DeleteCookieWithOptions(ctx, name, opts)` when a cookie requires matching `Path`, `Domain`, `Secure`, or `SameSite` attributes to expire.
- **Outer `Cache-Control` preservation.** `app.Handler` (SSR, `/manifest.webmanifest`, `/sw.js`) and prerendered responses now only default `Cache-Control` to `no-cache` when no `Cache-Control` header has already been set, preserving outer middleware directives such as `private, no-store`.
- **Batch query updates.** `router.Context.SetQueries(updates, opts...)` updates or removes multiple query parameters in one navigation (empty string removes a key) and skips navigating when unchanged.

---

## Migrating to v1.25.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed. Check these behaviour changes before upgrading.

- **Dedicated HTTP error codes for non-framework 401/404/429/503 responses.** Proxies or older servers returning 401, 404, 429, or 503 without a framework JSON `StatusError` body now produce `FW-RPC-UNAUTHORIZED`, `FW-RPC-NOT-FOUND`, `FW-RPC-RATE-LIMITED`, or `FW-RPC-UNAVAILABLE` instead of `FW-RPC-INTERNAL`. Other unmapped statuses still fall back to `FW-RPC-INTERNAL`; check `StatusError.Status` alongside `Code`.
- **Portable `rpc.WithBaseURL` and custom RPC prefixes.** Shared packages may now call `rpc.WithBaseURL`, `rpc.WithEndpoint(ctx, baseURL, prefix)`, and `rpc.WithClientEndpoint(baseURL, prefix)` on both native and `js/wasm` builds. Servers configured with `rpc.WithPathPrefix` reject requests outside that prefix with 404.
- **CORS on `rpc.WithTrustedOrigins`.** Standalone `Registry.HTTPHandler` and `BatchHandler` now answer `OPTIONS` preflights from exact trusted origins with `204 No Content` and attach matching `Access-Control-*` and `Vary` headers. `app.App`'s built-in handler continues to set `Cross-Origin-Resource-Policy: same-origin` on `/_fw/rpc/*`.
- **Upload client interceptors.** `rpc.UploadProc` and `rpc.Upload` now invoke registered `ClientInterceptor`s (such as `AuthHeaderInterceptor`) on both native and `js/wasm` transports.

---

## Migrating to v1.24.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed. Check these behaviour changes before upgrading.

- **Persistent `mux.Layout` shells.** Navigating between sibling or nested routes that share the same `mux.Layout` chain now keeps each shared outer layout's DOM nodes, `*rx.Owner`, reactive state, and head tags mounted instead of rebuilding and disposing them on every navigation. Dispose logic attached to a layout owner now runs only when leaving that layout or shutting down the app. For hosts using `Mux.Bind` directly, leaving a layout disposes cached `KeepAlive` pages inside it.
- **`fw dev` default CSP in CSR mode.** When `features.ssrMode` is `"csr"` and the app server sends no `Content-Security-Policy` header, `fw dev` defaults `style-src` to `'self' 'unsafe-inline'` so browser-injected `css` styles apply. Send your own `Content-Security-Policy` header to override it; SSR modes keep strict `style-src 'self'`.
- **Keyed list focus preservation.** Moving rows in `h.ForSlice` and `h.For` now uses `parent.moveBefore` (with `focus({ preventScroll: true })` fallback) so keyboard focus stays inside the moved row. In `testkit`, raw `setChildren` moves drop focus when a focused element moves, while keyed list reconciles preserve it.
- **Overlay viewport insets.** `a11y.PositionOptions.Inset` (`a11y.EdgeInset{Top, Right, Bottom, Left}`) adds per-side viewport clearances on top of `Padding` for both flip overflow checks and cross-axis shift clamping.

---

## Migrating to v1.23.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed. Check these behaviour changes before upgrading.

- **Query changes during a build.** `rc.SetQuery`, or `rc.Navigate` to the same page, called while a page is being built takes effect once the page is on screen. The page is no longer built a second time. Until then `rc.PeekQuery` returns the old value; a tracked `rc.Query(t, ...)` runs again with the new one. A workaround that moved such an effect into `h.OnMount` can stay.
- **Leaving during the first load.** A page function that calls `rc.Navigate` to another page now leads there on the first load too. Before, the first page was drawn over the second.
- **App-level effects on the first load.** An `rx.Effect` that was created in `app.WithSetup` and reads the location runs for the first page after it is on screen, not just before.
- **Keys in tests.** A key that a test dispatches on an input, textarea, select or `contenteditable` element reports `TargetEditable`, as in a browser. So does a key dispatched on the document or window while such an element has the focus, and an `h.Shortcut` with `h.SkipEditable` then ignores it. A test that expected the shortcut to run there has to move the focus first.

---

## Migrating to v1.22.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed. Check these behaviour changes before upgrading.

- **Selectors in tests.** `testkit` fails a test whose selector it cannot evaluate, where it used to find nothing. A check that something is absent may have passed without looking. `[href*="x"]` and the other attribute operators now work, and `[class="a b"]` compares the whole attribute.
- **`Flush` in tests.** `testkit` waits for a drawing that runs on another goroutine. A test that looks at the page halfway through a drawing sees it finished. `GOMAXPROCS(1)` in a test helper is no longer needed for this.
- **Toasts and dialogs.** Tab reaches the buttons of a toast in `ToastManager.Region()` while a dialog or drawer is open. Remove a key listener of your own that did this.
- **Entrances.** `anim.Presence`, `anim.If` and `anim.ForFLIP` show content without its entrance when its element is not in the page.
- **Router targets without a path.** `?open=7` and `#notes` belong to the current page, not to `/`. Write `/?open=7` where you mean the home page. A link without a path always counts as active.
- **`SetQuery` and scrolling.** `rc.SetQuery` stays where the reader is. Remove `router.WithScroll(false)` from these calls, or pass `router.WithScroll(true)` to scroll as before.
- **Service worker updates.** `Registration.ApplyUpdate` returns when the new version controls the page. Call it in `app.Go` with a deadline and reload afterwards; `fw vet` reports a direct call in an event handler.
- **Offline pages.** The service worker does not store visited pages any more. Name the pages that must work offline in `PrecacheURLs`, or set `Shell`. An installation fails when a file in `PrecacheURLs` is redirected or is a page marked `private` or `no-store`.
- **Cache names.** Each version has its own cache with a digest in its name. Setting `CacheName` for the first time leaves the old `fw-precache-*` caches behind; delete them once with `cache.DeleteCache`.
- **Observer mocks.** `web/observers` mocks deliver no updates for a value that a browser cannot observe, such as a string. Use the `*h.ElRef` from `h.OnMount`.

---

## Migrating to v1.21.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed. Check these behaviour changes before upgrading.

- **Names in tests.** `testkit` role and label queries leave out hidden text, as browsers do. A button drawn as `More` plus an `aria-hidden` arrow is now found by `"More"` and no longer by `"More▾"`. Remove decoration from the names in your tests.
- **Page functions.** `rc.PathValue`, `rc.Query` and `rc.QueryAll` read while a page is being built return the values of that page. Before, they returned those of the page being left first and then ran again.
- **Notifications.** Set `device.NotificationOptions.URL` for what a press opens. A press without a usable address focuses the open window where it is.
- **`fw dev`.** A page asked for while no app server is up answers `500`, not `200`. `--json` writes one event per line.
- **Failed refetches.** `rx.WithKeepPrevious` still drops the value when a refetch fails. Add `rx.WithKeepOnError` to keep it next to the error.

---

## Migrating to v1.20.0 <!-- fw:history -->

Application code builds as before: no exported symbol was removed or changed. The changes below alter what a running application sends, or how a tool or test behaves, so check them before upgrading.

- **gzip.** SSR documents and text public files are compressed by default. Use `app.WithoutCompression()` behind a CDN that already compresses, or on a page that reflects request input next to a secret that is not in a cookie.
- **Wasm download.** `app.WithClientLoad` defaults to `LoadEager`, and under SSR the preload is `fetchpriority="low"`. Choose `LoadAfterPaint` or `LoadIdle` to start the download later.
- **Security headers.** SSR responses send a default `Permissions-Policy`, `Cross-Origin-Resource-Policy: same-origin` on HTML and `Strict-Transport-Security` over HTTPS (never for `localhost` or an IP literal). Set `app.WithPermissionsPolicy`, `app.WithCrossOriginResourcePolicy`, `app.WithHSTS` or `app.WithContentLanguage` to change one, and check that a feature you use is still allowed.
- **Hydration markers.** A bound text or number that is the only child of its element has no closing marker. Hydration is unchanged, but exact-HTML snapshots of SSR output change and need regenerating.
- **SSR cache.** A route whose render reads a cookie or header through `app.Cookie`, `app.Header` or `rpc.Cookie` is not stored by the route cache.
- **Boot codec.** With `app.WithRPC`, the boot codec is `rpc.JSONCodec()` unless `app.WithBootCodec` names another codec.
- **Native number formatting.** Server output for `es`, `es-MX`, `ar`, `pl`, `pt-PT` and other locales now matches Chromium.
- **Deprecated alias.** `h.Items` still works. Use `h.Group`.
- **Development build.** `fw dev` writes `.fw/dev`, so a release `dist` is no longer replaced by a development rebuild. A server built without `-tags=production` logs that development checks are on.
- **Release build.** `fw release` minifies `loader.js` and `wasm_exec.js`, and the manifest and SRI describe the minified bytes. `/_fw/assets` no longer serves source maps or symbol files.
- **Test lanes.** `fw test --lane browser` and `--lane perf` run in the managed browsers of a running `fw dev`, unless `--url` or `--script` is given.
- **`fw check`.** Version mismatches between the framework and Wire, unbound typed procedures and deployment mistakes now fail the check.
- **Managed browsers.** A write that the page already received is not sent again when the page drops. The caller gets `FW-MCP-PAGE-LOST` and should decide whether to retry.
- **Dev builds.** `devtools.Break` in a person's tab pauses at a `debugger` statement when DevTools is open. Agent sessions only record.
- **`LiveCollection`.** `stop()` called inside a poll returns without waiting for that poll.

---

## Migrating to v1.19.0 <!-- fw:history -->

Application code builds as before: the new `devtools` and `rx` functions are opt-in and compile to nothing without `-tags fwdev`. Agents and scripts that use `fw mcp` should check these behaviour changes.

- **Redacted signals.** `fw_signal_list`, `fw_signal_get`, `fw_signal_set` and `fw_inspect` hide the value of a secret-named signal or key and scrub tokens, API keys and email addresses from strings.
- **No rebuild after driving.** `fw_drive`, `fw_profile` with actions, `fw_signal_set`, `fw_navigate` and `fw_reload` no longer rebuild and reload the page afterwards. They still need the write lease.
- **Screenshots.** `fw_snapshot` with `includeScreenshot` returns a PNG from a browser started with `fw_browser_open`, and otherwise fails with `FW-MCP-SCREENSHOT-UNSUPPORTED` if it has none.
- **Trusted input.** In a managed browser, `fw_drive` reports a covered target and does not click it.
- **Browsers and Delve.** Managed browsers need Chrome, Chromium or Edge; set `FW_CHROME` if `fw` does not find one. `fw debug` needs `dlv` (`go install github.com/go-delve/delve/cmd/dlv@latest`), which does not support `windows/arm64`.
- **Build versions once.** Pass `grpcws.WithBuildVersionSource(myApp)` instead of repeating the values of `app.WithBuildVersion` in `grpcws.WithServerBuildVersion`. The app reports the versions given to its most recent `Handler` call.
- **SSR under load.** `app.WithSSRShellFallback()` turns an admission 503 for a GET into the client-render shell. Leave it off for routes whose first paint must carry data, or list them as skip patterns.
- **Behind a trusted proxy.** Wrap the handler in `app.ResolvePeer(cidrs...)`, then opt in with `app.WithResolvedPeer()`, `rpc.WithResolvedPeer()`, `rpc.WithFormResolvedPeer()`, `rpc.RateLimitConfig.UseResolvedClient` or `grpcws.WithResolvedPeer()`. Without `ResolvePeer` these options change nothing.
- **Cross-tab cache.** `rpc` invalidations now reach other tabs, so a query you worked around by hand may refetch twice. Remove the workaround.

---

## Migrating to v1.18.0 <!-- fw:history -->

The additions are opt-in. Existing admission implementations and HTTP/1.1 WebSocket clients continue to work.

- **SSR admission contexts.** An admission type may implement `AcquireContext(ctx, pattern) (context.Context, func(), error)` in addition to `Acquire`. Werks uses the returned context for route loaders and rendering, and calls its release function when rendering ends. This extends the existing `WithSSRDeadline` and `WithSSRObserver` options: the deadline still includes queue time, while the observer still reports queue, loader and first-byte timing. There is no second deadline or observer API.
- **HTTP/2 Extended CONNECT.** On Go 1.28, enable `http.Server.HTTP2Config.EnableConnectProtocol` on every server or proxy hop. `grpcws.Server` and `UpstreamProxy` accept CONNECT with `:protocol=websocket`; native clients can opt in with `grpcws.WithExtendedConnect(true)`. The existing HTTP/1.1 Upgrade path remains available. A browser probe can verify the HTTP/2 negotiation in Chromium.
- **Feed scaffold.** Run `fw new --template=feed` to create the feed application. The generated module pins the released framework version. Its server takes admission, drain, shutdown and health from `wire.New`, and serves an authenticated status endpoint with `operator.New(...).Handler()`. Wire has no server-side migrate adapter, so migration runs through `fw migrate plan|apply scripts/001_feed.json` and fw-wire. The template ships a `fw.gen.json` selection and the files `fw generate` writes from it; its `README.md` says where serve, migrate and status run.

---

## Migrating to v1.17.0 <!-- fw:history -->

Nothing to change: every addition is opt-in and existing code builds as before. Two stream fixes change timing that code may have relied on by accident.

- **Overlays.** Set `a11y.PositionOptions{Logical: true}` so `BottomStart` and the other start and end placements follow the popup's text direction, and `ZIndex` to keep a popup above a sticky header. Put `a11y.OverlayRootAttr` (`data-fw-a11y-overlay-root`) on a body-level portal root so a modal `FocusTrap` does not make it inert. CSS `zoom` on an ancestor is now measured automatically.
- **Pointer capture.** `h.ElRef` releases the pointers it captured when its element unmounts, so a drag that ends with the element no longer leaves capture behind.
- **Streams.** After `cancel()` returns, no message or error callback of that subscription runs, and `OnDone` runs after the last callback that was already running. On js/wasm, `rpc.ResumeFromCursor()` now drops an event whose `id:` the connection already delivered.
- **SSR admission.** `app.WithSSRDeadline(d)` sets a deadline from the start of the render, so time spent waiting in `WithSSRAdmission` comes out of what loaders get. `app.WithSSRObserver(fn)` receives an `app.SSRAdmissionEvent` per rendered route with the queue, loader and first-byte times and the outcome.
- **gRPC-WebSocket.** `grpcws.WithCloseOnDeliveryDenial(true)` closes the whole socket with code 1008 when a delivery check denies a stream, on `Server`, `UpstreamProxy` and the routed proxy. `grpcws.WithServerBuildVersion(current, tolerated...)` retires old builds from the same values as `app.WithBuildVersion`; an explicit `WithBuildPolicy` still wins.
- **Rate limits.** Set `KeyFunc: app.ResolvedPeerKeyFunc()` in the rate limiter's config to key it by the address `app.ResolvePeer` trusted. Requests without a resolved peer fall back to the socket address.

## Migrating to v1.16.0 <!-- fw:history -->

Nothing to change: every addition is opt-in and existing code builds and behaves as before.

- **Image previews.** Show a dropped, pasted or chosen file before upload with `file.PreviewURL(ctx)` (an `h.EventFile` or `device.File`) and `h.ImagePreview(p, alt)` or `h.SrcPreview(p)`. The URL is revoked when the owner of `ctx` is disposed. Browsers block `blob:` images under the default strict CSP, so add `app.WithImagePreviews()` to the handler options, or add `img-src 'self' blob:` to a CSP you write yourself. String `blob:` and `data:` URLs are still rejected by `sanitize.URL`.
- **Large photos.** `small, err := file.Shrink(ctx, device.ShrinkOptions{MaxEdge: 2000})` makes a `device.File` smaller in the browser, turned upright, before its bytes enter Wasm memory. Call it from `app.Go`, then use `small.Bytes`, `small.JSBlob` or `small.PreviewURL`. A picture that is small enough already comes back as it is, with its metadata, such as the place a photo was taken; so `Shrink` is not a way to remove metadata. `Type` and `Quality` are optional. Read the type from `small.Type`: a browser that cannot write WebP gives a JPEG, or a PNG when the picture has transparent pixels. The error matches `device.ErrUnsupportedType` when the browser cannot read the picture. `Shrink` needs no extra CSP source; only showing the result does.
- **Typing and composition.** `h.Event.InputData()` and `h.Event.InputType()` read a `beforeinput` or `input` event's text and kind, and `IsComposing()` tells an IME composition apart. A filter that refuses characters should skip composing events. In tests, set them with `testkit.EventData{InputData: ..., InputType: ...}`.
- **Clipboard.** `device.ClipboardWriteTextAsync` is the portable way to copy text; its callback receives `device.ErrPermissionDenied` or `device.ErrUnavailable`, and `device.Mock` records writes in tests.
- **Routed gRPC-WebSocket proxy.** Pass server options such as `WithDeliveryCheck`, `WithBuildPolicy`, `WithQueueBudget` and the queue and message limits to `NewRoutedUpstreamProxy` with `grpcws.WithProxyServerOptions(...)`. Routes, admission and completion work as before.

## Migrating to v1.15.0 <!-- fw:history -->

Existing applications can keep their current build and check commands. Only the optional Wire operations need the [Wire adapter](https://github.com/monstercameron/GoWebFrameWire/blob/v0.3.0/docs/fw-adapter.md), published as `providers/sql/cmd/fw-wire` at Wire v0.3.0. Install the reviewed adapter with Go 1.28rc1 and set `FW_WIRE_ADAPTER` to the absolute path of the installed binary in a trusted directory. Werks and its CLI keep their Go 1.25 minimum.

```sh
GOWORK=off GOTOOLCHAIN=go1.28rc1 go install github.com/monstercameron/GoWebFrameWire/providers/sql/cmd/fw-wire@v0.3.0
export FW_WIRE_ADAPTER="$(go env GOPATH)/bin/fw-wire"  # adjust if GOBIN is set
fw check --wire wire.json --json
fw migrate plan migrations.json --json
fw migrate apply migrations.json --json
fw serve --wire wire.json --app /opt/feed/bin/server
fw status --url https://admin.example.org/status --app feed-a --json
```

- **Check.** Start with `{"drainDelay":"3s","secrets":{"db":"env:APP_DB"}}` in `wire.json`. The static validator reports the effective delay, its source and the number of unresolved secrets in `data.wire`. It rejects invalid gateway routes, unknown or duplicate fields and documents over 1 MiB. `fw` also refuses a document that mixes `gateway` with `drainDelay` or `secrets`, and one that refers to `/_fw/mcp`. It opens no listeners and reads no secrets. A valid document proceeds to the usual project checks, which execute project tests. Run them only in a trusted checkout, without operator credentials.
- **Migrate.** Use the [reviewed SQL format](https://github.com/monstercameron/GoWebFrameWire/blob/v0.3.0/providers/sql/README.md#explicit-migrations). Plan assumes an empty ledger and never opens the database. Only apply reads `WIRE_MIGRATION_DSN`. For SQLite supply a file path. For MySQL or PostgreSQL supply the appropriate driver DSN. Review the ledger after any interruption.
- **Serve.** The application executable receives the same validated JSON on stdin, inherits application settings and writes directly to stdout and stderr. Serve strips both operator credentials and the adapter path. It accepts no `--json`. The compiled app must consume stdin, check runtime policies and registrations, and handle shutdown. Static validation cannot inspect routes compiled into an arbitrary binary. Never mount development tools in that binary.
- **Status.** Supply `WIRE_STATUS_TOKEN` through the environment for this operation only. Choose a trusted HTTPS URL without user info, query or fragment. Redirects are disabled. The snapshot must match `--app`. Check the returned readiness field even on success.

Serve, status and migrate operate independently of `fw.json`. The new finite commands print JSON data by default and the usual envelope with `--json`. Use an absolute helper path. An unset or relative path exits 4, invalid requests exit 2, and runtime failures exit 1. The helper receives a minimal environment with only the credential needed by its operation. Keep credentials out of arguments, SQL and migration names.

## Migrating to v1.14.0 <!-- fw:history -->

v1.14.0 removes and renames nothing, so an application builds unchanged. Five behaviours changed.

**`anim.Slide` and `anim.Scale` animate `translate` and `scale`, not `transform`.** They now compose with a transform the element already has, such as the placement from `a11y.PositionOverlay`, and a finished entrance no longer stays applied. An element that sets its own CSS `translate` or `scale` property is overridden while the effect runs. A custom `Transition` whose keyframes set `transform` still replaces the element's transform while it runs; write those keyframes with `translate`, `scale` or `rotate` to compose instead.

**`fw export` refuses to overwrite a public file.** When a file the export generates (`404.html`, `upload-plan.json`, `functions/_middleware.js`) has the same path as a file in the public folder, the export now fails with `FW-EXPORT-COLLISION` and names both paths. Before, the public file was silently replaced. Rename or remove the public file. A host config file in the public folder (`_headers`, `vercel.json`, `nginx.conf`, `Caddyfile`) is different: it is kept as it is, and `fw export` skips the one it would have generated and prints a warning, so its cache and isolation rules are then yours to write.

**`anim.IfInOut` keeps each direction's timing.** The exit animation used to borrow the enter effect's duration and easing. It now uses the exit effect's own. A transition that relied on the old behaviour can set the exit timing on the exit effect, or pass the same options to both. When only one of the two effects sets timing, it still applies to both directions.

**Menubar triggers can be disabled.** Code that disabled a menubar trigger with `h.DisabledIf` on the button should also pass `MenubarOptions.Disabled` or `DisabledFn`, so arrow keys skip the trigger and the tab stop never lands on it. Without them the controller cannot know the trigger is disabled.

**Native lifecycle hooks need a registrar on the context.** On native builds, `observers.OnPageHide` and `observers.OnBeforeUnload` now go only to the registrar carried by the context (`observers.WithLifecycleHooks`). There is no longer a process-wide default to fall back on. Browser builds are unchanged.

## Migrating to v1.13.0 <!-- fw:history -->

v1.13.0 removes and renames nothing, so an application builds unchanged. Two behaviours changed.

**A custom `rpc.WithTransport` function also receives streams.** `StreamDef.Subscribe` and `SubscribeWith` used to bypass a `TransportFunc` on the context and open a connection. They now call it with `rpc.KindStream`, passing a `*rpc.StreamFeed` as the output: send messages with `feed.Message`, and end the stream with `End`, `Fail`, `Truncate`, `Cancel` or `DeadlineExceeded`. A transport that only handles queries and actions should return an error for `KindStream`; the subscription then ends as failed. Tests that use `testkit` need no change.

**The native gRPC client requires the `grpc-ws.v1` subprotocol.** A server that answers the WebSocket upgrade without selecting `grpc-ws.v1`, or selects another protocol, is now refused with `FW-RPC-BAD-REQUEST`, as the Wasm client already did. `grpcws.Server` and `UpstreamProxy` always select it; a proxy in between must pass `Sec-WebSocket-Protocol` through.

## Migrating to v1.12.0 <!-- fw:history -->

v1.12.0 removes and renames nothing, and every new API is opt-in, so an application builds and behaves unchanged. One tool behaviour changed.

**`fw vet` and `fw doclint` skip nested checkouts.** A directory below the project root that has its own `.git` (a git worktree or a cloned repository) is no longer scanned, so another branch's files stop adding findings to this project's. To check such a checkout, run the command in it.

## Migrating to v1.11.0 <!-- fw:history -->

v1.11.0 removes and renames nothing, so an application builds unchanged. Four behaviours changed.

**A gRPC upstream that ends without `grpc-status` is an error.** The `rpc/grpcws` bridge used to report such a call as OK; it now ends it as `Internal`. An upstream that relied on an implicit OK must send `grpc-status: 0`. The Wasm client also refuses a connection whose server did not select the `grpc-ws.v1` subprotocol, so a proxy in between must pass `Sec-WebSocket-Protocol` through.

**`rpc.IdempotencyMiddleware` coalesces across dispatches.** Its in-flight table used to be created per wrapped handler, so two identical concurrent actions with the same `Idempotency-Key` both ran. They now share one execution per middleware instance (keys are scoped by procedure), which is what the middleware always promised. If you built one middleware value and relied on separate procedures never sharing a table, nothing changes: keys include the procedure name.

**`fw vet` checks nil tracks in more files.** The nil-track check now resolves receivers by type, so `list.At(nil, i)` and the other tracked reads are errors even in a file that does not import `rx`. Pass the real `*rx.Track`, or `rx.Untracked()` for an untracked read.

**Generated replay tests need an app.** `fw_replay_to_test` and `fw_export_test` in `fw mcp` take an `appFactory` and emit `testkit.WithApp`. Without one, the generated file says it is an incomplete scaffold and calls `t.Skip`, instead of passing on comments that looked like assertions.

## Migrating to v1.10.0 <!-- fw:history -->

v1.10.0 removes and renames nothing, so an application builds unchanged. Three behaviours changed.

**Clearing a bound number input sets the value to 0.** `h.BindIntValue`, `h.BindIntValueFn`, `h.BindFloatValue` and `h.BindFloatValueFn` used to keep the last number when the user emptied the box, so the form saved a value the user had deleted. An empty box now writes 0 and stays empty while the user types. If your form must tell "empty" apart from 0, bind a string field and parse it yourself, or validate the field as required.

**`testkit.Env.AssertNoLeaks` reports owners left on the test environment.** It used to dispose the environment's root before looking, so it could never find a leak. It now counts the `rx.Owner`s still attached to `env.Ctx()` after the DOMs are disposed, and on Go 1.25, where the goroutine leak profile is missing, it compares goroutine counts. A test that binds a router or starts work directly on `env.Ctx()` and never disposes it now fails. Give that work its own scope: `ctx, owner := rx.NewRootContext(env.Ctx())`, use `ctx`, and call `t.Cleanup(owner.Dispose)`.

**`FlushMicrotasks(nil)` no longer runs microtasks scheduled without a runtime.** Microtask queues now belong to an `rx.Runtime` instead of a package global, so work queued with a context that has no runtime has no queue to flush and runs on the automatic timer. Flush with the context the work was scheduled on.

## Migrating to v1.9.0 <!-- fw:history -->

v1.9.0 removes and renames nothing, so an application builds unchanged. Two behaviours changed.

**`validate.(*TypedForm[T]).Submit` runs your function off the event handler.** The handler still checks for a submission in flight, marks every field touched and validates synchronously, but a valid form now runs `fn` on its own goroutine. `fn` may await an RPC directly, without `app.Go`, and `Submitting()` stays true until it returns. Its context is cancelled when the form's owner is disposed. Code that called the handler and then read the result on the next line must wait for it: in a test, wrap the test in `synctest.Test` and call `synctest.Wait()` after the handler, the same way tests of `rx.Action` already wait. A panic in `fn` is reported as `FW-CONC-PANIC` and resets the form.

**The `fw dev` blocking-handler check follows the context.** `FW-APP-BLOCKING-HANDLER` now fires only when code awaits a Promise with the context of the handler that is running. Work started with `app.Go`, `rx.Action`, `rx.Resource` or an `rpc` query gets a context without that mark, so it no longer panics because some other handler happened to be running. A goroutine you start yourself with the component's context, outside those entry points, is still treated as part of the handler; start it with `app.Go` instead.

## Migrating to v1.6.0 <!-- fw:history -->

v1.6.0 renamed and re-shaped about 90 exported APIs and removed the old spellings (the full before/after table is in [api-naming.md](./api-naming.md#renamed-in-v160)). Run `fw update --dry-run` to preview and `fw update` to apply. The tool type-checks your code with `go/types` before and after rewriting, so it rewrites only the calls whose receiver resolves to a framework type, and it reports the rest. Every edit and every piece of advice carries the rule code `FW-UPDATE-V16-NAMES`.

**Rewritten automatically**

- Package functions, including aliased imports, dot imports in call position, and function values: `h.BindText`, `h.BindInt`, `h.Show`, `rx.MapGetter`, `router.IsActive`, `rx.IsPending` become `h.Text`, `h.TextInt`, `h.If`, `rx.View`, `router.Active`, `rx.TransitionPending`.
- Calls whose first argument becomes `.Get`: `h.TextOf(x)`, `h.IntOf(x)`, `h.ShowSignal(x, f)`, `h.KeySignal(x, f)`, `rx.MapRead(x, fn)`; `h.TextMap` and `h.FieldText` become `h.Text(rx.View(x.Get, fn))` when the file already imports `rx`; `router.LastNavTiming(rc, t)` becomes `rc.NavTiming(t)`.
- Methods that are unambiguous by name and shape: `.CanUndo()(t)` and `.CanRedo()(t)`; `.HasUndo(t)` and `.HasRedo(t)` when the argument is an identifier or `rx.Untracked()`; in files that import `a11y`, `TriggerItem`, `PanelItem`, `ChipAttrs`, `RemoveBtnAttrs`, `CellItem`, `DialogItem`, `GridItem`, `RowItem`, `StepItem`, `RegionItem`, `ToastItemAttrs` and `OpenPopup`. `RemoveByKey` and `UpdateByKey` are handled by `FW-UPDATE-KEYEDLIST`.

**Reported as advice, never rewritten.** Methods such as `.Is(t, k)`, `.Loading(t)`, `.Pending(t)`, `.Ready(t)`, `.Value(t)`, `.Dirty()`, `.Valid(t)`, `.Settled(t)`, `.Open()`, `.Expanded(id, t)` and `.Completed(i, t)` share their names with unrelated methods. When the call has the exact shape the table lists and the file imports the owning package, `fw update` reports the suggested spelling in `hints` and asks you to check the receiver type. Calls with a literal `nil` source, calls with an unexpected argument count or explicit type arguments, `h.TextMap` and `h.FieldText` in a file that does not import `rx`, and renamed functions used as values that also change shape are reported the same way.

**Second pass.** The same release also reshaped the remaining handle-returning methods (the second table in [api-naming.md](./api-naming.md#second-pass)). `fw update` rewrites the spellings that are unambiguous in the source text and reports the rest.

Rewritten automatically, in files that import the owning package:

```text
// before                                          // after
h.BindValueTo(sig)                                 h.BindValue(sig)
h.Each(items, render)                              h.ForValues(items, render)
rc.PathValueSignal("id").Get(t)                    rc.PathValue(t, "id")
rc.QuerySignal("q")                                rx.At(rc.Query, "q")
items = append(items, dlg.TriggerAttrs()...)      items = append(items, dlg.Trigger())
d.Open().Get(t); d.Open().Set(true)                d.IsOpen(t); d.OpenSignal().Set(true)
rx.AutoSave(ctx, src, save, time.Second)           rx.AutoSave(ctx, src, time.Second, save)
```

The list also covers the other `h.Bind…To` binders, `ParamsSignal` and `ParamsResultSignal`, `GetKey`, `PeekKey` and `GetRaw`, `FallbackActive`, `UsingWebWorkers`, `RouteLoaded` and `OpenAt`, the DataGrid and TableSort header helpers, the spread of every `…Attrs()` slice, handle reads such as `.Pages().Get(t)`, `.FieldError("x")(t)` and `.VisibleRows().Get(t)`, and the argument order of `rx.AutoSave`, `rpc.NewOptimisticAction`, `rpc.NewPagedQueryFunc`, `rpc.NewRecordWireCodecWithLimit`, `app.NewProxyMiddleware` and `virtual.NewDataGrid`. A constructor is reordered only when its arguments show the old order (a function literal where the new order has a value, a duration where it has a function); when the order cannot be told, the call is reported instead, which keeps a second run from swapping the arguments back. `rc.PathValue(k)` and `rc.Query(k)` become `rc.PeekPathValue(k)` and `rc.PeekQuery(k)` only when the receiver is known to be a `*router.Context` (a `router.From(ctx)` call, a declaration, or the name `rc`); a `net/http` request keeps its method names and is never touched.

Reported only: `.Selected()`, `.Active()`, `.Focused()`, `.Value()`, `.Items()`, `.Len()`, `.Errors()`, `.State()`, `.Error()`, `.Touched()`, `.Locale()`, `.Loaded(l)`, `.Set(i, v)` on a list, `res.Peek()` on a Resource, `asyncMemo.Get(t)`, `formHandle.Attrs()`, a removed handle used as a value, `h.DblClick` and `h.RightClick` with options, and `rx.Optimistic` with a base that is not `sig.Get`. A value that was a handle and is now an `rx.Getter` is called as `getter(t)`, not `getter.Get(t)`; the compiler points at each of them.

**Third pass.** The release also removed the `Get` prefix from the web and auth functions, made the function results below return an `rx.Getter`, and turned the remaining web, auth and idb handles into tracked reads (the third table in [api-naming.md](./api-naming.md#third-pass-the-remaining-packages-and-function-results)). The same rules apply: only files that import the owning package are touched.

```text
// before                                          // after
device.GetCurrentPosition(ctx)                     device.CurrentPosition(ctx)
idb.GetAll[T](tx, store)                           idb.All[T](tx, store)
h.If(observers.PrefersDark(ctx).Get, f)            h.If(observers.PrefersDark(ctx), f)
pwa.Online(ctx).Peek()                             pwa.Online(ctx)(rx.Untracked())
dark := observers.PrefersDark(ctx); dark.Get(t)    dark := observers.PrefersDark(ctx); dark(t)
reg.UpdateAvailable().Get(t)                       reg.IsUpdateAvailable(t)
bp.AtLeast("md")(t)                                bp.IsAtLeast(t, "md")
idb.NewVersionedCodec(2, encode, decoders, nil)    idb.NewVersionedCodec(2, decoders, encode, nil)
```

Rewritten automatically: `auth.GetPasskey`, `device.GetCurrentPosition` and `GetNetworkInfo`, `media.GetUserMedia`, `push.GetSubscription`, `storage.GetCookie` and `idb.GetAll`, `GetAllKeys`, `GetRange`, `TxGetRange`, `TxGetByIndex`; the `.Get(t)`, `.Get` and `.Peek()` reads of every function that now returns a getter (`rx.Const`, `rx.Deferred`, `rx.TransitionPending`, `anim.MotionPreference`, `h.ActivityVisible`, `i18n.Locale`, `app.WatchMemoryPressure`, `device.ObserveMotion` and `ObserveOrientation`, `pwa.Online` and the `observers` queries), including a variable assigned from such a call; chained handle reads `.UpdateAvailable()`, `.CanInstall()`, `.AtLeast(n)`, `.Below(n)`, `.Loading()`, `.VersionOutdated()`, `.Ready()` on a synced list, `.Authenticated()`, `.Err()`, `.Status()`, `.PendingCount()`, `.IsLeader()`, `.LeaderID()`, `.Peers()` and `.Presence()` followed by `.Get(t)`, `(t)` or `.Peek()`; `queue.Paused(t)`; and the `DictCol` methods `GetString`, `SetString` and `GetID`. A bare `x.Err()` is never reported, because the name is too common. Where `rx` is not imported, a `.Peek()` rewrite is reported instead of applied.

Reported only: `session.Get()` and `session.Track(t)` in files that import `auth`, because the two names swapped meaning (`Get()` is now `Peek()` and `Track(t)` is now `Get(t)`); `idb.NewVersionedCodec` when the argument order cannot be told from the call (a function literal second means the old order, which is swapped); hand-written implementations of `media.Provider.GetUserMedia` and of `idbsync.LeaderElection.IsLeader()`; and a type assertion on `i18n.Locale(ctx)`, which now returns a getter (bind a signal you keep with `i18n.WithLocaleSignal`).

**The compiler is the final check.** `go build ./...` names every removed spelling that remains. Apply the advice by hand, then rebuild until it is clean.

## Static Analysis (`fw vet`) & 5-Pillar `fw doclint`

### `fw vet` AST Checks

`fw vet` inspects your Go AST for framework-specific footguns:

- `FW-VET-GLOBAL-SIGNAL` — package-level mutable `*rx.Signal` in shared/SSR packages (use component structs or `rx.Provide`).
- `FW-VET-EFFECT-SSR` — `rx.Effect` writing component state that is skipped during SSR initial render (use `rx.WatchSync` for immediate synchronous updates or `rx.NewMemo` for derived values; reserve `rx.Effect` for post-mount client side effects).
- `FW-VET-UNSAFE-URL` — audited call to `h.UnsafeURL`.
- `FW-VET-RAW-CSS` — audited call to `css.RawDecl` or `css.UnsafeExternalClass`.
- `FW-VET-TABLE-TBODY` — `h.Tr` directly inside `h.Table` without `h.Tbody` (prevents hydration mismatch with HTML5 implicit `<tbody>`).
- `FW-VET-BANNED-WASM-IMPORT` — banned heavy imports (`reflect`, `fmt`, `regexp`, `net/http`, `encoding/json`, `html/template`, `log/slog`, `database/sql`) in core Wasm targets.
  Why dev Wasm still links `encoding/json/v2`, `reflect` and `fmt`: they come in only with the `fwdev` build tag, which `fw dev` sets. Under that tag `internal/devhook` imports `reflect` and `encoding/json`, `fwlog` imports `fmt`, and `app` and `devtools` import `encoding/json`, which Go 1.27 implements on `encoding/json/v2`. Production builds (no `fwdev` tag) link none of them; `fw size` names these owners when it reports them as heavy imports.
- `FW-VET-PARALLEL-CLOSURE` — `parallel.Define` task closure capturing mutable external state that will not transfer to Web Workers.
- `FW-VET-INIT-DOM` — DOM manipulation inside package `init()`.
- `FW-VET-CSP-WILDCARD` — a `app.CSPSources` source that is a bare scheme (`https:`, `data:`, `blob:`) or `*`, which allows every host of that scheme. Name the hosts instead, or add `//fw:ignore FW-VET-CSP-WILDCARD <reason>` above the line.

### `fw doclint` 5-Pillar Checks

`fw doclint` keeps repository documentation synchronized with the codebase:

1. **Relative Links & Images (`FW-DOC-PATH`):** Every relative Markdown link and image resolves to an existing file on disk.
2. **CLI Flags (`FW-DOC-FLAG`):** Every `--long-flag` in documentation prose is a real `fw` CLI flag.
3. **Go Syntax (`FW-DOC-GO-SYNTAX`):** Every fenced `go` code block parses cleanly with `go/parser`.
4. **CLI Subcommands (`FW-DOC-CMD`):** Every `fw <subcommand>` reference matches an implemented subcommand.
5. **Error Codes (`FW-DOC-ERRCODE`):** Every `FW-*` code mentioned exists in `internal/errcode/errcode.go`.

---

## Hardened MCP Server (`fw mcp`) & `devtools`

`fw mcp` exposes a structured Model Context Protocol control plane designed for safe autonomous AI development:

### Security Boundaries

- **Loopback-only HTTP bridge (`/_fw/mcp`)** with strict `Host` allowlisting and `403` rejection on any non-empty browser `Origin` header (preventing DNS rebinding and cross-origin drive-by attacks).
- **Dual 256-bit tokens** and **exclusive write leases** (`fw_lease_acquire`, `fw_lease_renew`, `fw_lease_release`, `fw_lease_status`) coordinate multi-agent edits safely.
- **`os.Root`-confined AST CRUD** with dual-target `-overlay` Go type verification before writing (`FW-MCP-AST-VERIFY`, `FW-MCP-AMBIGUOUS-TARGET`).

### MCP Tool Families

- **Managed browsers and page capture:** `fw_browser_open`, `fw_browser_close`, `fw_browser_list`, `fw_console`, `fw_network`, `fw_wait_for`, `fw_screenshot`, `fw_inspect`, `fw_snapshot`, `fw_why`, `fw_drive`, `fw_profile`, `fw_component_tree`, `fw_component`, `fw_highlight`, `fw_a11y_audit`, `fw_styles`, `fw_css_coverage`.
- **Conditions, faults and performance (managed browsers):** `fw_emulate`, `fw_matrix`, `fw_net_fault`, `fw_offline`, `fw_targets`, `fw_storage`, `fw_permissions`, `fw_webauthn`, `fw_trace`, `fw_cpu_profile`, `fw_metrics`.
- **Pause points and step debugging:** `fw_breaks`, `fw_break_config`, `fw_probes`, `fw_stack`, `fw_debug_start`, `fw_debug_break`, `fw_debug_clear`, `fw_debug_continue`, `fw_debug_step`, `fw_debug_state`, `fw_debug_eval`, `fw_debug_stop`, `fw_debug_list`.
- **AST & Scaffolding:** `fw_route_list`, `fw_route_create`, `fw_route_update`, `fw_route_delete`, `fw_rpc_list`, `fw_rpc_create`, `fw_rpc_delete`, `fw_theme_get`, `fw_theme_set_token`, `fw_theme_delete_token`, `fw_scaffold_new`, `fw_import_html`, `fw_i18n_audit`, `fw_i18n_add_key`, `fw_parallel_list`, `fw_parallel_create`.
  `fw_route_list` returns each registration of `Handle`, `HandleIndex` or `HandleFunc` (and `Route`) in `targets.routes`, with `handlerKind` set to `funcLiteral` (a closure, reported as `func literal`), `function`, `method` (a method value), `call` (a wrapped handler such as `wrap(page)`) or `other`. A path or handler that is not a literal, a name, or a call is still listed as written, with a `warnings` entry. A route inside `Prefix` is listed without its prefix, with a warning. Empty lists are `[]`, never `null`.
- **Config, Flags & Build Gates:** `fw_config_get`, `fw_config_set`, `fw_config_patch`, `fw_config_reset`, `fw_feature_list`, `fw_feature_enable`, `fw_feature_disable`, `fw_flag_create`, `fw_flag_update`, `fw_flag_delete`, `fw_build`, `fw_build_report`, `fw_vet`, `fw_test_run`, `fw_size_analyze`, `fw_doclint`, `fw_export`, `fw_reprobuild`, `fw_symbolicate`, `fw_doctor`, `fw_error_code_lookup`, `fw_job_status`, `fw_job_cancel`.
- **Live Dev Runtime Inspection, Replay & Recording (via `.fw/dev.json` bridge):** `fw_session_list`, `fw_signal_list`, `fw_signal_get`, `fw_signal_set`, `fw_owner_tree`, `fw_navigate`, `fw_reload`, `fw_trace_causal`, `fw_crash_report`, `fw_server_log`, `fw_recording_start`, `fw_recording_stop`, `fw_export_test`, `fw_replay_inspect`, `fw_replay_to_test` (see [14 — Chrome DevTools, Replay & Debugging Guide](14-devtools-and-debugging.md)). `fw_server_log` returns the app server's recent stdout and stderr, redacted, with its last panic and any startup failure. `fw_build` and `fw_crash_report` carry the same output as a `server` section, so a server that panics at startup or after it was up shows without reading the dev log (#161).

### Chrome DevTools Wasm Integration (`devtools`, `-tags fwdev`)

Package `devtools` compiles to **empty zero-byte no-op stubs** in default and `-tags production` builds. When built with `-tags fwdev` (enabled automatically by `fw dev`), installing `devtools.Install` on mount wires native Chrome DevTools integrations directly into your Wasm runtime:

```go
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func MyApp(_ context.Context) h.Node {
	count := rx.New(0).DevKey("counter.value")
	return h.Button(
		h.Type("button"),
		h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
		h.T("Clicks: "),
		h.TextInt(count.Get),
	)
}

func main() {
	// Zero bytes in default/production builds; active under -tags fwdev.
	_ = app.Mount("#app", MyApp, app.WithOnMount(devtools.Install))
}
```

#### What `-tags fwdev` + `devtools.Install(ctx)` Unlocks in Chrome DevTools

- **Performance Panel Custom Tracks (`GoWebFrameWerks` track group):** Reactive flushes, mount/hydration spans, worker dispatches, and Go GC markers emit directly to Chrome's Performance panel (`devtools.TrackGroup = "GoWebFrameWerks"`, `devtools.TraceSpan`, `devtools.TraceMarker`, `devtools.PerfTrace`, `devtools.SetPerfTracksEnabled`).
- **Custom Console Object Formatters (`window.devtoolsFormatters`):** Pretty-prints GoWebFrameWerks signals, reactive owners, and memory snapshots directly in the Chrome Console (enable *Custom formatters* in Chrome DevTools Settings → Console).
- **Elements & Console Inspector (`window.__FW_DEVTOOLS__`):**
  - `__FW_DEVTOOLS__.inspect($0)` — inspects the DOM node currently selected in Chrome's Elements panel (`$0`), showing its Go reactive bindings, owner scope, and event handlers.
  - `__FW_DEVTOOLS__.memory()` — returns live Go runtime & Wasm linear memory metrics (`HeapAllocBytes`, `HeapSysBytes`, `HeapObjects`, `WasmLinearBytes`, `NumGC`, `LastGCPauseUs`, `Goroutines`; matches `devtools.Memory()`).
  - `__FW_DEVTOOLS__.traceUpdates(true)` — toggles live visual DOM update flash highlights whenever reactive bindings mutate the DOM (`devtools.SetTraceUpdatesEnabled`).
  - `__FW_DEVTOOLS__.signals()`, `__FW_DEVTOOLS__.setSignal(key, val)`, `__FW_DEVTOOLS__.causalTrace()`, `__FW_DEVTOOLS__.perfTrace()`, and `__FW_DEVTOOLS__.lastError()`.

---

### Debugging MCP Tools: One Example Each

Every debugging tool, with one example call. Each example is validated against the tool's input schema by `TestDebugDocsExamplesMatchSchemas`. The full loop is in `docs/14` section 9 and the `debug-a-page` skill.

| Tool | Use it to | One example call |
| --- | --- | --- |
| `fw_browser_open` | Start a managed browser on a dev-server page | `{"name":"fw_browser_open","arguments":{"url":"/cart","colorScheme":"dark"}}` |
| `fw_browser_list` | List managed browser sessions | `{"name":"fw_browser_list","arguments":{}}` |
| `fw_browser_close` | Close one managed browser | `{"name":"fw_browser_close","arguments":{"sessionId":"sess-1","leaseId":"lease-1"}}` |
| `fw_drive` | Run user steps (click, type, key, wait) in a browser | `{"name":"fw_drive","arguments":{"sessionId":"sess-1","leaseId":"lease-1","actions":[{"type":"click","selector":"#add-item"}]}}` |
| `fw_wait_for` | Wait for a selector, text, signal, network idle or console line | `{"name":"fw_wait_for","arguments":{"sessionId":"sess-1","condition":"textPresent","text":"Total: 3"}}` |
| `fw_console` | Read console and framework log entries since a cursor | `{"name":"fw_console","arguments":{"sessionId":"sess-1","level":"warn","since":0}}` |
| `fw_network` | Read requests, responses and failures | `{"name":"fw_network","arguments":{"sessionId":"sess-1","failed":true,"includeBodies":false}}` |
| `fw_snapshot` | Element refs and the accessibility tree of the page | `{"name":"fw_snapshot","arguments":{"sessionId":"sess-1"}}` |
| `fw_why` | Which signal, owner and expression produced an element's value | `{"name":"fw_why","arguments":{"sessionId":"sess-1","selector":"#badge"}}` |
| `fw_signal_list` | List the dev-keyed signals and their values | `{"name":"fw_signal_list","arguments":{"sessionId":"sess-1"}}` |
| `fw_signal_get` | Read one signal's current value | `{"name":"fw_signal_get","arguments":{"sessionId":"sess-1","key":"cart.count"}}` |
| `fw_signal_set` | Set a signal to test a hypothesis (needs a lease) | `{"name":"fw_signal_set","arguments":{"sessionId":"sess-1","leaseId":"lease-1","key":"cart.count","value":3}}` |
| `fw_trace_causal` | Causal chain of signal writes and effects | `{"name":"fw_trace_causal","arguments":{"sessionId":"sess-1"}}` |
| `fw_owner_tree` | Reactive owner tree of the mounted page | `{"name":"fw_owner_tree","arguments":{"sessionId":"sess-1"}}` |
| `fw_component_tree` | Mounted components with owner IDs | `{"name":"fw_component_tree","arguments":{"sessionId":"sess-1"}}` |
| `fw_component` | One component's HTML, accessibility subtree and screenshot | `{"name":"fw_component","arguments":{"sessionId":"sess-1","name":"CartBadge"}}` |
| `fw_styles` | Computed styles and the rules that set them | `{"name":"fw_styles","arguments":{"sessionId":"sess-1","selector":"#badge","properties":["background-color"]}}` |
| `fw_css_coverage` | Unused CSS per route | `{"name":"fw_css_coverage","arguments":{"sessionId":"sess-1","routes":["/","/cart"]}}` |
| `fw_breaks` | Snapshots recorded at devtools.Break points | `{"name":"fw_breaks","arguments":{"sessionId":"sess-1","label":"after-add","limit":5}}` |
| `fw_break_config` | Turn a devtools.Break point off, record or pause | `{"name":"fw_break_config","arguments":{"sessionId":"sess-1","leaseId":"lease-1","label":"after-add","mode":"record"}}` |
| `fw_probes` | Read or enable labelled value probes | `{"name":"fw_probes","arguments":{"sessionId":"sess-1","leaseId":"lease-1","enable":["cart.*"]}}` |
| `fw_stack` | Stack of the stopped page at a break | `{"name":"fw_stack","arguments":{"sessionId":"sess-1"}}` |
| `fw_recording_start` | Start recording a reproduction | `{"name":"fw_recording_start","arguments":{"sessionId":"sess-1","label":"badge-wrong"}}` |
| `fw_recording_stop` | Stop a recording and keep its session | `{"name":"fw_recording_stop","arguments":{"recordingId":"rec-1"}}` |
| `fw_replay_inspect` | Summarize a saved .fwreplay.json file | `{"name":"fw_replay_inspect","arguments":{"path":"testdata/cart.fwreplay.json"}}` |
| `fw_replay_run` | Replay a recording in the browser or the testkit | `{"name":"fw_replay_run","arguments":{"path":"testdata/cart.fwreplay.json","target":"testkit","appFactory":"cart.NewApp()","imports":["example.com/shop/cart"],"headless":true,"stampHashes":true}}` |
| `fw_replay_to_test` | Write a regression test from a recording | `{"name":"fw_replay_to_test","arguments":{"path":"testdata/cart.fwreplay.json","packageName":"cart_test","testName":"TestBadgeRegression"}}` |
| `fw_debug_start` | Start a Go debugger session on a test or replay | `{"name":"fw_debug_start","arguments":{"leaseId":"lease-1","target":{"test":{"pkg":"./internal/cart","run":"^TestAdd$"}}}}` |
| `fw_debug_break` | Add a Go breakpoint in a debug session | `{"name":"fw_debug_break","arguments":{"id":"dbg-1","file":"internal/cart/cart.go","line":42}}` |
| `fw_debug_clear` | Remove a Go breakpoint | `{"name":"fw_debug_clear","arguments":{"id":"dbg-1","breakpointId":1}}` |
| `fw_debug_continue` | Run a debug session to its next stop | `{"name":"fw_debug_continue","arguments":{"id":"dbg-1"}}` |
| `fw_debug_step` | Step over, into or out of the current line | `{"name":"fw_debug_step","arguments":{"id":"dbg-1","kind":"over"}}` |
| `fw_debug_state` | Locals, arguments and goroutines at the stop | `{"name":"fw_debug_state","arguments":{"id":"dbg-1","depth":2}}` |
| `fw_debug_eval` | Evaluate a Go expression in the stopped frame | `{"name":"fw_debug_eval","arguments":{"id":"dbg-1","expr":"len(items)"}}` |
| `fw_debug_list` | List debug sessions | `{"name":"fw_debug_list","arguments":{}}` |
| `fw_debug_stop` | End a debug session | `{"name":"fw_debug_stop","arguments":{"id":"dbg-1","leaseId":"lease-1"}}` |
| `fw_test_run` | Run test lanes (unit, race, wasm, browser, ...) | `{"name":"fw_test_run","arguments":{"lanes":["unit"]}}` |
| `fw_test_failures` | Artifacts of a failed test run | `{"name":"fw_test_failures","arguments":{"runId":"run-1"}}` |
| `fw_server_log` | Recent lines of the dev server log | `{"name":"fw_server_log","arguments":{"lines":100}}` |
| `fw_trace` | Record a Chrome trace while running steps | `{"name":"fw_trace","arguments":{"sessionId":"sess-1","durationMs":2000}}` |
| `fw_cpu_profile` | Record a CPU profile while running steps | `{"name":"fw_cpu_profile","arguments":{"sessionId":"sess-1","durationMs":2000,"topN":10}}` |
| `fw_profile` | Scale profile counters of the watchers and lists | `{"name":"fw_profile","arguments":{"sessionId":"sess-1","topN":5}}` |
| `fw_metrics` | Page metrics of the managed browser | `{"name":"fw_metrics","arguments":{"sessionId":"sess-1"}}` |
| `fw_net_fault` | Inject failures, delays or hangs into requests | `{"name":"fw_net_fault","arguments":{"sessionId":"sess-1","leaseId":"lease-1","rules":[{"rpc":"cart.Add","status":500,"once":true}]}}` |
| `fw_targets` | Workers, frames and other targets of the page | `{"name":"fw_targets","arguments":{"sessionId":"sess-1"}}` |
| `fw_storage` | List, read or clear browser storage | `{"name":"fw_storage","arguments":{"sessionId":"sess-1","area":"localStorage","op":"list","limit":20}}` |
| `fw_webauthn` | Virtual passkey authenticator | `{"name":"fw_webauthn","arguments":{"sessionId":"sess-1","op":"list"}}` |
| `fw_emulate` | Emulate colour scheme, locale, network, CPU or viewport | `{"name":"fw_emulate","arguments":{"sessionId":"sess-1","leaseId":"lease-1","colorScheme":"dark"}}` |
| `fw_matrix` | Run the same checks across environment cells | `{"name":"fw_matrix","arguments":{"sessionId":"sess-1","leaseId":"lease-1","axes":{"colorScheme":["light","dark"]},"checks":["console","overflow"]}}` |
| `fw_a11y_audit` | Accessibility findings for the page or one element | `{"name":"fw_a11y_audit","arguments":{"sessionId":"sess-1"}}` |
| `fw_crash_report` | Crash report of the page's last failure | `{"name":"fw_crash_report","arguments":{"sessionId":"sess-1"}}` |
| `fw_symbolicate` | Map a stripped Wasm stack trace back to source | `{"name":"fw_symbolicate","arguments":{"symFile":"dist/app.sym.json","trace":"wasm-function[12]"}}` |
| `fw_size_analyze` | Wasm size, heavy imports and CSS split by source | `{"name":"fw_size_analyze","arguments":{"wasmPath":"dist/app.wasm"}}` |
| `fw_budget_check` | Check size and interaction numbers against budgets | `{"name":"fw_budget_check","arguments":{"sizeBudgetBytes":300000,"wasmPath":"dist/app.wasm"}}` |
| `fw_doclint` | Check docs pages for the five-pillar rules | `{"name":"fw_doclint","arguments":{"rootDir":"docs"}}` |
| `fw_session_list` | List connected browser sessions | `{"name":"fw_session_list","arguments":{}}` |

## Headless Full-Stack Testing (`testkit`) & Real Wasm Tests (`gowasmexec`)

Package `testkit` provides a zero-dependency headless reactive DOM, SSR + hydration round-trip verifier, deterministic fakes, and leak detection (`FW-CONC-LEAK`):

```go
package example

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestCounterHydrationAndClicks(t *testing.T) {
	mux := router.New()
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		n := rx.New(0)
		return h.Main(
			h.P(h.Attr("data-testid", "val"), h.TextInt(n.Get)),
			h.Button(h.Type("button"), h.Click(func() { n.Set(n.Peek() + 1) }), h.T("Add")),
		)
	})
	a := app.New(mux)

	env := testkit.New(t, testkit.WithApp(a))
	defer env.AssertNoLeaks()

	// Verify SSR HTML + in-place client hydration round-trip:
	dom := testkit.RoundTripHydrate(t, a, "/")
	if got := dom.ByTestID("val").Text(); got != "0" {
		t.Fatalf("got %q, want %q", got, "0")
	}

	dom.ByRole("button", "Add").Click()
	dom.Flush()
	if got := dom.ByTestID("val").Text(); got != "1" {
		t.Fatalf("got %q, want %q", got, "1")
	}
}
```

### Build Constraints for SSR Helpers in Tests

`app.RenderNodeSSR` exists only in native builds. Its js/wasm stub has the same signature so that a package which also builds for Wasm still compiles, but a call panics with `FW-APP-INVALID-CONFIG` because a `string` return cannot carry an error. A test file that calls `RenderNodeSSR` or `(*app.App).Handler` must therefore carry the native constraint at the top (`Handler` is native-only for the same reason):

```text
//go:build !js || !wasm

package example
```

Without the constraint, `GOOS=js GOARCH=wasm go vet ./...` still passes, but `go test` under the Wasm runner fails at the first call. Shared test helpers that only build a view tree can stay untagged.

### Testing an App That Starts in the Browser

`HydrateSSR` renders on the server first. An app that is only served as static files, or a page that loads from a local store, has no server HTML to match. Start it with `MountApp` instead:

```go
package example_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestEventsPage(t *testing.T) {
	mux := router.New()
	mux.Handle("/events", func(_ context.Context, rc *router.Context) h.Node {
		return h.Main(h.T("edit " + rc.PeekQuery("edit")))
	})
	mux.Handle("/about", func(context.Context, *router.Context) h.Node {
		return h.Main(h.T("about"))
	})

	env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/events?edit=new"))
	defer env.AssertNoLeaks()

	dom := env.MountApp()
	if got := dom.Text(); got != "edit new" {
		t.Fatalf("got %q, want %q", got, "edit new")
	}
	dom.Router().Navigate("/about")
	if got := dom.Text(); got != "about" {
		t.Fatalf("got %q, want %q", got, "about")
	}
	dom.Router().Back()
}
```

`MountApp` runs the same start code as `App.Mount` in a browser: it binds the locale, the flags and the setup values, follows guards and redirects, and mounts the page, the not-found page or the error page. A navigation that commits another route disposes the old page and replaces it in the `TestDOM`. Without `testkit.WithLocale`, the app starts in its own default locale. A guard that redirects the first load to another site mounts nothing. To check such a target, call `a.Mux().Resolve(env.Ctx(), url)` and read `Redirect`.

`HydrateSSR` does not replace the page on navigation. Use `MountApp` to test one.

### Additional `testkit` Capabilities

- **Selectors:** `QueryAll` takes tags, `*`, roles, `#id`, `.class`, `[attr]` and `[attr=value]` with the operators `=`, `^=`, `$=`, `*=`, `~=` and `|=` and the flags `i` and `s`, compounds of these, descendant and child combinators, and commas. Any other selector, such as one with a pseudo-class, fails the test, as it does for `QueryAllHandles`, `h.Portal` targets, `h.Delegate` and the `Find`, `FindAll` and `Closest` methods of `h.ElRef`.
- **Drawing on another goroutine:** an answer that arrives on another goroutine draws the page there. `Flush`, the queries and the actions wait for such a drawing, because in a browser it is over before anybody can press. An element that it replaced between a query and a press is looked up again. A drawing that itself waits for the test is given up on after two seconds.
- **Keys from a text field:** a key dispatched on an input, textarea, select or `contenteditable` element reports `h.Event.TargetEditable()`, as in a browser. A key dispatched on the document or window, which is what `h.Shortcut` listens to, takes this from the focused element. Without one, `DispatchDocumentEventData("keydown", testkit.EventData{Key: "/", TargetEditable: true})` says that the key came from a text field.
- **Drag and drop:** `DispatchEventData("dragover", testkit.EventData{DataTypes: "Files"})` is a drag of files over an element, and `TestDOM.DropEffect` returns what the page answered with `h.Event.SetDropEffect`. `DropFiles` and `PasteFiles` deliver the files.
- **Accessible queries:** `ByRole(role, name...)`, `ByLabel`, `ByText`, `ByTestID`, `QueryAll`. Names in `ByRole` and `FindByRole`, and label text in `ByLabel`, are what a screen reader gets: text inside `aria-hidden="true"`, `hidden` or `inert` is left out, so `<button>More<span aria-hidden="true">▾</span></button>` is found by `"More"`. `aria-labelledby` is followed, also to a hidden element, and an `aria-label` inside the content replaces the text it labels. `ByText` still matches all text. Hiding done by CSS is not seen, and `title`, `placeholder` and the `alt` of an image inside another element are not used as names.
- **Deterministic async fakes:** `testkit.MockQuery`, `testkit.DeferredQuery`, `testkit.DeferredAction`, `testkit.MockTask`, `testkit.DeferredTask`, `env.Clock()` (`FakeClock`), `env.Storage()`, `env.Observers()`, `env.SetOnline(bool)`, `env.SetReducedMotion(bool)`.
- **Hydration mismatch testing:** `testkit.RoundTripHydrateMismatch(t, a, path, mutateHTML)`.
- **Real `js/wasm` execution via `tools/gowasmexec`:** A pure-stdlib, shell-free `go test -exec` runner that works cleanly on Windows and Unix without shell-escaping bugs.

---

## Security Model & Strict CSP Summary

GoWebFrameWerks targets a strict production Content Security Policy with **0 `securitypolicyviolation` events** (`FW-SEC-CSP-VIOLATION`) in both dev and production:

```text
default-src 'self';
script-src 'self' 'wasm-unsafe-eval' 'nonce-<n>';
style-src 'self' 'nonce-<n>';
worker-src 'self';
object-src 'none';
base-uri 'none'
```

- **Zero `eval`, zero `new Function`, zero nonceless inline `<script>` or `<style>`.**
- **URL, Attribute & HTML Sanitization:** Automatic `sanitize.URL` on URL attributes, `sanitize.IsBlockedAttr` blocking `on*`/`srcdoc`, and compile-enforced `sanitize.SafeHTML` on `h.RawHTML`.
- **CSS Injection Guard:** Manual ASCII validation on `css.BindProp`, `css.RawDecl`, and `css.Var`.
- **Boot JSON Escaping:** `app.EscapeBootJSON` escapes `<`, `>`, `&`, U+2028, and U+2029 inside `<script id="__fw_boot">`.
- **Transport Hardening:** RPC CSRF Origin validation, `MaxBytesReader` body caps, zip-bomb-bounded `gzip`/`deflate` request decompression, sanitized 5xx errors, and `COOP`/`COEP` support (`app.WithCrossOriginIsolation`).

For the full list of canonical runtime and build error codes, see [error-codes.md](error-codes.md). For the complete defense-in-depth and operator responsibility matrix, see [12 — Security Threat Model](12-security-threat-model.md).

---

**Previous:** [&larr; 06 — Browser Platform, Motion &amp; i18n](06-browser-platform-motion-i18n.md) &middot; **Next:** [08 — Examples &amp; Benchmarks &rarr;](08-examples-and-benchmarks.md)
