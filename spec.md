# GoWebFrameWerks — Technical Specification (v1.2.0)

> **Status:** `v1.2.0` Normative Technical Specification — Tier-1 Core APIs frozen under SemVer 2.0.0 (`scripts/ci apidiff`, 11 packages, with `--forbid-additive`/`--enforce-semver-patch` patch-release guard); backed by formal TLA+ reactivity semantics (`formal/rxmodel/RxScheduler.tla` & `RxInbox.tla`), SolidJS/React conformance suites (`testkit/conformance/`), Go unit/fuzz/Wasm tests, 101-payload differential Chromium mXSS verification (`bench/e2e/mxss-diff.mjs`), and real-browser measurement gates (`bench/vs-react`, `bench/hydration`, `bench/e2e`)
> **Date:** December 18, 2026
> **Module Path:** `github.com/monstercameron/GoWebFrameWerks`
> **Companion Docs:** [docs/v1-scope.md](./docs/v1-scope.md) · [docs/API_DESIGN_POLICY.md](./docs/API_DESIGN_POLICY.md) · [docs/CLAIMS_LEDGER.md](./docs/CLAIMS_LEDGER.md) · [docs/XSS_SAFETY_PROOF.md](./docs/XSS_SAFETY_PROOF.md) · [COMPATIBILITY.md](./COMPATIBILITY.md) · [SUPPORT.md](./SUPPORT.md) · [docs/error-codes.md](./docs/error-codes.md) · [notes/DEVLOG.md](./notes/DEVLOG.md) · [notes/review-fixes.md](./notes/review-fixes.md) · [notes/idea.md](./notes/idea.md) · [notes/research/GOLANG.md](./notes/research/GOLANG.md)

### Feature Status & Normative Conformance Matrix (`v1.2.0`)

Every normative `MUST` requirement in this specification maps to an explicit `v1.2.0` stability status and an automated verification artifact:

| Section | Feature & Normative Guarantee | v1.2 Status | Enforcing Test / Artifact |
| --- | --- | --- | --- |
| §2.1–2.2 | Zero external deps in root `go.mod`; zero `reflect`/`fmt`/`regexp`/`net/http` in `js/wasm` core DAG | **Stable** | [scripts/ci/main.go](./scripts/ci/main.go) (`hygiene`, `wasm-deps`, `wasm-test`), [scripts/ci/main_test.go](./scripts/ci/main_test.go) |
| §3.1–3.5 | Glitch-free 2-phase push–pull reactivity (`rx`), `Owner` LIFO disposal, `rx.Store[T]` + lenses (`NewStore`, `NewLens`, `ComposeLens`, `Field`, `KeyedField`), `rx.History[T]`, `rx.AutoSave`, `rx.AfterCommit`, owner-scoped timers, `KeyedList`, `Selector`, `Resource`, `Action`, scoped DI | **Stable** | [formal/rxmodel/RxScheduler.tla](./formal/rxmodel/RxScheduler.tla), [formal/rxmodel/RxInbox.tla](./formal/rxmodel/RxInbox.tla), [formal/rxmodel/diff_fuzz_test.go](./formal/rxmodel/diff_fuzz_test.go), [testkit/conformance/solid_reactivity_test.go](./testkit/conformance/solid_reactivity_test.go), [rx/rx_test.go](./rx/rx_test.go), [rx/store_test.go](./rx/store_test.go), [rx/history_test.go](./rx/history_test.go) |
| §3.6 | Same-binary multi-core Web Worker pool (`parallel`), `Transferable` `Bytes`, `SyncList`, `WithMinWorkers`, `FallbackSignal`, optional `SharedRing` | **Experimental** | [parallel/](./parallel/), [bench/e2e/run-e2e.mjs](./bench/e2e/run-e2e.mjs) (worker 0-extra-fetch & `/coi` checks), [bench/worker-bench/](./bench/worker-bench/) |
| §4.1–4.5 | Sealed `...h.Item` HTML/SVG builders, **99 typed DOM event helpers** (complete W3C Mouse/Right-Click/Pointer/Focus/Composition/Form/Drag/Touch/Scroll/Animation/Transition/Popover/Media events + `h.On`/`OnDocument`/`OnWindow`/`Shortcut`), `h.Group`, `BindValue`/`BindChecked`/`BindSelect`, control flow (`If`/`Switch`/`For`/`Await`/`Suspense`/`ErrorBoundary`/`Portal`), XSS-closed sinks | **Stable** | [h/h_test.go](./h/h_test.go), [h/events_coverage_test.go](./h/events_coverage_test.go), [h/mouse_events_test.go](./h/mouse_events_test.go), [testkit/mouse_events_test.go](./testkit/mouse_events_test.go), [testkit/conformance/solid_control_flow_test.go](./testkit/conformance/solid_control_flow_test.go), [sanitize/mxss_corpus_test.go](./sanitize/mxss_corpus_test.go), [bench/e2e/mxss-diff.mjs](./bench/e2e/mxss-diff.mjs), [docs/XSS_SAFETY_PROOF.md](./docs/XSS_SAFETY_PROOF.md) |
| §5.1–5.3 | 7-layer `@layer` typed CSS (`css`), 64-bit hashes, bare `css.Rule` as `h.Item`, `css.NewTokens`, `css.Background`, `css.FontFamily`, `[hidden]` reset, per-element `css.When`, Strict-CSP `BindPx`/`BindPercent`/`BindProp`, `ValidateCSSValue` | **Stable** | [css/css_fuzz_test.go](./css/css_fuzz_test.go), [css/reset_hidden_test.go](./css/reset_hidden_test.go), [app/xss_sink_fuzz_test.go](./app/xss_sink_fuzz_test.go) |
| §5 (Companion) | Tailwind-compatible utility parser & typed rules (`css/tw`) with arbitrary `[...]` values, gradients (`bg-gradient-to-*`/`from-*`/`via-*`/`to-*`), and `aria-*` variants | **Experimental** | [css/tw/tw_test.go](./css/tw/tw_test.go), [css/tw/tw_variants_gradients_test.go](./css/tw/tw_variants_gradients_test.go) |
| §6.0–6.4 | `app` SSR (`RenderToString`/`RenderToStream`), O(N) hydration with live input adoption, Pre-Boot Input Event Replay, **Partial Islands (`app.Island`, `app.MountIslands`)**, `RouteCache` (tags + SWR), `ConcurrencyGate`, `MicroCache`, `CSPReportHandler`, `SetHydrationFallbackObserver`, Strict CSP, `EscapeBootJSON`, fast-mount escaping, rolling deploys | **Stable** | [app/ssr_test.go](./app/ssr_test.go), [app/stream_test.go](./app/stream_test.go), [app/island_test.go](./app/island_test.go), [app/ssr_cache_native_test.go](./app/ssr_cache_native_test.go), [app/boot_replay_test.go](./app/boot_replay_test.go), [app/csp_report_native_test.go](./app/csp_report_native_test.go), [app/hydration_observer_test.go](./app/hydration_observer_test.go), [bench/e2e/run-e2e.mjs](./bench/e2e/run-e2e.mjs) |
| §7 | `net/http.ServeMux`-aligned `router`, `TypedRoute[P]`, `QueryInt`/`Float`/`Bool`/`Enum`, `PrefetchOnIntent`, `GuardAutoSave`/`GuardDirty`, `LayoutWithError`, default 404, guards, `SafeLocalRedirect`, `LoadedPage`, `KeepAlive`, `LazyBinary` handoff | **Stable** (`LazyBinary`: **Experimental**) | [router/router_test.go](./router/router_test.go), [router/typed_test.go](./router/typed_test.go), [router/autosave_guard_test.go](./router/autosave_guard_test.go), [router/diff_fuzz_test.go](./router/diff_fuzz_test.go), [router/lazy_binary_test.go](./router/lazy_binary_test.go) |
| §8.1–8.2 | Zero-codegen typed `rpc` (`Query`/`Action`/`Stream`/`RegisterUpload`, rate limiting, load shedding, circuit breaker, retry budget, W3C `traceparent`, Prometheus metrics, batching, server cache, optimistic rollback, tagged invalidation, `PagedQuery`, bounded SSE, `SyncStreamList`, CSRF, `MaxBytesReader`) & `rpc/grpcws` | **Stable** (`rpc/grpcws`: **Experimental**) | [rpc/rpc_fuzz_test.go](./rpc/rpc_fuzz_test.go), [rpc/traffic_test.go](./rpc/traffic_test.go), [rpc/enhancements_test.go](./rpc/enhancements_test.go), [rpc/sync_stream_test.go](./rpc/sync_stream_test.go), [rpc/grpcws/](./rpc/grpcws/) |
| §9.1–9.3 | `a11y` 12 headless widgets (`Dialog` + `InitialFocus`, `Menu` + outside-click/focusout, `Menubar`, `Listbox`, `Toolbar`, `Combobox`, `Tabs`, `Tooltip`, `Accordion`, `ToastManager`, `ContextMenu`, `SortableList`, `DatePicker`), `head` (`Preload`/`Alternate`/`Robots`), `validate` (`Pattern`/`URL`/`OneOf`/`EqualsField`/`AsyncValidator`/`FieldArray`), `sanitize` | **Stable** | [a11y/a11y_test.go](./a11y/a11y_test.go), [a11y/widgets_test.go](./a11y/widgets_test.go), [a11y/new_widgets_test.go](./a11y/new_widgets_test.go), [a11y/datepicker_test.go](./a11y/datepicker_test.go), [head/](./head/), [validate/](./validate/), [sanitize/mxss_corpus_test.go](./sanitize/mxss_corpus_test.go) |
| §9.1–9.3 | `web/*` browser suite (`interop.SafeGet` & Strict-CSP `Widget` + 4 reference wrappers in `examples/13-js-widget-wrappers`, `web/crypto` AES-GCM/ECDSA/PBKDF2/HKDF, `web/device` File System Access pickers, `storage.Draft`/`Estimate`/`Persist`, `idb.Collection`/`KeyRange`/`VersionedCodec`/`sync.Collection`, `realtime.TabBus`/`LeaderElection`/`Presence`), `anim` (`DragSpring`/`ScrollTimeline`), `virtual` (`List`/`Grid`/`DataGrid`), `i18n` (ICU `select`/`LazyCatalog`), `flags` (remote `Source`/`ExposureEvent`) | **Experimental** | [web/interop/](./web/interop/), [examples/13-js-widget-wrappers/](./examples/13-js-widget-wrappers/), [web/crypto/](./web/crypto/), [web/device/](./web/device/), [web/storage/](./web/storage/), [web/realtime/](./web/realtime/), [anim/](./anim/), [virtual/](./virtual/), [i18n/](./i18n/), [flags/](./flags/) |
| §10.1–10.5 | In-Page DevTools Overlay & Heap Monitor (`devtools`), VS Code Extension (`editors/vscode/`), `cmd/fw` CLI (state-preserving HMR, `fw fix`, `fw workbench`, per-route `fw size`, A11Y/TW/blocking-handler `fw vet`, 5-pillar `fw doclint`, loopback-hardened MCP CRUD + `fw_verify_headless`), canonical `FW-*` error ratchets | **Shipped (`v1.1+`)** / **Experimental** | [devtools/](./devtools/), [editors/vscode/](./editors/vscode/), [internal/errcode/ratchet_test.go](./internal/errcode/ratchet_test.go), [cmd/fw/](./cmd/fw/), [.github/workflows/ci.yml](./.github/workflows/ci.yml) |
| §11.1–11.2 | `testkit` headless harness (`MultiTab`, `BlockStorage`, full Mouse/Right-Click helpers), 5,000-iter leak soak, `replay/` + `FlightRecorder`, Deterministic UI Simulation (`sim/`), `scripts/mutate` (4-pkg CI mutation gate), `bench/e2e` (`run-e2e.mjs` 12/12 + WCAG A11y audit, `mxss-diff.mjs`, `visual-diff.mjs`, `soak.mjs`), Chromium + Firefox + WebKit E2E | **Stable** (`replay`, `sim`: **Shipped**) | [testkit/soak_test.go](./testkit/soak_test.go), [testkit/mouse_events_test.go](./testkit/mouse_events_test.go), [replay/flight_test.go](./replay/flight_test.go), [sim/sim_test.go](./sim/sim_test.go), [scripts/mutate/](./scripts/mutate/), [bench/e2e/](./bench/e2e/) |
| §12 | `auth/` (HMAC sessions, `AccountLockout`, WebAuthn Passkeys), Typed Server SQL Bridge (`db/`), CycloneDX SBOM + SLSA build provenance (`release.yml`), `verify-bench-commit`, strict patch-version `apidiff`, `claims-check`, `simd-test`, `bench/ssr-load`, `bench/hydration`, `bench/worker-bench`, `bench/agent-eval` | **Shipped (`v1.1+`)** / **Stable** | [auth/auth_test.go](./auth/auth_test.go), [auth/passkey_test.go](./auth/passkey_test.go), [db/db_test.go](./db/db_test.go), [scripts/ci/release_gates_test.go](./scripts/ci/release_gates_test.go), [bench/agent-eval/](./bench/agent-eval/), [docs/CLAIMS_LEDGER.md](./docs/CLAIMS_LEDGER.md) |
| §14 | `ext/sqlite`, `ext/desktop`, `ext/otel`, TinyGo Tier-2 CI, **WebGL / WebGPU / WebRTC (Tier 3)** | **Planned** | Non-blocking for `v1.x` (see §14 Roadmap; use `web/interop.Widget` for WebGL/WebGPU/WebRTC in `v1.x`) |

---

## 1. Executive Summary & Design Goals

**GoWebFrameWerks** is a Next.js-inspired, CSR-first full-stack web framework written in **explicit, idiomatic pure Go**:

