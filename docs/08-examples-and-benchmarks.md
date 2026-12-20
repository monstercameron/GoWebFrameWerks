# 08 — Examples & Benchmarks

Explore all 10 interactive WebAssembly demos live in your browser at **[https://monstercameron.github.io/GoWebFrameWerks/](https://monstercameron.github.io/GoWebFrameWerks/)**, launch the standalone **[Scaling Workbench (`scale.wasm`)](https://monstercameron.github.io/GoWebFrameWerks/scale/)**, inspect the runnable Go source in `examples/` and `scale-demo/`, and review our complete, governance-compliant Chromium benchmark results against Vanilla JS and fair `React.memo` React 19.2.4.

---

## Standalone Scaling Workbench (`docs/scale/`)

In addition to the 10-demo main showcase, GoWebFrameWerks ships a standalone multi-binary **[Scaling Workbench](https://monstercameron.github.io/GoWebFrameWerks/scale/)** (deployed in `docs/scale/` and built from `scale-demo/`):

- **Multi-Binary Area Splitting:** Boots its own isolated `scale.wasm` entrypoint so navigating between the main showcase and the workbench reclaims 100% of Wasm linear memory.
- **Off-Thread 100,000-Row Web Workers (Zero `COOP`/`COEP`):** Stores 100,000 packed pointer-free rows inside real same-binary `parallel` Web Workers on GitHub Pages (verifiable live via `pool.IsUsingWebWorkers()` and `pool.WorkerCount()`) and ships only the visible viewport window via zero-copy Transferable `parallel.Bytes`.
- **100k-Row Virtualization & Telemetry:** Combines `virtual.List`, live Go Heap & Wasm Linear Memory telemetry (`runtime.ReadMemStats`), multi-core speedup benchmarks, and a Strict-CSP third-party JS canvas widget (`docs/scale/chart_widget.js`).

Read the full architectural breakdown in [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md).

---

## 14 Graduated Examples

Each example lives under `examples/` with portable shared UI, a `js/wasm` client entrypoint (except library-only example 13), a native SSR server entrypoint, and a `testkit`/unit test suite. All 14 compile cleanly for both native Go and `GOOS=js GOARCH=wasm`.

| # | Example | Source | Packages & Patterns Demonstrated |
| --- | --- | --- | --- |
| 01 | **Minimal Counter** | [examples/01-counter/ui.go](../examples/01-counter/ui.go) | Zero-bloat `rx.New`, `rx.NewMemo`, `h.TextInt`, `css.Style` composition |
| 02 | **Todo List with Typed CSS** | [examples/02-todo-typed-css/ui.go](../examples/02-todo-typed-css/ui.go) | `rx.KeyedList`, O(1) `rx.Selector`, IME-safe `h.BindValue`, `a11y.UseID`, 7-layer `css` |
| 03 | **Forms & Validation** | [examples/03-forms-validation/ui.go](../examples/03-forms-validation/ui.go) | Shared zero-reflect `validate.Schema`, `validate.Form`, `ApplyRPCError`, `a11y.Announce`, `css.When` |
| 04 | **i18n & RTL Dashboard** | [examples/04-i18n-rtl-dashboard/ui.go](../examples/04-i18n-rtl-dashboard/ui.go) | 5 locales (`en`, `es`, `de`, `ar`, `ru`), CLDR plurals, `web/intl`, reactive `i18n.BindDir` RTL flip |
| 05 | **Router, Layouts & Guards** | [examples/05-router-layouts-guards/ui.go](../examples/05-router-layouts-guards/ui.go) | Orthogonal `Layout` + `Prefix`, `WithGuard`, `SafeLocalRedirect`, `LoadedPage`, `KeepAlive`, `RevalidateOnQuery`, `OnBeforeLeave`, deepest-wins `head` |
| 06 | **Full-Stack RPC & Streaming SSR** | [examples/06-fullstack-rpc-ssr/ui/app.go](../examples/06-fullstack-rpc-ssr/ui/app.go) | `rpc.Query`/`Action`/`Stream`, unified middleware, `h.Suspense` + `h.Await`, `app.WithPreWasmStreamSwap` |
| 07 | **Animations, ForFLIP & 10k Virtual List** | [examples/07-animations-flip-virtual/ui.go](../examples/07-animations-flip-virtual/ui.go) | `anim.NewSpringSignal`, `anim.Presence`, 4-phase WAAPI `anim.ForFLIP`, 10,000-row `virtual.List` |
| 08 | **Offline-First PWA & IndexedDB** | [examples/08-offline-pwa-idb/ui.go](../examples/08-offline-pwa-idb/ui.go) | `storage.LocalSignal`, `idb` migrations & `Fut`/`Then` transactions, `pwa.Online`, `pwa.MutationQueue` with 409 conflict handling |
| 09 | **Enterprise 1,000-Row Live Grid** | [examples/09-enterprise-1k-grid/ui.go](../examples/09-enterprise-1k-grid/ui.go) | O(1) per-cell `KeyedList` updates, O(1) `Selector` row highlights, LIS keyed moves, `h.ErrorBoundary` reset, `h.Portal` / `app.PortalSlot` |
| 10 | **Multi-Core Parallel Web Workers** | [examples/10-parallel-workers/ui/app.go](../examples/10-parallel-workers/ui/app.go) | Same-binary `parallel.Pool`, zero-copy Transferable `parallel.Bytes`, `parallel.Map`, `parallel.SyncList` into `rx.KeyedList`, `SharedRing` under `COOP`/`COEP` |
| 11 | **Full-Stack Auth & CRUD (TaskForge)** | [examples/11-fullstack-crud-app/ui/app.go](../examples/11-fullstack-crud-app/ui/app.go) | Shared `validate.Schema`, HMAC-SHA256 `HttpOnly` sessions + `rpc.SetCookie`, `router.WithGuard`, `a11y.NewTabs` & `a11y.NewDialog`, `testkit` hydration/leak suite, distroless Docker (see [10 — End-to-End Full-Stack Tutorial](10-end-to-end-tutorial.md)) |
| 12 | **Classic Offline Notepad Journal** | [examples/12-notepad-journal/ui.go](../examples/12-notepad-journal/ui.go) | Local-first `idb.OpenWithFallback`, blocked-storage resilience, cross-tab `BroadcastChannel`, crash-safe draft recovery, `a11y.Menubar`/`Menu`/`Dialog`, `h.Shortcut`, `testkit.MultiTab` |
| 13 | **Strict-CSP JS Widget Wrappers** | [examples/13-js-widget-wrappers/wrappers.go](../examples/13-js-widget-wrappers/wrappers.go) | Portable `web/interop.Widget` reference wrappers (`ChartWidget`, `CodeEditorWidget`, `MapWidget`, `DataGridWidget`) with strict SRI script policies, SSR fallbacks, and leak-free disposal |
| 14 | **Product Catalogue (Islands, Auto Mode & DerivedList)** | [examples/14-islands-auto-derived/ui.go](../examples/14-islands-auto-derived/ui.go) | 2,000-item `rx.KeyedList`, single `rx.NewDerivedList` (`Filter` + `Compare` + `Deps`), `virtual.List`, `rx.Transition` + `rx.IsPending`, `h.Static`, `app.ModeAuto` with real `/_fw/auto` server re-render, `//fw:island` + `app.NewIslandRegistry`/`app.MountIslands` |

### Beyond the Graduated Set: Restaurant Terminal (Example 15)

[`examples/15-restaurant`](../examples/15-restaurant) is a complete table-management, ordering, kitchen and billing app in six languages: plain-Go domain packages (`money`, `menu`, `pos`, `sim`, `report`) that never import the framework, one `Store.Do` entry point, keyed reconciliation with per-row revisions, undo, tab sync, and a deterministic simulator. [19 — Domain-First Apps](19-domain-first-apps.md) walks through its architecture.

### Run Examples Locally

Run any example (`01-counter` through `14-islands-auto-derived`) in a real browser with one command (the server auto-builds its `js/wasm` client bundle into its gitignored `dist/` directory on first run via `examples/internal/assets`):

```powershell
go run ./examples/01-counter/server
```

Set `ADDR=127.0.0.1:9000` (or `PORT=9000`) to pick a custom address, or `FW_REBUILD=1` to force rebuilding `dist/` after framework changes. See [examples/README.md](../examples/README.md) for all environment variables and details.

Verify all 14 examples end-to-end in headless Chromium (zero-dependency CDP), plus run unit tests and Wasm builds:

```powershell
node examples/smoke.mjs
go test -count=1 ./examples/...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./examples/...
Remove-Item Env:GOOS, Env:GOARCH
```

---

## Real Chromium Benchmarks (`bench/vs-react`)

All browser timings below come directly from [../bench/vs-react/results-compare.json](../bench/vs-react/results-compare.json) (`2026-12-18T19:52:18Z`, commit `b40a5745aa73`, `fwWasmSha256: 1fc294eeb97d`, `4,458,333` bytes, built on Linux x86_64 CI with standard default production flags `-tags production -trimpath -ldflags='-s -w'`), executed as a 3-run median + spread aggregation (`node bench/vs-react/multi-run.mjs --runs=3 --target=all`) under the frozen-harness rules in [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md):

- **Targets tested in the same Chromium session (`node bench/vs-react/multi-run.mjs --runs=3 --target=all`):**
  - **Vanilla JS (ES2022):** Direct DOM + `cloneNode(true)` + `DocumentFragment` ceiling (0 framework or Wasm cost).
  - **React 19.2.4 (Fair `React.memo`):** Production React 19.2.4 with fair `React.memo` row memoization.
  - **GoWebFrameWerks (`v1.2.1` default production build):** Pure-Go `app.wasm` + strict-CSP loader. <!-- fw:history -->
- **Measurement boundary:** `3` full runs × (`3` warm-up runs + `15` measured iterations); timer starts at `t0 = performance.now()`, runs the state update + DOM mutation synchronously, forces synchronous layout via `void benchRoot.offsetHeight`, and stops immediately after.
- **Integrity verification:** **23 / 23 scenarios** achieve 100% bit-for-bit identical `domNodes` and FNV-1a DOM `checksum` across Vanilla JS, React 19.2.4, and GoWebFrameWerks (**`0`** sanity warnings).
- **Headline Summary:** Overall **`2.39x`** GeoMean vs. React 19.2.4 (**`21/23`** faster-or-tied, **`14/23`** `>= 2x`) &middot; **`1.46x`** GeoMean vs. Vanilla JS &middot; Updates subset (16) **`3.37x`** GeoMean vs. React 19.2.4.

---

### 1. Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](../bench/vs-react/BENCHMARK_GOVERNANCE.md) §4 and [AGENTS.md](../AGENTS.md) §3.4, initial mount and bulk-DOM creation are always reported first so incremental reactive wins never obscure first-paint costs.

- **Mount Subset Geometric Mean vs. React 19.2.4:** **`1.09x`** faster than React 19.2.4 (`5 / 7` faster-or-tied)
- **Mount Subset Geometric Mean vs. Vanilla JS Ceiling:** **`1.49x`** (`3`-run spread: `min..max = 1.478..1.537`, `IQR = 0.029`, `relSpread = 3.89%`)

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla | 3-Run Spread |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` | 8,002 | 47.9 (66.4) | 55.6 (72.2) | 58.2 (77.2) | 0.96x | 1.22x | 10.8% |
| `krause-replace-1k` | 8,002 | 36.9 (77.3) | 55.0 (67.7) | **50.3** (59.1) | **1.09x** | 1.36x | 8.0% |
| `core-list-render` | 601 | 3.3 (3.6) | 4.7 (7.2) | 5.1 (9.5) | 0.92x | 1.55x | 5.0% |
| `deep-render` | 511 | 3.1 (3.3) | 4.4 (6.5) | **4.3** (4.9) | **1.02x** | 1.39x | 4.8% |
| `content-render` | 601 | 4.4 (4.9) | 5.5 (6.0) | **5.5** (5.7) | **1.00x** | 1.25x | 1.8% |
| `core-append` | 901 | 1.5 (2.8) | 3.4 (3.9) | **2.7** (7.8) | **1.26x** | 1.80x | 0.0% |
| `primitive-append` | 751 | 0.9 (1.0) | 2.7 (3.2) | **1.8** (23.4) | **1.50x** | 2.00x | 34.6% |

---

### 2. Incremental Reactive Updates & Keyed Mutations (16 Scenarios)

Once mounted, GoWebFrameWerks's fine-grained signal graph, O(1) `Selector`, O(1) `KeyedList` row updates, and LIS DOM reconciler bypass virtual-DOM tree diffing completely — averaging **`3.37x` faster than fair `React.memo` React 19.2.4** (`16 / 16` update scenarios faster, `14 / 23` overall `>= 2x`):

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla | 3-Run Spread |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-swap-rows` | 8,002 | 3.2 (8.3) | 45.0 (62.3) | **3.5** (7.5) | **12.86x** | 1.09x | 20.7% |
| `deep-refresh` | 511 | 0.0 (0.1) | 0.7 (1.2) | **0.1** (0.2) | **7.00x** | — | 28.6% |
| `deep-update` | 511 | 0.1 (0.2) | 1.3 (1.7) | **0.2** (0.3) | **6.50x** | 2.00x | 0.0% |
| `enterprise-subtree-update` | 497 | 0.1 (0.2) | 0.9 (1.0) | **0.2** (0.3) | **4.50x** | 2.00x | 0.0% |
| `core-filter` | 199 | 0.3 (0.4) | 2.6 (3.1) | **0.6** (0.7) | **4.33x** | 2.00x | 57.1% |
| `primitive-remove` | 451 | 0.2 (0.3) | 1.5 (1.8) | **0.4** (0.5) | **3.75x** | 2.00x | 0.0% |
| `krause-clear-1k` | 2 | 3.8 (7.9) | 14.3 (20.8) | **4.2** (5.0) | **3.40x** | 1.11x | 21.0% |
| `core-refresh` | 601 | 0.0 (0.0) | 0.3 (0.4) | **0.1** (0.2) | **3.00x** | — | 33.3% |
| `content-update` | 601 | 1.2 (1.3) | 4.3 (5.1) | **1.5** (2.1) | **2.87x** | 1.25x | 6.6% |
| `primitive-attribute-update` | 601 | 0.4 (0.6) | 2.4 (2.7) | **0.9** (1.1) | **2.67x** | 2.25x | 11.1% |
| `krause-remove-row` | 7,994 | 2.9 (5.8) | 8.1 (9.5) | **3.3** (7.4) | **2.45x** | 1.14x | 14.3% |
| `core-update` | 601 | 0.6 (0.8) | 2.4 (2.7) | **1.0** (1.0) | **2.40x** | 1.67x | 10.0% |
| `core-stress-update` | 601 | 1.1 (1.3) | 3.4 (3.6) | **1.6** (1.7) | **2.13x** | 1.45x | 24.9% |
| `primitive-text-update` | 601 | 1.5 (1.7) | 3.7 (4.5) | **1.8** (2.2) | **2.06x** | 1.20x | 16.7% |
| `krause-update-10th` | 8,002 | 15.2 (23.6) | 26.8 (36.3) | **14.8** (18.6) | **1.81x** | **0.97x** | 4.0% |
| `krause-select-row` | 8,002 | 15.5 (23.7) | 26.4 (33.0) | **14.8** (20.9) | **1.78x** | **0.95x** | 10.7% |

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

Representative native Go throughput recorded on `go1.27.3 windows/arm64` (`v0.2.1`, see [DEVLOG.md](../notes/DEVLOG.md)): <!-- fw:history -->

- `rx` `BenchmarkKeyedList1000SingleUpdate`: **`263.2 ns/op`**, `56 B/op`, `2 allocs/op`
- `rx` `BenchmarkSignalMemoEffect`: **`460.5 ns/op`**, `240 B/op`, `3 allocs/op`
- `rx` `BenchmarkMount1000RowOwnersAndWatches`: **`402.9 µs/op`**, `2,035 allocs/op`
- `examples/01-counter` `BenchmarkCounterUpdate`: **`265.5 ns/op`**, `32 B/op`, `1 alloc/op`
- `examples/03-forms-validation` `BenchmarkFormValidate`: **`569.1 ns/op`**, `0 B/op`, `0 allocs/op`
- `examples/07-animations-flip-virtual`: `BenchmarkVirtual10kScroll` **`4.63 ns/op`** (`0 allocs/op`), `BenchmarkSpringStep` **`86.77 ns/op`** (`0 allocs/op`)

### Optional Hardware SIMD (`internal/simdfast`, `GOEXPERIMENT=simd`, ARM64 NEON)

| Kernel (`internal/simdfast`) | Scalar (`ns/op`) | ARM64 NEON (`ns/op`) | Throughput | Speedup |
| --- | ---: | ---: | ---: | ---: |
| `FindCSSUnsafeByte` (576 B) | 435.9 | **17.96** | 32.1 GB/s | **24.27x** |
| `CountMatchingUint8` (100 KB) | 40,219 | **2,837** | 35.3 GB/s | **14.18x** |
| `FindURLSpecialByte` (525 B) | 242.2 | **19.94** | 26.3 GB/s | **12.15x** |
| `FindHTMLEscapeText` (550 B) | 223.9 | **19.00** | 29.0 GB/s | **11.78x** |
| `FindHTMLEscapeAttr` (590 B) | 226.8 | **23.12** | 25.5 GB/s | **9.81x** |
| `SumUint32` (100k u32 / 400 KB) | 30,875 | **11,791** | 33.9 GB/s | **2.62x** |

---

**Previous:** [&larr; 07 — CLI, MCP, Testing &amp; Security](07-cli-mcp-testing-security.md) &middot; **Next:** [09 — Scaling Go/Wasm &amp; JS Interop &rarr;](09-scaling-and-js-interop.md)
