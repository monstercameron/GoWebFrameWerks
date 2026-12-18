<p align="center">
  <img src="site/static/assets/logo.png" alt="GoWebFrameWerks Logo" width="200" />
</p>

<h1 align="center">GoWebFrameWerks</h1>

<p align="center">
  <strong>Pure-Go, CSR-first full-stack WebAssembly web framework with formally verified Solid-style reactivity, XSS-free-by-construction typed HTML &amp; 7-layer/Tailwind CSS, headless WAI-ARIA widgets, lazy route binaries, zero-codegen RPC &amp; gRPC-WS, same-binary multi-core Web Workers, deterministic replay bug reports, and LLM-first MCP tooling.</strong>
</p>

<p align="center">
  <a href="https://monstercameron.github.io/GoWebFrameWerks/"><strong>Live Showcase &amp; 10 Interactive Demos</strong></a> &middot;
  <a href="https://monstercameron.github.io/GoWebFrameWerks/scale/"><strong>Live Scaling Workbench</strong></a> &middot;
  <a href="docs/README.md"><strong>Documentation Hub</strong></a> &middot;
  <a href="docs/00-concepts.md"><strong>Core Concepts</strong></a> &middot;
  <a href="docs/v1-scope.md"><strong>v1.0 Scope</strong></a> &middot;
  <a href="docs/CLAIMS_LEDGER.md"><strong>Claims Ledger</strong></a> &middot;
  <a href="COMPATIBILITY.md"><strong>Compatibility</strong></a> &middot;
  <a href="SECURITY.md"><strong>Security</strong></a> &middot;
  <a href="LICENSE"><strong>MIT License</strong></a>
</p>

<p align="center">
  <code>v1.0.0</code> &middot; <code>Go 1.25+</code> &middot; <code>MIT License</code> &middot; <code>Zero External Core Deps</code> &middot; <code>Zero reflect in Wasm Core</code> &middot; <code>Strict CSP (0 Violations)</code> &middot; <code>TLA+ Formal Model</code>
</p>

---

<p align="center">
  <img src="site/static/assets/mascot.jpg" alt="GoWebFrameWerks Mascot" width="240" />
</p>

## Why GoWebFrameWerks?

GoWebFrameWerks brings idiomatic Go discipline to the entire web stack — without virtual-DOM diffing, without JavaScript build pipelines, without code generation, and without third-party dependencies in the root Go module (`github.com/monstercameron/GoWebFrameWerks`).