1. **Solid.js-style fine-grained atomic reactivity (`rx`)** — components execute **once** on mount; state updates mutate only the exact bound DOM text/attribute/class/list slots via a glitch-free, versioned 2-phase push–pull scheduler with zero VDOM diffing and zero Rules of Hooks.
2. **Pure-Go DOM Semantics + Strict-CSP Command-Buffer Bridge (`window.__FW_DOM__`)** — reactive scheduling, event delegation, hydration, and DOM logic run in Go, paired with a compact, Strict-CSP-safe (`script-src 'self' 'wasm-unsafe-eval'`, zero `eval`, zero `new Function`, zero synthetic `data-*`) JS command-buffer bridge in `loader.<hash>.js` and a tested pure-`syscall/js` fallback when absent (see §6.1 Reversal #1). Production ships only the toolchain-matched `wasm_exec.<hash>.js` + `loader.<hash>.js` (which also handles same-binary worker boot under `worker-src 'self'`, plus SRI fetch verification when hashes are present; opt-in `web/pwa` serves a deterministic zero-`eval` `/sw.js` parameterized solely via JSON; opt-in pre-Wasm streaming swapper is explicitly flagged; `fw dev` serves external same-origin `/_fw/dev/client.js` + `/_fw/dev/overlay.css`).
3. **Compile-checked Typed CSS (`css`)** — deterministic 7-layer `@layer` cascade with pre-declared `fw-when.p0..p7` / `fw-when-state.p0..p7` sublayers, 64-bit hashed classes, reactive `css.When` & `css.Bind*`, zero raw `h.Class(string)` sprawl, and explicit auditable escape hatches for the unavoidable 5%.
4. **Go 1.22+ `net/http.ServeMux`-aligned routing (`router`)** — flattened global stdlib path-pattern matcher (`/{$}`, `/{id}`, `/{path...}`) with conflict panics, intentional canonical trailing-slash folding (`/dashboard/` → `/dashboard`), orthogonal persistent nested layouts, blocking loaders vs. deferred streaming `Suspense`, manual scroll restoration, and History/Hash modes.
5. **Zero-codegen typed RPC (`rpc`)** — explicit `*rpc.Registry`, `POST`-by-default `rpc.Query` / `rpc.Action` / `rpc.Stream`, unified HTTP + SSR in-process middleware, CSRF protection, `MaxBytesReader`, sanitized 5xx errors, client query cache/SWR/dedup, default `encoding/json` codec plus pluggable zero-reflection `rpc.WithCodec(...)` and `rpc/grpcws`.
6. **Complete native browser platform suite (`web/*`)** — reactive pure-Go `syscall/js` wrappers for `CacheStorage`, `localStorage`/`IndexedDB`/`OPFS`, PWA/Service Workers, `WebSocket`/SSE/`BroadcastChannel`, observers, device/media, Canvas 2D/`rAF`/WAAPI/View Transitions, `Intl`, Strict-CSP `web/interop`, and Web Workers—0 bytes linked when unused *(WebGL, WebGPU, and WebRTC are **Planned (Tier 3 / post-v1)**; use `web/interop.Widget` in `v1.x`)*.
7. **Stateful, GPU-composited animations (`anim`)** — zero-re-render spring signals, reversible `Presence`, 4-phase batched WAAPI `ForFLIP` (with `PopLayout` & mid-exit re-adoption), and native View Transitions.
8. **Native Goroutines & True Multi-Core Browser Parallelism (`parallel`)** — native Go goroutines work everywhere for concurrency, and `parallel` delivers **true multi-core OS-thread parallelism** in both native Go (direct goroutines) and browsers (self-spawning same-binary Web Worker pool receiving the pre-compiled `WebAssembly.Module`—**0 extra `.wasm` downloads**, zero-copy `Transferable` buffers, optional `SharedArrayBuffer` under `COOP`/`COEP`, and closed reactive deltas straight into `rx.Signal`/`rx.KeyedList`).
9. **LLM-first DevX & Full MCP CRUD (`cmd/fw`)** — minimal-impact in-place `.wasm` hot swap with `SignalRegistry`, hardened loopback MCP control plane with typed CRUD over configs/features/flags/Go AST/live signals, structured `go build -json` errors, 3-bucket auto-symbolicated stack traces, reactive causal traces, multi-lane testing, and a 6-layer `.wasm` size-crushing pipeline.

### Explicit Non-Goals for v1.1.0
- No `.templ` / JSX / custom template DSL or custom LSP.
- No file-system route codegen or `//magic:comment` RPC generators.
- No shared-heap pointer sharing across arbitrary raw `go func()` closures in `js/wasm` (upstream Go's Wasm compiler runs raw goroutines on 1 thread; true multi-core parallelism in browsers is provided through `parallel`'s Web Worker pool + typed message/Transferable/`SharedArrayBuffer` channels).
- No automatic JS bundler-style dynamic Go module splitting at runtime (standard Go `js/wasm` links one `.wasm` binary per entrypoint; use `app.Island` / `app.MountIslands` for selective island hydration, multi-binary area splitting + `router.LazyBinary`, and streaming SSR).
- No heavy external dependencies in the root `go.mod` (`cmd/fw` lives in an isolated `go.mod`; future `ext/*` adapters in §14 will likewise live in isolated modules).

---

## 2. Toolchain, Build-Tag Matrix & Acyclic Package Architecture

### 2.1 Dual-Target Go & TinyGo Policy + 3-State Build-Tag Matrix
- **Server & CLI (`//go:build !js || !wasm`):** Targets **Go 1.25+** (`go 1.25.0` minimum in `go.mod`); leverages `os.Root`, `http.CrossOriginProtection`, `testing/synctest`, and `http.Protocols`/`http.HTTP2Config`. On Go 1.26+/1.27+ toolchains, `testkit` automatically activates `pprof.Lookup("goroutineleak")` when available.
- **Client & Shared Core (`rx`, `h`, `css`, `router`, `parallel`, `app`, `anim`, `web/*`, `rpc/grpcws`):**
  - **Tier-1 Primary Target (`GOOS=js GOARCH=wasm`):** Compiles cleanly under standard Go 1.25+ `GOOS=js GOARCH=wasm go build` (builder optionally passes `GOEXPERIMENT=nojsonv2` when supported by the installed toolchain). Core client packages (`rx`, `h`, `css`, `router`, `app`, `a11y`, `anim`, `virtual`, `i18n`, `parallel`, `rpc/grpcws`, `sanitize`, `flags`, `head`, `validate`, `web/*`) carry **zero** `reflect`, `fmt`, `regexp`, `net/http`, `encoding/json`, or `runtime/debug` imports.
  - **RPC Codec Transparency:** Importing `rpc` with its default JSON codec uses Go's stdlib `encoding/json` (which pulls `reflect`, `fmt`, and `encoding/json` into the client binary). Apps requiring strictly zero-`reflect` client RPC transport opt into `rpc.WithCodec(...)` with a manual `rx.Codec` or use `rpc/grpcws`.
  - **Tier-2 Future Target (TinyGo — Planned, Not Wired in CI):** `tinygo build -target=wasm -opt=z` is a **planned post-1.x goal** (see §14); **no GitHub Actions workflow currently compiles or tests under TinyGo**. Standard Go 1.25+ `js/wasm` is the sole verified Tier-1 target in `v1.1.0`.
  - **Strict Build-Tag Isolation:** `app.Handler`, `RenderToString`, `RenderToStream`, `app.WithLogger`, rolling-deploy server options, and all `net/http` server types live strictly in `//go:build !js || !wasm` files. Wasm-only escape hatches (`ElRef.JS()`, `Event.Raw()`) live strictly in `//go:build js && wasm` files. Client `rpc` uses browser `window.fetch` directly via `syscall/js`, and `__fw_boot` uses browser `JSON.parse` (`0 KB` Go JSON in minimal apps).
  - **One Exported API, Two Implementations:** Platform-bound packages (`app`, `web/*`) split uniformly into `_wasm.go` (`//go:build js && wasm`) and `_native.go` (`//go:build !js || !wasm`) so every app compiles and runs deterministically under native `go test ./...` (and `-race` on supported hosts).
- **3-State Build-Tag Matrix (Zero Ambiguity):**
  1. **Default (no tags):** Clean core (`0` `reflect`, `0` `encoding/json`, `0` `devtools`/`hotreload`); retains lightweight safety invariants (`FW-RX-STALE-TRACK`, `FW-RX-DUP-KEY`, hydration mismatch warnings).
  2. **`-tags fwdev`** *(passed only by `fw dev`)*: Enables `devtools`, `SignalRegistry` hot-swap hooks, reactive causal ring buffer, and `Owner` breadcrumb strings via `internal/devhook` (keeping `rx` itself strictly zero-`reflect` / zero-`encoding/json`, with a non-reflect fallback under TinyGo).
  3. **`-tags production`** *(passed by `fw build --profile release|tinygo`, `fw release`)*: Strips dev invariant checks, `Owner` breadcrumb strings, verbose remediation text, and all dev hooks (**0 bytes** shipped).

### 2.2 Acyclic Package Graph
Strict one-way dependency DAG (enforced by CI):
`internal/view`, `internal/errcode`, `internal/devhook`, `sanitize` *(pure stdlib)* ← `rx` ← `h` *(imports `rx`, `sanitize`)* ← `css` / `router` / `anim` / `head` / `a11y` / `i18n` / `flags` / `validate` / `web/*` ← `virtual` *(imports `h`, `web/observers`)* · `rpc` & `parallel` *(import `rx` only)* · `devtools` *(`fwdev` only, imports `rx`, `internal/devhook`)* ← `app` *(imports `rx`, `h`, `css`, `router`, `rpc`, `head`, `i18n`, `flags`, plus `web/pwa` on `!wasm` only; decoupled from `parallel` via `app.ParallelRunner`)* ← `testkit`.

```text
github.com/monstercameron/GoWebFrameWerks/
  go.mod              # Zero external runtime dependencies (pure Go stdlib)
  internal/view/      # Sealed UI descriptor types shared by h, css, router, anim, app
  internal/devhook/   # Zero-cost no-op stubs outside -tags fwdev; hooks SignalRegistry, causal trace, devtools
  internal/errcode/   # Single-source FW-* error code registry (tag-free stdlib)
  rx/                 # Runtime, Owner, Track, Codec, Signal, Memo, Store/Lens/Field, Effect, Batch, KeyedList, Resource, Action, Provide/Use
  parallel/           # Native multi-core goroutines (!wasm) & same-binary Web Worker pool (js/wasm): Registry, Pool, Define, DefineStream, Map, SyncList, Bytes, SharedRing
  h/                  # Sealed ...h.Item builders, Event, ElRef, Bind*, If/IfElse/Unless/Maybe/Switch/For/Await/Suspense/ErrorBoundary/Portal
  css/                # 7-layer @layer typed CSS, Style, bare Rule as h.Item, When, Bind*, Reset, Theme, Keyframes, SSR Sink + CSSOM runtime
  router/             # Flattened ServeMux-aligned Mux, Layout, Prefix, Guard, Page, Loaded, LoadedPage, KeepAlive, Link, History/Hash
  rpc/                # Registry, Registrar, Procedure, Query, Action, Stream, Handle, WithMiddleware, ActionDef.Bind, StatusError, SetCookie, Upload, QueryCache, CSRF
  app/                # App, Mount/MountContext, Island/MountIslands, Anchor/Marker Hydration, RenderToString, RenderToStream, Handler, NewServer, Go, Crash Containment
  anim/               # SpringSignal, Presence, ForFLIP (PopLayout + WAAPI), MotionPreference, ViewTransition helpers
  auth/               # Zero-dep CookieCodec sessions, SessionState, RequireAuth, AccountLockout, WebAuthn Passkeys
  db/                 # Zero-codegen typed database/sql server query bridge (empty stub on js/wasm)
  sim/                # Deterministic multi-seed UI simulation harness with delta-debugging trace shrinking
  testkit/            # Headless TestDOM, SSR+Hydration verifier, fake clock, RPC/web/* fakes, MultiTab, BlockStorage, leak assertions

  web/
    cache/            # Native CacheStorage (window.caches) + CacheStrategy (CacheFirst / SWR / NetworkFirst)
    storage/          # LocalSignal/SessionSignal (cross-tab, codec, versioned), OPFS, Cookie
    storage/idb/      # Typed IndexedDB (Migration/Upgrader, sync Tx + Fut/Then, auto onversionchange, `IsVersionOutdated(t)`)
    pwa/              # Service Worker (UpdateAvailable, ApplyUpdate), Manifest, CachePlan, InstallPrompt, Online, MutationQueue, ClearUserCaches
    realtime/         # WebSocket, EventSource (SSE), BroadcastChannel, TypedChannel, LeaderElection, Presence (WebRTC: Planned Tier 3 / post-v1)
    observers/        # Reactive IntersectionObserver, ResizeObserver, MutationObserver, MediaQuery, ReducedMotion, PageVisibility
    device/           # Clipboard, Notifications, Geolocation, FilePicker/FS Access/BindFiles/Blob, Share, Fullscreen, WakeLock, Permissions, Gamepad
    graphics/         # Canvas 2D, shared rAF ticker, View Transitions, WAAPI (WebGL/WebGPU: Planned Tier 3 / post-v1)
    crypto/           # Web Crypto (crypto.subtle) + native stdlib parity
    intl/             # Browser Intl formatting, pluralization, Collator, ListFormat & Segmenter
    locks/            # Web Locks API (navigator.locks) shared/exclusive locks with native RW manager parity
    media/            # MediaDevices, MediaRecorder, Web Audio & speech synthesis helpers
    push/             # Web Push subscriptions & VAPID helpers
    scheduler/        # Prioritized Task Scheduling (scheduler.postTask / yield) & idle callbacks
    vitals/           # Core Web Vitals (LCP, INP, CLS, FCP, TTFB) & PerformanceObserver telemetry
    workers/          # Dedicated/Shared Web Workers, MessagePort, Transferable (low-level browser primitives & separate-artifact worker.<hash>.wasm)
    interop/          # Strict-CSP JS script loader & third-party widget lifecycle bridge

  css/tw/             # Tailwind-compatible utility parser & typed rules over css.Style/css.When
  rpc/grpcws/         # Multiplexed gRPC over RFC 6455 WebSockets (zero reflect on js/wasm)
  a11y/               # Deterministic UseID, FocusTrap, Announce, SkipLink, headless Dialog/Menu/Combobox/Tabs/Tooltip
  head/               # Title, TitleTemplate, BindTitle, Meta, Property, Canonical, JSONLD (deepest-wins merge)
  i18n/               # SSR locale negotiation, <html lang dir>, __fw_boot seed, Locale/SetLocale
  validate/           # Shared client+server Schema[T] / Form[T] + rpc.StatusError.Fields binding
  sanitize/           # Allowlist DOM-parser HTML sanitizer (SafeHTML) & URL protocol sanitizer
  flags/              # Feature flags & deterministic experiments
  virtual/            # Windowed list virtualization over web/observers
  devtools/           # Zero-prod-byte (//go:build fwdev) window.__FW_DEVTOOLS__ inspection protocol & in-page MountOverlay
  replay/             # Deterministic .fwreplay.json session recording, FlightRecorder, replay, and Go regression test generator

  editors/vscode/     # Shipped v1.1 VS Code extension (tw.Class autocomplete, v1.1 snippets, fw vet task/$fw-vet matcher)
  cmd/fw/             # Separate go.mod: dev, build, release, export, test, vet, size, buildreport, import, symbolicate, reprobuild, mcp, doctor, check, new, fix, workbench
```

---

## 3. Reactivity Engine (`rx`)

### 3.1 Core Types, Explicit `*rx.Track` & Zero-Global Runtime Isolation
```go
type Getter[T any] = func(t *Track) T // Canonical reactive prop type (accepts sig.Get, memo.Get, closures)

type Read[T any] interface {
    Get(t *Track) T
    Peek() T
}

// Minimal zero-reflection codec interface defined in rx (aliased by rpc.Codec — zero import cycle).
type Codec interface {
    Marshal(v any) ([]byte, error)
    Unmarshal(data []byte, dst any) error
}

func Untracked() *Track // Zero-alloc read-only sentinel function (unifies SSR reads & untracked helper calls)

type Track struct { /* internal */ }
func (t *Track) OnCleanup(fn func()) // Per-run cleanup (executes before next re-run & on Owner disposal)

func Const[T any](v T) Getter[T]

type Signal[T any] struct { /* internal */ }
func New[T comparable](initial T) *Signal[T]
func NewEqual[T any](initial T, eq func(a, b T) bool) *Signal[T]
func (s *Signal[T]) Get(t *Track) T
func (s *Signal[T]) Peek() T
func (s *Signal[T]) Set(next T)
func (s *Signal[T]) Update(fn func(cur T) T)
func (s *Signal[T]) DevKey(key string) *Signal[T] // Registers key under -tags fwdev; inlined no-op otherwise

type Memo[T any] struct { /* internal */ }
func NewMemo[T comparable](ctx context.Context, fn func(t *Track) T) *Memo[T]
func NewMemoEqual[T any](ctx context.Context, eq func(a, b T) bool, fn func(t *Track) T) *Memo[T]
func (m *Memo[T]) Get(t *Track) T
func (m *Memo[T]) Peek() T

// WatchSync runs IMMEDIATELY and SYNCHRONOUSLY on both SSR and client, re-running in deterministic
// (ownerDepth, creationID) order when tracked dependencies change.
func WatchSync(ctx context.Context, fn func(t *Track))
// Effect runs POST-MOUNT in CSR/hydration (never during SSR; guarded by FW-VET-EFFECT-SSR).
// effCtx is a child Owner disposed before every re-run and on parent disposal.
func Effect(ctx context.Context, fn func(effCtx context.Context, t *Track))
func OnCleanup(ctx context.Context, fn func())
func Batch(ctx context.Context, fn func()) // Scoped to ctx's *rx.Runtime (zero global mutable state!)
```

- **Per-Runtime Scheduler Isolation (`*rx.Runtime`):** Every `app.Mount`, SSR request, and `testkit` instance owns an isolated `*rx.Runtime` (each with its own `mu` lock and flush queue) carried in `ctx` (singleton on single-threaded Wasm). Zero package-global batch/flush state—parallel SSR and `go test -race` + `t.Parallel()` are race-free. `Signal` subscriber lists are mutex-guarded on `!js || !wasm` (lock never held across user callbacks); `Signal.Set` from an `app.Go` goroutine acquires each target runtime's `rt.mu` safely and flushes per runtime without cross-runtime contamination.
- **Explicit `*rx.Track` Safety:** `Track` carries a monotonic generation stamp (`gen uint32`) invalidated immediately when the computation returns. Passing `nil` or an escaped/stale `*Track` to `sig.Get(t)` panics outside `-tags production` with `FW-RX-STALE-TRACK`.

### 3.2 Synchronous Intrusive `Owner` Tree (Zero `context.AfterFunc` Storms)
- Each reactive scope (`Mount`, `Layout`, `Page`, `h.If`/`h.Switch` branch, `h.For` row, `rx.Effect` run, `h.Suspense`, `h.ErrorBoundary`) owns a lightweight `*rx.Owner` (`parent`, `firstChild`, `nextSibling`, `prevSibling`, `depth uint16`, synchronous LIFO `cleanups []func()`, and `onError func(error) bool`).
- `ownerContext` implements `context.Context` directly with an atomic/mutex-guarded lazy `done` channel (if already disposed, returns a shared pre-closed channel with 0 allocations).
- At non-`Owner` root boundaries with a cancellable parent context (`parent.Done() != nil`), `NewRootContext` registers **one** `context.AfterFunc(parent, o.Dispose)` (so HTTP client disconnect cancels SSR) and explicitly unregisters it via `o.stopAfterFunc()` on `Owner.Dispose()` to prevent late disposal callbacks or SSR goroutine leaks. Child `Owner`s spawn **0 goroutines** on creation or teardown.

### 3.3 Glitch-Free 2-Phase Push–Pull Propagation (Versioned & Re-Entrancy Safe)
1. **Versioned Intrusive Edges:** Every `Signal`/`Memo` maintains monotonic `version uint64`; every dependency link is an intrusive doubly-linked edge storing `seenVersion uint64`—providing **O(1) unlink** on disposal and eliminating the `S -> M -> {E1, E2}` diamond drop bug.
2. **Monotonic Push Phase (Zero User Code Runs):** If `eq(old, next)`, return. Increment `version`. Promote direct subscribers to `StateDirty` and transitive subscribers to `StateCheck` (**never downgrade** `Dirty` → `Check`; **never evaluate Memos** during Push). Enqueue leaf effects into the `Runtime` flush heap ordered by **`(ownerDepth ASC, creationID ASC)`**.
3. **Pull & Flush Phase (Early Cutoff + Per-Node Cycle Detection):** Pop minimum `(ownerDepth, creationID)`. Skip if `StateDisposed`. If `StateCheck`, verify upstream deps recursively against `edge.seenVersion`; if unchanged (**early cutoff**), mark `StateClean` and skip. If `StateDirty`, execute with fresh `*Track`, update `seenVersion`, unlink removed deps in O(1). Shallowest `ownerDepth` runs first, disposing dying `h.If` subtrees *before* descendants run (eliminating zombie-child nil panics). Re-entrant `Set` appends to the active flush loop; `Set` inside a `Memo` panics (`FW-RX-MEMO-WRITE`). Cycle detection tracks per-node execution counts within each flush pass via `(rt.flushGen, c.lastFlushGen, c.flushRuns)`: exceeding `maxFlushIterations` (`100` runs of the same node in one flush pass) clears the remaining queue and triggers `FW-RX-CYCLE`.

### 3.4 Keyed Lists, Async Resources, Mutations & Context Injection
```go
type KeyedList[K comparable, T any] struct { /* internal */ }
func NewKeyedList[K, T comparable](initial []T, keyFn func(T) K) *KeyedList[K, T]
func NewKeyedListEqual[K comparable, T any](initial []T, keyFn func(T) K, eq func(a, b T) bool) *KeyedList[K, T]
func (l *KeyedList[K, T]) DevKey(key string) *KeyedList[K, T]
// Separate orderVersion (for h.For) & contentVersion (for All(t) aggregate memos).
// Reads: All(t), Len(t), Get(t, k), IndexOf(t, k), PeekAll(), PeekLen(), Peek(k)
// Writes: SetAll(items), Append(items...), Prepend(items...), InsertAt(idx, item),
//         UpdateKey(k, func(*T)) bool (copies cur before fn so eq works!), RemoveKey(k) (T, bool),
//         MoveKey(k, toIdx), Swap(i, j), Clear()
// Duplicate keys panic outside production (FW-RX-DUP-KEY) and dedupe (last-wins) in prod.

type ResourceState uint8 // ResourceUnresolved, ResourcePending, ResourceReady, ResourceRefreshing, ResourceErrored
type Resource[T any] struct { /* internal */ }
func NewResource[T any](ctx context.Context, fetch func(context.Context) (T, error), opts ...ResourceOption[T]) *Resource[T]
func NewResourceSource[S comparable, T any](ctx context.Context, src Getter[S], fetch func(context.Context, S) (T, error), opts ...ResourceOption[T]) *Resource[T]
// Options: WithKey(string), WithInitial(T), WithKeepPrevious(), WithKeepOnError(), WithThrowError(), WithCodec(rx.Codec)
// A failed load clears Data (ok == false) unless WithKeepOnError is set; the value of another source key is never kept.
// Methods: Get(t) T, Ready(t) (T, bool), Peek() (T, bool), State(t) ResourceState,
//          IsLoading(t) bool, IsReady(t) bool, Err(t) error, Mutate(T), Refetch(), Cancel()
// Prior in-flight fetches auto-cancel + discard stale reqID results.

type ActionConcurrency uint8 // ActionDrop (default), ActionLatest, ActionQueue
type ActionOption interface{ actionOption() }
func WithConcurrency(mode ActionConcurrency) ActionOption
type Action[In, Out any] struct { /* internal */ }
func NewAction[In, Out any](ctx context.Context, fn func(context.Context, In) (Out, error), opts ...ActionOption) *Action[In, Out]
// Methods: Submit(In), IsPending(t) bool, Err(t) error, Value(t) (Out, bool), Reset()

// Context DI (distinct from rpc.WithMiddleware and ActionDef.Bind):
type Key[T any] struct { /* internal */ }
func NewKey[T any]() Key[T]
func Provide[T any](ctx context.Context, k Key[T], v T) context.Context
func Use[T any](ctx context.Context, k Key[T]) (T, bool)
func MustUse[T any](ctx context.Context, k Key[T]) T
```

### 3.5 Signals Created Outside Components (GC, Multi-Runtime & SSR Isolation)
- **Zero-Leak GC:** `Signal` and `KeyedList` have no `Owner` (plain GC-managed values). Doubly-linked subscriber edges unlink in O(1) on `Owner.Dispose()`, so long-lived signals never retain unmounted DOM subtrees.
- **Multi-Runtime Routing:** Every subscriber edge references its `Owner`'s `*rx.Runtime`, routing dirty notifications cleanly per runtime (zero-alloc fast path on single-runtime Wasm/SSR).
- **SSR Cross-Request Isolation:** Package-global mutable signals are **forbidden** in shared/SSR packages (`fw vet` flags `FW-VET-GLOBAL-SIGNAL` outside `//go:build js && wasm`); use `rx.Provide`/`rx.Use` on request `ctx` for request-scoped shared state.

### 3.6 Native Goroutines & True Multi-Core Parallelism (`parallel`)
Raw Go `go func()` runs real goroutines concurrently on 1 thread in `js/wasm` (ideal for async I/O, timers, channels, and `app.Go`). For **true multi-core CPU parallelism** across browser cores with identical native Go semantics (zero bytes linked when unimported, decoupled from `app` via `app.ParallelRunner`):

```go
func NewRegistry() *Registry
func NewPool(reg *Registry, opts ...PoolOption) *Pool // Satisfies app.ParallelRunner; WithMaxWorkers(n), WithWarmWorkers(n), WithCodecRoundTrip(bool)
func Define[In, Out any](reg *Registry, name string, fn func(context.Context, In) (Out, error), opts ...TaskOption) *TaskDef[In, Out]
func DefineStream[In, Out any](reg *Registry, name string, fn func(context.Context, In, func(Out) error) error, opts ...TaskOption) *StreamDef[In, Out]
// TaskOption: parallel.WithCodec(rx.Codec) (zero-reflect; fast-path direct/Transferable for parallel.Bytes, string, primitives)
// PoolOption: parallel.WithCodecRoundTrip(true) enforces wire-codec round-tripping in native Go tests for js/wasm parity.
// Static rules: FW-VET-PARALLEL-CLOSURE (forbids unserialized closure captures across worker tasks) and FW-VET-INIT-DOM (forbids DOM access inside package init()).
// Duplicate or invalid task names panic at registration (FW-PARALLEL-DUP-TASK).

// Execution & fan-out (resolves active *Pool from ctx; falls back to native OS-thread goroutines on !wasm or unmounted):
func (t *TaskDef[In, Out]) Run(ctx context.Context, in In) (Out, error)
func (t *TaskDef[In, Out]) Resource(ctx context.Context, in rx.Getter[In], opts ...rx.ResourceOption[Out]) *rx.Resource[Out]
func Map[In, Out any](ctx context.Context, items []In, task *TaskDef[In, Out], opts ...MapOption) ([]Out, error)
// Preserves input order; empty slice -> nil, nil (0 workers spawned); fail-fast cancels remaining tasks on first error/ctx cancel; MapOption: WithConcurrency(n), WithCollectAll().

// Streaming & reactive delta sync:
func (s *StreamDef[In, Out]) Subscribe(ctx context.Context, in In, onMsg func(Out), onErr func(error)) (stop func())
type ListDelta[K comparable, T any] struct { /* SetAll, Upsert, Remove, Move, Clear */ }
func SyncList[In any, K comparable, T any](ctx context.Context, stream *StreamDef[In, ListDelta[K, T]], req In, dst *rx.KeyedList[K, T], onErr func(error)) (stop func())
// Applies each delta inside rx.Batch(ctx, ...) and cancels automatically on ctx disposal.

type Bytes []byte // Transferable ArrayBuffer on js/wasm (ownership transfers on send; sender slice cleared to prevent post-transfer reuse/races across !wasm & wasm)
type SharedRing struct { /* optional SharedArrayBuffer + Atomics ring buffer; returns FW-PARALLEL-COI-REQUIRED if !crossOriginIsolated */ }
// Pool observability (never silently degrade to main-thread fallback without visibility):
// pool.WorkerCount() int, pool.IsUsingWebWorkers() bool, pool.FallbackReason() string (emits FW-PARALLEL-FALLBACK in dev when falling back)
```

- **Same-Binary Self-Spawning Workers (0 Extra `.wasm` Downloads):**
  - The main tab compiles `app.<hash>.wasm` **once** (`WebAssembly.Module`) and transfers that pre-compiled module to workers booted via the existing same-origin `/_fw/assets/loader.<hash>.js` (~55 lines, `worker-src 'self'`, strict-CSP safe, zero `blob:` URLs).
  - In worker scope (`typeof window === "undefined"` or `WorkerGlobalScope`), `loader.<hash>.js` receives `{type: "fw-init", module, wasmExecURL}`, calls same-origin `importScripts(wasmExecURL)`, and instantiates `module` with `new Go()`. Inside Go, `app.Mount` detects worker scope: if `a.parallel != nil`, it calls `a.parallel.ServeWorker(ctx)` (skipping DOM/router/AgentHub WS setup and posting `{ready: true}`); otherwise it posts `{ready: false, code: "FW-PARALLEL-NO-POOL"}` and exits. Worker panics/crashes forward to the main thread's `app.WithOnError` / crash envelope.
  - Pool spawns lazily on first `parallel` call (default max `min(hardwareConcurrency-1, 4)`, clamped ≥ 1).
  - **Native/Wasm Parity:** `parallel.WithCodecRoundTrip(true)` forces wire-codec serialization/deserialization on native Go `Pool` calls so serialization bugs surface under `go test` rather than only in Web Workers. Static checks `FW-VET-PARALLEL-CLOSURE` and `FW-VET-INIT-DOM` guard against unserialized closure state and `init()` DOM access (because workers execute the same module without `window`/`document`).
- **Hardened Transport (Yoinking & Closing GWC `V5_DOMAIN_WORKER_ASSESSMENT.md` Lessons):**
  1. Correlated request IDs for concurrent in-flight calls + explicit `{ready: true}` handshake before dispatch.
  2. Distinct typed errors (`parallel.ErrWorkerDied`, `parallel.ErrUnknownTask`, `parallel.ErrRejected`, `context.Canceled`) + automatic worker restart with bounded backoff on crash.
  3. Each task runs on its own goroutine inside the worker so `ctx` cancellation interrupts immediately.
  4. Works out-of-the-box on **plain static hosting (GitHub Pages, S3, Netlify) without `COOP`/`COEP`** via `window.__FW_LOADER__` + zero-copy `parallel.Bytes` (`Transferable` `ArrayBuffer`); opt-in `app.WithCrossOriginIsolation()` is **only** required for `SharedRing` (`SharedArrayBuffer` + `Atomics`).
  5. **Closed Reactive Loop:** `parallel.SyncList` and `StreamDef.Subscribe` apply worker deltas directly into main-thread `rx.KeyedList` / `rx.Signal`.
  6. **Observable Fallback:** Automatically falls back to in-process goroutines when Web Workers or `window.__FW_LOADER__` are unavailable (restricted iframes, SSR, or native `go test`), surfaced explicitly via `pool.IsUsingWebWorkers()`, `pool.WorkerCount()`, `pool.FallbackReason()`, and the canonical dev warning `FW-PARALLEL-FALLBACK`. Under TinyGo `-scheduler=none`, `fw build` rejects `parallel` with `FW-BUILD-TINYGO-SCHEDULER`.

---

## 4. HTML Builders, Components, Forms & Built-In XSS Safety (`h`)

### 4.1 Sealed `...h.Item` Surface & Element Catalog
- `h.Node` embeds `h.Item`. Every element builder takes `func(items ...h.Item) h.Node`. **Zero `any`**, **zero dot-imports** (canonical alias `h`), **zero `fmt`/`reflect`**, **zero `web/*` imports**, **zero raw `h.Class(string)`**.
- **Elements:** `Div`, `Span`, `Main`, `Section`, `Article`, `Header`, `Footer`, `Nav`, `Aside`, `H1`–`H6`, `P`, `Strong`, `Em`, `Small`, `Code`, `Pre`, `Blockquote`, `A`, `Img`, `Button`, `Form`, `Input`, `Textarea`, `Select`, `Option`, `OptGroup`, `Label`, `Fieldset`, `Legend`, `Ul`, `Ol`, `Li`, `Table`, `Thead`, `Tbody`, `Tfoot`, `Tr`, `Th`, `Td`, `Dialog`, `Details`, `Summary`, `Canvas`, `Br`, `Hr`, `Time`, `Mark`, `Svg`, `G`, `Path`, `Circle`, `Rect`, `Line`, `Polygon`, `Defs`, `LinearGradient`, `Stop`, `ClipPath`, `ForeignObject`, plus `h.Elem(tag, items...)`, `h.Fragment(items...)`, `h.None()`, `h.WhenItem(cond bool, items...)`, and `h.RawHTML(safe sanitize.SafeHTML)`.
- **SVG Correctness:** Active XML namespace propagates top-down (`<svg>` → `http://www.w3.org/2000/svg`, `<foreignObject>` → HTML). Exact tag/attribute casing (`linearGradient`, `viewBox`, `preserveAspectRatio`) is preserved; `xlink:href` uses `setAttributeNS`; class mutations always use `setAttribute("class", ...)` / `classList.toggle`.

### 4.2 Text, Attributes, Controlled Inputs, Refs & Events
- **Zero-Reflect Text:** `h.T(string)`, `h.Int(int)`, `h.Float(v float64, prec int)`, `h.Text(rx.Getter[string])`, `h.TextInt(rx.Getter[int])`, `h.TextIf(rx.Getter[bool], rx.Getter[string])`. *(Callers needing arbitrary formatting use `h.T(fmt.Sprintf(...))` explicitly so `fw size` tracks `fmt` opt-in.)*
- **Attributes:** `h.ID`, `h.Type`, `h.Href`, `h.Src`, `h.Srcset`, `h.Action`, `h.FormAction`, `h.Poster`, `h.Cite`, `h.UnsafeURL(attr, raw)`, `h.Alt`, `h.Name`, `h.HtmlFor` *(avoids collision with `h.For`)*, `h.Value`, `h.Placeholder`, `h.Role`, `h.TabIndex`, `h.TestID` (`data-testid`), `h.Aria(k, v)`, `h.Data(k, v)`, `h.Attr(k, v)`, `h.BindAttr(k, rx.Getter[string])`, `h.BindBoolAttr(k, rx.Getter[bool])`.
- **Standardized Boolean Attributes:** `Disabled(bool)` / `DisabledIf(rx.Getter[bool])`, `Checked` / `CheckedIf`, `Selected` / `SelectedIf`, `ReadOnly` / `ReadOnlyIf`, `Required` / `RequiredIf`, `Hidden` / `HiddenIf`, `Open` / `OpenIf`, `Multiple` / `MultipleIf`.
- **Controlled Form Bindings:**
  - `h.BindValue(sig *rx.Signal[string])` — mutates DOM `.value` **property** on Wasm; tracks `compositionstart`/`compositionend` so external writes never abort CJK/mobile IME composition and `compositionend` flushes final committed text; checks `el.value != next` before writing to preserve caret.
  - `h.BindChecked(sig *rx.Signal[bool])` — mutates DOM `.checked` property.
  - `h.BindSelect(sig *rx.Signal[string])` — syncs `.value` **after** `<option>` children mount and whenever dynamic options update.
  - *(File inputs live in `web/device`: `device.BindFiles(fn func([]device.File)) h.Item`, preserving 0-byte tree-shaking.)*
- **Element Refs & Post-Mount Hook:**
  ```go
  type Rect struct { Top, Left, Right, Bottom, Width, Height float64 }
  type ScrollOpts struct { Behavior, Block, Inline string }
  func Ref(ref *ElRef) Item
  func OnMount(fn func(ctx context.Context, el *ElRef)) Item // Runs post-mount/hydrate; ctx is owning scope
  // ElRef portable methods (safe no-ops on SSR/unmounted; cleared on Owner disposal):
  // Focus(), Blur(), ScrollIntoView(ScrollOpts), ShowModal(), Close(), Select(), BoundingRect() Rect, IsConnected() bool
  // Wasm-only escape hatch (//go:build js && wasm): JS() (js.Value, bool)
  ```
- **Events (99 Typed DOM Event Helpers + `On`/`OnDocument`/`OnWindow`/`Shortcut`):**
  ```go
  type Event struct { /* internal */ }
  // Portable snapshot accessors:
  //   Core: Type(), Value(), Checked(), DefaultPrevented(), PreventDefault(), StopPropagation()
  //   Keyboard: Key(), Code(), Repeat(), IsComposing(), CtrlKey(), MetaKey(), ShiftKey(), AltKey()
  //   Mouse/Pointer: Button(), Buttons(), Detail(), ClientX/Y(), PageX/Y(), ScreenX/Y(), OffsetX/Y(), MovementX/Y(),
  //                  IsPrimaryButton(), IsMiddleButton(), IsRightButton(), HasButton(mask), PointerID(), PointerType(), Pressure()
  //   Wheel/Touch/Transfer/Scroll/Motion: DeltaX/Y/Z(), DeltaMode(), TouchCount(), DataText(), FilesCount(), DataTypes(), HasFiles(), SetDropEffect(DropCopy|DropMove|DropLink|DropNone), ScrollTop/Left(), PropertyName(), AnimationName()
  //   Input/beforeinput: InputData(), InputType(), IsComposing() (read from the browser event on demand; testkit.EventData.InputData/InputType set them natively)
  // W3C Mouse Button Constants:
  //   MouseButtonPrimary (0), MouseButtonAuxiliary (1), MouseButtonSecondary (2), MouseButtonBack (3), MouseButtonForward (4)
  //   MouseButtonsPrimary (1), MouseButtonsSecondary (2), MouseButtonsAuxiliary (4), MouseButtonsBack (8), MouseButtonsForward (16)
  // Wasm-only escape hatch (//go:build js && wasm): Raw() (js.Value, bool)

  // Zero-arg ergonomic helpers:
  func Click(fn func()) Item                           // Left click
  func DblClick(fn func()) Item                        // Double click
  func RightClick(fn func()) Item                      // Context menu (auto-prevents default; options go on OnRightClick)
  func Submit(fn func()) Item                          // Form submit (auto-prevents default)

  // Typed Event helpers (95 On* functions covering 100% of standard browser DOM events):
  //   Mouse & Right-Click: OnClick, OnDblClick, OnRightClick (auto-prevents default unless AllowDefault()),
  //     OnContextMenu, OnAuxClick, OnMiddleClick (button==1), OnMouseDown, OnMouseUp, OnMouseMove,
  //     OnMouseEnter, OnMouseLeave, OnMouseOver, OnMouseOut, OnWheel
  //   Pointer: OnPointerDown, OnPointerMove, OnPointerUp, OnPointerCancel, OnPointerEnter, OnPointerLeave,
  //     OnPointerOver, OnPointerOut, OnGotPointerCapture, OnLostPointerCapture
  //   Keyboard, Focus & Composition: OnKeyDown, OnKeyUp, OnFocus, OnBlur, OnFocusIn, OnFocusOut,
  //     OnCompositionStart, OnCompositionUpdate, OnCompositionEnd
  //   Form, Clipboard & Drag: OnSubmit (auto-prevents default), OnInput, OnChange, OnBeforeInput, OnFormData,
  //     OnInvalid, OnReset, OnSelect, OnSelectionChange, OnCopy, OnCut, OnPaste,
  //     OnDrag, OnDragStart, OnDragOver, OnDragEnter, OnDragLeave, OnDragEnd, OnDrop
  //   Touch: OnTouchStart, OnTouchMove, OnTouchEnd, OnTouchCancel
  //   Scroll, Motion, Popover & Resource: OnScroll, OnScrollEnd, OnResize,
  //     OnTransitionStart, OnTransitionRun, OnTransitionEnd, OnTransitionCancel,
  //     OnAnimationStart, OnAnimationIteration, OnAnimationEnd, OnAnimationCancel,
  //     OnToggle, OnBeforeToggle, OnClose, OnCancel, OnLoad, OnLoadStart, OnLoadEnd, OnProgress, OnAbort, OnError
  //   HTML Media (<audio>/<video>): OnPlay, OnPause, OnEnded, OnPlaying, OnWaiting, OnSeeking, OnSeeked,
  //     OnTimeUpdate, OnDurationChange, OnLoadedMetadata, OnLoadedData, OnCanPlay, OnCanPlayThrough,
  //     OnRateChange, OnVolumeChange, OnStalled, OnSuspend, OnEmptied
  // Generic & global listeners: On(name, fn, opts...), OnDocument(name, fn, opts...), OnWindow(name, fn, opts...), Shortcut(chord, fn, opts...)
  // Options: h.Prevent(), h.AllowDefault(), h.Stop(), h.Debounce(d), h.Throttle(d), h.Passive(), h.Capture()
  ```
  - **Synchronous Handler Execution & Non-Bubbling Fidelity:** All DOM event handlers execute **synchronously** inside `js.FuncOf` on the browser main thread so `e.PreventDefault()`/`e.StopPropagation()` run in the native browser event tick, the bubble path is computed before dispatch so unmounting an element inside a handler never swallows bubbling events (`CMP-2`), `e.StopPropagation()` finishes remaining handlers on the current element before halting parent propagation, and every non-bubbling DOM event (`mouseenter`, `mouseleave`, `pointerenter`, `pointerleave`, `focus`, `blur`, `scroll`, `scrollend`, `resize`, `invalid`, `reset`, `toggle`, `beforetoggle`, `close`, `cancel`, `load`, `loadstart`, `loadend`, `progress`, `abort`, `error`, and all 18 HTML media events) is dispatched cleanly without silent bubble-delegation drops. Blocking operations or Promise awaits inside DOM event handlers are **forbidden** (`FW-APP-BLOCKING-HANDLER` / `FW-VET-BLOCKING-HANDLER`); offload async work with `app.Go(ctx, ...)` or `rpc.Action.Submit(...)`.

### 4.3 Fine-Grained Control Flow
- `h.If(when rx.Getter[bool], then func(ctx context.Context) h.Node) h.Node` · `h.IfElse` · `h.Unless`
- `h.Maybe[T any](val rx.Getter[*T], render func(ctx context.Context, v rx.Read[T]) h.Node) h.Node` *(only `nil <-> non-nil` mounts/unmounts; value updates preserve DOM focus)*
- `h.Switch[T comparable](target rx.Getter[T], branches ...h.CaseBranch[T]) h.Node` with `h.Case[T](val T, render)`, `h.CaseAny[T](vals []T, render)`, `h.Default[T](render)`
- `h.For[K comparable, T any](list *rx.KeyedList[K, T], render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node) h.Node` *(LIS minimal DOM moves; hydration keys derive from zero-`reflect` `h.KeyString` supporting primitives and `interface{ KeyString() string }` / `interface{ String() string }`; since v1.8.0 any other comparable key, such as a struct, is interned, so `FW-FOR-UNSTRINGABLE-KEY` is no longer raised)*
- `h.ForSlice[K comparable, T any](items rx.Getter[[]T], key func(T) K, eq func(T, T) bool, render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node) h.Node`
- `h.Await[T any](res *rx.Resource[T], render func(ctx context.Context, v rx.Read[T]) h.Node) h.Node` *(Suspense boundary coordinator: executes `render` only once resolved; never passes zero-value `*T`)*
- `h.Suspense(fallback h.Node, child func(ctx context.Context) h.Node) h.Node`
- `h.ErrorBoundary(fallback func(err error, reset func()) h.Node, child func(ctx context.Context) h.Node) h.Node`
- `h.Portal(targetSelector string, child func(ctx context.Context) h.Node) h.Node` *(CSR-only by default—SSR emits `<!--$portal:N-->` anchor unless `app.PortalSlot(id)` is declared; inherits logical `ctx`/`Provide`/`ErrorBoundary`; falls back to `document.body` with dev warning if target missing. **DOM-Tree Event Semantics:** delegated events follow the physical DOM `parentNode` chain, so portaled modals do **not** bubble DOM events to logical Go ancestors—unlike React synthetic portals.)*

### 4.4 Component & Props Convention
- **Stateless:** `func Badge(ctx context.Context, p BadgeProps, extra ...h.Item) h.Node`
- **Stateful:** `type Clicker struct { ... }` with `NewClicker(ctx, props)` + `func (c *Clicker) View(ctx context.Context) h.Node` (satisfies `router.Component`).
- **Prop Reactivity Contract:** `T` (static) · `rx.Getter[T]` (canonical reactive read-only prop) · `rx.Read[T]` (when `.Peek()` is also needed) · `*rx.Signal[T]` (explicit two-way binding) · `func(...)` (callback) · `...h.Item` / `h.Node` / `func(context.Context) h.Node` (children & slots).

### 4.5 Built-In XSS & Injection Defenses (Default-On)
- **URL & `srcset` Sanitization:** `h.Href`, `h.Src`, `h.Action`, `h.FormAction`, `h.Poster`, `h.Cite`, and `h.Attr`/`h.BindAttr` targeting URL attributes trim whitespace and strip embedded ASCII control characters (`\t`, `\n`, `\r`, `< 0x20`, `0x7f`) before scheme inspection, allowing **only** `http:`, `https:`, `mailto:`, `tel:`, and relative URLs (`/`, `./`, `../`, `#`, `?`). Disallowed schemes (`javascript:`, `vbscript:`, `data:`) rewrite to `about:blank` + log `FW-SEC-UNSAFE-URL` (`h.UnsafeURL` explicit opt-in audited by `fw vet`). `h.Srcset` / `sanitize.Srcset` validates every comma-separated candidate URL and descriptor (`1x`/`100w`).
- **Blocked Attributes & Dangerous Elements:** `h.Attr`/`h.BindAttr`/`h.BindBoolAttr` reject `on*` event handler names, `srcdoc`, and `style` (enforcing `css.Style` / `css.Bind*` under Strict CSP), and `h.Elem` rejects dangerous tags (`script`, `iframe`, `object`, `embed`, `base`, `meta`, `applet`, `frame`, `frameset`)—panicking in dev (`FW-SEC-UNSAFE-ATTR`) and dropping in prod; audited by `fw vet`.
- **Raw HTML Boundary (`sanitize.HTML`):** `h.RawHTML` accepts only `sanitize.SafeHTML`. Built-in `sanitize.HTML(raw, policy)` is a **zero-dependency strict safe-subset HTML allowlist tokenizer/sanitizer**: it intentionally rejects foreign-content namespaces (`<svg>`, `<math>`) as well as `<script>`, `<style>`, `<iframe>`, `<object>`, `<embed>`, `<template>`, `<noscript>`, and inline `style` attributes to neutralize mutation XSS (mXSS) without external HTML5 tree-parser dependencies. Applications requiring arbitrary full HTML5 DOM parsing or safe SVG sanitization can compose `golang.org/x/net/html` or the browser Sanitizer API before wrapping with `sanitize.TrustedHTML`.
- **Markdown without raw HTML (`content/markdown`):** `Nodes(ctx context.Context, src []byte, opts ...Option) (h.Node, Meta, error)` and `Live(ctx context.Context, src rx.Getter[string], opts ...Option) h.Node` build elements in native and `js/wasm` builds, from the parser that `Render` uses; HTML in the source is text and every destination passes `sanitize.URL`. `Live` MUST keep the elements of blocks that did not change when its source grows. `Loader` and `Page` are native-only. Options: `WithHeadingLevel`, `WithImages(ImagesInline | ImagesAsLinks)`, `WithIDPrefix`, `WithBareLinks`, `WithCodeLabel`, `WithImageSize`, `WithExcerptLength`, `WithWordsPerMinute`.

---

## 5. Compile-Checked Typed CSS (`css`)

### 5.1 7-Layer Deterministic Cascade Ladder & 64-Bit Hashing
`<style data-fw-css nonce="...">` declares the explicit CSS Cascade Layer ladder—including pre-declared `fw-when.p0..p7` and `fw-when-state.p0..p7` priority sublayers—at the top (`css.LayerPrelude`):
```css
@layer fw-reset, fw-tokens, fw-base, fw-base-state, fw-when, fw-when.p0, fw-when.p1, fw-when.p2, fw-when.p3, fw-when.p4, fw-when.p5, fw-when.p6, fw-when.p7, fw-when-state, fw-when-state.p0, fw-when-state.p1, fw-when-state.p2, fw-when-state.p3, fw-when-state.p4, fw-when-state.p5, fw-when-state.p6, fw-when-state.p7, fw-disabled;
```
- **Single Canonical Constructor:** `css.Style(rules ...css.Rule) css.Sheet`. `css.Sheet` implements both `h.Item` and `css.Rule`.
- **64-Bit Rule Hashes:** Deterministic 64-bit FNV-1a hashes (`fw-<16-hex>`, all 64 bits). Accidental collisions are negligible at scale. Development builds detect them: when two different rule sets hash to one class name, `Sink` panics with the coded error `FW-CSS-CLASS-COLLISION`; production builds perform no collision check and `Sink` keeps the first rule seen for a hash.
- **Collision-Free Merging & Pre-Declared Sublayers:** Multiple static `css.Style` items on one element merge declarations last-write-wins into a single class in `@layer fw-base` (pseudo states in `fw-base-state`). `css.When` emits to `@layer fw-when` (nested `Hover`/`Focus` in `fw-when-state`); >1 `css.When` on one element resolves in deterministic source order via the pre-declared priority sublayers `fw-when.p0..p7` / `fw-when-state.p0..p7` (preventing runtime `insertRule` from ever locking sublayers in reverse cascade order). `css.Disabled(...)` always emits to `@layer fw-disabled`.
- **External CSS Safety:** Unlayered `<link rel="stylesheet">` beats all `@layer` rules in CSS; always load external resets/themes via `css.ImportLayered(url, css.LayerReset)`.

### 5.2 Regular Naming, Reactive Custom Properties, Security & Strict-CSP Runtime
- **Naming:** `DisplayFlex`, `FlexCol`, `WidthFull`, `MaxWidth`, `MinHeightScreen`, `Padding`/`PaddingX`/`PaddingY`, `Margin`, `Gap`, `FontSizeXS..5XL`, `FontMedium`/`FontBold`, `Color`, `Bg`, `Border`, `BorderColor`, `Radius`, `Shadow`, `Opacity`, `CursorPointer`, `TransitionAll`, `SROnly`, `ViewTransitionName`, `Var("--x")`.
- **Variants:** `Hover`, `Active`, `Focus`, `FocusVisible`, `FocusWithin`, `Disabled`, `Dark`, `ReducedMotion`, `Before`, `After`, `AttrSel`, `Media`, `Container`, `Keyframes`.
- **Strict-CSP Reactive Custom Properties:** `css.BindPx`, `css.BindPercent`, `css.BindProp` write via CSSOM `el.style.setProperty(...)` on client and emit initial values into `<style data-fw-css nonce="...">` as `[data-fw="N"]{--x:10px}` on SSR (zero inline `style="..."`). Names validated against `^--[a-zA-Z0-9_-]+$` (manual ASCII check, zero `regexp` import); `BindProp` & `RawDecl` reject `;`, `{`, `}`, `</style`, unbalanced quotes, and `url(` by default; SSR escapes `</` across all rules.
- **Declaration Lists:** `css.Decls("display: grid; gap: var(--s3)")` returns one `css.Rule` from a declaration list. Property names must be in a built-in table of CSS properties or be `--custom` names; values pass the `RawDecl` checks. Malformed input panics with `FW-CSS-BAD-DECL` (or `FW-SEC-RAW-CSS-ESCAPE` for an unsafe value). `fw vet` does not flag it.
- **Auditable Escape Hatches:** `css.RawDecl(prop, val)` and `css.UnsafeExternalClass("language-go")` (reported by `fw vet`).
- **Runtime Emission:** Seeds dedup set in **1 read** from `__fw_boot.css` hashes; inserts new rules via CSSOM `styleEl.sheet.insertRule(...)` on the nonced `<style data-fw-css>`.

### 5.3 Canonical `css` Signatures
```go
type Length string
func Px(v float64) Length; func Rem(v float64) Length; func Pct(v float64) Length
func Em(v float64) Length; func Vw(v float64) Length; func Vh(v float64) Length
func Var(name string) Length

type Sheet interface { h.Item; Rule }
type GlobalRule interface{ globalRule() } // Attached via app.WithGlobalCSS(rules...)

func Style(rules ...Rule) Sheet
func When(cond rx.Getter[bool], rules ...Rule) h.Item
func BindPx(varName string, fn rx.Getter[float64]) h.Item
func BindPercent(varName string, fn rx.Getter[float64]) h.Item
func BindProp(varName string, fn rx.Getter[string]) h.Item

func Reset(rules ...Rule) GlobalRule
func RootVars(vars ...VarDecl) GlobalRule
func Theme(selector string, vars ...VarDecl) GlobalRule
func FontFace(ff FontFaceDef) GlobalRule
func ImportLayered(url string, layer Layer) GlobalRule
func Keyframes(name string, stops ...KeyframeStop) GlobalRule
func Global(layer Layer, selector string, rules ...Rule) GlobalRule // selector rules in a cascade layer (#41)
func GlobalMedia(layer Layer, query, selector string, rules ...Rule) GlobalRule
```

---

## 6. App Shell, Pure-Go `syscall/js` DOM, Hydration, Streaming SSR & Security (`app`)

### 6.0 Canonical `app` API Block
```go
// Shared API (compiles on js/wasm and !wasm — zero net/http imports):
type App struct { /* internal; implements rpc.Registrar on !wasm */ }
type Option interface{ appOption() }
type DocumentFunc func(ctx context.Context, slots DocumentSlots) h.Node
type DocumentSlots struct {
    Lang        string // Resolved i18n BCP-47 tag (default "en")
    Dir         string // "ltr" | "rtl"
    Head        h.Node // Merged head.* tags + <meta name="fw-build">
    Styles      h.Node // Nonced <style data-fw-css nonce="..."> + css.ImportLayered
    Preloads    h.Node // <link rel="preload" as="fetch" crossorigin> for app.<hash>.wasm
    Body        h.Node // <div id="<rootID>" data-fw-root="<rootID>">...SSR shell...</div>
    BootScripts h.Node // <script id="__fw_boot"> + external wasm_exec + loader (fw dev injects <meta name="fw-dev"> so loader pulls /_fw/dev/client.js)
    Nonce       string // Per-request 128-bit CSP nonce (empty on CSR)
}
type PanicError struct { Value any; Stack []byte }
func (e *PanicError) Error() string; func (e *PanicError) Unwrap() error

// Structural interface decoupling app from parallel (0 bytes linked if parallel is unused).
type ParallelRunner interface {
    BindRuntime(ctx context.Context) context.Context
    ServeWorker(ctx context.Context) error
    Close() error
}

func New(mux *router.Mux, opts ...Option) *App
func WithRouter(mux *router.Mux) Option             // Attach router.Mux to app.Mount("#app", nil, app.WithRouter(mux)) or app.New
func WithOnMount(fn func(ctx context.Context)) Option // Post-mount/hydrate callback (e.g. app.WithOnMount(devtools.Install))
func WithRPC(reg *rpc.Registry) Option
func WithParallel(p ParallelRunner) Option          // e.g. app.WithParallel(parallel.NewPool(shared.Pool, ...))
func WithDocument(fn DocumentFunc) Option           // Defaults to app.DefaultDocument
func WithGlobalCSS(rules ...css.GlobalRule) Option  // Reset, RootVars, Theme, FontFace, Keyframes, ImportLayered
func WithOnError(fn func(ctx context.Context, err error)) Option
func WithI18n(cfg i18n.Config) Option
func WithFlags(provider flags.Provider) Option
func DefaultDocument(ctx context.Context, s DocumentSlots) h.Node
func PortalSlot(id string) h.Node                   // Declares SSR-capable portal target in DocumentFunc
func Go(ctx context.Context, fn func(context.Context)) // Non-blocking panic-contained goroutine bound to ctx (skips if ctx.Err()!=nil or Owner disposed; uses runtime.Stack)

// Client mount (//go:build js && wasm):
// In window scope: hydrates (if matching data-fw-root exists) or mounts into selector (e.g. "#app"),
// blocking on an internal shutdownCh until disposed (hot-swap or MountContext cancel).
// In Web Worker scope: delegates directly to a.parallel.ServeWorker(ctx) without touching DOM/router.
// Under TinyGo -scheduler=none: returns cleanly after wiring callbacks (no channel block).
func (a *App) Mount(selector string) error
func (a *App) MountContext(ctx context.Context, selector string) error
func Mount(selector string, root func(context.Context) h.Node, opts ...Option) error // Mount single component (app.Mount("#app", MyApp)) or router (app.Mount("#app", nil, app.WithRouter(mux)))

// Server-only API (//go:build !js || !wasm — strictly excluded from client .wasm):
type HandlerOption interface{ handlerOption() }
type ServerOption interface{ serverOption() }
type RollingDeployOption interface { HandlerOption; ServerOption }
type SSRMode uint8 // SSRStream (default), SSRBuffered, SSRCSR
type COEPMode uint8 // COEPCredentialless (default), COEPRequireCorp
type RenderResult struct { Status int; Headers http.Header; HTML string; CSS string; BootJSON []byte }
type Observer interface {
    OnRenderStart(ctx context.Context, path string, streaming bool) context.Context
    OnRenderEnd(ctx context.Context, status int, dur time.Duration, err error)
}

func (a *App) Handler(opts ...HandlerOption) http.Handler
func (a *App) RenderToString(ctx context.Context, r *http.Request) (RenderResult, error)
func (a *App) RenderToStream(ctx context.Context, w http.ResponseWriter, r *http.Request) error

func WithAssets(fsys fs.FS) HandlerOption                   // Auto-strips single "dist/" root; reads fw-manifest.json
func WithSSRMode(mode SSRMode) HandlerOption                // Overrides fw.json features.ssrMode
func WithCSPNonce(fn func(*http.Request) string) HandlerOption
func WithCrossOriginIsolation(mode ...COEPMode) HandlerOption // Emits COOP: same-origin + COEP: credentialless (or require-corp) for SharedArrayBuffer
func WithImagePreviews() HandlerOption                      // Adds img-src 'self' blob: to the CSP so h.ImagePreview can show a dropped or pasted image; the default policy has no img-src
func WithSSRDeadline(d time.Duration) Option                // App option: SSR deadline counted from the start of the render, so WithSSRAdmission queue time comes out of what loaders get; 0 (default) adds none
func WithSSRObserver(fn func(SSRAdmissionEvent)) Option     // App option: one event per rendered route with Queue, Loader, FirstByte and Outcome (SSRAdmitted, SSRRejected, SSRCancelled); never called under a lock
func WithSSRShellFallback(skipPatterns ...string) Option   // App option: a GET/HEAD rejected by SSR admission (or whose SSR deadline expires queued) gets the data-free client-render shell with Cache-Control: no-store instead of 503; listed route patterns keep the 503; observer outcome SSRShell
// An SSRAdmission may additionally implement AcquireContext(ctx, pattern) (context.Context, func(), error); its context reaches route loaders and render work, with release called when the render ends.

// h (previews of dropped or pasted files; sanitize.URL still rejects string blob:/data: URLs)
type PreviewURL struct{ /* unexported */ }                   // Sealed: only created from a file the framework holds; zero value (always on native) renders no src
type PreviewSource interface{ JSBlob() (any, bool) }         // Satisfied by h.EventFile and device.File
func NewPreviewURL(ctx context.Context, src PreviewSource) PreviewURL // createObjectURL once; revokeObjectURL when the rx.Owner in ctx is disposed; zero without an owner
func (f EventFile) PreviewURL(ctx context.Context) PreviewURL        // = NewPreviewURL(ctx, f); device.File has the same method
func (p PreviewURL) IsZero() bool
func SrcPreview(p PreviewURL) Item                                    // src attribute; nil for the zero value
func ImagePreview(p PreviewURL, alt string, opts ...ImageOption) Node // <img> showing p
func WithTrustedOrigins(origins ...string) HandlerOption
func WithStreamTimeout(d time.Duration) HandlerOption       // Default 15s
func WithPreWasmStreamSwap() HandlerOption
func WithPWA(cfg pwa.ServerConfig) HandlerOption            // Serves /manifest.webmanifest & /sw.js only when enabled
func WithLogger(l *slog.Logger) HandlerOption
func WithHealthChecks(livePath, readyPath string) HandlerOption
func WithObserver(obs Observer) HandlerOption

func NewServer(addr string, handler http.Handler, opts ...ServerOption) *http.Server
func ListenAndServe(addr string, handler http.Handler, opts ...ServerOption) error
func ListenAndServeContext(ctx context.Context, addr string, handler http.Handler, opts ...ServerOption) error
func WithDebugAddr(addr string) ServerOption                // e.g. "127.0.0.1:6060" for /debug/pprof
func WithShutdownTimeout(d time.Duration) ServerOption      // Default 15s
func WithPreviousAssets(fsys fs.FS) RollingDeployOption     // Fallback for rolling-deploy .wasm/.js/.css/.br/.gz/.zst assets
func WithBuildVersion(version string) RollingDeployOption   // Emits X-FW-Build and enforces build-version tolerance
func WithToleratedBuildVersions(versions ...string) RollingDeployOption // Tolerated previous X-FW-Build versions before 426
```

### 6.1 Pure-Go DOM Runtime, Architecture Reversals & Security Boundaries
- **Cached Bound Methods & Pure-`syscall/js` Fallback:** Pre-binds `document.createElement`, `createElementNS`, `createTextNode`, `createComment`, `createDocumentFragment`, `createTreeWalker` via `syscall/js`, serving as the authoritative fallback path whenever `window.__FW_DOM__` is unavailable or `template.innerHTML` is blocked by Trusted Types.
- **Reversal #1 — `window.__FW_DOM__` Strict-CSP JS Command-Buffer Bridge:** GoWebFrameWerks revised its original "zero custom JS in the DOM runtime" thesis after real Chromium profiling showed 400 individual `syscall/js` crossings took `12.7 ms` vs `1.0 ms` Blink layout (and `PRIM_TEXT_MS = 6.5 ms`, `PRIM_ATTR_MS = 12.7 ms`, `CORE_LIST_MS = 14.5 ms` in `bench/vs-react`). `loader.<hash>.js` now includes a compact (~65-line command-buffer dispatch + batch map), Strict-CSP-safe (`script-src 'self' 'wasm-unsafe-eval'`, zero `eval`, zero `new Function`, zero synthetic `data-*`) JS command-buffer bridge (`window.__FW_DOM__`), while preserving a tested pure-`syscall/js` fallback when absent. Maintaining both paths introduces an explicit **dual-path testing obligation**: CI and browser tests must exercise both the `window.__FW_DOM__` fast path and the pure-`syscall/js` fallback path.
- **Reversal #2 — `template.innerHTML` `serializeElement` Escaping Security Boundary:** Fast-mount HTML serialization (`serializeElement` / `serializeFastElementHTML`) is a formal XSS security boundary—replacing the earlier pure-`createElement` assumption for bulk mounts—guarded by strict ASCII tag and attribute validation (`isValidFastTag`, `isValidFastAttr`, rejecting `script`, `style`, `iframe`, `object`, `embed`, `base`, `meta`, `applet`, `frame`, `frameset`, `on*`, `srcdoc`, and `style`), `sanitize.URL`/`sanitize.Srcset`, HTML escaping (`writeFastEscapedText`, `writeFastEscapedAttr`), and the dedicated `FuzzFastMountSerializeHTML` CI fuzz target (with automatic fallback to pure DOM `createElement` if Trusted Types rejects `template.innerHTML`).
- **Pure-Go Root Event Delegation & Non-Bubbling Events:** Registers **1** `js.FuncOf` per `(domEvent, capture)` pair on `document` (supporting both bubbling and `h.Capture()` capture-phase delegation), dispatching along the physical DOM `parentNode` chain via `__fwEv` slots (`map[uint32]*elementEventSlot`) with synthetic `StopPropagation()`. Maps `focus`/`blur` via `focusin`/`focusout`; attaches owner-cleaned direct element listeners (and supports capture-phase delegation on root) for non-bubbling events (`close`, `cancel`, `invalid`, `scroll`, `load`, `error`, `toggle`, `mouseenter`/`mouseleave`, `pointerenter`/`pointerleave`, `reset`, media events). Delegated events follow the **DOM tree** (not the logical Go parent tree), so events inside `h.Portal` do not bubble to logical ancestors outside the portal target. All handlers execute **synchronously** inside `js.FuncOf` so `e.Prevent()`/`e.Stop()` run in the native tick; async work uses `app.Go(ctx, ...)` or `rpc.Action.Submit(...)`. All runtime-level listeners (`document` delegators, direct listeners, `MutationObserver`, shared `rAF`, `popstate`/`storage`/`online`, root `AbortController`) register cleanup on `rootOwner` for leak-free teardown.

### 6.2 Wire Formats: `__fw_boot` & Hierarchical Scoped Hydration
- **Canonical `__fw_boot` v1 JSON Schema** (`<script type="application/json" id="__fw_boot">`):
  ```json
  {
    "v": 1,
    "build": "a1b2c3d4e5f6",
    "config": {"viewTransitions": true, "hashMode": false},
    "route": {"pattern": "/users/{id}", "path": "/users/42", "status": 200, "params": {"id": "42"}, "loaders": {"page": {}}},
    "resources": {"r:1": {"state": "ok", "data": {}}},
    "css": ["f1e2d3c4b5a6"],
    "locale": "en-US",
    "flags": {"dark_nav": true}
  }
  ```
  - Mandatory HTML-safe JSON escaping (`<`→`\u003c`, `>`→`\u003e`, `&`→`\u0026`, U+2028/U+2029) across both `json/v1` and `json/v2` to prevent `</script>` XSS breakout.
  - On `build` mismatch between `__fw_boot` and Wasm binary: log `FW-HYDRATE-VERSION-SKEW` and fall back cleanly to CSR mount.
- **Hierarchical Scoped Hydration Markers:** Every control-flow boundary forks a scoped prefix (`2.0`, `2.1`, or `2:K:<url-escaped-key>` for `h.For`), with `data-fw-root="<id>"` on mount containers. Dynamic elements carry `data-fw="<scope>"`; dynamic ranges carry `<!--$<scope>-->...<!--/<scope>-->` (`h.For` items: `<!--$<scope>:K:<key>-->...<!--/<scope>:K-->`).
  - **RCDATA/RAWTEXT & Table Safety:** Never emit comments inside `<textarea>`, `<title>`, `<option>`, `<style>`, or `<script>`—bind via parent `data-fw`. `fw vet` and dev runtime enforce explicit `h.Tbody` inside `h.Table`.
  - **Resilient Hydration:** Single O(N) `TreeWalker` index pass, tag-name verification, empty text slot insertion when `open.nextSibling == close`, live user `<input>` adoption (`el.value != el.defaultValue` / `el.checked != el.defaultChecked`) **before** initial `BindValue` effect runs, and scoped subtree fallback in **both dev and prod** (boundary `2` recovers without breaking sibling `3`).

### 6.3 Streaming SSR Protocol (`app.RenderToStream`)
- **2-Pass Shell → Document Order:** Guards → blocking `router.Loaded` loaders → shell render (collecting `head.*` tags, `css` rules, `i18n` locale) → `DocumentFunc(ctx, slots)` → HTTP status & `<head>` flush (guaranteeing real `404`/`302`/`500` status codes and complete SEO `<title>`/`<meta>`).
- **Deferred Chunks:** `h.Suspense` + `h.Await(res)` flush fallback HTML immediately, then stream before `</body>` via `http.ResponseController.Flush()` (default `15s` `WithStreamTimeout`):
  1. `<script type="application/json" data-fw-css-chunk="N">[{"hash":"...","layer":"fw-base","rule":"..."}]</script>` (applied via CSSOM `sheet.insertRule`, strict-CSP safe).
  2. `<script type="application/json" data-fw-res="r:1">{"state":"ok","data":{}}</script>`.
  3. `<template data-fw-chunk="N">...HTML...</template>` (or `data-fw-err="N"` + sanitized error JSON).
  4. An empty comment that ends the frame. The browser parses a response as it arrives, so a node is used only once a later sibling exists or the document has ended.
- **Swap Modes:** Default **Zero-JS Wasm Mode** boots Wasm early (`async`), hydrates shell, and runs pure-Go `MutationObserver` on `document.body`; opt-in **`app.WithPreWasmStreamSwap()`** emits a tiny (~15-line) CSP-nonced swapper for instant pre-Wasm visual swaps.

### 6.4 Strict CSP, Error Containment & Server Hardening
- **Strict CSP Baseline:** `default-src 'self'; script-src 'self' 'nonce-<128bit>' 'wasm-unsafe-eval'; style-src 'self' 'nonce-<128bit>'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'`. Wasm (and same-binary `parallel` workers) boot via external fingerprinted `/_fw/assets/loader.<hash>.js` (zero inline boot JS, zero `blob:` worker URLs). Opt-in `app.WithCrossOriginIsolation(mode...)` emits `Cross-Origin-Opener-Policy: same-origin` and `Cross-Origin-Embedder-Policy: credentialless` by default (preserving third-party no-cors images/assets; `COEPRequireCorp` opt-in for older Safari, noting that third-party resources without `CORP` headers will be blocked).
- **Unified Crash Containment:** All panics (render, reactive flush, event handler, `app.Go`) wrap in `*app.PanicError{Value, Stack}` (stack redacted in prod, forwarded to `app.WithOnError`) and walk `rx.Owner.onError` to the nearest `h.ErrorBoundary`. Flush recovers per-node, resets batch depth via `defer`, disposes the errored subtree, and keeps sibling subtrees alive.
- **HTTP Server Defaults (`app.NewServer` / `app.ListenAndServe`):** `ReadHeaderTimeout: 5s`, `ReadTimeout: 15s`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `WriteTimeout: 0` with per-request `http.ResponseController.SetWriteDeadline(30s)` on non-streaming routes, graceful `SIGINT`/`SIGTERM` shutdown, plus default headers `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, and `Cross-Origin-Resource-Policy: same-origin` on `/_fw/rpc/*`.
- **Rolling-Deploy Asset Retention & Version Tolerance (`app/rolling_deploy_native.go`):** `WithPreviousAssets(fsys)` retains previous-build hashed static assets (`.wasm`, `.js`, `.mjs`, `.css`, `.br`, `.gz`, `.zst`) as a fallback when a request hits replica B for an asset emitted by replica A. `WithBuildVersion(v)` + `WithToleratedBuildVersions(prev...)` emit `X-FW-Build` on responses and return `426 Upgrade Required` (with `X-FW-Build`, `X-FW-Reload-Max: 1`, and `Retry-After`) on `/_fw/rpc/*` and `/api/*` **only** when an incoming `X-FW-Build` matches neither the active build nor any tolerated previous build, breaking reload loops across alternating replicas.

---

## 7. Stdlib-Aligned Router & Nested Layouts (`router`)

```go
type Component  interface { View(ctx context.Context) h.Node }
type PageFunc   func(ctx context.Context, rc *Context) h.Node
type LayoutFunc func(ctx context.Context, rc *Context, outlet h.Node) h.Node
type GuardFunc  func(ctx context.Context, rc *Context) GuardResult
type Location   struct { Path, RawQuery, Hash, Pattern string; Params map[string]string }

func New(opts ...MuxOption) *Mux                             // WithHashMode(), WithViewTransition(), WithA11yFocus()
func (m *Mux) Handle(pattern string, page PageFunc, opts ...RouteOption)
func (m *Mux) HandleIndex(page PageFunc, opts ...RouteOption) // Canonical group root (no trailing-slash loop)
func (m *Mux) Prefix(prefix string, fn func(r *Mux))
func (m *Mux) Layout(layout LayoutFunc, fn func(r *Mux), opts ...RouteOption) // Orthogonal to Prefix!
func (m *Mux) NotFound(page PageFunc)
func (m *Mux) ErrorPage(fn func(ctx context.Context, rc *Context, err error) h.Node)

func Page(ctor func(context.Context, *Context) Component) PageFunc
func Loaded[T any](loader func(context.Context, *Context) (T, error), page func(context.Context, *Context, rx.Read[T]) h.Node) PageFunc
func LoadedPage[T any](loader func(context.Context, *Context) (T, error), ctor func(context.Context, *Context, rx.Read[T]) Component) PageFunc
func WithGuard(fn GuardFunc) RouteOption; func KeepAlive() RouteOption; func RevalidateOnQuery(keys ...string) RouteOption

func From(ctx context.Context) *Context
func Link(href string, items ...h.Item) h.Node // Auto aria-current="page", respects Ctrl/Cmd/middle-click/_blank/download
func LinkWith(href string, opts LinkOptions, items ...h.Item) h.Node // LinkOptions{ActiveClass, MatchPrefix, NoStickyQuery, MergeQuery}; zero value is Link (#29)
func Active(ctx context.Context, path string, exact bool) rx.Getter[bool]
func OnBeforeLeave(ctx context.Context, guard func(to Location) bool)
// Context methods: PathValue(t, k), PeekPathValue(k), Path(t), Location(t), Query(t, k), PeekQuery(k),
//                  QueryAll(t, k), Navigate(to, opts...), SetQuery(k, v, opts...), Back(), Forward(), IsNavigating(t)
// NavOptions: WithReplace(), WithScroll(bool), WithoutStickyQuery(), WithMergeQuery()
// SetQuery keeps the scroll position unless WithScroll(true) is given
```

- **Flattened Global `ServeMux` Table & Trailing-Slash Delta:** All `Layout` and `Prefix` groups compile into **one global Go 1.22+ `ServeMux`-precedence table** attaching each leaf's `[layouts, guards]` chain—panicking on cross-layout conflicts and rejecting HTTP method/host prefixes. **Intentional `net/http.ServeMux` Delta:** unlike `net/http.ServeMux` (where `/dashboard/` registers a subtree wildcard), `router.Mux` folds trailing slashes canonically (`/dashboard/` → `/dashboard`, while `/` stays catch-all and `/{$}` is exact root) so SPA group roots never trigger trailing-slash redirect loops; covered by `FuzzParsePatternAndMatch` + `FuzzSafeLocalRedirect` and differential alignment checks against `net/http.ServeMux` for non-trailing-slash patterns.
- **Guards & Safe Redirects:** Guards run **before** mounting the guarded layout/page. Return `router.Allow()`, `router.SafeLocalRedirect(target, fallback, status)` (rejects `//`, `\`, cross-origin), `router.ExternalRedirect(url, status)` (`location.replace` on CSR / `http.Redirect` on SSR), or `router.Deny(err)` (`403 Forbidden`, or `err.(interface{ HTTPStatus() int }).HTTPStatus()`—implemented by `*rpc.StatusError` without importing `rpc`). Max redirect depth **8** (`FW-ROUTER-REDIRECT-LOOP`); CSR guard redirects use `history.replaceState`.
- **Targets Without a Path:** `Navigate`, `Link` (the `href` too, in SSR and as the location changes) and `Prefetch` resolve `?query`, `#fragment` and the empty target against the current location, which is that of the page being built inside a page function. The query replaces the current one; `WithMergeQuery()` / `LinkOptions.MergeQuery` merge it. `SafeLocalRedirect` still accepts only targets that start with `/`.
- **Navigation, Param Lifecycle & Scroll:** Monotonic `navID` + cancellable `navCtx` discard stale async loads. Default remount key is route + path params (query-only changes do **not** remount inputs). `KeepAlive()` keeps the page mounted across param changes; `RevalidateOnQuery(keys...)` refreshes `Loaded`'s `rx.Read[T]` in place. `history.scrollRestoration = "manual"` persists `{x, y}` per history index and restores post-commit. `WithHashMode()` is strictly **CSR-only** (mutually exclusive with SSR).

---

## 8. Zero-Codegen Typed RPC (`rpc`)

### 8.1 Canonical Signatures (Acyclic via `rpc.Registrar` & `rx.Codec`)
```go
type Registrar interface { RPCRegistry() *Registry } // Implemented by *app.App (//go:build !js || !wasm) and *rpc.Registry
type Procedure[In, Out any] interface { procedure(); Name() string }
type Codec = rx.Codec

type QueryDef[In, Out any] struct { /* implements Procedure[In, Out] */ }
type ActionDef[In, Out any] struct { /* implements Procedure[In, Out] */ }
type StreamDef[In, Out any] struct { /* internal */ }

