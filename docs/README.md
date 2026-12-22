<p align="center">
  <img src="../site/static/assets/logo.png" alt="GoWebFrameWerks Logo" width="420" />
</p>

<h1 align="center">GoWebFrameWerks Documentation</h1>

<p align="center">
  <strong>Complete developer guide for GoWebFrameWerks (Go 1.25+, zero external core dependencies).</strong>
</p>

<p align="center">
  <img src="../site/static/assets/mascot.jpg" alt="GoWebFrameWerks Mascot" width="220" />
</p>

<p align="center">
  <a href="https://monstercameron.github.io/GoWebFrameWerks/">Live Showcase &amp; Interactive Demos</a> &middot;
  <a href="https://monstercameron.github.io/GoWebFrameWerks/scale/">Live Scaling Workbench</a> &middot;
  <a href="../README.md">Repository README</a> &middot;
  <a href="../spec.md">Technical Specification</a> &middot;
  <a href="error-codes.md">Error Code Catalog</a>
</p>

---

## Guide Index

Read `00` first to internalize the mental model, then follow `01–19` sequentially or jump directly to the subsystem you need:

| # | Guide | What You Will Learn |
| --- | --- | --- |
| 00 | [Core Concepts & Mental Model](00-concepts.md) | **Read first:** why components run once, `Get(t)` vs. `Peek()` vs. `rx.Untracked()`, `Owner` lifetimes, `WatchSync` vs. `Effect`, non-blocking DOM events, and the 6 classic mistakes (wrong vs. right). |
| 01 | [Getting Started](01-getting-started.md) | Installing GoWebFrameWerks and `cmd/fw`, scaffolding a project, build-tag parity, single-component `app.Mount`, and full-stack SSR+CSR wiring. |
| 02 | [Reactivity (`rx`)](02-reactivity-rx.md) | Explicit `*rx.Track` reads (`rx.New`, `rx.Untracked()`), `Memo`, `WatchSync` (SSR+client) vs. post-mount `Effect`, `Batch`, synchronous `Owner` disposal, O(1) `KeyedList` and `Selector`, `Resource`, `Action`, and scoped DI (`rx.NewKey`, `Provide`/`Use`). |
| 03 | [HTML, Typed CSS & Accessibility](03-html-css-a11y.md) | Sealed `h` HTML/SVG builders (`h.T`, `h.Click`, `h.Submit`, `h.On*`), IME-safe bindings, `h.Ref`/`h.OnMount`, fine-grained control flow, 7-layer `css`, Strict-CSP utility `css/tw`, `a11y` headless widgets (`Dialog`, `Tabs`, `Menu`, `Combobox`, `Tooltip`), `head`, `validate`, and `sanitize`. |
| 04 | [Routing, SSR & HTTP](04-routing-ssr-http.md) | Go 1.22+ `net/http.ServeMux` precedence in `router.Mux`, `router.From(ctx)`, orthogonal `Layout`/`Prefix`, guards, blocking `Loaded`/`LoadedPage`, `KeepAlive`, `LazyBinary` route splitting, `app.Mount`/`app.New`, streaming SSR, O(N) hydration, and HTTP/2 + HTTP/3 delivery. |
| 05 | [RPC, gRPC-WS & Multi-Core Parallelism](05-rpc-grpcws-parallel.md) | Zero-codegen `rpc` (`Query`, `Action` + `Bind`, `Stream`, `Upload`, `rpc.WithMiddleware`), native `rpc/grpcws` multiplexed gRPC over WebSockets + HTTP/2 proxy, and same-binary multi-core `parallel` Web Workers (working on static hosting with no `COOP`/`COEP`) + `SharedRing`. |
| 06 | [Browser Platform, Motion & i18n](06-browser-platform-motion-i18n.md) | All 12 zero-cost-when-unused `web/*` packages (including `web/interop` Strict-CSP JS widgets and `web/workers` vs. `parallel`), GPU-composited `anim` (`SpringSignal`, `Presence`, `ForFLIP`), 100k-row `virtual.List`, reactive CLDR `i18n` with RTL, and `flags`. |
| 07 | [CLI, MCP, Testing & Security](07-cli-mcp-testing-security.md) | Full `fw` CLI reference, 8-check `fw vet`, 5-pillar `fw doclint`, hardened loopback MCP server, Chrome DevTools Wasm integration (`devtools` under `-tags fwdev`), `replay`, headless `testkit`, shell-free `gowasmexec`, and Strict CSP invariants. |
| 08 | [Examples & Benchmarks](08-examples-and-benchmarks.md) | Walkthrough of all 11 graduated examples (including TaskForge full-stack auth + CRUD), live showcase + Scaling Workbench, and full 23-scenario real-Chromium benchmark results vs. Vanilla JS and fair `React.memo` React 19.2.4. |
| 09 | [Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md) | Honest Go/Wasm runtime limits at scale (single binary, monotonic linear memory, main-thread GC, bulk mount), multi-binary splitting, worker-owned datasets, Strict-CSP third-party JS interop (`web/interop` and manual wrappers), and API stability tiers. |
| 10 | [End-to-End Full-Stack Tutorial (TaskForge)](10-end-to-end-tutorial.md) | Step-by-step walkthrough of `examples/11-fullstack-crud-app`: shared `validate` schemas, typed RPC + `rpc.SetCookie`, HMAC-SHA256 sessions + `router.WithGuard`, `a11y.NewDialog` & `a11y.NewTabs`, `testkit` hydration + leak tests, and distroless Docker deployment. |
| 11 | [Coming from React 19 or SolidJS](11-coming-from-react-solid.md) | Complete side-by-side concept mapping table across React 19, SolidJS, and GoWebFrameWerks, plus Go vs. TSX code comparisons for Counter, Keyed Filtered List, and Async Resource + Suspense. |
| 12 | [Security Threat Model](12-security-threat-model.md) | Defense-in-depth matrix (XSS, Strict CSP / Trusted Types, CSRF, HTTP/RPC/gRPC-WS DoS, open redirects, `web/interop` script allowlist, loopback MCP isolation) and explicit out-of-scope operator responsibilities. |
| 13 | [Performance & Scaling Playbook](13-performance-and-scaling-playbook.md) | Actionable production rules: UI vs. Worker data ownership, heap budgets & `GOGC`/`GOMEMLIMIT`, `router.LazyBinary` + `WriteHandoff`/`ConsumeHandoff`, bulk mount mitigation, binary size budgets (`scripts/ci size-report`), and optional `GOEXPERIMENT=simd` / `fw build --simd`. |
| 14 | [Chrome DevTools, Replay & Debugging Guide](14-devtools-and-debugging.md) | Practical `-tags fwdev` guide: Chrome Performance `GoWebFrameWerks` custom tracks, `window.devtoolsFormatters`, `__FW_DEVTOOLS__` console reference, `fw symbolicate` for stripped Wasm panics, deterministic `replay/` + MCP tools, and `fw vet`/`testkit` workflow. |
| 14a | [Chrome DevTools Extension](devtools-extension.md), [Store publishing](devtools-extension-store.md), [Privacy policy](devtools-extension-privacy.md) | The GoWebFrameWerks panel (components, signals, causality, breaks, probes, Elements sync, editable dev-keyed signals), the Recorder export to `.fwreplay.json`, the CSP and permissions, and how the extension is tested and packaged. |
| 15 | [Component Patterns & Architecture](15-component-patterns.md) | Canonical props decision table (`rx.Getter`, `rx.Read`, callbacks, `rx.Writable`), choosing state primitives (`Store`/`Lens`/`Field`/`KeyedField`, `KeyedList`+`Selector`, `storage`/`idb`), the 3-tier state placement rule, splitting large components, and `h.Group`/`a11y`/`tw`+`css`/`h.Shortcut`/`rx.AutoSave` composition. |
| 16 | [GoWebFrameWerks Cookbook](16-cookbook.md) | Copy-pasteable task recipes: `auth` flow (`SessionState`, `CookieCodec`, `RequireAuth`, `AccountLockout`), `rpc.UseOptimistic` + `KeyedList` rollback, `rpc.UsePagedQuery` + `observers.ObserveIntersection` infinite scroll, `rpc.RegisterUpload`, offline-first `storage.Draft`+`rx.AutoSave`+`pwa.MutationQueue`, Strict-CSP `interop.Widget[P]`, multi-tab `sync.Collection`, `rx.History` undo/redo, `rx.AfterCommit` focus, `virtual.List` sortable grid, and `sim.NewHarness`+`testkit.MultiTab`. |
| 17 | [Production Deployment Guide](17-deployment-guide.md) | Production build checklist (`fw release`, 2-pass `wasm-opt`, `fw size`, `go.env`), host-by-host configs (Go `app.Handler`, Nginx, Caddy, Cloudflare Pages, Netlify, Vercel, GitHub Pages) for `application/wasm`, Strict CSP, and `COOP`/`COEP` (`SharedRing` graceful fallback), `router.LazyBinary` splitting, and Wasm memory/GC guidance. |
| 18 | [Troubleshooting & Diagnostics](18-troubleshooting.md) | Symptom-indexed table & fixes: blank-page `.wasm` MIME/loader issues, blocked storage in private mode (`idb.OpenWithFallback`, `interop.SafeGet`), common Go compiler errors, `Effect` vs `WatchSync` SSR rules, hydration mismatches, `SharedRing` COOP/COEP, Chrome Wasm debugging limits (`DX-2`), and all 11 `fw vet` codes. |
| 19 | [Domain-First Apps (Restaurant Demo)](19-domain-first-apps.md) | Architecture of `examples/15-restaurant`: plain-Go domain packages that never import the framework, one `Store.Do`, keyed `Reconcile` with per-row revisions, undo/redo and snapshots, persistence and tab sync, native domain tests plus a thin e2e, a deterministic seeded simulator, which storage to use when (`web/storage` vs. `idb` collections), and where it stops scaling. |