| Pillar | Architecture |
| --- | --- |
| **Fine-Grained Reactivity (`rx`, `formal/rxmodel`)** | Explicit `*rx.Track` dependency reads (`rx.New`, `rx.Untracked()`), zero global mutable scheduler state, synchronous intrusive `Owner` tree, glitch-free 2-phase push–pull `Memo`, `WatchSync` vs. post-mount `Effect`, O(1) `KeyedList` and `Selector`, `Resource`, `Action`, scoped DI — specified in TLA+ (`RxScheduler.tla`) and differentially fuzzed against an executable reference model (`298k+` execs, `0` discrepancies). |
| **Sealed Typed UI & Headless A11y (`h`, `a11y`, `head`, `validate`, `sanitize`)** | Compile-checked `...h.Item` HTML/SVG builders, 46 typed DOM event helpers + full event snapshots, XSS-free-by-construction URL/`srcset`/`on*`/`srcdoc` defense (`235k+` fuzz execs), IME-safe bindings, and WAI-ARIA APG headless `Dialog`, `Menu`, `Combobox`, `Tabs`, and `Tooltip`. |
| **7-Layer Typed CSS & Tailwind Utilities (`css`, `css/tw`)** | Deterministic `@layer` cascade (`fw-reset` through `fw-disabled`), 64-bit FNV-1a rule hashing, `css.Style`, reactive `css.When`, strict-CSP `css.BindPx`/`BindPercent`/`BindProp`, plus pure-Go `css/tw` Tailwind-style utility classes (`tw.Class("flex items-center gap-4 bg-blue-600 text-white rounded-lg md:px-6 dark:bg-slate-900")`) and typed Go rules with zero Node/PostCSS. |
| **Stdlib-Aligned Routing, Lazy Binaries & Streaming SSR (`router`, `app`)** | Go 1.22+ `net/http.ServeMux` precedence, `router.From(ctx)`, orthogonal `Layout`/`Prefix`, guards, `Loaded`/`LoadedPage`, `KeepAlive`, `router.LazyBinary` + `PrefetchBinary` + `WriteHandoff`/`ConsumeHandoff` multi-binary splitting, `app.Mount`/`app.New`, `SSRStream`/`SSRBuffered`/`SSRCSR`, O(N) hydration, HTTP/2 (`h2`/`h2c`), and HTTP/3 (`Alt-Svc` + listener hook). |
| **Zero-Codegen RPC & Native gRPC-WS (`rpc`, `rpc/grpcws`)** | Typed `Query`, `Action` (`ActionDef.Bind`, `rpc.SetCookie`), `Stream`, and `Upload` shared across SSR and Wasm with unified `rpc.WithMiddleware`, CSRF, `MaxBytesReader`, and SWR cache; plus native `grpc-ws.v1` multiplexed unary/server/client/bidi gRPC over WebSockets and an HTTP/2 upstream proxy bridge. |
| **Same-Binary Multi-Core Workers (`parallel`)** | Native OS-thread goroutines on `!wasm` and real self-spawning same-binary `WebAssembly.Module` Web Worker pools on `js/wasm` that work on **plain static hosting without `COOP`/`COEP`** via `window.__FW_LOADER__`, explicit `UsingWebWorkers()`/`WorkerCount()`/`FallbackReason()` diagnostics, Transferable `parallel.Bytes`, `parallel.Map`, `parallel.SyncList`, and optional `SharedRing`. |
| **Zero-Cost-When-Unused Browser Platform (`web/*`, `anim`, `i18n`, `virtual`, `flags`)** | 12 portable browser packages (`cache`, `crypto`, `device`, `graphics`, `interop` Strict-CSP JS widget adapter, `intl`, `observers` + `OnPageHide`/`OnBeforeUnload`, `pwa`, `realtime`, `storage` + `BroadcastChannel`, `storage/idb` + `GetAll`/`GetAllKeys`/`WriteQueue`/`OpenWithFallback`, `workers`), GPU `anim`, CLDR `i18n` + RTL, and 100k-row `virtual.List`. |
| **DevTools, Deterministic Replay, CLI, MCP & Testing (`devtools`, `replay`, `cmd/fw`, `testkit`)** | Zero-prod-byte `-tags fwdev` Chrome DevTools tracks & formatters, deterministic `replay/` bug-report recording & test generation (`fw_replay_inspect`/`fw_replay_to_test`), isolated `cmd/fw` CLI with HMR + `fw build --simd`, 8-check `fw vet`, 5-pillar `fw doclint`, loopback-hardened MCP server, `testkit` + 5,000-iter leak soak tests, AST mutation testing, and the open `bench/agent-bench` suite. |

---

## Quick Start

### 1. Install the Library and CLI

```bash
# Add GoWebFrameWerks v1.0.0 to your Go 1.25+ module (zero external dependencies)
go get github.com/monstercameron/GoWebFrameWerks@v1.0.0

# Install the fw CLI (lives in its own nested cmd/fw/go.mod)
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v1.0.0
```

### 2. Scaffold and Run a New Project

```bash
fw doctor
fw new myapp
cd myapp
fw dev
```

### 3. Minimal Single-Component App

Components run **once** on mount; only the exact bound DOM text node or attribute updates when signals change (add `//go:build js && wasm` at the top of your client `main.go`):