func NewRegistry() *Registry
func Query[In, Out any](reg *Registry, name string, opts ...QueryOption) *QueryDef[In, Out]
func Action[In, Out any](reg *Registry, name string, opts ...ActionOption) *ActionDef[In, Out]
func Stream[In, Out any](reg *Registry, name string, opts ...StreamOption) *StreamDef[In, Out]

// Client & SSR calls:
func (q *QueryDef[In, Out]) Call(ctx context.Context, in In) (Out, error)
func (q *QueryDef[In, Out]) Resource(ctx context.Context, in rx.Getter[In], opts ...rx.ResourceOption[Out]) *rx.Resource[Out]
func (q *QueryDef[In, Out]) Invalidate(ctx context.Context, keys ...In) // 0 keys = invalidate all entries for q
func (a *ActionDef[In, Out]) Call(ctx context.Context, in In) (Out, error)
func (a *ActionDef[In, Out]) Bind(ctx context.Context, opts ...rx.ActionOption) *rx.Action[In, Out] // Wraps action in client *rx.Action state handle bound to ctx's Owner
func (s *StreamDef[In, Out]) Subscribe(ctx context.Context, in In, onMsg func(Out), onErr func(error)) (cancel func())

// Server registration (//go:build !js || !wasm):
type Call struct { Name string; Kind ProcedureKind; IsSSR bool; RequestID string; Headers http.Header; RemoteAddr string }
type HandlerFunc func(ctx context.Context, call *Call, in any) (any, error)
type Middleware func(next HandlerFunc) HandlerFunc
type StreamWriter[Out any] struct { /* internal */ }
func (w *StreamWriter[Out]) Send(v Out) error; func (w *StreamWriter[Out]) SendWithID(id string, v Out) error

