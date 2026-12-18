<p align="center">
  <img src="../docs/assets/logo.png" alt="GoWebFrameWerks Logo" width="420" />
</p>

<h1 align="center">GoWebFrameWerks Documentation</h1>

<p align="center">
  <strong>Complete developer guide for GoWebFrameWerks <code>v0.2.0</code> (Go 1.25+, zero external core dependencies).</strong>
</p>

<p align="center">
  <img src="../docs/assets/mascot.jpg" alt="GoWebFrameWerks Mascot" width="220" />
</p>

<p align="center">
  <a href="https://monstercameron.github.io/GoWebFrameWerks/">Live Showcase &amp; 10 Interactive Demos</a> &middot;
  <a href="https://monstercameron.github.io/GoWebFrameWerks/scale/">Live Scaling Workbench</a> &middot;
  <a href="../README.md">Repository README</a> &middot;
  <a href="../spec.md">Technical Specification</a> &middot;
  <a href="../docs/error-codes.md">Error Code Catalog</a>
</p>

---

## Guide Index

Read these nine guides sequentially to master the entire stack, or jump directly to the subsystem you need:

| # | Guide | What You Will Learn |
| --- | --- | --- |
| 01 | [Getting Started](01-getting-started.md) | Installing `github.com/monstercameron/GoWebFrameWerks@v0.2.0` and `cmd/fw`, scaffolding a project, build-tag parity, single-component `app.Mount`, and full-stack SSR+CSR wiring. |
| 02 | [Reactivity (`rx`)](02-reactivity-rx.md) | Explicit `*rx.Track` reads (`rx.New`, `rx.Untracked()`), `Memo`, `WatchSync` (SSR+client) vs. post-mount `Effect`, `Batch`, synchronous `Owner` disposal, O(1) `KeyedList` and `Selector`, `Resource`, `Action`, and scoped DI (`rx.NewKey`, `Provide`/`Use`). |
| 03 | [HTML, Typed CSS & Accessibility](03-html-css-a11y.md) | Sealed `h` HTML/SVG builders (`h.T`, `h.Click`, `h.Submit`, `h.On`), IME-safe bindings, `h.Ref`/`h.OnMount`, fine-grained control flow (`If`, `Switch`, `For`, `Await`, `Suspense`, `ErrorBoundary`, `Portal`), 7-layer `css`, `a11y`, `head`, `validate`, and `sanitize`. |
| 04 | [Routing, SSR & HTTP](04-routing-ssr-http.md) | Go 1.22+ `net/http.ServeMux` precedence in `router.Mux`, `router.From(ctx)`, orthogonal `Layout`/`Prefix`, guards, blocking `Loaded`/`LoadedPage`, `KeepAlive`, `app.Mount`/`app.New`, streaming SSR, O(N) hydration, and HTTP/2 + HTTP/3 delivery. |
| 05 | [RPC, gRPC-WS & Multi-Core Parallelism](05-rpc-grpcws-parallel.md) | Zero-codegen `rpc` (`Query`, `Action` + `Bind`, `Stream`, `Upload`, `rpc.WithMiddleware`), native `rpc/grpcws` multiplexed gRPC over WebSockets + HTTP/2 proxy, and same-binary multi-core `parallel` Web Workers (working on static hosting with no `COOP`/`COEP`) + `SharedRing`. |
| 06 | [Browser Platform, Motion & i18n](06-browser-platform-motion-i18n.md) | All 11 zero-cost-when-unused `web/*` packages (including `web/workers` vs. `parallel` Web Workers), GPU-composited `anim` (`SpringSignal`, `Presence`, `ForFLIP`), 100k-row `virtual.List`, reactive CLDR `i18n` with RTL, and `flags`. |
| 07 | [CLI, MCP, Testing & Security](07-cli-mcp-testing-security.md) | Full `fw` CLI reference, 8-check `fw vet` (including `FW-VET-EFFECT-SSR`), 5-pillar `fw doclint`, hardened loopback MCP server, Chrome DevTools Wasm integration (`devtools` under `-tags fwdev`), headless `testkit`, shell-free `gowasmexec`, and Strict CSP security invariants. |
| 08 | [Examples & Benchmarks](08-examples-and-benchmarks.md) | Walkthrough of all 10 graduated examples, live GitHub Pages showcase + standalone Scaling Workbench, and full 23-scenario real-Chromium benchmark results vs. Vanilla JS and fair `React.memo` React 19.2.4. |
| 09 | [Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md) | Honest Go/Wasm runtime limits at scale (single binary, monotonic linear memory, main-thread GC, bulk mount), multi-binary splitting, worker-owned datasets, canonical Strict-CSP third-party JS widget wrapper pattern, and `v0.2.0` stability tiers. |