```go
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	card = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.ItemsCenter(),
		css.Gap(css.Rem(1)),
		css.Padding(css.Rem(2)),
		css.Radius(css.Px(12)),
		css.Border("1px solid #e2e8f0"),
	)
	btn = css.Style(
		css.PaddingX(css.Rem(1)),
		css.PaddingY(css.Rem(0.5)),
		css.Radius(css.Px(8)),
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.CursorPointer(),
	)
)

func Counter(ctx context.Context) h.Node {
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})

	return h.Main(
		card,
		h.H1(h.T("GoWebFrameWerks Counter")),
		h.P(h.T("Count: "), h.Span(h.BindInt(count.Get))),
		h.P(h.T("Doubled: "), h.Span(h.BindInt(doubled.Get))),
		h.Button(
			btn,
			h.Type("button"),
			h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
			h.T("+1"),
		),
	)
}

func main() {
	_ = app.Mount("#app", Counter)
}
```

> Ready for the mental model, full-stack TaskForge tutorial, Chrome DevTools profiling, and scaling 100k-row Web Worker apps? Start with [00 — Core Concepts](docs/00-concepts.md), [01 — Getting Started](docs/01-getting-started.md), [10 — End-to-End Tutorial](docs/10-end-to-end-tutorial.md), and [13 — Performance & Scaling Playbook](docs/13-performance-and-scaling-playbook.md).

### Chrome DevTools Wasm Integration (`-tags fwdev`)

Build with `-tags fwdev` (enabled automatically by `fw dev`) and register `app.WithOnMount(devtools.Install)` to unlock native Chrome DevTools introspection with **0 bytes** added to default or `-tags production` builds:

- **Performance Panel Custom Tracks (`GoWebFrameWerks`):** Reactive flushes, mount/hydration spans, worker dispatches, and Go GC markers appear directly on custom Performance timelines.
- **Custom Object Formatters (`window.devtoolsFormatters`):** Pretty-print signals, owners, and runtime snapshots natively in the Chrome Console.
- **Elements & Memory Console API (`window.__FW_DEVTOOLS__`):** Run `__FW_DEVTOOLS__.inspect($0)` on any selected DOM node in Elements, `__FW_DEVTOOLS__.memory()` for live Go heap & Wasm linear memory stats, and `__FW_DEVTOOLS__.traceUpdates(true)` to flash reactive DOM updates live.

---

## Documentation

Browse the structured documentation in [docs/README.md](docs/README.md) or jump straight to a guide:

