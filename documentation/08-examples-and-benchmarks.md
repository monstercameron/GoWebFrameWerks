# 08 — Examples & Benchmarks

Explore all 10 interactive WebAssembly demos live in your browser at **[https://monstercameron.github.io/GoWebFrameWerks/](https://monstercameron.github.io/GoWebFrameWerks/)**, launch the standalone **[Scaling Workbench (`scale.wasm`)](https://monstercameron.github.io/GoWebFrameWerks/scale/)**, inspect the runnable Go source in `examples/` and `scale-demo/`, and review our complete, governance-compliant Chromium benchmark results against Vanilla JS and fair `React.memo` React 19.2.4.

---

## Standalone Scaling Workbench (`docs/scale/`)

In addition to the 10-demo main showcase, GoWebFrameWerks ships a standalone multi-binary **[Scaling Workbench](https://monstercameron.github.io/GoWebFrameWerks/scale/)** (deployed in `docs/scale/` and built from `scale-demo/`):

- **Multi-Binary Area Splitting:** Boots its own isolated `scale.wasm` entrypoint so navigating between the main showcase and the workbench reclaims 100% of Wasm linear memory.
- **Off-Thread 100,000-Row Web Workers (Zero `COOP`/`COEP`):** Stores 100,000 packed pointer-free rows inside real same-binary `parallel` Web Workers on GitHub Pages (verifiable live via `pool.UsingWebWorkers()` and `pool.WorkerCount()`) and ships only the visible viewport window via zero-copy Transferable `parallel.Bytes`.
- **100k-Row Virtualization & Telemetry:** Combines `virtual.List`, live Go Heap & Wasm Linear Memory telemetry (`runtime.ReadMemStats`), multi-core speedup benchmarks, and a Strict-CSP third-party JS canvas widget (`docs/scale/chart_widget.js`).

Read the full architectural breakdown in [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md).

---

## 10 Graduated Examples

Each example lives under `examples/` with portable shared UI, a `js/wasm` client entrypoint, a native SSR server entrypoint, and a `testkit` test suite (`example_test.go`). All 10 compile cleanly for both native Go and `GOOS=js GOARCH=wasm`.

| # | Example | Source | Packages & Patterns Demonstrated |
| --- | --- | --- | --- |
| 01 | **Minimal Counter** | [examples/01-counter/ui.go](../examples/01-counter/ui.go) | Zero-bloat `rx.New`, `rx.NewMemo`, `h.BindInt`, `css.Style` composition |
| 02 | **Todo List with Typed CSS** | [examples/02-todo-typed-css/ui.go](../examples/02-todo-typed-css/ui.go) | `rx.KeyedList`, O(1) `rx.Selector`, IME-safe `h.BindValue`, `a11y.UseID`, 7-layer `css` |
| 03 | **Forms & Validation** | [examples/03-forms-validation/ui.go](../examples/03-forms-validation/ui.go) | Shared zero-reflect `validate.Schema`, `validate.Form`, `ApplyRPCError`, `a11y.Announce`, `css.When` |
| 04 | **i18n & RTL Dashboard** | [examples/04-i18n-rtl-dashboard/ui.go](../examples/04-i18n-rtl-dashboard/ui.go) | 5 locales (`en`, `es`, `de`, `ar`, `ru`), CLDR plurals, `web/intl`, reactive `i18n.BindDir` RTL flip |
| 05 | **Router, Layouts & Guards** | [examples/05-router-layouts-guards/ui.go](../examples/05-router-layouts-guards/ui.go) | Orthogonal `Layout` + `Prefix`, `WithGuard`, `SafeLocalRedirect`, `LoadedPage`, `KeepAlive`, `RevalidateOnQuery`, `OnBeforeLeave`, deepest-wins `head` |
| 06 | **Full-Stack RPC & Streaming SSR** | [examples/06-fullstack-rpc-ssr/ui/app.go](../examples/06-fullstack-rpc-ssr/ui/app.go) | `rpc.Query`/`Action`/`Stream`, unified middleware, `h.Suspense` + `h.Await`, `app.WithPreWasmStreamSwap` |
| 07 | **Animations, ForFLIP & 10k Virtual List** | [examples/07-animations-flip-virtual/ui.go](../examples/07-animations-flip-virtual/ui.go) | `anim.NewSpringSignal`, `anim.Presence`, 4-phase WAAPI `anim.ForFLIP`, 10,000-row `virtual.List` |
| 08 | **Offline-First PWA & IndexedDB** | [examples/08-offline-pwa-idb/ui.go](../examples/08-offline-pwa-idb/ui.go) | `storage.LocalSignal`, `idb` migrations & `Fut`/`Then` transactions, `pwa.Online`, `pwa.MutationQueue` with 409 conflict handling |
| 09 | **Enterprise 1,000-Row Live Grid** | [examples/09-enterprise-1k-grid/ui.go](../examples/09-enterprise-1k-grid/ui.go) | O(1) per-cell `KeyedList` updates, O(1) `Selector` row highlights, LIS keyed moves, `h.ErrorBoundary` reset, `h.Portal` / `app.PortalSlot` |
| 10 | **Multi-Core Parallel Web Workers** | [examples/10-parallel-workers/ui/app.go](../examples/10-parallel-workers/ui/app.go) | Same-binary `parallel.Pool`, zero-copy Transferable `parallel.Bytes`, `parallel.Map`, `parallel.SyncList` into `rx.KeyedList`, `SharedRing` under `COOP`/`COEP` |

Run all 10 example test suites locally:

```powershell
go test -count=1 ./examples/...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./examples/...
```

---

## Real Chromium Benchmarks (`bench/vs-react`)

All browser timings below come directly from the fresh `v0.2.0` Playwright Chromium run (`2026-12-18`, `GOEXPERIMENT=nojsonv2,simd -tags production -trimpath -ldflags='-s -w'`), executed under the frozen-harness rules in [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md):

- **Targets tested in the same Chromium session:**
  - **Vanilla JS (ES2022):** Direct DOM + `cloneNode(true)` + `DocumentFragment` ceiling (0 framework or Wasm cost).
  - **React 19.2.4 (Fair `React.memo`):** Production React 19.2.4 with fair `React.memo` row memoization.
  - **GoWebFrameWerks (`v0.2.0` Wasm `simd128`):** Pure-Go `app.wasm` + strict-CSP loader.
- **Measurement boundary:** `3` warm-up runs + `15` measured iterations; timer starts at `t0 = performance.now()`, runs the state update + DOM mutation synchronously, forces synchronous layout via `void benchRoot.offsetHeight`, and stops immediately after.
- **Integrity verification:** **23 / 23 scenarios** achieve 100% bit-for-bit identical `domNodes` and FNV-1a DOM `checksum` across Vanilla JS, React 19.2.4, and GoWebFrameWerks, with **0 `SANITY_WARN`** flags.
- **Headline Summary:** Overall **`1.48x`** GeoMean vs. React 19.2.4 (**`14/23`** faster-or-tied, **`7/23`** `>= 2x`) &middot; **`2.60x`** GeoMean vs. Vanilla JS &middot; Updates subset **`2.15x`** GeoMean vs. React 19.2.4.

---

### 1. Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](../bench/vs-react/BENCHMARK_GOVERNANCE.md) §4 and [AGENTS.md](../AGENTS.md) §3.4, initial mount and bulk-DOM creation are always reported first so incremental reactive wins never obscure first-paint costs.

- **Mount Subset Geometric Mean vs. React 19.2.4:** **`0.63x`** (currently slower than React 19.2.4 on bulk initial mount; `0 / 7` meet the `>= 2.0x` bar)
- **Mount Subset Geometric Mean vs. Vanilla JS Ceiling:** **`2.95x`**

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` | 8,002 | 44.7 (58.6) | 61.0 (83.3) | 106.3 (123.6) | 0.57x | 2.38x |
| `krause-replace-1k` | 8,002 | 40.6 (49.4) | 56.5 (69.1) | 137.8 (160.8) | 0.41x | 3.39x |
| `core-list-render` | 601 | 4.0 (6.1) | 6.4 (8.0) | 10.5 (18.0) | 0.61x | 2.63x |
| `deep-render` | 511 | 4.0 (5.4) | 6.1 (9.3) | 6.8 (20.4) | 0.90x | 1.70x |
| `content-render` | 601 | 5.0 (7.3) | 7.7 (10.1) | 9.0 (28.1) | 0.86x | 1.80x |
| `core-append` | 901 | 1.7 (3.3) | 4.9 (5.6) | 5.6 (25.7) | 0.88x | 3.29x |
| `primitive-append` | 751 | 1.1 (1.9) | 4.3 (5.4) | 10.1 (77.5) | 0.43x | 9.18x |

> **Why initial bulk mount is slower in `0.x`:** Constructing 1,000+ keyed rows simultaneously allocates per-row reactive owners, bindings, and element descriptors inside Go's Wasm linear-memory GC heap. `v0.2.0` adds `rx` 64-item `compNode` & `selectorKey` slabs, `SafeTag` fast paths, `startStreamObserver` `subtree:false` teardown, and `simd/archsimd` Wasm `simd128` HTML escaping — bringing `deep-render` to `6.8 ms` (`0.90x` React) and `core-append` to `5.6 ms` (`0.88x` React). Closing the remaining 1,000-row allocation gap to Vanilla JS remains an active `0.x` priority; for large datasets today, always virtualize with `virtual.List` and preserve hot views with `router.KeepAlive()` (see [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md)).

---

### 2. Incremental Reactive Updates & Keyed Mutations (16 Scenarios)

Once mounted, GoWebFrameWerks's fine-grained signal graph, O(1) `Selector`, O(1) `KeyedList` row updates, and LIS DOM reconciler bypass virtual-DOM tree diffing completely — averaging **`2.15x` faster than fair `React.memo` React 19.2.4** and matching the Vanilla JS ceiling on 1,000-row swaps (`0.94x`), selection (`0.99x`), 10th-row updates (`1.05x`), and row removal (`1.10x`):

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-swap-rows` | 8,002 | 3.4 (5.4) | 45.1 (57.3) | **3.2** (15.4) | **14.09x** | 0.94x |
| `deep-update` | 511 | 0.1 (0.3) | 2.5 (3.7) | **0.6** (1.8) | **4.17x** | 6.00x |
| `deep-refresh` | 511 | 0.0 (0.0) | 1.6 (3.1) | **0.4** (0.6) | **4.00x** | — |
| `krause-clear-1k` | 2 | 3.4 (5.6) | 13.8 (18.6) | **4.3** (6.5) | **3.21x** | 1.26x |
| `enterprise-subtree-update` | 497 | 0.4 (0.8) | 3.1 (3.9) | **1.1** (1.9) | **2.82x** | 2.75x |
| `krause-remove-row` | 7,994 | 3.1 (7.4) | 8.7 (12.6) | **3.4** (18.9) | **2.56x** | 1.10x |
| `content-update` | 601 | 1.2 (1.9) | 5.4 (8.1) | **2.3** (5.7) | **2.35x** | 1.92x |
| `krause-select-row` | 8,002 | 13.4 (16.7) | 24.4 (28.3) | **13.2** (22.8) | **1.85x** | 0.99x |
| `krause-update-10th` | 8,002 | 13.2 (19.9) | 25.4 (30.6) | **13.8** (31.0) | **1.84x** | 1.05x |
| `core-stress-update` | 601 | 1.6 (2.1) | 4.5 (7.0) | **2.6** (4.7) | **1.73x** | 1.63x |
| `core-filter` | 199 | 0.4 (0.7) | 3.8 (5.2) | **2.5** (4.4) | **1.52x** | 6.25x |
| `core-refresh` | 601 | 0.0 (0.1) | 0.6 (1.0) | **0.4** (0.6) | **1.50x** | — |
| `core-update` | 601 | 0.9 (1.6) | 3.4 (4.1) | **2.5** (4.0) | **1.36x** | 2.78x |
| `primitive-attribute-update` | 601 | 0.6 (0.8) | 3.3 (4.7) | **3.3** (10.8) | **1.00x** | 5.50x |
| `primitive-remove` | 451 | 0.3 (0.7) | 2.5 (3.9) | 2.6 (3.2) | 0.96x | 8.67x |
| `primitive-text-update` | 601 | 1.3 (4.2) | 5.6 (7.8) | 6.2 (10.0) | 0.90x | 4.77x |

### Reproducing Chromium Benchmarks & E2E Security Suite

`bench/vs-react/fw/app.wasm` is intentionally **not** committed to Git; build it directly from source before benchmarking (the harness automatically records `fwWasmSha256` and `gitCommit` in `results-compare.json`):

```bash
# Build production GoWebFrameWerks benchmark Wasm binary from source (Linux/macOS)
GOOS=js GOARCH=wasm go build -tags production -trimpath -ldflags='-s -w' -o bench/vs-react/fw/app.wasm ./bench/vs-react/fw

# Run all 3 targets (Vanilla JS, fair React.memo React 19.2.4, GoWebFrameWerks) in Chromium
node bench/vs-react/run.mjs --target=all

# Run the 11-check real Chromium E2E & security suite (Strict CSP, negative CSP proof, 1,000-cycle leak check, hydration, PWA, workers)
go run ./bench/e2e/build
node bench/e2e/run-e2e.mjs
```

```powershell
# Windows PowerShell equivalent
$env:GOOS='js'; $env:GOARCH='wasm'; go build -tags production -trimpath -ldflags='-s -w' -o bench/vs-react/fw/app.wasm ./bench/vs-react/fw
Remove-Item Env:GOOS, Env:GOARCH
node bench/vs-react/run.mjs --target=all
go run ./bench/e2e/build
node bench/e2e/run-e2e.mjs
```

---

## Native Go Microbenchmarks (Strictly Separated from Browser Wasm)

> **Governance Notice:** Per [Benchmark Governance](../bench/vs-react/BENCHMARK_GOVERNANCE.md) §5, native Go `testing.B` microbenchmarks measure host-CPU Go execution (SSR, signal scheduling, validation, and list math) without `js/wasm` marshaling or Blink layout costs. They are **never** comparable to Chromium browser `ms` timings above.

Run native Go benchmarks on your machine with:

```powershell
go test -bench=. -benchmem ./rx ./css ./router ./h ./app ./examples/...
```

Representative native Go throughput recorded during `0.x` development (see [DEVLOG.md](../DEVLOG.md)):

- `rx` `BenchmarkSignalMemoEffect`: `441.9 ns/op`, `248 B/op`, `4 allocs/op`
- `rx` `BenchmarkKeyedList1000SingleUpdate`: `264.6 ns/op`, `56 B/op`, `2 allocs/op`
- `examples/01-counter`: `245 ns/op` (`1 alloc/op`)
- `examples/03-forms-validation`: `536 ns/op` (`0 allocs/op`)
- `examples/07-animations-flip-virtual`: `virtual` 10k scroll `4.5 ns/op` (`0 allocs/op`), spring step `83.8 ns/op` (`0 allocs/op`)

---

**Previous:** [&larr; 07 — CLI, MCP, Testing &amp; Security](07-cli-mcp-testing-security.md) &middot; **Next:** [09 — Scaling Go/Wasm &amp; JS Interop &rarr;](09-scaling-and-js-interop.md)
