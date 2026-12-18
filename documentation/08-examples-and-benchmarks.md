# 08 — Examples & Benchmarks

Explore all 10 interactive WebAssembly demos live in your browser at **[https://monstercameron.github.io/GoWebFrameWerks/](https://monstercameron.github.io/GoWebFrameWerks/)**, inspect the runnable Go source in `examples/`, and review our complete, governance-compliant Chromium benchmark results against Vanilla JS and fair `React.memo` React 19.2.4.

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

All browser timings below come directly from [../bench/vs-react/results-compare.json](../bench/vs-react/results-compare.json) (`2026-12-18T03:01:48Z`), executed under the frozen-harness rules in [../bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md):

- **Targets tested in the same Chromium session:**
  - **Vanilla JS (ES2022):** Direct DOM + `cloneNode(true)` + `DocumentFragment` ceiling (0 framework or Wasm cost).
  - **React 19.2.4 (Fair `React.memo`):** Production React 19.2.4 with fair `React.memo` row memoization.
  - **GoWebFrameWerks `0.1.0`:** Pure-Go `app.wasm` + strict-CSP loader.
- **Measurement boundary:** `3` warm-up runs + `15` measured iterations; timer starts at `t0 = performance.now()`, runs the state update + DOM mutation synchronously, forces synchronous layout via `void benchRoot.offsetHeight`, and stops immediately after.
- **Integrity verification:** **23 / 23 scenarios** achieve 100% bit-for-bit identical `domNodes` and FNV-1a DOM `checksum` across Vanilla JS, React 19.2.4, and GoWebFrameWerks, with **0 `SANITY_WARN`** flags.

---

### 1. Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](../bench/vs-react/BENCHMARK_GOVERNANCE.md) §4 and [AGENTS.md](../AGENTS.md) §3.4, initial mount and bulk-DOM creation are always reported first so incremental reactive wins never obscure first-paint costs.

- **Mount Subset Geometric Mean vs. React 19.2.4:** **`0.57x`** (currently slower than React 19.2.4 on bulk initial mount; `0 / 7` meet the `>= 2.0x` target bar)
- **Mount Subset Geometric Mean vs. Vanilla JS Ceiling:** **`3.26x`**

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW `0.1.0` Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` | 8,002 | 41.7 (57.3) | 54.3 (66.7) | 94.6 (122.8) | 0.57x | 2.27x |
| `krause-replace-1k` | 8,002 | 36.4 (46.8) | 53.1 (61.8) | 95.8 (103.3) | 0.55x | 2.63x |
| `core-list-render` | 601 | 5.6 (8.9) | 7.2 (11.1) | 15.3 (22.1) | 0.47x | 2.73x |
| `deep-render` | 511 | 3.3 (5.2) | 7.5 (9.7) | 9.3 (14.4) | 0.81x | 2.82x |
| `content-render` | 601 | 5.6 (7.3) | 6.5 (10.9) | 10.2 (16.8) | 0.64x | 1.82x |
| `core-append` | 901 | 1.9 (2.4) | 5.1 (6.6) | 8.5 (13.4) | 0.60x | 4.47x |
| `primitive-append` | 751 | 1.0 (2.3) | 4.2 (6.6) | 10.4 (18.2) | 0.40x | 10.40x |

> **Why initial bulk mount is slower in `v0.1.0`:** Constructing 1,000+ keyed rows simultaneously allocates per-row reactive owners, bindings, and element descriptors inside Go's Wasm linear-memory GC heap. Outlining `serializeElement` for V8 TurboFan tier-up and streaming row serialization cut `krause-create-1k` from `206.3 ms` to `94.6 ms` (`2.27x` Vanilla JS, where Blink layout alone accounts for ~`38 ms`). Closing the remaining allocation gap to Vanilla JS is a tracked `0.x` optimization priority before `v1.0.0`.

---

### 2. Incremental Reactive Updates & Keyed Mutations (16 Scenarios)

Once mounted, GoWebFrameWerks's fine-grained signal graph, O(1) `Selector`, O(1) `KeyedList` row updates, and LIS DOM reconciler bypass virtual-DOM tree diffing completely — matching the Vanilla JS ceiling on 1,000-row selection and 10th-row updates while beating fair `React.memo` React 19.2.4:

| Scenario | Nodes | Vanilla Med (p95) ms | React 19.2.4 Med (p95) ms | FW `0.1.0` Med (p95) ms | Speedup vs. React | Ratio vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `krause-swap-rows` | 8,002 | 3.3 (9.2) | 41.2 (49.0) | **4.8** (11.8) | **8.58x** | 1.46x |
| `deep-refresh` | 511 | 0.0 (0.1) | 1.2 (2.6) | **0.3** (0.7) | **4.00x** | — |
| `deep-update` | 511 | 0.1 (0.4) | 2.8 (3.7) | **0.8** (1.5) | **3.50x** | 8.00x |
| `enterprise-subtree-update` | 497 | 0.4 (1.6) | 3.1 (5.0) | **1.2** (1.8) | **2.58x** | 3.00x |
| `krause-update-10th` | 8,002 | 13.0 (18.0) | 21.2 (24.1) | **12.3** (16.1) | **1.72x** | 0.95x |
| `content-update` | 601 | 1.2 (2.1) | 3.9 (6.1) | **2.4** (3.8) | **1.63x** | 2.00x |
| `krause-select-row` | 8,002 | 13.6 (18.4) | 19.5 (23.7) | **12.7** (14.8) | **1.53x** | 0.93x |
| `krause-remove-row` | 7,994 | 3.0 (6.3) | 7.1 (8.2) | **5.0** (10.0) | **1.42x** | 1.67x |
| `core-stress-update` | 601 | 1.4 (2.8) | 3.8 (5.4) | **2.8** (4.2) | **1.36x** | 2.00x |
| `core-update` | 601 | 1.0 (3.1) | 3.2 (6.8) | **2.5** (3.9) | **1.28x** | 2.50x |
| `core-filter` | 199 | 0.3 (1.0) | 3.5 (5.3) | **3.2** (5.1) | **1.09x** | 10.67x |
| `krause-clear-1k` | 2 | 3.0 (6.1) | 12.0 (16.4) | **11.3** (14.2) | **1.06x** | 3.77x |
| `primitive-attribute-update` | 601 | 0.5 (1.2) | 3.3 (5.2) | **3.3** (5.5) | **1.00x** | 6.60x |
| `core-refresh` | 601 | 0.0 (0.2) | 0.9 (1.3) | 1.0 (1.8) | 0.90x | — |
| `primitive-text-update` | 601 | 1.3 (9.2) | 4.7 (6.6) | 5.8 (8.9) | 0.81x | 4.46x |
| `primitive-remove` | 451 | 0.3 (0.4) | 2.5 (4.1) | 3.6 (5.4) | 0.69x | 12.00x |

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

Representative native Go throughput recorded during `v0.1.0` development (see [DEVLOG.md](../DEVLOG.md)):

- `rx` `BenchmarkSignalMemoEffect`: `441.9 ns/op`, `248 B/op`, `4 allocs/op`
- `rx` `BenchmarkKeyedList1000SingleUpdate`: `264.6 ns/op`, `56 B/op`, `2 allocs/op`
- `examples/01-counter`: `245 ns/op` (`1 alloc/op`)
- `examples/03-forms-validation`: `536 ns/op` (`0 allocs/op`)
- `examples/07-animations-flip-virtual`: `virtual` 10k scroll `4.5 ns/op` (`0 allocs/op`), spring step `83.8 ns/op` (`0 allocs/op`)

---

**Previous:** [&larr; 07 — CLI, MCP, Testing &amp; Security](07-cli-mcp-testing-security.md) &middot; **Up:** [Documentation Index](README.md)