---

## Architecture at a Glance

GoWebFrameWerks is built around a strict, acyclic one-way package DAG with **zero third-party dependencies** in root [go.mod](../go.mod) and **zero `reflect`, `fmt`, `regexp`, `net/http`, or `encoding/json`** linked into client `js/wasm` core packages:

```text
sanitize / internal/errcode / internal/devhook / internal/simdfast / internal/view
   └─▶ rx  (fine-grained reactivity, Owner tree, KeyedList, Resource, Action)
        ├─▶ css      (7-layer @layer typed CSS, 64-bit FNV-1a hashes, BindPx/BindProp)
        │    └─▶ css/tw (Strict-CSP Tailwind-esque typed utilities & class parser)
        ├─▶ h        (sealed typed HTML/SVG builders, events, control flow)
        ├─▶ head     (deepest-wins SSR + reactive <head> directives)
        ├─▶ a11y     (UseID, FocusTrap, Announce, SkipLink, Dialog/Tabs/Menu/Combobox/Tooltip)
        ├─▶ validate (zero-reflection Schema[T] + reactive Form[T])
        ├─▶ i18n     (Bundle, CLDR plurals, reactive formatting, RTL BindDir)
        ├─▶ flags    (context-scoped feature flags & FNV-1a bucketing)
        ├─▶ router   (Go 1.22+ ServeMux matcher, Layout, Prefix, guards, loaders, LazyBinary)
        ├─▶ rpc      (Query, Action, Stream, Upload, unified SSR+HTTP middleware)
        │    └─▶ rpc/grpcws (native gRPC-over-WebSocket multiplexing + HTTP/2 proxy)
        ├─▶ parallel (native goroutine pool + same-binary js/wasm Web Workers)
        ├─▶ web/*    (cache, storage, storage/idb, pwa, realtime, observers,
        │             device, graphics, crypto, intl, workers, interop)
        ├─▶ anim & virtual (SpringSignal, Presence, ForFLIP, windowed List)
        ├─▶ app      (SSRStream/SSRBuffered/SSRCSR, HTTP/2+3 server, Wasm DOM & hydration)
        └─▶ testkit & replay (headless DOM, SSR/hydration round-trips, deterministic replay, leak checks)
```