---

## Architecture at a Glance

GoWebFrameWerks is built around a strict, acyclic one-way package DAG with **zero third-party dependencies** in root [go.mod](../go.mod) and **zero `reflect`, `fmt`, `regexp`, `net/http`, or `encoding/json`** linked into client `js/wasm` core packages:

```text
sanitize / internal/errcode / internal/devhook / internal/view
   └─▶ rx  (fine-grained reactivity, Owner tree, KeyedList, Resource, Action)
        ├─▶ css      (7-layer @layer typed CSS, 64-bit FNV-1a hashes, BindPx/BindProp)
        ├─▶ h        (sealed typed HTML/SVG builders, events, control flow)
        ├─▶ head     (deepest-wins SSR + reactive <head> directives)
        ├─▶ a11y     (UseID, FocusTrap, Announce, SkipLink, route focus)
        ├─▶ validate (zero-reflection Schema[T] + reactive Form[T])
        ├─▶ i18n     (Bundle, CLDR plurals, reactive formatting, RTL BindDir)
        ├─▶ flags    (context-scoped feature flags & FNV-1a bucketing)
        ├─▶ router   (Go 1.22+ ServeMux matcher, Layout, Prefix, guards, loaders)
        ├─▶ rpc      (Query, Action, Stream, Upload, unified SSR+HTTP middleware)
        │    └─▶ rpc/grpcws (native gRPC-over-WebSocket multiplexing + HTTP/2 proxy)
        ├─▶ parallel (native goroutine pool + same-binary js/wasm Web Workers)
        ├─▶ web/*    (cache, storage, storage/idb, pwa, realtime, observers,
        │             device, graphics, crypto, intl, workers)
        ├─▶ anim & virtual (SpringSignal, Presence, ForFLIP, windowed List)
        └─▶ app      (SSRStream/SSRBuffered/SSRCSR, HTTP/2+3 server, Wasm DOM & hydration)
             └─▶ testkit (headless DOM, SSR/hydration round-trips, mocks, leak checks)
```

### Core Invariants Across Every Package

1. **Zero Global Mutable Runtime State:** Reactive schedulers, owners, CSS sinks, router state, RPC registries, i18n bundles, and feature flags are scoped to `*rx.Runtime`, `*app.App`, or per-request `context.Context`. Concurrent SSR requests never bleed state.
2. **Build-Tag Parity:** Portable logic lives in untagged `*.go` files; browser-only calls live in `*_wasm.go` (`//go:build js && wasm`) and server/native implementations in `*_native.go` (`//go:build !js || !wasm`).
3. **Zero-Cost-When-Unused:** Importing only `rx`, `h`, `css`, `router`, and `app` pulls in zero bytes from `parallel`, `anim`, `virtual`, `i18n`, `rpc/grpcws`, or `web/*`. Dev instrumentation (`devtools`) compiles to zero bytes unless `-tags fwdev` is enabled.
4. **Canonical Coded Errors Only:** Every framework error and panic uses a documented `FW-*` code registered in `internal/errcode/errcode.go` and indexed in [docs/error-codes.md](../docs/error-codes.md).

---

## Companion Reference Documents

| Document | Purpose |
| --- | --- |
| [../spec.md](../spec.md) | Authoritative v1.0 technical specification and wire contracts |
| [../AGENTS.md](../AGENTS.md) | Project-wide engineering baseline, Google Go Style Guide rules, SemVer 2.0.0 discipline |
| [../DEVLOG.md](../DEVLOG.md) | Chronological engineering milestones, fuzzing catches, and optimization log |
| [../llms.txt](../llms.txt) | Compact quick-reference ruleset tailored for LLM coding agents |
| [../docs/error-codes.md](../docs/error-codes.md) | Complete catalog of canonical `FW-*` error and panic codes with remediation steps |
| [../docs/ENGINEERING_NOTES.md](../docs/ENGINEERING_NOTES.md) | Deep-dive design decisions and runtime trade-offs |
| [../docs/review-fixes.md](../docs/review-fixes.md) | Code review findings and hardening fixes applied across core packages |
| [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md) | Frozen-harness benchmark rules, Vanilla JS ceiling invariant, and Mount subset reporting |

---

**Start here:** [01 — Getting Started &rarr;](01-getting-started.md)