func WithMiddleware(r Registrar, mw ...Middleware) // Runs on BOTH HTTP and SSR in-process dispatch!
func Handle[In, Out any](r Registrar, proc Procedure[In, Out], fn func(context.Context, In) (Out, error))
func HandleStream[In, Out any](r Registrar, proc *StreamDef[In, Out], fn func(context.Context, In, *StreamWriter[Out]) error)

type StatusError struct { Status int; Code, Message string; Fields map[string]string } // Implements HTTPStatus() int & FieldErrors() map[string]string
func Error(status int, code, message string, fields ...map[string]string) error
type MultipartFile struct { Field, Filename, ContentType string; Size int64; Body io.Reader } // Optional structural JSBlob() fast path on js/wasm (implemented by device.File for zero-copy FormData upload without importing web/device)
func Upload[Out any](ctx context.Context, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64)) (Out, error) // Targets custom HTTP path outside *rpc.Registry completeness validation
func IdempotencyMiddleware(store IdempotencyStore, ttl time.Duration) Middleware
```

- **gRPC-WebSocket over HTTP/2:** `grpcws.Server` and `UpstreamProxy` accept RFC 8441 Extended CONNECT when the host enables `http.Server.HTTP2Config.EnableConnectProtocol`. Native Go 1.28 clients can opt in with `grpcws.WithExtendedConnect(true)`; it never silently falls back to HTTP/1.1. Configure and verify every proxy hop independently. The existing HTTP/1.1 Upgrade transport remains available.

- **Default Codec vs Zero-`reflect` Transport:** By default, `rpc` encodes payloads with Go's stdlib `encoding/json` (which pulls `reflect`, `fmt`, and `encoding/json` into `app.wasm` when `rpc` is imported). Apps requiring a strictly zero-`reflect` client bundle pass a manual `rx.Codec` via `rpc.WithCodec(...)` or use `rpc/grpcws` (`0` `reflect`, `0` `encoding/json`). `rpc.Upload` dispatches directly to a caller-specified HTTP `path` (outside `*rpc.Registry` completeness checks).
- **Completeness & Transport Security:** `a.Handler()` panics at startup on duplicate names, invalid names (`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`), or any registered RPC lacking a server handler. **Both `Action` and `Query` default to `POST /_fw/rpc/<name>`** (protected by `http.CrossOriginProtection` + `WithTrustedOrigins` + exact `Content-Type` validation; `Cache-Control: no-store`). Explicit `rpc.AllowGET()` + `rpc.MaxGETBytes(1536)` enables `GET` queries (enforcing `Cache-Control: private` unless `rpc.PublicCacheable()`, plus `Sec-Fetch-Site` check). `Action.Call` is **forbidden during SSR `GET`** (`FW-RPC-ACTION-IN-SSR`).
- **Limits, Errors & SSR Headers:** `http.MaxBytesReader` (default `1 MiB`), max JSON depth `64`, default `30s` timeout. Only `*rpc.StatusError` serializes to clients; all other errors log server-side with `request_id` and return sanitized `500 {"code":"internal_error","request_id":"..."}`. `rpc.SetCookie` (defaults `HttpOnly: true`, `SameSite: Lax`, `Path: "/"`, `Secure: true` off localhost) and `rpc.ResponseHeader` write to a mutex-guarded SSR header buffer pre-flush and return `FW-SSR-HEADERS-FLUSHED` post-flush. Responses include `X-FW-Build: <buildID>`. `rpc.Stream` uses `POST` + `fetch()` `ReadableStream` SSE (`id`, `event: data|error|end`, 15s `: ping`, `Last-Event-ID`). The write deadline (`rpc.WithStreamWriteTimeout`) is set for each event and cleared once the event is flushed, so an idle stream is never reset for being idle.

### 8.2 Client Query Cache, SWR & In-Flight Deduplication
- **Per-Runtime Isolation:** Lives inside `*rx.Runtime` (SSR deduplicates within a single request; never shared across HTTP requests).
- **Cache Key:** `(procName, canonicalEncodedInputBytes)` via the procedure's `Codec` (zero reflection).
- **In-Flight Deduplication (Default-On):** Identical concurrent `Call`/`Resource` flights share one request with ref-counted cancellation (opt out via `rpc.WithNoDedup()`).
- **Caching & Retry Options (`QueryOption`):** `rpc.WithStaleTime(d)` (default `0`; hydrated `__fw_boot.resources` start fresh for initial mount), `rpc.WithCacheTTL(d)` (default `5m` after last observer unmounts), `rpc.WithSWR(staleTime, maxAge)` (returns cached value immediately + background revalidation flipping `ResourceRefreshing`), `rpc.WithRetry(maxAttempts, baseDelay)` (idempotent `Query` only on network/429/5xx with jitter).

---

## 9. Native Browser Suite (`web/*`), Persistence, PWAs, Animations & Companions

### 9.1 Persistence & Offline-First (`web/storage`, `web/storage/idb`, `web/cache`, `web/pwa`)
- **`web/storage`:** `LocalSignal[T](ctx, key, def, opts...)` / `SessionSignal` recover `SecurityError`/`QuotaExceededError` into in-memory fallback + `sig.Err(t)`, support `WithVersion(v, migrateFn)` + pluggable `storage.Codec[T]` (zero-reflect primitives built in), share a per-tab key registry, and skip write-back on remote `storage` events. Plus `OPFS` and `Cookie`.
- **`web/storage/idb` (Schema Migrations & Non-Yielding Transactions):**
  ```go
  type Migration struct { Version int; Up func(u *Upgrader) error } // Strictly ascending 1, 2, ...
  // Upgrader: CreateStore(StoreSchema), DeleteStore(name), AddIndex(store, IndexSchema), DeleteIndex, Backfill
  func Open(ctx context.Context, name string, opts OpenOpts) (*DB, error) // BlockedTimeout default 5s; auto onversionchange -> close + `IsVersionOutdated(t)` flag
  // Single-op async helpers: idb.Get / idb.Put / idb.Delete
  // Multi-op sync Tx (prevents Go Wasm TransactionInactiveError — chain reads/writes via Fut[T] + idb.Then inside req.onsuccess):
  func (db *DB) ReadTx(ctx context.Context, stores []string, fn func(tx *Tx) error) error
  func (db *DB) WriteTx(ctx context.Context, stores []string, fn func(tx *Tx) error) error
  func Then[T any](tx *Tx, f *Fut[T], fn func(T) error)
  ```
- **`web/cache`:** Typed `window.caches` (`Open`, `Match`, `Put`, `AddAll`, `Delete`, `Keys`) + strategies (`CacheFirst`, `StaleWhileRevalidate`, `NetworkFirst`).
- **`web/pwa`:** Reactive `pwa.Register(ctx, "/sw.js")` (`IsUpdateAvailable(t)`, `State(t)` with none/installing/waiting/active/failed and the reason, `ApplyUpdate(ctx)` which returns when the new worker controls the page—never auto-`skipWaiting`), `pwa.Install(ctx)`, `pwa.Online(ctx)`, `pwa.ClearUserCaches(ctx)` for logout, and **durable `pwa.MutationQueue`** (persisted UUID `Idempotency-Key`, single-tab `navigator.locks` leader election + `BroadcastChannel`, pauses & preserves edits on `401`/`403`, typed `OnConflict` on `409`, dead-letter + rollback on `400`/`422`, exponential backoff + jitter on `5xx`). `a.Handler(app.WithPWA(...))` serves `/manifest.webmanifest` (`no-cache`) and a deterministic zero-`eval` `/sw.js` parameterized solely via JSON **only when PWA is enabled**. Each distinct worker owns one cache, `<CacheName>fw-precache-<buildHash>-<digest>`, looks only there, and on activation deletes only the other caches with its own prefix. `Shell`, `Files` (`URL`, `From`, `SHA256`; a `.gz` `From` is stored compressed and unpacked when served) and `PrecacheURLs` are stored all or none on installation. With `Shell`, navigations and stored files are answered from that cache, except under the `Network` prefixes, which the worker never touches. Without it, navigations go to the network and only files whose address belongs to one version (a hash in the name, or `immutable`) are `CacheFirst`. A visited page is never stored, because it may be personal; an offline navigation without a stored page gets a `503` page.

### 9.2 Browser Platform APIs (`web/*`) & Companions (`a11y`, `head`, `i18n`, `validate`)
- `web/realtime`, `web/observers` (element observers accept `*h.ElRef`, a `js.Value` or a value with a `JS` method, look again once after the current task when a reference is not mounted yet, and report any other value in the browser console or, on native builds, on standard error; `VisualViewport(ctx) rx.Getter[VisualViewportEntry]` follows `window.visualViewport` at most once per frame, and its `Covered` is 0 for a pinch zoom alone), `web/device` (including `ReadClipboardImage`/`WriteClipboardImage`, `WatchPosition`, `RequestPointerLock`/`PointerLocked`, `ShowNotificationWithOptions` (`NotificationOptions.URL` opens a same-origin address on a press, through the router of an open window or in a new one), `SetAppBadge`/`ClearAppBadge`, `Print`/`PrintWithOptions`, `device.BindFiles(fn) h.Item`, `PreviewBytes(ctx, mimeType, data) h.PreviewURL`, `OpenBlob(ctx, name, mimeType, data) error`, zero-copy `File.JSBlob()` for `rpc.Upload`, and `File.Shrink(ctx, ShrinkOptions{MaxEdge, Type, Quality}) (File, error)`, which makes a picture smaller and upright in the browser and copies only its header into Go, and `ResizeImage(ctx, mimeType, data, ResizeOptions{MaxEdge, Type, Quality, Matte}) (Image, error)`, which does the same for bytes, always writes the picture again so that no metadata is left, and takes test results from `WithImageResizeProvider`), `web/graphics`, `web/crypto`, `web/intl` (including `Collator`, `ListFormat`, `Segmenter`), `web/locks`, `web/media`, `web/push`, `web/scheduler`, `web/vitals`, `web/storage/idb/sync` *(declares `package idbsync` so callers import it alongside stdlib `"sync"` with no alias)*, `web/workers` *(low-level `Worker`/`SharedWorker`/`MessagePort` bindings for separate-artifact `worker.<hash>.wasm` engines, cross-tab `SharedWorker`, and external scripts—whereas `parallel` in §3.6 is the high-level same-binary multi-core Go compute pool)*.
- **`web/device/sensors`:** `ObserveOrientation(ctx)`, `ObserveMotion(ctx)`, and `RequestMotionPermission(ctx)` (with iOS permission-gate handling and native `SetMockOrientation`/`SetMockMotion` helpers).
- **Platform API Status (`PLT-8` & `PLT-16`):**
  - **Wrapped in `web/*`:** Clipboard (text + images), Geolocation, Notifications, Push, Media, Vitals, Scheduler, Web Locks, Intl/Collator, Device Orientation & Motion, Wake Lock, Fullscreen, Share, Gamepads, Network Info, Pointer Lock, Observers, Storage/IDB (`idbsync.NewSyncedList`), PWA, Realtime, Crypto, Cache, Graphics (Canvas 2D, shared `rAF`, WAAPI, View Transitions), Workers, and Interop.
  - **Planned (Tier 3 / post-v1):** Pure-Go wrappers for **WebGL**, **WebGPU**, and **WebRTC** are **not** shipped in `v1.x` (`PLT-8`); integrate them via Strict-CSP `web/interop.Widget` or `app.Expose`.
  - **Intentionally unwrapped (use `web/interop` + `app.Expose`):** **Payment Request API**, **Credential Management & FedCM** *(WebAuthn Passkeys are wrapped in `auth/`)*, **Compression Streams API** *(Go `compress/gzip` and `compress/flate` are available natively)*, **Browser Reporting API** *(replaced by `app.WithTelemetry` + `/_fw/telemetry` + `fwlog`)*, and Chromium-only hardware APIs (**Web Bluetooth**, **WebUSB**, **Web Serial**, **WebHID**, **Web NFC**).
- **`a11y`:** Deterministic SSR/hydration `a11y.UseID(ctx, prefix)`, `a11y.FocusTrap(ctx, ref, FocusTrapOpts{RestoreFocus: true, OnEscape: fn, InertBackground: true, Also: refs})`, `a11y.TrapPart(ctx, ref)` (an element that belongs to every open trap, such as a toast), `a11y.Announce(ctx, msg, Polite|Assertive)`, `a11y.SkipLink`, `router.WithA11yFocus()`, and anchored overlay placement (`a11y.PositionOptions` with opt-in `Logical` right-to-left placement and `ZIndex`; a portal root marked `a11y.OverlayRootAttr` stays usable under a modal `FocusTrap`).
- **`head`:** Sole owner of document `<head>` (`head.Title`, `head.TitleTemplate`, `head.BindTitle`, `head.Meta`, `head.Property`, `head.Canonical`, `head.JSONLD` — all returning `h.Item`). Merge order: `RootLayout -> NestedLayout -> Page`, deepest wins per key; collected in SSR Pass 1 before `DocumentFunc`; post-flush streaming `head.*` logs `FW-SSR-HEAD-FLUSHED` on SSR and diffs `<meta data-fw-head>` on client.
- **`i18n`:** SSR negotiation (`URL prefix -> fw_locale cookie -> Accept-Language -> default`), sets `<html lang dir>`, seeds `__fw_boot.locale`, exposes `i18n.Locale(ctx)` (an `rx.Getter[string]`) / `i18n.WithLocaleSignal(ctx, sig)` / `i18n.SetLocale(ctx, tag)`.
- **`validate`:** Shared `validate.Schema[T]` / `validate.Form[T]` with per-field reactive `Value`/`Touched`/`Error` signals and `form.ApplyRPCError(err)` (inspecting `interface{ FieldErrors() map[string]string }` without importing `rpc`).

### 9.3 Stateful Animations (`anim`)
```go
type SpringConfig struct { Stiffness, Damping, Mass, Precision float64 }
var SpringDefault, SpringSnappy, SpringGentle, SpringBouncy SpringConfig
type SpringSignal struct { /* implements rx.Read[float64] */ }
func NewSpringSignal(ctx context.Context, cfg SpringConfig, target rx.Getter[float64]) *SpringSignal
func (s *SpringSignal) SetVelocity(v float64); func (s *SpringSignal) Snap(v float64); func (s *SpringSignal) IsSettled(t *rx.Track) bool

