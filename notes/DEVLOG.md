# GoWebFrameWerks Engineering Devlog

Tracking notable architectural decisions, bugs uncovered by fuzzing & real Wasm execution, benchmark baselines, and optimization iterations.

---

## v1.27.1 — Wasm SSE Auto-Reconnect and Last-Event-ID Parity (`2026-12-25`)

- Wasm stream reconnect parity (#287). Moved `defaultSSERetry`, `sseCursor`, `sseReconnectDelay`, `runSSE`, `parseSSERetry`, and `lastErrOrClosed` into portable `rpc/sse_reconnect.go` and wired `rpc/transport_subscribe_wasm.go` through `runSSE` so `js/wasm` streams parse `retry:`, send `Last-Event-ID` on reconnect (both direct `fetch` and interceptor paths), wake early on browser `"online"` events, respect `SingleAttempt()` and `ResumeFromCursor()`, and stop cleanly on non-2xx responses or context cancellation.

---

## v1.27.0 — CSS Fallback Preservation, Logical/Table/Typography Helpers, and Unsafe-Attr Message (`2026-12-25`)

- Preserve fallback declarations with `css.DeclsFallback` (#282). Kept `css.Decls`'s tested last-wins contract (`TestDeclsLastWins`) and zero extra allocation (`TestDeclsAllocs`), and added `css.DeclsFallback` setting `keepDuplicates` on `multiDeclRule` so distinct fallback values (e.g. `min-height: 100vh; min-height: 100dvh`) survive in source order while exact duplicates collapse and later overriding rules cleanly replace prior declarations.
- Typed CSS helpers (#283). Added 25 additive helpers in `css/props.go` covering logical sizing, logical padding/borders, tables, text decoration, flex, align-items, and overflow-x/y (`FlexWrapValue` leaves the existing 0-arg `FlexWrap()` intact).
- `FW-SEC-UNSAFE-ATTR` wording (#284). Updated the message and remediation across `internal/errcode`, `docs/error-codes.md`, and `cmd/fw/internal/mcpserver` to mention `style` and point to `css.Style`, `css.CustomProp`, and `data-*`.

---

## v1.26.0 — Client Cookies, DeleteCookie Options, Outer Cache-Control, and Batch SetQueries (`2026-12-25`)

- Client-readable SSR cookies (#277). Added `rpc.SetClientCookie` sharing `setSSRCookie` with `rpc.SetCookie` (`forceHttpOnly: true` stays the default on `SetCookie`, while `SetClientCookie` preserves `c.HttpOnly`).
- Cookie deletion with options (#278). Added `web/storage.DeleteCookieWithOptions(ctx, name, opts)` on native and `js/wasm` so callers can pass matching `Path`, `Domain`, `Secure`, and `SameSite` attributes when expiring cookies without breaking `DeleteCookie`'s existing signature.
- Preserve outer `Cache-Control` (#279). `app/server_handler_native.go` and `app/prerender_native.go` now default `Cache-Control` to `"no-cache"` only when the header is empty so outer middleware directives like `private, no-store` are never downgraded.
- Atomic multi-param query updates (#280). Added `router.Context.SetQueries(updates, opts...)` backed by `setQueryParams` (zero `net/url` dependency in Wasm), sorting newly added keys deterministically and skipping navigation when unchanged.

---

## v1.25.1 — Router Fragment Active State, Dispatch Scope, Error Fallback, Cancelled Nav Context, and GFM Checkboxes (`2026-12-25`)

- Fragment active state (#271). `activeMatch` now returns `false` when a link has both a path and a non-empty fragment (e.g. `/services#brief`), while keeping pathless targets (`#x`, `?a=1`, `""`) matching the current page as pinned by `TestBugfixIssue247Active`.
- Event dispatch scope in navigation and prefetch (#273). `navigateWithConfig` and `Prefetch` strip the root DOM event dispatch scope with `jsutil.WithoutEventDispatch` so `router.Loaded` RPC loaders no longer panic with `FW-APP-BLOCKING-HANDLER` under `-tags fwdev`.
- Default error fallback (#274). Added `defaultErrorNode` mirroring `defaultNotFoundNode`: renders generic `<main data-fw-default-error="true"><h1>Something went wrong</h1><p>Unable to load <path>.</p></main>` (never leaking internal error text to the DOM) and emits a `router.ErrorPage` warning marker under `devhook.Enabled`.
- GFM task-list checkboxes (#275). Added unexported `allowTaskCheckbox` on `Policy` (preserved by `Clone` and `With`, enabled only by `ProsePolicy`, keeping `"input"` out of `AllowedTags`). Only `<input>` whose first `type` attribute is `checkbox` (case-insensitive) passes, rewritten to `<input type="checkbox"[ checked=""] disabled="">`.
- Superseded navigation context cancellation (#276). Derived `pageCtx` from `navCtx` with `keepNavCtx` and `pageOwner.OnCleanup(cancel)` so superseding navigations cancel `pageCtx.Err()`/`Done()` immediately while committed routes keep their contexts open until `pageOwner` is disposed.

---

## v1.25.0 — Cross-Origin RPC, Custom Endpoints, Upload Interceptors, Body Preallocation, and Status Codes (`2026-12-25`)

- Portable base URL and custom path prefix (#260, #264). Moved `WithBaseURL` into portable `rpc/endpoint.go` and added `DefaultRPCPrefix`, `WithEndpoint(ctx, baseURL, prefix)`, `WithClientEndpoint(baseURL, prefix)`, and `WithPathPrefix(prefix)`. All native and `js/wasm` transports (query POST/GET, action, SSE stream, fetch/XHR upload, batch) now resolve `(base, prefix)` uniformly. Requests outside a custom server prefix return 404.
- Trusted-origin CORS preflight and headers (#261). Exported `HeaderFWRequestID`, `AllowedCORSHeaders()`, and `ExposedCORSHeaders()`. `HTTPHandler` and `BatchHandler` answer `OPTIONS` preflights from exact trusted origins with `204 No Content`, emit matching `Access-Control-*` headers and `Vary`, and never emit CORS headers for untrusted origins (which still receive 403/405). `app.Handler` keeps `Cross-Origin-Resource-Policy: same-origin` on `/_fw/rpc/*`.
- Upload client interceptors (#262). Wired `ClientInterceptor` chains through `uploadTransport` on native (`bytes.NewReader` so retries re-send the multipart payload) and `js/wasm` (both `fetch` and `XMLHttpRequest`, without setting `Content-Type` so the browser supplies the multipart boundary).
- Single-buffer body reading (#263). Added `readBodyWithHint` in `rpc/body_native.go` to allocate one exact buffer when `Content-Length` is known and within limits (capped at 64 MiB when no explicit limit is given), probing one byte past `Content-Length` so underreported bodies still trigger `http.MaxBytesError`. Oversized or unknown `Content-Length` falls back to `io.ReadAll` without preallocating.
- Non-framework HTTP status codes (#265). Added `FW-RPC-UNAUTHORIZED`, `FW-RPC-NOT-FOUND`, `FW-RPC-RATE-LIMITED`, and `FW-RPC-UNAVAILABLE` and unified `decodeNativeHTTPError`, `decodeHTTPError`, and `batchStatusCode` on `httpStatusErrorCode`. `isRetryableError` treats 401 and 404 as non-retryable.

---

## v1.24.0 — Persistent Layouts, Keyed Focus, CSR Dev CSP, and Overlay Insets (`2026-12-23`)

- Persistent layouts (#259). Each `Mux.Layout` layer now receives a monotonic `layoutID` on `muxRoot`. Client contexts bound via `mux.Bind` enable persistent layouts and keep a slice of `layoutFrame`s (`id`, `owner`, `slot`, `outlet`). On navigation, `commonLayoutPrefix` skips re-executing shared outer `LayoutFunc`s, swaps only the innermost shared slot inside `onCommit` (preserving scroll-save-before-swap, scroll-restore-after-swap, and `WithA11yFocus`), and disposes diverging inner layouts and leaf pages.
- Zero SSR scope drift (#259). Wrapping layout outlets in plain `view.SwitchNode`s shifted every SSR scope number inside a layout down by one level. Marking outlet switches with `SwitchNode.Outlet` emits `<!--$o-->`/`<!--/$o-->` matched by nesting depth without incrementing `nextChildIdx` or forking `scopePrefix`.
- Per-owner head cleanup (#259). Persistent layouts and leaf pages hold owner-tagged entries on per-key stacks for every head directive (`title`, `titleTemplate`, `bindTitle`, `meta`, `property`, `metaMedia`, `canonical`, `alternate`, `link`, `preload`, and refcounted `jsonld`) so disposing a page cleans up all of its head tags and restores any still-live outer layout defaults.
- `KeepAlive()` rough edges (#259). `kaTryReuse` now saves scroll before `setLocation` (preventing synchronous `h.Key` swaps from clamping `scrollY`), fires `WithA11yFocus` reuse callbacks via `internal/routerbridge` without bumping `onCommit`, caches only unwrapped leaf nodes (never double-wrapping layouts), evicts cached entries when leaving their enclosing layout chain, and gates global listeners via `internal/routerbridge.ActiveGuard(ctx)` so inactive `KeepAlive()` shortcuts stay quiet while persistent layout shortcuts stay active.
- Keyed list focus (#255). `insertBeforeOrAppend` calls `parent.moveBefore(child, ref)` (with `null` for appends) when a connected node is repositioned and the browser supports it, falling back to `insertBefore`/`appendChild` with `activeElement.focus({ preventScroll: true })`. The JS DOM bridge's `swapRows` in `cmd/fw/internal/builder/builder.go` mirrors this exact behavior. `testkit`'s `setChildrenLocked` simulates focus drop on raw moves while `moveChildren` preserves focus across keyed list moves.
- CSR dev server CSP (#258). `rewriteDevHTMLResponse` now passes `csrMode` (true when `features.ssrMode` is `"csr"`) to `applyDevCSP`, setting `style-src 'self' 'unsafe-inline'` only when the app server sent no `Content-Security-Policy` header and no `styleNonce` is active. SSR modes and app-provided policies remain strict.
- Overlay viewport insets. Added comparable `a11y.EdgeInset` and `a11y.PositionOptions.Inset` so callers (such as fixed bottom bars) can reserve per-side clearances on top of `Padding` in `ComputeOverlayPosition` without breaking Go/apidiff MINOR compatibility.

---

## v1.23.1 — Generic Code Compiled Once (`2026-12-23`)

- Go compiles a generic function again for every type with another memory layout, so locking, dirty checks and key maps were repeated for each `Memo`, `Field` and `KeyedList` type (#251). They moved to structs without type parameters, or with only the key type. What is left per type reads, writes and compares a value. With 110 types the Wasm file went from 8,093,423 to 5,466,064 bytes, and from 1,242,230 to 1,053,491 with gzip.
- The price is a second pass over the keys in `SetAll`, which copies them before it plans. On windows/arm64, creating 1,000 rows went from 80 to 105 us, and replacing them did not change. Two runs one after the other had shown `Field.Set` 64% slower; alternating the old and the new binary showed 8%.
- `inMemoEvalStack` finds a memo evaluation by the name of a function on the stack, so it had to follow the move to `compNode.evaluateMemo`.

---

## v1.23.0 — One Build Per Page (`2026-12-23`)

- A page built twice (#253). An effect made by a page function runs before the page is committed. At that moment the live context holds the previous page, or on the first load a location without a pattern, so a change of the query looked like a navigation to another page. The request scope now holds such calls and makes them again after the mount. It holds the call and not the address, because two calls of `SetQuery` must add up.
- The commit and the first mount became one `rxinternal` mount. Applying the query between them would have hydrated server HTML against an address that the server never saw.
- The same window had a second bug. A page that sent the visitor elsewhere during the first load was mounted over the page it had opened. A match now remembers the navigation count at which it was resolved, and is not committed when a later navigation has started.

---

## v1.22.0 — Content That Arrives After The First Mount, And A Stricter Testkit (`2026-12-22`)

- Two paths, two bugs (#234, #238). The first mount and an update take different routes to the DOM. An update parsed its markup in a plain `<template>`, so a shape inside an `h.Svg` became an HTML element of the same name, and mount hooks ran on a row before it was in the page, so an entrance measured nothing and stayed at its first frame. Updates now parse inside an `<svg>` wrapper where the parent asks for it, and hold their mount hooks until the insert. Content staged by `h.Suspense` can still run its hooks detached; the entrance is skipped there rather than left invisible.
- A selector that matches nothing looks like a passing test (#240). `testkit` ignored attribute operators it did not know, so every check that something is absent passed. It now fails the test instead of guessing.
- Waiting for a drawing (#236). A browser has one thread, so a test never sees half a drawing there. In native tests a query could run in the middle of one on another goroutine. Tests now wait at a gate, except on the goroutine that draws, where waiting would be a deadlock.
- Service worker versions (#249). One cache for all versions let a running worker answer with a file of the next one. Each version has its own cache, named by a digest of its contents, and looks nowhere else. Visited pages had to go: a stored page names the assets of the version that drew it.
- Observers that never observed (#246). `*h.ElRef` was not a value that the observers recognised, and nothing said so. Native mocks delivered updates for any value, which hid it; now they accept only what a browser accepts.
- A quiet stream was reset after 15 s over HTTP/2 (#230). The write deadline is a timer on the stream there, not a limit that only counts during a write, so it has to be lifted after each frame.

---

## v1.21.0 — Rows Measured After Drawing, Reads During a Build, And Tests That Judge Growth (`2026-12-22`)

- Measured rows (#213). Holding the top visible row still jumped by about 20 px, because that row can be unmeasured. The list holds the first visible row that is already measured. In Chrome, no visible row moved more than 1 px over 350 painted frames with 1,200 rows. The option is chosen at run time, so every app that uses `virtual.List` grows: example 07 went from 1,367,612 to 1,411,622 bytes gzipped (3%).
- Location reads during a build (#224). The live context still holds the page being left, so page functions read their own request scope, and nobody listened to that scope. Readers now subscribe to the scope, and the live context passes later locations on. Tracking the live context instead would have run every reader twice per navigation.
- Keeping a value after an error (#212) is a new option, not a change of `WithKeepPrevious`: a page that tests `Data` before `Err` reaches its error branch only because `ok` is false.
- `noopener` hides a blocked tab (#218). `window.open` returns null both ways, so `OpenBlob` opens an empty tab, cuts its opener and then loads the file.
- CI timing. A linear Markdown test failed its 5 s limit under `-race` with coverage, so it now compares growth between two sizes. Brotli at its best level took most of the 599 s that the builder tests needed under `-race`; tests use the fastest level there.

---

## v1.20.0 — Go Lines From Wasm, Without DWARF (#145, `2026-12-22`)

- Precision. Go's own line table (`pclntab`) maps a Wasm function and offset to `file:line`, on `-s -w` builds too. It is exact at a call, because a call resumes from its own position, and block-granular elsewhere. In the measured builds about two thirds of calls were exact, calls were about 1% of instructions, and about three quarters of the other instructions sat in a block of one line; the rest held up to 15. It holds no variable names, types or locations. The `funcdata` pointer maps say which words of a frame are live pointers at a call, not which variables they are. The numbers and method are in `docs/wasm-line-mapping.md`.
- The browser stack is not the Go stack. Go unwinds the Wasm stack on a goroutine switch or stack growth, so a recovered panic is logged with none of the panicking frames. Mapping Wasm frames alone could not say which call failed; `fwdev` builds now print Go's own trace, and the dev server maps the Wasm frames that other console entries do have, with the module of the build the page fetched.
- What breaks across Go releases. The `pclntab` header, the `_func` record, the offset of `gofunc` in `moduledata` (it moved in go1.27) and the Wasm PC encoding are all internal. go1.28rc1 changed the encoding, so go1.28 is refused by name: `fw_cpu_profile` keeps Wasm names with a warning, console frames stay as they were, and `fw_wasm_debug` refuses. A new Go release needs the golden tests run and the version bound raised.
- `fw_wasm_debug` ships, for managed browsers of `fw dev`: break at a line, the Go stack, stepping by line, and raw memory. It is for finding where the running page is, not for inspecting values; native `fw_debug_*` with Delve remains the way to do that. Stepping is slow (about 600 Wasm instructions a second over CDP) and gives up after 10 s, and lines that share a block without a call cannot be stepped apart.

---

---

## v1.20.0 — An Agent Debugging Loop, Measured (`2026-12-22`)

- The `debug-a-page` and `test-a-change` skills and their MCP prompts name only tools in the registry; `TestDebugSkillsNameOnlyRegisteredTools` fails when they drift. Every example call in `docs/14` section 9 and `docs/07` is checked against its tool's input schema.
- Seeded-bug run (`bench/agent-eval/mcpdebug`): the header badge stayed at `Cart (0)` after two apple clicks. The cause was an effect that read the apple count with `rx.Untracked()`. Run on the Haiku 5.5 model (`claude-haiku-5-5`), 2026-12-22 02:39–02:46 UTC. It was not an independent agent: the operator wrote the bug and drove the MCP tools directly through a small stdio-free HTTP bridge, with no subagent. Its result is still the truth of this run.
- Cause found: yes, through `fw_signal_get cart.count` (0) against `cart.apples` (2) and an empty `fw_trace_causal` for the count. Fixed in a copy of the fixture by removing `rx.Untracked()`. The grader (`go test ./cart/`) exited 1 on the unfixed fixture (`Cart (0)`, want `Cart (2)`) and passed after the fix.
- MCP tool calls: 23 `tools/call` requests, 2 before the lease and 21 after, including 2 recovery calls after a hot rebuild. Failed calls are counted.
- Left behind: nothing. Browser sessions were closed, the lease released, and the dev server stopped by its PID.
- Tool finding: after the dev server rebuilt the app, `fw_browser_list` still showed the old session but `fw_drive` returned an `unknown session` error. A new session worked. `fw_why` named the owner of the badge but not the signal behind it.
- Independent run, 2026-12-22 03:00 UTC: a fresh `claude-haiku-5-5` agent got the protocol's task text, the tool bridge and nothing about the cause. The words "seeded-bug" and "grader" were taken out of the copy's comments. It found the cause, its fix passed the grader, and it confirmed `Cart (2)` on the live page. It made 22 `tools/call` requests in 33 seconds, 5 of them for the final clean-up. No browser, debug session, fault rule or lease was left.
- What that run does and does not show: the tools narrowed the fault (`fw_trace_causal` showed the apple writes with no effect after them), but the agent then read all of `cart/` to find the line, and the fixture is small enough to solve by reading alone. It never opened the two skills. Its one real stumble was `fw_drive` with a snapshot ref after `fw_navigate` (`target not found: ref:e3`); a new `fw_snapshot` fixed it. The "unknown session" failure above did not recur: the session survived the rebuild.


- Gzip and the external stylesheet, measured on `examples/02-todo-typed-css` at `/` (raw / gzip bytes): before #169 the page was 10127 / 3080 with 5766 / 1600 of inline CSS. The adjacent-layer merge brings the inline CSS to 5731 / 1597. `WithExternalCSS` moves it out to a shared 1219 / 508 sheet, so a repeat visit fetches only the 9287 / 2764 page. The first visit pays about 190 bytes of gzip for the second stream (#185). Gzip here is Go's `compress/gzip` at level 9, since brotli is not in the standard library.
- Compression is on by default in `app.Handler`. It is skipped for any response that sets a cookie, because compressed bodies that echo input next to a secret can leak the secret through their length (BREACH). That case is documented on `WithCompression` and is the reason `WithoutCompression` exists (#166).
- Async stacks in `fwdev` builds cost 359 µs per click with the hooks on and 290 µs off, the median of five rounds measured headless with DevTools closed. The rounds overlap, so the gap is a bound, not a precise figure. Production builds keep their exact size behind a constant-false guard (#146).
- The bench gate fails a regression only when its delta is larger than the measured run-to-run spread, taken as the baseline's interquartile range capped at 10 points. A noisy run cannot excuse its own regression (#132).
- `fw_trace` checks the saved file against the Trace Event Format that Chrome's Performance panel reads, and an invalid file fails the tool (#142).
- A `LiveCollection` that stops itself from inside its own poll waited for that poll, which was waiting for it. Stop now cancels and returns on the polling goroutine, and no longer holds a `sync.Once` while it waits (#132).

---

## Spike #134 — DWARF From TinyGo, Not Shipped (`2026-12-21`)

- TinyGo 0.45.0 writes DWARF for Wasm by default, and Chrome accepts its line addresses as breakpoints, but the result does not map to Go source yet. The release publishes no checksum file; the tarball's sha256 matched GitHub's asset digest. Under TinyGo 0.45.0 with Go 1.27.5, all 15 example clients build without `-tags fwdev`. With `-tags fwdev`, the build that `fw dev` makes, all 15 stop on one missing field, `runtime.MemStats.PauseNs`. With that field stubbed in a scratch clone, the counter and restaurant dev builds compile, so nothing else blocks them.
- Chrome 159 (headless, CDP only; the C/C++ DWARF extension was not run) reports `debugSymbols: EmbeddedDWARF`. A breakpoint needs `lineNumber: 0` and `columnNumber` set to the module byte offset; a line number as the offset gives "Could not resolve breakpoint". The DWARF address of `ui.go:140` (the `Inc` closure) pauses on a click of `+1`, but the paused frame is `MountContext.asyncifysuspendcatch.17.target`, and DWARF puts that closure elsewhere: at 607,688 before asyncify and 1,039,810 in the final module. Which of the two is wrong is not settled. Three hundred Wasm-instruction steps stayed in Wasm, and no JS frame became the top frame. Stepping over a `syscall/js` call and goroutine switches were not tested.
- The counter's TinyGo link runs `wasm-opt --asyncify -Oz -g` (`tinygo build -x`). Without asyncify it does not build: `-scheduler=none` fails with five "attempted to start a goroutine without a scheduler" errors in `context`, `time` and `router`. So the DWARF describes code that the asyncify pass then rewrites.
- The counter's DWARF is about 4.0 MB of its 5.27 MB (`.debug_info`, `.debug_line`, `.debug_loc`, `.debug_str` and `.debug_pubnames`, the last at 1.8 MB). Go's `debug/dwarf` reads 62 compile units, named subprograms with declaration lines and line tables, and typed locals: interfaces are `runtime._interface`, slices are `struct []T`, and captured values carry pointer, int and float types. Chrome showed the locals only as `$var0` to `$var4`. Standard Go writes `go:buildid`, `producers` and `name` only, as #124 says.
- Sizes (bytes, gzip -9 in brackets): counter standard Go 4,856,743 (1,304,293); TinyGo with DWARF 5,265,424 (1,239,022); TinyGo `-no-debug` 1,226,742 (424,890). Restaurant standard Go 21,330,706 (4,643,896); TinyGo with DWARF 25,168,304 (5,481,749); `-no-debug` 6,568,542 (2,202,764). Cold builds of the counter, each with an empty cache: standard Go 4.9 s, TinyGo 13.1 s. The machine's load average was 50 to 60 from other agents, so the warm times do not compare.
- Upstream: the Go 1.27 and Go 1.28 (draft) release notes do not mention DWARF for `js/wasm` or `wasip1`. golang/go#33503 "wasm: add DWARF sections" is open, unplanned, and a 2026-12-10 comment links CL 872521; its merge status could not be read.
- Recommendation: do not add `fw dev --compiler tinygo --debug`. `fw dev` has no compiler option and always builds with the standard toolchain, and the TinyGo DWARF does not line up with the final module. The docs said the TinyGo lane was unwired, which is still true for CI; #134 also says `fw test --lane tinygo` only checks the scheduler flag, but it runs `tinygo build -target=wasm -opt=z` on the client package when TinyGo is on `PATH`. docs/14 and docs/18 now say the no-DWARF claim is for standard Go. Reopen when #33503 or CL 872521 ships, or when the asyncify addresses are fixed.

---

## v1.19.0 — The First Real Browser (`2026-12-20`)

- The live-session MCP tools had never run against a real page. The first contract test found that the page never sent signals, owners, causal events or crashes, so five tools had always answered with empty lists, and that `fw_signal_set` reported success without changing an `int` signal. A golden `tools/list` file and a check that every tool is classified as live or offline now keep a new tool from going untested.
- Cross-tab cache invalidation in `rpc` had never worked either. Source IDs came from a per-process counter, so the first cache of every tab was `rpc-tab-1` and each tab treated the others' messages as its own echo. A single-process test cannot see this; a second tab in the same browser context did.
- Go writes no DWARF for `js/wasm`, so Chrome cannot show Go lines or locals. Debugging is therefore split in three: a bridge into the live page, Delve on a native reproduction, and recordings that move a bug between the two. A test parses the Wasm custom sections and fails if Go ever starts writing `.debug_*`.
- Edge on a loaded `windows/arm64` machine took up to 13 s to quit, and up to 25 s when killed mid-quit. A 3 s then 10 s limit killed healthy browsers and reported leftover profiles; the limits are now 30 s and 60 s, and browsers stop together.
- Tagging component roots under `-tags fwdev` changed SSR markup, node identity and allocation counts in 36 tests across 8 packages. A server now does it only when `fw dev` sets `FW_DEV_COMPONENTS=1`; a page built with the tag always does.
- A force-killed `fw dev` left its server holding the port. The server now runs in a `KILL_ON_JOB_CLOSE` job on Windows and with `Pdeathsig` on Linux. macOS has neither, and that case stays open.
- The benchmark figures on the site come from CI run 50717200009 on the v1.17.1 commit. The home page still quoted an older run than the benchmarks table beside it; both now state the same one.
- The resolved-peer work (#106) and Extended CONNECT (#94) met in one function: the WebSocket accept path. The merge routes both the HTTP/1.1 Upgrade and the HTTP/2 CONNECT through one origin view, so `grpcws.WithResolvedPeer()` covers both. The CSRF check reuses `http.CrossOriginProtection` on a copy of the request whose Host is the validated external host, so every other rule stays the standard library's.
- The first cross-browser run of the range-slider check failed before any test ran: Playwright 1.52 does not support Ubuntu 26.04, which `ubuntu-latest` had become. In Firefox the progress fill measured 135 px left of the thumb and the track 134 px right of it; Chromium and WebKit ignored the Gecko rule, as they must.

---

## v1.18.0 — One SSR Admission Path (`2026-12-21`)

- v1.17.0 had already introduced render deadlines and per-route timing, while the SSR loader change arrived as a separate optional admission-context extension. Keeping two admission lifecycles would have duplicated deadline and timing behavior. The release composes `AcquireContext` inside the existing SSR run: its returned context reaches loaders, the existing release path owns cleanup, and `WithSSRDeadline`/`WithSSRObserver` remain the sole deadline and observation APIs.
- Extended CONNECT now covers the server, routed proxy and native dial paths for grpcws, with each HTTP/2 hop configured explicitly; the Chromium probe checks that negotiation on the browser path.
- The feed template was added to `fw new`; its generated module now pins this release, while its test uses a temporary local replacement only in the test consumer.

---

## v1.17.1 — Racing the Test, Not the Stream (`2026-12-20`)

- The v1.17.0 release workflow failed on Linux `-race` with three data races, all in tests added for #86. One read a cancel function on the stream goroutine before `SubscribeWith` had returned it, and two read a trace slice that `OnDone` appended to from a `context.AfterFunc` goroutine. The local gate runs on windows/arm64, which has no race detector, so the races only showed in CI. The fixes are test-only: a `ready` channel before the callback calls cancel, and a mutex plus a done channel on the trace. The same audit covered the other new tests of the release (grpcws retirement, queue release, deadline, drain and SSR deadline) and found them synchronized.

---

## v1.17.0 — Callbacks After Cancel (`2026-12-20`)

- The fleet for this release started on GPT-6 Luna through `codex exec`. Every run stopped after five to twelve commands, and two runs that claimed FIXED had tests that set the hook by hand or called the same method twice. Sonnet subagents took the same briefs, with the earlier diffs and a written review, and each fix came back with a test that fails without it.
- The stream fix came from a test that cancels inside its own message callback and then receives more events: the messages were `[1 2 3]`, not `[1]`. `context.AfterFunc` runs the cancel on another goroutine, so callbacks raced past it. A callback now enters under the stream's mutex only while the context is live, and the terminal result waits for the last one to exit; nothing waits under the lock.
- Merging the fixes together made the grpc-go interop deadline tests flaky, about one run in eight. grpc-go enforces the forwarded `grpc-timeout` on its own clock and sometimes resets the stream just before the proxy's timer, and the proxy called that `Unavailable`. A reset within 50 ms of the deadline is now `DeadlineExceeded`; the interop module passed 50 runs after the fix.
- Portaled overlays under `body { zoom: 1.25 }` landed 33 by 141 px away. With no ancestor forming a containing block there was nothing to scale by; the zoom now comes from the first sized ancestor's rect width over its offset width.

---

## v1.16.0 — A URL Nobody Typed (`2026-12-20`)

- Previews of dropped images were blocked because `sanitize.URL` rejects `blob:` strings, and it should keep doing so: a string can come from anywhere. The answer was a URL that is never a string to the caller. `PreviewURL` has one unexported field, only the framework fills it, and only from an object that is an instance of the browser's `Blob`; the owner that created it revokes it. The strict CSP still blocks `blob:` images, so the opt-in is explicit in `app.WithImagePreviews()`.
- An agent reported that an `rx.Effect` created in a mount hook stopped after a not-found round trip. A real mount and real router navigation in both a client-rendered and a hydrated start never lost an update, and the site contained no such workaround, so the report was not confirmed; the test stays as a guard.
- The smoke flake on example 06 failed twice in 40 runs and then not once in about 770. The new post never reached the feed list within 15 seconds; the test now waits for the feed before posting and prints every list item if it times out again, so the next failure will say why.

---

## v1.15.1 — Passive by Default (`2026-12-20`)

- Chrome makes wheel and touch listeners on `document` passive, so the one delegated listener per event type that the framework relies on could never cancel a scroll. Only handlers that ask for `Prevent` now get a listener of their own; the shared one stays passive, so scrolling never waits for Go.
- Mount hooks on a first render ran while the subtree was still detached, so WAAPI enter animations started on elements that were not in the page. A per-runtime gate now queues hooks until the outermost build has attached its subtree.
- An overlay placed with `transform` fights every animation that also uses `transform`. Placing it with `left`/`top` lets Slide and Scale compose with the placement, and dividing by the container's scale keeps it on its anchor inside a zoomed panel.
- Test browsers left about 870 profiles of roughly 0.3 GB each in one day; the harnesses now stop their browser by process ID and delete its profile on every exit path.

---

## v1.15.0 — Wire operations from fw (`2026-12-20`)

- A versioned subprocess keeps Wire's Go 1.28 toolchain and SQL drivers outside the Go 1.25 CLI. The operator selects the executable. Check and serve pass one bounded document to the same validator. Serve passes the original bytes to the app to avoid reopening a changed file.
- An embedded `bytes.Buffer` would promote `ReadFrom` and allow `io.Copy` to bypass the response cap. A named field and a valid envelope padded to the limit and one byte beyond protect that boundary.
- The real SQLite integration exercises offline planning and two applies. The provider requires a file path and rejects a URI. The Pages measurements come from CI run 50646072405, including two refresh medians below timer resolution.

---

## v1.14.2 — Counting Is Not Naming (`2026-12-20`)

- A testkit test that checks the leak detector itself failed once on Linux CI and once in 200 local runs. Its goroutine was counted the moment it was started, so the usual suspect, a goroutine that has not run yet, was not it: the check compared counts, and the previous test's goroutine, still alive when the environment was created and gone a moment later, cancelled the new one out. A goroutine that exits on purpose after the snapshot reproduces it every time; comparing goroutine IDs instead of counts removes the blind spot for real tests as well as for this one.

---

## v1.14.1 — The Reply That Came First (`2026-12-20`)

- A gRPC proxy test failed once on Linux CI with `-race` and never in 300 local runs. The proxy writes frames in order from one goroutine, so it was not the proxy: the client sent its request only after opening the stream, and when the whole reply, data and trailers, had already arrived, that send returned the terminal status and the open failed with the data still queued. A test that waits for the trailers before sending reproduces it every time.
- v1.14.0 tagged with CI red on js/wasm vet. The local gate printed the vet error, but the log was being watched for FAIL and panic, and a vet error line has neither word. The gate now marks any vet output as a failure.

---

## v1.14.0 — Copies, Not Pointers (`2026-12-20`)

- The incremental derived-list sort held three locks while calling the application's comparator. The regression test parks the filter mid-merge on a channel and writes to the source from another goroutine: before the fix the writer blocked on the source lock and the test hung, after it the write lands and the merge either applies cleanly or falls back to a rebuild. A second test removes a derived row while the merge is parked; with the invalidation check disabled it produced a zeroed row, which is how we know the check is doing work.
- Review sent the file-drop work back once: the first version added `Event.Payload() any` to every event so a native test fixture could be read, an untyped escape hatch AGENTS.md rules out. The replacement is a typed `Event.Files()` that applications can use too, read natively through an internal interface on the event data, the same way `Data()` reads the dataset.
- The cross-platform API parity test compares `go doc` output, comments included, so two differently worded doc comments for one method on native and Wasm failed the merged tree. Defining the method once in an untagged file with an unexported per-platform helper keeps one comment.
- The type-aware `fw update` rules were measured before and after on the restaurant example: 25.7 s and 26.9 s warm, the type-check of the example itself dominating both.

---

## v1.13.1 — A Test That Raced Itself (`2026-12-20`)

- v1.13.0's CI failed on an rx test that no change had touched. `Submit` under `ActionQueue` starts the worker at once, so an item that panics can clear the queue before the next `Submit` call arrives, and items submitted after that are new work that should run. The test assumed all three submissions were queued first. A channel gate makes that true; the other `ActionQueue` tests were read for the same pattern and none had it.

---

## v1.13.0 — Tests That Found Leaks (`2026-12-20`)

- End-to-end tests asked for in #89, #90 and #94 found three bugs the unit tests had missed. A shared `QueueBudget` leaked the bytes of every stream rejected for overflow, 21 bytes per stream on the typed server and 98,319 through the proxy, so a long-running server would slowly lose its budget. And about 1 run in 30 hung: when the request body was blocked on HTTP/2 flow control after the response had started, the transport did not notice a cancelled context, so the stalled stream never sent its trailers. Closing the response body when the stream's context ends fixed it; 300 consecutive runs passed.
- A brief for the stream fixture said a reconnect starts fresh by default. It does not: native reconnects have sent `Last-Event-ID` since #9. The agent kept the existing behaviour and built `ResumeFromCursor` as client-side de-duplication on top, and said so.

---

## v1.12.0 — Ten Issues, One Disk (`2026-12-20`)

- Ten agents started at once filled the build disk within minutes: each Go build and test run of a large module writes its own cache entries, and the first round mostly reported failures that were only "no space left". Running them in batches of four, with a rule against clearing caches mid-run, kept the disk steady at about 33 GB free.
- Review caught a replay middleware that silently ran every call unprotected when one of its required functions was missing, and a Wasm build lookup that sent the string "<null>" as the client's build when a meta tag had no content, which a build policy would have retired.
- Three agents changed rpc's request path at once (bindings, form admission, stream admission). They were asked to put new code in new files; the merge needed one hand resolution, two fields added to the same struct, and the form admission landed in the handler that both `HandleForm` and the new `BindForm` share.

---

## v1.11.1 — Two Toolchains, One Gate (`2026-12-20`)

- v1.10.0 and v1.11.0 shipped with CI red in the same three `cmd/fw` tests. The local gate ran that module on Go 1.27.3 only, while CI runs the go.mod floor, Go 1.25.0, where the parser rejects the generic methods in `rx/exp_go127_fwexp.go`. The gate now runs `cmd/fw` on both. The fourth failure, a drive-letter check that relied on `filepath.VolumeName`, only ever worked on Windows.
- The loader digest test waited a fixed 30 ms for an asynchronous boot that includes `crypto.subtle.digest`; a slow Windows runner outlasted it. It now polls until the module loads or an error is logged.

---

## v1.11.0 — Twenty-One Issues and Three Shortcuts (`2026-12-20`)

- Twenty-one issues, most of them filed against v1.10 by an application author and a gRPC integration proposal, landed together. Agents stalled often: most needed a second brief listing exactly what they had left, and five were finished by a stronger model after two attempts.
- Review caught three agent shortcuts before merge: a naming-rule exception added to pass `apinames` (the list may only shrink), a signature change to `FieldGroup` that apidiff rightly called breaking in a minor release, and a type-aware `fw vet` that made every run 100 times slower (0.17 s to 17 s on the counter example) by type-checking the framework from source even when no file had a candidate call. Loading types lazily brought it back to 0.2 s.
- The type-aware `fw update` from 1.10 reverted whole files whenever any error message changed, and mid-migration almost every correct edit swaps one error for another, so on real applications it did nothing. It now compares totals and reverts per hunk.
- The v1.10.0 bench gate failure on `krause-clear-1k` (FW/Vanilla 1.310 against a 1.105 baseline) is not a v1.10 regression: v1.9.0 measured 1.263 on the same scenario. The stored baseline is old.

---

## v1.10.1 — A README That Matches the Release (`2026-12-20`)

- The README still quoted a v1.2.1 benchmark run, eight minors old. Every figure now comes from the v1.9.0 CI run's results-compare.json, the same file the site's numbers come from, and each geometric mean was recomputed from the per-scenario ratios to check it (overall 2.253, updates 3.093, mount 1.092).
- Three scenarios have a Vanilla time of 0.0 ms, so their Vanilla ratio is undefined; the README quotes the JSON's overall Vanilla figure and gives no per-group Vanilla figure for updates rather than invent one.

---

## v1.10.0 — Forty-Two Branches (`2026-12-20`)

- **Forty agents at once filled the disk.** One Codex agent per open issue, all started together, left 882 `go-build` temp directories and a 31.7 GB build cache, and the Windows sandbox stalled on its first shell command once more than about four ran at once. Every issue went to a Haiku agent instead, one worktree each.
- **Review caught what the tests did not.** Every branch passed its own tests. Review still sent back six: `app` linked `devtools` into production clients; `h.Event` grew a public `RawValue() any`; `h.Button` defaulted to `type="button"`, which would have silently stopped forms that rely on a button submitting; the `fw dev` LAN preview 404ed the application's own `/_fw/` routes such as RPC; a long press released outside the element swallowed the next keyboard click; and a retry loop guarded a race the runtime already serialises.
- **The merge found seven more.** Forty-one branches merged with two textual conflicts, both adjacent struct fields. The combined tests then failed seven ways no single branch could see: a new `rx.Project` broke the enforced naming rules (`rx.View(row.Get, fn)` already did the job), a new panic lacked an `FW-*` code, the new `fw vet` menu rule fired on a dialog trigger in the agent-eval bench, the stricter leak check failed seven router tests that bind on the test environment's root, and `fw vet`'s tracked-read list missed the new `RowsRangeSnapshot` — caught by the guard test another branch had just added.
- **Load looked like regressions.** Three agents reported the same two `fw` soak tests failing. They pass on main and on the changed branches once the machine is quiet; the failures came from forty builds at once.

---

## v1.9.0 — Sixty-Four Agents and a Stale Backlog (`2026-12-20`)

- **The backlog was mostly done.** 64 narrow tasks went to Codex agents (gpt-6-luna, high effort), one issue item each. 49 came back "already fixed": the umbrella issues' checklists had not been ticked for several releases. Every such claim was checked against the code and an existing regression test before the item was closed. 10 were real fixes.
- **Narrow agents need a reviewer.** One debouncer fix made `Cancel` wait for a running callback by holding a lock across it, so a callback that cancels its own debouncer hung forever; a three-line test showed main was fine and the fix was not. Another changed `validate`'s `\s` to Go's whitespace set and reported its own new test passing while an existing test asserting the browser's set failed. Both were rejected. A Haiku agent then showed the debouncer race was already closed by a generation check, apart from the documented case of a callback that has already started.
- **Comparators without the lock.** `rx.NewEqual` ran the user's comparator under the signal's write lock, so a comparator that called `Peek` deadlocked. Custom comparators now run unlocked and retry when the version moved. The first version also routed every `NewMemo` through the retry loop, which cost about 15% on the memo benchmark; gating it on custom comparators brought that back within noise.
- **Effect panics cost nothing without a boundary.** Recovering in every computation run added about 10% to the effect rerun benchmark. The recover is now installed only once the runtime has an error handler, so applications without an `ErrorBoundary` keep the old path.
- **The handler mark moved into the context.** The `fw dev` blocking-handler check was one counter for the whole program, so a goroutine started from a handler panicked whenever any handler was running. The mark now lives in a scope stored in the handler's context, and every framework entry point that starts background work strips it. `TypedForm.Submit` builds on that and runs the submit function off the handler.
- **Sandbox contention.** Eight Codex agents started at once fought over the Windows sandbox's ACL setup on the home directory and stalled on their first shell command. Starting four at a time, 25 seconds apart, with an automatic retry, ran the remaining 29 tasks without a stall.
- **A blind spot.** `scripts/ci wasm-test` does not run the `app` package's js/wasm tests; client changes in `app` are now also run with `go test -exec gowasmexec ./app`.

---

## v1.8.1 — One Timer (`2026-12-20`)

- **A race only Linux could see.** v1.8.0 was the first release to run the restaurant module under `go test -race` in CI, and it found the 100 ms service tick and the 1 s measurement flush writing the same counters from two `rx.Every` goroutines. In the browser both run on the one thread, so nothing showed there, and the development machine (windows/arm64) has no race detector. The flush now rides on the service tick.

---

## v1.8.0 — Green Again (`2026-12-20`)

- **Main had been red since v1.6.27.** Four CI jobs failed on every push from v1.6.27 to v1.7.0 while the Pages deploy and the release kept passing, so nobody looked. The counter example was 3.3 KB over its 4.20 MiB ceiling; `GOOS=js go vet ./...` stopped on the native-only `testkit`; the doc snippet test type-checked the standard library with cgo on, which Linux cannot do for `net`; and Firefox downloaded the Wasm module twice. The release routine now watches the CI run to the end.
- **Firefox and the preload.** v1.6.9 moved the Wasm digest off the preload link to silence a Chrome console warning. Firefox reuses a preload only when the integrity matches, so its loader fetch missed and downloaded the module again. Putting the digest back would bring the warning back, so the loader now fetches without `integrity` and checks SHA-256/384/512 with `crypto.subtle` before compiling.
- **Smaller signals, same speed.** Every `rx.Signal[T]` value type carried its own copy of the notify and link code. Moving it into non-generic helpers cut 12.7 KB from the counter. The shared lookup made untracked `Get` 17% slower (12.7 to 14.9 ns), so untracked reads got an inline path back: 11.5 ns, faster than before, for 665 bytes. A write with 100 subscribers is 10% faster; a tracked read is about 1.4 ns slower.
- **Size limits removed.** The counter and scale-demo budgets kept costing agent time for kilobytes. CI now reports every size and fails on none.
- **Review before merge.** An independent review of the round of issue fixes found a struct field added to `a11y.MenuOptions` (breaking under the API check, reverted, and the rule itself filed as #74), `tw.Class` losing its cache, SSE reconnecting in a tight loop on `retry: 0`, JSON-LD duplicated on every hydrated page, and a fast-mount check that re-walked each subtree. All were fixed before release.

---

## v1.7.0 — Domains, Decls and a Calm Floor (`2026-12-20`)

- **History stopped freezing the page.** Opening the restaurant's History screen ran one 1,308 ms task: the ticker that fed it ran back to back and every chunk re-sorted all 10,000 bills. `rx.Every` now re-arms its timer after `fn` returns, and the screen merges sorted chunks of 250 with `report.Merge`. Measured in Chromium: the longest gap fell to 40 ms with no long tasks, and the list is ready in 1.15 s.
- **The restaurant ran its evening many times over.** The shell started the service loop on every navigation and `Store.Start` was not idempotent, so after three screen changes there were four loops: four simulation steps, syncs and saves per tick, and a clock running four times faster than the speed chosen. It was in the old demo too. With `Start` made idempotent, a cached `Intl` formatter per locale and options (one tile update made about ten formatter constructions), fewer allocations in the simulation, and a less eager GC in the demo, Floor, Kitchen, Bar, Reports, History and the order screen show no long tasks at x50 in rush hour with every table full.
- **`css.Decls`.** The demo's own `sx` helper became framework API: a sorted table of about 430 properties with binary search and the `BindProp` value checks. The demo's CSS came out byte-identical (354 rules) and nine routes render the same SSR HTML. The site and the counter grew by 0 and 6 bytes.
- **Freshness check.** The site said "Try the 1.3.0 studio" for three minor releases because `release-check` only compared two constants. The new check reads the text itself; run against v1.6.29 as if it were 1.7.0 it reported 95 stale mentions.
- **Benchmarks from CI, not a laptop.** A local run on a shared Windows ARM64 machine put first paint at 0.77x React with two of seven runs hung. The CI run on Linux for v1.6.29 gives 1.11x React on first paint and 3.00x on fine-grained updates (median of five runs, 23/23 DOM parity); the site shows that run and records the build it came from.
- **Issue triage.** Every item of the 36 open issues was checked against the code. #10 was fully fixed and is closed; 16 items in other issues were fixed in this release with a test that failed first.

---

## v1.6.29 — Numbers That Agree (`2026-12-19`)

- **Found by a chart library.** A pie chart's data table listed shares as percentages. The server wrote `41.0%`, the browser `41%`, and hydration reported a missing row marker.
- **Three differences, not one.** Besides the padding, the fallback gave percentages and currencies the decimal default of three digits, and `strconv` rounds the binary value with ties to even. V8 rounds the shortest decimal that reads back as the number, with ties away from zero: `1.005` becomes `1.01` and `9.995` becomes `10`.
- **Checked against the real thing.** The expected strings in the new parity test were produced by `Intl.NumberFormat` in Chromium, not written by hand. The site binary shrank by 101 B.

---

## v1.6.28 — Keys With Spaces (`2026-12-19`)

- **Found by a component library.** A lab listed options keyed by their labels, and one label had a space. Every test passed, but the server render panicked: the row scope became `…:K:with+space`, and the CSS-variable rule refused the `+`.
- **The narrow fix.** Scope IDs are only ever interpolated inside a double-quoted attribute selector. `%`, `+` and `~` have no meaning there, so the validator accepts them; every breakout case in the existing hostile-input table still panics. A regression test renders rows keyed `with space`, `a/b&c`, `tilde~x` and a non-ASCII key.

---

## v1.6.27 — Attributes Catch Up on Hydration (`2026-12-19`)

- **A silent stale attribute.** An application rendered `data-theme="light"` on the server and computed `dark` in the browser; the text beside it updated but the attribute never did. The first hydration pass recorded the client value as current without writing it. Now the first pass compares with the server attribute and writes only on a mismatch.
- **Paying for it.** The first version cost 4,119 B, mostly from moving the boolean property map into a shared helper. Reading presence with `hasAttribute` instead, and inlining the boolean check, brought it to 2,627 B, leaving the site 2,028 B under its budget.
- **Wasm test suites that can pass.** Eight `fwlog` tests and eleven `web/media` tests exercised native-only paths; one hung under `synctest` on `js/wasm`. They now carry a native build tag, with their bodies unchanged.

---

## v1.6.26 — The Rest of the Free Splits (`2026-12-19`)

- **Ten more files, zero client bytes.** Dev-only and unlinked packages split cleanly; every other file over 800 lines is now compiled into the site, where each new file costs line-table bytes.

---

## v1.6.25 — Splitting Where It Is Free (`2026-12-19`)

- **Server code splits at no client cost.** Eight native-only or unlinked files became 41; the site Wasm stayed at exactly 12,578,257 bytes, which is the check that none of them reaches the client.
- **Pruned imports leave holes.** Removing unused imports per file left blank lines inside 31 import blocks, and gofmt flagged two; the blocks are now one sorted standard-library group and one module group, the project's import rule.

---

## v1.6.24 — File Names Cost Bytes (`2026-12-19`)

- **A pure move is not free in Wasm.** Splitting `app/dom_fast_wasm.go`, `app/hydrate_wasm.go` and `css/tw/parser.go` into 39 files added 3,355 bytes to the site with no code change: each file's path goes into the binary's line table. Those three splits are held while the client budget is tight; the `testkit` and `web/device` splits, which the site does not link, are landed.

---

## v1.6.23 — Spending the Saved Bytes (`2026-12-19`)

- **Four held fixes, 4,607 bytes.** The remount fix cost 347 bytes, not the 1,460 first measured: rendering the page again needs only the route result already in scope. Fragment scrolling cost 2,995, twice the estimate, because a partial host may lack `getElementById` or `scrollIntoView` and calling a missing function panics.
- **Still held:** client `head.Preload`/`head.Alternate`/JSON-LD (+5,813 B) and routing effect panics to `ErrorBoundary` (+4,830 B) do not fit the 4,655 bytes left.

---

## v1.6.22 — Maps Are Code (`2026-12-19`)

- **A map literal is an init function.** `css/tw` built a 246-entry color map and a 50-entry utility map at startup; in Wasm every entry became init-time code. As sorted arrays of constants with a binary search, the same tables are static data: 8,130 bytes off the site, with the lookup run only when a class is compiled and cached. A throwaway test dumped both tables from the old and new code and compared them line by line.
- **The 0.9 MB was not there.** The `anim` package is about 96 KB of code in the site build; the 0.9 MB figure in #36 could not be reproduced.

---

## v1.6.21 — The Click Went to a Disabled Button (`2026-12-19`)

- **Ready was right.** The notepad's missed click was not the framework losing an event: the example disables its "new entry" button until its IndexedDB load finishes, and on a slow run the smoke runner clicked during that window (reproduced 1 in 20 with a click-time probe: `disabled=true`, status "Loading..."). `__FW_WASM_READY__` means the first mount is done, not that an app's own async work is. The runner now waits for the app's own gate as a user would.

---

## v1.6.20 — Ready Is Not Interactive (`2026-12-19`)

- **A faster smoke runner that was less reliable.** Replacing the smoke runner's fixed 750 ms pause with `window.__FW_WASM_READY__` cut a full run from 41 s to 31 s, but the notepad example then missed its first click in 2 of 9 runs, both right after a rebuild: the ready flag can be set before every handler the page needs is in place. The change was not landed; the pause stays until the flag means "interactive".
- **Two validate behaviours found by coverage work:** `TypedForm.Validate` clears an error set by hand with `SetError`, and an untouched field keeps a stale parse error after a valid `Set`. Both are pinned by tests and recorded on #19.

---

## v1.6.19 — An API Map for Agents (`2026-12-19`)

- **One row per job.** `llms.txt` now opens with a table that maps each common job to the one function to call. The 59 qualified names were checked with `go doc` against the source before release.
- **Three renders, not two.** The audit expected the sole-child `For` rollback to render rows twice; the test measured three. Every discarded attempt's owners are disposed, so the cost is time, not leaks; the GoDoc now says Render may repeat on first mount.

---

## v1.6.18 — The Suggested Fix That Did Not Work (`2026-12-19`)

- **Flush in a cleanup saves nothing.** The audit suggested flushing `AutoSave` from an `OnCleanup` registered on the same owner. A test showed it never saves: the owner cancels its context before running cleanups, and `Flush` returns early on a done context. The documentation now says to flush before the owner disposes.
- **Calling user code outside a lock, safely.** `AutoSave` now releases its mutex around the user's `Equal` and bumps a sequence number on every state change; a comparison that raced with a change counts as not equal, so the worst case is one extra save, never a lost edit.
- **Held for size:** registering the stream-hydrator cleanup before the early return (#25 CL-08) costs 1,060 bytes of site Wasm; it is pinned by a skipped test.

---

## v1.6.17 — Documentation Coverage (`2026-12-19`)

- **299 to 2.** A throwaway go/ast survey listed every exported symbol without a GoDoc comment starting with its name; two batches brought the count from 299 to 2. Every changed product file was checked to have identical code tokens before and after. The build cache grew by about 42 GB over the day's repeated test runs on two toolchains and filled the disk; clearing it is safe and Go rebuilds on demand.

---

## v1.6.16 — Fake Clocks and a Line Table (`2026-12-19`)

- **Not every sleep can move.** Tests whose JS callbacks re-enter Go, that call `t.Parallel` or `t.Run` inside the body, or that wait on a real listener panic or deadlock inside a `synctest` bubble; those keep real time with a reason.
- **Comments are not free in Wasm.** Adding GoDoc above one-line functions grew the site by 64 bytes although the code tokens are identical: the line-number table encodes the new line offsets. Comparing builds also needs `-buildvcs=false`, or the Git state stamped into the binary moves the size by a few hundred bytes between checkouts.

---

## v1.6.15 — One Handler Run per Idempotency Key (`2026-12-19`)

- **A stored result is not enough.** The idempotency middleware replayed a stored result, but two copies of a request arriving together both missed the store and both ran the handler. An in-flight table inside the middleware (not a package global) now makes the second copy wait for the first. The first version of the test hung, because the duplicate blocked on the channel the test used to release the leader.

---

## v1.6.14 — What the Budget Holds Back (`2026-12-19`)

- **Measured, then reverted.** Scrolling to a `#fragment` after navigation costs 1,460 to 2,177 B of site Wasm on Go 1.25.0; the `css/tw` side and axis border tokens cost 5,630 to 7,397 B; one `tabular-nums` utility entry costs 449 B. The site has under 1 KB left, so each defect is pinned by a skipped test instead.

---

## v1.6.13 — Hash Links, the Client Shell, and Checked Snippets (`2026-12-19`)

- **A test that only passed natively.** The new hash-mode `Link` click test checked the path right after the click. On js/wasm the router navigates in a goroutine (`dispatchNav` is `go fn()`), so the path was still `/`. The coordinator caught it by running the router tests under Wasm; the test now yields until the navigation has run.
- **The other half of #48 costs 1.46 KB.** After a hydration mismatch the client remounts, but effects created by the first render belong to the disposed owner. Rendering the page again under the new owner fixes it (+1,460 B of site Wasm on Go 1.25.0), more than the site budget has left, so it waits for a cheaper design or a larger budget.
- **Doc snippets compile.** A checker type-checks all 145 fenced Go snippets in the docs; none needed an allowlist entry.

---

## v1.6.12 — CLI Tooling Fixes (`2026-12-19`)

- **Pruning keeps two builds.** A page loaded before a rebuild still fetches its own bundle, so the build keeps the previous manifest's files and deletes the rest. Verified on a scaffolded app: three rebuilds left exactly two `app.*.wasm` files. The first version deleted the `.br` sidecars of live bundles; a release test caught it.
- **Fetching assets is not loading the app.** The subpath export test fetched every asset with status 200, but in a browser the scaffolded app then rendered its own 404: a history-mode router sees `/<repository>` as the route. #46 stays open for a base path.

---

## v1.6.11 — Hash Links in the Restaurant Demo (`2026-12-19`)

- **`router.Link` ignores hash mode.** It renders `href="/floor"` even when the router runs with `WithHashMode()`, so a left click works through the router while a new tab or a copied link leaves the app. The demo builds its own `#/` hrefs until the router does it.
- **A large example cannot meet a small-app budget.** With every screen removed the demo still builds to 6.8 MB, so its 12.2 MiB (Go 1.25.0) needs code splitting with `router.LazyBinary`, not trimming.

---

## v1.6.10 — A Restaurant on the Project Site (`2026-12-19`)

- **A large app as a test bed.** The restaurant demo was built against the framework by an agent and sent back three times by a browser quality review (clipped tiles, a bill that changed state when viewed, a language switch that left English behind, Arabic digits mixed into prices). Its gaps became v1.6.9's fixes and issues #40 to #42.
- **Static hosting needed hash routing.** The project site is served under `/GoWebFrameWerks/`, so the demo ships a second client entry with `router.WithHashMode()`. `fw export --target github-pages` could not be used: it writes root-absolute asset paths (#46).
- **The site budget decides placement.** One footer link costs 1,730 bytes of site Wasm on Go 1.25.0; a home-page button as well cost 4.3 KB, more than the 2.7 KB left. The demo is linked from the footer and the README.

---

## v1.6.9 — Demo-Found Gaps: Silent Render Failures, Stuck Exits (`2026-12-19`)

- **A large demo app found what the test suite did not.** Six reports, all reproduced before fixing. The worst was a render panic giving a blank page with nothing in the console: the router only recovered panics on routes with an error layout, the client mount discarded `Render`'s error, and with no `WithOnError` the runtime reported nothing at all.
- **The budget shaped the fix.** The first version cost +8.2 KB on Go 1.25.0 against 7.6 KB of headroom. Reusing the router's existing `renderPageSafe` instead of a second recover in `app`, and dropping a default panic message, brought the route fix to +1.7 KB; running unanimatable exits on a detached element instead of a microtask path brought anim from +4.9 KB to +0.9 KB. Total +2.6 KB.
- **The preload integrity attribute was dead weight.** Chrome ignores `integrity` on `as="fetch"` preloads; the loader already preferred the meta tag. Moving the digest removes a console warning from every page load and the risk of a double download.

---

## v1.6.8 — Page Titles Follow Navigation; Linux Soak Test (`2026-12-19`)

- **The first title fix only covered client rendering.** It captured "the shell title" from `document.title` at startup. On a server-rendered first load that is the first page's own title, so the stale title came back exactly in the common case. The fix that matters is on the server: marking page-owned titles lets the client tell them from a document's own title, the same move v1.5.12 made for `<meta>`. The bundle cost stayed at +2,459 bytes on Go 1.25.0 by dropping client-side preload and alternate links (about +5 KB more).
- **A Linux-only failure with no message.** The soak cleanup test failed on the Linux runner with only `exit status 1`: `RunSoak` returned the bare exit error and left the driver's stderr in the result. The likely cause is the test's long temporary path pushing Chromium's socket paths over the Unix limit, which cannot be checked on this machine. Both the test and the product now use short temp names, and the error carries the stderr tail, so a repeat will say why.

---

## v1.6.7 — `fw dev` Restarts and Hot Swaps Without Losing Styles (`2026-12-19`)

- **One symptom, three causes.** "The page loses its CSS after a dev reload" came from: the hot swap reading a stale boot payload (v1.6.5); a request landing in the gap between stopping the old app server and the new one listening, which served a fallback page whose CSP blocked all inline styles; and, separately, a console error from the old Go instance's timers firing after exit. A manual refresh "fixed" the second because by then the new server was up.
- **Measured.** Polling `/` from four loops while making six edits: before, 2 of about 137 responses were the fallback page; after, 0 of 196.
- **The node tests passed before the browser did.** The first version of the timer fix passed its node harness and a mutation check, yet the first swap after a page load still threw in Chromium: the instance the page booted with never registers its run promise with the hot-swap object, so the cleanup path was skipped. The harness now models the boot instance. Real-browser checks stay part of the gate for dev-client changes.

---

## v1.6.6 — Backlog Round Three (`2026-12-19`)

- **Where the agent stopped and why.** Fifteen fixes landed. Eleven items came back as decisions rather than code: an emptied numeric input (#19 UI-18), radio siblings in the client fast path (#22), re-rendered rows after a rolled-back single-child serialization (#25), and four reactive-core contracts (#26 RX-01, RX-05, RX2-09; #27 RX-06, RX2-10). In each, every fix would break a rule in AGENTS.md (zero allocation on the hot path, no user callback under a lock) or change a contract. #20's border-side utilities worked but cost 8,091 bytes of site bundle against a 2,000-byte allowance, so they were reverted.
- **The optimistic rollback fix changes what users see.** The test that pinned the old behaviour expected a rolled-back middle patch to stay visible; the corrected expectation is the one the GoDoc always described. It also means optimistic update functions are re-run on rollback, which the changelog now says.
- **The size gate held one fix back.** Restoring the shell title and emitting preload and alternate links on client navigation (#21 APP-04) worked, but put the site bundle 3,709 bytes over its budget on Go 1.25.0 (12,586,621 of 12,582,912) and the counter example 538 bytes over its ceiling. It was reverted from this release and sent back for a smaller implementation. It passed on Go 1.27.3, which builds a smaller binary, and failed on Go 1.25.0, the toolchain CI uses; the gate runs both.

---

## v1.6.5 — Dev Hot Swap Keeps Its CSS (`2026-12-19`)

- **Reported by the user with a screenshot: after a dev reload the page lost all styling until a manual refresh.** Reproduced in a scratch project under `fw dev` with a styled `<main>`: before the change, background and padding computed; after one edit, the heading text updated in the same document but `main` had a transparent background and 0px padding, with only the layer prelude left in the style sheet.
- **Why the rules were skipped.** The client CSS manager deduplicates rules by hash and seeds that set from the server render's boot payload, because on a normal load those rules are already in the server-rendered `<style>`. A hot swap empties that `<style>` but left the payload behind, so the next instance believed every rule was present. The same stale payload also re-seeded resource and loader data from before the code change, and the leftover `data-fw-root` sent the new instance down the hydration path on an empty root.
- **Two more ways to the same symptom, found while reproducing it.** A request that lands while the dev server restarts the app server gets a fallback page served under `style-src 'self'` with no nonce, so the client's style element is blocked outright; and the old Go instance's pending timers fire after it exits, throwing in the console. Both are being fixed separately.

---

## v1.6.4 — Two Scheduler-Dependent Tests Made Deterministic (`2026-12-19`)

- **The race job only runs on Linux, and this machine cannot run it.** `windows/arm64` has no race detector, so the local gate runs the suite without `-race`. Both failures needed the Linux runner's scheduling to show up: a lost wake-up in an `rpc` middleware test (non-blocking send, unbuffered channel, receiver not there yet) and an `rx` example whose expected output assumed the main goroutine prints before a zero-delay timer goroutine runs. Neither is a framework bug. Eleven other tests in the tree use the same "non-blocking signal" idiom; all of them already use a buffered channel.
- **Reading CI is now part of landing a release**, not something done after the next one is under way: v1.6.1 and v1.6.2 both went out with this job red.

---

## v1.6.3 — Backlog Fixes Across rpc, pwa, replay, content and the CLI (`2026-12-19`)

- **One agent, two rounds, 26 commits against issues #9, #10, #13, #14 and #15.** Each fix came with a regression test in a `bugfix_issue<N>_*_test.go` file, most of them run against the old code first to see them fail. The fixes are small and local: a missing nil or type check, a comparison that `NaN` slips through, a case-sensitive trim after a case-insensitive test, an error dropped on the floor.
- **The gate caught what the package tests could not.** The agent also made the offline queue use a fresh idempotency key when it retries after a resolved conflict. Its own tests passed; the full suite did not, because `examples/08-offline-pwa-idb` asserts the key stays the same and the GoDoc promises "a stable Idempotency-Key". The rotation was taken out again: the server no longer replays a cached 409, which is enough to unblock the retry, and whether a changed payload deserves a new key is a decision for the owner. Agents now run the whole suite, examples included, before reporting.
- **`StoredSignal.Err` made the queue fix possible without new API.** `Enqueue` reads the storage error right after `Set`; a successful write clears it, so a stale error from an earlier failure cannot fail a later enqueue.
- **Still open in those issues:** the items that need an owner decision or an exported API change, the SSE resume protocol, in-flight coalescing for idempotent requests, and the Web Worker spawn races. They are listed on the issues.

---

## v1.6.2 — Docs Lint Accepts Update Rule Ids; Version Mentions and `llms.txt` Corrected (`2026-12-19`)

- **CI was red on v1.6.0 and v1.6.1.** `fw doclint` checks every `FW-*` token in the Markdown files against `internal/errcode` and skips the CLI's own rule families by prefix. `FW-UPDATE-*` was missing from that skip list and had never appeared in a linted document until the v1.6.0 changelog and migration guide named two update rules. The local release gate ran `fw vet` through the test suite but never ran `fw doclint`, so nothing caught it before the push; the gate script now runs both.
- **A release-script mistake, corrected.** The v1.6.1 bump replaced every `v1.6.0` string in `README.md` and `llms.txt`, including five that describe what v1.6.0 did. The bump now replaces only the current-version lines and asserts how many it expects to find.
- **The GitHub Pages site had been telling visitors it was 1.3.0 for three minor releases.** Nothing tied the site to `VERSION`: the v1.6.0 documentation pass rewrote its API examples but nobody was asked to change the version, the install command (`@v1.3.0`) or the "New in" section, and `release-check` ran only by hand and never looked at `site/`. The fix is a rule plus a check. The site declares its release line in `site/release.go`, once for the displayed version and once for the release notes, and `release-check` (now in CI and in the release workflow) fails a MAJOR or MINOR bump that leaves either behind. The two constants cannot prove the prose was rewritten, so `AGENTS.md` section 6 spells out what has to be done before they may change. The new home-page section costs 9,379 B of the site bundle (12,573,080 B against a 12,582,912 B budget), which leaves under 10 KB of headroom.
- **`llms.txt` contradicted the release.** A report from porting an application to v1.6.0 pointed out that the section agents read first still said "canonical v1.3.0" and promised that deprecated aliases keep working. Both statements are gone.

---

## v1.6.1 — Timers and Microtasks No Longer Grow the Owner Cleanup List (GitHub #27 RX-04, RX2-07) (`2026-12-19`)

- **Bug:** every `rx.After`, `rx.Every` and armed `rx.NewDebouncer` appended a cancel closure to its owner's cleanup list and never removed it, and `rx.ScheduleMicrotask` and `rx.AfterCommit` re-registered a cancel on every drain or commit. A long-lived owner that polls or debounces therefore leaked one closure per timer or per turn until it was disposed.
- **First fix and why it was replaced:** listing live timers on an intrusive list on `Owner` with one shared release cleanup worked, but that cleanup reached the microtask queue and so linked the microtask machinery into every bundle that uses a timer: the documentation site grew 18.7 KB.
- **Shipped fix:** each live timer holds a child `Owner`, which already knows how to unlink itself from its parent, and the queue cleanups are tracked by a one-byte hook mask that fits in existing padding of `Owner`. The site bundle cost is 1,502 B (12,563,701 B against a 12,582,912 B budget).
- **Test note:** the `AfterCommit` and `Debouncer` regression tests run sequentially; as parallel tests they changed the heap of the js/wasm test binary enough to make an unrelated disposal race test hang there.

---

## v1.6.0 — One Naming Scheme for the Whole Exported Surface (BREAKING, on the v1 line) (`2026-12-19`)

- **Why:** application authors and code-writing agents lost compile cycles to names that could not be predicted: `sel.Is` next to `IsSelected`, `HasUndo(t)` next to `CanUndo()(t)`, `Completed(i, t)` next to `IsOpen(t)`, `form.FieldError(name)` returning a handle next to `rc.Path(t)` returning a value. The exported surface was measured with a small `go/packages` dump before any name was chosen.
- **Decision:** hard renames with no aliases, released as v1.6.0 on the unchanged module path. This is a deliberate one-time exception to the rule that a breaking change needs a major version; COMPATIBILITY.md records it. The API snapshot (`docs/api-v1-snapshot.json`, 2,479 symbols) was regenerated at this version and is the baseline from here on.
- **Passes one and two.** The first aligned prefixes and parameter order (91 table rows, 1,868 edits in 205 files). A review of the result showed the surface was still not predictable: 68 methods still returned a handle (47 read-only, 21 writable), the input binders had five spellings, six constructors took a callback before a plain value, and 21 deprecated widget methods had no single-item twin in use. The second pass removed each of those (about 130 further rows, 2,689 rewriter edits) so that one sentence covers reads: read-only reactive state is `x.Name(t)`, writable state is `x.NameSignal()`.
- **How:** a type-aware rewriter built on `go/packages` loaded every package with its tests for native and `js/wasm` under the default, `production` and `fwdev` tags and rewrote definitions and call sites together. Handle accessors became tracked reads in place when the body was a single return; use sites were rewritten by shape (`x.N()(t)`, `x.N(a).Get(t)`, `.Peek()`, value use as a method value or `rx.At`). Seven accessors that read under a lock kept a private helper so no user-visible read runs while the lock is held.
- **A third pass for the rest.** The test covered 17 packages. Pointing it at all 46 found 38 more violations in `web/*`, `auth` and `column`, and 22 functions that returned `rx.Read` or `*rx.Signal` where `router.Active` and `rx.View` return a getter. Rule R15 settles it: only a `New…` constructor returns an object with `.Get`. Reading interface methods as well found two more (`media.Provider.GetUserMedia`, and `idbsync.LeaderElection.IsLeader() *rx.Signal[bool]`, which the renamed `*realtime.LeaderElection` no longer satisfied).
- **Enforcement:** `internal/apinames` parses the exported surface of every public package in a test (functions, methods, interface methods) and fails on a symbol that breaks one of fifteen rules. The exception list started at fifteen entries after the first pass and is now empty.
- **A linker lesson, with numbers.** After the second pass the documentation site bundle grew from 12,576,116 B to 12,669,478 B, 86,566 B over its budget. A per-function diff of the two Wasm files showed code up only 34 KB and data up 59 KB, and a count of per-type method wrappers showed `Peek` kept on 27 `Signal` instantiations where 7 had been kept before. The cause was one generic helper: `isNilWritable[T]` called `w.Peek()` on an `rx.Writable[T]`. Inside a generic function the linker cannot match an interface method by signature, so it keeps every method with that name on every type that is ever stored in an interface. A type switch over `*rx.Store[T]` and its siblings in the same helper linked those types into every binary that binds an input. Replacing the helper with a non-generic `nilWritable(w any, probe func())`, with each binder passing its own concretely typed probe, brought the site to 12,562,199 B. The same effect explains a 46 KB drop seen when `rx.Optimistic` stopped calling `Get` on a generic `rx.Read[T]`. Rule of thumb for this codebase: never call `Get`, `Peek` or `Set` on a generic interface from generic code.
- **Cost of the new read shape, measured:** `hist.CanUndo(t)`, `hist.Get(t)` and `cmds.CanUndo(t)` allocate 0 per read.

---

## v1.5.20 — CSS Class-Name Collision Check in Development Builds and Error-Code Registry Sync (GitHub #20 UI-11, #24 REPO-07) (`2026-12-19`)

- **New coded error (`css/global.go`, `css/build_dev.go`, `css/build_prod.go`, GitHub #20 UI-11):** `FW-CSS-CLASS-COLLISION` is raised (as a coded panic) in development builds when two different rule sets hash to one class name. Production builds (`-tags production`) perform no check and keep the first rule seen for a hash, as before; the comparison runs only on a hash hit and the dev-only text map is never allocated in production.
- **Error-code registry (`internal/errcode`, GitHub #24 REPO-07):** registers `FW-APP-MAINTENANCE` (AppMaintenance), `FW-PERF-HEAP-BUDGET` (PerfHeapBudget) and `FW-PAR-FALLBACK` (ParallelFallbackAlias), and adds a registry/docs sync test (`internal/errcode/registry_sync_test.go`) that scans `FW-*` literals with `go/scanner` and compares them with `docs/error-codes.md`. `devtools.HeapBudgetWarningCode` stays an untyped constant. `docs/error-codes.md` was updated in the branch and matches the registry.
- **Docs:** `spec.md` §5 (64-bit rule hashes) now describes the development-build collision check.
- **Tests:** `css/bugfix_issue20_collision_test.go` (development) and `css/bugfix_issue20_collision_prod_test.go` (`-tags production`).

---

## v1.5.19 — Tests Select Expectations Per Build Tag (GitHub #23) (`2026-12-19`)

- **Test-only (GitHub #23):** seven commits make tests that failed under `-tags production` or `-tags fwdev` select the right expectations per build, using new `tagaware_*_test.go` files with matching build constraints in `app`, `css`, `internal/errcode`, `rx`, `testkit/conformance` and `tests/integration/lists`, and adjusting existing tests in `app` and `h`. No product code changed.
- **Verification:** the default, `-tags production` and `-tags fwdev` runs pass across the touched packages.

---

## v1.5.18 — Shadow-Root Delegated Events and Chunked-Hydration Ready Flag (GitHub #25 CL-10, CL-06) (`2026-12-19`)

- **CL-10 (`app/events_wasm.go`, `app/island_wasm.go`):** events inside an open shadow root now reach delegated handlers.
- **CL-06 (`app/hydrate_wasm.go`):** the hydration-ready flag is set only after chunked list hydration finishes.
- **Tests:** `app/bugfix_issue25_shadowroot_wasm_test.go` and `app/bugfix_issue25_chunkready_wasm_test.go` (js/wasm). The 01-counter client shrinks by 1,069 B raw on Go 1.25.0.

---

## v1.5.17 — Scorecard Session Test No Longer Depends on the Calendar (`2026-12-19`)

- **Test fix:** `TestDefaultSecurityScorecard/09_EncryptedRevocableSessionsByDefault` (`app/security_scorecard_test.go`) used a fixed clock of 2026-12-18 12:00 UTC for the cookie codec while the in-memory session store compares expiry against the real clock, so from 2026-12-19 12:00 UTC the test failed on every tree, including the published v1.5.12 to v1.5.15 trees. Those versions are unchanged in behaviour; only this test was calendar-dependent. The subtest now derives its clock from the real time; the tamper, revocation and `FromRequest` assertions are unchanged.
- **Sweep:** about 70 fixed-date literals in test files, plus a probe run with every fixed clock moved 18 months, found no other calendar-dependent test.

---

## v1.5.16 — Documentation Site Bundle Back Under Its Size Budget (validate numeric core) (`2026-12-19`)

- **Problem:** the documentation site bundle had been over its 12.00 MiB CI budget since v1.5.0 (12,628,513 B at v1.5.12 against 12,582,912 B), failing the `size-report` step of CI on every version from v1.5.0 to v1.5.15. Cause: v1.5.0's numeric field support made `parseFieldString[F]` and `formatFieldValue[F]` in `validate` switch over 13 numeric types with a generic `parseNumber[N]` inlined per type, and the linker kept one copy per field shape used (about +50 KB of `validate` symbols plus the matching pclntab and type data; no new package entered the client).
- **Fix (`validate/validate.go`):** one non-generic numeric core (`parseNumberBits` / `formatNumberBits` over a uint64 representation with a class and bit width); the generic functions are thin wrappers. Measured on v1.5.12 with the size-report flags on Go 1.25.0: 12,628,513 B to 12,572,196 B (-56,317 B); with v1.5.13 to v1.5.15 merged the site is 12,572,753 B, about 10 KB under budget. 01-counter is unchanged.
- **Behaviour pinned:** `validate/bugfix_site_size_numeric_test.go` is a differential test that keeps the v1.5.9 generic implementations as the reference across all 13 numeric types plus named types and about 70 inputs.
- **Headroom is thin:** about 10 KB under the site budget, and about 16 KB of growth from v1.5.1 to v1.5.9 in `app`, `rx` and `router` remains. The budget is not changed.
- **Process note:** the 01-counter size gate does not see code that only larger applications link (timers, forms). From this version the local gate also runs `size-report`.

---

## v1.5.15 — Srcset Fuzz Property Corrected (GitHub #20) (`2026-12-19`)

- **Fix (test only, GitHub #20):** `FuzzSrcsetAndSanitizeIdempotence` failed on `Srcset("#jAvAsCript:")` because its safety property searched the output for the substring `javascript:`. That input is a fragment-only reference with no scheme, the product output is safe and idempotent, and no product code changed. The property is now: every emitted candidate's scheme, extracted by the WHATWG rules, is empty or on the allowlist (http, https, mailto, tel), plus exact `Srcset` idempotence. Regression tables cover fragment, query, path and hyphenated-scheme neighbours (`sanitize/bugfix_issue20_srcset_test.go`).
- **Correction to earlier entries:** the v1.5.2 CHANGELOG and DEVLOG lines that describe this fuzz failure as pre-existing and not fixed are superseded by this entry; the failure was a test-property defect, not a product defect, and is fixed here. The published entries are left as written.
- **Fuzz runs:** main target 60 s (29.1M execs), four other targets 20 s each, no crashers. Coverage of sanitize was 98.2% before the branch and 98.4% measured on the merged tree.

---

## v1.5.14 — testkit Event Dispatch and Portal Selectors Match the Client (GitHub #22) (`2026-12-19`)

- **BEHAVIOUR CHANGE (testkit event dispatch):** a node handler whose owner was disposed earlier in the same dispatch is now skipped, as the client does (`invokeEntry` in `app/events_wasm.go`). `TestEventBubblingAcrossElementRemoval` now expects `child>outer` where it expected `child>inner-wrap>outer`. A removed element whose owner is still alive still receives the event, and debounced or throttled handlers do not run after their owner is disposed.
- **Fix (`testkit/selector_combinators.go`):** `h.Portal` targets and queries resolve descendant (`#a .b`) and child (`#a > .b`) combinators. An unsupported selector (pseudo-classes, `+`, `~`, attribute operators) now fails the test instead of silently mounting at the root.
- **Radio groups, no testkit change:** testkit already matches the client. Recorded as a CLIENT finding still open: `bindCheckedDirect` in `app/dom_fast_wasm.go` writes only from its own element's change event, so after clicking radio B the signal bound to radio A stays true while A is unchecked in the DOM.
- **Still open on #22:** `TestEl.Submit()` validation, owner-leak detection in `AssertNoLeaks`, and testkit applying `h.Prevent` for a handler whose `Fn` is nil (the client attaches nothing).
- **Coverage:** testkit 80.8% to 81.1%. No exported API change.

---

## v1.5.13 — router History Tolerates Partial Browser Hosts (GitHub #12) (`2026-12-19`)

- **Fix (`router/history_wasm.go`, GitHub #12):** on the client, `commit` now checks that `window.scrollTo` is a function before calling it, and `saveCurrentScrollLocked` skips saving unless `scrollX` and `scrollY` are numbers. Before, a partial host made `syscall/js` panic with "property scrollTo is not a function" or "call of Value.Float on undefined", which end the Wasm program. Size is +509 B raw on Go 1.25.0.
- **Rows 2 and 3 of #12 closed as works as designed:** patterns such as `/index.html`, `/a?b` and `/a#b` are not unreachable. They match the percent-encoded spelling of the URL (`/index%2Ehtml`, `/a%3Fb`, `/a%23b`), so they stay accepted, and `router/bugfix_issue12_pattern_test.go` pins that behaviour.
- **Tests:** `router/bugfix_issue12_scroll_wasm_test.go` covers the partial host cases under js/wasm and `router/bugfix_issue12_pattern_test.go` pins the pattern behaviour.
- **Still open on #12:** other rows unchanged.

---

## v1.5.12 — Client Head Manager Leaves Shell Meta Tags Alone (GitHub #21 APP-04, APP-10) (`2026-12-18`)

- **Fix (`app/app_wasm.go`, GitHub #21 APP-04, one part):** the client head manager looked up an existing `<meta>` by name or property anywhere in the document, so it adopted a hand-written meta in the application's HTML shell (for example `<meta name="description" content="...">`) and overwrote its content on every page, whereas SSR leaves the shell meta alone and emits its own managed one. The lookup is now scoped to framework-managed nodes (`[data-fw-head]`), so the shell meta is never touched, on navigation and on hydrate.
- **APP-10 (test only, not reproducible):** the boot-JSON marshal error that the server ignores cannot occur with the current inputs (loader values are pre-encoded by the router's codec, resources are validated JSON, flags are booleans). A new test (`app/bugfix_issue21_bootjson_native_test.go`) pins that `__fw_boot` stays valid JSON for a loader value that cannot encode.
- **Tests:** three subtests in `app/bugfix_issue21_metascope_wasm_test.go` and the boot-JSON test fail on the old code or pin the invariant; size about +163 B raw on Go 1.25.0 for this change.
- **Testing-process fix:** the local browser smoke gate now forces a client rebuild (`FW_REBUILD=1 node examples/smoke.mjs`). Each example server reuses a git-ignored `examples/<name>/dist` bundle while the example's own sources are unchanged (`isDistFresh` ignores framework packages), so earlier local smoke runs in long-lived checkouts exercised a stale client; CI end-to-end jobs build fresh and passed on v1.5.9.
- **Still open on #21, not claimed here:** the rest of APP-04 (after a client navigation to a page with no title the previous title stays, which needs the server to send the shell's default title and awaits an owner decision; `head.Preload`, `head.Alternate` and `head.JSONLD` are not applied on the client after navigation, with implementations measured at about 1.7 KB, 2.7 KB and 2.7 KB raw and not taken), APP-02, APP-05 and APP-11.

---

## v1.5.11 — h.Defer Viewport and Idle Callback Panics Are Reported (GitHub #28 UI-14) (`2026-12-18`)

- **Fix (`h/defer.go`, `h/defer_wasm.go`, GitHub #28 UI-14):** on the client, `h.Defer` viewport (`DeferOnViewport`) and idle (`DeferOnIdle`) callbacks ran user code under a bare `recover()` that swallowed the panic, so a failing deferred section failed silently. Both callbacks now run through `runDeferLoad`, the single panic boundary added for `Options.Load` in v1.5.2; a panic becomes a coded `FW-CONC-PANIC` error and is reported to the `rx.Owner` of the Defer's context (`owner.ReportError`), which routes it to the nearest error boundary or runtime error hook. `Options.Load` behaviour is unchanged except for the message text, now "panic in h.Defer callback" (was "panic in h.Defer Options.Load").
- **Known limit:** if the context carries no `rx.Owner` the panic is contained but not reported.
- **Size:** the first version of this fix (two reporter helpers and a recover-defer closure per callback) cost about +2.7 KB raw in a probe app using viewport, idle and Load Defer; sharing the one existing boundary with a `report` flag costs about +0.5 KB raw (+491 B on Go 1.25.0, +527 B on Go 1.27.3). Applications that do not use `h.Defer` pay nothing: the 01-counter gate size is unchanged.
- **Tests (`h/bugfix_issue28_defer_panic_wasm_test.go`):** both new js/wasm tests fail on the old code (`reported errors = got 0, want 1`); the v1.5.2 Defer tests pass natively and under js/wasm.
- **Still open on #28, not claimed here:** H-01, UI-01, RX2-12, and the API side of H-09.

---

## v1.5.10 — router WithKeepAliveCache Skips Parameterised Routes Unless Named (GitHub #29 H-13) (`2026-12-18`)

- **Fix (`router/keepalive_cache.go`, GitHub #29 H-13):** `router.WithKeepAliveCache()` with no `KeepAliveInclude` cached every route, including parameterised ones, so after `/items/1` a navigation to `/items/2` restored the cached page for item 1 when the page reads its params once per mount. With an empty Include, `KeepAliveCache.Matches` now matches static patterns only (a `{` other than the trailing `{$}` root marker makes a pattern parameterised); naming a parameterised pattern in `KeepAliveInclude` still caches it by pattern, and a route registered with per-route `KeepAlive()` keeps its documented reuse across param changes. Exclude still wins.
- **BEHAVIOUR CHANGE:** applications that relied on parameterised pages being kept alive by a bare `WithKeepAliveCache()` must now name those patterns in `KeepAliveInclude` (or use `KeepAlive()` on the route). The exported method `KeepAliveCache.Matches` returns false for parameterised patterns when Include is empty.
- **Alternative not taken:** keying cache entries by pattern plus decoded param values, which would cache one entry per param value.
- **Tests (`router/bugfix_issue29_keepalive_test.go`):** three new subtests fail on the old code (`renders=1 lastID="1", want renders=2 lastID="2"`; `Matches("/items/{id}") = true, want false`). Client size +1 B; router benchmark allocations identical on every benchmark (owner's alternating runs).
- **Still open on #29, not claimed here:** H-12 (navigation does not scroll to a `#fragment` target: a working fix exists but costs about 1.8 KB raw id-only or 3.3 KB with the `a[name]` fallback, and a deep link on first load needs a new exported hook; owner decision pending) and UI-09. New finding recorded as open: when a route loader's result fails to encode for the boot payload on the server, the router drops it silently and the loader re-runs on the client with no error surfaced.

---

## v1.5.9 — h.ForSlice Duplicate Keys Are Last-Wins; BindAttr and ImageBlurPlaceholder Docs Corrected (GitHub #28) (`2026-12-18`)

- **H-06 (`h/control.go`), BEHAVIOUR CHANGE:** `h.ForSlice` with duplicate keys in a production build kept the FIRST occurrence while `spec.md` and `rx.KeyedList` say last-wins; it now keeps the first position and renders the last occurrence. Production apps with duplicate keys therefore render the last occurrence instead of the first. The dev-build panic said "Duplicate key in rx.KeyedList"; it now reads `[FW-RX-DUP-KEY] duplicate key in h.ForSlice`. The extra scan runs only when a duplicate is found.
- **H-09 (documentation, `h/attrs.go`):** the `BindAttr` GoDoc now states that an empty bound value removes the attribute (so a bound `alt=""` cannot be expressed), with a test pinning it. Binding an empty attribute needs a new API (proposed `h.BindEmptyAttr`); owner decision pending, still open.
- **H-08 (documentation, `h/image.go`):** the `ImageBlurPlaceholder` GoDoc promised "progressive decode"; nothing in the framework reads `data-fw-blur`. The GoDoc now says the application's own CSS or script must consume it; a test pins that the option only adds the attribute.
- **Tests:** `h/bugfix_issue28_forslice_prod_test.go`, `h/bugfix_issue28_forslice_dev_test.go`, `h/bugfix_issue28_bindattr_test.go`, `h/bugfix_issue28_image_blur_test.go`; the production and dev ForSlice tests fail on the old `h/control.go` (`row 0: got "A1", want "A2"`). Client size is unchanged by this change; combined tree on Go 1.25.0 (owner's run): Raw 4,388,002 (headroom +16,017) / Gzip 1,208,788 (headroom +7,560).
- **Still open on #28, not claimed here:** UI-14 (`h.Defer` viewport and idle callbacks swallow panics: a working fix exists but costs about 3.8 KB raw in apps that use `h.Defer`; owner decision pending), H-01, UI-01, RX2-12, and the API for H-09.

---

## v1.5.8 — css Class Names Carry the Full 64-bit Rule Hash (GitHub #20 UI-11) - Generated Class Names Change (`2026-12-18`)

- **BEHAVIOUR CHANGE:** every generated class name changes (15 -> 19 characters). Server and client compute names with the same function, so SSR and hydration agree as long as both are built from the same version; application snapshot tests, golden files or hand-written selectors that pin a generated `fw-...` class name must be regenerated. 4 more bytes per class in SSR HTML and per rule selector.
- **Fix (`css/validate.go` `hashRule`, GitHub #20 UI-11):** generated class names carried only the top 48 bits of the 64-bit FNV-1a rule hash (`fw-` + 12 hex digits) while the spec says 64-bit; they now carry all 64 bits (`fw-` + 16 hex digits). `spec.md` states the width; the example in the `internal/view/view.go` `StyleRuleEntry` comment is now a 16-hex-digit name (comment only).
- **Collision odds (birthday estimate):** at 1,000,000 distinct rules about 1 in 560 with 48 bits, about 1 in 37 million with 64 bits; at 10,000 rules about 1 in 5.6 million before, about 1 in 370 billion now.
- **Unchanged and now stated in `spec.md`:** a hash collision is not detected; `Sink` keeps the first rule seen for a hash and silently drops the other rule's CSS. Collision detection is a possible follow-up, not claimed.
- **Evidence (owner's runs):** both new tests (`css/bugfix_issue20_hash_test.go`) fail with the old `hashRule`; nothing outside css tests assumes the old length (repo-wide grep); `bench/vs-react` uses only external class names so its DOM checksums are unaffected; size about +165 B raw (agent's measurement); combined tree on Go 1.25.0 Raw 4,388,172 (headroom +15,847) / Gzip 1,207,341 (headroom +9,007).
- **Still open on #20, not claimed here:** UI-12 (`css/tw` package-level caches and warning state: needs a new exported API, proposed `tw.NewCache`; owner decision pending).

---

## v1.5.7 — Client Fixes: Static-Subtree Cache Keeps Head/Global Directives per Row, Interaction Islands Hydrate on Click (GitHub #25) (`2026-12-18`)

- **CL-09 (`app/dom_fast_wasm.go`):** the static-subtree cache reused a cached subtree without running its per-instance head directives and global event handlers, so with four rows only the first row's `head` directive was applied; subtrees containing a `HeadDirective` or `GlobalEventHandler` are no longer cached.
- **CL-07 (`app/island_wasm.go`, `app/island.go`, `docs/09-scaling-and-js-interop.md`):** an interaction-triggered island (`IslandInteraction`) hydrated on pointerdown, focusin or keydown only, so a click with no pointer events (assistive technology, `el.click()`) never hydrated it; click is now a trigger too, and because the island's listener runs before the click bubbles to the delegated document handler, the hydrated content handles that same click. The `IslandInteraction` doc comment and the scaling docs list click among the triggers.
- **APP-12 (test only, `app/bugfix_issue25_solefor_wasm_test.go`):** a regression test pins that the sole-child `For` rollback disposes its speculative row owners; the reported owner leak is not reproducible on current code. The other half of that finding (row `Render` called more than once on rollback) is real and still open.
- **Tests:** `app/bugfix_issue25_staticside_wasm_test.go`, `app/bugfix_issue25_islandclick_wasm_test.go`; both new product tests fail on the old app code (`hydrate calls after click: got 0, want 1`; `head directive evaluations: got 1, want 4`).
- **Size (owner's runs):** combined tree on Go 1.25.0: Raw 4,388,159 (headroom +15,860) / Gzip 1,207,372 (headroom +8,976); this version alone adds about +46 B raw.
- **Still open on #25, not claimed here:** CL-06 (ready flag set before chunked hydration has attached handlers; a fix exists but costs about 2.2 KB raw of client size, owner decision pending), CL-10 (delegated events inside a shadow root; fix costs about 1.7 KB raw, owner decision pending), CL-03, CL-08, APP-12 double render.

---

## v1.5.6 — rx Survives Panics in User Callbacks (GitHub #26) (`2026-12-18`)

- **RX-03 (`rx/runtime.go`):** `Owner.Dispose` stopped at the first panicking cleanup, so later cleanups never ran and the owner's `Done` channel never closed; every cleanup now runs and the original panic then propagates.
- **RX2-01 (`rx/runtime.go`, `rx/signal.go`):** a panic in a `Track.OnCleanup` callback killed the computation permanently (and was process-fatal on native); the remaining cleanups run, the computation stays usable, the panic propagates.
- **RX-02 (`rx/runtime.go`):** an `FW-RX-CYCLE` panic stranded unrelated queued computations as permanently dead effects; they are re-queued.
- **RX2-02 / RX2-03 (`rx/transition.go`, `rx/optimistic.go`, `rx/async_memo.go`):** `TransitionController` wedged for good when an `IsPending` subscriber panicked once (publishing flag stuck); the same defect existed in `OptimisticValue` and `SuspenseBoundary`.
- **RX2-06 (`rx/helpers.go`):** an `AfterCommit` batch lost its remaining callbacks when one panicked.
- **Also fixed, found while testing this branch:** on v1.5.4 a cleanup registered on a computation while that computation was being torn down stayed attached to the released computation node, and client builds recycle those nodes, so a stale cleanup could later run for a different computation (reachable only in production builds, where the stale-Track guard is compiled out). A disposed computation's cleanups now run exactly once and the list is dropped on release.
- **Mechanism (`rx/unwind.go`):** no `recover` and no re-panic anywhere (the original panic value and stack propagate); one resumable `drain` helper is the only deferred panic boundary, used by a `teardown` walker (one drain per top-level `Dispose`; a leaf owner with at most one cleanup skips it), by `AfterCommit` and by the publish guards. Size lesson: the first version (a recover/re-panic per callback) cost +5.9 KB raw and a version with deferred continuations per function +9.0 KB raw with owner create/dispose 11 to 13% slower, because every Wasm function containing a `defer` costs roughly 0.7 to 1 KB; the single-drain design costs about +2.7 KB raw.
- **Evidence (owner's runs, merged onto v1.5.4):** 15 of the new tests (`rx/bugfix_issue26_*_test.go`) fail on v1.5.4 rx code; rx coverage 88.9% / 89.0%; size on Go 1.25.0 Raw 4,387,943 (headroom +16,076) / Gzip 1,208,826 (headroom +7,522), i.e. +2,555 B raw / +426 B gzip over v1.5.4; alternating benchmarks v1.5.4 vs branch, 24 samples each: owner create/dispose child +0.2% / root -0.6% (lower quartile), Mount1000RowOwnersAndWatches +0.1%, effect rerun -4.3%, tracked signal read +1.2%, allocations identical on all eleven benchmarks. The seven rx tests that fail under `-tags production` are the same seven on v1.5.4 (pre-existing, tracked in issue #23).
- **Still open on #26, not claimed here:** RX-01, RX2-05, RX2-04 (pooled keyed-list rows read or written after the lock is released), RX2-09, RX-05. Known open design question: a cleanup that re-registers itself on an Owner during that owner's disposal still runs without bound (unchanged from v1.5.4).

---

## v1.5.5 — testkit Behaves Like the Real Client (GitHub #22) - Test-Harness Behaviour Changes (`2026-12-18`)

- **BEHAVIOUR CHANGE (test harness):** an application test that clicks a submit button with invalid input and expects its submit handler to run will now see the browser behaviour (the handler does not run); debounced or throttled handlers now need the fake clock advanced; a handler panic under an `ErrorBoundary` now renders the fallback instead of failing the test. No test in this repository needed its expectations changed, and all 86 packages pass.
- **H-14 (`testkit/dom.go`):** `TestDOM.HTML()` entity-escaped `<script>`/`<style>` text that SSR emits raw; it now serialises raw-text elements as SSR does (matching `app/ssr.go` `writeSafeRAWTEXT`).
- **H-05 (`testkit/event_handler.go`):** an event-handler panic escaped the test instead of reaching `h.ErrorBoundary` as on the client (matching `app/events_wasm.go` `execUserHandler`); an unhandled panic is still re-raised to the test.
- **H-04 (`testkit/mocks.go`):** `h.Debounce` / `h.Throttle` event options were ignored; they now run on the `FakeClock` (`Advance` and `StepFrames` fire them in deadline order; no real timers).
- **H-11 (`testkit/dom.go`):** `h.Portal` only understood `#id` targets; simple selectors and `body` now work, and a missing target falls back to the root with a log line. Not supported: descendant and child combinators.
- **APP-07 (`testkit/form_submit.go`, `testkit/input_activation.go`):** clicking a submit button now behaves like a browser: activation through a child of the button, `form=`, `input type=submit`, and constraint validation (required, pattern, email, url, number min/max, minlength/maxlength, novalidate, formnovalidate, disabled, readonly), with `invalid` fired on each invalid control.
- **APP-08 (`testkit/user.go`, `testkit/input_activation.go`):** checkbox and radio state is set before the handler runs and the click carries `Checked`, radio groups uncheck siblings, a label click activates its control, typing no longer mirrors into the `value` attribute, `Clear` respects readonly, `Press` focuses and ignores disabled controls, and a disabled fieldset blocks clicks.
- **APP-06, goroutine half only (`testkit/env.go`):** `Env.AssertNoLeaks` now logs when the goroutine check could not run instead of skipping silently.
- **Deliberately unchanged, open on issue #22:** `TestEl.Submit()` does NOT validate (making it follow `requestSubmit` broke two `bench/` tests that submit invalid input on purpose; owner decision pending); the owner-leak half of APP-06 needs a new exported API (proposed `(*rx.Runtime).LiveOwnerCount() int`, a MINOR change; owner decision pending); a handler of an owner disposed mid-dispatch still runs (the client skips it); radio siblings' bound writes are not modelled.
- **Evidence (owner's runs):** ten of the new tests fail on the v1.5.4 testkit code (one by an escaping panic); testkit x15; consumers (validate, h, app, a11y, examples) x3; testkit coverage 80.5% on Go 1.25.0 and 80.7% on Go 1.27.3 (from 79.8% / 80.1%); client size unchanged (testkit is native-only).

---

## v1.5.4 — Client DOM Fixes: Multi-Node Keyed For Rows, Hydration Row Pairing, UTF-8 Bridge Offsets, Partial Bridge, pre/textarea Leading LF (GitHub #25) (`2026-12-18`)

- **CL-01 (high, `app/dom_fast_wasm.go`, `app/app_wasm.go`):** a keyed `h.For` row that is not a single element (a Fragment, `h.If`, nested `h.For`, anything spanning several sibling nodes) was moved by its end marker only: a row inserted before an existing one lost its conditional content, and on reorder the content stayed under the wrong row (before the fix: `[row c row a detail a]`, want `[row c detail c row a detail a]`). Such rows now carry a start mark and their whole DOM range moves and is removed as a unit; single-element rows take the old path with no extra DOM calls.
- **Hydration (`app/hydrate_wasm.go`):** found while extending CL-01 to server-rendered rows: the hydration scanner treated markers nested inside a row (from any `h.If` or binding) as the start of a new row, so every server-rendered keyed row containing a conditional failed to pair, logged a false `FW-HYDRATE-MISMATCH` and was rebuilt from scratch. The scanner now ignores markers nested in an open row, and an adopted multi-node row keeps its own open marker as its mark.
- **CL-02 (`app/app_wasm.go`):** a Go string that is not valid UTF-8 (for example sliced mid-character) made the bridge's UTF-16 offsets disagree with the JS decoder, so every later text in the same flush was sliced at the wrong place (`"econd"` for `"second"`). Valid strings take the existing scan with no allocation; invalid ones are converted by the same decoder JS uses.
- **CL-05 (`app/app_wasm.go`):** a loader exposing only part of `window.__FW_DOM__` made runtime creation panic with an uncoded error; all seven members are now checked and the client falls back to the pure `syscall/js` path.
- **CL-04 (`app/dom_fast_wasm.go`, `app/ssr.go`):** the leading newline of `<pre>`, `<listing>` and `<textarea>` text was dropped (the HTML parser eats one LF after those start tags) on the client fast mount and in SSR, including a bound textarea value; one extra LF is now emitted.
- **Evidence (owner's runs):** a differential test of 3,600 random edit sequences over six row shapes, bridge on and off, sole-child and marker-delimited, compared against a naive model after every step (four of six shapes failed before); the same for hydrated rows; the original audit reproduction tests, kept independently of the fix author's tests, now pass. A throwaway real-Chromium driver (not committed) ran client-rendered and server-rendered-then-hydrated keyed rows through nine edit steps with and without the bridge: all correct with the fix; on the previous code hydrated rows were rebuilt with the false mismatch error and `<pre>` text lost its newline. The `bench/vs-react` harness gives identical DOM checksums and node counts before and after on all 14 scenarios run.
- **Performance, stated honestly:** `krause-clear-1k` looked slower in a before/after comparison (6.6 ms -> 10.0 ms median of medians), so it was measured at each of the six commits, five rounds each: the timing does not follow the code (the slowest build is the commit that only changes startup code, 12.2 to 16.5 ms; the next commit is back at 5.0; the final build's best iteration, 3.9 ms, equals the base's 3.7 ms; the base alone ranges 4.9 to 12.7 ms). No commit is attributable as a slowdown; that scenario is sensitive to something that shifts per binary (the owner's unconfirmed guess: whether a Go GC cycle lands in the timed region). Remove-row, swap-rows, filter, select and update are at parity.
- **Size:** owner's clone, Go 1.25.0: Raw 4,385,388 B (headroom +18,631), Gzip 1,208,400 B (headroom +7,948); before: +22,084 / +8,539. Cost about 3.5 KB raw / 0.6 KB gzip, mostly the range move/remove code and the invalid-UTF-8 conversion path.
- **Known limits:** the Wasm round-trip test for the SSR newline cannot detect a regression because the fake DOM does not drop the LF as a real parser does (the native SSR test `app/bugfix_issue25_ssrlf_native_test.go` is the guard); SSR now renders `pre`/`listing`/`textarea` content into a temporary builder first (one extra copy for those tags only); two js/wasm app tests fail under `-tags production` on the published code as well (`TestWasmMountSetsReadyOnceAfterFirstEffectFlush`, `TestBugfixAppDOMHotSwapSurvivesTeardown`): pre-existing, tracked on issue #23.
- **Not fixed, still open on issue #25:** CL-03 (mis-nested markup on the fast mount; needs a design decision), CL-06 to CL-10, APP-12.

---

## v1.5.3 — router Percent-Decodes Path Segments and Params (GitHub #29 UI-07) (`2026-12-18`)

- **Fix (`router/matcher.go`, `router/modal_route.go`, `router/url.go`, GitHub #29 UI-07):** the router matched and bound the raw, still percent-encoded path: `/u/a%20b` gave the param `a%20b`, and a route registered as `/café` never matched its real request `/caf%C3%A9`. Path segments are now percent-decoded for literal comparison and for params (including the multi-segment wildcard); pattern literals are decoded once at registration.
- **Properties, each covered by a test (`router/bugfix_issue29_pathdecode_test.go`):** segments are split and dot-cleaned on the RAW path before decoding, so `%2F` stays inside its segment and `/a/%2E%2E` binds the param value `..` without being cleaned into a traversal; malformed escapes (`%ZZ`, `%4`, trailing `%`) are left as written; `Location.Path` stays raw.
- **Design history:** the first version decoded inside the per-route comparison loop; allocations were unchanged but matching benchmarked 16% to 65% slower (static route among 1,000: 6,190 ns -> 10,196 ns) because every literal segment of every candidate route paid a scan. The final version decodes once per request, before the route loop, only when the path contains `%`, and the loop is the original code; alternating before/after runs are at parity (static_first_1000 6,222 -> 6,161 ns; param_last_1000 4,787 -> 4,744; wildcard_1000 4,488 -> 4,485; miss_1000 4,180 -> 4,193; allocs/op identical). The same decode-before-match is applied in modal route matching.
- **Evidence (owner's runs):** 31 subtests fail on the old code; a differential fuzz of the decoder against `net/url.PathUnescape` ran millions of inputs with no mismatch.
- **Size cost:** about +3.6 KB raw / +1.2 KB gzip in the minimal client (owner's clone, Go 1.25.0: Raw 4,381,935 B, headroom +22,084; Gzip 1,207,809 B, headroom +8,539; before: +25,657 / +9,783). No new packages are linked; the cost is the decoder's code under Go's Wasm code generation. Accepted because correct URL params are core routing behaviour. The gzip margin caveat from v1.5.2 still applies to locally measured lines.
- **Not checked:** every place that derives a keep-alive or prefetch cache key from route params (they now see decoded values, the same as `Resolve`).
- **Not fixed, still open on issue #29:** UI-09 (navigation errors such as a redirect loop are swallowed; routing them to the error page conflicts with an existing test that says a failed navigation must not change the URL, so it needs a decision), H-12, H-13.

---

## v1.5.2 — h/app Fixes: SSR Select, Image srcset Encoding, foreignObject Namespace, Defer Panic Containment (GitHub #28) (`2026-12-18`)

- **H-02 (`app/ssr.go`):** `h.BindSelect` / `BindSelectTo` rendered no `selected` option on SSR, so server HTML showed and submitted the first option; SSR now marks the option matching the bound value (by `value` attribute, or by text when there is none). Known edge: an explicit `Selected(false)` on the matching option is overridden. testkit parity not done (its select model differs).
- **H-07 (`h/image.go`):** `h.Image` built a broken `srcset` for source URLs containing a comma and dropped it for URLs containing a space; candidates are now percent-encoded (`,` space tab LF FF CR) by a local zero-allocation-fast-path function. Size lesson: the first version used a package-level `strings.NewReplacer` variable, which cost +1,417 B raw / +2,222 B gzip in EVERY client because init-time variables cannot be dead-code eliminated; the hand-written function costs 0 B for clients that do not use `h.Image`.
- **H-03 (`app/dom_fast_wasm.go`):** on the js/wasm client, children of `h.ForeignObject` were created in the SVG namespace on both the fast HTML path and the `createElement` fallback; they are now HTML (+441 B raw / +127 B gzip, the only size cost of this version). Verified on the fake DOM; not in a real browser.
- **H-10 (`h/defer.go`):** `h.Defer` ran `Options.Load` in a goroutine with no panic containment, so a panicking loader crashed the process; the panic is now recovered, wrapped as `FW-CONC-PANIC` and sent down the existing load-error path. With no `Error` option a load panic renders nothing, the same as a returned error.
- **Tests:** `app/bugfix_issue28_selectssr_native_test.go`, `app/bugfix_issue28_foreignobject_wasm_test.go`, `h/bugfix_issue28_image_test.go`, `h/bugfix_issue28_escape_internal_test.go`, `h/bugfix_issue28_defer_test.go`.
- **Not fixed, still open on issue #28:** UI-01 (`For`/`ForSlice` with a defined key type such as `type UserID int`: a `comparable` type parameter's underlying kind cannot be found without reflect, so it needs an API decision), H-01 (effect panics bypass `ErrorBoundary`; needs rx work), H-06, H-08, H-09, UI-14, RX2-12.
- **Size-gate caveat:** gzip headroom figures differ by about 1.5 KB between checkouts on the development machine. CI itself reported +10,010 B gzip headroom for v1.4.9 and a verification clone reproduces CI (about +10.0 KB at v1.5.0), so treat about 10 KB, not the 11.5 KB some local runs print, as the true gzip margin at v1.5.x.

---

## v1.5.1 — sanitize.HTML Treats a Literal '<' as Text (GitHub #20 UI-02) (`2026-12-18`)

- **Fix (`sanitize/sanitize.go`, GitHub #20 UI-02):** `sanitize.HTML` treated every `<` as the start of a tag: text such as `1 < 2` or `x <3 y > z` lost everything up to the next `>` and could swallow a following end tag (`<p>1 < 2</p><p>next</p>` nested the paragraphs). A `<` now opens markup only when followed by an ASCII letter, `/` plus a letter, `!` or `?` (the HTML tokenizer rule); any other `<` is emitted as `&lt;` and the text after it is processed normally.
- **Safety evidence (owner's runs):** a 34-row regression table (`sanitize/bugfix_issue20_literal_lt_test.go`, 21 rows failed before), 22 hostile inputs all safe and idempotent (for example `<3<img src=x onerror=alert(1)>` -> `&lt;3<img src="x">`, `<<a href=javascript:alert(1)>x</a>` -> `&lt;<a href="about:blank">x</a>`), eight sanitize fuzz targets 15 s each clean, coverage 98.2%.
- **Behaviour notes:** `<b then c>` is still a `b` element (a browser parses it that way); `</>` and `</   >` now appear as escaped text where a browser would drop them (both safe); two existing test expectations that encoded the old behaviour were updated (`sanitize/sanitize_test.go`, `sanitize/unit_security_test.go`).
- **Pre-existing, not fixed, tracked on issue #20:** fuzz target `FuzzSrcsetAndSanitizeIdempotence` fails on `Srcset("#jAvAsCript:")` on the published code too; the input is a harmless fragment and the fuzz check is over-strict. Still open on #20: UI-11 (class hash is 48-bit, docs say 64-bit), UI-12 (`css/tw` package-level caches).

---

## v1.5.0 — validate.NumberField and Typed-Form Correctness Fixes (GitHub #19) (`2026-12-18`)

- **Added `validate.NumberField[T any, N Ordered](name string, get func(T) N, rules ...FieldRule[N]) Rule[T]` (`validate/validate.go`, GitHub #19 UI-15):** covers DEFINED numeric types (`type Age int`), which plain `Field` cannot detect without reflection. Parsing uses the `Ordered` constraint and needs no reflect; input that does not fit the type is rejected, not truncated.
- **`Field` numeric kinds (UI-15):** `validate.Field` could parse and format only eight exact Go types; a field of `int8/16/32`, `uint8/16/32` or `uintptr` reported "invalid value" forever once edited and had an empty initial string. `Field` now handles every built-in integer and float kind through generic helpers (no `reflect`); out-of-range integers and float overflow are rejected, not truncated. Remaining limitation: a defined numeric type passed to plain `Field` still reports "invalid value"; `Field`'s GoDoc now directs to `NumberField`.
- **`Form.Validate` (UI-16, `validate/async.go`):** it overwrote every field error from the sync schema, wiping an async-validator error and returning true; it now tracks sync and async errors separately, keeps async errors, and returns false while any async check is pending (documented).
- **Pattern engine (UI-03, `validate/pattern.go`):** the engine silently treated unsupported regex syntax as literal characters (`\b \B \A \z \Z \xNN \p{..} \P{..}`, backreferences, POSIX classes like `[[:alpha:]]`); these now fail at compile time with `FW-VALIDATE-PATTERN`. `\f` and `\v` are supported as literals. BEHAVIOUR CHANGE: a pattern that used such syntax compiled before (and mis-matched) and is now rejected.
- **UI-18 (part):** `FloatFieldAdapter` rejects NaN and Inf. Not fixed here: the `h`-side Bind int/float helpers ignoring an emptied input (package `h`).
- **UI-19:** `Form.ApplyRPCError` replaces the previous response's server errors and no longer creates phantom fields for unknown or nested names (`FieldError` on an unknown name no longer adds a field).
- **UI-17 (`validate/async.go`):** `AsyncValidator` publishes its validating state with a version check so a stale result cannot clear `Validating` while a newer check runs (reasoned from the code; the interleaving could not be forced in a test), and a panic in an `AsyncRule` is recovered and fails closed with a coded message.
- **Skipped as product decisions, still open on issue #19:** UI-05 (Email leniency), UI-06 (URL host rules), UI-04 (`\s` matches Unicode whitespace).
- **Note:** `validate` now imports `unsafe` for one compile-time `unsafe.Sizeof` (float32 vs float64 formatting); no pointer use.

---

## v1.4.15 — Streaming SSR Emits rx.Persist State; RouteCache No Longer Replays Request IDs (GitHub #21) (`2026-12-18`)

- **Streaming SSR persist (`app/stream.go`, GitHub #21 APP-01):** streaming SSR, the default mode of `app.Handler()`, never emitted the `<script id="__fw_persist__">` that buffered rendering and `RenderToString` emit, so `rx.Persist` / `rx.PersistString` state computed on the server never reached the client and hydration re-ran the load. The streaming renderer now creates the `PersistBag` and emits the script after the Suspense chunks have finished, immediately before `</body>`, through the same `EscapeBootJSON` path.
- **RouteCache request id (`app/ssr_cache_native.go`, GitHub #21 APP-03):** `RouteCache` replayed the first request's `X-FW-Request-ID` header and `fw-request-id` meta tag to every later client on a cache hit; cached entries now store neither, and HIT/STALE responses carry the current request's id (`Content-Length` kept in sync).
- **Tests:** `app/bugfix_issue21_persist_test.go` and `app/bugfix_issue21_cache_reqid_test.go`; both were confirmed to fail on the old code.
- **Not fixed, and why:** APP-02 (boost frames and server islands render without their CSS rules) needs a decision on how partial CSS is delivered under strict CSP, since neither function receives the request nonce; APP-10 (ignored boot JSON marshal error) is not reachable through any public path because every input is already validated JSON.
- **Not verified:** the persist fix was verified by tests and by reading the hydrator, not in a real browser, because no example uses `rx.Persist`; `app/traffic_native.go` `MicroCache` has a similar store/replay path that was not checked for the same request-id replay.

---

## v1.4.14 — rx Timer and Async Tests Moved to Fake Time (No Product Change) (`2026-12-18`)

- **Flaky tests fixed (`rx/cover_async_test.go`, `rx/timers_test.go`, `rx/helpers_test.go`, `rx/controller_test.go`, `rx/derived_list_test.go`, `rx/solid_primitives_test.go`, `rx/store_test.go`):** measured before the change at -count=1500 -cpu 1,2,8 (4,500 runs each, Go 1.27.3 and Go 1.25.0): `TestCoverTimersDebouncerThrottlerAndMapHelpers` "cancelled Debouncer fired" 2 / 10; `TestCoverTransitionSupersessionAndNoOwner` at five assertion sites 0-3 each; plus `TestMicrotaskAutoDrainCoalescesWithoutManualFlush` ("expected 1 coalesced auto-drain flush, got 2": a real 1 ms auto-drain timer firing between two scheduling calls). All were test bugs: a negative `Debouncer` delay clamps to a zero-delay timer that legitimately fires before the test's `Cancel`, and `Transition`'s flush timer is `AfterFunc(0)` and raced the test.
- **Approach:** the tests now run on fake time inside `testing/synctest` bubbles and assert settled outcomes or the documented guarantee; Transition tests hold a gate transition on a channel so the flush timer cannot pick queued callbacks early. About 45 real sleeps and 10 polling loops were converted; a handful were left on purpose (real-goroutine stress tests, goroutine-count tests, a `time.Now` performance test).
- **KeyedList regression test (`rx/bugfix_keyedlist_pool_internal_test.go`):** the v1.4.10 pooled-row regression test no longer ends in `t.Skip` when it misses its timing window; it forces the interleaving (waits until the reader provably holds the list lock) and was confirmed to fail with "observed {ID: N:0}" when the fix is temporarily reverted.
- **Measured after (owner's runs):** 25 full rx runs per toolchain, 4,500 runs of the rewritten tests per toolchain, and rx under js/wasm twice per toolchain: zero failures; coverage 88.8% (was 88.9%).
- **Honesty note:** two small product windows remain in the code and are tracked in GitHub issue #26 (a `Debouncer`/`After` callback can start just after `Cancel` returned; a `Transition` can run just after disposal); no test asserts on them any more.

---

## v1.4.13 — rx Concurrent Memo Waiter Test Made Deterministic (`2026-12-18`)

- **Flaky test (`rx/unit_rx_signal_native_test.go`):** `TestUnitConcurrentMemoEvalWaiterEdges/WaiterUnblocksWhenOwnerDisposedMidEval` failed about 1 run in 3,000 to 7,000 on both toolchains ("got waiter m.Peek() = 0, want 50"). Not a product bug: the test only proved its waiter goroutine had been created, not that it was parked on the in-flight evaluation. A reader that arrives after the owner is disposed while another goroutine is still evaluating takes `Memo`'s disposed fast path and returns the cached value without waiting, which is the zero value for a memo that never completed; a reader already parked on the evaluation gets the computed value.
- **New test shape:** the test now runs under `testing/synctest` and pins five orderings as separate subtests: blocked waiter plus dispose mid-eval (computed value); reader arriving after dispose mid-eval (non-blocking, cached zero, then the value once evaluation finishes); reader after a disposed evaluation finished; blocked waiter when the first evaluator panics; reader after the evaluator panicked. No sleeps or `Gosched` spins; shared state is channels and atomics.
- **Open contract decision:** this `Memo` behaviour (zero for a late reader of a disposed, never-completed memo) is implemented but not documented on `Memo`'s GoDoc, and is tracked for a later revision as a contract decision.

---

## v1.4.12 — h.Shortcut Debounce/Throttle Timers Tied to the Mounting Owner (`2026-12-18`)

- **Fix (`h/group.go`):** `h.Shortcut` with the `Debounce` or `Throttle` modifier scheduled its delayed invocation with a bare `time.AfterFunc` not tied to any `rx.Owner`, so a pending debounced call (or a throttle's trailing call) could run the user's handler after the component that registered it was disposed (unmounted, `If` branch flipped, `For` row removed, route changed), violating the rule that every timer has an owner and a deterministic cancellation path. A delayed Shortcut now carries a mount hook that hands the mount context (which carries the Owner) to its timers: debounce goes through `rx.NewDebouncer`, the throttle trailing call through `rx.After`; both stop on Owner disposal and re-check disposal under their own mutex before calling the handler. A pending debounce scheduled before the mount context arrives is moved onto the owned debouncer at bind. Leading/trailing semantics are unchanged, and a Shortcut without Debounce/Throttle is still the same bare handler with no extra allocation.
- **Behaviour note:** a delayed Shortcut is now a group (listener + mount hook) internally, not a bare `view.GlobalEventHandler`; code that type-asserted the internal view type of a delayed Shortcut must unwrap the group (six assertions in h's own tests were adapted: `h/group_test.go`, `h/unit_h_elements_group_test.go`). The public `h` API is unchanged.
- **Regression tests (`h/bugfix_shortcut_timer_owner_test.go`, `testing/synctest`, fake time, atomics):** on the old code they fail with "handler ran after owner disposal: calls got 1, want 0" (debounce), "calls got 2, want 1" (throttle trailing), and the pending-unowned-debounce case.
- **Audit:** every other timer in `h` was checked and found owner-tied already: `DebounceBind`/`ThrottleBind` via `rx.Debouncer` created from the mount ctx, `h.Defer` timeouts and idle/visibility callbacks released by owner cleanup on both native and js/wasm; ordinary-handler Debounce/Throttle timers live in `app/events_wasm.go` and are stopped in owner cleanup.
- **Size:** 01-counter delta is 0 bytes (the linker drops `Shortcut` when unused).

---

## v1.4.11 — Go 1.25.0 Allocation Parity, Race-Detector Test Skips & Go 1.25 Floor Test Fixtures (`2026-12-18`)

- **validate (`validate/pattern.go`):** pattern matching allocated more on Go 1.25.0 (5 allocs/op vs 1 on Go 1.27.3) because two state slices were passed by pointer into a recursive closure and escaped to the heap under the older escape analysis; `addState` now takes and returns the slice: 3 allocs/op on Go 1.25.0, 1 on Go 1.27.3, behaviour unchanged (pattern fuzz target run 20 s clean).
- **Allocation tests (`internal/racedetect`, `*/wave2_alloc_test.go`):** new test-only package `internal/racedetect` (build-tag pair, imported only by `_test.go` files, adds nothing to client builds); every allocation-count assertion in the repository skips under the race detector, which changes allocation counts. The rx `KeyedList` exact-equality allocation check became a ceiling (Go 1.25.0 allocates 1 where Go 1.27.3 allocates 2); the validate `Pattern` ceiling is 3, with both measurements in a comment.
- **app telemetry scrub test (`app/bugfix_runtime_fuzz_test.go`):** the test no longer searches the whole log for a 3-digit secret: CI failed when `999` appeared inside the logger's own nanosecond timestamp; the test logger drops the time field, secrets are unmistakable tokens, and a new case pins that numeric values in `password=` position are redacted. No redaction gap existed.
- **cmd/fw test files (`cmd/fw/internal/builder/builder_test.go`, `cmd/fw/internal/mcpserver/tools_extended_test.go`):** two fixtures declared `go 1.27.0`, which the Go 1.25.0 floor rejects (now `go 1.25.0`); the dual-SIMD release test skips when the toolchain rejects `GOEXPERIMENT=simd`. Product limitation, stated plainly: `--dual-simd` / SIMD builds need a newer Go than the declared 1.25.0 floor.

---

## v1.4.10 — rx KeyedList Pooled-Row Read Race Fix & Race-Free Timer-Callback Tests (`2026-12-18`)

- **rx KeyedList data race and use-after-recycle (`rx/keyed_list.go`, `rx/keyed_list_rows.go`):** the row pooling introduced in v1.3.3 let untracked readers (`PeekKey`, `PeekAt`, and `GetKey`/`At`/`IndexOf` with an untracked `Track`) read a row after releasing the list lock, while a concurrent `RemoveKey` could zero and pool that row and a later insert reuse it for another key: an unsynchronised read (the data race CI reported in `web/storage/idb` `TestCollectionSingleCopyRollbackAccuracy`: write in `recycleRowLocked` at `rx/keyed_list_rows.go:326` vs read in `Signal.Peek` via `PeekKey`) and a use-after-recycle hazard (a reader could return another key's value or a zeroed value). Untracked readers now copy the value (or the atomic index) under the list read lock; tracked reads still mark the row exposed so it is never pooled, and run `Get` outside the lock so a nil/stale-`Track` panic cannot escape with the lock held. The locking protocol is documented on `keyedRow` / `recycleRowLocked`. Affected published versions: v1.3.3 through v1.4.9.
- **Regression tests (`rx/bugfix_keyedlist_pool_internal_test.go`, `rx/bugfix_keyedlist_pool_stress_test.go`):** a test that fails on the old code without the race detector (all four readers observed a recycled row: "observed {ID: N:0}, want {ID:a N:7}") plus a readers-vs-churn stress test. `KeyedList` benchmark allocs/op are identical before and after (owner's run: SingleUpdate 1, insert_remove_append 1, insert_remove_middle 1, move 0, move_with_index_watcher 2), ns/op within noise, and the 01-counter size delta is 0.
- **Timer-goroutine test races (`rx/async_test.go`, `rx/cover_async_test.go`, `rx/cover_edges_test.go`, `rx/unit_rx_async_timers_test.go`, `h/unit_h_elements_group_test.go`, `h/unit_h_events_native_test.go`, `testkit/conformance/solid_reactivity_test.go`, `web/storage/idb/collection_test.go`):** 16 test sites shared plain variables between the test goroutine and callbacks the framework runs on timer goroutines (Debouncer, Throttler, `rx.After`, Shortcut debounce, `DebounceBind`, Resource/Action hooks); they are now atomics, mutex-guarded, or handed over channels. Found by an AST-scanner sweep over 23 packages (76 candidate sites reviewed).
- **Docs (`h/events.go`, `h/bind_modifiers.go`):** the doc comments on `h.Debounce` and `h.DebounceBind` now state that on native builds the delayed callback runs on a timer goroutine.
- **Honesty note:** the race detector is not available on the development machine (windows/arm64), so these fixes were made by reasoning from the CI race reports and are confirmed only when CI's ubuntu `-race` job runs.

---

## v1.4.9 — Minimal Wasm Client Size Recovery (-111,970 B Raw) Under the CI Size Gate (`2026-12-18`)

- **Why:** the CI "Wasm Purity and Examples" size gate failed on v1.4.4: `examples/01-counter/client` was 4,453,379 B raw / 1,224,548 B gzip against budgets of 4,404,019 B (4.20 MiB) / 1,216,348 B (1.16 MiB). The fixes in v1.3.1-v1.4.1 added about 91.5 KB to the minimal client (largest: v1.3.15 +23.7 KB, v1.3.1 +22.7 KB, v1.3.8 +21.4 KB, v1.3.4 +9.9 KB) and the v1.4.7 fast-mount work another +40.5 KB.
- **Result (CI flags `-tags production -trimpath -ldflags="-s -w"`, local Go 1.27.3):** 4,467,134 B at v1.4.8 -> 4,355,164 B raw (-111,970 B) and 1,201,185 B gzip by the gate's measure; headroom +48,855 B raw / +15,163 B gzip locally. Toolchain caveat: CI builds this gate with Go 1.25.0, which produced a binary 26,708 B larger than Go 1.27.3 for the same v1.4.4 commit (4,453,379 vs 4,426,671), so the expected CI figure is about 4,381,900 B raw, roughly 22 KB under budget; the gzip gap between toolchains was not measured.
- **Optional features and init hooks decoupled (`app/`, `internal/pagelife/`, `internal/errcode/`, `internal/wasmel/`, `router/`, `i18n/`, `flags/`, `web/observers/`, `web/interop/`, `h/`, `fwerr/`):** unused ones are now dropped by the linker (-77 KB). The router gains `router/route_ext.go` for the optional route features.
- **strconv removed from the client path (`app/hydrate_scan.go`):** one `strconv.ParseUint` call in the hydration text-unescape path linked `*strconv.NumError` and its quoting machinery into every client; replaced by a small numeric-character-reference parser (-26.5 KB raw, -7.8 KB gzip).
- **router path normalisation (`router/matcher.go`):** no longer links the `path` package (-4.6 KB), with a zero-allocation fast path kept for a single trailing slash (`router/bugfix_clean_path_test.go`).
- **rx (`rx/signal.go`, `rx/runtime.go`):** the edge allocator `compNode.allocDep` is kept out of line so generic Signal shapes share it (-4.3 KB).
- **Verification:** the two hand-written replacements were differentially fuzzed against the standard library: `cleanAbsPath` vs `path.Clean` on slash-rooted input (19.6 M executions, no difference) and `parseEntityCodePoint` vs `strconv.ParseUint(s, base, 32)` under the caller's 1..0x10FFFF acceptance (4.3 M executions, no difference). `internal/errcode/unit_security_test.go` now counts unique catalog codes without the removed `byCode` map.
- **Not changed:** the v1.4.7 fast-mount code is untouched. Remaining known always-linked weight: about 40 KB of time formatting kept alive by `context.Context` plus the runtime Stringer check (pre-existing), and about 6 KB of unicode tables via `strings.ToLower` in `sanitize.URL`, left alone because an ASCII-only fold would change sanitiser semantics.

---

## v1.4.8 — web/intl js/wasm Raw JS Exception Fixes & Engine-Independent Wasm Tests (`2026-12-18`)

- **web/intl fix (`web/intl/intl_wasm.go`):** on js/wasm, `FormatRelativeTime` with a unit `Intl.RelativeTimeFormat` does not accept (for example `century`) panicked with a raw JavaScript `RangeError`; the unit is now validated against the Intl unit list and anything else uses the same pure-Go fallback the native build returns. `FormatNumber` (invalid locale, style or currency), `FormatDateTime` (invalid locale, hourCycle or timeZone) and `PluralRule` (invalid locale) had the same raw-exception panic and now recover and fall back to the native result.
- **Shared fallbacks (`web/intl/intl_fallback.go`, `web/intl/intl_native.go`):** the pure-Go fallbacks moved from `intl_native.go` to the portable `intl_fallback.go` so both builds share them. Cost: apps that import `web/intl` carry the fallback tables in their `.wasm`; apps that do not import it are unaffected.
- **Tests:** new `TestUnitInvalidIntlInputsNeverPanic` (14 cases, same expectations on native and js/wasm, `web/intl/unit_invalid_intl_test.go`, `web/intl/unit_wasm_intl_test.go`); `web/intl/cover_intl_test.go` no longer hard-codes strings from the JS engine's ICU/CLDR data (they differed between Node 22 in CI and newer Node) and on js/wasm compares against a direct `Intl` call and asserts engine-independent properties; `virtual/cover_virtual_test.go` `observeTarget_nil_safety` now expects nil on js/wasm for an unmounted `ElRef` (documented behaviour) and the ref itself on native.
- **Why:** these two packages failed the CI "Wasm Unit Tests" job on v1.4.4.

---

## v1.4.7 — Fast-Mount Perf: Static-Subtree Cache, Inlined Sole-For Rows, Group Row Owners, Direct Watcher Bridge (`2026-12-18`)

- **Performance (`app/dom_fast_wasm.go`, `app/dom_attrs_wasm.go`):** serialized HTML of side-effect-free `SafeTag` elements up to 1 KiB is cached across rows; a sole-child `h.For` is rendered inline into the parent's template HTML under one group owner with rollback to the eager path; row owners are disposed as one group on bulk clear; bridge watchers get a direct `domBridge` pointer; a dynamic class is applied on top of a static base class; short tags and `data-*` attributes skip per-tag work.
- **Security fixes kept intact in the merge:** static attribute values still go through `sanitizeAttrValue` by attribute kind (URL, srcset, SVG animation values; empty srcset omitted); blocked `on*`/`srcdoc` attributes and raw `style` are still dropped on the dynamic path.
- **Semantic bugs caught in the merge:** the short-tag shortcut skipped the 3-letter raw-text tag `xmp` (bound lowered to len<3, including the short `SafeTag` child shortcut in `serializeElement`); the `data-*` fast branch skipped duplicate-attribute shadowing (`attrShadowed` is now checked, so the last duplicate wins like SSR); and inline sole-`For` owners leaked when the `innerHTML` attempt aborted (`mountElementFast` now calls `disposeInlineForOwners` before falling back to `createElement`).
- **Tests:** `app/dom_fast_merge_wasm_test.go` adds js/wasm subtests pinning all of the above, including the release security fixes on the fast mount paths.
- **Benchmarks (`bench/vs-react/`):** the owner's harness changes (precomputed-signal benchmark rows, batched `flushOps`) and re-recorded results (`results-compare.json`, `results-fw.json`, `results-react.json`, `results-vanilla.json`) are included verbatim. No numbers are claimed here beyond what those committed results files contain.
- **Known size regression:** the `01-counter` client grows by about 40 KB with this change (measured +40,481 B stripped, non-production flags), and the CI size gate (`scripts/ci wasm-examples`) is over budget; a separate follow-up brings it back under budget.

---

## v1.4.6 — fuzzhydrate Guards Removed, Case-Fold Seeds Added (`2026-12-18`)

- **fuzzhydrate (`tests/integration/fuzzhydrate/boot_replay_fuzz_test.go`):** removed two obsolete `ToLower` length guards, because the testkit fragment parser no longer panics on inputs whose lowercase form changes byte length; proven by new seeds with U+0130, U+212A and U+023A, a table test, and two 20 s fuzz runs with no panic.
- **lists (`tests/integration/lists/derived_test.go`):** the two `time.Sleep` calls are documented as advancing `testing/synctest` fake time.

---

## v1.4.5 — Core Test Suites Landed, Bug Markers Un-Skipped, error-codes Sort Fix (`2026-12-18`)

- **Core suites:** 25 core unit, allocation, fuzz and integration test suites brought onto the release line (rx, h, css, sanitize, app SSR/server/runtime/wasm, wasm parity, alloc guards, SSR/hydration fuzz, render modes, router, i18n/head, lists, rpc+SSR), including `tests/integration/*` and 95 runnable godoc examples.
- **Bug markers:** 78 of the 89 BUG markers these suites carried are un-skipped and passing because the fixes landed in v1.3.1-v1.4.3; the remaining 11 stay skipped and are tagged with their tracking issue (`BUG(#9)` x1, `BUG(#13)` x2, `BUG(#14)` x8).
- **sanitize tests:** forbidden-container expectations rewritten as a table matching browser raw-text parsing.
- **Docs and test robustness:** `docs/error-codes.md` `FW-TW-INVALID-TOKEN` row moved to its sorted position; the scale-demo GC timing test retries so coarse clocks do not read 0 ms.
- **Changelog cleanup:** removed the `Unreleased` blocks from CHANGELOG.md and notes/DEVLOG.md; the `rx.Transition` semantics note is folded into the v1.3.2 entries. The DEVLOG skeleton items for the islands module path fix and line-ending pinning describe branches (`fix/islands-module-path`, `chore/gitattributes-lf`) that are not on this release line and were dropped.

---

## v1.4.4 — gofmt Fix in examples/11 Test (`2026-12-18`)

- **Formatting (`examples/11-fullstack-crud-app/app_test.go`):** gofmt-only indentation fix of three `settleBubble(env.Flush)` lines carried in from cc/example-14.

---

## v1.4.3 — Coverage Suites for rx/css/app/rpc/web/auth/validate Reconciled with Fixes; rpc and web/* Bug Fixes (`2026-12-18`)

- **Coverage suites:** new `cover_*_test.go` and security/failure-path tests raising coverage for rx, css, css/tw, app, testkit, rpc (88.7%), virtual, flags, auth, validate and six web packages, reconciled with the earlier fix internals and with helpers prefixed `cover`.
- **rpc (`rpc/live_query.go`, `rpc/form_server.go`, `rpc/upload.go`, `rpc/query_mutation.go`, `rpc/resilience.go`):** fixed live query cache ordering, upload filename sanitization, `Accept` `q=0` handling and duration overflow clamping.
- **web/push, web/workers (`web/push/sender_native.go`, `web/workers/workers.go`):** guard `Retry-After` and record-size integer bounds; normalize script URLs before scheme validation.
- **web/realtime, web/pwa, web/storage/idb/sync:** `BackoffDelay` and frame-decoder overflow guards and URL check normalization, presence tombstones/epochs and a FIFO trampoline in `BroadcastBus`, serialized `MutationQueue` persistence with a bounded decoder, and `SyncNow` protection of pushed deletes plus HLC tombstones in `SyncedList`.
- **Test hygiene:** the auto-handoff tests added in v1.3.8 are retained unchanged.

---

## v1.4.2 — Runnable Examples 01-14, Smoke Runner, Example 14 (Islands, Auto Mode, DerivedList) & Docs Scope Corrections (`2026-12-18`)

- **Examples (`examples/01..14`, `examples/smoke.mjs`):** examples 01-13 serve built Wasm assets with a CDP smoke test, example 06 refetches its feed, and `examples/smoke.mjs` rejects error/fallback outputs; new example 14 (islands, Auto mode, DerivedList) wires the Wasm loader, Auto bridge and a real Auto handler, mounts its cart island from the `WithOnMount` hook, and no longer needs workarounds.
- **Tests:** examples 08, 11 and 12 settle async work and notepad autosave on `testing/synctest` fake time instead of wall-clock polling.
- **Docs:** corrected feature descriptions to match the implementation (docs/honest-feature-scope: `rx.Transition` semantics, `h.Static` is not Qwik-style resumability, hot-patch scope), backfilled DEVLOG entries for v1.0.0 through v1.3.0, and covered examples 01-14 in the examples README.

---

## v1.4.1 — Hydration and testkit Attribute Parity with SSR and Client Mount (`2026-12-18`)

- **Hydrated dynamic attributes (`app/hydrate_wasm.go`, `app/dom_attrs_wasm.go`, `app/dom_fast_wasm.go`):** style, srcset, SVG animation and duplicate-attribute rules are now enforced on hydrated dynamic attributes; client SVG animation sanitising matches SSR byte for byte (an unsafe value becomes `about:blank` and the attribute is kept) and drop-before-shadow duplicate-name edge cases match SSR.
- **testkit (`testkit/dom.go`, `testkit/hydrate.go`):** the harness mount and hydrate paths apply the SSR attribute rules.
- **Tests:** `anim/bugfix_presence_style_test.go` (Presence wrapper `display:contents` through SSR), `app/bugfix_attrparity2_*_test.go`, `app/bugfix_hydrateattr_wasm_test.go`, `testkit/bugfix_hydrateattr_test.go`.

---

## v1.4.0 — app.WithBootCodec & (*App).BindI18n (Opt-In Boot-Data Reuse on Hydration) (`2026-12-18`)

- **Added `app.WithBootCodec(rx.Codec)` (`app/app.go`, `app/app_wasm.go`):** opt-in codec the client uses to decode route-loader results serialised into `__fw_boot`, so `router.Loaded` loaders are not re-run on hydration; a payload that fails to decode falls back to running the loader; no-op on the server.
- **Added `(*App).BindI18n(ctx, bootLocale)` (`app/app.go`):** binds the `WithI18n` locale and message bundle to a context exactly as the client does on mount; used by `testkit/hydrate.go`.
- **API snapshot and changelog:** `docs/api-v1-snapshot.json` lists both symbols; `docs/api-changelog.json` records them under 1.4.0.
- **Tests:** `app/bugfix_hydrateboot_wasm_test.go`, `testkit/bugfix_hydrateboot_test.go`.

---

## v1.3.16 — testkit Hydration Parity with the Real Client, plus Router/a11y/parallel/rpc/auth Fixes (`2026-12-18`)

- **testkit hydration parity (`testkit/hydrate.go`, `testkit/dom.go`, `testkit/env.go`):** the harness now matches the real client: boot codec, boot locale, keyed `For` reconciliation that keeps unchanged rows, duplicate keys, RawHTML cursor and case-insensitive fragment parsing; ErrorBoundary and control-flow subtrees commit atomically; `AssertNoLeaks` guards a nil `*Env` and triggers the goroutineleak GC.
- **router (`router/matcher.go`, `router/history_wasm.go`, `router/autosave_guard_wasm.go`):** `normalizePath` is idempotent on repeated trailing `/index.html`, `.` and `..` literal segments are rejected in `parsePattern`, headless forward history is truncated on push after back, and `defaultDirtyConfirm` checks `window.confirm` before `globalThis.confirm`.
- **rpc (`rpc/server_native.go`):** nil or zero-value `StreamWriter` and SSE sessions return `RPCInternal`, and `rpcPanicError` no longer unwraps a panicked `StatusError`.
- **a11y, virtual, parallel, auth:** `Slider.clamp` guards NaN/Inf, Stepper initial active index is -1 when all steps are disabled (`a11y/widgets_extra.go`), `computeTotalPages` avoids signed overflow (`virtual/table_kit.go`), `decodeValue` rejects trailing bytes after `wireTagUnit` (`parallel/parallel.go`), `CookieCodec.Decode` rejects non-base64url bytes (`auth/session_native.go`).
- **Docs:** `docs/error-codes.md` rows sorted (FW-ROUTER-* before FW-RPC-*).

---

## v1.3.15 — app Client DOM Path Hardening (srcset, Trusted Types Recovery, Shared __FW_TT__ Slot) (`2026-12-18`)

- **Client DOM attributes (`app/dom_attrs_wasm.go`, `app/dom_fast_wasm.go`):** srcset and SMIL animation values are sanitised and duplicate attributes de-duplicated on the client mount path.
- **Trusted Types (`app/trusted_types_wasm.go`, `app/boost.go`, `cmd/fw/internal/builder/builder.go`):** a Trusted Types `innerHTML` throw is recovered with the DOM fallback, and Go, `BoostScript` and the loader share one `window.__FW_TT__` policy slot.
- **Hot swap and events (`app/hotswap_wasm.go`, `app/events_wasm.go`):** fixed hot-swap teardown running twice and disposed-owner event ordering.
- **Tests:** `app/bugfix_appdom_wasm_test.go`.

---

## v1.3.14 — SSR-Resolved Resources Replayed via __fw_boot and data-fw-res (`2026-12-18`)

- **SSR resource boot replay (`app/ssr.go`, `app/stream.go`, `rx/boot_record_native.go`, `rx/boot_record_wasm.go`, `rx/async.go`, `rx/runtime.go`, `internal/rxinternal/rxinternal.go`):** keyed resources resolved during SSR are recorded per request and emitted in `__fw_boot` and as `data-fw-res` for streamed chunks; recording is a no-op on the client (`app/bugfix_bootres_test.go`).
- **Deterministic tests (`rx/solid_primitives_test.go`, `rx/transition_test.go`):** transition and microtask batching tests made deterministic.

---

## v1.3.13 — app SSR Raw Attribute and Raw-Text Hardening (`2026-12-18`)

- **SSR attribute hardening (`app/ssr.go`):** case-insensitive attribute de-duplication, the raw `style` attribute is dropped, SVG animation values are sanitised, and nested `script`/`style` inside raw-text elements are not rendered (`app/bugfix_ssr2_attrs_test.go`).

---

## v1.3.12 — rx Flush-Cycle Limit No Longer Trips on Concurrent Writers (`2026-12-18`)

- **False FW-RX-CYCLE (`rx/runtime.go`, `rx/signal.go`):** the flush-cycle limit no longer counts re-queues caused by other goroutines, so concurrent writers no longer trigger a false `FW-RX-CYCLE` panic; real cycles still panic (`rx/bugfix_rx3_cycle_test.go`).
- **Tests (`rx/bugfix_rx3_regress_test.go`):** regressions for ActionQueue uncomparable errors and nested Batch panic.

---

## v1.3.11 — css Font src Validation & BindProp Escape-Once Proofs (`2026-12-18`)

- **Font src (`css/validate.go`):** reject empty quoted `local()`, `format()` and `tech()` arguments in font `src` values (`css/bugfix_fontsrc_test.go`).
- **BindProp escaping proofs (`css/bugfix_security3_test.go`, `app/bugfix_security3_cssvar_test.go`):** tests proving hostile `css.BindProp` values are escaped exactly once on every consumer path in `<style>` output.
- **Formatting (`css/tw/parser.go`):** gofmt-only fix of string concatenation spacing.

---

## v1.3.10 — h Deferred-Block Mount Fallback & Control/Attr Fixes (`2026-12-18`)

- **Deferred blocks (`h/defer_wasm.go`):** deferred blocks now mount when `IntersectionObserver` or the idle scheduler throws, and the defer helpers return a non-nil cleanup after JS throw recovery.
- **Controls and attributes (`h/control.go`, `h/attrs.go`, `h/group.go`, `h/image.go`):** fixed `ForSlice` locking/atomicity, shortcut plus-key parsing, SVG animation values and image format validation.
- **Tests:** `h/bugfix_control_attrs_events_test.go`, `h/bugfix_internal_test.go`, `h/bugfix_defer_wasm_test.go`, `h/bugfix_h2_defer_fallback_wasm_test.go`.

---

## v1.3.9 — css/validate/sanitize Security Hardening (BindProp Double-Validation, Pattern Budget, Coded tw.Parse Errors) (`2026-12-18`)

- **css BindProp and selectors (`css/validate.go`, `css/style.go`, `css/global.go`):** `BindProp` values are validated once (fixing the double-validation panic); `Sink.AddVarRule` scopeID, `AttrSel` brackets and selector/query syntax are validated.
- **validate patterns (`validate/pattern.go`):** pattern size is bounded by a compile budget and depth limit.
- **tw.Parse (`css/tw/parser.go`, `internal/errcode/errcode.go`, `docs/error-codes.md`):** parse errors are now coded; added `FW-TW-INVALID-TOKEN` to the error-code catalog.
- **sanitize (`sanitize/sanitize.go`):** prevent srcset data-scheme splitting, unquoted-attribute slash truncation, and the raw-text self-closing bypass.
- **Tests:** `css/bugfix_security2_test.go`, `css/bugfix_selector_test.go`, `css/tw/bugfix_security2_test.go`, `sanitize/bugfix_security_test.go`, `validate/bugfix_security2_test.go` and fuzz tests.

---

## v1.3.8 — Auto-Mode Wasm Hand-Off & Island Hydration (`2026-12-18`)

- **Auto hand-off and islands (`app/app_wasm.go`, `app/island_wasm.go`, `app/island_native.go`, `app/hydrate_wasm.go`, `app/hydrate_scan.go`, `app/render_mode.go`, `testkit/hydrate.go`):** wired the `__FW_WASM_READY__` hand-off and static/island hydration boundaries, emit `data-fw-static` when Render resolves an unknown mode to static, prefer the loaded asset hash for the skew check, and emit island diagnostics.
- **Hot swap (`app/hotswap_wasm.go`, `cmd/fw/internal/builder/builder.go`):** defer `__FW_HOTSWAP__` until ready and guard pre-ready forms.
- **Trusted Types and islands:** share one Trusted Types cache slot, make `DiscoverIslands` skip raw-text bodies, and document that `Mount`/`MountIslands` block.
- **Tests:** `app/autohandoff_native_test.go`, `app/autohandoff_wasm_test.go`, `app/bugfix_autohandoff2_native_test.go`, `cmd/fw/internal/builder/loader_preready_test.go`, `testkit/autohandoff_hydrate_test.go`.

---

## v1.3.7 — app HTTP Server Hardening (COEP/CORP on Assets, Stream Error Status, CSR Shell Flags/i18n, Single Cache-Control) (`2026-12-18`)

- **Cross-origin isolation (`app/server_native.go`, `app/security.go`):** COEP/CORP headers on asset responses so Web Workers start under cross-origin isolation.
- **Error and cache handling (`app/server_native.go`, `app/response_guard_native.go`, `app/ssr_cache_native.go`):** SSR/stream errors now return status 500, and responses carry a single most-restrictive `Cache-Control`.
- **CSR shell:** flags and i18n are now included in the CSR shell.
- **HTTP hardening (`app/http_transport_native.go`, `app/maintenance_native.go`, `app/traffic_native.go`):** hardened HTTP negotiation, conditional requests, caches and payload decoding.
- **Tests:** `app/bugfix_server_test.go` and `app/bugfix_server2_test.go`.

---

## v1.3.6 — app SSR and Streaming Bug Fixes (`2026-12-18`)

- **SSR (`app/ssr.go`, `app/stream.go`):** guarded nil SSR receivers, propagated the Pass 1 `chunkErr`, and avoided UTF-8 corruption when injecting persisted state.
- **Tests:** `app/bugfix_ssr_test.go`.

---

## v1.3.5 — app Client Runtime Bug Fixes (Telemetry Scrubbing, Ingest Redaction, Reload Delay) (`2026-12-18`)

- **Telemetry (`app/telemetry_scrub.go`, `app/telemetry_native.go`):** fixed telemetry scrubbing, ingest redaction and histVec defects.
- **Update prompt (`app/update_prompt.go`):** fixed reload delay overflow.
- **Tests:** `app/bugfix_runtime_test.go` and `app/bugfix_runtime_fuzz_test.go`.

---

## v1.3.4 — Strict-CSP-Safe Style Bindings & False Build-Hash Remount Fix (`2026-12-18`)

- **Strict-CSP style bindings (`app/dom_fast_wasm.go`, `app/app_wasm.go`, `app/ssr.go`, `anim/presence.go`):** the initial `css.Bind*` mount is routed through CSSOM instead of inline style attributes, and a false build-hash remount is avoided.
- **virtual (`virtual/virtual.go`):** fixed-height `offsetForIndex` returns 0 on an empty list.
- **Tests:** `app/csp_style_native_test.go`, `app/dom_fast_csp_wasm_test.go`, `anim/presence_csp_test.go`, `virtual/empty_list_test.go` and `tests/browser/csp-virtual-list.test.mjs`.

---

## v1.3.3 — rx DerivedList Performance Fixes, Stall-Guard Benchmarks & keyed_list.go Split (`2026-12-18`)

- **DerivedList fixes (`rx/derived_list.go`):** preserve values on the DerivedList fallback rebuild and bound flush shifts; eliminate the FilterChange Wasm regression, speed up ClearFilter, and guard stale row handles.
- **Sorting (`rx/derived_sort.go`):** buffered index merge sort, pre-sized filter scratch, coalesced fallback flush, and an O(N+k log k) sorted flush merge with KeyedList row pooling.
- **Refactor:** split `rx/keyed_list.go` into core, `rx/keyed_list_rows.go`, `rx/keyed_list_bulk.go` and `rx/keyed_list_ops.go`.
- **Tests:** stall-guard benchmarks in `rx/derived_list_bench_test.go`, plus `rx/derived_list_merge_internal_test.go` and `rx/derived_list_regression_test.go`.

---

## v1.3.2 — rx Transition Lost-Update Fix (`2026-12-18`)

- **Transition lost update (`rx/transition.go`):** `rx.Transition` callbacks are now queued in FIFO batch order without dropping updates.
- **Tests (`rx/transition_test.go`, `rx/transition_synctest_test.go`, `rx/transition_bench_test.go`):** converted the remaining sleep-based Transition tests to `testing/synctest` and added a Transition benchmark.
- **Semantics:** every queued `rx.Transition` callback runs in order inside one `rx.Batch` on the next tick; only `rx.TransitionCancellable` supersedes earlier calls via `stale()`; transitions are not time-sliced (offload CPU-heavy work to `parallel` or `web/scheduler`).

---

## v1.3.1 — rx Signal Lost-Wakeup Race & Reactive Core Defect Fixes (`2026-12-18`)

- **Signal lost-wakeup race (`rx/signal.go`, `rx/runtime.go`, `rx/selector.go`):** eliminated the lost-wakeup race where a concurrent `Set` during a tracked `Signal.Get` subscription could be missed; covered by `rx/lost_wakeup_test.go` and the formal model test `formal/rxmodel/concurrent_subscribe_test.go`.
- **Memo, action, batch, controller and lens defects (`rx/signal.go`, `rx/runtime.go`, `rx/async.go`, `rx/async_memo.go`, `rx/autosave.go`, `rx/command_history.go`, `rx/controller.go`, `rx/history.go`, `rx/reconcile.go`, `rx/store.go`, `rx/timers.go`, `rx/lock_native.go`, `rx/lock_wasm.go`):** fixed memo panic/depth/cutoff/owner-context handling, action error and lock handling, batch, controller and lens defects; regression tests in `rx/defects_regression_test.go`.

---

## v1.3.0 — Scaling Store & Zero-Barrier Sort, Security Boundaries, Telemetry, Ergonomics & Agent Tooling (`2026-12-18`)

- **Security Hardening, Trusted Types & Caching Boundaries (`auth/`, `rpc/`, `app/`, `fwlog/`, `cmd/fw/`, commits `76d77cf`..`65651f4`):**
  - Routed legacy 1-arg `auth.AccountLockout.Check`/`RecordFailure` through a dedicated `"__no_ip__"` saturation bucket under `LockoutFallbackIP` (`SEC-13`, failing closed when `ipLimiter == nil`) and added `FW-VET-AUTH-LEGACY-LOCKOUT`.
  - Added structured `slog` security logging (`SEC-14`) in `rpc.WithLogger` and `auth.CookieConfig.Logger`/`LockoutConfig.Logger` with SHA-256 subject hashing.
  - Hardened symbol isolation and supply chain (`SEC-15`/`SEC-16`/`SEC-18`/`SEC-19`/`SEC-20`): stripped/refused `*.sym.json` and `*.wasm.map` from public web roots (`fw release` stores private symbols under `.fw/symbols/`), added zero-regex secret/URL redaction in `fwlog` and Wasm telemetry beacons, added the `fw audit` 7-check security CLI, added [docs/SECURITY_SCORECARD.md](../docs/SECURITY_SCORECARD.md) (`10/10` executable test) and [docs/THREAT_MODEL.md](../docs/THREAT_MODEL.md), and wired CI `govulncheck` plus `sbom.cdx.json`, `SHA256SUMS.txt`, and SLSA provenance attestation in `release.yml`.
  - Added singleton `"fw"` Trusted Types policy + opt-in `app.WithTrustedTypes()`, explicit user-scoped `app.CacheComponent` / `app.CacheHole` + `//fw:cache` static scanner, `app.WithProxy`, `app.ISRRegistry`, AES-256-GCM encrypted props for `h.ServerIsland`, static `//fw:server` Wasm import checks (`FW-VET-SERVER-ONLY-IN-WASM`), and compile-time `fw vet` A11y warnings.
- **Zero-Barrier Index Sort, Columnar Storage, Hydration Skip & Linker DCE (`rx/`, `column/`, `web/storage/idb/`, `h/`, `app/`, commits `9be3197`, `c7f44a9`, `f65d5ea`, `65651f4`):**
  - Replaced in-place struct sorting in `rx.NewDerivedListWithState` with reusable pointer-free `[]int` index sorting + double-buffered scratch rows (`BenchmarkDerivedList100kSortUnderGC`: `12.8 MB/op` -> `32 B/op`, `0% bulkBarrierPreWrite`, `76.5 ms/op`), and added zero-alloc `rx.Reconcile`/`ReconcileEqual` (`0 B/op`, `0 allocs/op` on `1,000` unchanged/reordered rows).
  - Added Tier-2 pointer-free Struct-of-Arrays `column/` store (`2.77x` less memory at `100k` rows, `0.82 ms` / `0 allocs/op` filter+sort), unified `idb.Collection[T]` over `idb.KeyedCollection[string, T]` (`-89.1 KiB` Wasm binary on 2-collection apps), and added `idbsync.NewSyncedList`, `parallel.DeriveList`, and `rx.NewCommandHistory` (default `1,000` entries).
  - Verified `rx.Memo` O(1) lazy dirty propagation (`55.6 ns/op`, `0 B/op`, `0 allocs/op` at depth `64`), added `h.Static` (`data-fw-static="1"`) so `hydrate_wasm.go` skips descending into static subtrees in O(1) (subtree hydration skip, not Qwik-style resumability), and trimmed `-56.97 KiB` raw / `-14.21 KiB` gzip from minimal Wasm apps via lazy `rx.Persist` DOM decoding and zero-`init()` `internal/wasmel` delegation.
- **Queued Transitions, App Ergonomics, Operations & CLI/MCP Tooling (`rx/`, `h/`, `validate/`, `rpc/`, `router/`, `app/`, `a11y/`, `i18n/`, `anim/`, `virtual/`, `content/`, `fwerr/`, `fwlog/`, `cmd/fw/`, commits `76d77cf`..`fd8a133`):**
  - Added `rx.Transition` / `TransitionCancellable` / `IsPending` (a newer transition supersedes an earlier queued one, while the executing callback runs synchronously in a single `rx.Batch` rather than time-sliced), `rx.Deferred`, `rx.Optimistic`, `rx.UseResource`, `rx.NewAsyncMemo` + `SuspenseBoundary`, `rx.BatchMicrotask`, `rx.Persist`, and `rx.Controller`.
  - Shipped `validate.NewTypedForm` + `h.BindField`, `rpc.UseQuery`/`UseMutation`/`UseLiveQuery`/frame batching/`rpc.Revalidate`/`DefineForm`, `router.WithKeepAliveCache`/intercepting modal routes/route slots, `app.Render` (`ModeAuto`)/`Enhance`/`BoostScript`/`After`, `a11y` overlay positioning + 6 new headless widgets + modal `inert`/scroll-lock, full RTL + ICU `Select`/`Ordinal` in `i18n`, `anim` presets, `virtual.List` variable heights + `TableSort`/`Paginator`, zero-dep `content/`, open-tab rolling-deploy version-skew handling (`HTTP 426` + `app.EnableUpdatePrompt`), zero-dep `app.WithTelemetry` + server auto-symbolication, `fwerr` (`48` cataloged `FW-*` codes), and opt-in `fwlog`.
  - Added `cmd/fw` commands and tooling (`new crud`, `add`, `gen-routes`, `extract-i18n`, `update`, `build --islands`, `build --element`, `release --dual-simd`, `export --ppr`, `dev --prod-parity`, `deploy`, `audit`, `soak`, `vet --perf`), in-place hot-patching in `cmd/fw/internal/devserver/hot_patch.go` for string literals in `h.T`/`h.Text`/`css.Token`/`css.Var`/`tw.Class` and `:root` CSS custom properties (other Go changes fall back to a Wasm rebuild), experimental `//fw:lazy` chunk scanner/manifest/loader builder-library code in `cmd/fw/internal/builder` (not wired into `fw build`), content-addressed `.fw/link-cache/`, opt-in Go 1.27+ `-tags fwexp` APIs (`a027edd`), live MCP inspection/profiling tools + 5 adoption skills (`skills/*/SKILL.md`), and refreshed Linux CI benchmarks (`fd8a133`).

---

## v1.2.1 — Event-Loop Deadlock Guard, Lockout DoS Fix, 96.7 ms Hydration & 3-Run Benchmark Spread (`2026-12-18`)

- **Production Event-Loop Deadlock Guard (`PLT-17`, commit `bad0fb9`):**
  - Added always-on `internal/jsutil` event-dispatch tracking wired into `app/events_wasm.go` and guarded every Promise/async wait across all `12` `web/*` Wasm adapters (`device`, `fs_picker`, `idb`, `storage`, `quota`, `push`, `media`, `locks`, `crypto`, `cache`, `pwa`, `scheduler`, `interop`) so synchronous calls inside DOM event handlers return an actionable Go error instead of deadlocking the Go Wasm runtime; expanded `fw vet` (`FW-VET-BLOCKING-HANDLER`).
- **Security & Fuzz CI Hardening (`SEC-12`, `SEC-1`, commit `8dfef82`):**
  - Added `LockoutFullTablePolicy` (`LockoutFallbackIP` default, `LockoutFailOpen`, `LockoutFailClosed`) and IP/request-aware `CheckIP`/`RecordFailureIP`/`CheckRequest`/`RecordFailureRequest` (with IPv6 `/64` grouping) in `auth.AccountLockout`, preventing `10,000`-entry floods from locking out untried users while keeping actively locked accounts unevictable (`SEC-6`).
  - Added deterministic W3C WebAuthn Level 2 / RFC 8152 COSE ES256/RS256 test vectors, fixed a quoted-attribute false positive in `sanitize/sanitize_fuzz_test.go`, lifted `./router` AST mutation coverage to `100.0%`, and updated `govulncheck` CI to `go-version: "stable"`.
- **Wasm Binary Size, Hydration & 3-Run Spread Gating (`PERF-8`, `PERF-12`, `PERF-18`, `PERF-19`, `PERF-20`, `A11Y-8`, commits `3c3bb81`..`f2be625`):**
  - Decoupled `a11y`, `i18n`, and `flags` from minimal apps via unexported hooks and deduplicated `app/hydrate_wasm.go` / `app/hydrate_scan.go`, trimming `examples/01-counter` by `-150 KiB` raw / `-40 KiB` gzip (`4.05 MiB` raw / `1.12 MiB` gzip; CI ceiling tightened to `4.20 MiB / 1.16 MiB`) and cutting `1,000`-row SSR hydration to `96.7 ms` p50 (`7.07x` faster than `v1.1`).
  - Added Wasm `runtime.ReadMemStats` GC pause telemetry to `bench/e2e/soak.mjs`, integrated `axe-core@4.14.1` across all `5` E2E routes in Chromium, Firefox, and WebKit (`0` WCAG 2.1 A/AA violations, `0` CSP violations), and wired 3-run median + spread gating into `bench-vs-react.yml` and `scripts/ci bench-gate`.
  - **Official 3-Run Linux x86_64 `-tags production` Benchmark (`b40a574`, `23/23` DOM parity, `0` sanity warnings, `4,458,333` B):** **`2.39x`** overall GeoMean vs. fair `React.memo` React 19.2.4 (`21/23` faster-or-tied, `14/23 >= 2x`), **`3.37x`** updates GeoMean (`16/16` faster), **`1.49x`** Mount Subset vs. Vanilla JS (`3`-run spread `1.478..1.537`, `IQR 0.029`, `relSpread 3.89%`), and **`1.09x`** faster than React 19.2.4 on mount.
- **Formal Async Model & Tier-2 Polish (`TST-3`, `API-10/11`, `DOC-3/9`, `REL-2`, commits `27523fe`, `11be254`):**
  - Added `formal/rxmodel/RxAsync.tla` + `RxAsync.cfg` + `rxasync_test.go` (`95,990` exhaustive BFS states + `2,600+` `testing/synctest` differential traces for `rx.Resource` and `rx.Action`), renamed Tier-2 `web/storage/idb/sync` package declaration to `package idbsync` (import path unchanged), deprecated `app.OnBeforeUnload` (`0` Tier-1 API additions), added runnable `web/push`/`web/vitals` godoc examples, and enforced `llms.txt` vs `VERSION` sync in `scripts/ci hygiene`.

---

## v1.2.0 — Mount Gate Met (`1.38x` Vanilla), 4.64x Faster Hydration, Security Wave & 99 DOM Events (`2026-12-18`)

- **Security Hardening Wave (`SEC-2`, `SEC-5`..`SEC-11`, commit `9529bd5`):**
  - Hardened `rpc.ServerCache` to bypass caching by default on requests carrying `Cookie` or `Authorization` headers unless explicitly configured with a user-scoped `KeyFunc` and `AllowAuthenticated: true`.
  - Partitioned `auth.AccountLockout` so actively locked entries are never evicted when full (failing closed on saturation), upgraded `auth.CookieCodec` to AES-256-GCM (`v2.` wire format, `.Strict()` base64 decoding, `WithSessionStore`/`Revoke`/`Logout`), and added pure-Go server-side WebAuthn Level 2 verification (`ParseAuthenticatorData`, `VerifyRegistration`, `VerifyAssertion`).
  - Added per-hit CSP nonce rotation in `app.RouteCache` / `app.MicroCache`, unified `internal/ratelimit` with IPv6 `/64` grouping and `TrustedProxyKeyFunc`, added upload content sniffing (`http.DetectContentType`) + `rpc.SanitizeFilename`, and wired `bench/e2e/mxss-diff.mjs` (`101`-payload Chromium mXSS check) into `.github/workflows/security-and-fuzz.yml`.
- **Mount / First-Paint Gate Met & 4.64x Faster SSR Hydration (`PERF-1`, `PERF-8`, `PERF-13`, `PERF-18`, `PERF-19`, commits `ef1c35b`, `8a36844`):**
  - Added reusable `htmlBuf` pooling, contiguous slab-allocated reactive watchers, concrete `view.Node` fast paths, and zero-boxing `reconcileFor` batch appends in `app/dom_fast_wasm.go` and `rx/keyed_list.go`.
  - **Official Linux x86_64 `-tags production` Benchmark (`d28d50d`, `23/23` DOM parity, `0` sanity warnings):** **`1.383x`** Mount Subset GeoMean vs. Vanilla JS (`6/7` within `1.50x`, meeting the `<= 1.50x` gate — down from `3.999x` in `v1.0.0` and `1.656x` in `v1.1.0`) and **`1.02x`** faster than React 19.2.4 (`5/7` faster-or-tied); **`2.20x`** overall GeoMean vs. React 19.2.4 (`21/23` faster-or-tied, `12/23 >= 2x`, **`1.38x`** vs. Vanilla); **`3.24x`** updates GeoMean (`16/16` faster; `krause-swap-rows` `12.97x`, `deep-update` `11.00x`, `enterprise-subtree-update` `6.00x`).
  - Added O(1) static subtree skipping (`isStaticSubtree`) and HTML-scanned batch `For` hydration (`tryHydrateForBatch`) in `app/hydrate_wasm.go` + `app/hydrate_scan.go`, cutting `1,000`-row JS crossings from `~91,000` to `~38`: `100` SSR rows `107.0 ms -> 40.3 ms` (`2.66x`), `1,000` SSR rows `684.0 ms -> 147.3 ms` (`4.64x`), and 4x-CPU/Slow-4G mobile hydration `847.3 ms -> 272.3 ms` (`3.11x`) with `0.0000` CLS.
  - Trimmed Wasm binary bloat across `app`, `css`, `router`, and `web/storage/idb/sync`, expanded `wasm-deps` to `41` packages, added hard `01-counter` production size ceilings, added `bench/vs-react/multi-run.mjs`, and wired weekly cross-browser benchmarks (`.github/workflows/bench-cross-browser.yml`).
- **99 Typed DOM Events, Browser Platform Packages & Tooling (`commits f739186`, `b37e68f`, `d28d50d`):**
  - Expanded `h` to `99` typed DOM event helpers (`RightClick`, `DblClick`, `OnMiddleClick`/`OnAuxClick`, `OnContextMenu`, mouse/pointer/wheel/focus/media events, `MouseEvent` coordinates, and `focus`/`blur` vs `focusin`/`focusout` separation), plus `a11y.Menu` outside-click dismissal and `12/12` WCAG 2.1 A/AA E2E checks across Chromium, Firefox, and WebKit.
  - Added `web/media`, `web/push` (RFC 8291/8292), `web/vitals`, `web/scheduler`, `web/locks`, `web/intl` `Collator`/`ListFormat`/`Segmenter`, rich `web/device` notifications/badges/geolocation/clipboard images/pointer lock, and `examples/13-js-widget-wrappers`.
  - Enabled pre-Wasm streaming swapper by default when CSP nonces are configured (`SSR-3`), added `fw fix` bare-string codemod, fixed the `RxInbox.tla` sentinel record, and added `--enforce-semver-patch` in `scripts/ci apidiff`.

---

## v1.1.0 — 59% Mount Overhead Cut, Local-First & Auth Ecosystem, Adversarial Hardening (`2026-12-18`)

- **Runtime & DOM Mount Optimization (`rx/`, `app/`, commits `25eac99`, `3b59e8d`, `ec38bc7`, `5026ab3`):**
  - Added bounded `compNode` free-list recycling (`compSlabSize = 256`), O(1) monotonic FIFO fast-path in `compHeap`, fast-pathed `OwnerFromContext`, pointer-first struct packing, non-generic `notifySingleSub`, zero-alloc `(*keyedRowIndex)` snapshots, double-buffered reusable `domBridge` byte buffers, batched multi-row removals, and pure-filter LIS skipping.
  - **Official Linux x86_64 `-tags production` Benchmark (`ec38bc7`, `23/23` DOM parity, `0` sanity warnings):** **`2.31x`** overall GeoMean vs. fair `React.memo` React 19.2.4 (`20/23` faster-or-tied, `13/23 >= 2x`, **`1.41x`** vs. Vanilla); **`3.43x`** updates GeoMean (`16/16` faster; `krause-swap-rows` `14.28x`, `deep-update` `9.00x`, `enterprise-subtree-update` `8.00x`, `core-filter` `4.20x`, `krause-clear-1k` `3.35x`); Mount Subset improved from `3.999x` Vanilla (`0.464x` vs. React) in `v1.0.0` to **`1.66x`** Vanilla (**`0.99x`** vs. React), cutting `59%` of mount overhead (`krause-create-1k` `53.4 ms`, `krause-replace-1k` `45.9 ms` vs. `47.5 ms` React).
- **Local-First, Auth, A11y & Companion Ecosystem (`commits 0e8bf53`, `fd65341`, `7078fc9`, `25eac99`):**
  - Added `interop.SafeGet`/`SafeSet` via `Reflect.get` so throwing storage getters in sandboxed/privacy contexts degrade cleanly, plus `rx.Store` with lenses (`rx.Field`, `rx.KeyedField`), `rx.History`, `rx.AutoSave`, `rx.AfterCommit`, `h.Shortcut`, and single-`h.Item` composition across `a11y` widgets (`Menubar`, `Listbox`, `Toolbar`, `Accordion`, `ToastManager`, `ContextMenu`, `SortableList`, `DatePicker`).
  - Added `css.Background`/`FontFamily`/`Tokens`, `css/tw` arbitrary values/`aria-*`/gradients, `router.TypedRoute` + `PrefetchOnIntent`, `app.Island` partial hydration, `app.RouteCache`/`MicroCache`/`ConcurrencyGate`/`HTTPRateLimiter`, zero-dep `auth/` (cookie sessions, `AccountLockout`, WebAuthn passkeys), RPC resilience (rate limiting, load shedding, circuit breaker, batching, server cache), `idb.Collection` + `web/storage/idb/sync.Collection`, `web/realtime` `TypedChannel`/`LeaderElection`/`Presence`/`TabBus`, `db/`, `sim/`, `replay.FlightRecorder`, `testkit.MultiTab`, `editors/vscode/`, `examples/12-notepad-journal`, and guides `15`–`18`.
- **Adversarial Hardening & Release Gates (`commits 25eac99`..`5026ab3`):**
  - Resolved all verified findings from `6` independent adversarial code reviews across core packages, `web/*`, `cmd/fw`, and `examples/12-notepad-journal`, including a real self-closing non-void tag idempotency bug in `sanitize/sanitize.go` caught by the new `101`-payload differential Chromium mXSS harness (`bench/e2e/mxss-diff.mjs`).
  - Expanded Tier-1 `apidiff` to `11` packages (`1,586` symbols), added `formal/rxmodel/RxInbox.tla`, `verify-bench-commit`, CycloneDX SBOM + SLSA provenance in `release.yml`, and [SUPPORT.md](../SUPPORT.md), [docs/API_DESIGN_POLICY.md](../docs/API_DESIGN_POLICY.md), and [docs/COMPONENTS.md](../docs/COMPONENTS.md).

---

## v1.0.0 — Frozen Tier-1 Core, Formal Reactivity Model, XSS Safety Proof & Cross-Browser E2E (`2026-12-18`)

- **Frozen Tier-1 API Surface & Formal Verification (`commit 45adf02`):**
  - Froze Tier-1 exported APIs (`rx`, `h`, `css`, `router`, `app`, plus `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`) backed by automated AST signature diffing (`scripts/ci apidiff`), [docs/v1-scope.md](../docs/v1-scope.md), and [COMPATIBILITY.md](../COMPATIBILITY.md).
  - Added the TLA+ reactivity scheduler specification (`formal/rxmodel/RxScheduler.tla` / `RxScheduler.cfg`), pure-Go reference interpreter, and `298k+`-execution differential fuzzer (`FuzzRxAgainstFormalModel`) verifying glitch-freedom, topological order, early cutoff, and LIFO disposal against `rx`.
  - Published [docs/XSS_SAFETY_PROOF.md](../docs/XSS_SAFETY_PROOF.md) backed by `TestXSSSinksClosedByConstruction` and `FuzzAllXSSSinks` (`235k+` multi-sink fuzz executions), plus machine-checked [docs/CLAIMS_LEDGER.md](../docs/CLAIMS_LEDGER.md) (`scripts/ci claims-check`).
- **v1.0 Feature Additions (`a11y/`, `h/`, `css/tw/`, `web/interop/`, `router/`, `replay/`, `bench/agent-bench/`):**
  - Shipped headless WAI-ARIA `Dialog`, `Menu`, `Combobox`, `Tabs`, and `Tooltip`; expanded `h` to `46` typed DOM event helpers; added zero-dependency `css/tw` Tailwind-compatible utilities on the 7-layer `@layer` cascade; added Strict-CSP `web/interop` script loader and `Widget` bridge; added `router.LazyBinary` route splitting and state handoff; added deterministic `replay/` (`.fwreplay.json` + Go regression test generation); and added the 10-task `bench/agent-bench/` LLM writability benchmark (`10/10` reference verification, `0` CSP violations, `0` leaks).
- **Hydration, Keystroke & SSR Baselines, Cross-Browser CI & Governance:**
  - Measured real-Chromium `oninput` keystroke latency (`0.300 ms` p50 / `1.200 ms` p95), `100`/`1,000`-row hydration timings with DOM identity preservation, and native SSR throughput (`94.0 MB/s` 100-row SSR, `644.3 MB/s` `EscapeBootJSON`).
  - Wired Chromium, Firefox, and WebKit `11/11` Playwright E2E checks in `.github/workflows/ci.yml`, `5,000`-iteration randomized leak soak (`scripts/ci soak`), AST mutation testing (`scripts/ci mutate`, `92.9%` kill score on `sanitize/`), and mount regression gating (`scripts/ci bench-gate`); reconciled `spec.md` to `v1.0.0`, consolidated user guides into `docs/` and engineering logs into `notes/`, and added [CONTRIBUTING.md](../CONTRIBUTING.md), [CODE_OF_CONDUCT.md](../CODE_OF_CONDUCT.md), and `.github/CODEOWNERS`.

---

## v0.2.2 — V8 Flamegraph Mount Recovery, Pure-Go `sanitize/`, CI SIMD Gate, Honest Wasm GC Telemetry & UI Polish (`2026-12-18`)

- **Mount Regression Bisect & V8 Flamegraph Recovery (`app/`, `rx/`, `h/`):**
  - Captured live V8 CDP CPU flamegraphs of `krause-create-1k` and ran back-to-back apples-to-apples runs against `v0.1.0` (`b98b59a`). Isolated five concrete hot-path regressions introduced in `v0.2.0`: (1) `(*serializeState).writeCloseTag` accounted for **15.6%** of total CPU samples across 8,000 elements/mount; (2) `rxinternal.WatchWithOwner` (`any`-boxing + `call_indirect`) consumed **2.3%** (2× `watchWithOwner` itself); (3) unifying `domBridge` and fallback closures added a GC-scanned `js.Value` + `*serializeState` to 2,000 live closures/mount; (4) calling `simdfast.FindHTMLEscape*` unconditionally on `<16`-byte strings added ~12,000 cross-package Wasm calls per mount; (5) dead `rxinternal.Runner` added 16 B/compNode and `h.BindAttr("class")` / `h.Aria(...)` hit `sanitize.IsURLAttr` and heap-allocated `"aria-*"` strings per row.
  - Restored inline close-tag writes, direct `rx.WatchSync(ctx, ...)` calls, lean `domBridge` closures, `<16`-byte inline scalar fast paths before SIMD (`>=16`-byte strings retain full SIMD), removed dead `Runner` plumbing, and added `h.BindAttr("class")` + common `h.Aria(...)` literal fast paths.
  - Back-to-back vs. `v0.1.0` (`b98b59a`), `v0.2.2` now beats `v0.1.0` across all 7 mount/first-paint scenarios by **13–40%**. In the full single-session 23-scenario Chromium suite (`2026-12-18T06:07:38Z`, standard default build `GOEXPERIMENT=nojsonv2`, `fwWasmSha256: cf16fa4f84ab`, **23/23 DOM parity**): `krause-replace-1k` dropped **-32.7%** (`174.1 -> 117.2 ms`), `krause-create-1k` dropped **-18.6%** (`159.5 -> 129.8 ms`), `core-list-render` dropped **-51.5%** (`22.7 -> 11.0 ms`), `Mount` GeoMean improved `0.34× -> 0.54×` React (`4.77× -> 3.00×` Vanilla), and overall GeoMean improved `1.18× -> 1.28×` React (`3.18× -> 2.78×` Vanilla), with `krause-swap-rows` at **12.31×** React.
- **Security Auditability & Real CI SIMD Enforcement (`sanitize/`, `scripts/ci/`, `.github/workflows/ci.yml`, `cmd/fw/`):**
  - Removed `internal/simdfast` from `sanitize/sanitize.go` so URL sanitization stays single-implementation, zero-`unsafe`, pure Go.
  - Added `go run ./scripts/ci simd-test` and a dedicated `simd-differential` GitHub Actions job (Go `1.27.x` + Node `22`) testing host-arch `GOEXPERIMENT=simd`, `linux/amd64` + `linux/arm64` + `js/wasm` cross-builds, real Node Wasm `simd128` execution via `tools/gowasmexec`, and Wasm dependency purity; added opt-in `--simd` / `build.simd` / `FW_BUILD_SIMD` support to `cmd/fw`.
- **Honest Single-Threaded Wasm GC Telemetry (`scale-demo/`):**
  - Replaced the misleading `"GC Pause: 0.00 ms"` readout (STW `PauseNs` misses single-threaded Wasm mark-assist main-thread stalls) with `Max Frame (ms)`, `Drops (>20ms)`, live `GC CPU %`, and measured `Last GC Wall (ms)` around `runtime.GC()` and GC cycles, plus an explicit explanation in the Memory & GC Lab.
- **UI & Docs Polish (`site/`, `docs/scale/chart_widget.js`, `llms.txt`):**
  - Dynamic `max(1, pool.WorkerCount())` rows in Demo 10's worker table (no hardcoded 4 rows on 1-worker VMs), responsive 2-line header stacking in `docs/scale/chart_widget.js` to eliminate title/stats text overlap, and closed all 3 `llms.txt` gaps (`h.For` callback signature, server-only `rpc.Middleware`/`WithMiddleware` + single-return `rx.Resource.Get(t)`, and `h.BindText(i18n.BindT(ctx, "key"))`).

---

## v0.2.1 — Full Benchmark Suite Refresh & GitHub Pages Sync (`2026-12-18`)

- Re-ran the full single-session 23-scenario Playwright Chromium suite (`node bench/vs-react/run.mjs --target=all`, `2026-12-18T05:31:10Z`, commit `4168d0a`, `fwWasmSha256: 42e151d024b9`, `4,212,714` bytes, `GOEXPERIMENT=nojsonv2,simd`): **23/23 DOM parity**, **`1.18×`** overall GeoMean vs. React 19.2.4 (**`15/23`** faster-or-tied, **`8/23`** `>= 2×`), **`2.02×`** updates GeoMean (`krause-swap-rows` `6.62×`, `deep-refresh` `5.00×`, `deep-update` `4.71×`, `krause-clear-1k` `3.21×`, `core-filter` `2.47×`, `enterprise-subtree-update` `2.31×`), and **`0.34×`** vs. React / **`4.77×`** vs. Vanilla on the 7 mount scenarios.
- Re-ran native `internal/simdfast` ARM64 NEON (`GOEXPERIMENT=simd`, `0 allocs/op`) vs. scalar benchmarks (`FindCSSUnsafeByte` **24.27×**, `CountMatchingUint8` **14.18×**, `FindURLSpecialByte` **12.15×**, `FindHTMLEscapeText` **11.78×**, `FindHTMLEscapeAttr` **9.81×**, `SumUint32` **2.62×**) plus core `rx` and example microbenchmarks.
- Synchronized `README.md`, `documentation/08-examples-and-benchmarks.md`, `site/bench_data.go`, and `site/pages.go` (replacing stale hardcoded `v0.1.0` strings on the Benchmarks page and adding the ARM64 NEON SIMD matrix), and rebuilt `docs/app.wasm` + `docs/scale/scale.wasm`.

---

## v0.2.0 — Canonical API Refinement, Real Static-Host Web Workers, Scaling Workbench, Chrome DevTools Hooks & SIMD (`2026-12-18`)

### API Refinement (One Canonical Name Per Concept)
- Eliminated duplicate aliases across `rx` (`New`, `NewEqual`, `NewKey`, `WithKey`, `Untracked()`, `WatchSync` vs `Effect`, `KeyedList.All`/`GetKey`/`SetAll`), `h` (`T`, `Click`, `Submit`, `On`), `router` (`router.From(ctx)`, trailing `/index.html` normalization), `rpc` (`rpc.WithMiddleware`, `ActionDef.Bind`), and `app` (unified `app.Mount(selector, root, opts...)` with zero `internal/view` leak, `app.WithRouter`, `app.WithOnMount`).
- Moved internal framework plumbing (`NewChildOwners`, `WatchWithOwner`, `SetAfterFlush`, `BeginMount`, `EndMount`, `DeferEffects`, `SetBootData`, `BootData`) into `internal/rxinternal`.
- Added `FW-VET-EFFECT-SSR` to `fw vet` and `FW-PARALLEL-FALLBACK` to `internal/errcode` + `parallel.Pool` (`WorkerCount()`, `UsingWebWorkers()`, `FallbackReason()`).
- Made SemVer-per-commit mandatory in `AGENTS.md` §6.

### Chrome DevTools Wasm Integration (`-tags fwdev`, 0 bytes in default/prod)
- Implemented Performance Panel Extensibility API (`console.timeStamp` + `performance.measure`/`performance.mark` under `trackGroup: "GoWebFrameWerks"` across `Reactivity`, `DOM`, `Router`, `RPC`, `Workers`, `Go GC`), 250ms Go GC & Wasm linear memory observer, Strict-CSP-safe JsonML `window.devtoolsFormatters`, JS `WeakMap`-backed `__FW_DEVTOOLS__.inspect($0)`, CSSOM `.highlight(el)`, and `.traceUpdates(true)` DOM flash overlays.

### Real Web Workers on Static Hosting & Standalone Scaling Workbench (`/docs/scale/`)
- Upgraded `docs/index.html`, `docs/scale/index.html`, and `cmd/fw` `LoaderJS()` to compile `.wasm` once via `WebAssembly.compileStreaming` and spawn real same-binary Web Workers via `window.__FW_LOADER__.spawnWorker()` without requiring `COOP`/`COEP` (which remains required only for `SharedRing`).
- Built standalone `scale-demo/` -> `docs/scale/scale.wasm` (`5.38 MiB` raw / `1.40 MiB` gzip) demonstrating multi-binary area splitting, 100k off-thread worker SoA queries, `virtual.List`, 1-vs-N worker speedup, live `runtime.ReadMemStats` + `WebAssembly.Memory` high-water-mark HUD, and Strict-CSP JS Canvas widget interop (`docs/scale/chart_widget.js`).
- Replaced `crypto/sha256` with pure-Go FIPS 180-4 SHA-256 in `site/` and built `docs/app.wasm` with `GOEXPERIMENT=nojsonv2,simd`, dropping `docs/app.wasm` from `10.13 MB` down to `~8.7 MiB` raw (`~2.19 MiB` gzip).
- Added [documentation/09-scaling-and-js-interop.md](../docs/09-scaling-and-js-interop.md).

### Real Bugs Caught & Fixed During `v0.2.0` Profiling
1. **Permanent `MutationObserver({ subtree: true })` on CSR/Completed Pages (`app/hydrate_wasm.go`):** Removing `app.MountNode` revealed `startStreamObserver` kept a `MutationObserver` on `document.body` with `subtree: true` forever even on CSR apps. Fixed to skip attaching when `readyState != "loading"` and no `[data-fw-suspense]` placeholders exist, observe `body` with `subtree: false`, and auto-disconnect on completion.
2. **`compSlab` Pointer Retention in `rx/signal.go`:** `compNode.finishDispose()` cleared `runFn`/`runner` but left `owner`/`rt`/`memo`/`inlineTrack` non-nil, allowing a single long-lived node in a 64-item `compSlab` to pin an entire 1,000-element `Owner` slab in GC. Clearing all 4 pointers in `finishDispose()` cut cold `krause-create-1k` by `-51 ms` and P95 by `-150 ms`.

### Go 1.27+ `simd/archsimd` Optimization (`internal/simdfast`) & Fresh Chromium Benchmarks
- Built zero-`fmt`/zero-`reflect` hardware SIMD kernels (`internal/simdfast`: `[math/bits simd/archsimd unsafe]`) for **ARM64 NEON**, **Wasm `simd128`**, and **AMD64 AVX2** with pure-Go Go 1.25+ scalar fallback, wired into `app`, `css`, `sanitize`, and `scale-demo`.
- **ARM64 NEON vs. Scalar (`go1.27.3 windows/arm64`, `0 B/op`, `0 allocs/op`):** `FindCSSUnsafeByte` **25.18×** (`34.6 GB/s`), `CountMatchingUint8` **14.75×** (`37.8 GB/s`), `FindHTMLEscapeText` **12.80×** (`31.6 GB/s`), `FindURLSpecialByte` **12.21×** (`27.4 GB/s`), `FindHTMLEscapeAttr` **9.73×** (`26.2 GB/s`), `SumUint32` **2.73×** (`36.3 GB/s`).
- **Real Chromium `v0.2.0` (`GOEXPERIMENT=nojsonv2,simd`, 3 warmups + 15 iters, 23/23 DOM parity, 0 `SANITY_WARN`):**
  - Overall: **`1.48×`** GeoMean vs. React 19.2.4 (`14/23` faster-or-tied, `7/23` `>= 2×`), **`2.60×`** GeoMean vs. Vanilla JS.
  - Updates subset (16): **`2.15×`** GeoMean vs. React 19.2.4 (`krause-swap-rows` **`3.2 ms` = `14.09×` React / `0.94×` Vanilla**, `krause-clear-1k` **`4.3 ms` = `3.21×`**, `krause-remove-row` **`3.4 ms` = `2.56×`**, `krause-select-row` **`13.2 ms` = `1.85×` / `0.99×` Vanilla**, `deep-update` **`0.6 ms` = `4.17×`**).
  - Mount subset (7): **`0.63×`** GeoMean vs. React 19.2.4 / **`2.95×`** GeoMean vs. Vanilla JS (`deep-render` `6.8 ms` / `0.90×` React, `core-append` `5.6 ms` / `0.88×` React, `content-render` `9.0 ms` / `0.86×` React, `core-list-render` `10.5 ms`, `krause-create-1k` `106.3 ms`).

---

## v0.1.0 — Initial Implementation & Architecture Bring-Up (2026-12-17)

### Foundation & Tooling Milestones
- **Project-Wide Engineering Baseline ([AGENTS.md](../AGENTS.md)):** Locked in the Google Go Style Guide (`guide`, `decisions`, `best-practices`), strict SemVer 2.0.0 rules starting at `0.1.0`, zero-`reflect` / zero-external-dep root module discipline, and our ≥ 2× React 19.2.4 performance mandate across every subagent.
- **Zero-Dependency Wave 0 Foundation Verified (`internal/errcode`, `internal/devhook`, `internal/view`, `sanitize`):**
  - 100% statement coverage on `internal/errcode`, `internal/devhook` (both `!fwdev` and `-tags fwdev`, including `SignalRegistry` JSON snapshot/restore with per-cell schema fingerprint wedge-prevention), and `internal/view`.
  - 97.9% statement coverage on `sanitize`.
  - AST CI ratchets (`TestNoNewUncodedPanics`, `TestNoNewUncodedErrors`) active in `internal/errcode`.
- **Shell-Free Wasm Test Runner (`tools/gowasmexec`):** Built pure-stdlib Windows-safe `go test -exec` runner fixing `^` regex escaping and 8 KiB environment pruning; verified live `GOOS=js GOARCH=wasm go test` execution inside Node.
- **Browser Platform Packages (`web/cache`, `web/crypto`, `web/intl`):** Implemented with 91.3%–95.5% coverage, zero `reflect`, zero `fmt`, and verified real `js/wasm` execution for `web/crypto` (`crypto.getRandomValues` + `crypto.randomUUID` + SHA/HMAC).

### Bugs Caught Early by Fuzzing & Real Wasm Execution
1. **`sanitize.HTML` Infinite Loop on Stray `/` (`FuzzHTML` / table tests):** Inputs like `<p/onclick=alert(1)>` caused `writeSanitizedAttrs` to halt on `/` without advancing the scanner index. Fixed by consuming `/` alongside whitespace in attribute scanning.
2. **ASCII Control-Character Prefix Bypass in `sanitize.IsBlockedAttr`:** `strings.TrimSpace` left leading NUL/control bytes like `\x00onclick` untouched before checking the `on*` prefix. Fixed by stripping ASCII controls prior to prefix evaluation; verified across >1.2M combined fuzz executions (`FuzzURL`, `FuzzIsBlockedAttr`, `FuzzHTML`).
3. **Node `wasm_exec.js` Windows `O_DIRECTORY` Quirk:** Running real `GOOS=js GOARCH=wasm go test ./sanitize` via `gowasmexec` revealed Go's `Fuzz*` seed loader invokes `open(..., O_DIRECTORY)`, which fails on Windows under Node's Wasm FS shim. Gated host-FS fuzz and AST ratchet tests to `//go:build !js || !wasm` so all unit tests run cleanly under both native and Wasm.
4. **Native vs. Browser ICU `Intl` Formatting Nuance (`web/intl`):** Real `js/wasm` execution in Node surfaced genuine V8/ICU formatting characters (`\u202f` narrow NBSP in `fr-FR`, fullwidth `￥` in `ja-JP`, `CHF\u00a0` in `en-US`) vs. native stdlib ASCII fallbacks.

### Real-Chromium React 19.2.4 Benchmark Baseline Established
- Built zero-dependency Node 26 + CDP Chromium benchmark harness ([bench/vs-react/run.mjs](../bench/vs-react/run.mjs)) against vendored production **React 19.2.4** (`chromium-1234`, 3 warm-ups + 15 measured iterations, FNV-1a DOM checksum verification across 23 scenarios).
- Key React 19.2.4 medians to beat by ≥ 2.0×:
  - `primitive-text-update`: **6.80 ms** · `primitive-attribute-update`: **4.10 ms** · `enterprise-subtree-update`: **3.60 ms**
  - `core-list-render`: **6.40 ms** · `deep-render`: **6.40 ms** · `content-render`: **6.90 ms** · `core-filter`: **5.80 ms**
  - `krause-create-1k`: **59.80 ms** · `krause-replace-1k`: **83.60 ms** · `krause-update-10th`: **38.70 ms** · `krause-select-row`: **34.90 ms** · `krause-swap-rows`: **71.30 ms** · `krause-remove-row`: **14.40 ms** · `krause-clear-1k`: **48.80 ms**

### Wave 1A + Browser Suite + `cmd/fw` Core Landed
- **`rx` Reactivity Engine Completed:** Isolated `*rx.Runtime`, synchronous intrusive `Owner` tree (lazy `Done()`, single root `AfterFunc`), versioned 2-phase push–pull scheduler, `KeyedList`, `Resource`, `Action`, and `Provide`/`Use`. Zero `reflect`/`fmt`/`regexp`/`net/http` on `js/wasm` (verified passing in real Node Wasm via `gowasmexec` in 0.38s).
  - **29.4× Memo Optimization Win:** Initial `BenchmarkSignalMemoEffect` ran at `12,992 ns/op` (6 allocs, 376 B/op) because `enterMemo`/`exitMemo` called `runtime.Stack` twice per memo evaluation to enforce `FW-RX-MEMO-WRITE`. Replaced with an atomic `activeMemoCount` fast-path + lazy `runtime.Callers` check (`memoEvalFrame`) invoked *only* when `Signal.Set` collides with an active memo, also removing the global `memoGoroutines` map. Result: **`441.9 ns/op`** (4 allocs, 248 B/op) — **29.4× faster** with identical dev safety and 0 cost under `-tags production`.
  - `BenchmarkKeyedList1000SingleUpdate`: **`264.6 ns/op`** (2 allocs, 56 B/op) for O(1) single-row mutation in a 1,000-row list.
- **Browser Platform Packages Completed (Zero `reflect`/`fmt`):**
  - `web/device` (97.8% coverage), `web/workers` (97.4%), `web/graphics` (95.6%), `web/crypto` (95.5%), `web/intl` (91.5%), `web/cache` (91.3%), `web/realtime` (85.9%).
- **`cmd/fw` Core CLI Completed (Separate `go.mod` with pure-Go `andybalholm/brotli`):** `new`, `build` (Go + TinyGo + 2-pass `wasm-opt -Oz`), `release` (Brotli q11 + Gzip L9 + Zstd + `--docker`), `export` (7 CDN/static hosts via `os.Root`), `size`, `buildreport`, `reprobuild`, `doctor`, `import`, `doclint`, `vet`, `test` (7-lane), `check`, `symbolicate`.
- **In Flight (7 Parallel Hydrogen Subagents):** `h`, `css`, `head`/`validate`/`i18n`/`flags`/`devtools`, `rpc`, `parallel`, `web/storage`+`idb`+`pwa`+`observers`, and `cmd/fw` (`devserver` + hardened `mcpserver`).

### Wave 1B Core UI, CSS & Companion Packages Landed (Zero `reflect`/`fmt`/`regexp` on Wasm)
- **`h` HTML/SVG Builder & Control-Flow Engine:** **94.1%** coverage, verified in real Node Wasm (`0.66s`). Sealed `Item = view.Item` / `Node = view.Node`, zero `any`/`fmt`/`reflect`, URL protocol sanitization, `on*`/`srcdoc` guards, IME-safe `BindValue`/`BindChecked`/`BindSelect`, `OnSubmit` default `Prevent()`, and fine-grained `If`/`Switch`/`For`/`Await`/`Suspense`/`ErrorBoundary`/`Portal`.
- **`css` 7-Layer Typed CSS Engine:** **95.2%** coverage, **948,971** fuzz execs (`FuzzRawDeclAndBindProp`), verified in real Node Wasm (`0.25s`). 64-bit FNV-1a class hashes, deterministic `@layer` ladder, last-write-wins sheet merging, strict-CSP `BindPx`/`BindPercent`/`BindProp` with manual ASCII validation.
- **Companions:** `head` (**98.9%**), `validate` (**90.0%**), `i18n` (**97.7%**), `flags` (**100%**), `devtools` (**100%** `!fwdev` / **95.1%** `fwdev`) — all verified passing in real Node Wasm (`0.36s–0.37s`).
- **`rx` Coverage Lift:** Raised `rx` statement coverage from 78.6% → **85%+** (multi-runtime fanout, dynamic dep unlinking, child owner error escalation, `KeyedList` edge ops, `Resource` hydration/cancellation, `Action.Reset`, `MustUse`).
- **In Flight (8 Parallel Hydrogen Subagents):** `router`, `rpc`, `parallel`, `a11y`, `anim`, `web/storage`+`idb`+`pwa`+`observers`, and `cmd/fw` (`devserver` + `mcpserver`).

### Wave 2 & Wave 3 Milestones + Zero-`reflect` `app (js/wasm)` Breakthrough
- **`router` (91.1% + fuzzing), `rpc` (85.4% + fuzzing), `a11y` (96.6%), `anim` (91.8%), `virtual` (92.8%)** all completed with zero `reflect`/`fmt`/`regexp` on Wasm.
- **Full `web/*` Browser Suite Complete (11/11 packages):** `web/storage` (85.2%), `web/storage/idb` (88.3%), `web/pwa` (87.1%), `web/observers` (97.7%), plus earlier `cache`, `crypto`, `intl`, `workers`, `graphics`, `realtime`, `device`.
- **`cmd/fw` Full DevServer & Hardened MCP Control Plane Complete:** `fsnotify` debounced rebuild + in-flight cancel, strict-CSP `/_fw/dev/client.js` 3-step hot swap, RFC 6455 `AgentHub`, loopback-only `/_fw/mcp` with Host allowlist + non-empty `Origin` 403 + dual 256-bit tokens + write leases + `os.Root` AST CRUD + 8 resources + 5 prompts.
- **Architectural Optimization — `rx.Selector[K]`:** Added O(1) keyed selection tracker (`rx/selector.go`) with automatic empty-key GC cleanup; selecting 1 row out of 1,000 re-runs **1 watcher** (2 on switch) instead of 1,000. Lifted `rx` coverage to **86.0%**.
- **Wasm Bloat Catch (`app (js/wasm)` = 0 `reflect`, 0 `fmt`, 0 `encoding/json`):** `GOOS=js GOARCH=wasm go list -deps ./app` caught two sneaky `reflect`/`fmt` chains before a single DOM line was written: (1) `app -> rpc -> encoding/json -> reflect/fmt` (decoupled via structural `app.RPCProvider`, identical to `app.ParallelRunner`), and (2) `runtime/debug.Stack -> fmt -> reflect` (replaced with `runtime.Stack(buf, false)`). Result: **`app (js/wasm)` now links 0 banned stdlib packages!**
- **Defensive Wasm Fix (`web/graphics`):** Real Node Wasm execution via `gowasmexec` caught `FrameScheduler.scheduleRAF` invoking `requestAnimationFrame` unconditionally; guarded with `js.TypeFunction` check for non-DOM/worker safety.
- **In Flight (3 Hydrogen Subagents):** `parallel`, `app` native SSR/Streaming/HTTP server, and `app` high-speed pure-Go `syscall/js` DOM + DFS-preorder `<template>.innerHTML` fast-mount + LIS reconciler + O(N) hydration.

### Full Reactive `i18n`, Multi-Core `parallel`, and 18/18 Real-Wasm Test Sweep
- **Upgraded `i18n` (**98.4%** coverage, zero `reflect`/`fmt`/`regexp`):** Added `Bundle`/`Catalog`/`PluralForms`, fallback chain (`es-MX -> es -> en -> key`), single-pass `{name}` interpolation (`{{`/`}}` escaping), reactive `T`/`BindT`/`Plural`/`BindPlural` over CLDR `web/intl.PluralRule`, reactive `FormatNumber`/`Currency`/`DateTime`/`RelativeTime` + `BindDir`, and `MissingKeys(locale)` audit.
- **`parallel` Multi-Core Worker Pool (**87.3%** coverage, zero `reflect`/`fmt`/`regexp`):** Native OS-thread goroutine pool (`!wasm`) + same-binary `WebAssembly.Module` Web Worker pool (`js && wasm`) with `{ready: true}` handshake, correlated `reqID`s, `parallel.Bytes` Transferable, `SharedRing` (`SharedArrayBuffer` + `Atomics` / `FW-PARALLEL-COI-REQUIRED`), `Map`, `DefineStream`, `SyncList` -> `rx.KeyedList`, and `goroutineleak` verification.
- **18/18 Real Node Wasm Tests Passing (`gowasmexec`):** Caught and hardened 3 real `js/wasm` headless/non-DOM guards (`web/graphics` `requestAnimationFrame`, `router/history_wasm.go` `window.history` fallback, `parallel/pool_wasm.go` `postMessage` check). All 18 portable/core packages now pass under real `GOOS=js GOARCH=wasm` execution!
- **In Flight (2 Hydrogen Subagents):** `app` native SSR/Streaming/HTTP server and `app` pure-Go `syscall/js` high-speed DOM + hydration runtime.

### `app` Complete (Native SSR + Streaming + HTTP + Pure-Go Wasm Fast DOM) & CI Gates 4/5 Passing
- **`app` Native SSR, Streaming SSR & HTTP Delivery (**85.1%** coverage + 368k fuzz execs):** 2-pass shell→document SSR, `RenderToStream` with concurrent `Suspense`/`Await` chunks, Strict CSP, `COOP`/`COEP`, RFC `Accept-Encoding` (`zstd`/`br`/`gzip`, `q=0`, `Vary`, representation `ETag`), `WithPWA`, `WithHealthChecks`, Slowloris-safe `NewServer`/`ListenAndServe`.
- **`app` Pure-Go `syscall/js` Fast DOM, Events, Hydration & Hot-Swap:** Zero `reflect`, zero `fmt`, zero `encoding/json`, zero `net/http` on `js/wasm` (`JSON.parse` boot parser). Implements DFS-preorder `<template>.innerHTML` fast-mount (0 synthetic `data-*` attrs, lazy `NodeList` slot lookup, Trusted Types pure-DOM fallback), O(N log N) LIS keyed `h.For` reconciler (bulk clear/replace/append fast paths), root event delegation (`__fwEv` expando), O(N) `TreeWalker` hydration with dirty `<input>` adoption, and 3-step `__FW_HOTSWAP__.teardown()`.
- **CI Gates Verified Across All 28 Core & Web Packages:**
  - **Zero-Banned-Deps Wasm Gate:** All 28 core + `web/*` packages on `GOOS=js GOARCH=wasm` link **0** `reflect`, `fmt`, `regexp`, `net/http`, `encoding/json`, `html/template`, `log/slog`, or `database/sql`.
  - **18-Package AST Error-Code Ratchet (`TestNoNewUncodedPanics` & `TestNoNewUncodedErrors`):** Expanded across all 18 core packages; caught and fixed 10 indirect panic sites in `css` and 7 uncoded `errors.New` sites in `rpc`/`parallel` — now **100% green**.
  - **18/18 Real Node Wasm Tests Passing (`gowasmexec`):** Including `parallel` (`0.34s`, verifying `FW-PARALLEL-COI-REQUIRED` live in Wasm!).
- **In Flight (3 Final Hydrogen Subagents):** `testkit`, 23-scenario GoWebFrameWerks vs. React 19.2.4 Chromium benchmark, and full real-Chromium E2E security/hydration/CSP/PWA/worker suite.

### 10/10 Graduated Examples, Full MCP Suite, HTTP/2+3 Payloads, `testkit` & Pass #1 React 19.2.4 Benchmark
- **10/10 Graduated Sanity-Check Examples Complete (`examples/01-counter` → `examples/10-parallel-workers`):** All compile for both native and `GOOS=js GOARCH=wasm` with zero `reflect` (01–05, 07–10) and zero `net/http` (01–10). Highlight microbenchmarks: `01-counter` `245 ns/op` (1 alloc), `03-forms` `536 ns/op` (**0 allocs**), `07-virtual-10k-scroll` `4.5 ns/op` (**0 allocs**), `07-spring-step` `83.8 ns/op` (**0 allocs**), `09-enterprise-1k-tick` `18.7 µs/op`, `10-parallel-workers` `20.2 µs/op` (same-binary multi-core workers + Transferable `Bytes` + `SyncList` + `COOP`/`COEP`).
- **`testkit` (**85.0%** coverage) & Full `cmd/fw` MCP Suite (7/7 packages green):** Added `fw_recording_start/stop`, `fw_export_test`, `fw_i18n_audit`/`add_key`, `fw_parallel_list`/`create`, `fw_export`, `fw_import_html`, `fw_doclint`, `fw_symbolicate`, `fw_reprobuild`, `fw_scaffold_new`, `fw_error_code_lookup`, `.fw/dev.json` auto-discovery loopback bridge, dual-target `-overlay` AST verifier (`FW-MCP-AST-VERIFY`), and Streamable HTTP `SSEBroker`.
- **HTTP/2 (`h2`/`h2c`) & HTTP/3 Payload Handling (`app`, **85.6%** coverage):** Native Go 1.27 `http.Protocols` h2/h2c loopback verified, zip-bomb-bounded `gzip`/`deflate` request decompression (`413` on overflow), `103 Early Hints`, `Alt-Svc`, RFC 9218 `Priority`, full-duplex streaming & trailers, and RFC 8441/9220 Extended CONNECT detection.
- **Pass #1 Real-Chromium Benchmark vs. React 19.2.4 (23/23 100% Bit-for-Bit FNV-1a DOM Parity):**
  - Already crushing React on 10/23 dimensions: `krause-select-row` **91.50×** (0.4ms vs 36.6ms), `krause-clear-1k` **37.50×** (1.4ms vs 52.5ms), `krause-swap-rows` **13.28×** (5.3ms vs 70.4ms), `krause-update-10th` **8.72×**, `krause-remove-row` **6.81×**, `enterprise-subtree-update` **5.50×**, `deep-refresh` **4.33×**, `core-filter` **4.00×**, `deep-update` **3.57×**, `core-refresh` **2.33×**.
  - **Root Causes Diagnosed on 13 Flagged Dimensions:** (1) `rx.Runtime.flushLocked` counted total popped nodes instead of per-node cycle re-triggers (blocking `rx.Batch` on >100 rows — **FIXED** via `flushGen` + `flushRuns`); (2) `KeyedList` allocated 3× heap objects per row (`*keyedRow` + `*Signal[T]` + `*Signal[int]` — **FIXED** via single contiguous backing slice, inline `Signal[T]`, lazy `index` signal, and prefix-shrink `SetAll`); (3) `Owner` + `compNode` per-row heap churn (**FIXED** via inline `ownerContext` + production `inlineTrack`); (4) `app/dom_fast_wasm.go` `serializeElement` 17-slice churn + per-row `batch.retain` closures + `querySelectorAll("*")` on 8,002 nodes (**Optimization Pass #1 running now!**).

### Real Chromium E2E 10/10 Pass, Native gRPC-over-WebSocket (`rpc/grpcws`) & GitHub CI Bring-Up
- **Real Chromium E2E & Security Suite (`bench/e2e/run-e2e.mjs`): 10/10 PASSED:** Verified Strict CSP (0 violations), in-place SSR→Hydration with pre-boot `<input>` adoption & live `i18n` RTL switching, precompressed Wasm headers, RPC CSRF `403` & >1 MiB `413`, Streaming SSR `Suspense` chunk swap, PWA `/manifest.webmanifest` & `/sw.js`, same-binary `parallel` Web Worker (`app.wasm` fetched exactly **1** time across main + worker), `COOP`/`COEP: credentialless` + real `SharedArrayBuffer` `SharedRing`, and 1,000× mount/unmount stress with 0 leaks.
- **Native gRPC Tunneled Over WebSockets (`rpc/grpcws`, 85.4% coverage, 16/16 tests):** Pure-Go `grpc-ws.v1` protocol with 5-byte LPM framing, 10-byte multiplexed frames over RFC 6455 WebSockets, Unary/Server-Stream/Client-Stream/BiDi streaming, `FrameReset` cancellation, `403` Origin CSRF guard, and upstream HTTP/2 gRPC proxy — **0 `reflect`/`fmt`/`net/http`/`encoding/json` on `js/wasm`**.
- **Full Test Suite Health:** 43/43 root native packages green, 7/7 `cmd/fw` packages green (`10s`), `fw doclint --json` `ok: true`, and stray root coverage artifacts cleaned (`$cov`, `$p`, `$tmp`, `css_cov`).
- **In Flight (2 Hydrogen Subagents):**
  1. `fw-opt-pass1-dom-2x-react`: Optimizing `app/dom_fast_wasm.go` & `bench/vs-react/fw/main.go` to push all 23/23 real-Chromium scenarios to **≥ 2.0× faster than React 19.2.4**.
  2. `fw-gh-ci-scripts`: Designing and verifying production-strong, flake-resistant GitHub Actions workflows (`.github/workflows/ci.yml`, `security-and-fuzz.yml`, `bench-vs-react.yml`, `release.yml`, `dependabot.yml`) and cross-platform Go CI runner (`scripts/ci/`).

### Production GitHub Actions CI Suite Landed & Verified Live + Technical Review Hardening Wave
- **GitHub Actions CI & Cross-Platform `scripts/ci` (`hygiene`, `wasm-deps`, `wasm-test`, `wasm-examples`, `coverage`, `verify-tag`, `bench-report`) Complete:**
  - Created `.github/workflows/ci.yml`, `security-and-fuzz.yml`, `bench-vs-react.yml`, `release.yml`, and `.github/dependabot.yml` with least-privilege permissions, branch-protection `ci-pass` aggregator, bounded fuzzing across 10 `Fuzz*` targets, and jitter-aware React benchmark reporting (`23/23` DOM parity hard-enforced).
  - Verified live locally: `hygiene` **PASS** (caught & fixed 4 unformatted `cmd/fw` files), `wasm-deps` **PASS** (`31/31` packages), `wasm-test` **PASS** (`20/20` real Node Wasm packages), `wasm-examples` **PASS** (`10/10` examples; `01-counter` = `3.36 MiB` raw / `0.95 MiB` gzip), `verify-tag --tag=v0.1.0` **PASS**.
- **Technical Review Hardening Wave (4 Parallel Hydrogen Subagents Dispatched alongside DOM Optimizer):**
  - `fw-fix-sanitize-h-css`: `sanitize.URL` internal `\t`/`\n`/`\r` stripping, `sanitize.Srcset`, `sanitize.HTML` foreign-content mXSS hardening, `h.Attr("style")` & dangerous `h.Elem` tag blocking, pre-declared `css.LayerPrelude` `fw-when.p0..p7`, and `FW-APP-BLOCKING-HANDLER` / `FW-FOR-UNSTRINGABLE-KEY`.
  - `fw-fix-rx-concurrency-devhook`: per-`*rx.Runtime` mutex + foreign-goroutine `inbox`, `AfterFunc` SSR disposal guard, and zero-cost-in-prod `devhook` synchronous event-dispatch blocking detector.
  - `fw-fix-parallel-router-buildtags`: native `parallel.WithCodecRoundTrip`, `FW-VET-PARALLEL-CLOSURE` + `FW-VET-INIT-DOM` `fw vet` rules, `FuzzRouterVsServeMux` differential fuzzing, and `//go:build !js || !wasm` audit.
  - `fw-fix-rolling-deploy-and-spec`: owner-scoped `app.Go(ctx, fn)`, rolling-deploy `WithPreviousAssets` + `WithToleratedBuildVersions`, honest `spec.md` Go 1.27 & architecture alignment, and `docs/review-fixes.md`.

### Technical Review Fixes (2/4 Landed) + DOM Profiling Discovery + Multi-Model Adversarial Review Panel
- **Landed Security & Cascade Hardening (`fw-fix-sanitize-h-css`):**
  - `sanitize.URL` strips `\t`/`\n`/`\r` anywhere before scheme extraction; added `sanitize.Srcset`; `sanitize.HTML` blocks 16 raw-text/foreign-content tags (`svg`, `math`, `script`, `style`, `iframe`, `object`, `base`, `meta`, etc.) and inline `style`. Verified across **3.99M** fuzz executions (`2.29M` `FuzzURL` + `1.70M` `FuzzHTML`, 0 failures).
  - `h`: blocks `style` attr + dangerous `h.Elem` tags (`script`, `iframe`, `object`, `embed`, `base`, `meta`, `applet`, `frame`, `frameset`), sanitizes `srcset`, guards SVG `values`/`to`/`from`/`by`.
  - `css.LayerPrelude`: pre-declares `fw-when.p0..p7` and `fw-when-state.p0..p7` in ascending order (`MaxWhenSublayer = 7`); added `FW-APP-BLOCKING-HANDLER` and `FW-FOR-UNSTRINGABLE-KEY`.
- **Landed `app.Go`, Rolling Deploys & Honest `spec.md` (`fw-fix-rolling-deploy-and-spec`):**
  - Added owner-scoped `app.Go(ctx, fn)` (panic recovery via `runtime.Stack`, 0 `reflect`/`fmt`), `app.WithPreviousAssets(fs.FS)`, `app.WithBuildVersion` + `WithToleratedBuildVersions` + `X-FW-Reload-Max: 1` loop-breaker, revised `spec.md` for Go 1.27 accuracy & honest architecture boundaries, and created `docs/review-fixes.md`. `go test ./app` + `fw doclint --json` (`ok: true`) green.
- **Major Chromium Profiling Discovery (`krause-create-1k`):**
  - Instrumented `batchCreateForRows`: Blink `template.innerHTML` (`6.5 ms`) + `qsa` (`0.2 ms`) + `appendChild` (`2.8 ms`) = **`9.5 ms` total (already 6.3× faster than React's 60 ms!)**. The entire bulk-mount bottleneck was Go Wasm heap churn (~40,000+ slice allocations in `serializeElement`, `batch.retain` closures/maps, `watchSafe` `defer recover()`, unbatched multi-row `UpdateKey` loops). Dispatched `fw-opt-pass2-dom-events-2x` to eliminate all of them + upgrade non-bubbling events to capture-phase delegation.
- **Dispatched 3-Model Adversarial Code Review Panel:** Running parallel deep code audits with **Gemini 4 Hydrogen** (security/HTTP/2+3/gRPC-WS/MCP), **Gemini 4 Neon** (runtime/Wasm/hydration/concurrency), and **Claude Sonnet 5.5** (spec parity/CLI/CI/DX).

### Adversarial Review #1 (Hydrogen) & #2 (Neon) Completed — 5 Parallel Fix Waves Dispatched
- **Pass #2 Chromium Benchmark Jump (`23/23` DOM parity, `12/23 >= 2.0×`, optimizer still iterating):** `krause-select-row` **`164.50×`** (`0.2ms` vs `32.9ms`), `krause-clear-1k` **`49.55×`**, `krause-remove-row` **`22.14×`**, `krause-swap-rows` **`18.66×`**, `deep-refresh` **`9.50×`**, `krause-update-10th` **`8.87×`**, `core-filter` **`5.25×`**, `primitive-remove` **`3.15×`**, `content-update` **`2.38×`**; `krause-replace-1k` slashed `216ms -> 96.7ms` and `krause-create-1k` `168ms -> 107.7ms`.
- **Adversarial Review #1 (Hydrogen — 15 confirmed security/network bugs):** Dispatched 3 zero-overlap fix subagents: `fw-secfix-sanitize-h-css-head` (`h` ASCII tag/attr validation, `css` `\` escape/`FontFace`/`AttrSel`, `head.JSONLD` `<!-- <script>`, `sanitize.Srcset`), `fw-secfix-http-grpcws` (compressed body `MaxBytesReader`, `SSRStream` deadlines, static ETag cache, `grpcws` stream/queue caps, canonical `FullMethod`, sanitized errors/panics, RFC 6455 single-Close/write deadlines/Origin scheme), and `fw-secfix-cmd-fw-mcp-dev` (P0 `dryRun` lease bypass & empty `leaseId`, P0 `-toolexec` injection, symlink escapes, DevServer DNS rebinding, AST tool code injection, `DiscoverDevFile`).
- **Adversarial Review #2 (Neon — 18 confirmed runtime/Wasm/concurrency bugs):** Dispatched 2 zero-overlap fix subagents immediately (`fw-neonfix-rx` for all 6 `rx/` concurrency/panic/KeyedList/Selector/Resource bugs; `fw-neonfix-web-anim-rpc` for `devhook.AssertNotInEventDispatch` across Promise awaiters, `web/pwa` `navigator.locks` Promise deadlock & 409/cross-tab/mutex/`Register`, `web/storage/idb` `runTx`/`Open`/`Backfill`, `web/storage` cross-tab deadlock & root-owner eviction, `web/graphics` `StartViewTransition` leak, `anim/flip.go` re-adoption & single `MotionPreference`), with `app/hydrate_wasm.go`/`dom_fast_wasm.go`/`events_wasm.go`/`stream.go` and `router`/`parallel` fixes queued cleanly behind their active owners.

### All 15/15 Hydrogen Security Fixes Landed + Worker Parity / Router Diff Fuzz Landed
- **15/15 Security Findings Resolved & Verified (Zero Banned Wasm Deps):**
  - `sanitize`/`h`/`css`/`head`: strict ASCII tag/attr validation, blocked `style` tag, rejected `\` CSS escapes (`\u\r\l(...)`) & `image-set(`/`expression(`, validated `FontFace`, blocked `,` in `AttrSel`, escaped `<`/`>`/`&`/`\u2028`/`\u2029` in `head.JSONLD`, fixed comma-without-space `sanitize.Srcset` + `FuzzSrcset`.
  - `app`/`rpc/grpcws`: SSR tag/attr defense-in-depth, compressed-stream `MaxBytesReader` (`413` on empty-block zip-bomb DoS), per-flush `SSRStream` write deadlines, bounded static asset ETag cache + `http.ServeContent`, `grpcws` stream/queue caps, canonical `FullMethod`, sanitized errors/panics, RFC 6455 single-Close/write-deadlines/Origin scheme+port, `StreamID`/`DeadlineMs` guards.
  - `cmd/fw` (`P0`/`P1`/`P2`): fixed MCP `dryRun` lease bypass (`SupportsDryRun`) & empty `leaseId` revocation, blocked `-toolexec` flag injection, confined symlinks/paths via `os.Root`/`EvalSymlinks`, blocked DevServer DNS rebinding (`loopbackHostMiddleware` + same-origin WS/SSE `Origin`), validated Go AST identifiers/types in AST CRUD tools, routed `forwardRuntimeTool` through `DiscoverDevFile`.
- **Worker Parity, `fw vet` & Router Differential Fuzz Landed:** `parallel.WithCodecRoundTrip`, `FW-VET-PARALLEL-CLOSURE`, `FW-VET-INIT-DOM` (repo clean), `FuzzRouterVsServeMux` (`1.25M` execs, 0 failures), and `//go:build !js || !wasm` normalized across `tools/gowasmexec` and `scripts/ci`.
- **Active Wave (6 Parallel Subagents):** `fw-neonfix-rx`, `fw-neonfix-web-anim-rpc`, `fw-neonfix-parallel-router`, `fw-neonfix-app-hydrate-stream`, `fw-opt-pass2-dom-events-2x`, and **Claude Sonnet 5.5** (`fw-adv-review-sonnet-dx-cli-ci-spec`).

### Neon Runtime/Wasm/Concurrency Fixes (3 of 4 Waves Landed & Verified)
- **`rx/` (`fw-neonfix-rx` + `NewRootContext` fix):** Fixed cross-runtime `Memo` `markDirtyLocked`/`evalFn` lock isolation, panic-safe `flushLocked`/`Memo.evaluate` unwind, `-tags production` `KeyedList.SetAll` duplicate-key fix, atomic `indexVal` + locked `setIndex`, pinned `Selector.Is` vs `removeSub`, `Resource`/`Action` TOCTOU + `NewResourceSource` SSR hydration preservation, and `NewRootContext` `context.AfterFunc` lock re-entry. Zero benchmark regression (`260.8 ns/op`, `2 allocs/op` on 1k-row update; `458.9 ns/op`, `3 allocs/op` on Signal→Memo→Effect).
- **`web/*`, `anim/`, `rpc/transport_wasm.go` (`fw-neonfix-web-anim-rpc`):** Wired `devhook.AssertNotInEventDispatch` across Promise awaiters, fixed P0 `web/pwa` `navigator.locks.request` sync callback deadlock (returns JS `Promise`), 409 spin/cross-tab reload/mutex-held signals/`Register` leaks, `rpc/transport_wasm.go` premature `js.Func` release + XHR abort, `web/storage/idb` `runTx`/`safeAbort`/`Open`/`Backfill`, `web/storage` cross-tab deadlock & owner-tracked registry cleanup, `web/graphics` `StartViewTransition` leak, and `anim/flip.go` mid-exit re-adoption + single `MotionPreference`. All 13 packages green (`0` banned Wasm deps).
- **`parallel/`, `router/`, `app/app_wasm.go` (`fw-neonfix-parallel-router`):** Fixed `wasmWorker` crash-restart TOCTOU, `SharedRing` 4-word `Atomics` spinlock, `Pool.Close()` `wg.Wait()` race, Wasm `execStream` decode error propagation, P0 `router` `navCtx` premature cancellation & page/layout owner leaks, async `Link`/`popstate` navigation on `js/wasm`, and deferred `setLocation` until commit (`router` `0.23s`, `parallel` `0.15s`, `0` banned Wasm deps).
- **Still Active (3 Subagents):** `fw-neonfix-app-hydrate-stream`, `fw-opt-pass2-dom-events-2x`, and **Claude Sonnet 5.5** (`fw-adv-review-sonnet-dx-cli-ci-spec`).

### Adversarial Review #3 (Claude Sonnet 5.5), DX Helpers & `DeferEffects` Fix
- **Landed Neon Wave 4 (`fw-neonfix-app-hydrate-stream`):** Fixed static RCDATA (`<textarea>`, `<option>`, `<title>`, `<style>`) `BindText` wiping `#app`, live hydrated `ErrorBoundary` fallback/reset, live hydrated `Suspense`/`Await` & chunk hydration, orphan trailing SSR rows in `For`, `dynClassItem`+`css.When` clobbering, and `app/stream.go` chunk goroutine panic recovery, deep nested `AwaitNode` tracking, and per-rule CSS chunks (`app` green, 0 banned Wasm deps).
- **Landed DX Ergonomics (`fw-dx-ergonomics`):** Added `app.NewRoot(rootFn, opts...)` + package-level `app.Mount("#app", rootFn, opts...)` (bare-component mounting with full SSR/hydration and zero router boilerplate), `h.Click(func())`, `h.Submit(func())`, and `h.T("...")` while preserving sealed `h.Item` compile-time safety (`h` & `app` green, `fw doclint --json` `ok: true`, `0` banned Wasm deps).
- **Adversarial Review #3 (Claude Sonnet 5.5 — 16 real-world findings):**
  - **Fixed immediately:** `.github/workflows/security-and-fuzz.yml` invalid YAML quoting on `govulncheck` (+ added `FuzzSrcset` & `FuzzRouterVsServeMux`), deleted stray `rx.test.exe` + added `.gitignore`, and fixed `rx.Runtime.DeferEffects` incrementing `rt.mounting` (which had blocked `Owner.Dispose` & `EndMount` in `testkit` and examples 02/08/10 — all 5 packages now pass 100%!).
  - **Dispatched 2 Hydrogen Fix Subagents:**
    1. `fw-sonnetfix-cmd-fw`: fixing `fw new` compilation (with live native + Wasm compile test), `fw dev` startup build / `/_fw/assets/*` serving / loader shell / MCP rebuilds, `fw export` (no server binary leak, `_fw/assets/` + `index.html`), `loader.js` `buildHash`, `fw symbolicate`, and `release --docker` `--force` guard.
    2. `fw-sonnetfix-app-hydrate-stream-h-parallel`: fixing production hydration build-hash auto-match, `parallel` Wasm fallback codec round-trip, `stream.go` single-eval `Suspense` child + sanitized stream errors, `h.For` `KeyString()` / `FW-FOR-UNSTRINGABLE-KEY`, and buffered SSR failed `Await` handling.
- **Root-Cause Profile for Final ≥ 2.0× React Push:** Direct timing inside Chromium (`PRIM_TEXT_MS = 6.5 ms`, `PRIM_ATTR_MS = 12.7 ms`, `CORE_LIST_MS = 14.5 ms` *before* `offsetHeight`) proved that the remaining gap on bulk updates and bulk mounts is individual `syscall/js` crossings + `rx` per-row heap churn. Pass #3 will combine `rx` slab/inline-`depEdge` + intrusive `Owner.compsHead` with a Strict-CSP-safe JS batch DOM bridge (`window.__FW_DOM__` in `loader.js`, with transparent pure-`syscall/js` fallback).

### All Claude Sonnet 5.5 P0/P1 Fixes Landed + `rx` V8 Wasm `1.79 ms` Milestone
- **`fw-sonnetfix-app-hydrate-stream-h-parallel` Completed:** Fixed P0 production hydration build-hash auto-match (`window.__FW_LOADER__.buildHash` + `<link rel="preload">`), `parallel` Wasm fallback codec round-trip (verified in real Node Wasm via `gowasmexec`), `stream.go` single-eval `Suspense` child + sanitized `FW-SSR-STREAM-ERR` stream errors, `h.For` `KeyString()`/`String()` + `FW-FOR-UNSTRINGABLE-KEY`, and buffered SSR failed `Await` ErrorBoundary routing (`app`, `h`, `parallel` green, 0 banned Wasm deps).
- **`fw-sonnetfix-cmd-fw` Completed:** Fixed P0 `fw new` scaffold compilation (verified by live native + `GOOS=js GOARCH=wasm` compile test `TestScaffoldCompilesNativeAndWasm`), P0 `fw dev` startup build / `/_fw/assets/*` serving / loader shell / upstream server supervision / MCP coalesced rebuilds, P1 `fw export` (server binary moved to `bin/server`, manifest-only client assets under `_fw/assets/`, generated `index.html`), `LoaderJS()` `buildHash` exposure, `release --docker` `--force` guard, `fw symbolicate`, and `doctor --fix` (all 7 `cmd/fw` packages green).
- **`rx` Pass #3 Zero-Allocation Hot Paths Landed (`fw-opt-pass3-rx-slab`):** Added inline `inlineDep` inside `compNode`, intrusive `Owner.compsHead`, contiguous `NewChildOwners` slab, `WatchWithOwner`, and `Runtime.SetAfterFlush`. Production benchmarks: `BenchmarkSignalMemoEffect` **`380.7 ns/op` (`1 alloc/op`, 34.1× faster than initial!)**, `BenchmarkKeyedList1000SingleUpdate` **`222.4 ns/op` (`1 alloc/op`)**, and real V8 Wasm `BenchmarkMount1000RowOwnersAndWatches` **`1.79 ms`** for 1,000 owners + 2,000 watches!
- **Final Active Subagent:** `fw-opt-pass3-dom-bridge-2x` — landing the remaining Neon DOM/event fixes (`devhook.EnterEventDispatch`, `em.direct` map leak, `childNodeIdx`, static `For` rows) + Strict-CSP-safe batched DOM bridge (`window.__FW_DOM__`) to push all **23/23** Chromium benchmarks to **≥ 2.0× faster than React 19.2.4**.

### SolidJS + React Conformance Suites, Vanilla JS Ceiling, Fast-Mount Fuzzing & Fresh-Eyes Hardening
- **SolidJS + React Conformance & Jest Real-Browser Suite (`13/13` Go + `10/10` Chromium PASSED):**
  - Added [testkit/conformance/](../testkit/conformance) (`solid_reactivity_test.go`, `solid_control_flow_test.go`, `react_testing_library_test.go` — `13/13` top-level suites passing in `1.49s`).
  - Added Jest-compatible browser suite [tests/browser/](../tests/browser) (`solid-react.test.mjs`, `run-jest.mjs`, `jest.config.mjs`, `conformance-app/`) — **`10/10 PASSED`** in real Chromium (including diamond memos, `h.For`+`rx.Selector`, controlled forms+`h.Submit`, `ErrorBoundary` reset, async `Suspense`, `Portal` context, `css.When` cascade, and non-bubbling `<dialog>` `OnClose` capture delegation).
- **Fast-Mount Security Boundary Fuzz Target & Architecture Transparency:**
  - Added portable `app/dom_escape.go` + `FuzzFastMountSerializeHTML` (`334,761` fuzz execs, 0 failures, wired into `.github/workflows/security-and-fuzz.yml`).
  - Documented both quiet architecture reversals transparently in `spec.md` (`window.__FW_DOM__` Strict-CSP JS command-buffer bridge + `template.innerHTML` escaping boundary), added Benchmark Governance rules to `AGENTS.md` (`189` lines), wrote `docs/ENGINEERING_NOTES.md`, and verified `fw doclint --json` (`ok: true`, `9` files checked).
- **Vanilla JS Benchmark Ceiling & Fresh-Eyes Audit:**
  - Added [bench/vs-react/vanilla/](../bench/vs-react/vanilla) (`--target=all`, automatic `SANITY_WARN` if GWFW beats Vanilla by >15%, Mount/First-Paint subset reporting) and `bench/vs-react/BENCHMARK_GOVERNANCE.md`.
  - Fresh-eyes audit caught unmemoized/async-scheduled React in `react/app.js` and weak leak/CSP checks in `bench/e2e/run-e2e.mjs`; dispatched `fw-harden-react-and-e2e-fairness` (`ReactDOM.flushSync` + `React.memo`, real `mountCount`/`cleanupCount` + CDP `Performance.getMetrics` `Nodes`/`JSEventListeners`, full strict CSP across all 5 routes + negative violation self-check).
- **Active Subagents (2 Final Fast Waves):** `fw-opt-pass3-impl` and `fw-harden-react-and-e2e-fairness`.

### Hardened 11/11 Chromium E2E Pass & First Zero-Measurement-Bug 3-Way Benchmark
- **Hardened Chromium E2E & Security Suite (`11/11 PASSED`):**
  - Hardening Check 9 (`/stress`) exposed TWO real issues: (1) `OnClick`'s implicit `rx.Batch` had been coalescing `show.Set(true); show.Set(false)` to 0 actual DOM mounts (fixed via `app.Go(ctx, ...)`), and (2) once 1,000 real mounts ran, CDP `Performance.getMetrics` caught a real **5,000-node leak** in `mountElementFast` when `batch.refs == 0` (fixed via immediate `batch.free()` in `app/dom_fast_wasm.go`).
  - Final verified Check 9 metrics across 1,000 real mount/unmount cycles: **`mounts=1000`, `cleanups=1000`, `Nodes: 228 -> 225 (delta = -3)`, `JSEventListeners: 16 -> 16 (delta = 0)`**, `0` CSP violations.
  - Final Check 11 Strict-CSP negative enforcement proof: injecting an un-nonced `<script>` is blocked (`bypass=false`, `violations=1`) while all 5 routes (`/`, `/stream`, `/parallel`, `/coi`, `/stress`) pass full strict CSP headers with `0` violations.
- **Vanilla JS Ceiling Discovery & First Clean 3-Way Benchmark (`node bench/vs-react/run.mjs --target=all`):**
  - Running Vanilla JS through the exact same harness immediately triggered `SANITY_WARN` (`krause-select-row` Vanilla `42.1 ms` vs FW `0.6 ms`), proving `await nextFrame()` left `setup()` layout un-flushed until `offsetHeight` inside `run()`. Added pre-run `void benchRoot.offsetHeight;` before `t0` across `vanilla`, `react`, and `fw` — **`SANITY_WARN` dropped from 11 to `0/23` (`Vanilla Ceiling Sanity Check: OK`)** and **`23/23` DOM parity** held!
  - Against fair `React.memo` React 19.2.4 & Vanilla JS:
    - Fine-grained DOM ops near the physical Vanilla JS ceiling: `krause-select-row` **`12.2 ms`** vs Vanilla `12.0 ms` (`1.02×` Vanilla, `1.59×` vs React `19.4 ms`), `krause-update-10th` **`14.0 ms`** vs Vanilla `12.5 ms` (`1.12×` Vanilla, `1.52×` vs React `21.3 ms`), `krause-swap-rows` **`4.2 ms`** (`10.19×` vs React `42.8 ms`), `krause-remove-row` **`3.5 ms`** (`2.00×` vs React), `krause-clear-1k` **`3.7 ms`** (`3.35×` vs React), `deep-update` **`0.6 ms`** (`4.17×` vs React), `enterprise-subtree-update` **`0.8 ms`** (`3.50×` vs React), `core-filter` **`1.7 ms`** (`2.23×` vs React).
    - Investigating why Pass #3 `primitive-text-update` (`15.6 ms`) & `primitive-attribute-update` (`11.7 ms`) and bulk mounts (`krause-create-1k` `134.8 ms` vs React `52.5 ms` / Vanilla `41.6 ms`) remain slower than expected.

### Pass #4b V8 TurboFan Discovery, Go 1.25 Floor, MIT License, GitHub Repo & GoWebFrameWerks-Powered GitHub Pages
- **V8 TurboFan CPU Profile & 4.2x Bulk-Mount Speedup:**
  - Live Chrome DevTools CPU profiling (`Profiler.start/stop`) against `krause-create-1k` uncovered four concrete hotspots: (1) Unicode `strings.EqualFold` inside `isVoidHTMLTag`/`isSpecialHTMLTag`/`isURLAttrFast`, (2) compile-time safe tag constructors (`h.Div`, `h.Tr`, `h.Td`, `h.Span`, `h.A`, etc.) routing through dynamic `h.Elem`, (3) `batchCreateForRowsWithHooks` pinning 1,000 `*view.ElementNode` trees live in RAM + 1,000 row closures in `h.For` (replaced with zero-closure `view.ForCursor` + streaming row-by-row serialization), and (4) an ~860-line monolithic `serializeElement` exceeding V8 TurboFan's hot-frame optimization threshold.
  - Outlining cold/reactive helpers out of `serializeElement` cut `deep-render` `goMs` by **8.1x** (`27.4 ms` -> `3.4 ms`), `content-render` `goMs` by **6.2x** (`26.7 ms` -> `4.3 ms`), and `krause-create-1k` total median from `206.3 ms` -> **`94.6 ms`** (`0.57x` vs fair `React.memo` React 19.2.4, `2.27x` vs Vanilla JS `41.7 ms`, **23/23 DOM parity**, **0/23 `SANITY_WARN`**).
- **Go-Gettable Public Repository, MIT License, Security Policy & Go 1.25 Floor:**
  - Updated module paths across 235 files to `github.com/monstercameron/GoWebFrameWerks` (`go 1.25.0`, zero external dependencies in root `go.mod`) and `github.com/monstercameron/GoWebFrameWerks/cmd/fw`.
  - Added MIT `LICENSE`, `SECURITY.md`, untracked `bench/vs-react/fw/app.wasm` (built from source in CI with `fwWasmSha256` & `gitCommit` recorded in `results-compare.json`), reconciled `spec.md` to honest `v0.1.0` (`0.x`) status (TinyGo CI and hydration/keystroke budgets clearly marked as future goals), and deduplicated generated brand assets (`docs/assets/logo.png` & `docs/assets/mascot.jpg` via `fal.ai` `flux/dev`).
- **Structured `/documentation` Suite & Live `/docs` GitHub Pages Showcase:**
  - Authored `documentation/README.md` + 8 feature guides (`01`–`08`) and flagship `README.md` (with MIT license, honest limitations, POSIX + PowerShell commands, and `0` `fw doclint` diagnostics repo-wide).
  - Built the live GitHub Pages site (`site/` -> `docs/app.wasm`, `docs/index.html`, `docs/404.html`, `docs/.nojekyll`, `docs/wasm_exec.js`) 100% using GoWebFrameWerks (`router.WithHashMode()`, typed `css`, and all 10 live interactive demos running directly in WebAssembly).
