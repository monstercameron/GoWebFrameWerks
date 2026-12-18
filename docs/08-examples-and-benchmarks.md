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
| 11 | **Full-Stack Auth & CRUD (TaskForge)** | [examples/11-fullstack-crud-app/ui/app.go](../examples/11-fullstack-crud-app/ui/app.go) | Shared `validate.Schema`, HMAC-SHA256 `HttpOnly` sessions + `rpc.SetCookie`, `router.WithGuard`, `a11y.NewTabs` & `a11y.NewDialog`, `testkit` hydration/leak suite, distroless Docker (see [10 — End-to-End Full-Stack Tutorial](10-end-to-end-tutorial.md)) |

Run all 10 example test suites locally:

```powershell
go test -count=1 ./examples/...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./examples/...
```

---

## Real Chromium Benchmarks (`bench/vs-react`)

All browser timings below come directly from [../bench/vs-react/results-compare.json](../bench/vs-react/results-compare.json) (`2026-12-18T06:07:38Z`, `fwWasmSha256: cf16fa4f84ab`, `4,250,897` bytes, built with standard default production flags `GOEXPERIMENT=nojsonv2 -tags production -trimpath -ldflags='-s -w'`), executed under the frozen-harness rules in [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md):

- **Targets tested in the same Chromium session (`node bench/vs-react/run.mjs --target=all`):**
  - **Vanilla JS (ES2022):** Direct DOM + `cloneNode(true)` + `DocumentFragment` ceiling (0 framework or Wasm cost).
  - **React 19.2.4 (Fair `React.memo`):** Production React 19.2.4 with fair `React.memo` row memoization.
  - **GoWebFrameWerks (`v0.2.2` default production build):** Pure-Go `app.wasm` + strict-CSP loader.
- **Measurement boundary:** `3` warm-up runs + `15` measured iterations; timer starts at `t0 = performance.now()`, runs the state update + DOM mutation synchronously, forces synchronous layout via `void benchRoot.offsetHeight`, and stops immediately after.
- **Integrity verification:** **23 / 23 scenarios** achieve 100% bit-for-bit identical `domNodes` and FNV-1a DOM `checksum` across Vanilla JS, React 19.2.4, and GoWebFrameWerks (`1 SANITY_WARN` flagged on `krause-update-10th`: Vanilla `13.9 ms` vs. FW `11.8 ms`, ratio `0.85x`).
- **Headline Summary:** Overall **`1.28x`** GeoMean vs. React 19.2.4 (**`14/23`** faster-or-tied, **`5/23`** `>= 2x`) &middot; **`2.78x`** GeoMean vs. Vanilla JS &middot; Updates subset (16) **`1.88x`** GeoMean vs. React 19.2.4.

---

### 1. Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](../bench/vs-react/BENCHMARK_GOVERNANCE.md) §4 and [AGENTS.md](../AGENTS.md) §3.4, initial mount and bulk-DOM creation are always reported first so incremental reactive wins never obscure first-paint costs.

