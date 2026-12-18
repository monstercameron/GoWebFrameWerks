<p align="center">
  <img src="docs/assets/logo.png" alt="GoWebFrameWerks Logo" width="200" />
</p>

<h1 align="center">GoWebFrameWerks</h1>

<p align="center">
  <strong>Pure-Go, CSR-first full-stack WebAssembly web framework with Solid-style fine-grained reactivity, strict-CSP DOM execution, 7-layer typed CSS, zero-codegen RPC &amp; gRPC-over-WebSocket, same-binary multi-core Web Workers, and LLM-first MCP tooling.</strong>
</p>

<p align="center">
  <a href="https://monstercameron.github.io/GoWebFrameWerks/"><strong>Live Showcase &amp; 10 Interactive Demos</strong></a> &middot;
  <a href="documentation/README.md"><strong>Documentation Hub</strong></a> &middot;
  <a href="documentation/01-getting-started.md"><strong>Getting Started</strong></a> &middot;
  <a href="documentation/08-examples-and-benchmarks.md"><strong>Examples &amp; Benchmarks</strong></a> &middot;
  <a href="SECURITY.md"><strong>Security</strong></a> &middot;
  <a href="LICENSE"><strong>MIT License</strong></a>
</p>

<p align="center">
  <code>v0.1.0 (0.x pre-1.0)</code> &middot; <code>Go 1.25+</code> &middot; <code>MIT License</code> &middot; <code>Zero External Core Deps</code> &middot; <code>Zero reflect in Wasm Core</code> &middot; <code>Strict CSP (0 Violations)</code>
</p>

---

<p align="center">
  <img src="docs/assets/mascot.jpg" alt="GoWebFrameWerks Mascot" width="240" />
</p>

## Why GoWebFrameWerks?

GoWebFrameWerks brings idiomatic Go discipline to the entire web stack — without virtual-DOM diffing, without JavaScript build pipelines, without code generation, and without third-party dependencies in the root Go module (`github.com/monstercameron/GoWebFrameWerks`).

| Pillar | Architecture |
| --- | --- |
| **Fine-Grained Reactivity (`rx`)** | Explicit `*rx.Track` dependency reads, zero global mutable scheduler state, synchronous intrusive `Owner` tree, glitch-free 2-phase push–pull `Memo`/`Effect`, O(1) `KeyedList` and `Selector`, `Resource`, `Action`, and context-scoped `Provide`/`Use`. |
| **Sealed Typed UI (`h`, `a11y`, `head`, `validate`, `sanitize`)** | Compile-checked `...h.Item` HTML/SVG builders, zero `any`/`fmt`/`reflect`, default URL and `on*`/`srcdoc` XSS defense, IME-safe controlled bindings, concise `h.T`/`h.Click`/`h.Submit` helpers, and fine-grained `If`, `Switch`, `For` (LIS moves), `Await`, `Suspense`, `ErrorBoundary`, and `Portal`. |
| **7-Layer Typed CSS (`css`)** | Deterministic `@layer` cascade (`fw-reset` through `fw-disabled`), 64-bit FNV-1a rule hashing, `css.Style` composition, reactive `css.When`, strict-CSP `css.BindPx`/`BindPercent`/`BindProp`, and auditable escape hatches. |
| **Stdlib-Aligned Routing & Streaming SSR (`router`, `app`)** | Go 1.22+ `net/http.ServeMux` precedence, orthogonal `Layout` and `Prefix`, guards and safe redirects, blocking `Loaded`/`LoadedPage` loaders, `KeepAlive`, History/Hash modes, `SSRStream`/`SSRBuffered`/`SSRCSR`, O(N) hydration, HTTP/2 (`h2`/`h2c`), and HTTP/3 (`Alt-Svc` + listener hook). |
| **Zero-Codegen RPC & Native gRPC-WS (`rpc`, `rpc/grpcws`)** | Typed `Query`, `Action`, `Stream`, and `Upload` shared across SSR and Wasm with unified middleware, CSRF, `MaxBytesReader`, and SWR cache; plus native `grpc-ws.v1` multiplexed unary/server/client/bidi gRPC over WebSockets and an HTTP/2 upstream proxy bridge. |
| **Same-Binary Multi-Core Workers (`parallel`)** | Native OS-thread goroutines on `!wasm` and self-spawning same-binary `WebAssembly.Module` Web Worker pools on `js/wasm` (zero extra `.wasm` downloads), zero-copy Transferable `parallel.Bytes`, `parallel.Map`, `parallel.SyncList`, and optional `SharedRing` under `COOP`/`COEP`. |
| **Zero-Cost-When-Unused Browser Platform (`web/*`, `anim`, `i18n`, `virtual`, `flags`)** | 11 portable browser packages (`cache`, `storage`, `storage/idb`, `pwa`, `realtime`, `observers`, `device`, `graphics`, `crypto`, `intl`, `workers`), GPU-composited `SpringSignal`/`Presence`/`ForFLIP`, reactive CLDR `i18n` with RTL support, and 10k-row windowed `virtual.List`. |
| **LLM-First CLI, Hardened MCP & Headless Testing (`cmd/fw`, `testkit`)** | Isolated `cmd/fw` CLI with live hot-swap dev server, 6-layer `.wasm` size pipeline, 7-check `fw vet`, 5-pillar `fw doclint`, loopback-hardened MCP CRUD server, shell-free `tools/gowasmexec`, and leak-checked `testkit`. |