### Core Invariants Across Every Package

1. **Zero Global Mutable Runtime State:** Reactive schedulers, owners, CSS sinks, router state, RPC registries, i18n bundles, and feature flags are scoped to `*rx.Runtime`, `*app.App`, or per-request `context.Context`. Concurrent SSR requests never bleed state.
2. **Build-Tag Parity:** Portable logic lives in untagged `*.go` files; browser-only calls live in `*_wasm.go` (`//go:build js && wasm`) and server/native implementations in `*_native.go` (`//go:build !js || !wasm`).
3. **Zero-Cost-When-Unused:** Importing only `rx`, `h`, `css`, `router`, and `app` pulls in zero bytes from `parallel`, `anim`, `virtual`, `i18n`, `rpc/grpcws`, `css/tw`, `replay`, or `web/*`. Dev instrumentation (`devtools`) compiles to zero bytes unless `-tags fwdev` is enabled.
4. **Canonical Coded Errors Only:** Every framework error and panic uses a documented `FW-*` code registered in `internal/errcode/errcode.go` and indexed in [error-codes.md](error-codes.md).

---

## Companion Reference Documents

| Document | Purpose |
| --- | --- |
| [api-naming.md](api-naming.md) | API naming scheme: how to predict a name and its parameter order |
| [AVERAGE_APP.md](AVERAGE_APP.md) | One blessed API per job for everyday apps (state, forms, queries, lists, overlays, styling) |
| [WHEN_TO_USE.md](WHEN_TO_USE.md) | Honest positioning and when to choose GoWebFrameWerks vs. Astro, Next.js, SvelteKit, or plain HTML |
| [SECURITY_SCORECARD.md](SECURITY_SCORECARD.md) | Executable 10/10 security scorecard covering CSP, Trusted Types, CSRF, cookies, lockout, and SSR caches |
| [THREAT_MODEL.md](THREAT_MODEL.md) | Explicit threat boundaries and `'wasm-unsafe-eval'` Strict CSP explanation |
| [EXPERIMENTAL_GO_APIS.md](EXPERIMENTAL_GO_APIS.md) | Opt-in Go 1.27+ / Go 1.28-ready APIs behind `-tags fwexp` and `--experimental` |
| [MIGRATING_FROM_GOWEBCOMPONENTS.md](MIGRATING_FROM_GOWEBCOMPONENTS.md) | Step-by-step migration guide from GoWebComponents / VDOM frameworks |
| [../spec.md](../spec.md) | Authoritative v1.x technical specification and wire contracts |
| [../AGENTS.md](../AGENTS.md) | Project-wide engineering baseline, Google Go Style Guide rules, SemVer 2.0.0 discipline |
| [../GOVERNANCE.md](../GOVERNANCE.md) | Stability tiers, RFC process, and release governance |
| [../SECURITY.md](../SECURITY.md) | Vulnerability reporting policy and high-level security boundaries |
| [../SUPPORT.md](../SUPPORT.md) | Supported Go versions, browser matrix, `v1.x` stabilization policy, and bug reporting workflow |
| [../COMPATIBILITY.md](../COMPATIBILITY.md) | SemVer 2.0.0 guarantees, Tier-1 vs. Tier-2 stability tiers, Go 1.25 minimum target decision (`API-9`), deprecation policy, and optional `GOEXPERIMENT=simd` status |
| [API_DESIGN_POLICY.md](API_DESIGN_POLICY.md) | Unified option style (`API-5`), panic-vs-error policy & `-tags fwdev` parity (`API-6`), `Resource` vs. `Action` alignment (`API-4`), `New`/`NewEqual` pairing (`API-7`), deprecated aliases (`API-3`), and Core vs. Advanced surface matrix (`API-8`) |
| [rfcs/README.md](rfcs/README.md) | Lightweight RFC proposal workflow and template for Tier-1 API additions and Tier-2 promotions |
| [../llms.txt](../llms.txt) | Compact quick-reference ruleset tailored for LLM coding agents |
| [error-codes.md](error-codes.md) | Complete catalog of canonical `FW-*` error and panic codes with remediation steps |
| [../notes/DEVLOG.md](../notes/DEVLOG.md) | Chronological engineering milestones, fuzzing catches, and optimization log |
| [../notes/DOGFOOD_LOG.md](../notes/DOGFOOD_LOG.md) | Real-world dogfooding friction log and resolutions from building TaskForge |
| [../notes/CRITICAL_PATH_AUDIT.md](../notes/CRITICAL_PATH_AUDIT.md) | Line-anchored code review checklist for `rx`, hydration, events, and sanitization |
| [../notes/ENGINEERING_NOTES.md](../notes/ENGINEERING_NOTES.md) | Deep-dive design decisions and runtime trade-offs |
| [../notes/review-fixes.md](../notes/review-fixes.md) | Code review findings and hardening fixes applied across core packages |
| [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md) | Frozen-harness benchmark rules, Vanilla JS ceiling invariant, and Mount subset reporting |

---

**Start here:** [00 — Core Concepts &amp; Mental Model &rarr;](00-concepts.md)
