<p align="center">
  <img src="site/static/assets/logo.png" alt="GoWebFrameWerks Logo" width="200" />
</p>

<h1 align="center">GoWebFrameWerks</h1>

<p align="center">
  <strong>Pure-Go, CSR-first full-stack WebAssembly web framework with formally verified Solid-style reactivity, XSS-free-by-construction typed HTML &amp; 7-layer/Tailwind CSS, headless WAI-ARIA widgets, lazy route binaries, zero-codegen RPC &amp; gRPC-WS, same-binary multi-core Web Workers, deterministic replay bug reports, and LLM-first MCP tooling.</strong>
</p>

<p align="center">
  <a href="https://monstercameron.github.io/GoWebFrameWerks/"><strong>Live Showcase &amp; 15 Interactive Demos</strong></a> &middot;
  <a href="https://monstercameron.github.io/GoWebFrameWerks/scale/"><strong>Live Scaling Workbench</strong></a> &middot;
  <a href="https://monstercameron.github.io/GoWebFrameWerks/restaurant/"><strong>Live Restaurant App</strong></a> &middot;
  <a href="docs/README.md"><strong>Documentation Hub</strong></a> &middot;
  <a href="docs/AVERAGE_APP.md"><strong>Average App Cheat Sheet</strong></a> &middot;
  <a href="docs/00-concepts.md"><strong>Core Concepts</strong></a> &middot;
  <a href="docs/16-cookbook.md"><strong>Cookbook</strong></a> &middot;
  <a href="docs/CLAIMS_LEDGER.md"><strong>Claims Ledger</strong></a> &middot;
  <a href="docs/SECURITY_SCORECARD.md"><strong>Security Scorecard</strong></a> &middot;
  <a href="bench/agent-eval/README.md"><strong>Agent Eval (TST-10)</strong></a> &middot;
  <a href="COMPATIBILITY.md"><strong>Compatibility</strong></a> &middot;
  <a href="SUPPORT.md"><strong>Support</strong></a> &middot;
  <a href="SECURITY.md"><strong>Security</strong></a> &middot;
  <a href="LICENSE"><strong>MIT License</strong></a>
</p>

<p align="center">
  <code>v1.27.0</code> &middot; <code>Go 1.25+</code> &middot; <code>MIT License</code> &middot; <code>Zero External Core Deps</code> &middot; <code>Zero reflect in Wasm Core</code> &middot; <code>Strict CSP (0 Violations)</code> &middot; <code>TLA+ Formal Model</code>
</p>

---

<p align="center">
  <img src="site/static/assets/mascot.jpg" alt="GoWebFrameWerks Mascot" width="240" />
</p>

## Why GoWebFrameWerks?

**Built for long-session, data-heavy, offline-first, and AI-authored web applications** — admin consoles, dashboards, internal tools, editors, and local-first workbenches where one typed Go language from database to DOM, strict CSP security by default, and flat 100k-row latency matter far more than a marketing-page cold start. *(See [When to Use GoWebFrameWerks](docs/WHEN_TO_USE.md) for an honest comparison against Astro, Next.js, SvelteKit, and plain HTML.)*

- **One typed language from database to DOM:** One Go struct defines your SQL table, binary IndexedDB codec, typed RPC contract, form validator, and virtualized grid columns — a field rename is a compile error across server and client in one pass. Try it in 60 seconds with `fw new crud --table tasks`.
- **Built so AI agents write it right on the first try:** Canonical `llms.txt`, sealed compile-checked builders, zero hook footguns, `fw vet` (catching Tailwind typos, blocking handlers, and Wasm scaling traps before runtime), and the reproducible [GWFW vs. React vs. Svelte agent benchmark](bench/agent-eval/README.md).
- **Local-first & secure by default:** IndexedDB `Collection.PutMany`, cross-tab `BroadcastChannel` sync, blocked-storage fallback, Strict CSP with per-request nonces, CSRF cross-origin protection, zip-bomb limits, and encrypted/revocable sessions verified live in [docs/SECURITY_SCORECARD.md](docs/SECURITY_SCORECARD.md).