---

## Quick Start

### 1. Install the Library and CLI

```bash
# Add GoWebFrameWerks v0.1.0 to your Go 1.25+ module (zero external dependencies)
go get github.com/monstercameron/GoWebFrameWerks@v0.1.0

# Install the fw CLI (lives in its own nested cmd/fw/go.mod)
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v0.1.0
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

> Ready for full-stack SSR, streaming Suspense, and shared RPC? See [01 — Getting Started](documentation/01-getting-started.md) and [04 — Routing, SSR & HTTP](documentation/04-routing-ssr-http.md).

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
| 07 | [CLI, MCP, Testing & Security](documentation/07-cli-mcp-testing-security.md) | Complete `fw` CLI reference, `fw vet`, 5-pillar `fw doclint`, hardened loopback MCP server, `devtools`, `testkit`, Strict CSP |
| 08 | [Examples & Benchmarks](documentation/08-examples-and-benchmarks.md) | All 10 graduated examples, live GitHub Pages showcase, full 23-scenario Chromium benchmark vs. Vanilla JS & React 19.2.4 |

### Architecture & Engineering References

- **Canonical Specification:** [spec.md](spec.md)
- **Engineering & Google Go Style Guide:** [AGENTS.md](AGENTS.md)
- **Engineering Devlog:** [DEVLOG.md](DEVLOG.md)
- **LLM Quick Reference:** [llms.txt](llms.txt)
- **Canonical `FW-*` Error Codes:** [docs/error-codes.md](docs/error-codes.md)
- **Engineering Notes & Review Fixes:** [docs/ENGINEERING_NOTES.md](docs/ENGINEERING_NOTES.md) &middot; [docs/review-fixes.md](docs/review-fixes.md)
- **Benchmark Governance:** [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md)

---

## Live Showcase & 10 Interactive Examples

Try all 10 live WebAssembly demos in your browser at **[https://monstercameron.github.io/GoWebFrameWerks/](https://monstercameron.github.io/GoWebFrameWerks/)**, or inspect the source directly in this repository:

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

## Real Chromium Benchmarks (Honest Snapshot)

Measured in real Playwright Chromium against a **Vanilla JS (ES2022) reference ceiling** and **fair `React.memo` React 19.2.4** (`3` warm-ups + `15` iterations, synchronous `t0` to `offsetHeight` layout boundary, **23/23 100% bit-for-bit FNV-1a DOM checksum parity**, **0 `SANITY_WARN`** flags). Full 23-scenario data and governance live in [08 — Examples & Benchmarks](documentation/08-examples-and-benchmarks.md) and [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md).

### Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](bench/vs-react/BENCHMARK_GOVERNANCE.md), bulk first-paint and initial creation are always reported first so incremental update wins never mask mount costs. In `v0.1.0`, GoWebFrameWerks achieves a geometric mean of **`0.57x` vs. fair `React.memo` React 19.2.4** (`3.26x` vs. Vanilla JS ceiling) across the 7 bulk-mount scenarios — users feel mount latency on first paint and route transitions, and narrowing this remaining gap to Vanilla JS is an explicit pre-`1.0` optimization priority:

| Mount / First-Paint Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks `0.1.0` (ms) | vs. React | vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` (8,002 nodes) | 41.7 | 54.3 | 94.6 | 0.57x | 2.27x |
| `krause-replace-1k` (8,002 nodes) | 36.4 | 53.1 | 95.8 | 0.55x | 2.63x |
| `core-list-render` (601 nodes) | 5.6 | 7.2 | 15.3 | 0.47x | 2.73x |
| `deep-render` (511 nodes) | 3.3 | 7.5 | 9.3 | 0.81x | 2.82x |
| `content-render` (601 nodes) | 5.6 | 6.5 | 10.2 | 0.64x | 1.82x |
| `core-append` (901 nodes) | 1.9 | 5.1 | 8.5 | 0.60x | 4.47x |
| `primitive-append` (751 nodes) | 1.0 | 4.2 | 10.4 | 0.40x | 10.40x |