type Keyframe map[string]string
type Transition struct { Enter, Exit []Keyframe; Duration time.Duration; Easing string }
func Presence(when rx.Getter[bool], tr Transition, render func(ctx context.Context, phase rx.Read[Phase]) h.Node) h.Node

type FLIPOpts struct { Duration time.Duration; Easing string; Enter, Exit *Transition; PopLayout bool }
func ForFLIP[K comparable, T any](list *rx.KeyedList[K, T], opts FLIPOpts, render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node) h.Node
func MotionPreference(ctx context.Context) rx.Getter[bool] // true under prefers-reduced-motion: reduce
```
- **Invariants:** `SpringSignal` clamps `dt <= 50ms` (with substepping) and idles at 0% CPU when settled; `Presence` applies `inert` + `aria-hidden="true"` during `PhaseExiting`, reverses smoothly mid-exit, and cleans WAAPI `onfinish`/`oncancel`/`.cancel()`/`js.Func` synchronously via `rx.OnCleanup` (never awaiting `.finished`); `ForFLIP` runs a strict **4-phase batched FLIP loop** using `PopLayout` (`position: absolute` on exiting items + mid-exit key re-adoption) and WAAPI `composite: "add"` / independent `translate`; `router.WithViewTransition()` executes Guards + `router.Loaded` **before** `document.startViewTransition` (wrapping only synchronous DOM commit, calling `skipTransition()` on superseded clicks, swallowing `AbortError`, and stripping `view-transition-name` from exiting nodes).

---

## 10. DevX, Minimal-Impact Live Reload, Full MCP CRUD & LLM-First Diagnostics (`cmd/fw`)

### 10.1 Minimal-Impact Live Reload, Clean Hot Swap & Strict-CSP Dev Delivery
- **In-Process Fast Dev Server (`fw dev`):** Runs `fsnotify` watcher, incremental builder, stable user-facing HTTP proxy (queues requests briefly during managed server restarts), `AgentHub`, and MCP server in one process, with a PID+port singleton reclaimer (`singleton`) and Windows locked-`.exe` cleanup tolerance. A failed build is printed on the terminal as `fw build` prints it and shown in the page, and any later change to a build input, including files that only `//go:embed` patterns name, starts a new build.
- **75–120 ms Debounce + In-Flight Build Cancellation:** New saves arriving mid-compile **immediately cancel** stale `go build` contexts. Integrated warm `GOCACHE` via `fsnotify` (no 500 ms directory polling). Default dev Wasm builds keep the `name` section with Go function names (Go writes no DWARF for `js/wasm`; the `--fast-no-dwarf` opt-in adds `-ldflags=-w`, which leaves the `name` section in place).
- **Strict-CSP-Safe Dev Client Delivery:** `fw dev` **never** injects inline `<script>` or `<style>`. The proxy injects `<meta name="fw-dev" content="1">` + `<meta name="fw-dev-session" content="<browserSessionToken>">`, adds `'self'`, the dev server and local WebSockets to the `connect-src` of every policy the page sends (from `default-src` when a policy has no `connect-src`; `'none'` goes, every other source stays), and serves static same-origin `/_fw/dev/client.js` + `/_fw/dev/overlay.css` (loaded by `loader.<hash>.js`). An HTML response that gets no dev client keeps its policy and body as sent: one with a `sandbox` policy, one with the response header `X-FW-Dev: off`, or one that cannot be injected into. Compile-failure overlays render purely via DOM APIs with **0 `securitypolicyviolation` events**.
- **Deterministic 3-Step In-Place `.wasm` Hot Swap (Zero Leaks):**
  1. Client calls `window.__FW_HOTSWAP__.teardown()`: snapshots `SignalRegistry` + `tabSessionID` to per-tab `sessionStorage` (with per-cell `SchemaFingerprint` & `json.Valid` wedge-prevention), closes `AgentHub` WS with code `4000` (`"hot-swap"`), runs `rootOwner.Dispose()` (synchronously releasing all delegated listeners, `MutationObserver`, `rAF`, `popstate`/`storage`, root `AbortController`, and **terminating all active `parallel` Web Workers via `ParallelRunner.Close()`** with `context.Canceled`), clears runtime `<style data-fw-css>` & `#app`, and closes `shutdownCh` so `main()` exits cleanly.
  2. `await oldRunPromise` with a **500 ms timeout** — if old user code/goroutines deadlock, automatically fall back to `location.reload()` (preventing Wasm linear-memory leaks).
  3. `loader.<hash>.js` compiles the new streamed `gzip.BestSpeed` `.wasm` via `WebAssembly.instantiateStreaming` (yielding `{module, instance}` in one pass—or `WebAssembly.compile` when SRI `integrity` is verified), instantiates a **fresh `new Go()`** (reusing resident `wasm_exec.js` class), updates the active `WebAssembly.Module` handle transferred to newly spawned `parallel` workers, restores matching `SignalRegistry` cells, and reconnects `AgentHub` with `predecessor=<tabSessionID>`.

