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

## 12 Graduated Examples

Each example lives under `examples/` with portable shared UI, a `js/wasm` client entrypoint, a native SSR server entrypoint, and a `testkit` test suite (`example_test.go`). All 12 compile cleanly for both native Go and `GOOS=js GOARCH=wasm`.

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
| 12 | **Classic Offline Notepad Journal** | [examples/12-notepad-journal/ui.go](../examples/12-notepad-journal/ui.go) | Local-first `idb.OpenWithFallback`, blocked-storage resilience, cross-tab `BroadcastChannel`, crash-safe draft recovery, `a11y.Menubar`/`Menu`/`Dialog`, `h.Shortcut`, `testkit.MultiTab` |

Run all 12 example test suites locally:

```powershell
go test -count=1 ./examples/...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./examples/...
```

---

## Real Chromium Benchmarks (`bench/vs-react`)

All browser timings below come directly from [../bench/vs-react/results-compare.json](../bench/vs-react/results-compare.json) (`2026-12-18T16:41:00Z`, commit `d28d50d39f51`, `fwWasmSha256: 2ceb0059e337`, `4,620,833` bytes, built on Linux x86_64 CI with standard default production flags `-tags production -trimpath -ldflags='-s -w'`), executed under the frozen-harness rules in [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md):

- **Targets tested in the same Chromium session (`node bench/vs-react/run.mjs --target=all`):**
  - **Vanilla JS (ES2022):** Direct DOM + `cloneNode(true)` + `DocumentFragment` ceiling (0 framework or Wasm cost).
  - **React 19.2.4 (Fair `React.memo`):** Production React 19.2.4 with fair `React.memo` row memoization.
  - **GoWebFrameWerks (`v1.2.0` default production build):** Pure-Go `app.wasm` + strict-CSP loader.
- **Measurement boundary:** `3` warm-up runs + `15` measured iterations; timer starts at `t0 = performance.now()`, runs the state update + DOM mutation synchronously, forces synchronous layout via `void benchRoot.offsetHeight`, and stops immediately after.
- **Integrity verification:** **23 / 23 scenarios** achieve 100% bit-for-bit identical `domNodes` and FNV-1a DOM `checksum` across Vanilla JS, React 19.2.4, and GoWebFrameWerks (**`0`** sanity warnings).
- **Headline Summary:** Overall **`2.20x`** GeoMean vs. React 19.2.4 (**`21/23`** faster-or-tied including `core-refresh` and `deep-refresh` at `0.0 ms`, **`12/23`** `>= 2x`) &middot; **`1.38x`** GeoMean vs. Vanilla JS &middot; Updates subset (16) **`3.24x`** GeoMean vs. React 19.2.4.

---

### 1. Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](../bench/vs-react/BENCHMARK_GOVERNANCE.md) §4 and [AGENTS.md](../AGENTS.md) §3.4, initial mount and bulk-DOM creation are always reported first so incremental reactive wins never obscure first-paint costs.

- **Mount Subset Geometric Mean vs. React 19.2.4:** **`1.02x`** (`5 / 7` faster-or-tied with React 19.2.4)
- **Mount Subset Geometric Mean vs. Vanilla JS Ceiling:** **`1.38x`** (`6 / 7` within `1.50x` Vanilla — meeting the `<= 1.50x` gate, down from `3.999x` in `v1.0.0` and `1.66x` in `v1.1.0`)

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` | 8,002 | 40.2 (63.7) | 40.9 (65.6) | 49.3 (89.3) | 0.83x | 1.23x |
| `krause-replace-1k` | 8,002 | 28.8 (44.1) | 42.3 (58.3) | **40.6** (54.0) | **1.04x** | 1.41x |
| `core-list-render` | 601 | 2.9 (3.1) | 4.0 (5.5) | 4.3 (7.8) | 0.93x | 1.48x |
| `deep-render` | 511 | 2.8 (3.4) | 3.6 (4.5) | **3.6** (4.3) | **1.00x** | 1.29x |
| `content-render` | 601 | 4.1 (4.4) | 5.0 (6.4) | **4.7** (5.0) | **1.06x** | 1.15x |
| `core-append` | 901 | 1.5 (2.8) | 2.3 (2.8) | **2.2** (4.9) | **1.05x** | 1.47x |
| `primitive-append` | 751 | 0.8 (0.8) | 1.8 (5.3) | **1.4** (15.8) | **1.29x** | 1.75x |

---

### 2. Incremental Reactive Updates & Keyed Mutations (16 Scenarios)

Once mounted, GoWebFrameWerks's fine-grained signal graph, O(1) `Selector`, O(1) `KeyedList` row updates, and LIS DOM reconciler bypass virtual-DOM tree diffing completely — averaging **`3.24x` faster than fair `React.memo` React 19.2.4** (`16 / 16` update scenarios faster, `12 / 23` overall `>= 2x`):

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-swap-rows` | 8,002 | 2.1 (2.7) | 41.5 (53.6) | **3.2** (3.7) | **12.97x** | 1.52x |
| `deep-update` | 511 | 0.0 (0.1) | 1.1 (1.5) | **0.1** (0.2) | **11.00x** | — |
| `enterprise-subtree-update` | 497 | 0.1 (0.2) | 0.6 (1.0) | **0.1** (0.2) | **6.00x** | 1.00x |
| `primitive-remove` | 451 | 0.2 (0.3) | 1.2 (1.6) | **0.3** (0.5) | **4.00x** | 1.50x |
| `krause-clear-1k` | 2 | 2.4 (2.8) | 11.5 (15.0) | **3.1** (6.1) | **3.71x** | 1.29x |
| `content-update` | 601 | 1.1 (1.8) | 4.1 (5.5) | **1.3** (1.9) | **3.15x** | 1.18x |
| `core-filter` | 199 | 0.3 (0.4) | 1.8 (2.6) | **0.6** (0.8) | **3.00x** | 2.00x |
| `krause-remove-row` | 7,994 | 1.9 (2.4) | 7.0 (8.4) | **2.8** (7.1) | **2.50x** | 1.47x |
| `primitive-attribute-update` | 601 | 0.4 (0.5) | 1.7 (2.2) | **0.7** (1.0) | **2.43x** | 1.75x |
| `core-update` | 601 | 0.6 (0.8) | 1.9 (2.3) | **0.8** (1.0) | **2.37x** | 1.33x |
| `primitive-text-update` | 601 | 1.4 (1.5) | 2.7 (3.2) | **1.5** (2.1) | **1.80x** | 1.07x |
| `core-stress-update` | 601 | 1.0 (1.2) | 2.3 (3.1) | **1.3** (1.5) | **1.77x** | 1.30x |
| `krause-select-row` | 8,002 | 10.8 (18.8) | 23.0 (25.8) | **13.3** (17.0) | **1.73x** | 1.23x |
| `krause-update-10th` | 8,002 | 10.1 (17.3) | 22.2 (28.0) | **15.3** (17.7) | **1.45x** | 1.51x |
| `deep-refresh` | 511 | 0.0 (0.1) | 0.5 (0.6) | **0.0** (0.2) | **∞ (0.0 ms)** | — |
| `core-refresh` | 601 | 0.0 (0.1) | 0.2 (0.3) | **0.0** (0.3) | **∞ (0.0 ms)** | — |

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
