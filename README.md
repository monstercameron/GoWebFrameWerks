<p align="center">
  <img src="docs/assets/logo.png" alt="GoWebFrameWerks Logo" width="200" />
</p>

<h1 align="center">GoWebFrameWerks</h1>

<p align="center">
  <strong>Pure-Go, CSR-first full-stack WebAssembly web framework with Solid-style fine-grained reactivity, strict-CSP DOM execution, 7-layer typed CSS, zero-codegen RPC &amp; gRPC-over-WebSocket, same-binary multi-core Web Workers, and LLM-first MCP tooling.</strong>
</p>

<p align="center">
  <a href="https://monstercameron.github.io/GoWebFrameWerks/"><strong>Live Showcase &amp; 10 Interactive Demos</strong></a> &middot;
  <a href="https://monstercameron.github.io/GoWebFrameWerks/scale/"><strong>Live Scaling Workbench</strong></a> &middot;
  <a href="documentation/README.md"><strong>Documentation Hub</strong></a> &middot;
  <a href="documentation/01-getting-started.md"><strong>Getting Started</strong></a> &middot;
  <a href="documentation/09-scaling-and-js-interop.md"><strong>Scaling &amp; JS Interop</strong></a> &middot;
  <a href="SECURITY.md"><strong>Security</strong></a> &middot;
  <a href="LICENSE"><strong>MIT License</strong></a>
</p>

<p align="center">
  <code>v0.2.0 (0.x pre-1.0)</code> &middot; <code>Go 1.25+</code> &middot; <code>MIT License</code> &middot; <code>Zero External Core Deps</code> &middot; <code>Zero reflect in Wasm Core</code> &middot; <code>Strict CSP (0 Violations)</code>
</p>

---

<p align="center">
  <img src="docs/assets/mascot.jpg" alt="GoWebFrameWerks Mascot" width="240" />
</p>

## Why GoWebFrameWerks?

GoWebFrameWerks brings idiomatic Go discipline to the entire web stack — without virtual-DOM diffing, without JavaScript build pipelines, without code generation, and without third-party dependencies in the root Go module (`github.com/monstercameron/GoWebFrameWerks`).