GoWebFrameWerks brings idiomatic Go discipline to the entire web stack — without virtual-DOM diffing, without JavaScript build pipelines, without code generation, and without third-party dependencies in the root Go module (`github.com/monstercameron/GoWebFrameWerks`).

| Pillar | Architecture |
| --- | --- |
| **Fine-Grained Reactivity (`rx`, `formal/rxmodel`)** | Explicit `*rx.Track` dependency reads (`rx.New`, `rx.Untracked()`), zero global mutable scheduler state, synchronous intrusive `Owner` tree, glitch-free O(1) lazy push–pull `Memo`, `NewAsyncMemo`, `Transition` (queued callbacks run in order inside one `Batch` on the next tick; only `TransitionCancellable` supersedes earlier calls via `stale()`; not time-sliced)/`Deferred`/`Optimistic`, `NewDerivedListWithState` (zero-barrier `[]int` index sort), `Reconcile`, `BatchMicrotask`, `Persist`, `Controller`, `CommandHistory`, `KeyedList`, `Selector`, `Resource`, `Action`, scoped DI — specified in TLA+ (`RxScheduler.tla`) and differentially fuzzed (`298k+` execs, `0` discrepancies). |
| **Sealed Typed UI & Headless A11y (`h`, `a11y`, `head`, `validate`, `sanitize`)** | Compile-checked `...h.Item` HTML/SVG builders, 99 typed DOM event helpers, `h.Activity`/`Attach`/`Defer`/`Loading`/`Reveal`/`OnUnmount`/`Key`/`Delegate`/`Image`/`DefineFont`/`Static`/`ServerIsland`, unified `validate.NewTypedForm` + `h.BindField` (`h.BindIntField`/`BindFloatField` bind typed number fields without adapters, `h.FieldGroup` renders label, control and live error, `h.SubmitButton`), `v-model` modifiers (`BindValueWith`/`BindNumber`), `h.LongPress`, `h.HTMLAttr`/`BodyAttr` (+ `BindHTMLAttr`/`BindBodyAttr`), `h.ElRef` pointer capture and text selection, XSS-free-by-construction defense (`235k+` fuzz execs + 101-payload Chromium mXSS diff), `head` Sitemap/Robots/OG-Image handlers, and 19 WAI-ARIA APG headless widgets (`Dialog`, `Menu`, `Menubar`, `ContextMenu`, `Combobox`, `Listbox`, `Toolbar`, `Accordion`, `Tabs`, `Tooltip`, `ToastManager`, `SortableList`, `DatePicker`, `Slider`, `ProgressBar`, `Drawer`, `Stepper`, `ChipList`, `TreeView`) + viewport-aware `PositionOverlay`. |
| **7-Layer Typed CSS & Tailwind Utilities (`css`, `css/tw`)** | Deterministic `@layer` cascade (`fw-reset` through `fw-disabled`), 64-bit FNV-1a rule hashing, `css.Style`, typed `GridColsTracks`/`GridRowsTracks`, reactive `css.When`, typed media queries (`css.MediaWidthAtLeast`/`MediaAnd`, no strings), strict-CSP `css.BindPx`/`BindPercent`/`BindProp`, plus pure-Go `css/tw` Tailwind-style utility classes (`tw.Class(...)`) and typed Go rules with zero Node/PostCSS. |
| **Stdlib-Aligned Routing, Caching, SSR & Startup Modes (`router`, `app`)** | Go 1.22+ `net/http.ServeMux` precedence, `router.From(ctx)`, `WithKeepAliveCache` (LRU + `OnActivate`/`OnDeactivate`), `AsModalFrom` intercepting modal routes, `WithLoadingSlot`/`WithErrorSlot`/`WithNotFoundSlot`, `LazyBinary`, `PrefetchOnIntent`/`PrefetchOnViewport`, `NavTiming`, `app.Render` (`ModeAuto` server-then-Wasm), `app.Enhance`, `app.BoostScript`, explicit user-scoped `app.CacheComponent`/`CacheHole`, `app.WithProxy`, `app.WithPublicFiles`, `app.ISRRegistry`, `app.After`, Trusted Types `"fw"` policy (`app.WithTrustedTypes`), O(N) hydration with O(1) `h.Static` (`data-fw-static="1"`) static-subtree skip (not Qwik-style resumability), and HTTP/2 + HTTP/3 delivery. |
| **Zero-Codegen RPC & Native gRPC-WS (`rpc`, `rpc/grpcws`)** | Typed `Query`, `Action`, `UseQuery`/`UseMutation`/`UseLiveQuery`, progressive `DefineForm`/`HandleForm`/`UseForm`, client frame batching (`WithBatching`), server-driven `rpc.Revalidate` (`X-FW-Revalidate`), client interceptors, reflect-free `RecordWireCodec`, `LazyQuery`/`LazyAction`, `Stream`, `Upload`, unified `rpc.WithMiddleware`, CSRF, `MaxBytesReader`, and SWR cache; plus native `grpc-ws.v1` multiplexed gRPC over WebSockets. |
| **Same-Binary Multi-Core Workers & Data (`parallel`, `column`, `content`)** | Native OS-thread goroutines on `!wasm` and real self-spawning same-binary `WebAssembly.Module` Web Worker pools on `js/wasm` working on **plain static hosting without `COOP`/`COEP`**, `parallel.DeriveList`, Transferable `parallel.Bytes`, `SharedRing`, Tier-2 pointer-free `column.Table` (`2.77x` less memory at 100k rows), and zero-dep `content/` typed Markdown/JSON/`LiveCollection`. |
| **Zero-Cost-When-Unused Browser Platform (`web/*`, `anim`, `i18n`, `virtual`, `flags`, `fwerr`, `fwlog`)** | 18 portable browser packages (`cache`, `crypto`, `device`, `graphics`, `interop` + `DefineCustomElement`, `intl`, `locks`, `media`, `observers` + `MatchMedia`/`Breakpoints`/`Idle`/`ElementSize`, `push`, `pwa`, `realtime`, `scheduler`, `storage`, `storage/idb` + `storage/idb/sync`, `vitals`, `workers`), `anim` presets (`Fade`/`Slide`/`Scale`/`Collapse`/`If`), full RTL/ICU `i18n`, `virtual.List` + `TableSort`/`Paginator`, `fwerr` (`CodeOf`/`Explain`), and opt-in `fwlog`. |
| **DevTools, Replay, CLI, MCP, Skills & Testing (`devtools`, `replay`, `cmd/fw`, `skills`, `testkit`)** | Zero-prod-byte `-tags fwdev` DevTools overlay (Signals, Lifetimes, Pinia-style Stores time-travel, `h.SrcLoc` DOM annotations), deterministic `replay/`, isolated `cmd/fw` CLI (`new crud`, `add`, `gen-routes`, `extract-i18n`, `update`, `audit`, `soak`, `build --simd --islands --element`, `release --dual-simd`, `export --ppr`, `dev --prod-parity`, `dev --preview <addr>` (LAN preview of application pages only, no dev endpoints or MCP), type-aware `update` (resolves receivers with `go/types`), `//fw:ignore <RULE> <reason>` for one-line `fw vet` suppressions, + in-place literal/CSS hot-patching for `h.T`/`h.Text`/`css.Token`/`css.Var`/`tw.Class` and `:root` CSS custom properties, falling back to Wasm rebuild on other Go edits), Elm-style diagnostics, loopback-hardened MCP server + 5 adoption skills (`skills/*/SKILL.md`), `app.StrictModeProbe`, and `testkit.NewUser` + auto-waiting `FindBy*`. |