### 10.2 Full MCP Control Plane, Loopback Security & Typed CRUD (`fw mcp` & `/_fw/mcp`)
- **Transports & Auto-Discovery:** `fw mcp` speaks strict **newline-delimited JSON-RPC 2.0** over stdio (zero `os.Stdout` hijacking). `fw dev` exposes **Streamable HTTP/SSE MCP** on `127.0.0.1:<port>/_fw/mcp` and writes `.fw/dev.json` atomically (`0700` `.fw/`, `0600` perms / Windows owner-only DACL, unlinked on exit).
- **Loopback Security Contract:**
  - **Strict Token Separation:** Two 256-bit CSPRNG tokens per run—`mcpToken` lives **only** in `.fw/dev.json` (never sent to browsers; accepted **only** via `Authorization: Bearer <mcpToken>` with `crypto/subtle.ConstantTimeCompare`, never query strings); `browserSessionToken` is scoped strictly to `/_fw/agent-ws` & dev live-reload (delivered via `<meta>`, sent in the first WS auth frame).
  - **DNS Rebinding & Browser Isolation:** `/_fw/mcp` binds strictly to loopback (`127.0.0.1`/`[::1]`), enforces strict `Host` allowlist (`127.0.0.1:<port>`, `localhost:<port>`, `[::1]:<port>`), and **rejects any request with a non-empty `Origin` header (`403`, zero CORS headers)**.
  - **Sandboxing:** All MCP file I/O is confined to the module root via **`os.Root`**; `fw_config_set` validates build/TinyGo flags against a strict safe allowlist (blocking `-toolexec`, shell metacharacters, path traversal).
- **Envelopes, Async Jobs & Write-Lease Concurrency:**
  - Uniform success envelope: `{"ok":true,"revision":"sha256:...","data":{},"warnings":[]}`; tool failures set MCP `isError: true` with `{"ok":false,"code":"FW-MCP-...","message":"...","retryable":false,"hint":"...","details":{}}`. Protocol errors: `-32001` LeaseRequired, `-32002` LeaseConflict, `-32003` DevServerOffline, `-32004` Unauthorized, `-32005` OptimisticLockConflict.
  - **Lease Tools:** `fw_lease_acquire(holder, reason, ttlSec<=300)`, `fw_lease_renew`, `fw_lease_release`, `fw_lease_status`. Read-only tools and `dryRun: true` are lease-free; all mutating tools require a valid `leaseId` (single-client stdio `fw mcp` auto-manages its session lease).
  - **Human + MCP Edit Safety:** Mutations accept `expectedRevision`, hold `.fw/locks/write.lock`, resolve AST targets via **`go/types`** (using optional `fw.json` `"targets"` hints; refusing ambiguous sites with `FW-MCP-AMBIGUOUS-TARGET`), apply **comment-preserving surgical byte-offset edits** + `go/format.Source`, type-check across **both `!wasm` and `js/wasm`**, perform multi-file atomic temp+fsync+rename (e.g. `fw_rpc_create` writes contract + handler stub + `rpc.Handle` together), and coalesce watcher rebuilds.
  - **Async Jobs:** `fw_build`, `fw_test_run`, `fw_size_analyze` support `async: true` + MCP `progressToken`, `notifications/progress`, `notifications/cancelled`, `fw_job_status`, `fw_job_cancel`.
