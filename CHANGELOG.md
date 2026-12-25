# Changelog

All notable changes to **GoWebFrameWerks** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project strictly adheres to [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html). Detailed chronological engineering logs live in [notes/DEVLOG.md](./notes/DEVLOG.md).

---

## [1.27.1] - 2026-12-25

Bug-fix release adding automatic SSE reconnection, `retry:` backoff, `Last-Event-ID` resumption, and browser `online` wake-up to the `js/wasm` `rpc` stream transport so it matches native `StreamDef.Subscribe` semantics.

### Fixed

- `rpc`: extracted shared SSE retry/cursor helpers (`rpc/sse_reconnect.go`) and updated `js/wasm` `subscribeTransport` to auto-reconnect with `retry:` backoff, `Last-Event-ID`, early wake-up on browser `"online"` events, and `SingleAttempt()` / `ResumeFromCursor()` parity with native (#287).

---

## [1.27.0] - 2026-12-25

Preserves fallback declarations with repeated property names in `css.Decls`, adds typed CSS helpers for logical sizing/padding/borders, tables, text decoration, flex, and overflow, and updates `FW-SEC-UNSAFE-ATTR` to mention `style`. No exported symbol was removed or changed. Read [Migrating to v1.27.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1270).

### Added

- `css`: added typed property helpers `InlineSize`, `BlockSize`, `MinInlineSize`, `MaxInlineSize`, `PaddingBlockStart`, `PaddingBlockEnd`, `PaddingInlineStart`, `PaddingInlineEnd`, `BorderBlockStart`, `BorderBlockEnd`, `BorderInlineStart`, `BorderInlineEnd`, `BorderCollapse`, `FontVariantNumeric`, `VerticalAlign`, `TextDecorationLine`, `TextDecorationColor`, `TextDecorationThickness`, `TextUnderlineOffset`, `Flex`, `FlexShrink`, `FlexWrapValue`, `AlignItems`, `OverflowX`, and `OverflowY` (#283).

### Fixed

- `css`: `DeclsFallback` preserves distinct repeated declarations of the same property within a single call in source order so CSS fallback pairs (such as `min-height: 100vh; min-height: 100dvh`) survive emission, while `Decls` preserves its existing last-wins contract (#282).
- `internal/errcode`, `docs/error-codes.md`, `cmd/fw`: `FW-SEC-UNSAFE-ATTR` now names `style` alongside `on*` and `srcdoc` and points callers to `css.Style`, `css.CustomProp`, and `data-*` attributes (#284).

---

## [1.26.0] - 2026-12-25

Adds client-readable SSR cookies, cookie deletion with matching options, outer `Cache-Control` preservation in `app.Handler` and prerendered responses, and atomic multi-param `router.Context.SetQueries`. No exported symbol was removed or changed. Read [Migrating to v1.26.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1260).

### Added

- `rpc`: `SetClientCookie` buffers non-sensitive, client-readable cookies during SSR without forcing `HttpOnly: true`, while `SetCookie` keeps `HttpOnly: true` forced by default (#277).
- `web/storage`: `DeleteCookieWithOptions(ctx, name, opts)` expires a cookie with matching `Path`, `Domain`, `Secure`, and `SameSite` attributes while preserving the existing `DeleteCookie` signature (#278).
- `router`: `Context.SetQueries(updates map[string]string, opts ...NavOption)` applies multiple query parameter updates and removals atomically in a single navigation and skips navigating when unchanged (#280).

### Fixed

- `app`: `Handler` (SSR, `/manifest.webmanifest`, `/sw.js`) and prerendered responses only default `Cache-Control` to `no-cache` when none is already set, preserving outer middleware directives such as `private, no-store` (#279).

---

## [1.25.1] - 2026-12-25

Bug-fix release for router links, navigation contexts, default error fallbacks, and GFM task-list checkboxes in `sanitize.ProsePolicy`.

### Fixed

- `router`: `Link`/`Active` no longer mark path-plus-fragment links (e.g. `/services#brief`) as `aria-current="page"` based on path equality alone (#271).
- `router`: client-side navigation (`navigateWithConfig`) and `Prefetch` now strip the DOM event dispatch scope with `jsutil.WithoutEventDispatch` so `router.Loaded` RPC loaders no longer panic with `FW-APP-BLOCKING-HANDLER` under `fwdev` (#273).
- `router`: `renderError` now renders a safe default fallback view (`data-fw-default-error="true"`) and emits a `fwdev` warning marker when neither a layout error boundary nor `mux.ErrorPage` is registered (#274).
- `sanitize`: `ProsePolicy` now preserves read-only GFM task-list checkboxes as canonical `<input type="checkbox"[ checked=""] disabled="">` while keeping `input` out of `AllowedTags` and blocking all other input types and attributes (#275).
- `router`: `pageCtx` now derives from `navCtx` so superseding navigations immediately cancel in-flight loader contexts while keeping committed page, layout, and loader contexts open until `pageOwner` is disposed (#276).

---

## [1.25.0] - 2026-12-25

Cross-origin and custom-prefix RPC clients now work identically on native and `js/wasm` targets, `rpc.WithTrustedOrigins` answers CORS preflights and sets CORS headers, uploads run client interceptors, HTTP body reads allocate a single buffer when `Content-Length` is known, and non-framework 401/404/429/503 responses carry dedicated `FW-RPC-*` error codes. Application code builds as before. Read [Migrating to v1.25.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1250) for the small behaviour changes.

### Added

- `rpc`: `WithBaseURL` is now portable across native and `js/wasm` builds for queries, actions, streams, uploads, and batches (#260).
- `rpc`: `DefaultRPCPrefix`, `WithEndpoint(ctx, baseURL, prefix)`, `WithClientEndpoint(baseURL, prefix)`, and server `WithPathPrefix(prefix)` let clients and servers use a path prefix other than `/_fw/rpc/` (#264).
- `rpc`: `HeaderFWRequestID`, `AllowedCORSHeaders()`, and `ExposedCORSHeaders()` export the canonical CORS request and response header lists for cross-origin RPC endpoints (#261).
- `internal/errcode`, `docs/error-codes.md`, `cmd/fw`: added `FW-RPC-UNAUTHORIZED` (`RPCUnauthorized`), `FW-RPC-NOT-FOUND` (`RPCNotFound`), `FW-RPC-RATE-LIMITED` (`RPCRateLimited`), and `FW-RPC-UNAVAILABLE` (`RPCUnavailable`) for HTTP 401, 404, 429, and 503 responses without a framework JSON body (#265).

### Changed

- `rpc`: `WithTrustedOrigins` now answers `OPTIONS` CORS preflights with `204 No Content` and emits exact `Access-Control-Allow-Origin`, `Access-Control-Allow-Headers`, `Access-Control-Expose-Headers`, `Access-Control-Allow-Credentials: true`, and `Vary` headers on `HTTPHandler` and `BatchHandler` for configured trusted origins (#261).
- `rpc`: `UploadProc` and `rpc.Upload` now run registered `ClientInterceptor` hooks (such as `AuthHeaderInterceptor`) on native and `js/wasm` (`fetch` and `XMLHttpRequest`) transports with `ClientRequest.Kind == "upload"` (#262).
- `rpc`: server request bodies (`HTTPHandler`, `BatchHandler`) and native client response bodies allocate a single exact buffer when `Content-Length` is known and within limits instead of growing via repeated copies (#263).
- `rpc`: `decodeNativeHTTPError`, `decodeHTTPError`, and `batchStatusCode` share `httpStatusErrorCode`, mapping 401, 404, 429, and 503 to their dedicated `FW-RPC-*` codes; `isRetryableError` treats 401 and 404 as non-retryable (#265).

---

## [1.24.0] - 2026-12-23

Shared router layouts now stay mounted across client-side navigations, keyed lists preserve keyboard focus when rows move, `fw dev` lets browser-injected `css` styles apply in CSR mode when the app sends no CSP header, and `a11y.PositionOptions.Inset` adds per-side viewport clearances for overlays. Application code builds as before. Read [Migrating to v1.24.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1240) for the small behaviour changes.

### Added

- `a11y`: `EdgeInset` and `PositionOptions.Inset` add per-side viewport clearances (`Top`, `Right`, `Bottom`, `Left`) on top of `Padding` for overlay flip overflow checks and cross-axis shift clamping (negative, `NaN`, and infinite sides are treated as `0`), enabling popups to clear fixed bottom bars.

### Changed

- `router`, `app`, `testkit`: `mux.Layout` keeps shared outer layouts, their DOM nodes, `*rx.Owner`s, reactive state, and layout-owned head tags mounted across sibling and nested client-side navigations. Diverging inner layouts and leaf pages are disposed and swapped inside `<!--$o-->`/`<!--/$o-->` outlet markers that preserve existing SSR scope numbering. `WithA11yFocus` focus moves and live-region title announcements, `head` updates, `PathValue` extraction, and scroll save/restore continue to run automatically (#259).
- `fw dev`: when `features.ssrMode` is `"csr"` and the app server sends no `Content-Security-Policy` header, the dev proxy's default policy sets `style-src 'self' 'unsafe-inline'` so runtime styles injected by the `css` package are not refused. App-provided policies are preserved with dev `connect-src` merged, and SSR modes keep strict `style-src 'self'` without `'unsafe-inline'` (#258).
- `app`, `cmd/fw`, `testkit`: moving an already-connected DOM node uses `parent.moveBefore(node, before)` when available (Chromium 133+), falling back to `insertBefore`/`appendChild` while restoring `document.activeElement` with `{ preventScroll: true }` if the move dropped focus. The JS DOM bridge's `swapRows` uses the same strategy. `testkit` simulates focus drop on raw `setChildren` moves while preserving focus on keyed list moves (#255).

### Fixed

- `router`: `KeepAlive()` same-pattern route reuse now runs `WithA11yFocus` focus move and title announcement without incrementing `onCommit` remounts, saves scroll position before `setLocation` triggers synchronous `h.Key` outlet swaps, and evicts cached entries whose enclosing persistent layout chain is no longer mounted (#259).
- `app`, `testkit`: `h.Shortcut`, `h.OnDocument`, and `h.OnWindow` listeners owned by an inactive `KeepAlive()` route ignore background document/window events until the route is reactivated (#259).

## [1.23.1] - 2026-12-23

### Changed

- `rx`: the parts of `Memo.Get`, `Field` and `KeyedList.SetAll` that do not depend on the type are compiled once instead of for every type. A test program with 40 memo types, 40 store fields and 30 list types is 32% smaller, and 15% smaller when compressed. Reading a memo is about a third faster. Setting a store field takes 8 to 16% longer, and creating a list takes about 25 ns more per row (#251).

## [1.23.0] - 2026-12-23

A page that writes its state to the address is built once, a page can send the visitor elsewhere during the first load, and tests can send a key from a text field. Application code builds as before. Read [Migrating to v1.23.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1230) for the small behaviour changes.

### Added

- `testkit`: `EventData.TargetEditable` says that a key dispatched on the document or window came from a text field (#254).
- `fw mcp`: `fw_replay_to_test` turns a recorded RPC response that arrived late, marked `deferred` with the name of its call, into a `testkit.DeferredQuery`, so the generated test delivers the responses in the recorded order (#152).

### Fixed

- `router`: a page that calls `SetQuery`, or navigates to its own address, while it is being built is built once. The change takes effect when the page is on screen. This covers `rx.Effect` in a page function, on the first load and after a navigation, with `router.Loaded` too (#253).
- `router`: a page that navigates to another page while it is built for the first load leads there. The first page used to replace the second one again (#253).
- `app`: when server HTML cannot be hydrated and the page is drawn again, its effects and address changes belong to the new page (#253).
- `testkit`: a key dispatched on an input, textarea, select or `contenteditable` element reports `TargetEditable`, as in a browser. A key dispatched on the document or window takes it from the focused element, so `h.SkipEditable` can be tested (#254).

## [1.22.0] - 2026-12-22

Twenty issues in one release: Markdown drawn as elements, service workers that switch versions safely, relative router targets, and many fixes for content that arrives after the first mount. Application code builds as before. Read [Migrating to v1.22.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1220) before upgrading: `testkit` now fails a test with a selector it cannot evaluate, and a service worker no longer keeps visited pages.

### Added

- `content/markdown`: `Nodes` renders Markdown as elements, in the browser and on the server, with the syntax, link rules and size limit of `Render`. HTML in the source is shown as text. `Live` shows Markdown that streams in or is edited; blocks that have not changed keep their elements, so selection and focus survive. New options: `WithHeadingLevel`, `WithImages`, `WithIDPrefix`, `WithBareLinks` and `WithCodeLabel` (#250).
- `web/pwa`: `ServerConfig.Shell` answers every navigation from the store of the running version, so an app starts offline at any address. `Network` lists path prefixes the worker never touches. `Files` are stored all or none and checked against a SHA-256; a `.gz` file is stored compressed. `CacheName` keeps several apps on one origin apart (#249).
- `web/pwa`: `Registration.State(t)` tells whether a new version is installing, waiting, active or failed, with the reason. `Controller.SetWorkerState` simulates it in native tests, and `ErrUpdateReplaced` reports a waiting version that was discarded (#249).
- `web/observers`: `VisualViewport` follows the part of the page a person sees. Its `Covered` says how far a fixed bar must move up to stand above the on-screen keyboard, and stays 0 while someone only zooms in. `Mocks.SetVisualViewport` sets it in tests (#242).
- `web/device`: `ResizeImage` makes a picture held as bytes smaller and upright, and always removes its metadata, such as the place a photo was taken. `WithImageResizeProvider` supplies a result or an error in tests (#243).
- `a11y`: `Also`, in `FocusTrapOpts`, `DialogOptions` and `DrawerOptions`, takes further elements into a focus trap, and `TrapPart` registers an element that belongs to every open trap (#245).
- `h`: `Event.DataTypes` and `Event.HasFiles` tell what is dragged before it is dropped, and `Event.SetDropEffect` sets what the pointer shows. `testkit.EventData.DataTypes` and `TestDOM.DropEffect` cover them in tests (#244).
- `testkit`: selectors support `^=`, `$=`, `*=`, `~=` and `|=` with the flags `i` and `s` (#240).
- `router`: `WithMergeQuery` and `LinkOptions.MergeQuery` keep the current query parameters and lay those of the target over them, so a record opens over a list and the list keeps its filters (#247).
- `fw dev`: a response with the header `X-FW-Dev: off`, or with a policy that has a `sandbox` directive, reaches the browser as the app sent it (#235).

### Changed

- `testkit`: a selector that cannot be evaluated fails the test in `QueryAll`, `QueryAllHandles`, `h.Delegate` and the lookups of `h.ElRef`. It used to match nothing, so a check that something is absent always passed (#240).
- `testkit`: `Flush`, the queries and the actions wait for a drawing on another goroutine, as a browser's single thread does (#236).
- `a11y`: Tab reaches the buttons of a toast in `ToastManager.Region` while a dialog or drawer is open (#245).
- `web/pwa`: `ApplyUpdate` returns when the new version controls the page, or when its context ends, so call it in `app.Go`. `fw vet` reports a direct call in an event handler (#249).
- `web/pwa`: the service worker does not store visited pages any more, and an installation fails when a file in `PrecacheURLs` is redirected, arrives as a login page, or is a page marked `private` or `no-store` (#249).
- `web/observers`: a value that cannot be observed is reported in the browser console, or on standard error in native tests, where mocks deliver no updates for it any more (#246).
- `content/markdown`: `Render` and its options also build for js/wasm. Its output is the same (#250).
- `router`: `Link`, `Navigate`, `Go`, `Replace` and `Prefetch` read a target that starts with `?` or `#`, and the empty target, relative to the current address, as a browser does. Guard redirects do too. `?open=7` on `/budgets` is `/budgets?open=7`; it used to lead to `/?open=7`. The `href` that a link renders is the full address, on the server too (#247).
- `router`: `SetQuery` keeps the scroll position. `WithScroll(true)` makes it scroll, and now also scrolls to the top when a navigation stays on the page (#248).
- `router`: `Prefetch` adds the sticky query parameters, as `Navigate` does (#247).

### Fixed

- `app`, `anim`: an entrance inside a branch that `h.Key` swaps, or in a list row that arrives later, plays and ends visible. Mount hooks of such content run once it is in the page. An entrance whose element is not in the page is skipped, so its content is never left invisible (#238).
- `app`: a branch or row that is drawn inside an `h.Svg` after the first mount is made of SVG elements. Before, the browser did not draw it (#234).
- `app`, `testkit`: `h.Shortcut` with a delay, `h.OnDocument` and `h.OnWindow` work in an `h.Fragment`, mounted and hydrated. An item that needs an element is named in the console of a development build and in the test log (#241).
- `h`: `Event.PointerType` and `Event.PointerID` are set for `click`, `auxclick` and `contextmenu` (#239).
- `rx`: a computation no longer misses an update for good when another goroutine writes a signal while the memos it reads are being checked (#231).
- `testkit`: the content of an `h.Portal` is removed with the branch that drew it, as in the browser (#232).
- `web/pwa`: a running service worker no longer mixes files of two versions and looks only in its own cache. An offline navigation to a page that is not stored shows a short offline page instead of a browser error (#249).
- `web/observers`: `ObserveIntersection`, `ObserveResize` and `ObserveMutation` work with the `*h.ElRef` from `h.OnMount`. Before, they never reported anything (#246).
- `router`: a navigation changes the path, its parameters, the whole query and the modal state at once. A computation that follows two query keys no longer runs with one old and one new value (#237).
- `rpc`: a stream with nothing to send is no longer cut off after 15 seconds over HTTP/2. `WithStreamWriteTimeout` limits the time one event takes to reach the client, over WebSocket too, and a client that stops reading is still cut off (#230).
- `router`: a click on a link with `NoStickyQuery` goes to the address its `href` shows (#247).
- `fw dev`: the sources of the dev client are added to the `connect-src` an app sends instead of replacing it, in every policy header, report-only ones too (#235).

## [1.21.0] - 2026-12-22

Passkeys that can unlock encrypted data, lists whose row heights are only known once drawn, printing, photo shrinking and safe previews of held bytes, notifications that open an address, a testkit mount without server HTML, and a `fw dev` that never fails a build silently. `testkit` names now match the browser's, so read [Migrating to v1.21.0](docs/07-cli-mcp-testing-security.md#migrating-to-v1210) if your tests write decoration into a name.

### Added

- `auth`: passkeys support the WebAuthn `prf` extension, so a passkey can unlock data encrypted on the device: `PasskeyPRF`, `PRF` on the create and request options, `PRFByCredential` for inputs per passkey, and `PRFEnabled` and `PRF` on both results. Results are key material and stay out of JSON and printed output. `fw_webauthn` takes `prf: none|signin|create` (#222).
- `virtual`: `Options.Measure` lays out rows whose height is only known once drawn. It measures them with one `ResizeObserver` and corrects the scroll offset before paint, so visible rows do not jump. `StickToEnd` follows the end of chats and logs, and `ScrollController.ScrollToEnd` scrolls to the last row (#213).
- `web/observers`: `ObserveResizeGroup` watches many elements with one observer (#213).
- `rx`: `WithKeepOnError`, and `rpc.WithKeepDataOnError` for `rpc.UseQuery`, keep the last value next to `Err` after a failed refetch, for the same source key only. `WithKeepPrevious` still drops it, and its documentation now says so (#212).
- `testkit`: `Env.MountApp()` starts an `*app.App` at `InitialURL` the way `App.Mount` does in a browser, without server HTML. `TestDOM.Router()` gives a test `Navigate`, `Back` and `Forward` (#211).
- `web/device`: `Print` and `PrintWithOptions` open the print window once pending renders are in the DOM and return when it closes. `Title` names the saved PDF (#221).
- `web/device`: `File.Shrink` makes a picture smaller and turns it upright in the browser, before its bytes enter Wasm memory (#219).
- `web/device`: `PreviewBytes` and `OpenBlob` show a picture or a PDF the app holds as bytes, in the page or in a new tab. Only PNG, JPEG, GIF, WebP, AVIF and, for `OpenBlob`, PDF are accepted, with an exact type and matching first bytes (#218).
- `web/device` and `web/pwa`: `NotificationOptions.URL` is the address that a press opens, through the `Notification` constructor and through the service worker, also when the page has been closed. The generated service worker reuses an open window through its router and accepts only addresses of its own origin (#217).
- `router`: `(*Context).ReplaceRedirect` puts the target of a redirect in the address bar, for code that resolves the first URL itself (#225).
- `router`: `(*Context).Arrival` says how the user reached the page: `ArrivedFirst`, `ArrivedByLink`, `ArrivedByHistory` or `ArrivedByReload` (#227).
- `web/graphics` and `anim`: `AnimOptions.Delay`, `Transition.Delay` and `Transition.ExitDelay`, and the `WithDelay` and `WithExitDelay` preset options, wait before an animation starts. An entering element shows its first keyframe meanwhile. `Presence`, `ForFLIP` and `Replay` honour them (#228).
- DevTools: the in-page dev overlay (Ctrl+Shift+D) has Signals, Tree and Why tabs. The release workflow submits the extension to the Chrome Web Store once the store secrets are set; see [docs/devtools-extension-store.md](docs/devtools-extension-store.md) (#146).

### Changed

- `testkit`: names match the browser's, which can change what existing tests match. `ByRole`, `FindByRole`, `TryFindByRole` and `ByLabel` leave out text inside `aria-hidden="true"`, `hidden` or `inert`, follow `aria-labelledby` and nested `aria-label`, and treat runs of white space as one space. The dev client's page-built snapshot and the focus order of `fw_a11y_audit` follow the same rules (#220).
- `router`: `PathValue`, `Query` and `QueryAll` read in a page function return the values of the page being built, not those of the page being left (#224).
- `web/pwa`: a press on a notification without a usable address focuses the open window where it is, instead of opening a second one at `/` (#217).
- `fw dev`: while no app server is up, pages answer `500` with the reason instead of `200`. `fw dev --json` writes one event per line (#214).
- DevTools panel: selecting a component keeps the panel in view. **Show in Elements** or a double click reveals the element (#146).

### Fixed

- `router`: a guard redirect on the first page load replaces the old address with the target, including its query and fragment, on client-rendered and hydrated pages (#225).
- `router`: `Location(t)`, `Path(t)`, `IsModal(t)` and `ModalBackgroundPath(t)` are tracked when read while the page is being built, so `rx.NewResourceSource` over them loads again after a same-route navigation (#224).
- `app`: a bound text or number that follows an `h.Key`, `h.If` or other block without an element of its own, or a bound text that starts empty, updates in place on client-mounted pages. A development build hydrates a branch that ends in a static element after a reactive block. The `h.Key` redraw after a full load, fixed in v1.20.0, now has real-browser tests (#223).
- `a11y`: a dialog or focus trap whose `InitialFocus` is a `div` with `tabindex="-1"`, a link or an SVG element no longer stops the app. The same kind of panic is fixed for popups inside an SVG `foreignObject`, `ElRef` methods on elements without them, `Event.Files` and `device.BindFiles` on custom elements, a replaced `window.confirm`, and a `fetch` that rejects with a value that is not an Error (#216).
- `validate`: `TypedForm` and `Form` methods, such as `Reset`, no longer lock up when an effect that watches the form calls another one, such as `Validate`. Effects run once, after the whole change (#226).
- `web/device`: `PreviewURL` of a `NewMemoryFile` picture is no longer empty (#218).
- `fw dev`: every failed build is printed on the terminal as `fw build` prints it, including errors of the machine such as a full disk. A file that only a `//go:embed` pattern names starts a build, also when the pattern matched nothing before. `fw build` and `fw release` no longer fail without a reason. New codes: `FW-BUILD-FAILED`, `FW-DEV-SERVER` (#214).
- `rx`: a `Resource` load that a newer one replaced no longer briefly publishes `context.Canceled` as a failure (#212).
- `testkit`: `HydrateSSR` binds the app's feature flags (#211).
- DevTools panel: source links open the file in the editor (#146).

## [1.20.0] - 2026-12-22

Smaller pages and safer responses by default (gzip, SSR security headers, ETags for public files), control over when the Wasm download starts, a per-path Content-Security-Policy, request reads during SSR, new components (modal dialogs, iframes, responsive images), Markdown content, and a managed-browser test lane. Some defaults changed, so read [Behaviour changes](#behaviour-changes) before upgrading. See the [migration notes](docs/07-cli-mcp-testing-security.md#migrating-to-v1200), the [API changelog](docs/api-changelog.json) and the [debugging guide](docs/14-devtools-and-debugging.md).

### Added

**Server and SSR**

- `app`: `WithCompression(level)` and `WithoutCompression()` set gzip for SSR documents and text public files (#166).
- `app`: `WithEarlyHints` sends `Link` preload headers, and a 103 Early Hints response on HTTP/2 and later, for the loader, the Wasm module and any `PreloadHint` (#187).
- `app`: `WithClientLoad(LoadEager | LoadAfterPaint | LoadIdle)` chooses when an SSR page starts its Wasm download (#168).
- `app`: `WithBootIndicator` shows a progress bar while the Wasm loads. The loader sets `data-fw-boot` on `<html>` and dispatches `fw:boot-progress` and `fw:boot-error` (#164).
- `app`: `CSP` and `CSPForPath` add sources to the SSR Content-Security-Policy per app and per path, keeping the defaults and the nonce. Invalid sources fail with `FW-APP-CSP-SOURCE` (#207).
- `app`: `WithPermissionsPolicy`, `WithCrossOriginResourcePolicy`, `WithCrossOriginOpenerPolicy`, `WithHSTS` and `WithContentLanguage` configure the SSR security headers (#186).
- `app`: `Cookie(ctx, name)` and `Header(ctx, name)` read the visitor's request during SSR, buffered or streamed (#182).
- `app`: `WithExternalCSS` and `WithExternalCSSAbove` move global and token CSS into one content-hashed, cacheable sheet (#169).
- `app`: `PublicCache(policy)` sets Cache-Control per public-file path (#167).
- `app`: `WithPrerendered` and `WithStaticPaths` serve prerendered pages. `fw export --target static --ssr` writes them (#177).
- `app`: `NewConcurrencyGateWith` takes `GateExempt`, `GateOnShed` and `GateOnShedFunc` (#191).
- `app`: `AltSvc`, `ShutdownHTTP3` and `WithHTTP3Liveness` cover HTTP/3 advertisement, shutdown and liveness. `HTTP3Options.Retry` sets a retry policy. The adapter is the nested `app/h3quic` module (#176).
- `app`: `EnhanceLive` keeps enhancing elements that are added later, and `EnhanceOnViewport` enhances elements already in view at once (#192).
- `rpc`: `CallFromContext`, `Cookie` and `RequestHeader` let a handler read the request in HTTP, SSR, form, stream and upload calls (#201).
- `rpc`: `JSONCodec()` is exported, and the registry supplies it as the boot codec (#199).
- `storage`: `CookieSignal` is a reactive signal backed by one cookie, usable in the browser and during SSR (#188).
- `router`: `StickyQuery` keeps named query parameters, with a trailing `*` for a prefix, across in-app navigations. `WithoutStickyQuery` and `LinkOptions.NoStickyQuery` opt out (#200).
- `router`: `(*Mux).Patterns()` lists the registered route patterns (#177).
- `router`: `WithViewTransition` now also puts the `@view-transition` rule in SSR documents (#165).
- `css`: `ViewTransition` emits the `@view-transition` rule, with `ViewTransitionNavigationAuto` or `ViewTransitionNavigationNone` (#165).
- `head`: `Link` and `MetaMedia` emit icon, manifest, feed and media tags, with type, title, hreflang, media and sizes (#159).
- `head`: `PrePaint` sets an attribute on `<html>` before first paint, from a listed storage key, a cookie, `prefers-color-scheme` or a fallback (#181).
- `i18n`: `Config.NoAcceptLanguage` and `Config.NoCookie`, `Path`, `BoundLocale` and `WithDefaultLocale` for path-prefixed sites. A route-bound locale sets the document `lang` (#160).
- `i18n`: `MergePlurals` combines plural tables, and `Plural` falls back to `key.<category>` and then `key.other` (#193).
- `sanitize`: `ProsePolicy`, `Policy.Clone` and `Policy.With` for Markdown and prose output (#196).

**Components and HTML**

- `h`: `Group` bundles children. `Items` is now a deprecated alias of it (#184).
- `h`: `WithContext(ctx, node)` passes the page's values into `If`, `Switch`, `Key` and `For` branches (#203).
- `h`: `RawFragment(sanitize.SafeHTML)` inserts sanitized HTML with no wrapper element (#206).
- `h`: `IFrame` renders an embed from an allow-list of origins, with a required title, sandbox, Permissions Policy features and referrer policy. `Elem` still blocks `iframe`. With the boot replay, `h.On("load")` and `h.On("error")` also run for an image or frame that finished before hydration (#208).
- `h`: `ModalDialog` binds a `<dialog>` to an open signal, and `ModalBody` renders only while it is open (#205).
- `h`: `Image` takes `ImageEager`, `ImageFetchPriority`, `ImageDecoding` and `ImageAboveFold` (#190).
- `h`: `fw build` writes responsive AVIF, WebP and JPEG or PNG variants when `fw.json` has an `images` section (#194). `ParseImageManifest`, `ImageFallback` and `ImageEntry.Negotiate` render the `<picture>` from `fw-images.json`.
- `h`: `NewSVGSymbol`, `SVGSprite`, `SVGSymbol.Use` and `UseLabelled` draw a repeated icon with `<use>` (#185).
- `a11y`: `SkipLinkWith` takes a `css.Style` override, and `SkipLink` follows the theme tokens (#189).
- `web/intl`: `DateTimeOptions` gains `Year`, `Month`, `Day` and `Weekday` (#163).
- `web/observers`: `ScrollSpy` reports the section in the top 40% of the viewport (#192).

**Other packages**

- `auth`: `HashPassword` and `VerifyPassword` use Argon2id in PHC form, with a rehash flag. `NewTOTPSecret`, `TOTPURI` and `VerifyTOTP` check RFC 6238 one-time codes and refuse a code that was already accepted. Native builds only (#198).
- `content/markdown`: `Render` turns CommonMark and GFM tables into sanitized HTML with heading IDs, safe links and lazy images. `Meta` gives a table of contents, excerpt and reading time, and `Loader` feeds `content.LoadCollection`. Native builds only (#197).
- `replay`: `DiffHTML`, `Stamp`, `ValidateExpectations` and `ReportOf` record a baseline, check its hashes and report the first divergence (#130).

**Tooling and agents**

- `fw test`: `--lane matrix` runs the `fw_matrix` checks and fails on accessibility findings that the `dev.matrix` baseline in `fw.json` does not accept (#140).
- `fw test`: the `browser` and `perf` lanes run in the managed browsers of a running `fw dev` (#131). `fw_test_run` writes a run record, and `fw_test_failures` reads back the failing lanes and their artifacts (#131).
- `fw replay run` plays a `.fwreplay.json` into a managed browser or the testkit, and reports the first step whose DOM differs. It exits 1 on divergence (#130).
- `fw export --target static --ssr` prerenders SSR pages to static files with hash-based CSP (#177).
- `fw size` breaks Wasm down by package, and `--page` splits the served CSS by source (#173, #169).
- `fw check` reports framework and Wire module versions that do not work together, validates procedure bindings and flags deployment mistakes (#95).
- `fw generate` writes the form fields, table columns and tool examples that `fw.gen.json` selects (#95).
- `fw_route_list` finds `Handle`, `HandleIndex` and `HandleFunc` registrations (#156).
- `fw_cpu_profile` gives the Go file and line of each Wasm function (#142).
- `fw_console` names Wasm frames from the app's symbol map (#127). `fw_wait_for` accepts `noPendingResources` (#127).
- `fw_net_fault` closes a gRPC-WebSocket by method and takes binary bodies with `bodyBase64` (#143).
- `fw_a11y_audit` names the source of each finding (#139). `fw_matrix` runs an accessibility check in every cell and reports i18n keys with no message in the cell's locale (#140).
- `fw_profile` runs its actions as trusted input in a managed browser (#137).
- `fw_server_log` returns the app server's recent output and any startup failure (#161).
- `fw` commands answer `--help`, `-h` and `fw help <command>` with their flags and an example (#180).
- `fw help` lists every flag each command's parser accepts, once, with the default the parser gives, and a test fails when the help drifts from the parsers (#161).
- Agent skills `debug-a-page` and `test-a-change`, with matching MCP prompts, and a seeded-bug eval (#133).
- `fw vet` reports `FW-VET-BRANCH-CTX` and `FW-VET-DEVTOOLS-TEST`, and flags bare-scheme and wildcard CSP sources (#203, #128, #207).
- `fw_signal_list`, `fw_signal_set` and the devtools signals API use a dev signal's automatic name, so it can be read and set (#179).
- `fw symbolicate --wasm` maps `wasm-function` frames to Go file and line for dev and stripped modules, and `fw_wasm_debug` breaks at a Go line, steps by Go line and reads raw linear memory at the pause (#145).
- `fw new` pins a released framework version in the generated `go.mod`. The feed template pins Wire v0.3.0 (#95). Its publish goes through the idempotency middleware, so a retry with the same `Idempotency-Key` commits one post, and its auth gate and retry are tested and run by `feedctl` in CI (#97).
- `scripts/downstream/feedproof` runs the feed end to end with published Widgets and Wire: two servers on one PostgreSQL database, Chrome, a native gRPC client and MCP tools. It covers a streamed suggestion, an approval with a lost reply, and a rolling restart under a tab built with v1.19.0 (#97). See the [feed integration status](docs/feed-integration.md).
- A Chrome DevTools extension with a GoWebFrameWerks panel for components, signals, causality, breaks and probes. Its Recorder export writes `.fwreplay.json` (#146).
- In `fw dev` builds, event handlers, effects, timers and RPC completions run as console tasks, so async stacks name their origin. `window.__FW_ASYNC_STACKS = false` turns this off (#146).
- `fw dev` shows a recovered handler or render panic in the dev overlay with its code and hint (#195).

### Behaviour changes

- **gzip is on by default** for SSR documents and text public files, with q-values in `Accept-Encoding`. Use `WithoutCompression()` behind a CDN that already compresses, or on a page that reflects request input next to a secret that is not in a cookie (#166).
- **Wasm preload is low priority.** Under SSR the preload and the loader's fetch carry `fetchpriority="low"`, so fonts and images come first. The default is `LoadEager`, which keeps the preload. Use `LoadAfterPaint` or `LoadIdle` to move the download later (#168).
- **Fewer hydration marker comments.** A bound text or number that is the only child of its element writes no closing marker. Hydration is unchanged, but exact-HTML snapshots of SSR output change (#185).
- **SSR security headers are on by default.** `Permissions-Policy` turns off `hid`, `midi`, `serial`, `usb` and `xr-spatial-tracking`. `Cross-Origin-Resource-Policy: same-origin` is sent on HTML. `Strict-Transport-Security` (one year, no `includeSubDomains`) is sent only over HTTPS, never for `localhost` or an IP literal. `Content-Language` follows the locale when `WithI18n` is set. `Cross-Origin-Opener-Policy` stays off unless it is enabled (#186).
- **The SSR route cache does not store a render that read a cookie or header.** Routes that read nothing stay cacheable (#182).
- **Boot codec defaults to JSON** when `app.WithRPC` is set, so `router.Loaded` data needs no `WithBootCodec`. An explicit codec still wins (#199).
- **`fw test --lane browser` runs in managed browsers** unless `--url` or `--script` is given. It needs a running `fw dev` (#131).
- **`fw test --lane perf` checks Web Vitals** against fixed thresholds in a managed browser. Without one it was skipped (#131).
- **`LiveCollection` `stop()` inside a poll returns without waiting** for the poll to end. It used to deadlock when a watcher or `load` called it (#132).
- **Shed requests get `Cache-Control: no-store`** from the default 503 of the concurrency gate (#191).
- **`fw dev` builds into `.fw/dev`**, so a development rebuild no longer replaces the release `dist`. A server built without `-tags=production` logs at startup that development checks are on (#174).
- **`fw release` minifies `loader.js` and `wasm_exec.js`** before hashing, so SRI and the manifest describe the minified bytes. It ships the smaller of the raw Wasm and the `wasm-opt` build after Brotli (#170, #175).
- **`/_fw/assets` never serves** `*.map`, `*.sym`, `*.sym.json` or `*.debug.wasm`, or a compressed copy of one (#175).
- **Native number formatting matches Chromium** for `es`, `es-MX`, `ar`, `pl`, `pt-PT` and other locales, so server output for them changes (#162).
- **`h.Items` is deprecated** in favour of `h.Group`. It still works (#184).
- **`app.RenderNodeSSR` compiles in Wasm builds** and panics with `FW-APP-INVALID-CONFIG` there. It used to fail to build (#183).
- **`devtools.Break` pauses in a person's tab.** In `fwdev` builds an unconfigured `Break` runs a `debugger` statement, so Chrome pauses when DevTools is open. A managed agent session only records (#128). Production builds are unchanged.
- **Dev signals are named by source location** (`dir/file.go:line`) in `fwdev` builds unless they have a `DevKey` (#179).
- **`fw check` fails** on framework or Wire versions that cannot be used together (`FW-CHECK-VERSION`, `FW-CHECK-PROVIDER`), on unbound typed procedures (`FW-CHECK-BINDING`) and on deployment mistakes (`FW-CHECK-DEPLOY`) (#95).
- **In a managed browser, a write already delivered to the page is not sent again** when the page drops. The caller gets `FW-MCP-PAGE-LOST`, which is not retryable. Reads and writes still queued for the page are sent to the page that reconnects (#180).
- **Public files carry an ETag and answer `If-None-Match` with 304** (#167).

### Changed

- The feed from `fw new` keeps its server-rendered posts at hydration (#97).
- A keyed RPC query (`rx.WithKey`) puts its server-rendered value in the page's boot data without a codec option. The client reuses it at hydration and does not fetch again. The page then carries the whole query result, so return only what the visitor may see (#97).
- A streamed SSR frame carries its CSS and resource data before its template and ends with an empty comment (no issue).
- The default inline CSS merges adjacent rules of one `@layer`, which keeps the cascade order and shrinks the page (#169).

### Fixed

- A streamed `h.Suspense` section no longer goes blank when the network splits the response inside its chunk. The browser swapped in a template that was only partly parsed. Earlier releases have this fault too (no issue).
- Same-route `#fragment` links scroll to their target, and clicking the same hash again scrolls again (#158).
- `head.Link` and `head.Alternate` no longer replace each other's `<link>` nodes after hydration (#159).
- A preload link has its `as` and `crossorigin` set before it is connected, so Chrome fetches it in the right mode (#202).
- Server-side `web/storage` is scoped to one request. Writes made during an SSR render no longer reach later requests (#178).
- `fw dev` proxies a compressed HTML response without breaking it, and keeps a stream whose app answered before the request body was passed on (#204, #143).
- A gRPC-WebSocket closed with an error code now lets the client read the code. The close frame is sent, the server half-closes and discards unread input for at most one second, so a client's unread input cannot reset the socket before the frame arrives (no issue).
- `fw dev` opens the browser only after the first build succeeds, shows a failed build in the page, and reconnects at once after a reload (#180).
- `fw vet` no longer reports browser-only files for `FW-VET-GLOBAL-SIGNAL`, and patches `FW-VET-WASM-REFLECT-SORT` only when the rewrite compiles (#172).
- `fw new` never writes a `+dirty` or pseudo-version into `go.mod` (#95).
- `fw_trace` and `fw_profile` report a failed restore of the emulated CPU rate instead of dropping it, and a Linux browser test checks the rate during and after a throttled trace (#157).
- `fw_navigate` and `fw_reload` on a managed browser return once the new page has connected, so the next call acts on it and not on the page being replaced (no issue).
- `fw dev` pages close their live-reload stream when they go into the back/forward cache. Six held streams used up the browser's connections, and the app's own requests then waited. A restored page that missed a build loads again (no issue).
- `fw dev` shows the build state or the build error on the page it serves before the first build, and names no asset that does not exist yet (no issue).
- The app answers `/favicon.ico` with 204 when it has no icon file or route, in place of a logged 404 (no issue).
- The feed from `fw new` shows a sign-in form to a browser without a session, where it sent a bare 401 (no issue).
- A closed or hung tab stops being listed by `fw_browser_list` after 30 seconds without a reply, and `fw_signal_list` says when it lists only keyed and registered signals (#171).
- The loader reports a Wasm HTTP error as an HTTP error, not as an SRI failure (#164, #168, #170).
- The replay DOM diff no longer panics on non-ASCII text in a script or style block (#132).
- Hydrated elements run their `OnUnmount` hook, including inside `If` branches and keyed rows. The same fix applies to `testkit` (no issue).
- A list inside a static element after a conditional no longer fails hydration (#185).

### Known limits

- Go writes no DWARF for `js/wasm`. TinyGo's DWARF does not map to the final module under asyncify, so `fw dev --compiler tinygo --debug` is not recommended (#134).
- Delve does not support `windows/arm64`, so `fw debug` reports `FW-DEBUG-DLV-MISSING` there.
- macOS has no parent-death signal: a force-killed `fw` leaves the app server running.

---

## [1.19.0] - 2026-12-20

Debugging and testing that a coding agent can drive through `fw dev` and `fw mcp` (#135), and opt-in build retirement, SSR shell fallback and resolved-peer checks (#110, #93, #106). The branch that carried this work was numbered 1.18.0 before another 1.18.0 was published, so it ships as 1.19.0. See the [migration notes](docs/07-cli-mcp-testing-security.md#migrating-to-v1190) and the [debugging guide](docs/14-devtools-and-debugging.md).

### Added

- `fw`: headless Chrome or Edge sessions owned by the dev server. `fw_browser_open`, `fw_browser_close` and `fw_browser_list`, `fw dev --browser` and `fw browser open|close|list` start and stop them, over a standard-library DevTools Protocol client (#126, #136). `fw_snapshot` with `includeScreenshot` returns a PNG from them. Set `FW_CHROME` to choose the browser.
- `fw mcp`: `fw_console`, `fw_network`, `fw_wait_for` and `fw_screenshot` read a session's console, CSP violations and redacted fetch and RPC traffic, wait for a condition instead of sleeping and capture a PNG; errors and CSP violations are also sent as alerts, and `fw_drive` gains a `waitFor` step (#127).
- `fw mcp`: in managed browsers `fw_drive` sends trusted input with hit testing, touch, drag and IME composition; a covered target is reported and not sent (#137).
- `devtools`: `Break` records a pause snapshot and `Probe` a logpoint, with typed fields (`Str`, `Int`, `Float`, `Bool`, `Any`), `ConfigureBreak`, `EnableProbes` and `Stacks`; all compile to nothing without `-tags fwdev`. The `fw_breaks`, `fw_break_config`, `fw_probes` and `fw_stack` tools read them from a live page. `fwlog.RedactValue` applies the log redaction rules to one value (#128).
- `fw debug test`, `fw debug replay` (with `--vscode`) and the `fw_debug_*` MCP tools step through native Go with Delve, including from a `.fwreplay.json` session; `fw doctor` reports `dlv` (#129).
- `rx`: `DevName` names a component. `fw_component_tree`, `fw_component` and `fw_highlight` find components by function, source line and row key (#138).
- `fw mcp`: `fw_snapshot` returns Chrome's accessibility tree in managed browsers, and `fw_a11y_audit` reports contrast, naming, ARIA, keyboard and focus-trap findings (#139).
- `fw mcp`: `fw_emulate` sets viewport, color scheme, contrast, motion, locale, timezone, throttling and vision deficiencies, and `fw_matrix` runs checks and screenshots over a grid of them (#140, partial).
- `fw mcp`: `fw_styles` traces computed styles to the Go `file:line` of the `css.Style` that wrote them, and `fw_css_coverage` lists unused styles (#141).
- `fw mcp`: `fw_trace` records a Chrome trace, `fw_cpu_profile` writes a pprof profile with Go names and `fw_metrics` reports Web Vitals; recordings from two tabs of one browser take turns (#142).
- `fw mcp`: `fw_net_fault` and `fw_offline` fail, delay, hang or answer requests and close WebSockets, and `fw_network` lists WebSocket and gRPC-WebSocket frames (#143).
- `fw mcp`: Web Workers and service workers are attached with their console output and requests labelled; `fw_targets`, `fw_storage`, `fw_permissions` and `fw_webauthn` (virtual passkeys) are new, and `fw_browser_open` takes `sameContext` for a second tab (#144).
- Tests and CI: an `agent-bridge-e2e` job calls every live-session MCP tool over stdio and HTTP against a real browser (#125); a `time.Sleep` check for tests, a per-package coverage ratchet and an `examples-smoke` job (#132).

- `rpc/grpcws`: `WithBuildVersionSource(src)` retires old client builds from the versions an application gave `app.WithBuildVersion` and `app.WithToleratedBuildVersions`, so they are stated once. `*app.App` implements it through the new `BuildVersions()`. An explicit `WithBuildPolicy` still wins, and nothing is retired while no build version is set (#110).
- `app`: `WithSSRShellFallback(skipPatterns...)` answers a GET or HEAD that SSR admission rejects, or whose SSR deadline expires in the queue, with the client-render shell instead of a 503. The shell carries the nonce, assets and head defaults, no loader runs and no data is sent, and it is marked `Cache-Control: no-store`. `WithSSRObserver` reports it as `SSRShell`. Other methods and the listed routes keep the 503 (#93).
- `app`, `rpc` and `rpc/grpcws`: opt-in use of the endpoint `app.ResolvePeer` validated. `app.WithResolvedPeer()` and `rpc.WithResolvedPeer()` run the RPC CSRF check against the external host, fill the new `rpc.Call.ClientAddr` (also on uploads and in-process SSR calls) and add the client to security logs. `rpc.WithFormResolvedPeer()` does the same for form handlers, `rpc.RateLimitConfig.UseResolvedClient` keys RPC rate limits by it, and `grpcws.WithResolvedPeer()` runs the same-host WebSocket Origin check, over HTTP/1.1 and HTTP/2, against the external host and scheme. A request without a validated peer, including one with forged forwarding headers, is judged exactly as before (#106).
- `css`: `RangeProgressGecko` styles Firefox's filled range track. A new workflow, `browser-css-cross.yml`, checks the range helpers in Chromium, Firefox and WebKit by their painted pixels (#62).

### Changed

- `fw mcp`: `fw_signal_list`, `fw_signal_get`, `fw_signal_set` and `fw_inspect` now redact signal values with a secret name, bearer tokens, JWTs, known API-key prefixes and email addresses.
- `fw mcp`: `fw_drive`, `fw_profile` with actions, `fw_signal_set`, `fw_navigate` and `fw_reload` no longer schedule a rebuild, which reloaded the page and lost the state just made. They still need the write lease.
- `fw mcp`: `fw_snapshot` with `includeScreenshot` fails with `FW-MCP-SCREENSHOT-UNSUPPORTED` when no screenshot can be taken, instead of succeeding without one (#124).
- Docs: Go writes no DWARF for `js/wasm`, so the claims of Go source breakpoints in Chrome are removed; `fw build --fast-no-dwarf` leaves function names in place (#124).

### Fixed

- `fw`: an `fw_drive` click that navigates the page, such as a link, a form or a build-retirement reload, was reported as a failed step because the settle script's page had gone. It now counts as the step's effect.
- `rpc/grpcws`: with `WithCloseOnDeliveryDenial(true)`, the other streams on a retired socket could end with `Canceled` instead of `Unavailable`. The server cancelled their context before writing the 1008 close, so a handler's Canceled trailer could reach the client first. The close is now written first, and a closed socket rejects every later write (#109).
- `rpc`: cross-tab cache invalidation never worked, because every tab's source ID was `rpc-tab-1` and each tab dropped the others' invalidations as its own echo. The IDs are now random.
- `fw mcp`: the page never sent signals, owners, causal events or crashes, so `fw_signal_list`, `fw_signal_get`, `fw_owner_tree`, `fw_trace_causal` and `fw_crash_report` came back empty; `fw_signal_set` reported success without changing an `int` signal; and a page in the back-forward cache kept the agent socket.
- `devtools`: `__FW_DEVTOOLS__.lastError()` now returns the framework errors the client reports.
- `fw`: killing `fw dev` no longer leaves the app server running and holding its port on Windows and Linux.

### Known limits

- #140 is partial: there is no `fw test --lane matrix` and no matrix axes in `fw.json`.
- #144: `fw_stack`, `fw_breaks` and `fw_probes` cover the page only, not workers.
- Delve does not support `windows/arm64`, so `fw debug` and `fw_debug_*` report `FW-DEBUG-DLV-MISSING` there.
- macOS has no parent-death signal: a force-killed `fw` leaves the app server running. A `fw` that exits normally stops it.
- Managed-browser tools fail with `FW-BROWSER-NOT-MANAGED` on a tab a person opened.

---

## [1.18.0] - 2026-12-21

### Added

- `rpc/grpcws`: `Server` and `UpstreamProxy` accept RFC 8441 HTTP/2 Extended CONNECT when the host enables `HTTP2Config.EnableConnectProtocol`. `grpcws.WithExtendedConnect(true)` opts native clients into the same HTTP/2 transport; HTTP/1.1 Upgrade remains supported (#94).
- `fw new --template=feed` scaffolds a feed application with an optional Wire integration and a generated consumer module pinned to v1.18.0 (#149).

### Changed

- `app`: `SSRAdmission` implementations may also provide `AcquireContext(ctx, pattern)` to bound loader and render work with the admitted context (#93). This composes with v1.17.0's `WithSSRDeadline` and `WithSSRObserver`: their queue deadline and timing event remain the single deadline and observer path.

### Tests

- Real TLS HTTP/2 Extended CONNECT server and proxy calls, native client dial, graceful draining, and a Chromium transport probe.
- Buffered and streamed SSR loader context cancellation; generated feed scaffold build and checks.

---

## [1.17.1] - 2026-12-20

### Fixed

- Tests: three data races in the stream tests added in v1.17.0 failed the Linux `-race` run of the release workflow, so v1.17.0 published no `fw` binaries. `TestCancelWhileSending` read the cancel function on the stream goroutine before the test goroutine had stored it, and the testkit stream trace was written by the `OnDone` callback on a `context.AfterFunc` goroutine while the test read it. The callback now waits until the cancel function is stored, and the trace is guarded by a mutex with a channel the tests wait on. No framework code changed.

---

## [1.17.0] - 2026-12-20

### Added

- `a11y`: `PositionOptions.Logical` places start and end alignments by the popup's text direction, so `BottomStart` aligns to the anchor's right edge in right-to-left layouts, and `MirrorPlacement` mirrors a placement. `PositionOptions.ZIndex` keeps a popup above a sticky header. A body-level portal root marked with `a11y.OverlayRootAttr` stays usable when a modal `FocusTrap` makes the background inert (#56).
- `app`: `WithSSRDeadline(d)` sets an SSR deadline from the start of the render, so time spent waiting in `WithSSRAdmission` comes out of what loaders get. `WithSSRObserver(fn)` reports an `SSRAdmissionEvent` per rendered route with queue, loader and first-byte times and the outcome (`SSRAdmitted`, `SSRRejected`, `SSRCancelled`), in buffered and streamed SSR (#93).
- `app`: `ResolvedPeerKeyFunc()` keys the HTTP rate limiter by the client address that `ResolvePeer` validated, and falls back to the socket address (#106).
- `rpc/grpcws`: `WithCloseOnDeliveryDenial(true)` closes the WebSocket once with code 1008 when a delivery check denies a stream, so an application can retire the socket of a rotated session. It works on `Server`, `UpstreamProxy` and the routed proxy; off by default (#109).
- `rpc/grpcws`: `WithServerBuildVersion(current, tolerated...)` retires old client builds from the same values given to `app.WithBuildVersion`; an explicit `WithBuildPolicy` still wins (#110).
- Tests: an isolated module, `rpc/grpcws/internal/interop`, runs grpcws clients through `UpstreamProxy` against a real grpc-go server in all four call modes, with metadata, trailers, status codes, deadlines and cancellation, plus compile-fail tests for mismatched method types (#87). A real-Chromium test retires a page's build over an open socket and checks the update banner and reload (#110). Real-connection tests cover routed-proxy credit release on RESET, cancel and drain, and per-socket bounds across two live sockets (#120). A two-instance test drains one server and resumes a stream on another from an application cursor (#91).
- CI: a `scaffold-build` job builds a fresh scaffold of every `fw new` template against the commit (#34), and a `grpc-interop` job runs the grpc-go interop module.

### Fixed

- `rpc`: once `cancel()` returns, no message or error callback of that stream subscription runs; before, callbacks could keep arriving because cancellation was applied asynchronously. `OnDone` now runs after the last callback that was already running (#86).
- `rpc`: on js/wasm, `ResumeFromCursor()` drops an event whose `id:` the connection already delivered, as native does (#86).
- `rpc/grpcws`: the proxy kept no custom metadata on a trailers-only error reply from an upstream gRPC server; it now copies it into the trailers (#87).
- `rpc/grpcws`: when an upstream server enforced a forwarded deadline a moment before the proxy, the proxy reported `Unavailable` or `Internal`; it now reports `DeadlineExceeded`, and `Canceled` for a client cancel.
- `a11y`: a portal overlay under CSS `zoom` was placed off its anchor; the zoom is now measured (#56).
- `h`: `ElRef` releases the pointers it captured when its element unmounts (#62).

## [1.16.0] - 2026-12-20

### Added

- `h`: `PreviewURL`, a sealed URL for previewing a dropped, pasted or chosen file before upload. Only `h.NewPreviewURL`, `(h.EventFile).PreviewURL` and `(device.File).PreviewURL` create one, from a real browser `Blob`, and the object URL is revoked when the owner of the context is disposed. `h.ImagePreview` and `h.SrcPreview` render it. `sanitize.URL` still rejects string `blob:` and `data:` URLs (#122).
- `app`: `WithImagePreviews()` adds `img-src 'self' blob:` to the strict CSP for applications that show previews; the default policy is unchanged (#122).
- `h`: `Event.InputData()` and `Event.InputType()` read the text and kind of a `beforeinput` or `input` event on js/wasm, and what a test set on native; `testkit.EventData` gained matching fields, and `UserEvent.Type` fills them (#121).
- `rpc/grpcws`: `WithProxyServerOptions` passes server options such as `WithDeliveryCheck`, `WithBuildPolicy`, `WithQueueBudget` and the queue and message limits to `NewRoutedUpstreamProxy`, so routes, admission, delivery checks and budgets work on one routed instance (#120).

### Tests

- Real-Chromium tests for image previews under the opt-in and the default CSP, IME composition and clipboard writes.
- Routed-proxy tests: a denied OPEN makes no upstream dial, a revoked stream drops its next queued message while an unrelated stream completes, a retired build gets a typed reload error, and a shared budget is released on close and disconnect.
- A regression test that an `rx.Effect` created in a mount hook keeps running after navigating to the not-found route and back.
- The smoke test for example 06 waits for the feed before posting and prints the feed on timeout; the restaurant e2e stops its browser and server by process ID and removes their directories on every exit path.

### Examples and site

- The restaurant example and site demo 15 show real photo previews in place of a colour mosaic, and demo 15 drops its wasm-only input and clipboard helpers.
- The GitHub Pages site and the migration guide describe the 1.16 line.

## [1.15.1] - 2026-12-20

### Fixed

- `a11y`: anchored overlays are placed with `left`/`top` instead of `transform`, so a Slide or Scale animation no longer moves them off their anchor, and an overlay inside a translated or scaled container lines up with its anchor (#118, #56).
- `anim`: `Presence` and `ForFLIP` follow a change to the reduced-motion setting while the page is open, not only the value read at mount (#119).
- `app`: mount hooks run once the element is in the page. On a first render they used to run while the subtree was still being built, so an enter animation started on a detached element and the element stayed invisible.
- `app`: a wheel, touchstart or touchmove handler with `h.Prevent()` gets its own non-passive listener on the element, so it can stop the page from scrolling. Chrome treats these listeners on `document` as passive and ignored the call. Handlers without `Prevent` keep the shared passive listener.

### Tests

- Real-Chromium tests for overlay placement, pointer capture, reduced motion, scroll and stream resume (#100, #86), first-render enter animations and wheel `Prevent`.
- The browser tests and `examples/smoke.mjs` stop the Chromium they start by process ID and delete its profile on every exit path, including failures, and report a renderer crash at once instead of a 20 second timeout.

### Examples and site

- `examples/15-restaurant` moves to GoWebFrameWidgets v0.15.1, with drawn dish and table art, motion that follows reduced motion, and the framework's event APIs throughout: dragging a party onto a table (mouse and touch, with a drag spring), table context menus with long press, keyboard shortcuts, swipe to bump in the kitchen, follow-to-bottom with a new-tickets pill, dish photos by drop or file input, and paste and copy.
- The GitHub Pages site moves to GoWebFrameWidgets v0.15.1, with sized icons and a social card in place of the full-size logo, route and scroll motion, richer event handling in demos 12 to 14, and a new demo 15, "Input and gestures".

## [1.15.0] - 2026-12-20

### Added

- Extend `fw check` with optional Wire validation. Use `fw serve` to start a compiled app with the validated bytes, `fw status` for a protected snapshot and `fw migrate plan` or `apply` for reviewed SQL history. See the [setup and migration guide](docs/07-cli-mcp-testing-security.md#migrating-to-v1150).

---

## [1.14.2] - 2026-12-20

### Fixed

- `testkit`: the goroutine leak check compared goroutine counts with the count taken when the test environment was created, so a goroutine that was alive then and exited during the test hid a new goroutine blocked forever, and the leak went unreported. The check now records goroutine IDs and reports every goroutine started after the environment was created that is still running once the grace period ends (`TestCheckGoroutineBaselineNotMaskedByExitingGoroutine`).

### Changed

- `AGENTS.md`: when a fix for a GitHub issue lands on `main`, the issue gets a comment naming the commit or pull request and the release that contains it, with the tests that prove it, and is closed when nothing in it is left.

## [1.14.1] - 2026-12-20

### Fixed

- `rpc/grpcws`: when a server answered and ended a call before the client had sent its request and half-close (an upstream that replies without reading the body), the client's late send returned the server's terminal status, so `OpenServerStream` failed and the messages already received were lost, and `Unary` reported `Canceled` instead of the response. The request send is now a no-op once the server has ended the stream, and messages and the final status come out of `Recv` in order. Transport failures, a local close and context errors still fail the call.
- `scripts/ci`: the coverage profile test added in v1.14.0 is now native-only, as the code it tests is, so `GOOS=js GOARCH=wasm go vet ./...` passes again.

## [1.14.0] - 2026-12-20

### Added

- `h.Event.Files()` returns the files of a drop, a paste or a file input's change as `h.EventFile` values (name, type, size, last modified) in order, without reading their contents; in the browser it reads `dataTransfer.files`, `clipboardData.files` or `target.files` (#61).
- `device.FilesFromDropWith(ev, device.FileLimits{...})` caps the number of files and the size of each file and of all files together, returning the accepted files and a `*device.FileLimitError` that lists every rejected file and why (`errors.Is(err, device.ErrFileLimit)`) (#61).
- `testkit.TestEl.DropFiles` and `PasteFiles` dispatch a drop or paste carrying test files, and `SelectFiles` now attaches its files to the change event, so `Event.Files` and `device.FilesFromDrop` work in native tests (#61).
- `a11y.MenubarOptions.LabelFn` and `a11y.ListboxOptions.LabelFn` give the menubar and listbox an accessible name that follows a locale switch, like the `LabelFn` on their items (#40).
- `anim.Replay(trigger, effect, opts...)` plays an effect's entrance on an element that is already mounted each time the trigger changes (and at mount with `anim.ReplayOnMount()`), cancelling a run still playing, without remounting, moving focus or touching the element's value. Reduced motion skips it (#117).
- `anim.Transition.ExitDuration` and `ExitEasing`, set with `anim.WithExitDuration` and `anim.WithExitEasing`, give a presence transition's exit its own timing; unset, the exit uses `Duration` and `Easing` as before (#115).
- `anim.FLIPOpts.DisableMove` turns off the movement of surviving rows for one list while its enter and exit transitions still run (#116).
- `a11y.MenubarOptions.ID` and `a11y.ToolbarOptions.ID` set the container's ID, so an application no longer adds a conflicting `h.ID`; the development diagnostic for a duplicate ID names the option for the widget it found (#113).
- `a11y.MenubarOptions.Disabled` and `DisabledFn`, the same fields `ToolbarOptions` has, mark menubar triggers disabled (#114).
- `fw dev`, `fw build`, `fw check` and `fw vet` warn once when the project requires a framework MINOR or MAJOR newer than the CLI, with the `go install` command for the matching CLI. The check reads `go.mod` and `go.work` only, never the network; local `replace` and `use` directives and patch differences are silent, and `FW_SKIP_VERSION_CHECK=1` turns it off (#34).
- `fw export` writes cache rules for each target that supports them (nginx, Caddy, Cloudflare and Netlify `_headers`, `vercel.json`, the S3 upload plan): fingerprinted assets immutable for a year, public files revalidated after an hour, the entry page `no-cache` (#58).

### Changed

- `anim.IfInOut` keeps each effect's own timing: the enter uses the enter effect's duration and easing and the exit the exit effect's. Before, the enter effect's timing was used for both. When only one effect sets timing it still applies to both directions (#115).
- `fw export` keeps a host config file the application put in its public folder (`_headers`, `vercel.json`, `nginx.conf`, `Caddyfile`) as it is and skips the one it would have generated, with a warning (#58).
- `fw export` fails with `FW-EXPORT-COLLISION` when a generated file would overwrite a public file of the same name, naming both paths. Before, the public file was silently replaced (#58).
- Combobox filtering matches an option's `LabelFn` text in the current locale, and a locale switch filters again even when the query has not changed (#40).
- The older `fw update` rules (KeyedList renames, `CanUndo` chained reads, a11y writable chains, router peek, the a11y attrs hint, `rx.NewRuntime`, `rx.Flush` and `app.OnBeforeUnload`) resolve receivers and package qualifiers with the type checker, so an application type or variable with the same name is left alone. Files that cannot be type-checked keep the name-based rules and are listed as before (#32).
- Native `observers.OnPageHide` and `observers.OnBeforeUnload` hooks go only to the registrar carried by the context (`observers.WithLifecycleHooks`); the unused process-wide default registrar is gone (#27).

### Fixed

- `rx`: the incremental sort of a derived list ran the application's `Filter`, `Compare` and `Equal` while holding the source and derived locks, and read source rows directly, so a callback that wrote to the source deadlocked and a row removed meanwhile could be read. It now works on copies taken under the locks, runs callbacks with no lock held, and rebuilds when the list changed in between (#26).
- `a11y.Menubar` arrow, Home and End keys could move the roving focus onto a disabled trigger, leaving every enabled trigger at `tabindex="-1"` so Tab could no longer reach the bar, and could open a disabled trigger's menu. Navigation now skips disabled triggers, exactly one enabled trigger keeps the tab stop (moving to the nearest enabled one when the active trigger is disabled), and a disabled trigger's menu does not open and closes if it was open (#114).
- `anim.Slide` and `anim.Scale` animated `transform`, replacing the placement `a11y.PositionOverlay` writes there, so a positioned popup jumped to the corner while it entered; and a finished entrance stayed applied with forwards fill, keeping the wrong transform and a containing block for fixed descendants. The presets now animate the individual `translate` and `scale` properties, which compose with the element's transform, and a finished entrance is cancelled so nothing stays applied. `graphics.AnimationHandle.Cancel` now also cancels an animation that has finished (#118).
- `testkit.DeferredCall`: a `Resolve` could be handed to a caller whose context had just ended, so the value was lost and the next caller waited forever. Cancelled waiters are now skipped.
- `fw.json` route budgets accepted a padded `" *"` or `"* "` as the wildcard key; only `*` itself is the wildcard now (#15).
- `scripts/ci` read a negative statement or hit count in a coverage profile as zero; it now rejects the profile (#15).

## [1.13.1] - 2026-12-20

### Fixed

- Tests: the rx `ActionQueue` panic test held item 10 only by luck while items 11 and 12 were submitted; on Linux CI the worker sometimes ran and cleared the queue first, so the later items ran (correctly) and the test failed. Item 10 now waits until both are queued.

## [1.13.0] - 2026-12-20

### Added

- `testkit.DeferredStream` and `testkit.MockStream` script a stream's messages and its final outcome (completed, failed, truncated, canceled, deadline) for one `rpc.StreamDef`, delivered through `SubscribeWith` exactly as a server would, with `OnDone` firing once (#86).
- `rpc.ResumeFromCursor()` drops events a reconnected stream has already delivered (by event ID, in a bounded window), so a server that replays from the start causes no duplicates. Reconnects already send `Last-Event-ID`, and `rpc.SingleAttempt()` still wins (#86).
- `fw mcp`'s generated replay tests mock recorded `rpc_response` steps with `testkit.MockQuery` and `testkit.MockTask` (decoded into the procedure's type; steps that cannot be mocked stay listed with the reason) and check the recorded DOM hash in a consumer module (#85).

### Changed

- `rpc.WithTransport` now also serves stream subscriptions: a custom `TransportFunc` receives `KindStream` calls with a `*rpc.StreamFeed` as the output. Before, streams bypassed it and opened a connection (#86).
- The native `rpc/grpcws` client rejects a server that does not select the `grpc-ws.v1` subprotocol, as the Wasm client already did (#94).
- `grpcws.WithDeliveryCheck` also applies in `UpstreamProxy`, before each request message goes upstream and each response message goes to the client (#109).

### Fixed

- `rpc/grpcws`: a stream rejected for queue overflow returned its unread bytes to a shared `QueueBudget` neither on the typed server nor in `UpstreamProxy`, so the budget shrank for the life of the application; and a proxied stream stalled on HTTP/2 flow control could ignore cancellation and never end (#90).

## [1.12.0] - 2026-12-20

### Added

- `rpc.NewBinding(contract)` binds one shared set of procedure declarations to a server's own handlers, middleware and forms (`BindForm`) without writing to the shared declarations. `Activate` validates and publishes the binding atomically; HTTP, batch, SSE, form, `rpc.Invoke` and SSR dispatch through each binding's own snapshot, and any change after activation panics with a coded error (#107).
- `rpc.WithFormAdmission` and `rpc.WithUploadAdmission` reject a form or upload after the origin and CSRF checks and before any body is read or spooled; `Registry.Descriptor(name)` returns a read-only `ProcedureDescriptor` with the limits and content types of form and upload procedures (#108).
- `rpc.WithStreamAdmission` rejects an SSE stream with a real HTTP status before the 200 is written; `rpc.WithStreamDeliveryCheck` and `grpcws.WithDeliveryCheck` consult the application before each queued message, so one call can be ended (its queue dropped and its credits released) while others continue (#109).
- `grpcws` clients send `fw-build` on every OPEN, and `grpcws.WithBuildPolicy(grpcws.NewBuildPolicy(current, tolerated...))` ends a retired build's calls over an already open socket with a terminal `FailedPrecondition` carrying `fw-reload-required`. Wasm shows the update prompt once per target build; native callers get `*grpcws.ReloadRequiredError` (#110).
- `rpc.ReplayStore` with transaction-bound `Claim`, `Complete`, `Commit` and `Rollback`, scoped `ReplayKey`s, versioned `ReplayResult`s bound to a grant and approval, a `MemoryReplayStore`, an opt-in `rpc.ReplayMiddleware`, and `rpc/replaytest.Conformance` for database providers. `IdempotencyMiddleware` is unchanged (#111).
- `app.ResolvePeer(trustedCIDRs...)` resolves the client address, host and scheme once per request, trusting forwarding headers only from configured proxies, and stores an `app.Peer` that `app.PeerFrom(ctx)` returns (#106).
- `(*app.App).RenderFragment(ctx, node)` renders a server-owned node to escaped HTML and its CSS, with its own ID scope and no document, boot state or hydration markers; head directives are rejected (#112).
- `h.ElRef` gains `ScrollTop`, `ClientHeight`, `ScrollHeight` and `SetScrollTop`, so a transcript can follow new content inside its own scroll container without moving the page (#100).
- `a11y.ContextMenuOptions.TriggerID` sets a stable trigger ID, as `MenuOptions.TriggerID` already does (#99).

### Fixed

- `fw vet` and `fw doclint` no longer descend into nested checkouts (a directory with its own `.git`), so worktrees under a project stop adding their diagnostics to the parent's (#98).

## [1.11.1] - 2026-12-20

### Fixed

- `fw.json` validation rejects a route budget key that starts with a drive letter (`C:/admin`) on every OS, not only on Windows.
- The `Downstream Compatibility` workflow falls back to GoWebFrameWidgets' newest version tag when the repository has no GitHub release.
- Tests: the `rx` signature check skips files whose build constraints the running toolchain does not satisfy, and the fwexp `Map` to `View` rewrite test needs Go 1.27, so `cmd/fw` tests pass on the Go 1.25 floor CI uses; a readiness test no longer races with its own check goroutine; the loader digest test waits for boot to finish instead of a fixed 30 ms.

## [1.11.0] - 2026-12-20

### Added

- `rpc.Invoke(ctx, reg, proc, in)` runs a registered query or action in-process through the full middleware chain exactly once, carrying identity, request ID (`rpc.WithRequestID`), cancellation and deadline; `rpc.Call.IsLocal` marks such calls. Actions are refused during SSR (#88).
- `(*rpc.StreamDef).SubscribeWith` with `rpc.OnDone(func(rpc.StreamResult))` reports exactly one terminal outcome per subscription (`StreamCompleted`, `StreamFailed`, `StreamTruncated`, `StreamCanceled`, `StreamDeadlineExceeded`) on native and js/wasm; `rpc.SingleAttempt()` stops a non-resumable stream from reconnecting. `Subscribe` is unchanged (#86).
- `rpc/grpcws`: typed method descriptors (`NewMethod`, `Method[Req, Resp]`, `RegisterUnaryMethod` and the three stream variants, `UnaryMethod`, `Open*StreamMethod`) bind the path, mode and codecs once for registration and client calls (#87); `NewRoutedUpstreamProxy` with `WithProxyRoutes` and `WithProxyAdmission` routes full method names to startup-approved targets, rejects unknown methods before dialing in strict mode, and reports one terminal result per call (#89); `NewQueueBudget`, `WithQueueBudget` and `WithMaxSocketQueueBytes` bound queued bytes per socket and across sockets (#90); `Server.Drain`, `UpstreamProxy.Drain` and `NewDrainableUpstreamProxy` drain a tunnel host before shutdown (#91).
- `app.WithReadinessChecks`, `app.WithDraining` and `app.WithReadinessObserver` let the existing health endpoints report required and optional dependencies (cached, time-bounded) and draining; liveness stays 200 during a dependency outage (#92).
- `app.WithSSRAdmission` admits SSR work after guards resolve and before loaders, in buffered and streamed rendering; a rejection is a 503 with `Retry-After` and no internal detail (#93).
- `h.FieldState`, `h.FieldGroupOf` and `h.FieldErrorOf` accept int and float fields bound with `h.BindIntField` / `h.BindFloatField`; `FieldGroup` and `FieldError` are unchanged and delegate to them (#101).
- `rx.RowOf(src rx.Getter[T])` returns a concrete `*rx.Row[T]` with `Get`, `Peek` and, under `fwexp`, the generic `View` method, so list rows can use the method form (#105).
- `fw check` reports the framework module version and the registered RPC procedures (#95).
- `docs/grpc-ws-v1.md` specifies the grpc-ws v1 tunnel (#94); `docs/feed-integration.md` describes the feed integration across Werks, Widgets and Wire (#97). A `Downstream Compatibility` workflow builds and tests GoWebFrameWidgets against the exact Werks commit on each release tag (#96).

### Changed

- `rpc/grpcws`: an upstream response that ends without `grpc-status` now ends the call as `Internal` instead of OK (#83). The Wasm client rejects a connection whose server did not select the `grpc-ws.v1` subprotocol (#94).
- `rpc.IdempotencyMiddleware` keeps its in-flight table per middleware instance, so identical concurrent actions with the same `Idempotency-Key` now run the handler once across dispatches; keys are scoped by procedure (#84).
- `fw update` keeps an edit unless it raises the file's type-error count, reverts per hunk instead of per file, type-checks `_wasm.go` files for `GOOS=js GOARCH=wasm`, and reports every revert with `FW-UPDATE-TYPECHECK` and its line (#103). It rewrites the removed a11y `[]h.Item` accessors (`dialog.TitleAttrs()` and the other 20) in every call shape, with a hint where no safe rewrite exists (#104).
- `fw vet`'s nil-track check resolves receivers by type, so `At(nil, i)` and the other tracked reads are reported in files that use `rx` values without importing `rx`. Types are loaded only when a candidate call exists (#102).
- `fw mcp`'s `fw_replay_to_test` and `fw_export_test` take an `appFactory`, emit `testkit.WithApp`, assert DOM observations, expected errors and DOM hashes, and mark a file as an incomplete scaffold (with `t.Skip`) when a binding or expectation is missing (#85).

### Fixed

- `validate`: a corrected value typed into an adapter clears its parse error before the field is touched (#82).

## [1.10.1] - 2026-12-20

### Changed

- README: the benchmark section reports the v1.9.0 "Bench vs React" CI run (2.25x React overall, 3.09x on the 16 update scenarios, 12.71x on the row swap, 1.09x on mount) instead of the v1.2.1 run, with every per-scenario row regenerated; the example list covers all 15 examples; package rows name the v1.10.0 additions; counts and dead links are corrected.

## [1.10.0] - 2026-12-20

### Added

- `h.SubmitButton` renders `type="submit"`; `h.Button` is unchanged and still has no default type (#35).
- `h.DataValue[T]` writes a `data-*` attribute from a string, bool, integer or float (#35).
- `h.BindIntField` and `h.BindFloatField` bind a typed `validate` number field without a hand-written adapter (#35).
- `h.FieldGroup` renders a label, the control, an optional description and the field's live error (#35).
- `h.LongPress` runs a hold action after a set duration and a tap action otherwise, scoped to the mount owner; keyboard activation always runs the tap action (#53).
- `h.ThrottleLeadingOnly` runs the first activation and drops the rest of the window, with no trailing call (#52).
- `h.SkipEditable` keeps a shortcut from firing while a text field or contenteditable host has focus; `h.Event.TargetEditable` reports it (#65).
- `h.Event.Open` and `h.Event.HasOpen` report the resulting open state of a `toggle` event (#50).
- `h.BindEmptyAttr` keeps a bound attribute present with an empty value instead of removing it, in SSR and on the client (#28).
- `h.HTMLAttr`, `h.BodyAttr`, `h.BindHTMLAttr` and `h.BindBodyAttr` set attributes on `<html>` and `<body>` (a theme, `color-scheme`) in SSR and on the client; `lang` and `dir` stay with `i18n` (#59).
- `h.ElRef.SetPointerCapture`, `ReleasePointerCapture` and `HasPointerCapture` (#62).
- `h.ElRef.Selection`, `SetSelection` and `ReplaceSelection` with `h.TextSelection`, in UTF-16 offsets like the DOM (#79).
- `css.RangeThumbWebKit`, `RangeTrackWebKit`, `RangeThumbGecko` and `RangeTrackGecko` emit range-input selectors per engine (#62).
- `css.MediaWidthAtLeast`, `MediaWidthAtMost`, `MediaWidthGreaterThan`, `MediaWidthLessThan`, the height variants and `css.MediaAnd` build media queries without strings (#64).
- `css.Animation`, `css.InsetInlineStart`, `InsetInlineEnd`, `InsetBlockStart`, `InsetBlockEnd`, `css.OutlineOffset` and `css.CustomProp` (#55).
- `a11y.WithRegionLabel` names the toast region; `a11y.ToastManager.KeyedItems` returns the toasts as a keyed list for animated rendering (#48, #36).
- `a11y.DatePicker.SetViewMonth` moves the visible month without selecting a date (#78).
- `a11y.SkipLinkFn`, and `LabelFn` on `MenuItem`, `ComboboxOption` and `ListboxOption`, read their text when it is displayed, so a locale switch updates them; `validate.Form.FieldErrorWith` does the same for error messages (#40).
- `rx.KeyedList.RowsRangeSnapshot` copies only the rows in a window; `virtual.List` uses it (#68).
- `rx.Owner.LiveChildCount` (#22).
- `virtual.Options.ContainerRef` lets a list observe a scroll container the application owns (#13).
- `web/device.FilesFromDrop` returns the files of a drop or paste event in order, without copying their contents (#61).
- `testkit.TestEl.SelectFiles` delivers a file selection to `h.BindFiles` and fires `change` (#73).
- `testkit.EventData` with `TestEl.DispatchEventData`, `TestDOM.DispatchDocumentEventData` and `DispatchWindowEventData` set pointer, wheel and key fields from outside the module (#69).
- `testkit.TestEl.Selection`, `SetSelection` and `ReplaceSelection` (#79).
- `app.WithPublicFiles` serves files from a public folder at their URL paths; `fw export` and the deploy targets copy the folder into the export (#58).
- `app.WriteBoostFrameContext` takes the request context; boosted frames and server islands carry their CSS and apply it through the CSSOM before the swap (#21).
- `fw dev --preview <addr>` serves application pages on a second, LAN-reachable address. It serves no dev endpoints, no MCP and no session token; the default listener stays loopback-only (#60).
- `fw new --experimental` scaffolds a Go 1.27 project with `fwexp` enabled; `fw new` pins the framework version it was built from (#34).
- `//fw:ignore <RULE> <reason>` on the line before a finding suppresses that one `fw vet` rule; a directive without a reason, or one that suppresses nothing, is reported (#34).
- `fw vet` rule `FW-VET-MENU-TRIGGER-ID` flags an `h.ID` on the element that carries a menu, context menu or date picker `Trigger()`; `fwdev` builds warn when an element gets two ids (#80).
- `fw update --tags` and `UpdateOptions.BuildTags` (#32).
- Migration notes: "Migrating to v1.10.0" in `docs/07-cli-mcp-testing-security.md`.

### Changed

- Clearing a number input bound with `h.BindIntValue`, `BindIntValueFn`, `BindFloatValue` or `BindFloatValueFn` sets the value to 0 and leaves the box empty while typing; before, the old number stayed (#19).
- `testkit.Env.AssertNoLeaks` reports an `rx.Owner` still attached to the environment's root after the DOMs are disposed, and falls back to counting goroutines when the leak profile is unavailable. A test that hangs work on `env.Ctx()` without disposing it now fails; give it its own scope with `rx.NewRootContext(env.Ctx())` and dispose that in `t.Cleanup` (#22).
- `rx.ScheduleMicrotask` with a context that has no runtime runs on the automatic timer only; `FlushMicrotasks(nil)` no longer drains it. Microtask and after-commit queues live on the `rx.Runtime` instead of package globals (#27).
- `fw update` resolves receivers with `go/types`, so a rule fires only on framework types and an application's own method of the same name is left alone. Every rewritten file is type-checked again; an edit that would break the build is reverted and reported as `FW-UPDATE-TYPECHECK`. Files whose types cannot be loaded fall back to name matching and are listed (#32).
- `fw vet` flags `nil` passed to any tracked `rx` read (`At`, `Len`, `Data` and the rest), not only `Get`; an unproven receiver is a warning (#81).
- `fw size` checks the untagged and the production dependency graphs and names the graph in each warning (#72).
- Production client builds no longer link the `devtools` package; `fwdev` builds scan the DOM for duplicate ids after mount and after each flush (#51).
- A FLIP exit row is `inert` and `aria-hidden` while it animates out, so clicks reach the element under it (#36).
- CI runs the test suite with `-tags production`, reports per-package coverage floors, and the `fwexp` auth tests block (#23).
- `.gitattributes` pins LF line endings (#18).

### Fixed

- `parallel`: a worker that fails to start falls back to the main thread once, with one `FW-PARALLEL-FALLBACK` warning; queued tasks and streams run there instead of failing with `FW-PARALLEL-WORKER-DIED` (#11).
- `rx`: a derived list rebuild and keyed-list row writes read private copies taken under the source lock, so a row removed meanwhile is never read or written (#26).
- The client's HTML buffer free-list lives on the runtime instead of a package global (#25).
- A11y: a combobox panel in a portal is positioned in its containing block's coordinates (#56).
- `fw`: CRUD scaffolds pluralise `address` and `bus` correctly and apply the 64-character limit to the derived table name; a quoted `}` in root CSS variables no longer ends the block (#15).
- Integration tests that were skipped for #9 and #14 run again; two CSS security tests fail instead of skipping (#18, #24).
- `docs/12-security-threat-model.md` says `base-uri 'none'`, which is what the server sends (#21).
- Restaurant demo: undoing a change to an order that had since moved to another table put the order back on its old table, so the table that held it stopped updating its totals. Undo now keeps the order where it is, and the sync test picks orders in a stable order so a seeded run is reproducible.

## [1.9.0] - 2026-12-20

### Added

- `a11y.MenuOptions.TriggerID` sets the trigger's `id`, so an application's own `h.ID` on the trigger no longer conflicts with the menu's (#13).
- `a11y.MenuItem.Radio` renders `role="menuitemradio"` with `aria-checked` for mutually exclusive choices; `CheckedFn` items without it stay `menuitemcheckbox` (#70).
- `css.Decls` accepts `field-sizing` and `-webkit-touch-callout` (#71).
- Migration notes: "Migrating to v1.9.0" in `docs/07-cli-mcp-testing-security.md`.

### Changed

- `validate.(*TypedForm[T]).Submit` runs the submit function on its own goroutine, off the DOM event handler. The handler still ignores a click while a submission is in flight, marks every field touched and validates synchronously. `fn` gets a context that is not marked as inside a handler and is cancelled when the form's owner is disposed; `Submitting()` stays true until it returns, and a panic is reported as `FW-CONC-PANIC` and resets the form. Tests that call the handler and check the result at once must wait, for example with `synctest.Wait()` (#76).
- The `fw dev` blocking-handler check (`FW-APP-BLOCKING-HANDLER`) is carried in the context of the handler that is running instead of a program-wide counter. `app.Go`, `rx.Action`, `rx.Resource`, `rx.NewAsyncMemo`, the `rpc` form, mutation, stream and query-cache fetches, and the `h.Defer` load give their work a context without the mark, so that work no longer panics while some other handler runs (#75).
- A panic in an effect or a watcher reaches the owner's error handler, so `h.ErrorBoundary` shows its fallback, and the reported error keeps the panic's message. Runtimes without an error handler keep the previous fast path; an unhandled panic is re-raised as before (#28).
- `rx.Resource.Cancel` returns a Pending or Refreshing resource to its last settled state (Ready with the previous value, or Unresolved) instead of leaving it Pending. The formal model in `formal/rxmodel` and its TLA+ spec say the same (#27).
- `testkit`: `Submit` runs the browser's constraint validation before the submit handler, and clicking a radio input unchecks the rest of its group (#22).
- `fw vet` accepts every utility `css/tw` accepts, including `tabular-nums` and per-side and axis border widths and colours. A root-module test now fails when the vet corpus and `css/tw` disagree (#77).
- The API compatibility check treats a new exported field on an exported struct as an addition, so option structs can grow in a minor release (#74).

### Fixed

- `rx.NewEqual` and `rx.NewMemoEqual`: a comparator that reads its own signal or memo no longer deadlocks on native builds. Custom comparators run without the lock and retry if a write landed meanwhile; `rx.New` and `rx.NewMemo` keep the single locked compare (#66).
- `rpc.IdempotencyMiddleware` claims the key before looking it up, so two concurrent first requests with the same key run the handler once (#9).
- `rpc.SSRHeaderBuffer.FlushTo` writes `Cache-Control` once, with the last buffered policy, instead of one header per buffered value (#9).
- The boot payload reports a loader value that is not valid JSON, and a marshal error, as `FW-HYDRATE-BOOT-CORRUPT` instead of silently dropping the whole payload (#21).
- The fast client mount keeps a leading newline in `<pre>` and `<listing>` text, which the HTML parser would otherwise drop (#25).
- A panic in the `h.Defer` viewport fallback is reported like other `h.Defer` panics (#28).
- A recovered panic keeps its message in `rx.Resource`, `rx.Action`, `rx.NewAsyncMemo`, the task controller, `validate`'s async rules and `TypedForm.Submit`: `panic("boom")` is reported as `FW-CONC-PANIC` with the text "boom" instead of without it.
- `fw`: the XLIFF export rejects a locale XML 1.0 cannot hold; `fw size` and the symbol lookup accept a `.WASM` suffix in any case; the public-cache auth check no longer panics on a nil file set; `fw doclint` sees a CSS custom property inside `var(` when whitespace precedes it (#15).
- `docs/07-cli-mcp-testing-security.md` is valid UTF-8 again.
- Site benchmark figures come from the v1.8.1 CI run.

## [1.8.1] - 2026-12-20

### Fixed

- `examples/15-restaurant`: the service loop and the once-a-second measurement flush ran on two `rx.Every` timers, which on native builds are two goroutines writing the same counters. The flush now runs inside the service timer, so one goroutine owns them. The browser was not affected (one thread). The loop test reads the clock before the loop starts.

## [1.8.0] - 2026-12-20

### Added

- `css.Global(layer, selector, rules...)` and `css.GlobalMedia(layer, query, selector, rules...)` write typed rules for any selector into a cascade layer, such as `body`, `html` or a print rule (#41).
- `router.LinkWith(href, router.LinkOptions{ActiveClass, MatchPrefix}, children...)` adds a class while the link is current, optionally for every path below it (#29).
- `tw.NewCache()` returns a `*tw.Cache` with its own class cache and warnings; `tw.Class` and `tw.ClassWhen` keep their shared bounded cache. New border utilities: `border-{t,r,b,l,x,y,s,e}` widths and side colours (#20).
- `anim.SpringSmooth`, a critically damped preset that never overshoots, and `anim.WithReducedMotionPolicy(ctx, p)` with `ReducedMotionFollowOS`, `ReducedMotionAlways` and `ReducedMotionNever` (#36).
- `i18n.WithLocalePersistence(ctx, i18n.Persistence{CookieName, LocalStorageKey})` makes `SetLocale` remember the choice; the server reads the cookie before `Accept-Language` (#40).
- `devtools.NewDuplicateIDWarner()` (development builds with `-tags fwdev` only) reports each repeated DOM id once (#51).
- `fw export --base /<repo>/` builds a static export for a project path, with a `404.html` that keeps the path (#46).
- js/wasm builds of `app.CacheComponent`, `CacheHole`, `After` and `ComponentCache`, so code that uses them compiles for the browser (#21).
- Error codes `FW-WORKERS-CLOSED`, `FW-WORKERS-UNSUPPORTED`, `FW-WORKERS-INVALID-URL` and `FW-WORKERS-ERROR` for `web/workers` (#24).

### Changed

- `h.For` and `h.ForSlice` accept any comparable key. Keys that cannot be printed (a defined type such as `type UserID int`, or a struct) get a stable id per list, so rows keep their identity. `FW-FOR-UNSTRINGABLE-KEY` stays registered but is no longer raised (#28).
- A delegated event handler runs in one `rx.Batch`, and a panic in it goes to the nearest error boundary. An unhandled one is re-raised as a coded error that keeps the panic's message (#28).
- `validate`: `\s` matches the whitespace JavaScript matches, email and URL host rules follow the HTML and WHATWG grammars, and an error set by hand with `SetError` stays until the value changes (#19).
- `web/workers` errors carry codes, so their `Error()` text changed; `errors.Is` with the sentinels works as before (#24).
- The Wasm loader downloads the module without the `integrity` option and checks the digest itself, so Firefox reuses the preload and fetches the module once. A mismatch fails as an integrity failure did. Without `crypto.subtle` it falls back to `fetch(..., {integrity})`.
- Native `rpc` stream subscriptions record `id:`, honour `retry:` (at least 100 ms), back off after connections that deliver nothing, give up after 8 of them with an error, and reconnect with `Last-Event-ID`. A reconnect sends the original request again, so a procedure should resume from `LastEventID` (#9).
- CI reports bundle sizes and no longer fails on them: `size-report` and `wasm-examples` have no limits.

### Fixed

- Server-rendered JSON-LD is no longer added a second time when the page hydrates; the client head also applies preload, alternate and JSON-LD directives (#21).
- The fast mount path leaves markup the HTML parser would restructure (for example a `div` in a `table`, or text directly in a `tr`) to `createElement`, checks each subtree once, and keeps `<col>` in `<colgroup>` on the fast path (#25).
- Streaming chunk hydrators that never receive their chunk are released when the stream ends (#25).
- A failed client navigation reaches the root error handler (#29).
- The `fw mcp` event stream resumes from `Last-Event-ID` (#15).
- `Signal` shares its notify and dependency code across value types: the counter example is 12.7 KB smaller and untracked `Get` is faster.
- CI: `GOOS=js GOARCH=wasm go vet ./...` passes (testkit builds on js/wasm), and the doc snippet test type-checks without cgo on Linux.

## [1.7.0] - 2026-12-20

### Added
- `css.Decls(list)` builds a rule from a plain `property: value; ...` list. Each property is checked against a table of about 430 known CSS properties (custom properties are accepted) and each value goes through the same validation as `css.BindProp`. A malformed list or an unknown property panics with the new code `FW-CSS-BAD-DECL`.
- `rx.Peek(g)` reads a getter without subscribing the current computation, the getter form of `Signal.Peek` (#37).
- `h` builders for 32 elements that had none: `Caption`, `Colgroup`, `Col`, `Figure`, `Figcaption`, `Output`, `Progress`, `Meter`, `Dl`, `Dt`, `Dd`, `Abbr`, `Kbd`, `Sup`, `Sub`, `S`, `U`, `Q`, `Dfn`, `Var`, `Samp`, `Address`, `Datalist`, `Video`, `Audio`, `Picture`, `Source`, `Track`, `Wbr`, `Search`, `Menu` and `Hgroup` (#42).
- `app.WithPortalSlots(ids...)` adds portal targets to the default document (#42).
- `device.ClipboardWriteTextAsync(ctx, text, done)` starts a clipboard write inside the user gesture and reports the result later, for handlers that must not block (#54).
- `fw version` and `fw --version` print the CLI version and the framework version the project requires (#45). `fw vet` accepts one package pattern or directory (#34).
- `docs/19-domain-first-apps.md`: how to structure an application around its domain, with the restaurant demo as the worked example.
- CI: `release-check` runs a new `freshness` check. README, `llms.txt`, docs, example READMEs and the site fail the check when they name an older release line, unless the mention is marked `fw:history`. The site's benchmark figures must come from the current or the previous minor release.

### Changed
- `rx.Every` waits its interval after `fn` returns, re-arming a timer, so a slow `fn` no longer runs back to back and the browser gets a turn between runs.
- `web/intl` on js/wasm keeps the `Intl.NumberFormat`, `Intl.DateTimeFormat` and `Intl.PluralRules` objects it creates, up to 64 per kind keyed by locale and options, instead of building one per call.
- The GitHub Pages site is built with GoWebFrameWidgets and looks the same. It is a nested module (`site/go.mod`), so the root module stays free of dependencies. Its size is reported, not limited; the counter and scale budgets are unchanged.
- The restaurant demo (`examples/15-restaurant`) is built with GoWebFrameWidgets and is a nested module. Its History screen merges 10,000 bills in chunks of 250 and no longer blocks the page; saving writes only what changed, in slots and segments, and migrates the old save; its styles use `css.Decls`.
- The site's home page and benchmark page show the Linux CI run on v1.6.29 (median of five runs, identical DOM in 23 of 23 scenarios), and demo 09 renders its grid with `virtual.List`.
- `/scale/` shows a loading state and labels its search, filters and pager.

### Fixed
- `KeyedList.UpdateKey` no longer writes into a row that its callback removed, which could land in a pooled row reused by another key (#26).
- `BindFloatValue` and `BindFloatValueFn` keep what the user typed when it means the same number (`1.50` stays `1.50` while editing) (#49).
- The page title comes back to the shell title when a bound `head` title becomes empty (#21).
- The Trusted Types policy and the native `innerHTML` setter are kept per runtime instead of in package variables (#25).
- `a11y.ContextMenu` lists no longer close on a press inside the menu before the item's click runs (#57).
- `fw.json` with text after the closing brace is rejected (#15).
- The restaurant demo started another service loop on each navigation, so the evening ran several times faster than chosen and every tick did its work several times; `Start` now runs once.
- Several `parallel` tests used `time.Sleep`; they use `testing/synctest` (#24).

## [1.6.29] - 2026-12-19

### Fixed
- `intl.FormatNumber` on the server now prints the same text as `Intl.NumberFormat` in the browser, so a number rendered on the server no longer causes a hydration mismatch. The pure-Go formatter padded fraction digits up to `MaximumFractionDigits` (`41.0%` where the browser prints `41%`), applied the decimal default of 3 digits to percentages and currencies (the browser uses 0 for percent and the currency's minor unit, such as 2 for USD and 0 for JPY), and rounded ties to even on the binary value (`1.005` to `1.00` and `0.125` to `0.12`, where the browser prints `1.01` and `0.13`). It now resolves the fraction range per style, drops trailing zeros down to the minimum, and rounds the shortest decimal form with ties away from zero. A table of outputs taken from Chromium guards it.

## [1.6.28] - 2026-12-19

### Fixed
- Server rendering no longer panics with `FW-SEC-RAW-CSS-ESCAPE` when a bound CSS variable (`css.BindProp`) sits inside a keyed row whose key needs URL escaping, such as a key with a space or a slash. The row's scope ID carries the escaped key, and the scope check rejected the `%`, `+` and `~` that `url.QueryEscape` produces. The check now accepts those three characters, none of which can end the quoted `[data-fw="…"]` value or start a CSS escape, comment or rule; quotes, brackets, braces, backslashes, spaces, pipes and commas are still refused.

## [1.6.27] - 2026-12-19

### Fixed
- Hydration now applies a bound attribute or boolean attribute whose first value in the browser differs from the server-rendered HTML. Before, the server value stayed and the client value was recorded as current, so the attribute stayed wrong until the value changed again (bound text was already patched). It costs one attribute read per bound attribute, once, at hydration (+2,627 B site Wasm).

### Changed
- Tests that depend on native-only behaviour run only on native builds: the `web/media` mock-provider tests, and the `fwlog` tests that read the `Writer` option (ignored on Wasm), use the native transport, or advance a `synctest` clock that does not settle under `js/wasm`. `GOOS=js GOARCH=wasm go test ./fwlog ./web/media` now passes instead of failing or hanging. Test bodies are unchanged.

## [1.6.26] - 2026-12-19

### Changed
- Oversized files outside the production client build are split by responsibility: `devtools` and `internal/devhook` (dev builds only), `rpc/grpcws`, `web/media` and `web/storage/idb/sync`. Declarations are moved unchanged (846 top-level declarations compared before and after); client Wasm is the same size (#24).

No behaviour or exported API change.

## [1.6.25] - 2026-12-19

### Changed
- Server-side files over 800 lines are split by responsibility: the app server, SSR cache, telemetry and traffic code, `web/device`'s native implementation, `formal/rxmodel` and `replay`. Declarations are moved unchanged (1,673 top-level declarations compared before and after); client Wasm is byte-for-byte the same size (#24).

No behaviour or exported API change.

## [1.6.24] - 2026-12-19

### Changed
- `testkit/dom.go`, `testkit/hydrate.go` and `web/device/device_wasm.go` are split into files by responsibility, each under 800 lines. Declarations are moved unchanged (every top-level declaration, with its doc comment and build tag, compared before and after) (#24).

No behaviour or exported API change.

## [1.6.23] - 2026-12-19

### Fixed
- **Effects survive a hydration mismatch.** When hydration fails and the client remounts, the page is rendered again under the new owner, so effects and head directives created during render stay alive instead of belonging to the disposed owner (#48).
- **Client navigation scrolls to a `#fragment`.** After a navigation commits, the router scrolls the element whose id matches the URL fragment into view, and scrolls to the top when there is none (#29).
- **Stream hydrators are released** when the owner is disposed, also when the document has no body (#25).
- **`css/tw`: `tabular-nums`** utility (#20).

Client size: +4,607 bytes on the site, paid for by the 8,130 bytes saved in v1.6.22.

## [1.6.22] - 2026-12-19

### Performance
- **Smaller clients that use `css/tw`:** the color palette and the static utility table are sorted static tables with a binary search instead of maps built at startup. The site bundle shrinks by 8,130 bytes on Go 1.25.0; class output is unchanged (all 296 entries compared before and after).

## [1.6.21] - 2026-12-19

### Tests
- The browser smoke runner (`examples/smoke.mjs`) waits for `window.__FW_WASM_READY__` instead of a fixed 750 ms pause, and the notepad check waits for the example's own storage load before clicking. A full run takes about 31 s instead of 41 s (#23).

No product code change.

## [1.6.20] - 2026-12-19

### Tests
- `validate` coverage 86.5% to 95.5%: table tests for the async validator (publish, stale-result cancel, `CancelAll`, `Close`, rule panics), typed-form and adapter getters, `ApplyRPCError`, `SubmitError`, field arrays, the URL rule and pattern shorthand parsing (#23).
- `router` matcher and resolve helpers: table tests for pattern parsing, normalization, wildcard rules and query diffing; `matcher.go` at 98% of statements (#23).

No product code change.

## [1.6.19] - 2026-12-19

### Documentation
- **`llms.txt`: "Which API for which job"**, one row per common job (binding text and attributes, lists, conditionals, forms, async data, mutations, navigation, head tags, accessibility, animation) naming the function to use; every name is checked against the source (#38).
- `h.For` and `h.ForSlice`: a row's Render may run more than once while the list first mounts; keep side effects owner-scoped, as discarded attempts are disposed (#25).
- `pagelife` listeners (`OnPageHide`, `OnBeforeUnload`) stay registered until the page unloads unless the context carries an Owner or can be cancelled (#27).

### Tests
- Pinned: the sole-child `For` fast-path rollback renders each row three times and disposes the discarded attempts' owners (#25); radio siblings' bound signals are not cleared when another radio in the group is chosen (skipped BUG test, #22).

No exported API or behaviour change.

## [1.6.18] - 2026-12-19

### Fixed
- **`rx.AsyncTaskController.Run`** does nothing after `Disconnect` (for example when the context passed to `UseController` without an Owner is cancelled), instead of starting an unowned task (#27).
- **`rx.AutoSave`** calls the user's `Equal` without holding its internal lock, so an `Equal` that calls back into the controller no longer deadlocks; a comparison made while the state changed counts as not equal, so the edit is saved rather than dropped (#27).
- **`rx` persistence errors** carry canonical codes: `FW-RX-PERSIST-NIL-CODEC`, `FW-RX-PERSIST-NIL-LOADER`, `FW-RX-PERSIST-NIL-BAG` and `FW-RX-PERSIST-WIRE`; the exported error variables keep their names (#27).

### Documentation
- `AutoSave`: an edit still pending when the owner disposes is dropped; call `Flush` or `SaveNow` before the owner disposes. A cleanup registered on the same owner is too late, because the owner cancels its context first (#27).
- `Memo.Get` and `Peek` after the owner is disposed return the last cached value without recomputing (#27).
- `rx.After` and `Debouncer.Cancel` stop future fires but do not wait for a callback that has already started (#26).
- `CommandHistory`: each call takes the history lock, and `Batch` is one history-wide scope, so a `Record` from another goroutine while a batch is open joins that batch (#26).

## [1.6.17] - 2026-12-19

### Documentation
- GoDoc comments for the remaining exported symbols across the root module (`internal/wasmel`, `formal/rxmodel`, `replay`, `internal/devhook`, `web/*`, `rx`, `parallel`, `rpc` and others); two in `auth` remain (#24).

### Tests
- `web/interop` custom element tests use unique tag names, so `go test -count=2` passes; `web/cache` tests skip with a reason when the Cache API is absent (Node under js/wasm) and still run natively.

No exported API or behaviour change.

## [1.6.16] - 2026-12-19

### Tests
- Timer tests in `h`, `content`, `i18n`, `a11y`, `router`, `rpc`, `parallel`, `web/*`, `rx` and `app` run on the `testing/synctest` fake clock or wait on channels instead of sleeping in real time. Tests that wait on a real network, browser or subprocess still use real time (#24).

### Documentation
- GoDoc comments for every exported symbol in `internal/errcode`, `css` (`props.go`) and `css/tw` (`rules.go`); 115 exported symbols elsewhere still lack one (#24).

No exported API or behaviour change.

## [1.6.15] - 2026-12-19

### Fixed
- **`rpc.IdempotencyMiddleware`:** a duplicate call with the same Idempotency-Key that arrives while the first is still running now waits for it (or for its own context) and returns its result, instead of running the handler a second time. If the first call panics, waiting duplicates get `FW-RPC-INTERNAL` (#9).
- **`rpc.BatchHandler`** refuses Stream and Upload procedures inside a batch with a per-item 400, instead of holding the batch open until its deadline (#9).
- **Coded panics:** the `db` bind helpers panic with the new `FW-DB-INVALID-ARG`, and a full `column` string pool with the new `FW-COLUMN-CAPACITY` (#24).

## [1.6.14] - 2026-12-19

### Fixed
- **`virtual` lists follow scroll events in native tests and SSR tooling:** the native build read a scroll offset of 0 for every scroll event; it now reads the event's `ScrollTop` (#13).

### Tests
- Skipped regression tests (marked BUG) pin three defects whose measured fixes exceed the client size budget: scrolling to a `#fragment` after navigation (#29), per-side and per-axis border widths and `tabular-nums` in `css/tw` (#20).

## [1.6.13] - 2026-12-19

### Fixed
- **`router.Link` in hash mode** renders `href="#/path"` for root-relative links, so opening a link in a new tab or copying it stays in the app; a left click is still intercepted and navigates through the router (#47).
- **SSRCSR client shell:** a response that sends only the client shell no longer marks the mount node `data-fw-root`, so the client renders instead of hydrating an empty tree and reporting `FW-HYDRATE-MISMATCH` (#48, first half).
- **testkit:** an event handler without a function no longer prevents the default action or stops propagation, matching the browser, where the client attaches nothing for it (#22).

### Documentation
- `app.MountIslands` must run before `app.Mount` (scaling guide).

### Tests
- Every fenced Go snippet in the README, `docs/` and `llms.txt` is type-checked against the real API by `go test ./...` (`tests/integration/docsnippets`); all 145 pass (#17).

## [1.6.12] - 2026-12-19

### Fixed
- **`fw build` and `fw dev` delete old builds.** Each build removes the content-hashed `app`, `loader` and `wasm_exec` bundles (and their `.br`/`.gz` files) that neither the new nor the previous `fw-manifest.json` references, so `dist/` and the server binary that embeds it stop growing with every rebuild (#43).
- **`fw new` output is gofmt-clean for any module name.** The project's own imports now sit in their own group after the framework's in all three templates (#44).
- **`fw build --islands` finds the module path** from the nearest `go.mod` instead of passing an empty one; a failure reports the new code `FW-BUILD-ISLANDS` (#33).
- **`fw update` (v1.6 migration)** rewrites `h.TextOf(f.Error())` to `h.Text(f.Error)`, which compiles (#32, first item).
- **`fw export --target github-pages`** references its assets relative to the page, so they load when the site is served under `/<repository>/` (#46, first part; routing under a subpath is still open).

## [1.6.11] - 2026-12-19

### Fixed
- **Restaurant demo:** in the hash-routed build on the project site, every in-app link now carries its `#/` route, so opening a link in a new tab or copying it lands on the right screen instead of a 404. The Arabic category chart and reconciliation line no longer clip. The end-to-end test checks links, new tabs and deep-link reloads under the site's subpath.

No framework code or exported API change.

## [1.6.10] - 2026-12-19

### Added
- **Restaurant demo (`examples/15-restaurant`):** Brasa, a restaurant floor, ordering, kitchen and bar display, billing and reporting app with a simulated service: table states, seat-level ordering with notes and modifiers, courses, split bills, tips, discounts, a waitlist and reservations, undo and redo, two-tab sync, live English and Arabic (right to left), light and dark themes, and an end-to-end browser test. It runs with its Go server or as static files.
- **The demo is live on the project site** at https://monstercameron.github.io/GoWebFrameWerks/restaurant/ (hash-routed static build, linked from the site footer and the README).

No framework code or exported API change.

## [1.6.9] - 2026-12-19

Fixes for problems found while building a large demo application.

### Fixed
- **Render failures are no longer silent.** A page that panics while rendering no longer escapes the router (server rendering, streaming, client mount and client navigation all recover it), and every route render error, on first render or on navigation, reaches `app.WithOnError`. A panic value that is an error keeps its code (so a `css.RawDecl` rejection reports `FW-SEC-RAW-CSS-ESCAPE`, not a wrapped `FW-CONC-PANIC`); a string panic keeps its text as `FW-CONC-PANIC`; any other value becomes `FW-CONC-PANIC` with no message. In dev builds (`-tags fwdev`) an error that no handler takes is printed to the console; production builds stay silent unless `WithOnError` is set.
- **anim exits always finish.** When `graphics.Animate` could not animate an element, the handle never called `OnFinish`, so `anim.If`, `anim.Presence` and `anim.ForFLIP` exits never removed the element. The animation now runs on a detached element and finishes on schedule; `OnFinish` stays asynchronous.
- **No more preload integrity warning.** The Wasm preload link no longer carries `integrity` (Chrome ignores it on `as="fetch"` preloads and warns on every load). The digest moves to `<meta name="fw-wasm-sri">`, which the loader already used for its integrity-checked fetch. Server rendering and `fw export` both changed. Server-rendered HTML changes accordingly.
- **testkit:** in-app navigation in `HydrateSSR` environments renders with the app's providers (`WithProvide`, `WithProvideFactory`) instead of panicking with `FW-RX-NO-OWNER`.
- **i18n (dev builds):** `i18n.T` on a key that holds only plural forms records a causal warning naming `i18n.Plural`. The return value is unchanged.

- **Tests:** `rx`'s `TestBugfixIssue27DebouncerIdleHoldsNothing` used a zero-delay Debouncer whose timer could fire before `Flush`; it failed under `-race` on the Linux CI runner in v1.6.8. It now uses a delay that never elapses during the test.

No exported API change. The site bundle grows by 2,561 bytes.

## [1.6.8] - 2026-12-19

### Fixed
- **Page title after client navigation (#21 APP-04):** navigating from a page that set a title to one that sets none kept the previous page's title. Server rendering now marks the title it writes from `head.Title`/`head.BindTitle` as `<title data-fw-head>`, like the `<meta>` elements it owns. The client takes the document's own title from an unmarked `<title>` (one written by a custom document), or none, and restores it when a titled page is left. Checked in a browser: titles follow client navigation and Back. The client still does not add `head.Preload`/`head.Alternate` links on navigation; that part did not fit the bundle budget. Server-rendered HTML changes: the page `<title>` element now carries `data-fw-head`.
- **`fw soak` (#16):** when the browser driver exits with an error, the returned error now ends with the last 2 KB of its stderr, so the browser's own message is visible. Temporary profile and run directories use short names, so a long `TMPDIR` cannot push Chromium's socket paths past the 108-byte Unix limit. The profile-cleanup test uses a short temporary root; it failed on the Linux CI runner in v1.6.6 and v1.6.7.

No exported API change.

## [1.6.7] - 2026-12-19

### Fixed
- **`fw dev`: a page load during an app-server restart no longer gets an unstyled page.** The dev server stopped the old app server before the new one was listening, and requests in that gap got the dev server's fallback page. The fallback page was served with `style-src 'self'` and no nonce, so the browser blocked every style the client inserted. A restart now starts the new server, waits until it accepts connections, switches over and only then stops the old one; if the new one never becomes ready, the old one keeps serving. While a server is starting, requests wait for it (up to 3 s) instead of getting the fallback. The fallback page and dist HTML now carry a per-response nonce in `style-src` and on an empty `<style data-fw-css>`, and send the cross-origin isolation headers when isolation is on. Responses proxied from the app server keep their own policy.
- **`fw dev`: hot swap no longer logs "Go program has already exited".** `wasm_exec.js` does not cancel the timers it scheduled when a Go program exits, so one fired after the old instance was torn down. The dev client now waits for the old instance to exit (also for the instance the page booted with, which had no run promise registered) and cancels its pending timers. The loader exposes `currentGo()` and `currentRun()` for this.

Together with v1.6.5 this closes the report that a dev reload lost its CSS until a manual refresh. All three paths were checked in a browser.

No exported API change.

## [1.6.6] - 2026-12-19

### Fixed
- **router (#29):** when a loader result cannot be encoded for the hydration boot payload, the render now fails with `FW-ROUTER-LOADER-ENCODE` instead of silently dropping the record (the client then re-ran the loader).
- **rpc (#9):** a second `Submit`/`SubmitSync` on a form while one is in flight is refused with `FW-RPC-FORM-BUSY` instead of sending the form twice. Rolling back an optimistic patch that is not the newest now re-applies the newer patches on top of the remaining state, so the rolled-back change disappears (for patches a, b, c, rolling back b now shows a and c; before, b's effect stayed visible). Optimistic update functions may therefore run more than once and must be pure.
- **a11y (#13):** dismissing a menu by clicking outside keeps focus where the user put it; a disabled active item keeps a tab stop.
- **cmd/fw:** the dev server sends COOP, COEP and CORP when `security.crossOriginIsolation` is set, and `fw export` writes them into the nginx, Caddy, `_headers`, `vercel.json` and S3 host configs (#11); the dev server accepts a bare IPv6 loopback host; XLIFF output rejects duplicate keys and keys that are not valid XML 1.0; error columns count a rune split by a byte column once (#15); `fw soak` waits for a usable page socket and removes its browser profiles (#16).
- **tools/gowasmexec (#15):** a blank `GOROOT` is ignored when asking the go command.
- **Tests:** the dev-server watcher test and the IndexedDB write-queue FIFO test no longer depend on wall-clock waits (#16, #23).
- **Docs (#17):** Go snippets in the guides and skills that no longer compiled against the current API are fixed.

### Added
- Error codes `FW-RPC-FORM-BUSY` and `FW-ROUTER-LOADER-ENCODE` (`docs/error-codes.md`).

No exported API change.

## [1.6.5] - 2026-12-19

### Fixed
- **Dev hot swap left a server-rendered page without CSS (`app/hotswap_wasm.go`, `app/app_wasm.go`):** under `fw dev`, after a source change the page came back with browser default styling until it was reloaded by hand. The hot-swap teardown emptied the framework's style sheet but left the server render's boot payload (`#__fw_boot`) and root marker (`data-fw-root`) in the document. The new instance read the payload, marked every server-rendered style rule as already present and inserted none; it also took the hydration path on the emptied root. Teardown now removes both, so the new instance does a clean client mount, and the CSS manager no longer trusts seeded rule hashes when the sheet is empty. Development builds only; production builds change by 211 bytes (the CSS manager part). Regression test: `app/bugfix_hotswap_css_wasm_test.go`. Checked in a browser: styles, heading change and click handling survive repeated swaps in the same document.

### Known issues
- A page load that lands while `fw dev` restarts the app server can still be served the dev server's fallback page, which cannot apply styles under its security policy, and each hot swap logs one "Go program has already exited" console error. Both are being fixed for the next patch release.

No exported API change.

## [1.6.4] - 2026-12-19

### Fixed
- **Tests (`rpc/traffic_test.go`, `rx/wave2_example_test.go`):** two tests depended on goroutine scheduling and failed the Linux race job in CI since v1.6.1. `TestConcurrencyLimiterLoadSheddingAndQueue` signalled "handler started" with a non-blocking send on an unbuffered channel, so the signal was lost when the handler ran before the test reached its receive and the test waited until the 10 minute timeout; the channel is buffered now. `ExampleTransition` printed the "immediate" state while the transition could already be running on another goroutine; the example holds the transition back until that line has printed.

No framework code changed. No exported API change.

## [1.6.3] - 2026-12-19

### Fixed
- **rpc (#9):** headers and cookies a handler set before returning a `StatusError` are sent with the error response (also for uploads); a GET with a malformed query string is a 400 instead of reaching the handler with empty input; a buffered `Cache-Control` replaces the default instead of being added next to it; 401, 403 and 409 responses are no longer replayed under an `Idempotency-Key`; the client delivers the last SSE event when the stream ends without a blank line.
- **web/pwa `MutationQueue` (#10):** `Enqueue` returns the storage error and drops the mutation when it could not be persisted; a flush re-checks the paused state after waiting for the leader lock. The idempotency key stays stable across a conflict retry, as documented; the stuck retry is fixed on the server side (409 is no longer replayed).
- **replay (#14):** `DecodeJSON` rejects invalid UTF-8 inside strings, skipped numbers follow RFC 8259, and every decode error carries the new code `FW-REPLAY-DECODE`.
- **content (#14):** frontmatter errors carry the new code `FW-CONTENT-FRONTMATTER`; `NaN`, `Inf` and `infinity` stay strings instead of becoming floats; text after a quoted list item is an error.
- **anim, a11y, virtual on the client (#13, #14):** `anim.MotionPreference`, the route focus announcement and the virtual list scroll reads no longer panic or announce `<undefined>` when the host returns a value of an unexpected type.
- **internal/ratelimit (#14):** a `NaN` or infinite rate falls back to the default instead of denying a key forever.
- **`fw` CLI (#15):** `fw.json` with data after the JSON object is rejected; a trailing `--config` is a usage error; `fw check --json` includes the dev build failure; `fw doctor` loads the project-relative config path; `fw doclint` no longer reads CSS custom properties as CLI flags; the markup importer no longer panics on truncated input; an empty image manifest is `[]`, not `null`; a function with no body is not scanned for cache-directive auth access; compiler diagnostics with non-positive line or column are ignored; upper-case `.WASM` and `.HTML` paths map to the same symbol map and route; an unknown precompression algorithm produces a warning; the synced-collection recipe names its codec `<Type>RecordCodec`.
- **dev server (#15):** an encoding listed with `q=0` is not served; `HEAD` for the HTML fallback has no body; an empty CSS variable name is not hot-patched.

Two error codes were added to the registry: `FW-REPLAY-DECODE` and `FW-CONTENT-FRONTMATTER`. No exported API change.

## [1.6.2] - 2026-12-19

### Fixed
- **`fw doclint` (`cmd/fw/internal/tools/doclint.go`):** the rule ids of `fw update` (`FW-UPDATE-*`) are no longer reported as error codes missing from `internal/errcode`. They are rule ids of the CLI, like `FW-VET-*`, `FW-DOC-*` and `FW-TEST-*`, which were already skipped. The v1.6.0 changelog and migration guide name `FW-UPDATE-V16-NAMES` and `FW-UPDATE-KEYEDLIST`, which made the "Hygiene and Lint" CI job fail on v1.6.0 and v1.6.1. Regression test: `cmd/fw/internal/tools/bugfix_doclint_rule_ids_test.go`.
- **Docs (`README.md`, `llms.txt`):** the v1.6.1 version bump also rewrote five historical mentions of v1.6.0 ("Removed in v1.6.0", the rename tables, the one-time breaking exception). They say v1.6.0 again.
- **`llms.txt`:** the "One Canonical Name Per Concept" section no longer calls the table "canonical v1.3.0" or says that deprecated aliases keep working through v1.x; v1.6.0 removed them. The keyed-list row lists `Get(t, k)`, `Peek(k)` and `At(t, i)` and moves `GetKey` and `PeekKey` to the removed column.

- **GitHub Pages site (`site/`):** the site still presented itself as 1.3.0 (title, header, boot screen, build hash) and its install command pinned `@v1.3.0`. It now names the 1.6 release line, installs `@latest`, and has a "What changed in 1.6" section on the home page with links to the naming rules, the migration guide and the changelog. The section titled "New in 1.3.0" is now "Added in 1.3.0".

### Added
- **`release-check` covers the site (`scripts/ci/release_check.go`, `AGENTS.md` section 6):** a MAJOR or MINOR bump must update the GitHub Pages site in the same commit. `site/release.go` names the release line twice (`siteVersion` for what the site shows, `siteReleaseNotesFor` for the release notes written for it), and `go run ./scripts/ci release-check` fails when either constant or a version string in `site/static` names another line. The check now runs in the CI "Hygiene and Lint" job and in the release workflow; before this it ran only by hand. PATCH bumps need no site change.

No exported API change.

## [1.6.1] - 2026-12-19

### Fixed
- **Owner cleanup growth in timers and microtasks (`rx/timers.go`, `rx/batch_microtask.go`, `rx/helpers.go`, `rx/runtime.go`, GitHub #27 RX-04, RX2-07):** `rx.After`, `rx.Every` and `rx.NewDebouncer` appended one cancel closure to the owner's cleanup list per call and nothing removed it once the timer fired or was cancelled, so an owner that ran timers in a loop grew by one cleanup per timer until it was disposed. Each live timer now holds a child `Owner` that unlinks itself when the timer fires or is cancelled. `rx.ScheduleMicrotask` and `rx.AfterCommit` register one cancel per owner instead of one per drain or commit, tracked by a one-byte hook mask in the padding of `Owner`, so `Owner` does not grow and the microtask path loses a map write per drain.
- **Tests:** `rx/bugfix_issue27_timers_test.go`, `rx/bugfix_issue27_timers_internal_test.go`, `rx/bugfix_issue27_microtask_internal_test.go`, `rx/bugfix_issue27_aftercommit_internal_test.go`.

No exported API change.

## [1.6.0] - 2026-12-19

### BREAKING: one naming scheme for the whole exported surface

This release renames or re-shapes about 270 exported functions and methods and removes the old spellings without a deprecation period. It ships on the v1 line by the maintainer's decision, as a one-time exception to the compatibility policy ([COMPATIBILITY.md](./COMPATIBILITY.md)); the module path is unchanged. `fw update` rewrites the unambiguous renames and lists the rest; `go build ./...` names anything that remains. Both rename tables are in [docs/api-naming.md](./docs/api-naming.md#renamed-in-v160).

### Changed
- **Naming scheme (`docs/api-naming.md`, `internal/apinames`):** fifteen rules, checked by `go test ./internal/apinames/` against the parsed exported surface of all 46 public packages (functions, methods and the methods of exported interfaces) with an empty exception list: `ctx` first, `*rx.Track` first (second after a context), `Is`/`Has`/`Can` names return `bool`, no `Get` prefix, sources accepted as `rx.Getter`, callbacks after plain values, the option parameter named `opts`, widget parts named for the part, `Bind…` in `h` returns an `h.Item`, no method returns a read-only handle, a `*rx.Signal` accessor ends in `Signal`, and a `func()` event helper takes nothing else.
- **Read-only reactive state is always a tracked read.** Every method that returned an `rx.Getter`, `rx.Read` or `*rx.Memo` now takes the track and returns the value: `form.FieldError(t, name)`, `rc.PathValue(t, "id")`, `drag.Position(t)`, `pq.Pages(t)`, `datePicker.Selected(t)`, `grid.VisibleRows(t)`, `hist.Get(t)` (47 methods across `rx`, `rpc`, `router`, `validate`, `virtual`, `anim`, `i18n`, `a11y`). Pass the method value where a getter is needed, or `rx.At(rc.PathValue, "id")` for a read with one argument.
- **Yes/no state:** `Loading(t)`, `Pending(t)`, `Ready(t) bool`, `Valid(t)`, `Settled(t)` and similar became `IsLoading(t)`, `IsPending(t)`, `IsReady(t)`, `IsValid(t)`, `IsSettled(t)`; the track comes first (`tree.IsExpanded(t, id)`); plain facts follow the same prefix (`pool.IsUsingWebWorkers()`, `catalog.IsLoaded(locale)`).
- **Writable state:** a widget's signal accessor ends in `Signal` and sits next to the tracked read: `dialog.OpenSignal()` / `dialog.IsOpen(t)`, `tabs.ActiveIndexSignal()` / `tabs.ActiveIndex(t)`, `combobox.QuerySignal()` / `combobox.Query(t)` (21 accessors in `a11y`).
- **Async values share one protocol:** `Get(t) T`, `Data(t) (T, bool)`, `Err(t)`, `IsLoading(t)`/`IsPending(t)`/`IsReady(t)`, `Peek()`, `PeekData()`; `AsyncMemo.Result(t)` returns value, readiness and error together. `rx.KeyedList` reads by key with `Get(t, k)`/`Peek(k)` and by position with `At(t, i)`/`PeekAt(i)`/`SetAt(i, v)`.
- **`router`:** `rc.PathValue(t, k)`, `rc.Query(t, k)`, `rc.QueryAll(t, k)` are tracked reads; the untracked forms are `rc.PeekPathValue(k)` and `rc.PeekQuery(k)`; typed routes expose `BindParams(ctx)` and `BindParamsResult(ctx)`; `rc.IsNavigating(t)`, `router.Active`, `rc.NavTiming(t)`.
- **`h`:** `BindText` → `Text`, `BindInt` → `TextInt` (any integer type), `Show` → `If`. Input binders take any `rx.Writable[T]`: `BindValue(w)`, `BindChecked(w)`, `BindSelect(w)`, `BindIntValue(w)`, `BindFloatValue(w)`, `BindNumber(w, mods...)`, `BindValueWith(w, mods...)`; the two-function forms end in `Fn` (`BindValueFnWith` replaces `BindValueToWith`). List renderers all start with `For` (`Each` → `ForValues`). `DblClick` and `RightClick` take exactly one `func()`. `h.BoundField` is an `rx.Writable[string]` with `Error(t)`, `IsTouched(t)`, `MarkTouched()` and `ErrorID()`.
- **`validate`:** a typed field is the `rx.Writable[string]` itself (`h.BindValue(field)`); `field.Error(t)`, `field.IsTouched(t)`, `form.FieldValue(t, name)`, `form.IsFieldTouched(t, name)`.
- **`a11y`:** widget parts are named for the part and return one `h.Item` (`acc.Trigger(i)`, `chips.RemoveButton(i)`, `dialog.Title()`, `dp.Cell(d)`); every widget that opens has `Show()`, `Close()`, `Toggle()` and `IsOpen(t)`; accordions use `Expand(i)`/`Collapse(i)`/`IsExpanded(t, i)`; `contextMenu.ShowAt(x, y)`.
- **Function results are getters.** A function that is not a `New…` constructor no longer returns `rx.Read` or `*rx.Signal`; it returns an `rx.Getter` that is passed as it is: `h.If(observers.PrefersDark(ctx), …)`, `h.Text(i18n.Locale(ctx))`, `h.If(rx.TransitionPending(ctx), spinner)`. This covers `rx.Const`, `rx.Deferred`, `rx.DeferredEqual`, `rx.TransitionPending`, `anim.MotionPreference`, `h.ActivityVisible`, `i18n.Locale`, `app.WatchMemoryPressure`, `pwa.Online`, `device.ObserveMotion`, `device.ObserveOrientation` and the eleven `web/observers` functions. Drop `.Get`; write `g(rx.Untracked())` for `.Peek()`.
- **Browser and data packages (`web/*`, `auth`, `column`):** the same scheme. Handles became tracked reads (`bp.IsAtLeast(t, name)`, `prompt.CanInstall(t)`, `registration.IsUpdateAvailable(t)`, `queue.IsPaused(t)`, `election.IsLeader(t)`, `presence.Peers(t)`, `coll.IsLoading(t)`, `db.IsVersionOutdated(t)`, `engine.Status(t)`, `syncedList.IsReady(t)`, `session.IsAuthenticated(t)`; `session.Get(t)` is the tracked read and `session.Peek()` the untracked one). The `Get` prefix is gone: `storage.Cookie`, `device.CurrentPosition`, `device.Network`, `media.UserMedia`, `push.Subscription`, `auth.RequestPasskey`, `idb.All`, `idb.AllKeys`, `idb.Range`, `idb.TxRange`, `idb.TxByIndex`, `dict.Get`/`dict.Set`/`dict.ID`. Two interfaces follow: `media.Provider.UserMedia` and `idbsync.LeaderElection.IsLeader(t) bool`, which `*realtime.LeaderElection` satisfies directly.
- **Argument order:** `idb.NewVersionedCodec(currentVersion, decoders, encode, legacyDecoder)`, `rx.AutoSave(ctx, source, delay, save, opts...)`, `rpc.NewOptimisticAction(cfg, fn)`, `rpc.NewPagedQueryFunc(initialParam, fetch, nextParam)`, `rpc.NewRecordWireCodecWithLimit(maxBytes, encode, decode)`, `app.NewProxyMiddleware(next, fn)`, `virtual.NewDataGrid(ctx, rows, cols, keyFn, opts...)`. `rx.Optimistic` and `rx.OptimisticEqual` take the base as an `rx.Getter`.

### Removed
- **Aliases with a canonical twin:** `rx.MapRead`, `rx.MapGetter` (use `rx.View`), `KeyedList.Insert`/`RemoveByKey`/`UpdateByKey`/`GetKey`/`PeekKey`, `Resource.Value`, `h.TextOf`, `h.IntOf`, `h.ShowSignal`, `h.KeySignal`, `h.TextMap`, `h.FieldText`, the Signal-only and `…To` input binders, `h.Each`, `rc.PathValueSignal`/`QuerySignal`/`QueryAllSignal`.
- **The 21 `a11y` methods that returned `[]h.Item`** (`dialog.TriggerAttrs()`, `tabs.TabAttrs(i)`, `menu.ItemAttrs(i)` and the rest): place the single-item part on the element, `h.Button(dialog.Trigger(), …)`.

### Added
- **Projections (`rx/project.go`):** `rx.View(g, fn)`, `rx.Eq(g, v)`, `rx.Choose(cond, yes, no)`, and `rx.At(read, arg)`, which binds the argument of a tracked read. With them a binding rarely needs a closure.
- **`i18n.WithLocaleSignal(ctx, sig)`** binds a locale signal the caller keeps, for switching the locale of one subtree.
- **`h.TextInt[T rx.Integer]`**, **`Resource.IsReady(t)`**, **`Resource.Peek()`**, **`rc.NavTiming(t)`**, `tooltip.Toggle()`, `combobox.Show()`/`Close()`/`Toggle()`, and `IsNil()` on `rx.Store`, `rx.FieldSignal` and `rx.KeyedFieldSignal`.
- **`fw vet` (`cmd/fw`):** `FW-VET-UNTRACKED-BINDING` warns when a `func(t *rx.Track)` binding reads only untracked state and so never updates. `FW-VET-TW-CLASS` resolves same-file constants and once-assigned locals and also checks `tw.Parse` and `tw.Valid`.
- **`fw update` (`cmd/fw`):** rule `FW-UPDATE-V16-NAMES` migrates application code to the v1.6.0 names and lists the call sites it cannot decide without type information.

### Performance
- The documentation site bundle (Go 1.25.0, production build) is 12,562,199 B, against 12,571,677 B at v1.5.20. Binders that take `rx.Writable[T]` call it only from non-generic functions; see the devlog for the 86 KB this avoids.

### Known limits
- Three symbols stay deprecated until v2 and are not checked by the naming test: `rx.NewRuntime`, `Runtime.Flush`, `app.OnBeforeUnload`. The `fwexp` experimental tier is not checked either.

---

## [1.5.20] - 2026-12-19

### Fixed
- **New coded error (`css/global.go`, `css/build_dev.go`, `css/build_prod.go`, GitHub #20 UI-11):** `FW-CSS-CLASS-COLLISION` is raised (as a coded panic) in development builds when two different rule sets hash to one class name. Production builds (`-tags production`) perform no check and keep the first rule seen for a hash, as before; the comparison runs only on a hash hit and the dev-only text map is never allocated in production.
- **Error-code registry (`internal/errcode`, GitHub #24 REPO-07):** registers `FW-APP-MAINTENANCE` (AppMaintenance), `FW-PERF-HEAP-BUDGET` (PerfHeapBudget) and `FW-PAR-FALLBACK` (ParallelFallbackAlias), and adds a registry/docs sync test (`internal/errcode/registry_sync_test.go`) that scans `FW-*` literals with `go/scanner` and compares them with `docs/error-codes.md`. `devtools.HeapBudgetWarningCode` stays an untyped constant. `docs/error-codes.md` was updated in the branch and matches the registry.
- **Docs:** `spec.md` §5 (64-bit rule hashes) now describes the development-build collision check.
- **Tests:** `css/bugfix_issue20_collision_test.go` (development) and `css/bugfix_issue20_collision_prod_test.go` (`-tags production`).

## [1.5.19] - 2026-12-19

### Fixed
- **Test-only (GitHub #23):** seven commits make tests that failed under `-tags production` or `-tags fwdev` select the right expectations per build, using new `tagaware_*_test.go` files with matching build constraints in `app`, `css`, `internal/errcode`, `rx`, `testkit/conformance` and `tests/integration/lists`, and adjusting existing tests in `app` and `h`. No product code changed.
- **Verification:** the default, `-tags production` and `-tags fwdev` runs pass across the touched packages.

## [1.5.18] - 2026-12-19

### Fixed
- **CL-10 (`app/events_wasm.go`, `app/island_wasm.go`):** events inside an open shadow root now reach delegated handlers.
- **CL-06 (`app/hydrate_wasm.go`):** the hydration-ready flag is set only after chunked list hydration finishes.
- **Tests:** `app/bugfix_issue25_shadowroot_wasm_test.go` and `app/bugfix_issue25_chunkready_wasm_test.go` (js/wasm). The 01-counter client shrinks by 1,069 B raw on Go 1.25.0.

## [1.5.17] - 2026-12-19

### Fixed
- **Test fix:** `TestDefaultSecurityScorecard/09_EncryptedRevocableSessionsByDefault` (`app/security_scorecard_test.go`) used a fixed clock of 2026-12-18 12:00 UTC for the cookie codec while the in-memory session store compares expiry against the real clock, so from 2026-12-19 12:00 UTC the test failed on every tree, including the published v1.5.12 to v1.5.15 trees. Those versions are unchanged in behaviour; only this test was calendar-dependent. The subtest now derives its clock from the real time; the tamper, revocation and `FromRequest` assertions are unchanged.
- **Sweep:** about 70 fixed-date literals in test files, plus a probe run with every fixed clock moved 18 months, found no other calendar-dependent test.

## [1.5.16] - 2026-12-19

### Fixed
- **Problem:** the documentation site bundle had been over its 12.00 MiB CI budget since v1.5.0 (12,628,513 B at v1.5.12 against 12,582,912 B), failing the `size-report` step of CI on every version from v1.5.0 to v1.5.15. Cause: v1.5.0's numeric field support made `parseFieldString[F]` and `formatFieldValue[F]` in `validate` switch over 13 numeric types with a generic `parseNumber[N]` inlined per type, and the linker kept one copy per field shape used (about +50 KB of `validate` symbols plus the matching pclntab and type data; no new package entered the client).
- **Fix (`validate/validate.go`):** one non-generic numeric core (`parseNumberBits` / `formatNumberBits` over a uint64 representation with a class and bit width); the generic functions are thin wrappers. Measured on v1.5.12 with the size-report flags on Go 1.25.0: 12,628,513 B to 12,572,196 B (-56,317 B); with v1.5.13 to v1.5.15 merged the site is 12,572,753 B, about 10 KB under budget. 01-counter is unchanged.
- **Behaviour pinned:** `validate/bugfix_site_size_numeric_test.go` is a differential test that keeps the v1.5.9 generic implementations as the reference across all 13 numeric types plus named types and about 70 inputs.
- **Headroom is thin:** about 10 KB under the site budget, and about 16 KB of growth from v1.5.1 to v1.5.9 in `app`, `rx` and `router` remains. The budget is not changed.
- **Process note:** the 01-counter size gate does not see code that only larger applications link (timers, forms). From this version the local gate also runs `size-report`.

## [1.5.15] - 2026-12-19

### Fixed
- **Fix (test only, GitHub #20):** `FuzzSrcsetAndSanitizeIdempotence` failed on `Srcset("#jAvAsCript:")` because its safety property searched the output for the substring `javascript:`. That input is a fragment-only reference with no scheme, the product output is safe and idempotent, and no product code changed. The property is now: every emitted candidate's scheme, extracted by the WHATWG rules, is empty or on the allowlist (http, https, mailto, tel), plus exact `Srcset` idempotence. Regression tables cover fragment, query, path and hyphenated-scheme neighbours (`sanitize/bugfix_issue20_srcset_test.go`).
- **Correction to earlier entries:** the v1.5.2 CHANGELOG and DEVLOG lines that describe this fuzz failure as pre-existing and not fixed are superseded by this entry; the failure was a test-property defect, not a product defect, and is fixed here. The published entries are left as written.
- **Fuzz runs:** main target 60 s (29.1M execs), four other targets 20 s each, no crashers. Coverage of sanitize was 98.2% before the branch and 98.4% measured on the merged tree.

## [1.5.14] - 2026-12-19

### Fixed
- **BEHAVIOUR CHANGE (testkit event dispatch):** a node handler whose owner was disposed earlier in the same dispatch is now skipped, as the client does (`invokeEntry` in `app/events_wasm.go`). `TestEventBubblingAcrossElementRemoval` now expects `child>outer` where it expected `child>inner-wrap>outer`. A removed element whose owner is still alive still receives the event, and debounced or throttled handlers do not run after their owner is disposed.
- **Fix (`testkit/selector_combinators.go`):** `h.Portal` targets and queries resolve descendant (`#a .b`) and child (`#a > .b`) combinators. An unsupported selector (pseudo-classes, `+`, `~`, attribute operators) now fails the test instead of silently mounting at the root.
- **Radio groups, no testkit change:** testkit already matches the client. Recorded as a CLIENT finding still open: `bindCheckedDirect` in `app/dom_fast_wasm.go` writes only from its own element's change event, so after clicking radio B the signal bound to radio A stays true while A is unchecked in the DOM.
- **Still open on #22:** `TestEl.Submit()` validation, owner-leak detection in `AssertNoLeaks`, and testkit applying `h.Prevent` for a handler whose `Fn` is nil (the client attaches nothing).
- **Coverage:** testkit 80.8% to 81.1%. No exported API change.

## [1.5.13] - 2026-12-19

### Fixed
- **Fix (`router/history_wasm.go`, GitHub #12):** on the client, `commit` now checks that `window.scrollTo` is a function before calling it, and `saveCurrentScrollLocked` skips saving unless `scrollX` and `scrollY` are numbers. Before, a partial host made `syscall/js` panic with "property scrollTo is not a function" or "call of Value.Float on undefined", which end the Wasm program. Size is +509 B raw on Go 1.25.0.
- **Rows 2 and 3 of #12 closed as works as designed:** patterns such as `/index.html`, `/a?b` and `/a#b` are not unreachable. They match the percent-encoded spelling of the URL (`/index%2Ehtml`, `/a%3Fb`, `/a%23b`), so they stay accepted, and `router/bugfix_issue12_pattern_test.go` pins that behaviour.
- **Tests:** `router/bugfix_issue12_scroll_wasm_test.go` covers the partial host cases under js/wasm and `router/bugfix_issue12_pattern_test.go` pins the pattern behaviour.
- **Still open on #12:** other rows unchanged.

## [1.5.12] - 2026-12-18

### Fixed
- **Fix (`app/app_wasm.go`, GitHub #21 APP-04, one part):** the client head manager looked up an existing `<meta>` by name or property anywhere in the document, so it adopted a hand-written meta in the application's HTML shell (for example `<meta name="description" content="...">`) and overwrote its content on every page, whereas SSR leaves the shell meta alone and emits its own managed one. The lookup is now scoped to framework-managed nodes (`[data-fw-head]`), so the shell meta is never touched, on navigation and on hydrate.
- **APP-10 (test only, not reproducible):** the boot-JSON marshal error that the server ignores cannot occur with the current inputs (loader values are pre-encoded by the router's codec, resources are validated JSON, flags are booleans). A new test (`app/bugfix_issue21_bootjson_native_test.go`) pins that `__fw_boot` stays valid JSON for a loader value that cannot encode.
- **Tests:** three subtests in `app/bugfix_issue21_metascope_wasm_test.go` and the boot-JSON test fail on the old code or pin the invariant; size about +163 B raw on Go 1.25.0 for this change.
- **Still open on #21, not claimed here:** the rest of APP-04 (after a client navigation to a page with no title the previous title stays, which needs the server to send the shell's default title and awaits an owner decision; `head.Preload`, `head.Alternate` and `head.JSONLD` are not applied on the client after navigation, with implementations measured at about 1.7 KB, 2.7 KB and 2.7 KB raw and not taken), APP-02, APP-05 and APP-11.

## [1.5.11] - 2026-12-18

### Fixed
- **Fix (`h/defer.go`, `h/defer_wasm.go`, GitHub #28 UI-14):** on the client, `h.Defer` viewport (`DeferOnViewport`) and idle (`DeferOnIdle`) callbacks ran user code under a bare `recover()` that swallowed the panic, so a failing deferred section failed silently. Both callbacks now run through `runDeferLoad`, the single panic boundary added for `Options.Load` in v1.5.2; a panic becomes a coded `FW-CONC-PANIC` error and is reported to the `rx.Owner` of the Defer's context (`owner.ReportError`), which routes it to the nearest error boundary or runtime error hook. `Options.Load` behaviour is unchanged except for the message text, now "panic in h.Defer callback" (was "panic in h.Defer Options.Load").
- **Known limit:** if the context carries no `rx.Owner` the panic is contained but not reported.
- **Size:** the first version of this fix (two reporter helpers and a recover-defer closure per callback) cost about +2.7 KB raw in a probe app using viewport, idle and Load Defer; sharing the one existing boundary with a `report` flag costs about +0.5 KB raw (+491 B on Go 1.25.0, +527 B on Go 1.27.3). Applications that do not use `h.Defer` pay nothing: the 01-counter gate size is unchanged.
- **Tests (`h/bugfix_issue28_defer_panic_wasm_test.go`):** both new js/wasm tests fail on the old code (`reported errors = got 0, want 1`); the v1.5.2 Defer tests pass natively and under js/wasm.
- **Still open on #28, not claimed here:** H-01, UI-01, RX2-12, and the API side of H-09.

## [1.5.10] - 2026-12-18

### Fixed
- **Fix (`router/keepalive_cache.go`, GitHub #29 H-13):** `router.WithKeepAliveCache()` with no `KeepAliveInclude` cached every route, including parameterised ones, so after `/items/1` a navigation to `/items/2` restored the cached page for item 1 when the page reads its params once per mount. With an empty Include, `KeepAliveCache.Matches` now matches static patterns only (a `{` other than the trailing `{$}` root marker makes a pattern parameterised); naming a parameterised pattern in `KeepAliveInclude` still caches it by pattern, and a route registered with per-route `KeepAlive()` keeps its documented reuse across param changes. Exclude still wins.
- **BEHAVIOUR CHANGE:** applications that relied on parameterised pages being kept alive by a bare `WithKeepAliveCache()` must now name those patterns in `KeepAliveInclude` (or use `KeepAlive()` on the route). The exported method `KeepAliveCache.Matches` returns false for parameterised patterns when Include is empty.
- **Alternative not taken:** keying cache entries by pattern plus decoded param values, which would cache one entry per param value.
- **Tests (`router/bugfix_issue29_keepalive_test.go`):** three new subtests fail on the old code (`renders=1 lastID="1", want renders=2 lastID="2"`; `Matches("/items/{id}") = true, want false`). Client size +1 B; router benchmark allocations identical on every benchmark (owner's alternating runs).
- **Still open on #29, not claimed here:** H-12 (navigation does not scroll to a `#fragment` target: a working fix exists but costs about 1.8 KB raw id-only or 3.3 KB with the `a[name]` fallback, and a deep link on first load needs a new exported hook; owner decision pending) and UI-09. New finding recorded as open: when a route loader's result fails to encode for the boot payload on the server, the router drops it silently and the loader re-runs on the client with no error surfaced.

## [1.5.9] - 2026-12-18

### Fixed
- **H-06 (`h/control.go`), BEHAVIOUR CHANGE:** `h.ForSlice` with duplicate keys in a production build kept the FIRST occurrence while `spec.md` and `rx.KeyedList` say last-wins; it now keeps the first position and renders the last occurrence. Production apps with duplicate keys therefore render the last occurrence instead of the first. The dev-build panic said "Duplicate key in rx.KeyedList"; it now reads `[FW-RX-DUP-KEY] duplicate key in h.ForSlice`. The extra scan runs only when a duplicate is found.
- **H-09 (documentation, `h/attrs.go`):** the `BindAttr` GoDoc now states that an empty bound value removes the attribute (so a bound `alt=""` cannot be expressed), with a test pinning it. Binding an empty attribute needs a new API (proposed `h.BindEmptyAttr`); owner decision pending, still open.
- **H-08 (documentation, `h/image.go`):** the `ImageBlurPlaceholder` GoDoc promised "progressive decode"; nothing in the framework reads `data-fw-blur`. The GoDoc now says the application's own CSS or script must consume it; a test pins that the option only adds the attribute.
- **Tests:** `h/bugfix_issue28_forslice_prod_test.go`, `h/bugfix_issue28_forslice_dev_test.go`, `h/bugfix_issue28_bindattr_test.go`, `h/bugfix_issue28_image_blur_test.go`; the production and dev ForSlice tests fail on the old `h/control.go` (`row 0: got "A1", want "A2"`). Client size is unchanged by this change; combined tree on Go 1.25.0 (owner's run): Raw 4,388,002 (headroom +16,017) / Gzip 1,208,788 (headroom +7,560).
- **Still open on #28, not claimed here:** UI-14 (`h.Defer` viewport and idle callbacks swallow panics: a working fix exists but costs about 3.8 KB raw in apps that use `h.Defer`; owner decision pending), H-01, UI-01, RX2-12, and the API for H-09.

## [1.5.8] - 2026-12-18

### Fixed
- **BEHAVIOUR CHANGE:** every generated class name changes (15 -> 19 characters). Server and client compute names with the same function, so SSR and hydration agree as long as both are built from the same version; application snapshot tests, golden files or hand-written selectors that pin a generated `fw-...` class name must be regenerated. 4 more bytes per class in SSR HTML and per rule selector.
- **Fix (`css/validate.go` `hashRule`, GitHub #20 UI-11):** generated class names carried only the top 48 bits of the 64-bit FNV-1a rule hash (`fw-` + 12 hex digits) while the spec says 64-bit; they now carry all 64 bits (`fw-` + 16 hex digits). `spec.md` states the width; the example in the `internal/view/view.go` `StyleRuleEntry` comment is now a 16-hex-digit name (comment only).
- **Collision odds (birthday estimate):** at 1,000,000 distinct rules about 1 in 560 with 48 bits, about 1 in 37 million with 64 bits; at 10,000 rules about 1 in 5.6 million before, about 1 in 370 billion now.
- **Unchanged and now stated in `spec.md`:** a hash collision is not detected; `Sink` keeps the first rule seen for a hash and silently drops the other rule's CSS. Collision detection is a possible follow-up, not claimed.
- **Evidence (owner's runs):** both new tests (`css/bugfix_issue20_hash_test.go`) fail with the old `hashRule`; nothing outside css tests assumes the old length (repo-wide grep); `bench/vs-react` uses only external class names so its DOM checksums are unaffected; size about +165 B raw (agent's measurement); combined tree on Go 1.25.0 Raw 4,388,172 (headroom +15,847) / Gzip 1,207,341 (headroom +9,007).
- **Still open on #20, not claimed here:** UI-12 (`css/tw` package-level caches and warning state: needs a new exported API, proposed `tw.NewCache`; owner decision pending).

## [1.5.7] - 2026-12-18

### Fixed
- **CL-09 (`app/dom_fast_wasm.go`):** the static-subtree cache reused a cached subtree without running its per-instance head directives and global event handlers, so with four rows only the first row's `head` directive was applied; subtrees containing a `HeadDirective` or `GlobalEventHandler` are no longer cached.
- **CL-07 (`app/island_wasm.go`, `app/island.go`, `docs/09-scaling-and-js-interop.md`):** an interaction-triggered island (`IslandInteraction`) hydrated on pointerdown, focusin or keydown only, so a click with no pointer events (assistive technology, `el.click()`) never hydrated it; click is now a trigger too, and because the island's listener runs before the click bubbles to the delegated document handler, the hydrated content handles that same click. The `IslandInteraction` doc comment and the scaling docs list click among the triggers.
- **APP-12 (test only, `app/bugfix_issue25_solefor_wasm_test.go`):** a regression test pins that the sole-child `For` rollback disposes its speculative row owners; the reported owner leak is not reproducible on current code. The other half of that finding (row `Render` called more than once on rollback) is real and still open.
- **Tests:** `app/bugfix_issue25_staticside_wasm_test.go`, `app/bugfix_issue25_islandclick_wasm_test.go`; both new product tests fail on the old app code (`hydrate calls after click: got 0, want 1`; `head directive evaluations: got 1, want 4`).
- **Size (owner's runs):** combined tree on Go 1.25.0: Raw 4,388,159 (headroom +15,860) / Gzip 1,207,372 (headroom +8,976); this version alone adds about +46 B raw.
- **Still open on #25, not claimed here:** CL-06 (ready flag set before chunked hydration has attached handlers; a fix exists but costs about 2.2 KB raw of client size, owner decision pending), CL-10 (delegated events inside a shadow root; fix costs about 1.7 KB raw, owner decision pending), CL-03, CL-08, APP-12 double render.

## [1.5.6] - 2026-12-18

### Fixed
- **RX-03 (`rx/runtime.go`):** `Owner.Dispose` stopped at the first panicking cleanup, so later cleanups never ran and the owner's `Done` channel never closed; every cleanup now runs and the original panic then propagates.
- **RX2-01 (`rx/runtime.go`, `rx/signal.go`):** a panic in a `Track.OnCleanup` callback killed the computation permanently (and was process-fatal on native); the remaining cleanups run, the computation stays usable, the panic propagates.
- **RX-02 (`rx/runtime.go`):** an `FW-RX-CYCLE` panic stranded unrelated queued computations as permanently dead effects; they are re-queued.
- **RX2-02 / RX2-03 (`rx/transition.go`, `rx/optimistic.go`, `rx/async_memo.go`):** `TransitionController` wedged for good when an `IsPending` subscriber panicked once (publishing flag stuck); the same defect existed in `OptimisticValue` and `SuspenseBoundary`.
- **RX2-06 (`rx/helpers.go`):** an `AfterCommit` batch lost its remaining callbacks when one panicked.
- **Also fixed, found while testing this branch:** on v1.5.4 a cleanup registered on a computation while that computation was being torn down stayed attached to the released computation node, and client builds recycle those nodes, so a stale cleanup could later run for a different computation (reachable only in production builds, where the stale-Track guard is compiled out). A disposed computation's cleanups now run exactly once and the list is dropped on release.
- **Mechanism (`rx/unwind.go`):** no `recover` and no re-panic anywhere (the original panic value and stack propagate); one resumable `drain` helper is the only deferred panic boundary, used by a `teardown` walker (one drain per top-level `Dispose`; a leaf owner with at most one cleanup skips it), by `AfterCommit` and by the publish guards. Size lesson: the first version (a recover/re-panic per callback) cost +5.9 KB raw and a version with deferred continuations per function +9.0 KB raw with owner create/dispose 11 to 13% slower, because every Wasm function containing a `defer` costs roughly 0.7 to 1 KB; the single-drain design costs about +2.7 KB raw.
- **Evidence (owner's runs, merged onto v1.5.4):** 15 of the new tests (`rx/bugfix_issue26_*_test.go`) fail on v1.5.4 rx code; rx coverage 88.9% / 89.0%; size on Go 1.25.0 Raw 4,387,943 (headroom +16,076) / Gzip 1,208,826 (headroom +7,522), i.e. +2,555 B raw / +426 B gzip over v1.5.4; alternating benchmarks v1.5.4 vs branch, 24 samples each: owner create/dispose child +0.2% / root -0.6% (lower quartile), Mount1000RowOwnersAndWatches +0.1%, effect rerun -4.3%, tracked signal read +1.2%, allocations identical on all eleven benchmarks. The seven rx tests that fail under `-tags production` are the same seven on v1.5.4 (pre-existing, tracked in issue #23).
- **Still open on #26, not claimed here:** RX-01, RX2-05, RX2-04 (pooled keyed-list rows read or written after the lock is released), RX2-09, RX-05. Known open design question: a cleanup that re-registers itself on an Owner during that owner's disposal still runs without bound (unchanged from v1.5.4).

## [1.5.5] - 2026-12-18

### Fixed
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

## [1.5.4] - 2026-12-18

### Fixed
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

## [1.5.3] - 2026-12-18

### Fixed
- **Fix (`router/matcher.go`, `router/modal_route.go`, `router/url.go`, GitHub #29 UI-07):** the router matched and bound the raw, still percent-encoded path: `/u/a%20b` gave the param `a%20b`, and a route registered as `/café` never matched its real request `/caf%C3%A9`. Path segments are now percent-decoded for literal comparison and for params (including the multi-segment wildcard); pattern literals are decoded once at registration.
- **Properties, each covered by a test (`router/bugfix_issue29_pathdecode_test.go`):** segments are split and dot-cleaned on the RAW path before decoding, so `%2F` stays inside its segment and `/a/%2E%2E` binds the param value `..` without being cleaned into a traversal; malformed escapes (`%ZZ`, `%4`, trailing `%`) are left as written; `Location.Path` stays raw.
- **Design history:** the first version decoded inside the per-route comparison loop; allocations were unchanged but matching benchmarked 16% to 65% slower (static route among 1,000: 6,190 ns -> 10,196 ns) because every literal segment of every candidate route paid a scan. The final version decodes once per request, before the route loop, only when the path contains `%`, and the loop is the original code; alternating before/after runs are at parity (static_first_1000 6,222 -> 6,161 ns; param_last_1000 4,787 -> 4,744; wildcard_1000 4,488 -> 4,485; miss_1000 4,180 -> 4,193; allocs/op identical). The same decode-before-match is applied in modal route matching.
- **Evidence (owner's runs):** 31 subtests fail on the old code; a differential fuzz of the decoder against `net/url.PathUnescape` ran millions of inputs with no mismatch.
- **Size cost:** about +3.6 KB raw / +1.2 KB gzip in the minimal client (owner's clone, Go 1.25.0: Raw 4,381,935 B, headroom +22,084; Gzip 1,207,809 B, headroom +8,539; before: +25,657 / +9,783). No new packages are linked; the cost is the decoder's code under Go's Wasm code generation. Accepted because correct URL params are core routing behaviour. The gzip margin caveat from v1.5.2 still applies to locally measured lines.
- **Not checked:** every place that derives a keep-alive or prefetch cache key from route params (they now see decoded values, the same as `Resolve`).
- **Not fixed, still open on issue #29:** UI-09 (navigation errors such as a redirect loop are swallowed; routing them to the error page conflicts with an existing test that says a failed navigation must not change the URL, so it needs a decision), H-12, H-13.

## [1.5.2] - 2026-12-18

### Fixed
- **H-02 (`app/ssr.go`):** `h.BindSelect` / `BindSelectTo` rendered no `selected` option on SSR, so server HTML showed and submitted the first option; SSR now marks the option matching the bound value (by `value` attribute, or by text when there is none). Known edge: an explicit `Selected(false)` on the matching option is overridden. testkit parity not done (its select model differs).
- **H-07 (`h/image.go`):** `h.Image` built a broken `srcset` for source URLs containing a comma and dropped it for URLs containing a space; candidates are now percent-encoded (`,` space tab LF FF CR) by a local zero-allocation-fast-path function. Size lesson: the first version used a package-level `strings.NewReplacer` variable, which cost +1,417 B raw / +2,222 B gzip in EVERY client because init-time variables cannot be dead-code eliminated; the hand-written function costs 0 B for clients that do not use `h.Image`.
- **H-03 (`app/dom_fast_wasm.go`):** on the js/wasm client, children of `h.ForeignObject` were created in the SVG namespace on both the fast HTML path and the `createElement` fallback; they are now HTML (+441 B raw / +127 B gzip, the only size cost of this version). Verified on the fake DOM; not in a real browser.
- **H-10 (`h/defer.go`):** `h.Defer` ran `Options.Load` in a goroutine with no panic containment, so a panicking loader crashed the process; the panic is now recovered, wrapped as `FW-CONC-PANIC` and sent down the existing load-error path. With no `Error` option a load panic renders nothing, the same as a returned error.
- **Tests:** `app/bugfix_issue28_selectssr_native_test.go`, `app/bugfix_issue28_foreignobject_wasm_test.go`, `h/bugfix_issue28_image_test.go`, `h/bugfix_issue28_escape_internal_test.go`, `h/bugfix_issue28_defer_test.go`.
- **Not fixed, still open on issue #28:** UI-01 (`For`/`ForSlice` with a defined key type such as `type UserID int`: a `comparable` type parameter's underlying kind cannot be found without reflect, so it needs an API decision), H-01 (effect panics bypass `ErrorBoundary`; needs rx work), H-06, H-08, H-09, UI-14, RX2-12.
- **Size-gate caveat:** gzip headroom figures differ by about 1.5 KB between checkouts on the development machine. CI itself reported +10,010 B gzip headroom for v1.4.9 and a verification clone reproduces CI (about +10.0 KB at v1.5.0), so treat about 10 KB, not the 11.5 KB some local runs print, as the true gzip margin at v1.5.x.

## [1.5.1] - 2026-12-18

### Fixed
- **Fix (`sanitize/sanitize.go`, GitHub #20 UI-02):** `sanitize.HTML` treated every `<` as the start of a tag: text such as `1 < 2` or `x <3 y > z` lost everything up to the next `>` and could swallow a following end tag (`<p>1 < 2</p><p>next</p>` nested the paragraphs). A `<` now opens markup only when followed by an ASCII letter, `/` plus a letter, `!` or `?` (the HTML tokenizer rule); any other `<` is emitted as `&lt;` and the text after it is processed normally.
- **Safety evidence (owner's runs):** a 34-row regression table (`sanitize/bugfix_issue20_literal_lt_test.go`, 21 rows failed before), 22 hostile inputs all safe and idempotent (for example `<3<img src=x onerror=alert(1)>` -> `&lt;3<img src="x">`, `<<a href=javascript:alert(1)>x</a>` -> `&lt;<a href="about:blank">x</a>`), eight sanitize fuzz targets 15 s each clean, coverage 98.2%.
- **Behaviour notes:** `<b then c>` is still a `b` element (a browser parses it that way); `</>` and `</   >` now appear as escaped text where a browser would drop them (both safe); two existing test expectations that encoded the old behaviour were updated (`sanitize/sanitize_test.go`, `sanitize/unit_security_test.go`).
- **Pre-existing, not fixed, tracked on issue #20:** fuzz target `FuzzSrcsetAndSanitizeIdempotence` fails on `Srcset("#jAvAsCript:")` on the published code too; the input is a harmless fragment and the fuzz check is over-strict. Still open on #20: UI-11 (class hash is 48-bit, docs say 64-bit), UI-12 (`css/tw` package-level caches).

## [1.5.0] - 2026-12-18

### Fixed
- **Added `validate.NumberField[T any, N Ordered](name string, get func(T) N, rules ...FieldRule[N]) Rule[T]` (`validate/validate.go`, GitHub #19 UI-15):** covers DEFINED numeric types (`type Age int`), which plain `Field` cannot detect without reflection. Parsing uses the `Ordered` constraint and needs no reflect; input that does not fit the type is rejected, not truncated.
- **`Field` numeric kinds (UI-15):** `validate.Field` could parse and format only eight exact Go types; a field of `int8/16/32`, `uint8/16/32` or `uintptr` reported "invalid value" forever once edited and had an empty initial string. `Field` now handles every built-in integer and float kind through generic helpers (no `reflect`); out-of-range integers and float overflow are rejected, not truncated. Remaining limitation: a defined numeric type passed to plain `Field` still reports "invalid value"; `Field`'s GoDoc now directs to `NumberField`.
- **`Form.Validate` (UI-16, `validate/async.go`):** it overwrote every field error from the sync schema, wiping an async-validator error and returning true; it now tracks sync and async errors separately, keeps async errors, and returns false while any async check is pending (documented).
- **Pattern engine (UI-03, `validate/pattern.go`):** the engine silently treated unsupported regex syntax as literal characters (`\b \B \A \z \Z \xNN \p{..} \P{..}`, backreferences, POSIX classes like `[[:alpha:]]`); these now fail at compile time with `FW-VALIDATE-PATTERN`. `\f` and `\v` are supported as literals. BEHAVIOUR CHANGE: a pattern that used such syntax compiled before (and mis-matched) and is now rejected.
- **UI-18 (part):** `FloatFieldAdapter` rejects NaN and Inf. Not fixed here: the `h`-side Bind int/float helpers ignoring an emptied input (package `h`).
- **UI-19:** `Form.ApplyRPCError` replaces the previous response's server errors and no longer creates phantom fields for unknown or nested names (`FieldError` on an unknown name no longer adds a field).
- **UI-17 (`validate/async.go`):** `AsyncValidator` publishes its validating state with a version check so a stale result cannot clear `Validating` while a newer check runs (reasoned from the code; the interleaving could not be forced in a test), and a panic in an `AsyncRule` is recovered and fails closed with a coded message.
- **Skipped as product decisions, still open on issue #19:** UI-05 (Email leniency), UI-06 (URL host rules), UI-04 (`\s` matches Unicode whitespace).
- **Note:** `validate` now imports `unsafe` for one compile-time `unsafe.Sizeof` (float32 vs float64 formatting); no pointer use.

## [1.4.15] - 2026-12-18

### Fixed
- **Streaming SSR persist (`app/stream.go`, GitHub #21 APP-01):** streaming SSR, the default mode of `app.Handler()`, never emitted the `<script id="__fw_persist__">` that buffered rendering and `RenderToString` emit, so `rx.Persist` / `rx.PersistString` state computed on the server never reached the client and hydration re-ran the load. The streaming renderer now creates the `PersistBag` and emits the script after the Suspense chunks have finished, immediately before `</body>`, through the same `EscapeBootJSON` path.
- **RouteCache request id (`app/ssr_cache_native.go`, GitHub #21 APP-03):** `RouteCache` replayed the first request's `X-FW-Request-ID` header and `fw-request-id` meta tag to every later client on a cache hit; cached entries now store neither, and HIT/STALE responses carry the current request's id (`Content-Length` kept in sync).
- **Tests:** `app/bugfix_issue21_persist_test.go` and `app/bugfix_issue21_cache_reqid_test.go`; both were confirmed to fail on the old code.
- **Not fixed, and why:** APP-02 (boost frames and server islands render without their CSS rules) needs a decision on how partial CSS is delivered under strict CSP, since neither function receives the request nonce; APP-10 (ignored boot JSON marshal error) is not reachable through any public path because every input is already validated JSON.
- **Not verified:** the persist fix was verified by tests and by reading the hydrator, not in a real browser, because no example uses `rx.Persist`; `app/traffic_native.go` `MicroCache` has a similar store/replay path that was not checked for the same request-id replay.

## [1.4.14] - 2026-12-18

### Fixed
- **Flaky tests fixed (`rx/cover_async_test.go`, `rx/timers_test.go`, `rx/helpers_test.go`, `rx/controller_test.go`, `rx/derived_list_test.go`, `rx/solid_primitives_test.go`, `rx/store_test.go`):** measured before the change at -count=1500 -cpu 1,2,8 (4,500 runs each, Go 1.27.3 and Go 1.25.0): `TestCoverTimersDebouncerThrottlerAndMapHelpers` "cancelled Debouncer fired" 2 / 10; `TestCoverTransitionSupersessionAndNoOwner` at five assertion sites 0-3 each; plus `TestMicrotaskAutoDrainCoalescesWithoutManualFlush` ("expected 1 coalesced auto-drain flush, got 2": a real 1 ms auto-drain timer firing between two scheduling calls). All were test bugs: a negative `Debouncer` delay clamps to a zero-delay timer that legitimately fires before the test's `Cancel`, and `Transition`'s flush timer is `AfterFunc(0)` and raced the test.
- **Approach:** the tests now run on fake time inside `testing/synctest` bubbles and assert settled outcomes or the documented guarantee; Transition tests hold a gate transition on a channel so the flush timer cannot pick queued callbacks early. About 45 real sleeps and 10 polling loops were converted; a handful were left on purpose (real-goroutine stress tests, goroutine-count tests, a `time.Now` performance test).
- **KeyedList regression test (`rx/bugfix_keyedlist_pool_internal_test.go`):** the v1.4.10 pooled-row regression test no longer ends in `t.Skip` when it misses its timing window; it forces the interleaving (waits until the reader provably holds the list lock) and was confirmed to fail with "observed {ID: N:0}" when the fix is temporarily reverted.
- **Measured after (owner's runs):** 25 full rx runs per toolchain, 4,500 runs of the rewritten tests per toolchain, and rx under js/wasm twice per toolchain: zero failures; coverage 88.8% (was 88.9%).
- **Honesty note:** two small product windows remain in the code and are tracked in GitHub issue #26 (a `Debouncer`/`After` callback can start just after `Cancel` returned; a `Transition` can run just after disposal); no test asserts on them any more.

## [1.4.13] - 2026-12-18

### Fixed
- **Flaky test (`rx/unit_rx_signal_native_test.go`):** `TestUnitConcurrentMemoEvalWaiterEdges/WaiterUnblocksWhenOwnerDisposedMidEval` failed about 1 run in 3,000 to 7,000 on both toolchains ("got waiter m.Peek() = 0, want 50"). Not a product bug: the test only proved its waiter goroutine had been created, not that it was parked on the in-flight evaluation. A reader that arrives after the owner is disposed while another goroutine is still evaluating takes `Memo`'s disposed fast path and returns the cached value without waiting, which is the zero value for a memo that never completed; a reader already parked on the evaluation gets the computed value.
- **New test shape:** the test now runs under `testing/synctest` and pins five orderings as separate subtests: blocked waiter plus dispose mid-eval (computed value); reader arriving after dispose mid-eval (non-blocking, cached zero, then the value once evaluation finishes); reader after a disposed evaluation finished; blocked waiter when the first evaluator panics; reader after the evaluator panicked. No sleeps or `Gosched` spins; shared state is channels and atomics.
- **Open contract decision:** this `Memo` behaviour (zero for a late reader of a disposed, never-completed memo) is implemented but not documented on `Memo`'s GoDoc, and is tracked for a later revision as a contract decision.

## [1.4.12] - 2026-12-18

### Fixed
- **Fix (`h/group.go`):** `h.Shortcut` with the `Debounce` or `Throttle` modifier scheduled its delayed invocation with a bare `time.AfterFunc` not tied to any `rx.Owner`, so a pending debounced call (or a throttle's trailing call) could run the user's handler after the component that registered it was disposed (unmounted, `If` branch flipped, `For` row removed, route changed), violating the rule that every timer has an owner and a deterministic cancellation path. A delayed Shortcut now carries a mount hook that hands the mount context (which carries the Owner) to its timers: debounce goes through `rx.NewDebouncer`, the throttle trailing call through `rx.After`; both stop on Owner disposal and re-check disposal under their own mutex before calling the handler. A pending debounce scheduled before the mount context arrives is moved onto the owned debouncer at bind. Leading/trailing semantics are unchanged, and a Shortcut without Debounce/Throttle is still the same bare handler with no extra allocation.
- **Behaviour note:** a delayed Shortcut is now a group (listener + mount hook) internally, not a bare `view.GlobalEventHandler`; code that type-asserted the internal view type of a delayed Shortcut must unwrap the group (six assertions in h's own tests were adapted: `h/group_test.go`, `h/unit_h_elements_group_test.go`). The public `h` API is unchanged.
- **Regression tests (`h/bugfix_shortcut_timer_owner_test.go`, `testing/synctest`, fake time, atomics):** on the old code they fail with "handler ran after owner disposal: calls got 1, want 0" (debounce), "calls got 2, want 1" (throttle trailing), and the pending-unowned-debounce case.
- **Audit:** every other timer in `h` was checked and found owner-tied already: `DebounceBind`/`ThrottleBind` via `rx.Debouncer` created from the mount ctx, `h.Defer` timeouts and idle/visibility callbacks released by owner cleanup on both native and js/wasm; ordinary-handler Debounce/Throttle timers live in `app/events_wasm.go` and are stopped in owner cleanup.
- **Size:** 01-counter delta is 0 bytes (the linker drops `Shortcut` when unused).

## [1.4.11] - 2026-12-18

### Fixed
- **validate (`validate/pattern.go`):** pattern matching allocated more on Go 1.25.0 (5 allocs/op vs 1 on Go 1.27.3) because two state slices were passed by pointer into a recursive closure and escaped to the heap under the older escape analysis; `addState` now takes and returns the slice: 3 allocs/op on Go 1.25.0, 1 on Go 1.27.3, behaviour unchanged (pattern fuzz target run 20 s clean).
- **Allocation tests (`internal/racedetect`, `*/wave2_alloc_test.go`):** new test-only package `internal/racedetect` (build-tag pair, imported only by `_test.go` files, adds nothing to client builds); every allocation-count assertion in the repository skips under the race detector, which changes allocation counts. The rx `KeyedList` exact-equality allocation check became a ceiling (Go 1.25.0 allocates 1 where Go 1.27.3 allocates 2); the validate `Pattern` ceiling is 3, with both measurements in a comment.
- **app telemetry scrub test (`app/bugfix_runtime_fuzz_test.go`):** the test no longer searches the whole log for a 3-digit secret: CI failed when `999` appeared inside the logger's own nanosecond timestamp; the test logger drops the time field, secrets are unmistakable tokens, and a new case pins that numeric values in `password=` position are redacted. No redaction gap existed.
- **cmd/fw test files (`cmd/fw/internal/builder/builder_test.go`, `cmd/fw/internal/mcpserver/tools_extended_test.go`):** two fixtures declared `go 1.27.0`, which the Go 1.25.0 floor rejects (now `go 1.25.0`); the dual-SIMD release test skips when the toolchain rejects `GOEXPERIMENT=simd`. Product limitation, stated plainly: `--dual-simd` / SIMD builds need a newer Go than the declared 1.25.0 floor.

## [1.4.10] - 2026-12-18

### Fixed
- **rx KeyedList data race and use-after-recycle (`rx/keyed_list.go`, `rx/keyed_list_rows.go`):** the row pooling introduced in v1.3.3 let untracked readers (`PeekKey`, `PeekAt`, and `GetKey`/`At`/`IndexOf` with an untracked `Track`) read a row after releasing the list lock, while a concurrent `RemoveKey` could zero and pool that row and a later insert reuse it for another key: an unsynchronised read (the data race CI reported in `web/storage/idb` `TestCollectionSingleCopyRollbackAccuracy`: write in `recycleRowLocked` at `rx/keyed_list_rows.go:326` vs read in `Signal.Peek` via `PeekKey`) and a use-after-recycle hazard (a reader could return another key's value or a zeroed value). Untracked readers now copy the value (or the atomic index) under the list read lock; tracked reads still mark the row exposed so it is never pooled, and run `Get` outside the lock so a nil/stale-`Track` panic cannot escape with the lock held. The locking protocol is documented on `keyedRow` / `recycleRowLocked`. Affected published versions: v1.3.3 through v1.4.9.
- **Regression tests (`rx/bugfix_keyedlist_pool_internal_test.go`, `rx/bugfix_keyedlist_pool_stress_test.go`):** a test that fails on the old code without the race detector (all four readers observed a recycled row: "observed {ID: N:0}, want {ID:a N:7}") plus a readers-vs-churn stress test. `KeyedList` benchmark allocs/op are identical before and after (owner's run: SingleUpdate 1, insert_remove_append 1, insert_remove_middle 1, move 0, move_with_index_watcher 2), ns/op within noise, and the 01-counter size delta is 0.
- **Timer-goroutine test races (`rx/async_test.go`, `rx/cover_async_test.go`, `rx/cover_edges_test.go`, `rx/unit_rx_async_timers_test.go`, `h/unit_h_elements_group_test.go`, `h/unit_h_events_native_test.go`, `testkit/conformance/solid_reactivity_test.go`, `web/storage/idb/collection_test.go`):** 16 test sites shared plain variables between the test goroutine and callbacks the framework runs on timer goroutines (Debouncer, Throttler, `rx.After`, Shortcut debounce, `DebounceBind`, Resource/Action hooks); they are now atomics, mutex-guarded, or handed over channels. Found by an AST-scanner sweep over 23 packages (76 candidate sites reviewed).
- **Docs (`h/events.go`, `h/bind_modifiers.go`):** the doc comments on `h.Debounce` and `h.DebounceBind` now state that on native builds the delayed callback runs on a timer goroutine.
- **Honesty note:** the race detector is not available on the development machine (windows/arm64), so these fixes were made by reasoning from the CI race reports and are confirmed only when CI's ubuntu `-race` job runs.

## [1.4.9] - 2026-12-18

### Fixed
- **Why:** the CI "Wasm Purity and Examples" size gate failed on v1.4.4: `examples/01-counter/client` was 4,453,379 B raw / 1,224,548 B gzip against budgets of 4,404,019 B (4.20 MiB) / 1,216,348 B (1.16 MiB). The fixes in v1.3.1-v1.4.1 added about 91.5 KB to the minimal client (largest: v1.3.15 +23.7 KB, v1.3.1 +22.7 KB, v1.3.8 +21.4 KB, v1.3.4 +9.9 KB) and the v1.4.7 fast-mount work another +40.5 KB.
- **Result (CI flags `-tags production -trimpath -ldflags="-s -w"`, local Go 1.27.3):** 4,467,134 B at v1.4.8 -> 4,355,164 B raw (-111,970 B) and 1,201,185 B gzip by the gate's measure; headroom +48,855 B raw / +15,163 B gzip locally. Toolchain caveat: CI builds this gate with Go 1.25.0, which produced a binary 26,708 B larger than Go 1.27.3 for the same v1.4.4 commit (4,453,379 vs 4,426,671), so the expected CI figure is about 4,381,900 B raw, roughly 22 KB under budget; the gzip gap between toolchains was not measured.
- **Optional features and init hooks decoupled (`app/`, `internal/pagelife/`, `internal/errcode/`, `internal/wasmel/`, `router/`, `i18n/`, `flags/`, `web/observers/`, `web/interop/`, `h/`, `fwerr/`):** unused ones are now dropped by the linker (-77 KB). The router gains `router/route_ext.go` for the optional route features.
- **strconv removed from the client path (`app/hydrate_scan.go`):** one `strconv.ParseUint` call in the hydration text-unescape path linked `*strconv.NumError` and its quoting machinery into every client; replaced by a small numeric-character-reference parser (-26.5 KB raw, -7.8 KB gzip).
- **router path normalisation (`router/matcher.go`):** no longer links the `path` package (-4.6 KB), with a zero-allocation fast path kept for a single trailing slash (`router/bugfix_clean_path_test.go`).
- **rx (`rx/signal.go`, `rx/runtime.go`):** the edge allocator `compNode.allocDep` is kept out of line so generic Signal shapes share it (-4.3 KB).
- **Verification:** the two hand-written replacements were differentially fuzzed against the standard library: `cleanAbsPath` vs `path.Clean` on slash-rooted input (19.6 M executions, no difference) and `parseEntityCodePoint` vs `strconv.ParseUint(s, base, 32)` under the caller's 1..0x10FFFF acceptance (4.3 M executions, no difference). `internal/errcode/unit_security_test.go` now counts unique catalog codes without the removed `byCode` map.
- **Not changed:** the v1.4.7 fast-mount code is untouched. Remaining known always-linked weight: about 40 KB of time formatting kept alive by `context.Context` plus the runtime Stringer check (pre-existing), and about 6 KB of unicode tables via `strings.ToLower` in `sanitize.URL`, left alone because an ASCII-only fold would change sanitiser semantics.

## [1.4.8] - 2026-12-18

### Fixed
- **web/intl fix (`web/intl/intl_wasm.go`):** on js/wasm, `FormatRelativeTime` with a unit `Intl.RelativeTimeFormat` does not accept (for example `century`) panicked with a raw JavaScript `RangeError`; the unit is now validated against the Intl unit list and anything else uses the same pure-Go fallback the native build returns. `FormatNumber` (invalid locale, style or currency), `FormatDateTime` (invalid locale, hourCycle or timeZone) and `PluralRule` (invalid locale) had the same raw-exception panic and now recover and fall back to the native result.
- **Shared fallbacks (`web/intl/intl_fallback.go`, `web/intl/intl_native.go`):** the pure-Go fallbacks moved from `intl_native.go` to the portable `intl_fallback.go` so both builds share them. Cost: apps that import `web/intl` carry the fallback tables in their `.wasm`; apps that do not import it are unaffected.
- **Tests:** new `TestUnitInvalidIntlInputsNeverPanic` (14 cases, same expectations on native and js/wasm, `web/intl/unit_invalid_intl_test.go`, `web/intl/unit_wasm_intl_test.go`); `web/intl/cover_intl_test.go` no longer hard-codes strings from the JS engine's ICU/CLDR data (they differed between Node 22 in CI and newer Node) and on js/wasm compares against a direct `Intl` call and asserts engine-independent properties; `virtual/cover_virtual_test.go` `observeTarget_nil_safety` now expects nil on js/wasm for an unmounted `ElRef` (documented behaviour) and the ref itself on native.
- **Why:** these two packages failed the CI "Wasm Unit Tests" job on v1.4.4.

## [1.4.7] - 2026-12-18

### Fixed
- **Performance (`app/dom_fast_wasm.go`, `app/dom_attrs_wasm.go`):** serialized HTML of side-effect-free `SafeTag` elements up to 1 KiB is cached across rows; a sole-child `h.For` is rendered inline into the parent's template HTML under one group owner with rollback to the eager path; row owners are disposed as one group on bulk clear; bridge watchers get a direct `domBridge` pointer; a dynamic class is applied on top of a static base class; short tags and `data-*` attributes skip per-tag work.
- **Security fixes kept intact in the merge:** static attribute values still go through `sanitizeAttrValue` by attribute kind (URL, srcset, SVG animation values; empty srcset omitted); blocked `on*`/`srcdoc` attributes and raw `style` are still dropped on the dynamic path.
- **Semantic bugs caught in the merge:** the short-tag shortcut skipped the 3-letter raw-text tag `xmp` (bound lowered to len<3, including the short `SafeTag` child shortcut in `serializeElement`); the `data-*` fast branch skipped duplicate-attribute shadowing (`attrShadowed` is now checked, so the last duplicate wins like SSR); and inline sole-`For` owners leaked when the `innerHTML` attempt aborted (`mountElementFast` now calls `disposeInlineForOwners` before falling back to `createElement`).
- **Tests:** `app/dom_fast_merge_wasm_test.go` adds js/wasm subtests pinning all of the above, including the release security fixes on the fast mount paths.
- **Benchmarks (`bench/vs-react/`):** the owner's harness changes (precomputed-signal benchmark rows, batched `flushOps`) and re-recorded results (`results-compare.json`, `results-fw.json`, `results-react.json`, `results-vanilla.json`) are included verbatim. No numbers are claimed here beyond what those committed results files contain.
- **Known size regression:** the `01-counter` client grows by about 40 KB with this change (measured +40,481 B stripped, non-production flags), and the CI size gate (`scripts/ci wasm-examples`) is over budget; a separate follow-up brings it back under budget.

## [1.4.6] - 2026-12-18

### Fixed
- **fuzzhydrate (`tests/integration/fuzzhydrate/boot_replay_fuzz_test.go`):** removed two obsolete `ToLower` length guards, because the testkit fragment parser no longer panics on inputs whose lowercase form changes byte length; proven by new seeds with U+0130, U+212A and U+023A, a table test, and two 20 s fuzz runs with no panic.
- **lists (`tests/integration/lists/derived_test.go`):** the two `time.Sleep` calls are documented as advancing `testing/synctest` fake time.

## [1.4.5] - 2026-12-18

### Fixed
- **Core suites:** 25 core unit, allocation, fuzz and integration test suites brought onto the release line (rx, h, css, sanitize, app SSR/server/runtime/wasm, wasm parity, alloc guards, SSR/hydration fuzz, render modes, router, i18n/head, lists, rpc+SSR), including `tests/integration/*` and 95 runnable godoc examples.
- **Bug markers:** 78 of the 89 BUG markers these suites carried are un-skipped and passing because the fixes landed in v1.3.1-v1.4.3; the remaining 11 stay skipped and are tagged with their tracking issue (`BUG(#9)` x1, `BUG(#13)` x2, `BUG(#14)` x8).
- **sanitize tests:** forbidden-container expectations rewritten as a table matching browser raw-text parsing.
- **Docs and test robustness:** `docs/error-codes.md` `FW-TW-INVALID-TOKEN` row moved to its sorted position; the scale-demo GC timing test retries so coarse clocks do not read 0 ms.
- **Changelog cleanup:** removed the `Unreleased` blocks from CHANGELOG.md and notes/DEVLOG.md; the `rx.Transition` semantics note is folded into the v1.3.2 entries. The DEVLOG skeleton items for the islands module path fix and line-ending pinning describe branches (`fix/islands-module-path`, `chore/gitattributes-lf`) that are not on this release line and were dropped.

## [1.4.4] - 2026-12-18

### Fixed
- **Formatting (`examples/11-fullstack-crud-app/app_test.go`):** gofmt-only indentation fix of three `settleBubble(env.Flush)` lines carried in from cc/example-14.

## [1.4.3] - 2026-12-18

### Fixed
- **Coverage suites:** new `cover_*_test.go` and security/failure-path tests raising coverage for rx, css, css/tw, app, testkit, rpc (88.7%), virtual, flags, auth, validate and six web packages, reconciled with the earlier fix internals and with helpers prefixed `cover`.
- **rpc (`rpc/live_query.go`, `rpc/form_server.go`, `rpc/upload.go`, `rpc/query_mutation.go`, `rpc/resilience.go`):** fixed live query cache ordering, upload filename sanitization, `Accept` `q=0` handling and duration overflow clamping.
- **web/push, web/workers (`web/push/sender_native.go`, `web/workers/workers.go`):** guard `Retry-After` and record-size integer bounds; normalize script URLs before scheme validation.
- **web/realtime, web/pwa, web/storage/idb/sync:** `BackoffDelay` and frame-decoder overflow guards and URL check normalization, presence tombstones/epochs and a FIFO trampoline in `BroadcastBus`, serialized `MutationQueue` persistence with a bounded decoder, and `SyncNow` protection of pushed deletes plus HLC tombstones in `SyncedList`.
- **Test hygiene:** the auto-handoff tests added in v1.3.8 are retained unchanged.

## [1.4.2] - 2026-12-18

### Fixed
- **Examples (`examples/01..14`, `examples/smoke.mjs`):** examples 01-13 serve built Wasm assets with a CDP smoke test, example 06 refetches its feed, and `examples/smoke.mjs` rejects error/fallback outputs; new example 14 (islands, Auto mode, DerivedList) wires the Wasm loader, Auto bridge and a real Auto handler, mounts its cart island from the `WithOnMount` hook, and no longer needs workarounds.
- **Tests:** examples 08, 11 and 12 settle async work and notepad autosave on `testing/synctest` fake time instead of wall-clock polling.
- **Docs:** corrected feature descriptions to match the implementation (docs/honest-feature-scope: `rx.Transition` semantics, `h.Static` is not Qwik-style resumability, hot-patch scope), backfilled DEVLOG entries for v1.0.0 through v1.3.0, and covered examples 01-14 in the examples README.

## [1.4.1] - 2026-12-18

### Fixed
- **Hydrated dynamic attributes (`app/hydrate_wasm.go`, `app/dom_attrs_wasm.go`, `app/dom_fast_wasm.go`):** style, srcset, SVG animation and duplicate-attribute rules are now enforced on hydrated dynamic attributes; client SVG animation sanitising matches SSR byte for byte (an unsafe value becomes `about:blank` and the attribute is kept) and drop-before-shadow duplicate-name edge cases match SSR.
- **testkit (`testkit/dom.go`, `testkit/hydrate.go`):** the harness mount and hydrate paths apply the SSR attribute rules.
- **Tests:** `anim/bugfix_presence_style_test.go` (Presence wrapper `display:contents` through SSR), `app/bugfix_attrparity2_*_test.go`, `app/bugfix_hydrateattr_wasm_test.go`, `testkit/bugfix_hydrateattr_test.go`.

## [1.4.0] - 2026-12-18

### Fixed
- **Added `app.WithBootCodec(rx.Codec)` (`app/app.go`, `app/app_wasm.go`):** opt-in codec the client uses to decode route-loader results serialised into `__fw_boot`, so `router.Loaded` loaders are not re-run on hydration; a payload that fails to decode falls back to running the loader; no-op on the server.
- **Added `(*App).BindI18n(ctx, bootLocale)` (`app/app.go`):** binds the `WithI18n` locale and message bundle to a context exactly as the client does on mount; used by `testkit/hydrate.go`.
- **API snapshot and changelog:** `docs/api-v1-snapshot.json` lists both symbols; `docs/api-changelog.json` records them under 1.4.0.
- **Tests:** `app/bugfix_hydrateboot_wasm_test.go`, `testkit/bugfix_hydrateboot_test.go`.

## [1.3.16] - 2026-12-18

### Fixed
- **testkit hydration parity (`testkit/hydrate.go`, `testkit/dom.go`, `testkit/env.go`):** the harness now matches the real client: boot codec, boot locale, keyed `For` reconciliation that keeps unchanged rows, duplicate keys, RawHTML cursor and case-insensitive fragment parsing; ErrorBoundary and control-flow subtrees commit atomically; `AssertNoLeaks` guards a nil `*Env` and triggers the goroutineleak GC.
- **router (`router/matcher.go`, `router/history_wasm.go`, `router/autosave_guard_wasm.go`):** `normalizePath` is idempotent on repeated trailing `/index.html`, `.` and `..` literal segments are rejected in `parsePattern`, headless forward history is truncated on push after back, and `defaultDirtyConfirm` checks `window.confirm` before `globalThis.confirm`.
- **rpc (`rpc/server_native.go`):** nil or zero-value `StreamWriter` and SSE sessions return `RPCInternal`, and `rpcPanicError` no longer unwraps a panicked `StatusError`.
- **a11y, virtual, parallel, auth:** `Slider.clamp` guards NaN/Inf, Stepper initial active index is -1 when all steps are disabled (`a11y/widgets_extra.go`), `computeTotalPages` avoids signed overflow (`virtual/table_kit.go`), `decodeValue` rejects trailing bytes after `wireTagUnit` (`parallel/parallel.go`), `CookieCodec.Decode` rejects non-base64url bytes (`auth/session_native.go`).
- **Docs:** `docs/error-codes.md` rows sorted (FW-ROUTER-* before FW-RPC-*).

## [1.3.15] - 2026-12-18

### Fixed
- **Client DOM attributes (`app/dom_attrs_wasm.go`, `app/dom_fast_wasm.go`):** srcset and SMIL animation values are sanitised and duplicate attributes de-duplicated on the client mount path.
- **Trusted Types (`app/trusted_types_wasm.go`, `app/boost.go`, `cmd/fw/internal/builder/builder.go`):** a Trusted Types `innerHTML` throw is recovered with the DOM fallback, and Go, `BoostScript` and the loader share one `window.__FW_TT__` policy slot.
- **Hot swap and events (`app/hotswap_wasm.go`, `app/events_wasm.go`):** fixed hot-swap teardown running twice and disposed-owner event ordering.
- **Tests:** `app/bugfix_appdom_wasm_test.go`.

## [1.3.14] - 2026-12-18

### Fixed
- **SSR resource boot replay (`app/ssr.go`, `app/stream.go`, `rx/boot_record_native.go`, `rx/boot_record_wasm.go`, `rx/async.go`, `rx/runtime.go`, `internal/rxinternal/rxinternal.go`):** keyed resources resolved during SSR are recorded per request and emitted in `__fw_boot` and as `data-fw-res` for streamed chunks; recording is a no-op on the client (`app/bugfix_bootres_test.go`).
- **Deterministic tests (`rx/solid_primitives_test.go`, `rx/transition_test.go`):** transition and microtask batching tests made deterministic.

## [1.3.13] - 2026-12-18

### Fixed
- **SSR attribute hardening (`app/ssr.go`):** case-insensitive attribute de-duplication, the raw `style` attribute is dropped, SVG animation values are sanitised, and nested `script`/`style` inside raw-text elements are not rendered (`app/bugfix_ssr2_attrs_test.go`).

## [1.3.12] - 2026-12-18

### Fixed
- **False FW-RX-CYCLE (`rx/runtime.go`, `rx/signal.go`):** the flush-cycle limit no longer counts re-queues caused by other goroutines, so concurrent writers no longer trigger a false `FW-RX-CYCLE` panic; real cycles still panic (`rx/bugfix_rx3_cycle_test.go`).
- **Tests (`rx/bugfix_rx3_regress_test.go`):** regressions for ActionQueue uncomparable errors and nested Batch panic.

## [1.3.11] - 2026-12-18

### Fixed
- **Font src (`css/validate.go`):** reject empty quoted `local()`, `format()` and `tech()` arguments in font `src` values (`css/bugfix_fontsrc_test.go`).
- **BindProp escaping proofs (`css/bugfix_security3_test.go`, `app/bugfix_security3_cssvar_test.go`):** tests proving hostile `css.BindProp` values are escaped exactly once on every consumer path in `<style>` output.
- **Formatting (`css/tw/parser.go`):** gofmt-only fix of string concatenation spacing.

## [1.3.10] - 2026-12-18

### Fixed
- **Deferred blocks (`h/defer_wasm.go`):** deferred blocks now mount when `IntersectionObserver` or the idle scheduler throws, and the defer helpers return a non-nil cleanup after JS throw recovery.
- **Controls and attributes (`h/control.go`, `h/attrs.go`, `h/group.go`, `h/image.go`):** fixed `ForSlice` locking/atomicity, shortcut plus-key parsing, SVG animation values and image format validation.
- **Tests:** `h/bugfix_control_attrs_events_test.go`, `h/bugfix_internal_test.go`, `h/bugfix_defer_wasm_test.go`, `h/bugfix_h2_defer_fallback_wasm_test.go`.

## [1.3.9] - 2026-12-18

### Fixed
- **css BindProp and selectors (`css/validate.go`, `css/style.go`, `css/global.go`):** `BindProp` values are validated once (fixing the double-validation panic); `Sink.AddVarRule` scopeID, `AttrSel` brackets and selector/query syntax are validated.
- **validate patterns (`validate/pattern.go`):** pattern size is bounded by a compile budget and depth limit.
- **tw.Parse (`css/tw/parser.go`, `internal/errcode/errcode.go`, `docs/error-codes.md`):** parse errors are now coded; added `FW-TW-INVALID-TOKEN` to the error-code catalog.
- **sanitize (`sanitize/sanitize.go`):** prevent srcset data-scheme splitting, unquoted-attribute slash truncation, and the raw-text self-closing bypass.
- **Tests:** `css/bugfix_security2_test.go`, `css/bugfix_selector_test.go`, `css/tw/bugfix_security2_test.go`, `sanitize/bugfix_security_test.go`, `validate/bugfix_security2_test.go` and fuzz tests.

## [1.3.8] - 2026-12-18

### Fixed
- **Auto hand-off and islands (`app/app_wasm.go`, `app/island_wasm.go`, `app/island_native.go`, `app/hydrate_wasm.go`, `app/hydrate_scan.go`, `app/render_mode.go`, `testkit/hydrate.go`):** wired the `__FW_WASM_READY__` hand-off and static/island hydration boundaries, emit `data-fw-static` when Render resolves an unknown mode to static, prefer the loaded asset hash for the skew check, and emit island diagnostics.
- **Hot swap (`app/hotswap_wasm.go`, `cmd/fw/internal/builder/builder.go`):** defer `__FW_HOTSWAP__` until ready and guard pre-ready forms.
- **Trusted Types and islands:** share one Trusted Types cache slot, make `DiscoverIslands` skip raw-text bodies, and document that `Mount`/`MountIslands` block.
- **Tests:** `app/autohandoff_native_test.go`, `app/autohandoff_wasm_test.go`, `app/bugfix_autohandoff2_native_test.go`, `cmd/fw/internal/builder/loader_preready_test.go`, `testkit/autohandoff_hydrate_test.go`.

## [1.3.7] - 2026-12-18

### Fixed
- **Cross-origin isolation (`app/server_native.go`, `app/security.go`):** COEP/CORP headers on asset responses so Web Workers start under cross-origin isolation.
- **Error and cache handling (`app/server_native.go`, `app/response_guard_native.go`, `app/ssr_cache_native.go`):** SSR/stream errors now return status 500, and responses carry a single most-restrictive `Cache-Control`.
- **CSR shell:** flags and i18n are now included in the CSR shell.
- **HTTP hardening (`app/http_transport_native.go`, `app/maintenance_native.go`, `app/traffic_native.go`):** hardened HTTP negotiation, conditional requests, caches and payload decoding.
- **Tests:** `app/bugfix_server_test.go` and `app/bugfix_server2_test.go`.

## [1.3.6] - 2026-12-18

### Fixed
- **SSR (`app/ssr.go`, `app/stream.go`):** guarded nil SSR receivers, propagated the Pass 1 `chunkErr`, and avoided UTF-8 corruption when injecting persisted state.
- **Tests:** `app/bugfix_ssr_test.go`.

## [1.3.5] - 2026-12-18

### Fixed
- **Telemetry (`app/telemetry_scrub.go`, `app/telemetry_native.go`):** fixed telemetry scrubbing, ingest redaction and histVec defects.
- **Update prompt (`app/update_prompt.go`):** fixed reload delay overflow.
- **Tests:** `app/bugfix_runtime_test.go` and `app/bugfix_runtime_fuzz_test.go`.

## [1.3.4] - 2026-12-18

### Fixed
- **Strict-CSP style bindings (`app/dom_fast_wasm.go`, `app/app_wasm.go`, `app/ssr.go`, `anim/presence.go`):** the initial `css.Bind*` mount is routed through CSSOM instead of inline style attributes, and a false build-hash remount is avoided.
- **virtual (`virtual/virtual.go`):** fixed-height `offsetForIndex` returns 0 on an empty list.
- **Tests:** `app/csp_style_native_test.go`, `app/dom_fast_csp_wasm_test.go`, `anim/presence_csp_test.go`, `virtual/empty_list_test.go` and `tests/browser/csp-virtual-list.test.mjs`.

## [1.3.3] - 2026-12-18

### Fixed
- **DerivedList fixes (`rx/derived_list.go`):** preserve values on the DerivedList fallback rebuild and bound flush shifts; eliminate the FilterChange Wasm regression, speed up ClearFilter, and guard stale row handles.
- **Sorting (`rx/derived_sort.go`):** buffered index merge sort, pre-sized filter scratch, coalesced fallback flush, and an O(N+k log k) sorted flush merge with KeyedList row pooling.
- **Refactor:** split `rx/keyed_list.go` into core, `rx/keyed_list_rows.go`, `rx/keyed_list_bulk.go` and `rx/keyed_list_ops.go`.
- **Tests:** stall-guard benchmarks in `rx/derived_list_bench_test.go`, plus `rx/derived_list_merge_internal_test.go` and `rx/derived_list_regression_test.go`.

## [1.3.2] - 2026-12-18

### Fixed
- **Transition lost update (`rx/transition.go`):** `rx.Transition` callbacks are now queued in FIFO batch order without dropping updates.
- **Tests (`rx/transition_test.go`, `rx/transition_synctest_test.go`, `rx/transition_bench_test.go`):** converted the remaining sleep-based Transition tests to `testing/synctest` and added a Transition benchmark.
- **`rx.Transition` semantics (`rx/transition.go`):** in tagged `v1.3.0` a newer `rx.Transition` superseded and dropped earlier queued callbacks. Now every queued `rx.Transition` callback runs, in order, inside one `rx.Batch` on the next tick; only `rx.TransitionCancellable` supersedes earlier calls (via its `stale()` function). Transitions are still not time-sliced: offload CPU-heavy work to `parallel` or chunk it with `web/scheduler`.

## [1.3.1] - 2026-12-18

### Fixed
- **Signal lost-wakeup race (`rx/signal.go`, `rx/runtime.go`, `rx/selector.go`):** eliminated the lost-wakeup race where a concurrent `Set` during a tracked `Signal.Get` subscription could be missed; covered by `rx/lost_wakeup_test.go` and the formal model test `formal/rxmodel/concurrent_subscribe_test.go`.
- **Memo, action, batch, controller and lens defects (`rx/signal.go`, `rx/runtime.go`, `rx/async.go`, `rx/async_memo.go`, `rx/autosave.go`, `rx/command_history.go`, `rx/controller.go`, `rx/history.go`, `rx/reconcile.go`, `rx/store.go`, `rx/timers.go`, `rx/lock_native.go`, `rx/lock_wasm.go`):** fixed memo panic/depth/cutoff/owner-context handling, action error and lock handling, batch, controller and lens defects; regression tests in `rx/defects_regression_test.go`.

## [1.3.0] - 2026-12-18

### Security
- **Legacy Lockout Saturation Hardening (`SEC-13`):** Routed legacy 1-arg `auth.AccountLockout.Check` / `RecordFailure` through a dedicated `"__no_ip__"` saturation throttle bucket under `LockoutFallbackIP` (failing closed if `ipLimiter == nil`), eliminating the full-table fail-open bypass, and added `FW-VET-AUTH-LEGACY-LOCKOUT` in `fw vet`.
- **Private Symbol Isolation, Redaction & Supply Chain (`SEC-15`, `SEC-16`, `SEC-18`, `SEC-19`, `SEC-20`):** `fw export` and `DockerfileTemplate` strip/refuse `*.sym.json` and `*.wasm.map` from public web roots (`fw release` stores private symbols in `.fw/symbols/`); added zero-regex secret/URL redaction in `fwlog` and Wasm telemetry beacons; added `fw audit` 7-check security scorecard CLI; added `docs/SECURITY_SCORECARD.md` (10/10 executable test), `docs/THREAT_MODEL.md` (`'wasm-unsafe-eval'` CSP explanation), CI `govulncheck`, and `sbom.cdx.json` + `SHA256SUMS.txt` + SLSA provenance attestation in `release.yml`.
- **Structured Server Security Logging (`SEC-14`):** Added `rpc.WithLogger` and `auth.CookieConfig.Logger` / `LockoutConfig.Logger` emitting structured `slog` events for CSRF, payload-too-large, rate/load limits, 426 build skew, 500 panics, account lockouts, table saturation, and tampered/revoked cookies (with SHA-256 subject hashing).
- **Trusted Types, Explicit User-Scoped Caching, Pre-Cache Proxy & Server Boundaries:**
  - Added singleton `"fw"` Trusted Types policy across `app` Wasm template mounts and `LoaderJS`, plus opt-in `app.WithTrustedTypes()` CSP enforcement (`require-trusted-types-for 'script'; trusted-types fw`).
  - Added explicit, user-scoped-by-default `app.CacheComponent` (`app.WithCacheScope`, explicit `app.CachePublic()` opt-in, `app.RevalidateTag`, `app.CacheHole` PPR hole markers, and `//fw:cache` static SEC-5 auth scanner in `cmd/fw`), `app.WithProxy` single pre-cache network boundary (`ProxyNext`/`Redirect`/`Rewrite`/`Deny`), and `app.ISRRegistry` stale-while-revalidate static pages (bypassing authenticated `Cookie`/`Authorization` requests by default).
  - Added AES-256-GCM encrypted props for `h.ServerIsland` / `app.ServerIslandHandler`, static `//fw:server` Wasm import boundary enforcement (`FW-VET-SERVER-ONLY-IN-WASM`), and compile-time `fw vet` accessibility warnings (`FW-VET-A11Y-CLICK-NON-INTERACTIVE`, `FW-VET-A11Y-INPUT-LABEL`, `FW-VET-A11Y-ANCHOR-HREF`, `FW-VET-A11Y-IMG-ALT`).

### Performance
- **Zero-Barrier `rx.NewDerivedListWithState` & Zero-Alloc `rx.Reconcile`:** Replaced in-place struct sorting with reusable pointer-free `[]int` index sorting + double-buffered scratch rows (`BenchmarkDerivedList100kSortUnderGC`: `12.8 MB/op` -> `32 B/op`, `0% bulkBarrierPreWrite`, `76.5 ms/op`), added dynamic `Compare`/`SkipSort`, and added `rx.Reconcile`/`ReconcileEqual` (`0 B/op`, `0 allocs/op` on 1,000 unchanged/reordered rows).
- **Pointer-Free Columnar Store & IDB Deduplication:** Added Tier-2 `column/` Struct-of-Arrays store (`2.77x` less memory at 100k rows, `0.82 ms` / `0 allocs/op` filter+sort) and unified `idb.Collection[T]` over `idb.KeyedCollection[string, T]` (`-89.1 KiB` Wasm binary on 2-collection apps).
- **Lazy Push-Pull Proof, O(1) Static Hydration Skip & Linker DCE:** Verified `rx.Memo` O(1) lazy dirty propagation (`55.6 ns/op`, `0 B/op`, `0 allocs/op` at depth 64), added `h.Static` (`data-fw-static="1"`) so `hydrate_wasm.go` skips descending into static subtrees in O(1) (subtree hydration skip, not Qwik-style resumability), added lazy `rx.Persist` DOM decoding and zero-`init()` `internal/wasmel` delegation (trimming `-56.97 KiB` raw / `-14.21 KiB` gzip from minimal Wasm apps), added in-place hot-patching (`cmd/fw/internal/devserver/hot_patch.go`) for string literals in `h.T`/`h.Text`/`css.Token`/`css.Var`/`tw.Class` and `:root` CSS custom properties (any other Go change falls back to a Wasm rebuild), content-addressed `.fw/link-cache/`, and `fw release --dual-simd` with auto-detect `LoaderJS` + SRI preload links.

### Added
- **Scaling & Local-First Data (`DATA-1`..`DATA-8`, `PERF-21`):** Added `rx.KeyedList.ContentVersion(t)` (0 allocs/op) & `PeekAt(idx)`, `rx.NewDerivedList` / `NewDerivedListWithState`, `rx.NewCommandHistory` (default 1,000 entries, `WithMaxHistory(0)` unlimited, `Group`/`HasUndo`/`HasRedo`), `rx.MapRead` / `rx.MapGetter`, single-copy `idb.NewKeyedCollection[K, T]` with `ExistingList`, `PutMany` / `PutManyWithProgress`, `DeleteMany`, `Replace`, one-call `idbsync.NewSyncedList[K, T]` with cross-tab sync & `OnConflict`, worker-offloaded `parallel.DeriveList[K, T]`, `column.NewTable`, and `FW-VET-IDB-DESTRUCTIVE-MIGRATION`.
- **Queued Transitions, Async Graph, Lifecycle & Controllers (`rx`, `h`, `devtools`):**
  - Added `rx.Transition` / `TransitionCancellable` / `IsPending` (a newer transition supersedes an earlier queued one, while the callback runs synchronously in a single `rx.Batch` rather than time-sliced; offload CPU-heavy work to `parallel` or chunk with `web/scheduler`), `rx.Deferred` / `DeferredEqual`, `rx.Optimistic` / `OptimisticEqual`, `rx.UseResource` / `UseResourceTracked` (`ResourceSnapshot`), `rx.NewAsyncMemo` + `SuspenseBoundary`, `rx.BatchMicrotask` / `ScheduleMicrotask` / `FlushMicrotasks`, `rx.Persist` / `PersistBag` (end-of-HTML `__fw_persist__`), and Lit-style `rx.Controller` / `UseController` (`ClockController`, `AsyncTaskController`).
  - Added `h.Activity` / `ActivityLazy` / `ActivityVisible`, `h.Attach` / `AttachContext`, `h.OnUnmount`, `h.Key` / `KeySignal`, `h.Defer` (`DeferOnViewport`/`Immediate`/`Idle`/`Interaction`/`Hover`/`Timer`/`When`), `h.Loading` / `LoadingWithRefresh` / `h.Reveal`, `h.DisabledWhile`, `h.FormSubmit`, `h.Delegate` / `DelegateDocument` + `Event.Data`/`DataInt`, fluent `*h.ElRef` DOM helpers, `h.SrcLoc` / `h.Annotate` (`data-fw-src` under `-tags fwdev`, 0 prod bytes), and DevTools **Lifetimes** & Pinia-style named **Stores** timeline + time-travel tabs (`(*rx.Store).SetDebugName`).
- **Unified Forms, Typed Queries, Progressive Forms & Server Revalidation (`validate`, `h`, `rpc`):**
  - Added unified `validate.NewTypedForm[T]` + `RegisterField` + `h.BindField` + `h.FieldError`, `v-model` modifiers `h.BindValueWith`/`BindValueToWith`/`BindNumber` (`Trim`, `Lazy`, `DebounceBind`, `Lowercase`, `Uppercase`), `h.Text`/`FieldText`/`ForEach`/`Each`/`TextOf`/`IntOf`/`TextMap`/`Show`/`ShowSignal`, and `h.BindIntValue*`/`BindFloatValue*`/`BindCheckedFn`/`BindValueFn`.
  - Added `rpc.ProvideQueryCache`, `rpc.UseQuery`/`UseQueryStatic`, `rpc.UseMutation` (`WithInvalidates`, `WithOptimistic`), `rpc.UseLiveQuery`, client frame batching (`rpc.NewBatchTransport` / `WithBatching`), server-driven `rpc.Revalidate(ctx, tags...)` (`X-FW-Revalidate` auto-invalidation), progressive non-JS HTML `<form>` + hydrated RPC takeover (`rpc.DefineForm`/`HandleForm`/`UseForm`), client interceptors (`rpc.WithClientInterceptor`, `AuthHeaderInterceptor`), reflect-free `rpc.RecordWireCodec`, and `rpc.LazyQuery` / `LazyAction`.
- **Routing, Startup Modes, Assets, Content & Accessibility (`router`, `app`, `a11y`, `anim`, `virtual`, `i18n`, `head`, `content`):**
  - Added `router.OnActivate`/`OnDeactivate`, cross-route LRU `router.WithKeepAliveCache` (`KeepAliveInclude`/`Exclude`/`Max`), intercepting modal routes (`router.AsModalFrom`, `IsModal`, `DismissModal`), standard per-route slots (`router.WithLoadingSlot`/`WithErrorSlot`/`WithNotFoundSlot`/`TriggerNotFound`), `router.PrefetchOnViewport`, `router.WithAppShell`, and `router.LastNavTiming`/`NavHistory`.
  - Added Blazor-style `app.Render` (`ModeStaticServer`/`ModeInteractiveServer`/`ModeInteractiveWasm`/`ModeAuto` + `AutoBridgeScript` + `NewAutoServerHandler`), `app.ReconnectStore`, `app.Enhance` progressive island enhancement, `app.After` / `AfterRunner`, `app.BoostScript` / `BoostHandler` (htmx/Turbo partial swaps), `app.WithProvideFactory`, collision-safe `app.ExposeNamespace`, `app.StrictModeProbe` / `StrictModeWrap`, and `testkit.NewUser` + auto-waiting `FindByRole`/`FindByText`/`FindByTestID`.
  - Added `a11y.ComputeOverlayPosition` / `PositionOverlay`, `Dialog.Panel`, `PanelAttrs`, `MenuButton`, `Select`, 6 new headless WAI-ARIA widgets (`Slider`, `ProgressBar`, `Drawer`, `Stepper`, `ChipList`, `TreeView`), ref-counted nested-modal `inert` + scroll-lock, `a11y.VisuallyHidden` / `FocusFirst`, full RTL + BCP-47 script subtags & WCAG 3.1.1 `<html lang dir>` sync (`i18n.SyncDocumentLang`), ICU `Select`/`Ordinal`, and locale-aware native SSR `web/intl`.
  - Added `anim.Fade`/`Slide`/`Scale`/`Collapse` presets + `anim.If`/`IfInOut`, `virtual.List` variable row heights (`ItemHeightFn`), unified `Height`, `ScrollController`, `TableSort`/`ColumnDef`/`Paginator`/`Controls`, `css.GridColsTracks`/`GridRowsTracks` typed grid tracks, `h.Image` responsive zero-CLS images, `h.DefineFont`, `head.PreloadResource`/`PreloadModule`/`PrefetchDNS`/`Preconnect`, `head.SitemapHandler`/`RobotsTxtHandler`/`OGImageHandler`, zero-dep `content/` Markdown/JSON/`LiveCollection`, `web/interop.DefineCustomElement`, `web/observers.MatchMedia`/`Breakpoints`/`Idle`/`ElementSize`, and `web/device.ObserveOrientation`/`ObserveMotion`.
- **Production Operations, Telemetry & Rolling Deploys (`OPS-1`..`8`, `REL-11`/`15`, `OBS-1`..`11`):**
  - Open-tab version-skew handling (`X-FW-Build` / `X-FW-Reload-Max` / HTTP 426 → `rpc.OnBuildUpdate` + strict-CSP `app.EnableUpdatePrompt` save/reload/restore + live rolling-deploy test).
  - Zero-dep `app.WithTelemetry` (Prometheus `/_fw/metrics`, async OTLP/HTTP JSON traces, `/_fw/telemetry` Web Vitals/crash/log ingest, dead-code-eliminated in apps that don't opt in), server-side auto-symbolication (`app.WithSymbolMap` / `WithSymbolMapFile`), end-to-end `X-FW-Request-ID` / `X-FW-Correlation-ID` correlation, and `app.WithMaintenanceMode` (full or read-only `503` + `Retry-After`).
  - Public zero-`fmt`/zero-`reflect` `fwerr` package (`CodeOf`, `Is`, `Register`, `Lookup`, `AllEntries`, Elm-style `Explain`/`ExplainSnippet`), `app.CodeOf` / `IsCode`, enriched `app.PanicError`, 48 cataloged `FW-*` codes with `ModeBehavior`, opt-in client `slog.Handler` (`fwlog`), `app.WatchMemoryPressure`, `ErrorBoundary` clean partial-subtree teardown, and `LoaderJS()` coded `FW-RUNTIME-EXIT` crash screen + 10-action non-PII ring buffer.
  - Hardened non-root Dockerfile (`USER 65534:65534`, `HEALTHCHECK`) and `fw deploy --target fly|cloudflare|github-pages|k8s|systemd`.
- **Agent-First MCP, CLI, Generators & Soak/Leak Testing (`AG-1`..`7`, `DX-3`..`9`, `TST-10`..`13`, `PERF-18`/`19`, `REL-13`/`16`):**
  - Live MCP tools `fw_inspect`, `fw_snapshot`, `fw_why`, `fw_drive`, `fw_profile`, `fw_api`, `fw_claims`, `fw_changelog`, `fw_budget_check`, `fw_skills_list`, `fw_skill_read`, plus 5 adoption skills in `skills/*/SKILL.md`, `docs/api-changelog.json`, and `devtools.ScaleProfile`.
  - CLI additions: `fw new crud --table <name>`, `fw add <recipe>`, `fw gen-routes` (compile-time type-checked route constructors), `fw extract-i18n` (XLIFF 1.2 / JSON), `fw update --to v1.3.0`, `fw build --islands` (`//fw:island` code-stripping), `fw build --element <tag>` (standalone Custom Element `.js`/`.d.ts`), `fw export --ppr` (`StreamPPR`), `fw dev --prod-parity` (production-parity tags & CSS check), `//fw:lazy` chunk scanner/manifest/loader (`cmd/fw/internal/builder` experimental builder-library code, not wired into `fw build`), `//fw:js`/`//fw:css` colocated SRI assets, pure-Go build-time image resizer, Elm-style `diag.FormatElm`, `scripts/ci apidiff --enforce-tier1`, `fw test --browser`, `fw test --soak` / `fw soak`, `fw vet --perf`, and opt-in Go 1.27+ `-tags fwexp` / `--experimental` APIs.
- **Positioning, Governance & Migration Docs (`ECO-8`/`9`/`11`, `DOC-10`..`13`, `PERF-11`):** Added `docs/AVERAGE_APP.md`, `docs/WHEN_TO_USE.md`, `docs/EXPERIMENTAL_GO_APIS.md`, `GOVERNANCE.md`, `docs/MIGRATING_FROM_GOWEBCOMPONENTS.md`, `bench/agent-eval/SCORECARD.md`, anchored trigger/fix examples in `docs/error-codes.md`, Wasm non-shrinking memory docs in `docs/13-performance-and-scaling-playbook.md`, and expanded server sizing/rollback/operations runbooks in `docs/17-deployment-guide.md`.

---

## [1.2.1] - 2026-12-18

### Fixed
- **Production Event-Loop Deadlock Guard (`PLT-17` — High):** Added always-on `internal/jsutil` event-dispatch tracking wired into `app/events_wasm.go` and guarded every Promise/async wait across all 12 `web/*` Wasm adapters (`device`, `fs_picker`, `idb`, `storage`, `quota`, `push`, `media`, `locks`, `crypto`, `cache`, `pwa`, `scheduler`, `interop`) so synchronous calls inside DOM event handlers (including Android `ShowNotification` SW fallback in `-tags production` builds) return an actionable Go error immediately instead of deadlocking the Go Wasm runtime. Expanded `fw vet` (`FW-VET-BLOCKING-HANDLER`) to flag all promise-backed `web/*` and `parallel` calls inside event handlers.
- **Account Lockout Full-Table DoS Prevention (`SEC-12`):** Added configurable `LockoutFullTablePolicy` (`LockoutFallbackIP` default, `LockoutFailOpen`, `LockoutFailClosed`) and IP/request-aware `CheckIP`/`RecordFailureIP`/`CheckRequest`/`RecordFailureRequest` (with IPv6 `/64` grouping) in Tier-2 `auth.AccountLockout`, preventing 10,000-entry floods from locking out untried users while keeping actively locked accounts unevictable (`SEC-6`).
- **Security & Fuzz CI Hardening (`SEC-1`):** Added deterministic W3C WebAuthn Level 2 / FIDO2 and RFC 8152 COSE ES256/RS256 test vectors to `auth/webauthn_test.go`, fixed the quoted-attribute false positive in `sanitize/sanitize_fuzz_test.go`, boosted `./router` AST mutation coverage to `100.0%`, and updated `govulncheck` CI to `go-version: "stable"`.
- **Wasm Binary Size & Hydration (`PERF-8`, `PERF-19`, `PERF-12`, `PERF-20`):** Decoupled `a11y`, `i18n`, and `flags` from minimal apps via unexported hooks and deduplicated `app/hydrate_wasm.go` / `app/hydrate_scan.go` — trimming `examples/01-counter` by `-150 KiB` raw / `-40 KiB` gzip (`4.05 MiB` raw / `1.12 MiB` gzip; hard CI ceiling tightened to `4.20 MiB / 1.16 MiB`), reducing 1,000-row SSR hydration to `96.7 ms` p50 (`7.07x` faster than v1.1), adding Wasm `runtime.ReadMemStats` GC pause telemetry to `bench/e2e/soak.mjs`, and documenting `fw release` Brotli `.wasm.br` + `wasm-opt -Oz` defaults.
- **3-Run Benchmark Spread & `axe-core` E2E (`PERF-18`, `REL-1`, `A11Y-8`):** Wired 3-run median + spread reporting (`bench/vs-react/multi-run.mjs --runs=3`) and spread-adjusted gating into `.github/workflows/bench-vs-react.yml` and `scripts/ci bench-gate`, hardened Chromium DevTools startup in `bench/vs-react/run.mjs`, and integrated `axe-core@4.14.1` across all 5 E2E routes in Chromium, Firefox, and WebKit (`0` WCAG 2.1 A/AA violations, `0` CSP violations).
  - **Official 3-Run Linux x86_64 `-tags production` Benchmark (`b40a574`, `23/23` DOM parity, `0` sanity warnings, `4,458,333` B):** **`2.39x`** overall GeoMean vs. fair `React.memo` React 19.2.4 (`21/23` faster-or-tied, `14/23 >= 2x`), **`3.37x`** updates GeoMean (`16/16` faster), **`1.49x`** Mount Subset vs. Vanilla JS (`3`-run spread `1.478..1.537`, `IQR 0.029`, `relSpread 3.89%`) and **`1.09x`** faster than React 19.2.4 on mount.
- **Formal Model, Tier-2 Polish & Docs (`TST-3`, `API-10`, `API-11`, `DOC-3`, `DOC-9`, `REL-2`, `PLT-16`):** Added `formal/rxmodel/RxAsync.tla` + `RxAsync.cfg` + `rxasync_test.go` (95,990 exhaustive BFS states + 2,600+ `testing/synctest` differential traces for `rx.Resource` and `rx.Action`), renamed Tier-2 `web/storage/idb/sync` package declaration to `package idbsync` (import path unchanged), deprecated `app.OnBeforeUnload` pointing to `web/observers.OnBeforeUnload`/`OnPageHide` (`0` Tier-1 API additions), added runnable `web/push` & `web/vitals` godoc examples, synced `site/bench_data.go`/`llms.txt`/`docs/CLAIMS_LEDGER.md`/`spec.md`, and added automated `llms.txt` vs `VERSION` sync checking to `scripts/ci hygiene`.

---

## [1.2.0] - 2026-12-18

### Security
- **RPC Server Cache Isolation (`SEC-5` — Critical):** `rpc.ServerCache` now bypasses caching by default whenever an incoming request carries `Cookie` or `Authorization` headers, preventing cross-user data leakage unless an explicit user-scoped `KeyFunc` and `AllowAuthenticated: true` are configured.
- **Account Lockout Anti-Flooding (`SEC-6` — High):** Partitioned `auth.AccountLockout` tracking so actively locked entries are never evicted when the table fills; when saturated with active locks, the table fails closed instead of unlocking targeted accounts.
- **Per-Hit CSP Nonce Rotation in SSR Caches (`SEC-7`):** `app.RouteCache` and `app.MicroCache` now store random internal sentinel placeholders and substitute cryptographically fresh per-request CSP nonces into both `Content-Security-Policy` headers and cached HTML bodies on every cache hit.
- **AES-256-GCM Encrypted & Revocable Cookie Sessions (`SEC-8`):** Upgraded `auth.CookieCodec` to authenticated AES-256-GCM encryption (`v2.` wire format, `.Strict()` base64 decoding rejecting trailing-bit malleability) and added `WithSessionStore`, `Revoke`, and `Logout` so stolen cookies are invalidated immediately.
- **Pure-Go Server-Side WebAuthn Level 2 Verification (`SEC-9`):** Added bounds-checked CBOR/COSE parsing, `ParseAuthenticatorData`, `VerifyRegistration` (ES256 P-256 & RS256 RSA), and `VerifyAssertion` (signature, `rpIdHash`, UP/UV flags, and `signCount` rollback clone detection) in `auth/`.
- **Unified Rate Limiter with IPv6 `/64` Grouping & Trusted Proxies (`SEC-10`):** Shared `internal/ratelimit` across `app.HTTPRateLimiter` and `rpc.RateLimiter`, normalizing IPv6 keys to `/64` prefixes by default and adding `TrustedProxyKeyFunc(trustedCIDRs...)` with right-to-left `X-Forwarded-For` parsing.
- **Upload Content Sniffing & Filename Sanitization (`SEC-11`):** `rpc` uploads now sniff payload bytes via `http.DetectContentType` against `AllowedContentTypes` and sanitize filenames via `rpc.SanitizeFilename`.
- **Automated Differential mXSS CI (`SEC-2`):** Wired `node bench/e2e/mxss-diff.mjs` (101-payload Chromium DOM parser differential check) into `.github/workflows/security-and-fuzz.yml`.

### Performance
- **Mount / First-Paint Gate Met (`PERF-1` / `REL-1`):** Added reusable `htmlBuf` pooling, contiguous slab-allocated reactive watchers (`bridgeTextWatcher`/`Int`/`Class`/`Attr`), concrete `view.Node` fast paths, and zero-boxing `reconcileFor` batch appends in `app/dom_fast_wasm.go` & `rx/keyed_list.go`.
  - **Official Linux x86_64 `-tags production` Benchmark (`d28d50d`, `23/23` DOM parity, `0` sanity warnings):**
    - **Mount / First-Paint Subset (7 scenarios):** **`1.383x` GeoMean vs. Vanilla JS** (`6/7` scenarios within `1.50x`, meeting the `<= 1.50x` gate — down from `3.999x` in `v1.0.0` and `1.656x` in `v1.1.0`) and **`1.02x` faster than React 19.2.4** (`5/7` faster-or-tied).
    - **Overall (23 scenarios):** **`2.20x` GeoMean vs. fair `React.memo` React 19.2.4** (`21/23` faster-or-tied, `12/23 >= 2x`) · **`1.38x` GeoMean vs. Vanilla JS**.
    - **Updates & Keyed Mutations (16 scenarios):** **`3.24x` GeoMean vs. React 19.2.4** (`16/16` faster; `krause-swap-rows` `12.97x`, `deep-update` `11.00x`, `enterprise-subtree-update` `6.00x` tying Vanilla at `0.1 ms`).
- **4.64x Faster SSR Hydration (`PERF-19`):** Added O(1) static subtree skipping (`isStaticSubtree`) and zero-crossing HTML-scanned batch `For` hydration (`tryHydrateForBatch`) in `app/hydrate_wasm.go` + `app/hydrate_scan.go`, cutting 1,000-row JS crossings from ~91,000 to ~38:
  - 100 SSR rows: `107.0 ms` -> **`40.3 ms`** (`2.66x` faster); 1,000 SSR rows: `684.0 ms` -> **`147.3 ms`** (`4.64x` faster); 4x-CPU/Slow-4G mobile hydration: `847.3 ms` -> **`272.3 ms`** (`3.11x` faster), preserving 100% DOM identity and `0.0000` CLS.
- **Wasm Binary Trimming & Hard `01-counter` Budget (`PERF-8`):** Removed `errors.As`/`reflectlite` from `app/hydrate_wasm.go`, replaced `strconv.ParseFloat` with ASCII parsers in `css`, gated hot-swap on `!production`, eliminated `sort`/`encoding/binary`/`reflect` from `web/storage/idb/sync`, `app`, `css`, and `router`, expanded `wasm-deps` to 41 packages, and added hard `01-counter` production size ceilings + top-10 package attribution in `scripts/ci wasm-examples`.
- **Multi-Run Stability & Cross-Browser Benchmarks (`PERF-13`, `PERF-18`):** Added `bench/vs-react/multi-run.mjs` (median/IQR/spread wrapper) and `.github/workflows/bench-cross-browser.yml` (weekly Chromium/Firefox/WebKit benchmarks).

### Added
- **Right-Click, Full Mouse & 99 Typed DOM Event Helpers (`h`, `testkit`, `app`):** Added `h.RightClick`/`OnRightClick` (auto-preventing native menu unless `AllowDefault()`), `OnMiddleClick`/`OnAuxClick`, `DblClick`/`OnDblClick`, `OnContextMenu`, all mouse/pointer/wheel/focus/composition/form/drag/clipboard/touch/transition/animation/popover/resource events, all 18 HTML Media events, full `MouseEvent` coordinates & W3C button predicates, non-bubbling `focus`/`blur` vs `focusin`/`focusout` separation, and headless `testkit` mouse/right-click helpers.
- **Browser Platform Packages (`PLT-7`, `PLT-9`..`PLT-16`):**
  - `web/media`: `GetUserMedia`, `MediaRecorder` (`StopAndCollect`), and `SetMediaSession` with `rx.Owner` auto-stop cleanup.
  - `web/push`: Browser `PushManager` client + pure-Go RFC 8291 (`aes128gcm`) & RFC 8292 (VAPID) server push sender; `web/pwa` `ServiceWorkerJS` `push`/`notificationclick`/`sync`/`periodicsync` handlers, `Manifest` `ShareTarget`/`FileHandlers`/`ProtocolHandlers`, `OnLaunchQueue`, and `MutationQueue` Background Sync.
  - `web/vitals`: Core Web Vitals (`LCP`, session-window `CLS`, 98th-pct `INP`, `FCP`, `TTFB`) via `PerformanceObserver`.
  - `web/scheduler`: Cooperative main-thread scheduling (`Yield`, `PostTask`, `RequestIdle`, `ForEachChunked`).
  - `web/locks`: FIFO shared/exclusive `navigator.locks` with native parity.
  - `web/intl`: `Compare`, `SortStrings`, `FormatList`, and `Segment` (`Intl.Collator`, `Intl.ListFormat`, `Intl.Segmenter`).
  - `web/device`: Android-safe SW-backed `ShowNotification` with strict `"granted"` check, rich `NotificationOptions` + `NotificationHandle`, `SetAppBadge`/`ClearAppBadge`, `WatchPosition`, `ReadClipboardImage`/`WriteClipboardImage`, and `PointerLock`.
  - `examples/13-js-widget-wrappers`: Maintained Strict-CSP SRI reference wrappers for Chart, CodeEditor, Map, and DataGrid (`PLT-2`).
- **Accessibility, Tooling & Governance (`A11Y-8`, `A11Y-10`, `CMP-13/14`, `DOC-3/8`, `DX-2`, `REL-14`, `SSR-3`, `TST-3`):**
  - `a11y.Menu` outside-click / outside-focus / window-blur dismissal (`A11Y-10`) and automated WCAG 2.1 A/AA E2E audit across Chromium/Firefox/WebKit (`12/12` checks, `A11Y-8`).
  - Pre-Wasm streaming swapper enabled by default when CSP nonces are configured (`SSR-3`, opt-out via `app.WithoutPreWasmStreamSwap()`).
  - Bare-string-child codemod in `fw fix` (`CMP-13`), runnable godoc `Example*` tests for `idb`, `idb/sync`, `realtime`, and `auth` (`DOC-3`), `RxInbox.tla` uniform sentinel record fix (`TST-3`), strict patch-release `--enforce-semver-patch` in `scripts/ci apidiff` (`REL-14`), `Deprecated:` markers on `rx.NewRuntime`/`Flush` (`STATE-10`), and full `v1.2.0` spec/docs reconciliation (`DOC-8`, `DX-2`, `STATE-12`, `CMP-14`, `API-10/11`).

---

## [1.1.0] - 2026-12-18

### Performance
- **General-Purpose Runtime & DOM Mount Optimizations (`rx`, `app`):** Added bounded `compNode` free-list recycling (`compSlabSize = 256`), O(1) monotonic FIFO fast-path in `compHeap`, fast-pathed `OwnerFromContext`, pointer-first struct packing to shrink GC scan prefixes, non-generic `notifySingleSub`, zero-alloc `(*keyedRowIndex)` snapshots, double-buffered reusable `domBridge` byte buffers, batched multi-row removals, and pure-filter LIS skipping.
- **Official Linux x86_64 `-tags production` Benchmark (`ec38bc7`, 23/23 DOM parity, 0 sanity warnings):**
  - **Overall vs. fair `React.memo` React 19.2.4:** **`2.31x`** GeoMean (`20/23` faster-or-tied, `13/23 >= 2x`), **`1.41x`** overall vs. Vanilla JS ceiling.
  - **Updates & Keyed Mutations (16 scenarios):** **`3.43x`** GeoMean vs. React 19.2.4 (`16/16` faster; `krause-swap-rows` `14.28x`, `deep-update` `9.00x`, `enterprise-subtree-update` `8.00x`, `core-filter` `4.20x`, `krause-clear-1k` `3.35x`).
  - **Mount / First-Paint Subset (7 scenarios):** Improved from `3.999x` Vanilla (`0.464x` vs. React) in `v1.0.0` to **`1.66x` Vanilla (`0.99x` vs. React)** — slashing **59%** of mount overhead (`krause-create-1k` `53.4 ms` vs. `39.7 ms` Vanilla / `47.0 ms` React; `krause-replace-1k` `45.9 ms` vs. `47.5 ms` React).

### Added
- **Safe Guarded Global Access (`web/interop`):** Added `interop.SafeGet` / `SafeSet` via `Reflect.get` through `Call` so throwing `window.indexedDB` / `window.localStorage` / `window.sessionStorage` / `navigator.storage` getters in sandboxed iframes or strict privacy modes degrade gracefully instead of crashing the Go Wasm runtime.
- **Structured Reactivity & Ergonomics (`rx`, `h`):** Added `rx.Store[T]` with per-field lenses (`rx.Field`, `rx.KeyedField`, `FieldScoped`), `h.BindValueTo`/`BindCheckedTo`/`BindSelectTo`, `rx.AfterCommit`, owner-scoped timers (`After`/`Every`/`Debounce`/`Throttle`), `rx.AutoSave`, `rx.History[T]` undo/redo stacks, `rx.Map`, `rx.Not`/`And`/`Or`/`Previous`, `h.Group`/`h.Items`, `h.OnDocument`/`h.OnWindow`, and platform-aware `h.Shortcut("Mod+...")`.
- **Headless WAI-ARIA Widgets (`a11y`):** Added `Menubar`, `Listbox`, `Toolbar`, `Accordion`, `ToastManager`, `ContextMenu`, keyboard-accessible `SortableList`, `DatePicker`, `DialogOptions.InitialFocus`, `MenuItem.DisabledFn`/`CheckedFn`, built-in focus management & Escape focus return on `Menu`, and single-`h.Item` composition methods across all widgets (marking legacy `[]h.Item` `*Attrs` methods `Deprecated:` for v2).
- **CSS & Tailwind Utilities (`css`, `css/tw`):** Added `css.Background`, `css.FontFamily`, `css.Tokens`, `[hidden]{display:none!important}` in `css.Reset()`, arbitrary `[...]` values, `aria-*` variants, and `bg-gradient-to-*` / `from-*` / `via-*` / `to-*` gradient utilities in `css/tw`, plus direct `css.Rule` composition as `h.Item` and per-element `css.When` cascade ordering.
- **Routing, SSR & Islands (`router`, `app`):** Added `router.TypedRoute[P]`, `QueryInt`/`QueryFloat`/`QueryBool`/`QueryEnum`, `PrefetchOnIntent`, `GuardAutoSave`/`GuardDirty`, `LayoutWithError`, default 404 + coded dev warning, Pre-Boot Input Event Replay, `app.Island` partial hydration (`load`/`visible`/`idle`/`interaction`), `app.RouteCache` (tags + SWR), `app.MicroCache`, `app.ConcurrencyGate`, `app.NewGzipMiddleware`, `app.HTTPRateLimiter`, `app.CSPReportHandler`, `app.OnBeforeUnload` registry, and 0-alloc production `SetHydrationFallbackObserver`.
- **Zero-Dep Auth, Passkeys, RPC Resilience & Sync (`auth`, `rpc`, `web/realtime`, `web/storage`, `web/storage/idb`):** Added `auth/` (HMAC-SHA256 `HttpOnly`/`Secure` cookie sessions, `SessionState`, `RequireAuth`, `AccountLockout`, and WebAuthn/Passkey `CreatePasskey`/`GetPasskey`/`ChallengeStore`), RPC rate limiting (429 + `Retry-After`), concurrency load shedding (503), circuit breaker & retry budget, W3C `traceparent`, Prometheus metrics, request batching, server cache, deadline propagation, optimistic rollback (`rpc.UseOptimistic`), tagged invalidation (`WithTags`/`InvalidateTag`), `PagedQuery`, bounded SSE streams, typed `RegisterUpload`, `SyncStreamList`, `idb.Collection`, `RecordCodec`/`idbjson`, `idb.KeyRange`/`TxGetRange`/`VersionedCodec`, `storage.Draft`, `storage.Estimate`/`Persist`, `web/storage/idb/sync.Collection` (`HLC`, `FieldMerge`, persistent `MetaStore` outbox/cursor), `realtime.TypedChannel`/`LeaderElection`/`Presence`/`TabBus`, `web/crypto` AES-GCM/ECDSA/PBKDF2/HKDF, and `web/device` File System Access pickers with fallbacks.
- **Companion Packages (`validate`, `i18n`, `head`, `flags`, `anim`, `virtual`, `db`, `sim`):** Added `validate` `Pattern`/`URL`/`OneOf`/`EqualsField`/`AsyncValidator`/`FieldArray`, `i18n` ICU `select` + nested plurals + `LazyCatalog`, `head` `Preload`/`Alternate`/`Robots`, `flags` remote `Source` + `ExposureEvent`, `anim` `DragSpring` + `ScrollTimeline`, `virtual.Grid` + headless `virtual.DataGrid`, typed SQL-to-DOM `db/`, deterministic UI simulation testing `sim/` with delta-debugging shrinking, privacy-redacted `replay.FlightRecorder`, and `testkit.MultiTab` + `testkit.BlockStorage`.
- **CLI, DevTools, Security & Governance (`cmd/fw`, `devtools`, `editors/vscode`, `scripts/ci`, `docs`):** Added state-preserving hot reload, `-tags fwdev` in-page DevTools overlay/profiler & heap monitor (0 prod bytes), `fw vet` A11Y/TW/blocking-handler/nil-track analyzers, AST migration `fix` codemod and `workbench` preview server subcommands, per-route `fw size` budgets, `fw new --template=local-first`, `fw_verify_headless` MCP tool, VS Code extension (`editors/vscode/`), 11-package Tier-1 `apidiff` (1,586 symbols), `verify-bench-commit` + CycloneDX SBOM + SLSA build provenance in `release.yml`, 101-payload differential Chromium mXSS verifier (`bench/e2e/mxss-diff.mjs`), `visual-diff.mjs`, `soak.mjs`, `scripts/mutate`, `bench/agent-eval`, `bench/ssr-load`, `bench/hydration`, `bench/worker-bench`, `formal/rxmodel/RxInbox.tla`, `examples/12-notepad-journal` (live Demo 11 on GitHub Pages), `SUPPORT.md`, `docs/API_DESIGN_POLICY.md`, `docs/COMPONENTS.md`, and guides `15`–`18`.

### Fixed
- Resolved all verified findings from 6 independent adversarial code reviews across `rx`, `app`, `h`, `css`, `router`, `a11y`, `web/storage`, `web/storage/idb`, `web/storage/idb/sync`, `web/cache`, `replay`, `sim`, `testkit`, `cmd/fw`, and `examples/12-notepad-journal`, plus a real self-closing non-void tag idempotency bug in `sanitize/sanitize.go` discovered by the differential Chromium mXSS harness.

---

## [1.0.0] - 2026-12-18

### Added
- **Frozen Tier-1 Core & Formal Compatibility Contract:** Froze exported Tier-1 APIs (`rx`, `h`, `css`, `router`, `app`, plus core support packages `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`) backed by automated AST signature diffing (`scripts/ci apidiff`), [docs/v1-scope.md](./docs/v1-scope.md), and [COMPATIBILITY.md](./COMPATIBILITY.md).
- **Formal Reactivity Verification (`formal/rxmodel/`):** Added complete TLA+ specification (`RxScheduler.tla` / `RxScheduler.cfg`), pure-Go reference interpreter, and 298k+ execution differential fuzzer (`FuzzRxAgainstFormalModel`) verifying glitch-freedom, topological flush order, early cutoff, and LIFO disposal against `rx`.
- **XSS Safety Proof & Multi-Sink Fuzzing (`docs/XSS_SAFETY_PROOF.md`, `app/xss_sink_fuzz_test.go`):** Published formal XSS-by-construction sink matrix backed by `TestXSSSinksClosedByConstruction` and `FuzzAllXSSSinks` (235k+ multi-sink fuzz executions).
- **Machine-Checked Claims Ledger (`docs/CLAIMS_LEDGER.md`, `scripts/ci claims-check`):** Automated verification linking every published architectural, quality, and benchmark claim to live repository files and `Test*`/`Benchmark*`/`Fuzz*` symbols.
- **Headless ARIA Widgets (`a11y`):** Added keyboard-accessible, ARIA-compliant headless `Dialog`, `Menu`, `Combobox`, `Tabs`, and `Tooltip` primitives.
- **46 Typed DOM Event Helpers (`h`):** Expanded typed event builders with mouse, pointer, wheel, touch, drag-and-drop, clipboard, form, scroll, transition, and animation helpers plus complete portable `Event` snapshot accessors.
- **Tailwind-Compatible Utility Layer (`css/tw`):** Added zero-dependency utility parser and typed rule catalog compiling onto GoWebFrameWerks's 7-layer `@layer` cascade.
- **Strict-CSP Third-Party JS Interop (`web/interop`):** Added policy-validated script loader and typed `Widget` mount/update/unmount lifecycle bridge.
- **Multi-Binary Route Splitting (`router.LazyBinary`):** Added URL-validated lazy binary navigation, SSR preload hints, and cross-binary state handoff store.
- **Deterministic Session Replay (`replay/`):** Added `.fwreplay.json` session recording, deterministic cross-run replay, and valid formatted Go regression test generation.
- **Open LLM Writability Benchmark (`bench/agent-bench/`):** Added 10-task benchmark suite and deterministic Go grader (10/10 reference verification with 0 CSP violations and 0 leaks).
- **Real Hydration, Keystroke & Native SSR Benchmarks (`bench/hydration/`, `app/ssr_bench_test.go`):** Measured real-Chromium `oninput` keystroke latency (`0.300 ms` p50 / `1.200 ms` p95), 100/1,000-row hydration timings with DOM identity preservation, and native SSR throughput (`94.0 MB/s` 100-row SSR, `644.3 MB/s` `EscapeBootJSON`).
- **Cross-Browser E2E CI & v1 Quality Gates:** Wired Chromium, Firefox, and WebKit 11/11 Playwright E2E matrix in [.github/workflows/ci.yml](./.github/workflows/ci.yml), 5,000-iteration randomized leak soak (`scripts/ci soak`), AST mutation testing (`scripts/ci mutate`, 92.9% kill score on `sanitize/`), and mount regression gate (`scripts/ci bench-gate`).
- **Repository Governance:** Added [CONTRIBUTING.md](./CONTRIBUTING.md), [CODE_OF_CONDUCT.md](./CODE_OF_CONDUCT.md), [.github/CODEOWNERS](./.github/CODEOWNERS), and GitHub issue/PR templates (including `.fwreplay.json` replay bug attachments).

### Changed
- **Specification Reconciliation ([spec.md](./spec.md)):** Upgraded `spec.md` to `v1.0.0` with a normative Feature Status & Conformance Matrix, real measured hydration/keystroke/SSR baselines, and an explicit Post-1.0 Roadmap (§14) separating unbuilt future extensions (`ext/sqlite`, `ext/desktop`, `ext/otel`, VS Code/DevTools extensions, partial islands, TinyGo CI) from shipped `v1.0.0` guarantees.
- **Documentation Reorganization:** Consolidated user guides into [docs/](./docs/README.md) and engineering/audit logs into [notes/](./notes/DEVLOG.md).

---

## [0.2.2] - 2026-12-18

### Changed
- **V8 Flamegraph Bulk-Mount Recovery (`app`, `rx`, `h`):** Eliminated five hot-path mount regressions (inline close-tag writes, direct `rx.WatchSync`, leaner `domBridge` closures, `< 16`-byte scalar escape fast paths, and `h.BindAttr("class")` / `h.Aria` fast paths), cutting `krause-replace-1k` by `-32.7%` (`174.1 -> 117.2 ms`), `krause-create-1k` by `-18.6%` (`159.5 -> 129.8 ms`), and `core-list-render` by `-51.5%` (`22.7 -> 11.0 ms`).
- **Single-Implementation Pure-Go `sanitize/`:** Removed `internal/simdfast` from `sanitize/` so security-critical URL/HTML sanitization stays pure Go with zero `unsafe`.
- **Honest Wasm GC Telemetry (`scale-demo/`):** Replaced misleading STW `0.00 ms` GC pauses with live `Max Frame (ms)`, `Drops (>20ms)`, `GC CPU %`, and `Last GC Wall (ms)` around GC cycles.
- **CI SIMD Verification (`scripts/ci simd-test`):** Added automated `GOEXPERIMENT=simd` host differential tests, 3-arch cross-builds (`linux/amd64`, `linux/arm64`, `js/wasm`), Node Wasm `simd128` execution, and `fw build --simd` support.

### Fixed
- Dynamic worker row count (`max(1, pool.WorkerCount())`) in Demo 10, responsive 2-line header layout in [site/static/scale/chart_widget.js](./site/static/scale/chart_widget.js), and all three `llms.txt` signature gaps (`h.For`, server-only `rpc.WithMiddleware` + `rx.Resource.Get`, `h.BindText(i18n.BindT(...))`).

---

## [0.2.1] - 2026-12-18

### Changed
- Refreshed full single-session 23-scenario Playwright Chromium benchmark suite (`23/23` bit-for-bit DOM parity) and native ARM64 NEON `internal/simdfast` microbenchmarks (`FindCSSUnsafeByte` 24.27x, `CountMatchingUint8` 14.18x, `FindURLSpecialByte` 12.15x, `FindHTMLEscapeText` 11.78x).
- Synchronized benchmark dashboards and rebuilt GitHub Pages `site/` (`app.wasm`) and `scale-demo/` (`scale.wasm`) artifacts.

---

## [0.2.0] - 2026-12-18

### Added
- **Chrome DevTools Integration (`devtools`, `-tags fwdev`, 0 bytes in default/prod):** Performance panel custom `GoWebFrameWerks` tracks, Go GC markers, `window.devtoolsFormatters`, and `window.__FW_DEVTOOLS__` console inspection API.
- **Same-Binary Static-Host Web Workers & Scaling Workbench (`scale-demo/`):** Compiled `.wasm` once via `WebAssembly.compileStreaming` and spawned real same-binary Web Workers without requiring `COOP`/`COEP` (required only for `SharedRing`).
- **Opt-In Hardware SIMD (`internal/simdfast`):** Added `simd/archsimd` kernels for ARM64 NEON, Wasm `simd128`, and AMD64 AVX2 with Go 1.25+ scalar fallbacks.
- **Scaling & JS Interop Guide:** Added [docs/09-scaling-and-js-interop.md](./docs/09-scaling-and-js-interop.md) documenting Go/Wasm scale limits, multi-binary splitting, and pointer-free worker buffers.

### Changed
- **Canonical Single-Name API Convergence:** Consolidated duplicate aliases across `rx` (`New`, `Untracked()`, `WatchSync` vs `Effect`, `KeyedList.All`/`GetKey`/`SetAll`), `h` (`T`, `Click`, `Submit`, `On`), `router` (`From(ctx)`), `rpc` (`WithMiddleware`, `ActionDef.Bind`), and `app` (`Mount`, `WithRouter`, `WithOnMount`); moved internal plumbing into `internal/rxinternal`.
- Added `FW-VET-EFFECT-SSR` and `FW-PARALLEL-FALLBACK` diagnostics and enforced SemVer-per-commit discipline in [AGENTS.md](./AGENTS.md).

### Fixed
- Fixed permanent `MutationObserver({ subtree: true })` retention on CSR pages (`app/hydrate_wasm.go`) and `compSlab` pointer retention in `rx/signal.go`.

---

## [0.1.0] - 2026-12-17

### Added
- **Initial Full-Stack Pure-Go Framework:** Zero-external-dependency root module (`go 1.25.0`), `rx` 2-phase push–pull reactivity engine (`Signal`, `Memo`, `Effect`, `WatchSync`, `KeyedList`, `Selector`, `Resource`, `Action`, `Owner`), `h` sealed typed HTML/SVG builders & control flow, `css` 7-layer `@layer` engine, `router` Go 1.22+ `ServeMux`-aligned router, `rpc` zero-codegen RPC + `rpc/grpcws` multiplexed gRPC over WebSockets, `parallel` multi-core worker pool, `app` SSR/Streaming SSR/O(N) hydration/HTTP2+3 server/Strict-CSP fast DOM runtime, 11 `web/*` browser packages, `anim`, `virtual`, `i18n`, `flags`, `head`, `a11y`, `validate`, `sanitize`, `testkit`, and `tools/gowasmexec`.
- **Standalone CLI & MCP Server (`cmd/fw`):** Added `fw new`, `dev` (3-step hot swap), `mcp` (loopback-hardened CRUD + write leases), `build`, `release`, `export`, `test`, `vet`, `size`, `buildreport`, `reprobuild`, `doctor`, `import`, `doclint`, `check`, and `symbolicate`.
- **10 Graduated Interactive Examples, Live Showcase & CI Suite:** Added `examples/01-counter` through `examples/10-parallel-workers`, Chromium E2E security/hydration/worker harness (`bench/e2e`), SolidJS/React conformance suites (`testkit/conformance`), 23-scenario Chromium benchmark vs. Vanilla JS and React 19.2.4 (`bench/vs-react`), and GitHub Actions CI/security/fuzz workflows.