---

## Quick Start

### 1. Install the Library and CLI

```bash
# Add GoWebFrameWerks to your Go 1.25+ module (zero external dependencies)
go get github.com/monstercameron/GoWebFrameWerks@latest

# Install the fw CLI (lives in its own nested cmd/fw/go.mod)
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@latest
```

### 2. Scaffold and Run a New Project

```bash
fw doctor
fw new crud --table tasks   # Full typed local-first CRUD app in one command
fw new feed-app --template=feed # Shared-contract Werks, Widgets, and Wire feed
cd tasks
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
		h.P(h.T("Count: "), h.Span(h.TextInt(count.Get))),
		h.P(h.T("Doubled: "), h.Span(h.TextInt(doubled.Get))),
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

Browse the structured documentation in [docs/README.md](docs/README.md), start with the one-page [Average App Cheat Sheet (One Blessed API Per Job)](docs/AVERAGE_APP.md), or jump straight to a guide:

| # | Guide | Topics Covered |
| --- | --- | --- |
| 00 | [Core Concepts & Mental Model](docs/00-concepts.md) | Components run once, `Get(t)` vs. `Peek()`, `Owner` lifetimes, `Effect` vs. `WatchSync`, non-blocking handlers, 6 classic mistakes |
| 01 | [Getting Started](docs/01-getting-started.md) | Go 1.25+ setup, `go get`, `fw` CLI install, project layout, build tags, minimal CSR and full-stack SSR apps |
| 02 | [Reactivity (`rx`)](docs/02-reactivity-rx.md) | Explicit `*rx.Track`, `Signal`, `Memo`, `Effect`, `Batch`, `Owner`, `KeyedList`, `Selector`, `Resource`, `Action`, scoped DI |
| 03 | [HTML, Typed CSS, Tailwind & A11y](docs/03-html-css-a11y.md) | Sealed `h` builders, control flow, 7-layer `css` + `css/tw` Tailwind utilities, headless `a11y` widgets, `head`, `validate`, `sanitize` |
| 04 | [Routing, Lazy Binaries, SSR & HTTP](docs/04-routing-ssr-http.md) | `router.Mux` ServeMux precedence, `Layout`/`Prefix`, guards, `LoadedPage`, `KeepAlive`, `router.LazyBinary`, streaming SSR, hydration, HTTP/2 & HTTP/3 |
| 05 | [RPC, gRPC-WS & Multi-Core Parallelism](docs/05-rpc-grpcws-parallel.md) | Zero-codegen `rpc`, `rpc/grpcws` multiplexed gRPC over WebSockets + HTTP/2 proxy, same-binary `parallel` Web Workers & `SharedRing` |
| 06 | [Browser Platform, Interop, Motion & i18n](docs/06-browser-platform-motion-i18n.md) | All 18 `web/*` packages (`web/interop`, `idb`, `BroadcastChannel`, `OnPageHide`), GPU `anim`, `virtual.List`, reactive CLDR `i18n` + RTL, `flags` |
| 07 | [CLI, MCP, Testing & Security](docs/07-cli-mcp-testing-security.md) | Complete `fw` CLI reference, `fw build --simd`, 8-check `fw vet`, 5-pillar `fw doclint`, loopback MCP server, `testkit`, Strict CSP |
| 08 | [Examples & Benchmarks](docs/08-examples-and-benchmarks.md) | The graduated examples, live showcase + Scaling Workbench, Chromium vs. Vanilla/React + SSR/hydration benchmarks |
| 09 | [Scaling Go/Wasm & JS Interop](docs/09-scaling-and-js-interop.md) | Honest Go/Wasm scale limits, multi-binary splitting, worker-owned datasets, Strict-CSP `web/interop` widgets |
| 10 | [End-to-End Full-Stack Tutorial](docs/10-end-to-end-tutorial.md) | Building TaskForge (`examples/11-fullstack-crud-app`): server, RPC, persistent store, HMAC cookie auth, tests, Docker deployment |
| 11 | [Coming from React or Solid](docs/11-coming-from-react-solid.md) | Side-by-side API & mental-model mapping tables and code comparisons against React 19 and SolidJS (also see [Migrating from GoWebComponents](docs/MIGRATING_FROM_GOWEBCOMPONENTS.md)) |
| 12 | [Security Threat Model](docs/12-security-threat-model.md) | Defense-in-depth matrix of what GoWebFrameWerks protects against and explicit out-of-scope operator responsibilities |
| 13 | [Performance & Scaling Playbook](docs/13-performance-and-scaling-playbook.md) | Operational rules: worker vs. UI data, Go heap budgets & `GOGC`, `router.LazyBinary`, `virtual.List`, binary size & SIMD |
| 14 | [Chrome DevTools, Replay & Debugging](docs/14-devtools-and-debugging.md) | `-tags fwdev` Performance tracks, in-page DevTools overlay & profiler, `window.devtoolsFormatters`, `__FW_DEVTOOLS__`, `fw symbolicate`, deterministic `replay/` & flight recorder |
| 15 | [Component Patterns](docs/15-component-patterns.md) | Signals vs. values, `rx.Store` & lenses, `h.Group`, controlled inputs, slots, owner cleanup |
| 16 | [Cookbook](docs/16-cookbook.md) | 11 task-shaped recipes: auth, optimistic lists, infinite scroll, uploads, offline drafts, JS widgets, multi-tab sync, undo/redo, shortcuts, DataGrid, `sim/` |
| 17 | [Deployment Guide](docs/17-deployment-guide.md) | Production builds, Nginx/Caddy/Cloudflare/Netlify/Vercel/GitHub Pages headers, COOP/COEP, lazy-binary splitting, Wasm memory |
| 18 | [Troubleshooting](docs/18-troubleshooting.md) | Symptom-indexed fixes for blank pages, MIME errors, blocked storage, common Go compiler errors, hydration, and `fw vet` codes |
| 19 | [Domain-First Apps](docs/19-domain-first-apps.md) | Structuring an application around its domain model |

### Verification, Formal Guarantees & Governance

- **v1.0 Scope & Compatibility:** [docs/v1-scope.md](docs/v1-scope.md) &middot; [COMPATIBILITY.md](COMPATIBILITY.md) &middot; [GOVERNANCE.md](GOVERNANCE.md) &middot; [CHANGELOG.md](CHANGELOG.md) &middot; [CONTRIBUTING.md](CONTRIBUTING.md) <!-- fw:history -->
- **Claims Ledger & XSS Safety Proof:** [docs/CLAIMS_LEDGER.md](docs/CLAIMS_LEDGER.md) &middot; [docs/XSS_SAFETY_PROOF.md](docs/XSS_SAFETY_PROOF.md)
- **Formal Reactivity Model & Agent Benchmark:** [formal/rxmodel/README.md](formal/rxmodel/README.md) &middot; [bench/agent-eval/README.md](bench/agent-eval/README.md)
- **Canonical Specification & Error Codes:** [spec.md](spec.md) &middot; [docs/error-codes.md](docs/error-codes.md) &middot; [llms.txt](llms.txt)
- **API Naming Scheme:** [docs/api-naming.md](docs/api-naming.md) (how to predict a name and its parameter order)
- **Engineering Notes & Audits:** [AGENTS.md](AGENTS.md) &middot; [notes/DEVLOG.md](notes/DEVLOG.md) &middot; [notes/DOGFOOD_LOG.md](notes/DOGFOOD_LOG.md) &middot; [notes/CRITICAL_PATH_AUDIT.md](notes/CRITICAL_PATH_AUDIT.md) &middot; [notes/ENGINEERING_NOTES.md](notes/ENGINEERING_NOTES.md) &middot; [notes/review-fixes.md](notes/review-fixes.md)
- **Benchmark Governance:** [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md)

---

## Live Showcase, Scaling Workbench & 15 Runnable Examples

Try all 15 live WebAssembly demos at **[https://monstercameron.github.io/GoWebFrameWerks/](https://monstercameron.github.io/GoWebFrameWerks/)**, run a whole restaurant (floor plan, ordering, kitchen display and billing, in English or Arabic) in the **[restaurant app](https://monstercameron.github.io/GoWebFrameWerks/restaurant/)**, or launch the standalone **[Scaling Workbench (`scale.wasm`)](https://monstercameron.github.io/GoWebFrameWerks/scale/)** demonstrating multi-binary area splitting, off-thread 100,000-row same-binary Web Worker queries (zero `COOP`/`COEP` required), virtualized list rendering, live Go Heap & Wasm Linear Memory telemetry, and Strict-CSP JS canvas widget interop. Inspect the source directly in this repository (run any of them with `go run ./examples/<dir>/server`, see [examples/README.md](examples/README.md)):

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
12. [12 — Classic Offline Notepad Journal](examples/12-notepad-journal/ui.go) — local-first IndexedDB + blocked-storage fallback, cross-tab `BroadcastChannel`, crash-safe draft recovery, `a11y.Menubar`/`Menu`/`Dialog`, `h.Shortcut`
13. [13 — Strict-CSP JS Widget Wrappers](examples/13-js-widget-wrappers/README.md) — `web/interop.Widget[P]` wrappers for third-party chart, editor and similar JS widgets
14. [14 — Islands, `ModeAuto` & Derived Lists](examples/14-islands-auto-derived/README.md) — 2,000-item catalogue with `rx.NewDerivedList`, `rx.Transition`, `h.Static` and `virtual.List`
15. [15 — Restaurant App](examples/15-restaurant/doc.go) — floor plan, ordering, kitchen display and billing in English or Arabic (also live at the restaurant link above)

---

## Real Chromium Benchmarks (Linux x86_64 CI, 5-Run Snapshot of `v1.9.0`) <!-- fw:history -->

Measured on the `v1.9.0` code commit (`87553e7`) by the "Bench vs React" GitHub Actions run `50597463587` on Linux x86_64 Playwright Chromium, against a **Vanilla JS (ES2022) reference ceiling** and **fair `React.memo` React 19.2.4** (`5` full runs, each with `5` warm-ups + `15` iterations, median reported; `4,795,353`-byte Wasm, SHA-256 `46230bf6563892fe...`). **23/23 bit-for-bit FNV-1a DOM checksum parity** and **0 sanity warnings**. Full 23-scenario data, spread metrics and governance live in [08 — Examples & Benchmarks](docs/08-examples-and-benchmarks.md) and [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md).

- **Overall (23 scenarios):** **`2.25x`** GeoMean vs. fair `React.memo` React 19.2.4 (**`21/23`** faster, **`14/23`** `>= 2x`) &middot; **`1.36x`** GeoMean vs. Vanilla JS ceiling
- **Updates & Keyed Mutations (16 scenarios):** **`3.09x`** GeoMean vs. React 19.2.4 (**`16/16`** faster than React 19.2.4, **`14/16`** `>= 2x`; `krause-swap-rows` **`12.71x`**)
- **Mount / First-Paint (7 scenarios, 5-run spread):** **`1.09x`** GeoMean vs. React 19.2.4 (faster in `5/7`, behind in `core-list-render` and `content-render`) &middot; **`1.48x`** GeoMean vs. Vanilla JS ceiling (5-run spread `1.435..1.524`, `IQR 0.034`, `relSpread 6.01%`)

### Mount / First-Paint Subset (7 Scenarios — Leading Honestly)

Per [Benchmark Governance](bench/vs-react/BENCHMARK_GOVERNANCE.md), bulk first-paint and initial creation are always reported first so incremental update wins never mask mount costs:

| Mount / First-Paint Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks (ms) | vs. React | vs. Vanilla |
| --- | ---: | ---: | ---: | ---: | ---: |
| `krause-create-1k` (8,002 nodes) | 30.0 | 36.5 | **35.3** | **1.03x** | 1.18x |
| `krause-replace-1k` (8,002 nodes) | 22.3 | 36.1 | **27.8** | **1.27x** | 1.25x |
| `core-list-render` (601 nodes) | 2.1 | 2.9 | 3.1 | 0.91x | 1.52x |
| `deep-render` (511 nodes) | 2.0 | 2.8 | **2.5** | **1.08x** | 1.30x |
| `content-render` (601 nodes) | 2.7 | 3.5 | 3.6 | 0.97x | 1.30x |
| `core-append` (901 nodes) | 1.0 | 1.9 | **1.7** | **1.19x** | 1.70x |
| `primitive-append` (751 nodes) | 0.5 | 1.5 | **1.2** | **1.25x** | 2.40x |

### Incremental Reactive Updates & Keyed Mutations (All 16 Scenarios)

On fine-grained state updates and keyed list mutations, GoWebFrameWerks avoids VDOM diffing and averages **`3.09x` faster than fair `React.memo` React 19.2.4** (`16/16` update scenarios faster). Vanilla JS rounds to `0.0` ms in some of these scenarios, so the ratio to Vanilla is not defined for them.

| Incremental Update Scenario | Vanilla JS (ms) | React 19.2.4 (ms) | GoWebFrameWerks (ms) | Speedup vs. React |
| --- | ---: | ---: | ---: | ---: |
| `krause-swap-rows` (1,000 rows) | 1.9 | 27.8 | **2.1** | **12.71x** |
| `deep-update` (deep tree) | 0.0 | 0.7 | **0.1** | **7.00x** |
| `enterprise-subtree-update` | 0.1 | 0.5 | **0.1** | **5.00x** |
| `deep-refresh` (no-op refresh) | 0.0 | 0.4 | **0.1** | **4.00x** |
| `core-filter` (200 -> 66) | 0.2 | 1.6 | **0.4** | **3.75x** |
| `krause-clear-1k` (1,000 rows) | 1.9 | 8.1 | **2.4** | **3.38x** |
| `primitive-remove` | 0.1 | 0.9 | **0.3** | **3.00x** |
| `content-update` | 0.8 | 2.7 | **1.0** | **2.90x** |
| `primitive-attribute-update` | 0.3 | 1.3 | **0.5** | **2.60x** |
| `core-update` (50/200 rows) | 0.5 | 1.4 | **0.6** | **2.50x** |
| `krause-remove-row` (1,000 rows) | 1.7 | 4.7 | **2.2** | **2.24x** |
| `primitive-text-update` | 0.9 | 2.2 | **1.0** | **2.20x** |
| `core-refresh` | 0.0 | 0.2 | **0.1** | **2.00x** |
| `core-stress-update` | 0.8 | 2.0 | **1.0** | **2.00x** |
| `krause-update-10th` (100 rows) | 8.5 | 14.3 | **8.5** | **1.68x** |
| `krause-select-row` (1,000 rows) | 8.0 | 13.7 | **8.3** | **1.66x** |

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

## Honest Limitations & Scope

GoWebFrameWerks ships under the [MIT License](LICENSE) with an explicit stability contract ([COMPATIBILITY.md](COMPATIBILITY.md), [SUPPORT.md](SUPPORT.md), [docs/API_DESIGN_POLICY.md](docs/API_DESIGN_POLICY.md)) and machine-checked [docs/CLAIMS_LEDGER.md](docs/CLAIMS_LEDGER.md):

- **v1.x API Stability Tiers:** All 11 Tier-1 Frozen Core packages (`rx`, `h`, `css`, `router`, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit` — frozen in `docs/api-v1-snapshot.json`) carry strict SemVer 2.0.0 backward-compatibility enforced by `scripts/ci apidiff`. Legacy `[]h.Item` `a11y` `*Attrs` methods and duplicate `rx` aliases carry `Deprecated:` comments pointing to their v1.1 single-item/canonical replacements. **`v1.6.0` is a one-time breaking exception:** it moved the whole surface to one naming scheme ([docs/api-naming.md](docs/api-naming.md)) and removed the old spellings; the snapshot was regenerated at that version and `fw update` migrates application code. <!-- fw:history -->
- **Standard-Go Wasm Binary Size:** Production Go Wasm apps are several MiB raw (the minimal `examples/01-counter/client` is `4.39 MiB` raw and `1.21 MiB` gzipped, the `site` bundle `16.61 MiB` raw and `3.81 MiB` gzipped), tracked on every release via `scripts/ci size-report` and per-route `fw size --route-budget`. Split large apps by area with `router.LazyBinary` and always serve precompressed `.br`/`.gz`.
- **Optional Experimental Go 1.27+ / SIMD APIs:** Default release builds stay Go 1.25.0 compatible with portable scalar paths; opt-in `GOEXPERIMENT=simd` / `fw build --simd` and `-tags fwexp` / `fw build --experimental` APIs are documented in [docs/EXPERIMENTAL_GO_APIS.md](docs/EXPERIMENTAL_GO_APIS.md) and verified in CI.
- **Security Policy & Threat Model:** See [SECURITY.md](SECURITY.md), [docs/12-security-threat-model.md](docs/12-security-threat-model.md), [docs/XSS_SAFETY_PROOF.md](docs/XSS_SAFETY_PROOF.md), and the 101-payload differential Chromium mXSS verifier (`bench/e2e/mxss-diff.mjs`).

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