- **MCP Resources (`resources/list`, `read`, `subscribe`):** `fw://config`, `fw://features`, `fw://routes`, `fw://rpcs`, `fw://styles`, `fw://status`, `fw://sessions/{id}/signals`, `fw://sessions/{id}/owners`.
- **MCP Typed CRUD Tools:**
  - Config & Options: `fw_config_get`, `fw_config_set`, `fw_config_patch`, `fw_config_reset`
  - Features & Flags: `fw_feature_list`, `fw_feature_enable`, `fw_feature_disable`, `fw_flag_create`, `fw_flag_update`, `fw_flag_delete`
  - Go Source AST CRUD: `fw_route_list/create/update/delete`, `fw_rpc_list/create/delete`, `fw_theme_get/set_token/delete_token` (all support `dryRun: true` unified diff)
  - Live Runtime (`AgentHub`): `fw_session_list`, `fw_signal_list/get/set`, `fw_owner_tree`, `fw_navigate`, `fw_reload`, `fw_trace_causal`, `fw_crash_report`, `fw_recording_start/stop`, `fw_export_test`
  - Build/Vet/Size/Test: `fw_build`, `fw_build_report`, `fw_vet`, `fw_test_run`, `fw_size_analyze`, `fw_doctor`
- **Built-In MCP Prompt Templates (`prompts/list`):** `fw/scaffold-page`, `fw/add-rpc-endpoint`, `fw/diagnose-error`, `fw/audit-wasm-size`, `fw/write-hydration-test`.

- **Managed Browsers, Capture & Step Debugging:** `fw dev` owns headless Chrome or Edge sessions over a standard-library DevTools Protocol client (`fw_browser_open/close/list`, `fw dev --browser`, `fw browser open|close|list`) and never exposes raw CDP to an agent. On them: `fw_console`, `fw_network`, `fw_wait_for`, `fw_screenshot`, trusted input in `fw_drive`, `fw_component_tree/component/highlight`, `fw_a11y_audit`, `fw_emulate`, `fw_matrix`, `fw_styles`, `fw_css_coverage`, `fw_trace`, `fw_cpu_profile`, `fw_metrics`, `fw_net_fault`, `fw_offline`, `fw_targets`, `fw_storage`, `fw_permissions` and `fw_webauthn`. `devtools.Break` and `devtools.Probe` are read with `fw_breaks`, `fw_break_config`, `fw_probes` and `fw_stack`, and compile to nothing without `-tags fwdev`. `fw debug test|replay` and `fw_debug_*` step through native Go with Delve. Not built: `fw test --lane matrix` and matrix axes in `fw.json`; breaks, probes and stacks in workers. See [the debugging guide](docs/14-devtools-and-debugging.md).

### 10.3 LLM-Friendly Build Errors, Stack Traces, Error Codes & 5-Pillar `doclint`
- **Structured Compiler & Test Errors:** Parses native `go build -json` and `go test -json` into structured diagnostics `{code, severity, file, line, col, message, snippet, hint, docs}`—never raw stderr blobs.
- **Unified Runtime Panic Envelope, Chrome DevTools & Auto-Symbolication:** 3-bucket stack partition (`app` max 3 / `framework` max 4 / `platform` max 1), `code/where/path/error/runtime/next/docs`, clickable `vscode://file/<absPath>:<line>` links, automated dev symbolication, 16-entry Reactive Causal Ring Buffer (`fwdev` only), a unified accessible `role="alertdialog"` overlay with **"Copy LLM Debug JSON"** + `<script type="application/json" id="fw-last-error">`, and zero-prod-byte Chrome DevTools + in-page overlay integration (`devtools.Install(ctx)` and `devtools.MountOverlay(ctx)` under `-tags fwdev`: Performance panel custom `GoWebFrameWerks` tracks + Go GC markers, `window.devtoolsFormatters`, and `window.__FW_DEVTOOLS__` console API including `.inspect($0)`, `.memory()`, `.traceUpdates(true)`, `.signals()`, `.setSignal(key, val)`, `.causalTrace()`, `.perfTrace()`, and `.lastError()`).
- **Single-Source Error Codes & 5-Pillar `doclint`:** `internal/errcode` registry (`FW-RX-*`, `FW-PARALLEL-*`, `FW-HYDRATE-*`, `FW-SSR-*`, `FW-ROUTER-*`, `FW-RPC-*`, `FW-SEC-*`, `FW-BUILD-*`, `FW-MCP-*`, `FW-VET-*`, `FW-CONC-*`, `FW-DEVTOOLS-*`, `FW-CDP-*`, `FW-BROWSER-*`, `FW-TELEMETRY-*`, `FW-NETFAULT-*`, `FW-PERF-*`, `FW-DEBUG-*`) enforced by AST CI ratchets (`TestNoNewUncodedPanics`, `TestNoNewUncodedErrors`), byte-exact generated [docs/error-codes.md](./docs/error-codes.md), and 5-pillar `doclint` (file paths, CLI flags, compile-gated Go code blocks, finite CLI commands, and `FW-*` codes + `go/doc` exported symbols).