| Pillar | Architecture |
| --- | --- |
| **Fine-Grained Reactivity (`rx`)** | Explicit `*rx.Track` dependency reads (`rx.New`, `rx.Untracked()`), zero global mutable scheduler state, synchronous intrusive `Owner` tree, glitch-free 2-phase push–pull `Memo`, `WatchSync` (SSR+client) vs. post-mount `Effect`, O(1) `KeyedList` and `Selector`, `Resource`, `Action`, and context-scoped `Provide`/`Use`. |
| **Sealed Typed UI (`h`, `a11y`, `head`, `validate`, `sanitize`)** | Compile-checked `...h.Item` HTML/SVG builders, zero `any`/`fmt`/`reflect`, default URL and `on*`/`srcdoc` XSS defense, IME-safe controlled bindings, canonical `h.T`/`h.Click`/`h.Submit`/`h.On`, Strict-CSP `h.Ref`/`h.OnMount` JS interop hooks, and fine-grained `If`, `Switch`, `For` (LIS moves), `Await`, `Suspense`, `ErrorBoundary`, and `Portal`. |
| **7-Layer Typed CSS (`css`)** | Deterministic `@layer` cascade (`fw-reset` through `fw-disabled`), 64-bit FNV-1a rule hashing, `css.Style` composition, reactive `css.When`, strict-CSP `css.BindPx`/`BindPercent`/`BindProp`, and auditable escape hatches. |
| **Stdlib-Aligned Routing & Streaming SSR (`router`, `app`)** | Go 1.22+ `net/http.ServeMux` precedence, `router.From(ctx)`, orthogonal `Layout` and `Prefix`, guards and safe redirects, blocking `Loaded`/`LoadedPage` loaders, `KeepAlive`, History/Hash modes, `app.Mount`/`app.New`, `SSRStream`/`SSRBuffered`/`SSRCSR`, O(N) hydration, HTTP/2 (`h2`/`h2c`), and HTTP/3 (`Alt-Svc` + listener hook). |
| **Zero-Codegen RPC & Native gRPC-WS (`rpc`, `rpc/grpcws`)** | Typed `Query`, `Action` (`ActionDef.Bind`), `Stream`, and `Upload` shared across SSR and Wasm with unified `rpc.WithMiddleware`, CSRF, `MaxBytesReader`, and SWR cache; plus native `grpc-ws.v1` multiplexed unary/server/client/bidi gRPC over WebSockets and an HTTP/2 upstream proxy bridge. |
| **Same-Binary Multi-Core Workers (`parallel`)** | Native OS-thread goroutines on `!wasm` and real self-spawning same-binary `WebAssembly.Module` Web Worker pools on `js/wasm` that work on **plain static hosting without `COOP`/`COEP`** via `window.__FW_LOADER__` (zero extra `.wasm` downloads), explicit `UsingWebWorkers()`/`WorkerCount()`/`FallbackReason()` diagnostics, zero-copy Transferable `parallel.Bytes`, `parallel.Map`, `parallel.SyncList`, and optional `SharedRing` under `COOP`/`COEP`. |
| **Zero-Cost-When-Unused Browser Platform (`web/*`, `anim`, `i18n`, `virtual`, `flags`)** | 11 portable browser packages (`cache`, `storage`, `storage/idb`, `pwa`, `realtime`, `observers`, `device`, `graphics`, `crypto`, `intl`, `workers`), GPU-composited `SpringSignal`/`Presence`/`ForFLIP`, reactive CLDR `i18n` with RTL support, and 100k-row windowed `virtual.List`. |
| **Chrome DevTools, LLM-First CLI, Hardened MCP & Headless Testing (`devtools`, `cmd/fw`, `testkit`)** | Zero-prod-byte `-tags fwdev` Chrome DevTools integration (Performance panel `GoWebFrameWerks` tracks, Go GC markers, `window.devtoolsFormatters`, `__FW_DEVTOOLS__.inspect($0)` / `.memory()` / `.traceUpdates(true)`), isolated `cmd/fw` CLI with live hot-swap dev server, 6-layer `.wasm` size pipeline, 8-check `fw vet`, 5-pillar `fw doclint`, loopback-hardened MCP CRUD server, shell-free `tools/gowasmexec`, and leak-checked `testkit`. |

---

## Quick Start

### 1. Install the Library and CLI