- **Mount Subset Geometric Mean vs. React 19.2.4:** **`0.54x`** (`0 / 7` meet the `>= 2.0x` bar)
- **Mount Subset Geometric Mean vs. Vanilla JS Ceiling:** **`3.00x`**

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` | 8,002 | 42.1 (53.5) | 50.9 (73.1) | 129.8 (224.6) | 0.39x | 3.08x |
| `krause-replace-1k` | 8,002 | 33.5 (49.4) | 50.9 (65.4) | 117.2 (128.4) | 0.43x | 3.50x |
| `core-list-render` | 601 | 4.7 (7.4) | 6.3 (9.6) | 11.0 (72.5) | 0.57x | 2.34x |
| `deep-render` | 511 | 4.0 (6.5) | 5.9 (6.7) | 6.9 (51.0) | 0.85x | 1.73x |
| `content-render` | 601 | 5.5 (7.7) | 6.3 (9.9) | 9.0 (34.8) | 0.70x | 1.64x |
| `core-append` | 901 | 1.9 (3.8) | 3.9 (4.8) | 6.6 (55.6) | 0.59x | 3.47x |
| `primitive-append` | 751 | 1.0 (1.5) | 3.3 (5.1) | 8.9 (74.5) | 0.37x | 8.90x |

> **Why initial bulk mount is slower in `0.x`:** Constructing 1,000+ keyed rows simultaneously allocates per-row reactive owners, bindings, and element descriptors inside Go's Wasm linear-memory GC heap. Closing this unvirtualized bulk-mount gap to Vanilla JS remains our primary `0.x` optimization target before `v1.0.0`. For large datasets today, always virtualize with `virtual.List` and preserve hot views with `router.KeepAlive()` (see [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md)).

---

### 2. Incremental Reactive Updates & Keyed Mutations (16 Scenarios)

Once mounted, GoWebFrameWerks's fine-grained signal graph, O(1) `Selector`, O(1) `KeyedList` row updates, and LIS DOM reconciler bypass virtual-DOM tree diffing completely — averaging **`1.88x` faster than fair `React.memo` React 19.2.4** (`14 / 16` update scenarios faster, `5 / 16` `>= 2x`):

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-swap-rows` | 8,002 | 2.6 (13.5) | 39.4 (50.7) | **3.2** (5.3) | **12.31x** | 1.23x |
| `deep-refresh` | 511 | 0.0 (0.1) | 1.2 (4.3) | **0.3** (0.7) | **4.00x** | — |
| `krause-clear-1k` | 2 | 2.7 (7.8) | 12.4 (15.9) | **3.6** (3.9) | **3.44x** | 1.33x |
| `deep-update` | 511 | 0.1 (0.2) | 2.1 (4.2) | **0.7** (1.0) | **3.00x** | 7.00x |
| `enterprise-subtree-update` | 497 | 0.4 (0.7) | 2.6 (3.6) | **0.9** (2.1) | **2.89x** | 2.25x |
| `krause-remove-row` | 7,994 | 2.5 (13.3) | 6.9 (7.8) | **3.5** (63.6) | **1.97x** | 1.40x |
| `krause-update-10th` | 8,002 | 13.9 (19.4) | 20.4 (27.2) | **11.8** (16.4) | **1.73x** | 0.85x (`SANITY_WARN`) |
| `krause-select-row` | 8,002 | 12.3 (19.4) | 18.6 (23.2) | **11.2** (14.3) | **1.66x** | 0.91x |
| `core-filter` | 199 | 0.3 (0.8) | 3.0 (5.5) | **2.2** (2.8) | **1.36x** | 7.33x |
| `core-update` | 601 | 0.9 (1.7) | 3.0 (4.4) | **2.4** (35.2) | **1.25x** | 2.67x |
| `core-stress-update` | 601 | 1.2 (4.2) | 3.5 (5.2) | **2.8** (3.9) | **1.25x** | 2.33x |
| `core-refresh` | 601 | 0.0 (0.1) | 0.6 (1.0) | **0.5** (0.8) | **1.20x** | — |
| `primitive-attribute-update` | 601 | 0.6 (1.6) | 3.4 (5.3) | **2.9** (4.4) | **1.17x** | 4.83x |
| `content-update` | 601 | 1.5 (2.6) | 3.9 (6.2) | **3.7** (5.4) | **1.05x** | 2.47x |
| `primitive-remove` | 451 | 0.2 (0.5) | 2.5 (5.9) | 2.6 (5.8) | 0.96x | 13.00x |
| `primitive-text-update` | 601 | 1.2 (5.7) | 5.4 (8.1) | 5.7 (10.5) | 0.95x | 4.75x |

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

Representative native Go throughput recorded on `go1.27.3 windows/arm64` (`v0.2.1`, see [DEVLOG.md](../notes/DEVLOG.md)):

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