### 10.4 `fw.json` Schema, Runtime Bridge & Yoinked GWC Utilities
```json
{
  "schemaVersion": 1,
  "app": { "serverPkg": "./cmd/server", "clientPkg": "./cmd/client", "publicDir": "./public", "outDir": "./dist" },
  "targets": { "routes": "ui/app.go", "rpc": "shared/rpc.go", "rpcHandlers": "cmd/server/main.go", "theme": "ui/theme.go" },
  "dev": { "addr": "127.0.0.1:3000", "debounceMs": 100, "hotReload": true, "mcp": true, "stateSnapshot": true },
  "build": { "compiler": "go", "tinygo": { "opt": "z", "scheduler": "asyncify", "panic": "print" }, "wasmOpt": "auto", "compress": ["br", "gz"] },
  "features": { "ssrMode": "stream", "preWasmStreamSwap": false, "pwa": false, "viewTransitions": true, "hashMode": false, "parallel": { "maxWorkers": 0, "warmWorkers": 0 } },
  "security": { "strictCSP": true, "crossOriginIsolation": "off", "trustedOrigins": [], "maxRPCBodyBytes": 1048576 },
  "budgets": { "maxWasmRawBytes": 3145728, "maxWasmBrotliBytes": 768000, "maxStartupMs": 500 }
}
```
- **Eliminating Config Split-Brain:** `ssrMode` enum is `"stream" | "buffered" | "csr"` (atomic mutual exclusion: `hashMode: true` requires `ssrMode: "csr"`), and `crossOriginIsolation` enum is `"off" | "credentialless" | "require-corp"`. `cmd/fw` compiles `features.*` & `security.*` into `dist/fw-manifest.json` (auto-loaded by `a.Handler(app.WithAssets(distFS))`, honored by `fw dev` and `fw export`, and live-read via `FW_CONFIG_PATH` in `fw dev` with clean server restart) and forwards client flags (`viewTransitions`, `hashMode`, `parallel`) in `__fw_boot.config`. Precedence: `Explicit Go Option > CLI Flag > FW_* Env Var > ./fw.json / fw-manifest.json > ~/.fw/config.json > Default` (`fw_config_set` returns `overriddenBy: "file:line"` if overridden in Go code).
- **Optional Wire commands.** `fw check --wire <file>` adds a redacted `data.wire` section to the normal project check. `fw serve --wire <file> --app <absolute executable>` validates the same bytes before streaming them to the application on stdin. `fw status --url <https-url> --app <id>` and `fw migrate plan|apply <file>` are finite commands. Only a trusted operator-selected `FW_WIRE_ADAPTER` can implement the versioned subprocess protocol. Check and plan receive neither operator credential. The CLI and browser import no Wire providers. See the [command contract](docs/07-cli-mcp-testing-security.md#migrating-to-v1150).
- **Shipped CLI & Tooling Utilities:** `tools/gowasmexec` (shell-free `go test -exec` fixing Windows `^` escaping + 8 KiB env pruning), `fw buildreport` (`-debug-actiongraph`), `fw size` (`go tool nm` attribution + heavy import warnings + baseline diff), `fw import`, `fw doctor --fix`, `fw reprobuild`, `fw vet` (including `FW-VET-GLOBAL-SIGNAL`, `FW-VET-EFFECT-SSR`, `FW-VET-PARALLEL-CLOSURE`, `FW-VET-INIT-DOM`, and escape-hatch audits), `fw doclint`, and `fw check`, plus the shipped `v1.1` **VS Code Extension (`editors/vscode/`)** and **In-Page DevTools Overlay (`devtools.MountOverlay`)**. The **Chrome DevTools extension (`devtools-extension/`)** ships as a release artifact; see [docs/devtools-extension.md](./docs/devtools-extension.md).

### 10.5 CLI Operational Contract (`cmd/fw`)
- **Debugging commands:** `fw browser open|close|list` act on the running `fw dev`. `fw debug test <pkg>` and `fw debug replay <file> --app-factory <expr>` need `dlv` on the path (Delve does not support `windows/arm64`).
- **Flag Standard:** POSIX `--long` flags everywhere (`--lane`, `--json`, `--watch`, `--profile`, `--out`, `--fix`, `--docker`, `--dry-run`).
- **Exit Codes:** `0` success · `1` build/test/runtime failure · `2` CLI usage / invalid `fw.json` · `3` policy gate violation (`vet`/`doclint`/size/perf budget) · `4` missing toolchain dependency (`doctor`) · `5` port/file-lock/MCP lease conflict · `130` `SIGINT`/`SIGTERM`.
- **Universal `--json` Envelope:** stdout emits **only** valid JSON (single envelope for finite commands; NDJSON stream for `dev` / `test --watch`), human logs strictly to stderr:
  `{"schemaVersion":1,"command":"check","ok":true,"exitCode":0,"durationMs":412,"data":{},"diagnostics":[],"warnings":[]}`
- **`fw import` Scope:** Converts static HTML5/JSX/TSX + inline styles + known utility classes into `h.*` + `css.Style(...)` (unknown classes emit auditable `css.UnsafeExternalClass`). React hooks, JS expressions, CSS-in-JS, and external components are **never hallucinated**—emitted as `// TODO(fw-import): <reason>` with a JSON conversion summary.

---

## 11. Multi-Lane Testing Framework (`fw test` & `testkit`)

### 11.1 Unified Multi-Lane Orchestrator (`fw test --lane ... --json --watch`)
1. **`unit`** — Native Go tests (`<1s` feedback loop via headless `testkit`).
2. **`race`** — `go test -race` + `testing/synctest` deterministic fake-clock bubbles + `pprof.Lookup("goroutineleak")` when supported by the Go toolchain (honestly gated on `GOOS`/`GOARCH` race support—e.g. unsupported on `windows/arm64`; never false-pass skips required lanes).
3. **`wasm`** — Real `GOOS=js GOARCH=wasm` tests auto-discovering `*_wasm_test.go` via shell-free **`gowasmexec`**.
4. **`tinygo`** — *Planned post-1.x lane (see §14; not wired in CI for `v1.1.0`)* for verifying subset packages under `tinygo build -target=wasm -opt=z`.
5. **`hydration`** — `RoundTripHydrate` (0 mismatches) + `RoundTripHydrateMismatch` (verifies scoped subtree recovery without breaking siblings), plus real-Chromium latency & identity verification in `bench/hydration/run.mjs`.
6. **`browser`** — Real Playwright Chromium, Firefox, and WebKit E2E (`bench/e2e/run-e2e.mjs`, wired in `.github/workflows/ci.yml` `cross-browser-e2e` matrix) testing Strict CSP (`0` violations + negative enforcement proof), SSR→hydration with pre-boot `<input>` adoption, i18n RTL switching, RPC CSRF `403` & `413`, streaming Suspense swap, PWA manifest/SW, same-binary `parallel` worker pools (`0` extra `.wasm` fetches), `COOP`/`COEP` `SharedRing`, and 1,000-cycle mount/unmount leak checks.
7. **`perf`** — Headed Chromium LoAF (`long-animation-frame` `PerformanceObserver`) parity vs. React baseline, checked-in `perf_budgets.json`, and verified-throughput load-equivalence harness.

### 11.2 Canonical `testkit` API
```go
// Full-stack environment
env := testkit.New(t, testkit.WithApp(myApp), testkit.InitialURL("/items/42"), testkit.WithLocale("en-US"))
res := env.RenderSSR("/items/42")                           // Status, Headers, HTML, CSS, Structured Head, BootJSON
dom := env.HydrateSSR("/items/42")                          // Real SSR -> HTML5 parse -> Hydrate (fails on mismatch)
cl := env.MountApp()                                        // App.Mount without server HTML, at InitialURL; navigation swaps the page
cl.Router().Navigate("/next"); cl.Router().Back()           // The app's router.Context
dom.ByLabel("Email").Input("a@b.com")                       // Accessible queries: ByRole, ByTestID, ByLabel, ByText
dom.ByRole("button", "Save").Click()
env.Flush()                                                 // Synchronous flush; waits for a drawing on another goroutine

// Standalone & round-trip shortcuts
dom2 := testkit.Mount(t, func(ctx context.Context) h.Node { return MyComp(ctx) })
res2 := testkit.RenderSSR(t, myApp, "/items/42")
dom3 := testkit.RoundTripHydrate(t, myApp, "/items/42")
dom4, warns := testkit.RoundTripHydrateMismatch(t, myApp, "/items/42", mutateHTML)

// Deterministic RPC, parallel, clock, browser fakes & zero-leak gate
testkit.MockQuery(env, shared.LoadItem, fakeLoad)
req := testkit.DeferredQuery(env, shared.LoadItem); req.Resolve(item)
act := testkit.DeferredAction(env, shared.SaveItem); act.Resolve(saved)
testkit.MockTask(env, shared.IndexDocs, fakeIndex)
job := testkit.DeferredTask(env, shared.IndexDocs); job.Resolve(idx) // or job.Reject(parallel.ErrWorkerDied)
env.Clock().StepFrames(10)                                  // Shared rAF + testing/synctest Bubble
env.SetOnline(false)                                        // Storage, BroadcastChannel, Online, ReducedMotion fakes
env.AssertNoLeaks()                                         // 0 leaked Owners, activeJSFuncs, parallel workers/jobs, or goroutines
```

---

## 12. Wasm Size-Crushing Pipeline, Compression & Production Deployment

### 12.1 6-Layer `.wasm` Size-Crushing Pipeline
1. **Zero-Bloat Client Dependency Bans:** `net/http` + `crypto/tls`, `encoding/json/v2`, `reflect`, `fmt`, `regexp`, `html/template`, `log/slog`, and `database/sql` stay out of core client packages (`rx`, `h`, `css`, `router`, `app`, `a11y`, `anim`, `virtual`, `i18n`, `parallel`, `rpc/grpcws`, `sanitize`, `flags`, `head`, `validate`, `web/*`), enforced by CI `go list -deps` gates + `fw size` warnings; `-tags production` strips dev/hotreload/devtools to **0 bytes**. Note that importing `rpc` with its default stdlib `encoding/json` codec explicitly opts into `encoding/json` + `reflect` (avoidable with `rpc.WithCodec` or `rpc/grpcws`).
2. **Dual Compiler Profiles (`fw build --profile ...`):**
   - `release` (Tier-1 Standard Go): `GOOS=js GOARCH=wasm go build -trimpath -buildvcs=false -tags=production -ldflags="-s -w"` (optionally setting `GOEXPERIMENT=nojsonv2` when supported by the installed Go 1.27 toolchain to avoid `encoding/json/v2` codegen).
   - `tinygo` (Planned Post-1.x — see §14): `fw build --profile tinygo` accepts TinyGo profile flags and enforces `FW-BUILD-TINYGO-SCHEDULER` pre-flight validation, while TinyGo compilation itself is not wired in `v1.1.0` CI.
3. **2-Pass Binaryen `wasm-opt -Oz` Pipeline (Preserving Exact Post-Opt Symbolication!):**
   - **Pass 1 (Optimize + Post-Opt Symbolmap):** `wasm-opt -Oz --enable-bulk-memory --enable-sign-ext --enable-mutable-globals --enable-nontrapping-float-to-int --vacuum --dce -g --symbolmap=app.<hash>.sym -o app.opt.debug.wasm app.raw.wasm` → build `app.<hash>.sym.json` from the **exact post-optimization function indices**.
   - **Pass 2 (Strip Custom Sections Only — Preserves Function Indices):** `wasm-opt --strip-debug --strip-producers -o app.<hash>.wasm app.opt.debug.wasm` + smoke test (including a CI symbolication check against a real `wasm-opt -Oz` panic!).
4. **Two-Artifact Worker Split:** Heavy optional engines (PDF/image/crypto or post-1.0 database adapters) compile into lazy `worker.<hash>.wasm` in `web/workers`, verified off `app.wasm`'s dependency graph.
5. **Attribution & CI Ratchets:** `fw size` diffs per-package `go tool nm` attribution against `fw-size-baseline.json`.
6. **Zero-Byte Repeat Visits & Preload:** Content-hashed `/_fw/assets/app.<hash>.wasm` (`immutable`) + `<link rel="preload" as="fetch" crossorigin>` + `WebAssembly.instantiateStreaming`.

### 12.2 Build-Time Precompression (Brotli, Gzip & Optional Zstd — 0 ms Request CPU)
- `fw release` precompresses `.wasm`, `.js`, `.css`, `.svg`, `.json` into `.br` (**Brotli q11**, pure-Go `andybalholm/brotli` isolated in `cmd/fw`), `.gz` (**Gzip L9**), and optional `.zst` (**Zstd L19**).
- **`a.Handler` RFC-Compliant Serving:** Negotiates `Accept-Encoding` honoring `q=0` (`zstd` if enabled → `br` → `gzip` → identity); always emits `Content-Type: application/wasm`, `Vary: Accept-Encoding`, representation-scoped `ETag` (`"<hash>-br"`), `Cache-Control: public, max-age=31536000, immutable` on `/_fw/assets/*`, and `no-cache` on HTML / `/sw.js` / `/manifest.webmanifest`. Extracts exact toolchain-matched `wasm_exec.<hash>.js` + `fw-manifest.json` (with SRI `sha384-...` verified via `fetch(url, {integrity})` over decoded bytes) + static ~55-line CSP-safe `loader.<hash>.js`.

### 12.3 Production Deployment Targets
1. **Single Static Binary (`fw release`):** Embeds hashed `dist/` (`//go:embed all:dist` with `dist/.gitkeep` for clean clones) into **one static `CGO_ENABLED=0` binary** with Slowloris defaults, graceful shutdown, and `/healthz`.
2. **`FROM scratch` Container (`fw release --docker`):** 2-stage Dockerfile copying CA certs + static binary (**~10–15 MB image**, 0 OS CVEs, <50 ms cold start).
3. **Static / CDN / Edge (`fw export --out ./dist --target <host>` via `os.Root`):**
   - `nginx` / `caddy`: emits raw + `.br`/`.gz` sidecars + `brotli_static`/`precompressed` configs.
   - `cloudflare` / `netlify` / `vercel`: emits raw `.wasm` + `_headers`/`vercel.json` setting **only** `Content-Type: application/wasm` + `immutable` (never `Content-Encoding` in `_headers`); `--precompressed-edge` emits a tiny Edge Middleware negotiating `Accept-Encoding` against Brotli-11 `.wasm.br` + `Vary: Accept-Encoding`.
   - `s3`: emits `upload-plan.json` + optional CloudFront Function.
   - `github-pages`: emits raw `.wasm` + `404.html` fallback.
   - Fails with clear diagnostic if un-prerenderable routes or server RPCs exist unless `--allow-csr-fallback` / `--api-origin` is specified.
4. **Multi-Replica Rolling Deploys & Reproducible Builds:** Content-hashed assets + `app.WithPreviousAssets(fsys)` (retaining previous-build `.wasm`/`.js`/`.mjs`/`.css`/`.br`/`.gz`/`.zst` across rolling replicas) + `<meta name="fw-build">` + `app.WithBuildVersion` / `app.WithToleratedBuildVersions` (`X-FW-Build` header + `426 Upgrade Required` with `X-FW-Reload-Max: 1` and `Retry-After` only when a client matches neither the active nor any tolerated build) + `fw reprobuild` SHA-256 verification.

### 12.4 v1.2.0 Empirical Baselines, Design Targets & CI Verification Gates (`REL-8`)

All measured numbers below come from checked-in benchmarks ([bench/vs-react/](./bench/vs-react/), [bench/hydration/](./bench/hydration/), [bench/e2e/](./bench/e2e/), and [app/ssr_bench_test.go](./app/ssr_bench_test.go)) tracked in [docs/CLAIMS_LEDGER.md](./docs/CLAIMS_LEDGER.md). Every unbenchmarked latency, load, or optimization budget is explicitly labeled **Design Target** so measured facts and aspirational budgets are never conflated.

- **Measured — Bundle Size Matrix (Honest Standard-Go vs JSON-RPC Separation):**
  - **Minimal Counter (`examples/01-counter`, `0` `reflect` / `0` `encoding/json`):** Standard Go (`-tags production -trimpath -ldflags="-s -w"`) measures **`4.04 MiB` raw (`4,236,791 B`) / `1.12 MiB` gzip (`1,169,498 B`)** before optional `wasm-opt -Oz` (enforced by hard `scripts/ci wasm-examples` budgets: `<= 4.20 MiB` raw / `<= 1.16 MiB` gzip).
  - **Full-Stack Starter (Router + Layouts + CSS + default JSON `rpc` + `parallel` + PWA):** Standard Go measures ~**5.25–6.8 MiB raw** (`bench/e2e` / `06-fullstack-rpc-ssr` with default JSON `rpc`; switching to `rpc.WithCodec` or `rpc/grpcws` removes `encoding/json` + `reflect` overhead).
  - **Tree-Shaking Gate:** Unimported `web/*`, `parallel`, and `anim` packages add 0 symbols/bytes (enforced by `scripts/ci wasm-deps` across 41 packages).
- **Measured — Native SSR & Concurrent Load Benchmarks ([app/ssr_bench_test.go](./app/ssr_bench_test.go), [app/ssr_load_bench_test.go](./app/ssr_load_bench_test.go), [bench/ssr-load/](./bench/ssr-load/)):**
  - **100-Row Reactive SSR Table (`BenchmarkSSRRender100Rows`):** **`94.0 MB/s`** sustained HTML rendering throughput; `EscapeBootJSON` **`644.3 MB/s`**.
  - **Concurrent Realistic SSR Load (`BenchmarkSSRThroughputRealistic`, `bench/ssr-load`):** **`4,237 req/s`** parallel buffered (`p50 1.99 ms`, `p99 5.33 ms` at 8 concurrency) and **`4,051 req/s`** parallel streaming (`0` errors).
- **Measured — Real-Chromium Hydration, Keystroke, Startup, Memory & Worker Benchmarks ([bench/hydration/](./bench/hydration/), [bench/worker-bench/](./bench/worker-bench/)):**
  - **Keystroke `oninput` Latency (`bench/hydration/results-hydration.json`):** **`0.300 ms` p50** / **`1.200 ms` p95** (`0.473 ms` mean, `0` CSP violations, `0` page errors).
  - **SSR Hydration & CLS (`bench/hydration/run-hydration-bench.mjs`, `bench/hydration/run.mjs`):** Zero-crossing HTML-scanned batch `For` hydration + O(1) static subtree skipping cut 1,000-row JS crossings from ~91,000 to ~38 — hydrating `100` SSR rows (`1,942` DOM nodes) in **`40.3–47.7 ms` p50**, `1,000` SSR rows in **`96.7 ms` p50** (`7.07x` faster than v1.1), and 4x-CPU/Slow-4G mobile hydration in **`272.3 ms`** (`3.11x` faster than v1.1), with `domIdentityPreserved: true`, **`CLS = 0.0000`**, and **`0` leaked DOM nodes / JS listeners** across 100 mount/unmount cycles.
  - **Same-Binary Web Workers (`bench/worker-bench/run-worker-bench.mjs`):** **`39.77 ms`** cold-start spawn on `/coi`, **`3.87 ms`** first 4 KiB transferable task RTT, **0 extra `.wasm` fetches**, **`0.54 MiB/worker`** linear heap scaling.
  - *Future Optimization Design Target:* Bringing 1,000-row post-instantiate hydration below `<= 15 ms` remains a post-1.x **Design Target** (not yet achieved).
- **Measured — Real-Chromium 3-Way Benchmark ([bench/vs-react/results-compare.json](./bench/vs-react/results-compare.json), Linux x86_64 CI commit `b40a574`, `node bench/vs-react/multi-run.mjs --runs=3 --target=all`, `23/23` bit-for-bit FNV-1a DOM parity, `0` sanity warnings):**
  - **Overall (23 scenarios):** **`2.39x`** GeoMean vs. fair `React.memo` React 19.2.4 (`21/23` faster-or-tied, `14/23` `>= 2x`) · **`1.46x`** GeoMean vs. Vanilla JS reference ceiling.
  - **Mount / First-Paint Subset (7 scenarios, 3-run spread):** **`1.09x`** GeoMean faster than React 19.2.4 (`5/7` faster-or-tied) · **`1.49x`** GeoMean vs. Vanilla JS (`3`-run spread `1.478..1.537`, `IQR 0.029`, `relSpread 3.89%`: `krause-create-1k` **58.2 ms** vs React 55.6 ms / Vanilla 47.9 ms; `krause-replace-1k` **50.3 ms** vs React 55.0 ms / Vanilla 36.9 ms; `core-list-render` **5.1 ms** vs React 4.7 ms / Vanilla 3.3 ms; `deep-render` **4.3 ms** vs React 4.4 ms / Vanilla 3.1 ms; `content-render` **5.5 ms** vs React 5.5 ms / Vanilla 4.4 ms; `core-append` **2.7 ms** vs React 3.4 ms / Vanilla 1.5 ms; `primitive-append` **1.8 ms** vs React 2.7 ms / Vanilla 0.9 ms). Use `virtual.List` and `router.KeepAlive()` for large datasets.
  - **Fine-Grained Updates & Structural List Ops (16 scenarios):** **`3.37x`** GeoMean vs. React 19.2.4 (`16/16` faster): `krause-swap-rows` **3.5 ms** vs React 45.0 ms (**12.86x**), `deep-refresh` **0.1 ms** vs React 0.7 ms (**7.00x**), `deep-update` **0.2 ms** vs React 1.3 ms (**6.50x**), `enterprise-subtree-update` **0.2 ms** vs React 0.9 ms (**4.50x**), `core-filter` **0.6 ms** vs React 2.6 ms (**4.33x**), `primitive-remove` **0.4 ms** vs React 1.5 ms (**3.75x**), `krause-clear-1k` **4.2 ms** vs React 14.3 ms (**3.40x**), `krause-select-row` **14.8 ms** (`0.95x` Vanilla!), `krause-update-10th` **14.8 ms** (`0.97x` Vanilla!).
- **Unbenchmarked Design Targets (Explicitly Labeled `Design Target` — Not Yet Gated in CI):**
  - **Design Target — Mid-Range Mobile Cold Start & Interactive Budget:** Warm desktop localhost/CDN startup budget (`maxStartupMs: 500` in `fw.json`), throttled 4G mobile cold start (`bench/hydration/run-hydration-bench.mjs`), and sub-`16 ms` end-to-end keystroke-to-paint budgets on low-end mobile devices remain **Design Targets** (not yet gated in CI).
  - **Design Target — 1,000-Row Hydration Latency:** `<= 15 ms` post-instantiate hydration with `CLS == 0` (currently `40.3–96.7 ms` measured in `bench/hydration/`; tracked as a post-1.x optimization **Design Target**).
  - **Design Target — Animation Micro-Budgets:** `SpringSignal` 0 dropped frames / 0% idle CPU post-settle, `ForFLIP` 100-row reorder 0 per-frame Wasm calls, and Streaming SSR TTFB-to-swap latency budgets remain **Design Targets** (not yet gated in CI).
- **CI Verification Gates (Implemented Today in `.github/workflows/`):**
  1. `go test -race -count=1 ./...` + `testing/synctest` suites on race-supported hosts (`>= 80%` statement coverage floor via `scripts/ci coverage`).
  2. `testkit` leak assertions (`TestSoakRandomizedLifecycle` 5,000-iter randomized soak with 0 goroutine leaks via `scripts/ci soak`), nightly headless Chromium browser soak (`.github/workflows/soak-nightly.yml`, `bench/e2e/soak.mjs`), and Chromium `bench/e2e/run-e2e.mjs` 1,000-cycle mount/unmount asserting `mounts == 1000`, `cleanups == 1000`, bounded `Nodes`/`JSEventListeners` delta, and `0` CSP violations.
  3. Bounded Go fuzzing in `.github/workflows/security-and-fuzz.yml` across 15+ `Fuzz*` targets, 4-package AST mutation testing (`sanitize`, `rx`, `h`, `router`), and the 101-payload differential Chromium mXSS verifier (`bench/e2e/mxss-diff.mjs`).
  4. Tier-1 Go `js/wasm` CI (`scripts/ci wasm-deps` 41 packages, `wasm-test` 29 packages, `wasm-examples` 12 examples + hard `01-counter` size budget, `simd-test` across host / `linux/amd64` / `linux/arm64` / Node Wasm `simd128`) failing if `reflect`/`encoding/json` enters zero-reflect core packages.
  5. `fw vet` AST suites (including A11Y, Tailwind, blocking-handler, and nil-track analyzers) + `internal/errcode` AST ratchets (`TestNoNewUncodedPanics`, `TestNoNewUncodedErrors`) + 5-pillar `fw doclint` + `scripts/ci claims-check` + 11-package Tier-1 `scripts/ci apidiff` (with strict patch-release `--forbid-additive` enforcement).
  6. Cross-browser Playwright E2E (`bench/e2e/run-e2e.mjs`, 12/12 checks including automated WCAG A11y audit and Strict-CSP negative enforcement proof) across **Chromium, Firefox, and WebKit** in `.github/workflows/ci.yml`, weekly cross-browser benchmarks (`.github/workflows/bench-cross-browser.yml`), SolidJS/React conformance (`testkit/conformance/`), and Jest-compatible browser conformance (`tests/browser/run-jest.mjs`).
  7. Release integrity & supply chain (`.github/workflows/release.yml`): `verify-bench-commit`, `fw reprobuild`, `scripts/ci verify-tag`, `SHA256SUMS.txt`, CycloneDX 1.5 SBOM (`fw-sbom.cdx.json`), GitHub SLSA Build Provenance (`actions/attest-build-provenance@v2`), and GitHub Pages showcase + Scaling Workbench deployment (`.github/workflows/pages.yml`).

---

## 13. Canonical Full-Stack App Skeleton

### 13.1 Canonical 4-File Wiring Pattern
```go
// 1. shared/rpc.go — shared contracts (zero server deps)
var RPC      = rpc.NewRegistry()
var LoadItem = rpc.Query[string, Item](RPC, "items.load")
var SaveItem = rpc.Action[Item, Item](RPC, "items.save")

// 2. ui/app.go — shared CSR + SSR app definition
func NewApp() *app.App {
    mux := router.New(router.WithViewTransition(), router.WithA11yFocus())
    mux.Layout(RootLayout, func(r *router.Mux) {
        r.HandleIndex(router.Page(NewHomePage))
        r.Handle("/items/{id}", router.LoadedPage(loadItem, NewItemPage))
    })
    return app.New(mux,
        app.WithRPC(shared.RPC),
        app.WithGlobalCSS(css.Reset(baseReset), css.RootVars(brandTokens...)),
        app.WithDocument(app.DefaultDocument),
    )
}

// 3. cmd/client/main.go (//go:build js && wasm)
func main() { _ = ui.NewApp().Mount("#app") }

// 4. cmd/server/main.go (//go:build !js || !wasm)
//go:embed all:dist
var distFS embed.FS

func main() {
    a := ui.NewApp()
    rpc.WithMiddleware(a, authMiddleware)
    rpc.Handle(a, shared.LoadItem, dbLoadItem)
    rpc.Handle(a, shared.SaveItem, dbSaveItem)

    handler := a.Handler(app.WithAssets(distFS), app.WithHealthChecks("/healthz", "/readyz"))
    log.Fatal(app.ListenAndServe(":8080", handler))
}
```

---

## 14. Post-1.1 Roadmap & Shipped `v1.1` Milestones

The table below tracks milestones shipped in `v1.1.0` alongside remaining post-1.1 planned items that remain non-blocking for `v1.x` without breaking frozen Tier-1 core APIs:

| Item | Category | Status | Scope & Rationale |
| --- | --- | --- | --- |
| **VS Code Extension ([editors/vscode/](./editors/vscode/))** | Editor tooling | **Shipped (`v1.1`)** | Zero-dependency VS Code extension with `tw.Class` autocomplete, `v1.1` snippets, and `fw vet` / `$fw-vet` Problems matcher. |
| **In-Page DevTools Overlay ([devtools/](./devtools/))** | Runtime inspection | **Shipped (`v1.1`)** | Zero-prod-byte `-tags fwdev` `devtools.MountOverlay` live signal/owner/perf/heap inspector complementing `devtools.Install`. |
| **HTML Partial Islands ([app/island.go](./app/island.go))** | Selective hydration | **Shipped (`v1.1`)** | `app.Island`, `app.NewIslandRegistry`, `app.MountIslands`, `app.RenderIslandSSR`, `app.DiscoverIslands` (`IslandLoad`, `IslandVisible`, `IslandIdle`, `IslandInteraction`). |
| **`rx.Store[T]` + Lenses ([rx/store.go](./rx/store.go))** | Fine-grained store | **Shipped (`v1.1`)** | `rx.NewStore`, `rx.NewLens`, `rx.ComposeLens`, `rx.Field`, `rx.KeyedField`, and `rx.Writable[T]` field bindings. |
| **Auth & Passkeys ([auth/](./auth/))** | Authentication | **Shipped (`v1.1`)** | Zero-dep HMAC-SHA256 `CookieCodec`, `SessionState`, `RequireAuth`, `AccountLockout`, and WebAuthn Passkey ceremony/challenge helpers, with the `prf` extension (`PasskeyPRF`) to unlock data on the device. |
| **Deterministic UI Simulation ([sim/](./sim/))** | Simulation testing | **Shipped (`v1.1`)** | Multi-seed UI/multi-tab simulation harness with fault injection, invariant checks, delta-debug trace shrinking, and `.fwreplay.json` export. |
| **Typed SQL Server Bridge ([db/](./db/))** | Server data layer | **Shipped (`v1.1`)** | Zero-codegen `database/sql` typed query/action bridge on `!js \|\| !wasm` (empty stub on `js/wasm`). |
| **`ext/sqlite`** | Separate extension module | **Planned** | Optional OPFS/Wasm SQLite worker adapter (`web/workers` separate-artifact split). |
| **`ext/desktop`** | Separate extension module | **Planned** | Optional native desktop host bindings (WebView2 / Wails integration). |
| **`ext/otel`** | Separate extension module | **Planned** | Optional OpenTelemetry exporter bridging `app.Observer` and `rpc.Middleware`. |
| **Chrome DevTools Extension ([devtools-extension/](./devtools-extension/))** | Browser extension | **Shipped (`v1.20`)** | Chrome panel and Recorder export, attached to each release as a zip and submitted to the Chrome Web Store once its secrets are set, complementing built-in `-tags fwdev` `devtools.Install` and `devtools.MountOverlay` shipped today. |
| **TinyGo Tier-2 Compilation (`tinygo` CI lane)** | Alternative compiler | **Planned** | `tinygo build -target=wasm -opt=z` verification and `<= 300 KB` raw minimal bundle target; Tier-1 support is standard Go 1.25+ `GOOS=js GOARCH=wasm`. |
| **WebGL, WebGPU & WebRTC (`web/graphics`, `web/realtime`)** | Tier 3 browser APIs | **Planned** | Not shipped as pure-Go wrappers in `v1.x` (`PLT-8`); integrate WebGL/WebGPU/WebRTC via Strict-CSP `web/interop.Widget` in `v1.x`. |
| **Chromium-Only Hardware & Intentionally Unwrapped Browser APIs (Web Bluetooth, WebUSB, Web Serial, WebHID, Web NFC, Payment Request, Credential Management, FedCM, Compression Streams, Reporting API)** | Browser hardware & niche APIs | **Out of Core (`PLT-16`)** | Intentionally outside core `web/*` — use `web/interop` + `app.Expose` (WebAuthn is wrapped in `auth/`; compression uses Go `compress/gzip`/`compress/flate`; reporting uses `app.WithTelemetry` + `/_fw/telemetry` + `fwlog`; Device Orientation & Motion are wrapped in `web/device`). |
| **Bulk Mount & 1,000-Row Hydration Optimization** | Performance Design Target | **Mount Achieved (`v1.2.0`) / Hydration Planned** | Bulk initial mount reached `1.38x` Vanilla JS (`6/7` within `1.50x`, `1.02x` vs. React 19.2.4 on `d28d50d`, down from `3.999x` in `v1.0.0`); 1,000-row hydration optimization toward `<= 15 ms` post-instantiate remains planned without changing frozen Tier-1 APIs. |