| # | Guide | Topics Covered |
| --- | --- | --- |
| 00 | [Core Concepts & Mental Model](docs/00-concepts.md) | Components run once, `Get(t)` vs. `Peek()`, `Owner` lifetimes, `Effect` vs. `WatchSync`, non-blocking handlers, 6 classic mistakes |
| 01 | [Getting Started](docs/01-getting-started.md) | Go 1.25+ setup, `go get`, `fw` CLI install, project layout, build tags, minimal CSR and full-stack SSR apps |
| 02 | [Reactivity (`rx`)](docs/02-reactivity-rx.md) | Explicit `*rx.Track`, `Signal`, `Memo`, `Effect`, `Batch`, `Owner`, `KeyedList`, `Selector`, `Resource`, `Action`, scoped DI |
| 03 | [HTML, Typed CSS, Tailwind & A11y](docs/03-html-css-a11y.md) | Sealed `h` builders, control flow, 7-layer `css` + `css/tw` Tailwind utilities, headless `a11y` widgets, `head`, `validate`, `sanitize` |
| 04 | [Routing, Lazy Binaries, SSR & HTTP](docs/04-routing-ssr-http.md) | `router.Mux` ServeMux precedence, `Layout`/`Prefix`, guards, `LoadedPage`, `KeepAlive`, `router.LazyBinary`, streaming SSR, hydration, HTTP/2 & HTTP/3 |
| 05 | [RPC, gRPC-WS & Multi-Core Parallelism](docs/05-rpc-grpcws-parallel.md) | Zero-codegen `rpc`, `rpc/grpcws` multiplexed gRPC over WebSockets + HTTP/2 proxy, same-binary `parallel` Web Workers & `SharedRing` |
| 06 | [Browser Platform, Interop, Motion & i18n](docs/06-browser-platform-motion-i18n.md) | All 12 `web/*` packages (`web/interop`, `idb`, `BroadcastChannel`, `OnPageHide`), GPU `anim`, `virtual.List`, reactive CLDR `i18n` + RTL, `flags` |
| 07 | [CLI, MCP, Testing & Security](docs/07-cli-mcp-testing-security.md) | Complete `fw` CLI reference, `fw build --simd`, 8-check `fw vet`, 5-pillar `fw doclint`, loopback MCP server, `testkit`, Strict CSP |
| 08 | [Examples & Benchmarks](docs/08-examples-and-benchmarks.md) | All 11 graduated examples, live showcase + Scaling Workbench, Chromium vs. Vanilla/React + SSR/hydration benchmarks |
| 09 | [Scaling Go/Wasm & JS Interop](docs/09-scaling-and-js-interop.md) | Honest Go/Wasm scale limits, multi-binary splitting, worker-owned datasets, Strict-CSP `web/interop` widgets |
| 10 | [End-to-End Full-Stack Tutorial](docs/10-end-to-end-tutorial.md) | Building TaskForge (`examples/11-fullstack-crud-app`): server, RPC, persistent store, HMAC cookie auth, tests, Docker deployment |
| 11 | [Coming from React or Solid](docs/11-coming-from-react-solid.md) | Side-by-side API & mental-model mapping tables and code comparisons against React 19 and SolidJS |
| 12 | [Security Threat Model](docs/12-security-threat-model.md) | Defense-in-depth matrix of what GoWebFrameWerks protects against and explicit out-of-scope operator responsibilities |
| 13 | [Performance & Scaling Playbook](docs/13-performance-and-scaling-playbook.md) | Operational rules: worker vs. UI data, Go heap budgets & `GOGC`, `router.LazyBinary`, `virtual.List`, binary size & SIMD |
| 14 | [Chrome DevTools, Replay & Debugging](docs/14-devtools-and-debugging.md) | `-tags fwdev` Performance tracks, `window.devtoolsFormatters`, `__FW_DEVTOOLS__`, `fw symbolicate`, deterministic `replay/` |

### Verification, Formal Guarantees & Governance

- **v1.0 Scope & Compatibility:** [docs/v1-scope.md](docs/v1-scope.md) &middot; [COMPATIBILITY.md](COMPATIBILITY.md) &middot; [CHANGELOG.md](CHANGELOG.md) &middot; [CONTRIBUTING.md](CONTRIBUTING.md)
- **Claims Ledger & XSS Safety Proof:** [docs/CLAIMS_LEDGER.md](docs/CLAIMS_LEDGER.md) &middot; [docs/XSS_SAFETY_PROOF.md](docs/XSS_SAFETY_PROOF.md)
- **Formal Reactivity Model & Agent Benchmark:** [formal/rxmodel/README.md](formal/rxmodel/README.md) &middot; [bench/agent-bench/README.md](bench/agent-bench/README.md)
- **Canonical Specification & Error Codes:** [spec.md](spec.md) &middot; [docs/error-codes.md](docs/error-codes.md) &middot; [llms.txt](llms.txt)
- **Engineering Notes & Audits:** [AGENTS.md](AGENTS.md) &middot; [notes/DEVLOG.md](notes/DEVLOG.md) &middot; [notes/DOGFOOD_LOG.md](notes/DOGFOOD_LOG.md) &middot; [notes/CRITICAL_PATH_AUDIT.md](notes/CRITICAL_PATH_AUDIT.md) &middot; [notes/ENGINEERING_NOTES.md](notes/ENGINEERING_NOTES.md) &middot; [notes/review-fixes.md](notes/review-fixes.md)
- **Benchmark Governance:** [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md)

---

## Live Showcase, Scaling Workbench & 11 Interactive Examples