### Incremental Reactive Updates & Keyed Mutations (Selected Highlights)

On fine-grained state updates and keyed list mutations, GoWebFrameWerks avoids VDOM diffing and matches the Vanilla JS ceiling on 1,000-row selection and 10th-row updates while beating fair `React.memo` React 19.2.4:

| Incremental Update Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks `0.1.0` (ms) | Speedup vs. React |
| --- | ---: | ---: | ---: | ---: |
| `krause-swap-rows` (1,000 rows) | 3.3 | 41.2 | **4.8** | **8.58x** |
| `deep-refresh` (no-op refresh) | 0.0 | 1.2 | **0.3** | **4.00x** |
| `deep-update` (deep tree) | 0.1 | 2.8 | **0.8** | **3.50x** |
| `enterprise-subtree-update` | 0.4 | 3.1 | **1.2** | **2.58x** |
| `krause-update-10th` (100 rows) | 13.0 | 21.2 | **12.3** | **1.72x** |
| `content-update` (60 cards) | 1.2 | 3.9 | **2.4** | **1.63x** |
| `krause-select-row` (1,000 rows) | 13.6 | 19.5 | **12.7** | **1.53x** |
| `krause-remove-row` (1,000 rows) | 3.0 | 7.1 | **5.0** | **1.42x** |
| `core-stress-update` (100 rows) | 1.4 | 3.8 | **2.8** | **1.36x** |

---

## Honest Limitations & `0.x` Status

GoWebFrameWerks ships as **`v0.1.0` (`0.x` pre-1.0)** under the [MIT License](LICENSE):

- **Pre-1.0 API Stability:** Core APIs (such as bare-component `app.Mount` and `h.Click`/`h.Submit`) are still evolving as real-world ergonomics are tested. Expect potential minor breaking changes before `v1.0.0`.
- **Bulk Mount Cost vs. Native JS:** Initial bulk mounts (`krause-create-1k`, `core-list-render`, `primitive-append`) are currently **`1.8x` to `4.5x` slower than Vanilla JS** (`0.57x` GeoMean vs. React 19.2.4). Fine-grained updates match Vanilla JS and beat React, while bulk mount allocation remains an active `0.x` optimization target.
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