```bash
# Add GoWebFrameWerks v0.2.0 to your Go 1.25+ module (zero external dependencies)
go get github.com/monstercameron/GoWebFrameWerks@v0.2.0

# Install the fw CLI (lives in its own nested cmd/fw/go.mod)
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v0.2.0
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

> Ready for full-stack SSR, streaming Suspense, Chrome DevTools profiling, and scaling 100k-row Web Worker apps? See [01 — Getting Started](documentation/01-getting-started.md), [07 — CLI, MCP, Testing & Security](documentation/07-cli-mcp-testing-security.md), and [09 — Scaling Go/Wasm & JS Interop](documentation/09-scaling-and-js-interop.md).

### Chrome DevTools Wasm Integration (`-tags fwdev`)

Build with `-tags fwdev` (enabled automatically by `fw dev`) and register `app.WithOnMount(devtools.Install)` to unlock native Chrome DevTools introspection with **0 bytes** added to default or `-tags production` builds:

- **Performance Panel Custom Tracks (`GoWebFrameWerks`):** Reactive flushes, mount/hydration spans, worker dispatches, and Go GC markers appear directly on custom Performance timelines.
- **Custom Object Formatters (`window.devtoolsFormatters`):** Pretty-print signals, owners, and runtime snapshots natively in the Chrome Console.
- **Elements & Memory Console API (`window.__FW_DEVTOOLS__`):** Run `__FW_DEVTOOLS__.inspect($0)` on any selected DOM node in Elements, `__FW_DEVTOOLS__.memory()` for live Go heap & Wasm linear memory stats, and `__FW_DEVTOOLS__.traceUpdates(true)` to flash reactive DOM updates live.

---

## Documentation

Browse the structured documentation in [documentation/README.md](documentation/README.md) or jump straight to a guide:

| # | Guide | Topics Covered |
| --- | --- | --- |
| 01 | [Getting Started](documentation/01-getting-started.md) | Go 1.25+ setup, `go get`, `fw` CLI install, project layout, build tags, minimal CSR and full-stack SSR apps |
| 02 | [Reactivity (`rx`)](documentation/02-reactivity-rx.md) | Explicit `*rx.Track`, `Signal`, `Memo`, `Effect`, `Batch`, `Owner`, `KeyedList`, `Selector`, `Resource`, `Action`, scoped DI |
| 03 | [HTML, Typed CSS & Accessibility](documentation/03-html-css-a11y.md) | Sealed `h` builders, control flow (`If`/`Switch`/`For`/`Suspense`/`ErrorBoundary`/`Portal`), 7-layer `css`, `a11y`, `head`, `validate`, `sanitize` |
| 04 | [Routing, SSR & HTTP](documentation/04-routing-ssr-http.md) | `router.Mux` ServeMux precedence, `Layout`/`Prefix`, guards, `LoadedPage`, `KeepAlive`, streaming SSR, hydration, HTTP/2 & HTTP/3 |
| 05 | [RPC, gRPC-WS & Multi-Core Parallelism](documentation/05-rpc-grpcws-parallel.md) | Zero-codegen `rpc`, `rpc/grpcws` multiplexed gRPC over WebSockets + HTTP/2 proxy, same-binary `parallel` Web Workers & `SharedRing` |
| 06 | [Browser Platform, Motion & i18n](documentation/06-browser-platform-motion-i18n.md) | All 11 `web/*` packages, GPU `anim` (`SpringSignal`, `Presence`, `ForFLIP`), `virtual.List`, reactive CLDR `i18n` + RTL, `flags` |
| 07 | [CLI, MCP, Testing & Security](documentation/07-cli-mcp-testing-security.md) | Complete `fw` CLI reference, 8-check `fw vet`, 5-pillar `fw doclint`, hardened loopback MCP server, Chrome DevTools (`devtools`), `testkit`, Strict CSP |
| 08 | [Examples & Benchmarks](documentation/08-examples-and-benchmarks.md) | All 10 graduated examples, live GitHub Pages showcase + Scaling Workbench, full 23-scenario Chromium benchmark vs. Vanilla JS & React 19.2.4 |
| 09 | [Scaling Go/Wasm & JS Interop](documentation/09-scaling-and-js-interop.md) | Honest Go/Wasm scale limits (single binary, monotonic linear memory, main-thread GC), multi-binary splitting, worker-owned datasets, Strict-CSP JS widget interop, and `v0.2.0` stability tiers |

### Architecture & Engineering References

- **Canonical Specification:** [spec.md](spec.md)
- **Engineering & Google Go Style Guide:** [AGENTS.md](AGENTS.md)
- **Engineering Devlog:** [DEVLOG.md](DEVLOG.md)
- **LLM Quick Reference:** [llms.txt](llms.txt)
- **Canonical `FW-*` Error Codes:** [docs/error-codes.md](docs/error-codes.md)
- **Engineering Notes & Review Fixes:** [docs/ENGINEERING_NOTES.md](docs/ENGINEERING_NOTES.md) &middot; [docs/review-fixes.md](docs/review-fixes.md)
- **Benchmark Governance:** [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md)

---

## Live Showcase, Scaling Workbench & 10 Interactive Examples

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

---

## Real Chromium Benchmarks (Honest `v0.2.1` Snapshot)

Measured in a single real Playwright Chromium session (`node bench/vs-react/run.mjs --target=all`, `2026-12-18T05:31Z`, commit `4168d0a`, `fwWasmSha256: 42e151d024b9`, `4,212,714` bytes) against a **Vanilla JS (ES2022) reference ceiling** and **fair `React.memo` React 19.2.4** (`3` warm-ups + `15` iterations, synchronous `t0` to `offsetHeight` layout boundary, **23/23 100% bit-for-bit FNV-1a DOM checksum parity**; Wasm built with `GOEXPERIMENT=nojsonv2,simd -tags production -trimpath -ldflags='-s -w'`). Full 23-scenario data and governance live in [08 — Examples & Benchmarks](documentation/08-examples-and-benchmarks.md), [bench/vs-react/results-compare.json](bench/vs-react/results-compare.json), and [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md).

- **Overall (23 scenarios):** **`1.18x`** GeoMean vs. fair `React.memo` React 19.2.4 (**`15/23`** faster-or-tied, **`8/23`** `>= 2x`) &middot; **`3.18x`** GeoMean vs. Vanilla JS ceiling (`1 SANITY_WARN` on `krause-update-10th` due to Vanilla layout jitter `16.2 ms` vs. FW `12.5 ms`)
- **Updates & Keyed Mutations (16 scenarios):** **`2.02x`** GeoMean vs. React 19.2.4
- **Mount / First-Paint (7 scenarios):** **`0.34x`** GeoMean vs. React 19.2.4 &middot; **`4.77x`** GeoMean vs. Vanilla JS ceiling

### Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](bench/vs-react/BENCHMARK_GOVERNANCE.md), bulk first-paint and initial creation are always reported first so incremental update wins never mask mount costs. Unvirtualized bulk initial mount in standard-Go Wasm remains slower than native JS and is an explicit pre-`1.0` optimization target (use `virtual.List` and `router.KeepAlive()` for large datasets today):

| Mount / First-Paint Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks (ms) | vs. React | vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` (8,002 nodes) | 42.5 | 55.5 | 159.5 | 0.35x | 3.75x |
| `krause-replace-1k` (8,002 nodes) | 39.9 | 55.3 | 174.1 | 0.32x | 4.36x |
| `core-list-render` (601 nodes) | 5.5 | 7.0 | 22.7 | 0.31x | 4.13x |
| `deep-render` (511 nodes) | 5.7 | 6.8 | 12.1 | 0.56x | 2.12x |
| `content-render` (601 nodes) | 5.7 | 7.4 | 18.2 | 0.41x | 3.19x |
| `core-append` (901 nodes) | 1.7 | 4.7 | 14.2 | 0.33x | 8.35x |
| `primitive-append` (751 nodes) | 1.2 | 3.9 | 17.7 | 0.22x | 14.75x |

### Incremental Reactive Updates & Keyed Mutations (Selected Highlights)

On fine-grained state updates and keyed list mutations, GoWebFrameWerks avoids VDOM diffing and averages **`2.02x` faster than fair `React.memo` React 19.2.4** (`15/23` scenarios faster-or-tied, `8/23` `>= 2x`):

| Incremental Update Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks (ms) | Speedup vs. React |
| --- | ---: | ---: | ---: | ---: |
| `krause-swap-rows` (1,000 rows) | 3.3 | 41.7 | **6.3** | **6.62x** |
| `deep-refresh` (no-op refresh) | 0.0 | 2.0 | **0.4** | **5.00x** |
| `deep-update` (deep tree) | 0.1 | 3.3 | **0.7** | **4.71x** |
| `krause-clear-1k` (1,000 rows) | 2.8 | 12.2 | **3.8** | **3.21x** |
| `core-filter` (200 -> 66) | 0.4 | 3.7 | **1.5** | **2.47x** |
| `enterprise-subtree-update` | 0.5 | 3.0 | **1.3** | **2.31x** |
| `krause-update-10th` (100 rows) | 16.2 | 25.3 | **12.5** | **2.02x** |
| `core-refresh` (no-op refresh) | 0.0 | 1.0 | **0.5** | **2.00x** |
| `krause-select-row` (1,000 rows) | 14.4 | 21.6 | **12.3** | **1.76x** |
| `content-update` (60 cards) | 1.3 | 4.6 | **3.1** | **1.48x** |

### Optional Hardware SIMD Acceleration (`GOEXPERIMENT=simd`, `simd/archsimd`)

`internal/simdfast` ships opt-in `simd/archsimd` kernels for **ARM64 NEON**, **Wasm `simd128`**, and **AMD64 AVX2** (with zero-overhead pure-Go scalar fallback on default Go 1.25+ builds and zero `fmt`/`reflect` imports). Measured natively on `go1.27.3 windows/arm64` (`0 B/op`, `0 allocs/op`; strictly separated from browser Wasm timings above):

| Kernel (`internal/simdfast`) | Scalar (`ns/op`) | ARM64 NEON (`ns/op`) | Throughput | Speedup |
| --- | ---: | ---: | ---: | ---: |
| `FindCSSUnsafeByte` (576 B) | 435.9 | **17.96** | 32.1 GB/s | **24.27x** |
| `CountMatchingUint8` (100 KB) | 40,219 | **2,837** | 35.3 GB/s | **14.18x** |
| `FindURLSpecialByte` (525 B) | 242.2 | **19.94** | 26.3 GB/s | **12.15x** |
| `FindHTMLEscapeText` (550 B) | 223.9 | **19.00** | 29.0 GB/s | **11.78x** |
| `FindHTMLEscapeAttr` (590 B) | 226.8 | **23.12** | 25.5 GB/s | **9.81x** |
| `SumUint32` (100k u32 / 400 KB) | 30,875 | **11,791** | 33.9 GB/s | **2.62x** |

---

## Honest Limitations & `0.x` Status

GoWebFrameWerks ships as **`v0.2.0` (`0.x` pre-1.0)** under the [MIT License](LICENSE):

- **Pre-1.0 API Stability & Tiers:** `v0.2.0` converges on one canonical name per concept (`rx.New`, `rx.Untracked()`, `rx.WatchSync` vs. `rx.Effect`, `h.T`, `h.Click`, `h.Submit`, `router.From`, `rpc.WithMiddleware`, `ActionDef.Bind`, `app.Mount`). See [09 — Scaling Go/Wasm & JS Interop](documentation/09-scaling-and-js-interop.md) §3 for Tier 1 vs. Tier 2 package stability expectations and `apidiff` upgrade auditing before `v1.0.0`.
- **Bulk Mount Cost vs. Native JS:** Initial bulk mounts (`krause-create-1k`, `core-list-render`, `primitive-append`) are currently **`2.1x` to `4.4x` slower than Vanilla JS** on typical lists (`0.34x` GeoMean vs. React 19.2.4, `4.77x` GeoMean vs. Vanilla JS in single-session `--target=all`). Fine-grained updates average **`2.02x` faster than React** (`15/23` faster-or-tied), while bulk mount allocation remains an active `0.x` optimization target.
- **Standard-Go Wasm Binary Size:** Standard Go `GOOS=js GOARCH=wasm` binaries are ~`3.4–3.6 MB` raw (~`850–950 KiB` gzipped) for minimal apps and ~`5.25 MB` raw with default JSON `rpc`. Always serve precompressed `.br`/`.gz` with immutable caching in production.
- **TinyGo Is Not Wired in CI:** Tier-2 TinyGo compilation is a future goal and is **not** currently verified by any GitHub Actions workflow.
- **Unmeasured Target Budgets:** `oninput` keystroke latency, 1,000-node SSR hydration timing, worker cold-start RSS, and Firefox/WebKit E2E lanes are documented as goals in [spec.md](spec.md) and are not yet automated in CI.
- **Security Policy:** See [SECURITY.md](SECURITY.md) for vulnerability reporting and our strict-CSP, sanitization, and loopback MCP threat model.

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