Try all 10 live WebAssembly demos at **[https://monstercameron.github.io/GoWebFrameWerks/](https://monstercameron.github.io/GoWebFrameWerks/)**, or launch the standalone **[Scaling Workbench (`scale.wasm`)](https://monstercameron.github.io/GoWebFrameWerks/scale/)** demonstrating multi-binary area splitting, off-thread 100,000-row same-binary Web Worker queries (zero `COOP`/`COEP` required), virtualized list rendering, live Go Heap & Wasm Linear Memory telemetry, and Strict-CSP JS canvas widget interop. Inspect the source directly in this repository:

1. [01 — Minimal Counter](examples/01-counter/ui.go) — zero-bloat signals, memos, typed CSS
2. [02 — Todo List with Typed CSS](examples/02-todo-typed-css/ui.go) — `KeyedList`, O(1) `Selector`, controlled inputs, `a11y`
3. [03 — Forms & Validation](examples/03-forms-validation/ui.go) — shared `validate.Schema`, `Form`, `ApplyRPCError`, `css.When`
4. [04 — i18n & RTL Dashboard](examples/04-i18n-rtl-dashboard/ui.go) — 5 locales, CLDR plurals, `web/intl`, `BindDir` RTL switching
5. [05 — Router, Layouts & Guards](examples/05-router-layouts-guards/ui.go) — nested `Layout`/`Prefix`, guards, `LoadedPage`, `KeepAlive`
6. [06 — Full-Stack RPC & Streaming SSR](examples/06-fullstack-rpc-ssr/ui/app.go) — `Query`/`Action`/`Stream`, `Suspense`/`Await`
7. [07 — Animations, ForFLIP & 10k Virtual List](examples/07-animations-flip-virtual/ui.go) — `SpringSignal`, `Presence`, `ForFLIP`, `virtual.List`
8. [08 — Offline-First PWA & IndexedDB](examples/08-offline-pwa-idb/ui.go) — `web/storage`, `web/storage/idb`, `pwa.MutationQueue`
9. [09 — Enterprise 1,000-Row Live Grid](examples/09-enterprise-1k-grid/ui.go) — O(1) cell ticks, `ErrorBoundary`, `Portal`
10. [10 — Multi-Core Parallel Web Workers](examples/10-parallel-workers/ui/app.go) — same-binary worker pool, Transferable `Bytes`, `SyncList`, `SharedRing`
11. [11 — TaskForge Full-Stack Auth & CRUD](examples/11-fullstack-crud-app/ui/app.go) — persistent store, HMAC session cookies, guarded routes, `a11y.NewDialog`/`NewTabs`, Docker deployment

---

## Real Chromium Benchmarks (Honest `v1.0.0` Release Snapshot)

Measured on the current build in a single real Playwright Chromium session (`node bench/vs-react/run.mjs --target=all`, `2026-12-18T06:07Z`, `fwWasmSha256: cf16fa4f84ab`, `4,250,897` bytes) against a **Vanilla JS (ES2022) reference ceiling** and **fair `React.memo` React 19.2.4** (`3` warm-ups + `15` iterations, synchronous `t0` to `offsetHeight` layout boundary, **23/23 100% bit-for-bit FNV-1a DOM checksum parity**; standard default production Wasm build `GOEXPERIMENT=nojsonv2 -tags production -trimpath -ldflags='-s -w'`). Full 23-scenario data and governance live in [08 — Examples & Benchmarks](docs/08-examples-and-benchmarks.md), [bench/vs-react/results-compare.json](bench/vs-react/results-compare.json), and [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md).

- **Overall (23 scenarios):** **`1.28x`** GeoMean vs. fair `React.memo` React 19.2.4 (**`14/23`** faster-or-tied, **`5/23`** `>= 2x`) &middot; **`2.78x`** GeoMean vs. Vanilla JS ceiling (`1 SANITY_WARN` on `krause-update-10th`: Vanilla `13.9 ms` vs. FW `11.8 ms`, ratio `0.85x`)
- **Updates & Keyed Mutations (16 scenarios):** **`1.88x`** GeoMean vs. React 19.2.4 (**`14/16`** faster than React 19.2.4)
- **Mount / First-Paint (7 scenarios):** **`0.54x`** GeoMean vs. React 19.2.4 &middot; **`3.00x`** GeoMean vs. Vanilla JS ceiling (down `-32.7%` on `krause-replace-1k` and `-18.6%` on `krause-create-1k` vs. `v0.2.1` after V8 flamegraph mount optimizations)

### Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](bench/vs-react/BENCHMARK_GOVERNANCE.md), bulk first-paint and initial creation are always reported first so incremental update wins never mask mount costs. Unvirtualized bulk initial mount in standard-Go Wasm remains slower than native JS and is an explicit pre-`1.0` optimization target (use `virtual.List` and `router.KeepAlive()` for large datasets today):

| Mount / First-Paint Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks (ms) | vs. React | vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` (8,002 nodes) | 42.1 | 50.9 | 129.8 | 0.39x | 3.08x |
| `krause-replace-1k` (8,002 nodes) | 33.5 | 50.9 | 117.2 | 0.43x | 3.50x |
| `core-list-render` (601 nodes) | 4.7 | 6.3 | 11.0 | 0.57x | 2.34x |
| `deep-render` (511 nodes) | 4.0 | 5.9 | 6.9 | 0.85x | 1.73x |
| `content-render` (601 nodes) | 5.5 | 6.3 | 9.0 | 0.70x | 1.64x |
| `core-append` (901 nodes) | 1.9 | 3.9 | 6.6 | 0.59x | 3.47x |
| `primitive-append` (751 nodes) | 1.0 | 3.3 | 8.9 | 0.37x | 8.90x |

### Incremental Reactive Updates & Keyed Mutations (Selected Highlights)

On fine-grained state updates and keyed list mutations, GoWebFrameWerks avoids VDOM diffing and averages **`1.88x` faster than fair `React.memo` React 19.2.4** (`14/16` update scenarios faster, `5/23` `>= 2x`):

| Incremental Update Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks (ms) | Speedup vs. React |
| --- | ---: | ---: | ---: | ---: |
| `krause-swap-rows` (1,000 rows) | 2.6 | 39.4 | **3.2** | **12.31x** |
| `deep-refresh` (no-op refresh) | 0.0 | 1.2 | **0.3** | **4.00x** |
| `krause-clear-1k` (1,000 rows) | 2.7 | 12.4 | **3.6** | **3.44x** |
| `deep-update` (deep tree) | 0.1 | 2.1 | **0.7** | **3.00x** |
| `enterprise-subtree-update` | 0.4 | 2.6 | **0.9** | **2.89x** |
| `krause-remove-row` (1,000 rows) | 2.5 | 6.9 | **3.5** | **1.97x** |
| `krause-update-10th` (100 rows) | 13.9 | 20.4 | **11.8** | **1.73x** |
| `krause-select-row` (1,000 rows) | 12.3 | 18.6 | **11.2** | **1.66x** |
| `core-filter` (200 -> 66) | 0.3 | 3.0 | **2.2** | **1.36x** |
| `core-update` (50/200 rows) | 0.9 | 3.0 | **2.4** | **1.25x** |

### Optional Hardware SIMD Acceleration (`GOEXPERIMENT=simd`, `fw build --simd`)

`internal/simdfast` ships opt-in `simd/archsimd` kernels for **ARM64 NEON**, **Wasm `simd128`**, and **AMD64 AVX2** (verified in CI by `go run ./scripts/ci simd-test` across host arch, cross-compilation, and Node Wasm `simd128` differential tests, and enabled in `fw build --simd` / `fw.json` `build.simd`; zero `fmt`/`reflect` imports). Security-critical `sanitize/` intentionally stays single-implementation pure Go with zero `unsafe`/SIMD. Measured natively on `go1.27.3 windows/arm64` (`0 B/op`, `0 allocs/op`; strictly separated from browser Wasm timings above):

| Kernel (`internal/simdfast`) | Scalar (`ns/op`) | ARM64 NEON (`ns/op`) | Throughput | Speedup |
| --- | ---: | ---: | ---: | ---: |
| `FindCSSUnsafeByte` (576 B) | 435.9 | **17.96** | 32.1 GB/s | **24.27x** |
| `CountMatchingUint8` (100 KB) | 40,219 | **2,837** | 35.3 GB/s | **14.18x** |
| `FindURLSpecialByte` (525 B) | 242.2 | **19.94** | 26.3 GB/s | **12.15x** |
| `FindHTMLEscapeText` (550 B) | 223.9 | **19.00** | 29.0 GB/s | **11.78x** |
| `FindHTMLEscapeAttr` (590 B) | 226.8 | **23.12** | 25.5 GB/s | **9.81x** |
| `SumUint32` (100k u32 / 400 KB) | 30,875 | **11,791** | 33.9 GB/s | **2.62x** |

---

## Honest Limitations & `v1.0.0` Scope

GoWebFrameWerks ships as **`v1.0.0`** under the [MIT License](LICENSE) with an explicit stability contract ([COMPATIBILITY.md](COMPATIBILITY.md), [docs/v1-scope.md](docs/v1-scope.md)) and machine-checked [docs/CLAIMS_LEDGER.md](docs/CLAIMS_LEDGER.md):

- **v1.0 API Stability Tiers:** Tier-1 Frozen Core (`rx`, `h`, `css`, `router`, `app`, plus `sanitize`, `validate`, `head`, `a11y`, `testkit`) carries strict SemVer 2.0.0 backward-compatibility enforced by `scripts/ci apidiff`. Tier-2 packages (`css/tw`, `parallel`, `rpc/grpcws`, `web/*`, `anim`, `virtual`, `i18n`, `flags`, `devtools`, `replay`, `cmd/fw`) are marked provisional with documented deprecation windows. See [docs/09-scaling-and-js-interop.md](docs/09-scaling-and-js-interop.md) and [COMPATIBILITY.md](COMPATIBILITY.md).
- **Bulk Mount Cost vs. Native JS:** Initial unvirtualized bulk mounts (`krause-create-1k`, `core-list-render`, `primitive-append`) remain slower than native JS due to Go's Wasm GC heap allocation; use `virtual.List` and `router.KeepAlive()` for large tables today, and monitor mount ratios in CI via `scripts/ci bench-gate`.
- **Standard-Go Wasm Binary Size:** Minimal production Go Wasm apps are ~`3.4–3.6 MB` raw (~`850–950 KiB` gzipped), tracked on every release via `scripts/ci size-report`. Split large apps by area with `router.LazyBinary` and always serve precompressed `.br`/`.gz`.
- **Post-1.0 Roadmap Items:** TinyGo Tier-2 compilation, `ext/sqlite`, `ext/desktop`, `ext/otel`, IDE/browser extensions, and HTML partial islands are explicitly post-1.0 planned items (see [spec.md](spec.md) §14) and are not promised in v1.0.
- **Unmeasured Mobile Budgets:** Desktop SSR (`94.0 MB/s`), `oninput` keystroke latency (`0.30 ms` p50 / `1.20 ms` p95), and 100/1,000-row hydration (`108.2 ms` / `684.4 ms` p50) are measured directly; mid-range mobile cold start remains labeled as a **Target** in [spec.md](spec.md).
- **Security Policy & Threat Model:** See [SECURITY.md](SECURITY.md), [docs/12-security-threat-model.md](docs/12-security-threat-model.md), and [docs/XSS_SAFETY_PROOF.md](docs/XSS_SAFETY_PROOF.md).

---

## Quick Verification

### Linux / macOS (POSIX)

```bash
go vet ./...
go test -count=1 ./...
GOOS=js GOARCH=wasm go vet ./...
GOOS=js GOARCH=wasm go build ./...
(cd cmd/fw && go run . doclint --json)
```

### Windows (PowerShell)

```powershell
go vet ./...
go test -count=1 ./...
$env:GOOS='js'; $env:GOARCH='wasm'; go vet ./...; go build ./...
cd cmd/fw; go run . doclint --json
```

---

## License

Licensed under the [MIT License](LICENSE).
