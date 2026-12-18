# Changelog

All notable changes to **GoWebFrameWerks** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project strictly adheres to [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html). Detailed chronological engineering logs live in [notes/DEVLOG.md](./notes/DEVLOG.md).

---

## [1.1.0] - 2026-12-18

### Performance
- **General-Purpose Runtime & DOM Mount Optimizations (`rx`, `app`):** Added bounded `compNode` free-list recycling (`compSlabSize = 256`), O(1) monotonic FIFO fast-path in `compHeap`, fast-pathed `OwnerFromContext`, pointer-first struct packing to shrink GC scan prefixes, non-generic `notifySingleSub`, zero-alloc `(*keyedRowIndex)` snapshots, double-buffered reusable `domBridge` byte buffers, batched multi-row removals, and pure-filter LIS skipping.
- **Official Linux x86_64 `-tags production` Benchmark (`ec38bc7`, 23/23 DOM parity, 0 sanity warnings):**
  - **Overall vs. fair `React.memo` React 19.2.4:** **`2.31x`** GeoMean (`20/23` faster-or-tied, `13/23 >= 2x`), **`1.41x`** overall vs. Vanilla JS ceiling.
  - **Updates & Keyed Mutations (16 scenarios):** **`3.43x`** GeoMean vs. React 19.2.4 (`16/16` faster; `krause-swap-rows` `14.28x`, `deep-update` `9.00x`, `enterprise-subtree-update` `8.00x`, `core-filter` `4.20x`, `krause-clear-1k` `3.35x`).
  - **Mount / First-Paint Subset (7 scenarios):** Improved from `3.999x` Vanilla (`0.464x` vs. React) in `v1.0.0` to **`1.66x` Vanilla (`0.99x` vs. React)** — slashing **59%** of mount overhead (`krause-create-1k` `53.4 ms` vs. `39.7 ms` Vanilla / `47.0 ms` React; `krause-replace-1k` `45.9 ms` vs. `47.5 ms` React).

### Added
- **Safe Guarded Global Access (`web/interop`):** Added `interop.SafeGet` / `SafeSet` via `Reflect.get` through `Call` so throwing `window.indexedDB` / `window.localStorage` / `window.sessionStorage` / `navigator.storage` getters in sandboxed iframes or strict privacy modes degrade gracefully instead of crashing the Go Wasm runtime.
- **Structured Reactivity & Ergonomics (`rx`, `h`):** Added `rx.Store[T]` with per-field lenses (`rx.Field`, `rx.KeyedField`, `FieldScoped`), `h.BindValueTo`/`BindCheckedTo`/`BindSelectTo`, `rx.AfterCommit`, owner-scoped timers (`After`/`Every`/`Debounce`/`Throttle`), `rx.AutoSave`, `rx.History[T]` undo/redo stacks, `rx.Map`, `rx.Not`/`And`/`Or`/`Previous`, `h.Group`/`h.Items`, `h.OnDocument`/`h.OnWindow`, and platform-aware `h.Shortcut("Mod+...")`.
- **Headless WAI-ARIA Widgets (`a11y`):** Added `Menubar`, `Listbox`, `Toolbar`, `Accordion`, `ToastManager`, `ContextMenu`, keyboard-accessible `SortableList`, `DatePicker`, `DialogOptions.InitialFocus`, `MenuItem.DisabledFn`/`CheckedFn`, built-in focus management & Escape focus return on `Menu`, and single-`h.Item` composition methods across all widgets (marking legacy `[]h.Item` `*Attrs` methods `Deprecated:` for v2).
- **CSS & Tailwind Utilities (`css`, `css/tw`):** Added `css.Background`, `css.FontFamily`, `css.Tokens`, `[hidden]{display:none!important}` in `css.Reset()`, arbitrary `[...]` values, `aria-*` variants, and `bg-gradient-to-*` / `from-*` / `via-*` / `to-*` gradient utilities in `css/tw`, plus direct `css.Rule` composition as `h.Item` and per-element `css.When` cascade ordering.
- **Routing, SSR & Islands (`router`, `app`):** Added `router.TypedRoute[P]`, `QueryInt`/`QueryFloat`/`QueryBool`/`QueryEnum`, `PrefetchOnIntent`, `GuardAutoSave`/`GuardDirty`, `LayoutWithError`, default 404 + coded dev warning, Pre-Boot Input Event Replay, `app.Island` partial hydration (`load`/`visible`/`idle`/`interaction`), `app.RouteCache` (tags + SWR), `app.MicroCache`, `app.ConcurrencyGate`, `app.NewGzipMiddleware`, `app.HTTPRateLimiter`, `app.CSPReportHandler`, `app.OnBeforeUnload` registry, and 0-alloc production `SetHydrationFallbackObserver`.
- **Zero-Dep Auth, Passkeys, RPC Resilience & Sync (`auth`, `rpc`, `web/realtime`, `web/storage`, `web/storage/idb`):** Added `auth/` (HMAC-SHA256 `HttpOnly`/`Secure` cookie sessions, `SessionState`, `RequireAuth`, `AccountLockout`, and WebAuthn/Passkey `CreatePasskey`/`GetPasskey`/`ChallengeStore`), RPC rate limiting (429 + `Retry-After`), concurrency load shedding (503), circuit breaker & retry budget, W3C `traceparent`, Prometheus metrics, request batching, server cache, deadline propagation, optimistic rollback (`rpc.UseOptimistic`), tagged invalidation (`WithTags`/`InvalidateTag`), `PagedQuery`, bounded SSE streams, typed `RegisterUpload`, `SyncStreamList`, `idb.Collection`, `RecordCodec`/`idbjson`, `idb.KeyRange`/`TxGetRange`/`VersionedCodec`, `storage.Draft`, `storage.Estimate`/`Persist`, `web/storage/idb/sync.Collection` (`HLC`, `FieldMerge`, persistent `MetaStore` outbox/cursor), `realtime.TypedChannel`/`LeaderElection`/`Presence`/`TabBus`, `web/crypto` AES-GCM/ECDSA/PBKDF2/HKDF, and `web/device` File System Access pickers with fallbacks.
- **Companion Packages (`validate`, `i18n`, `head`, `flags`, `anim`, `virtual`, `db`, `sim`):** Added `validate` `Pattern`/`URL`/`OneOf`/`EqualsField`/`AsyncValidator`/`FieldArray`, `i18n` ICU `select` + nested plurals + `LazyCatalog`, `head` `Preload`/`Alternate`/`Robots`, `flags` remote `Source` + `ExposureEvent`, `anim` `DragSpring` + `ScrollTimeline`, `virtual.Grid` + headless `virtual.DataGrid`, typed SQL-to-DOM `db/`, deterministic UI simulation testing `sim/` with delta-debugging shrinking, privacy-redacted `replay.FlightRecorder`, and `testkit.MultiTab` + `testkit.BlockStorage`.
- **CLI, DevTools, Security & Governance (`cmd/fw`, `devtools`, `editors/vscode`, `scripts/ci`, `docs`):** Added state-preserving hot reload, `-tags fwdev` in-page DevTools overlay/profiler & heap monitor (0 prod bytes), `fw vet` A11Y/TW/blocking-handler/nil-track analyzers, AST migration `fix` codemod and `workbench` preview server subcommands, per-route `fw size` budgets, `fw new --template=local-first`, `fw_verify_headless` MCP tool, VS Code extension (`editors/vscode/`), 11-package Tier-1 `apidiff` (1,586 symbols), `verify-bench-commit` + CycloneDX SBOM + SLSA build provenance in `release.yml`, 101-payload differential Chromium mXSS verifier (`bench/e2e/mxss-diff.mjs`), `visual-diff.mjs`, `soak.mjs`, `scripts/mutate`, `bench/agent-eval`, `bench/ssr-load`, `bench/hydration`, `bench/worker-bench`, `formal/rxmodel/RxInbox.tla`, `examples/12-notepad-journal` (live Demo 11 on GitHub Pages), `SUPPORT.md`, `docs/API_DESIGN_POLICY.md`, `docs/COMPONENTS.md`, and guides `15`–`18`.

### Fixed
- Resolved all verified findings from 6 independent adversarial code reviews across `rx`, `app`, `h`, `css`, `router`, `a11y`, `web/storage`, `web/storage/idb`, `web/storage/idb/sync`, `web/cache`, `replay`, `sim`, `testkit`, `cmd/fw`, and `examples/12-notepad-journal`, plus a real self-closing non-void tag idempotency bug in `sanitize/sanitize.go` discovered by the differential Chromium mXSS harness.

---

## [1.0.0] - 2026-12-18

### Added
- **Frozen Tier-1 Core & Formal Compatibility Contract:** Froze exported Tier-1 APIs (`rx`, `h`, `css`, `router`, `app`, plus core support packages `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`) backed by automated AST signature diffing (`scripts/ci apidiff`), [docs/v1-scope.md](./docs/v1-scope.md), and [COMPATIBILITY.md](./COMPATIBILITY.md).
- **Formal Reactivity Verification (`formal/rxmodel/`):** Added complete TLA+ specification (`RxScheduler.tla` / `RxScheduler.cfg`), pure-Go reference interpreter, and 298k+ execution differential fuzzer (`FuzzRxAgainstFormalModel`) verifying glitch-freedom, topological flush order, early cutoff, and LIFO disposal against `rx`.
- **XSS Safety Proof & Multi-Sink Fuzzing (`docs/XSS_SAFETY_PROOF.md`, `app/xss_sink_fuzz_test.go`):** Published formal XSS-by-construction sink matrix backed by `TestXSSSinksClosedByConstruction` and `FuzzAllXSSSinks` (235k+ multi-sink fuzz executions).
- **Machine-Checked Claims Ledger (`docs/CLAIMS_LEDGER.md`, `scripts/ci claims-check`):** Automated verification linking every published architectural, quality, and benchmark claim to live repository files and `Test*`/`Benchmark*`/`Fuzz*` symbols.
- **Headless ARIA Widgets (`a11y`):** Added keyboard-accessible, ARIA-compliant headless `Dialog`, `Menu`, `Combobox`, `Tabs`, and `Tooltip` primitives.
- **46 Typed DOM Event Helpers (`h`):** Expanded typed event builders with mouse, pointer, wheel, touch, drag-and-drop, clipboard, form, scroll, transition, and animation helpers plus complete portable `Event` snapshot accessors.
- **Tailwind-Compatible Utility Layer (`css/tw`):** Added zero-dependency utility parser and typed rule catalog compiling onto GoWebFrameWerks's 7-layer `@layer` cascade.
- **Strict-CSP Third-Party JS Interop (`web/interop`):** Added policy-validated script loader and typed `Widget` mount/update/unmount lifecycle bridge.
- **Multi-Binary Route Splitting (`router.LazyBinary`):** Added URL-validated lazy binary navigation, SSR preload hints, and cross-binary state handoff store.
- **Deterministic Session Replay (`replay/`):** Added `.fwreplay.json` session recording, deterministic cross-run replay, and valid formatted Go regression test generation.
- **Open LLM Writability Benchmark (`bench/agent-bench/`):** Added 10-task benchmark suite and deterministic Go grader (10/10 reference verification with 0 CSP violations and 0 leaks).
- **Real Hydration, Keystroke & Native SSR Benchmarks (`bench/hydration/`, `app/ssr_bench_test.go`):** Measured real-Chromium `oninput` keystroke latency (`0.300 ms` p50 / `1.200 ms` p95), 100/1,000-row hydration timings with DOM identity preservation, and native SSR throughput (`94.0 MB/s` 100-row SSR, `644.3 MB/s` `EscapeBootJSON`).
- **Cross-Browser E2E CI & v1 Quality Gates:** Wired Chromium, Firefox, and WebKit 11/11 Playwright E2E matrix in [.github/workflows/ci.yml](./.github/workflows/ci.yml), 5,000-iteration randomized leak soak (`scripts/ci soak`), AST mutation testing (`scripts/ci mutate`, 92.9% kill score on `sanitize/`), and mount regression gate (`scripts/ci bench-gate`).
- **Repository Governance:** Added [CONTRIBUTING.md](./CONTRIBUTING.md), [CODE_OF_CONDUCT.md](./CODE_OF_CONDUCT.md), [.github/CODEOWNERS](./.github/CODEOWNERS), and GitHub issue/PR templates (including `.fwreplay.json` replay bug attachments).

### Changed
- **Specification Reconciliation ([spec.md](./spec.md)):** Upgraded `spec.md` to `v1.0.0` with a normative Feature Status & Conformance Matrix, real measured hydration/keystroke/SSR baselines, and an explicit Post-1.0 Roadmap (§14) separating unbuilt future extensions (`ext/sqlite`, `ext/desktop`, `ext/otel`, VS Code/DevTools extensions, partial islands, TinyGo CI) from shipped `v1.0.0` guarantees.
- **Documentation Reorganization:** Consolidated user guides into [docs/](./docs/README.md) and engineering/audit logs into [notes/](./notes/DEVLOG.md).

---

## [0.2.2] - 2026-12-18

### Changed
- **V8 Flamegraph Bulk-Mount Recovery (`app`, `rx`, `h`):** Eliminated five hot-path mount regressions (inline close-tag writes, direct `rx.WatchSync`, leaner `domBridge` closures, `< 16`-byte scalar escape fast paths, and `h.BindAttr("class")` / `h.Aria` fast paths), cutting `krause-replace-1k` by `-32.7%` (`174.1 -> 117.2 ms`), `krause-create-1k` by `-18.6%` (`159.5 -> 129.8 ms`), and `core-list-render` by `-51.5%` (`22.7 -> 11.0 ms`).
- **Single-Implementation Pure-Go `sanitize/`:** Removed `internal/simdfast` from `sanitize/` so security-critical URL/HTML sanitization stays pure Go with zero `unsafe`.
- **Honest Wasm GC Telemetry (`scale-demo/`):** Replaced misleading STW `0.00 ms` GC pauses with live `Max Frame (ms)`, `Drops (>20ms)`, `GC CPU %`, and `Last GC Wall (ms)` around GC cycles.
- **CI SIMD Verification (`scripts/ci simd-test`):** Added automated `GOEXPERIMENT=simd` host differential tests, 3-arch cross-builds (`linux/amd64`, `linux/arm64`, `js/wasm`), Node Wasm `simd128` execution, and `fw build --simd` support.

### Fixed
- Dynamic worker row count (`max(1, pool.WorkerCount())`) in Demo 10, responsive 2-line header layout in [site/static/scale/chart_widget.js](./site/static/scale/chart_widget.js), and all three `llms.txt` signature gaps (`h.For`, server-only `rpc.WithMiddleware` + `rx.Resource.Get`, `h.BindText(i18n.BindT(...))`).

---

## [0.2.1] - 2026-12-18

### Changed
- Refreshed full single-session 23-scenario Playwright Chromium benchmark suite (`23/23` bit-for-bit DOM parity) and native ARM64 NEON `internal/simdfast` microbenchmarks (`FindCSSUnsafeByte` 24.27x, `CountMatchingUint8` 14.18x, `FindURLSpecialByte` 12.15x, `FindHTMLEscapeText` 11.78x).
- Synchronized benchmark dashboards and rebuilt GitHub Pages `site/` (`app.wasm`) and `scale-demo/` (`scale.wasm`) artifacts.

---

## [0.2.0] - 2026-12-18

### Added
- **Chrome DevTools Integration (`devtools`, `-tags fwdev`, 0 bytes in default/prod):** Performance panel custom `GoWebFrameWerks` tracks, Go GC markers, `window.devtoolsFormatters`, and `window.__FW_DEVTOOLS__` console inspection API.
- **Same-Binary Static-Host Web Workers & Scaling Workbench (`scale-demo/`):** Compiled `.wasm` once via `WebAssembly.compileStreaming` and spawned real same-binary Web Workers without requiring `COOP`/`COEP` (required only for `SharedRing`).
- **Opt-In Hardware SIMD (`internal/simdfast`):** Added `simd/archsimd` kernels for ARM64 NEON, Wasm `simd128`, and AMD64 AVX2 with Go 1.25+ scalar fallbacks.
- **Scaling & JS Interop Guide:** Added [docs/09-scaling-and-js-interop.md](./docs/09-scaling-and-js-interop.md) documenting Go/Wasm scale limits, multi-binary splitting, and pointer-free worker buffers.

### Changed
- **Canonical Single-Name API Convergence:** Consolidated duplicate aliases across `rx` (`New`, `Untracked()`, `WatchSync` vs `Effect`, `KeyedList.All`/`GetKey`/`SetAll`), `h` (`T`, `Click`, `Submit`, `On`), `router` (`From(ctx)`), `rpc` (`WithMiddleware`, `ActionDef.Bind`), and `app` (`Mount`, `WithRouter`, `WithOnMount`); moved internal plumbing into `internal/rxinternal`.
- Added `FW-VET-EFFECT-SSR` and `FW-PARALLEL-FALLBACK` diagnostics and enforced SemVer-per-commit discipline in [AGENTS.md](./AGENTS.md).

### Fixed
- Fixed permanent `MutationObserver({ subtree: true })` retention on CSR pages (`app/hydrate_wasm.go`) and `compSlab` pointer retention in `rx/signal.go`.

---

## [0.1.0] - 2026-12-17

### Added
- **Initial Full-Stack Pure-Go Framework:** Zero-external-dependency root module (`go 1.25.0`), `rx` 2-phase push–pull reactivity engine (`Signal`, `Memo`, `Effect`, `WatchSync`, `KeyedList`, `Selector`, `Resource`, `Action`, `Owner`), `h` sealed typed HTML/SVG builders & control flow, `css` 7-layer `@layer` engine, `router` Go 1.22+ `ServeMux`-aligned router, `rpc` zero-codegen RPC + `rpc/grpcws` multiplexed gRPC over WebSockets, `parallel` multi-core worker pool, `app` SSR/Streaming SSR/O(N) hydration/HTTP2+3 server/Strict-CSP fast DOM runtime, 11 `web/*` browser packages, `anim`, `virtual`, `i18n`, `flags`, `head`, `a11y`, `validate`, `sanitize`, `testkit`, and `tools/gowasmexec`.
- **Standalone CLI & MCP Server (`cmd/fw`):** Added `fw new`, `dev` (3-step hot swap), `mcp` (loopback-hardened CRUD + write leases), `build`, `release`, `export`, `test`, `vet`, `size`, `buildreport`, `reprobuild`, `doctor`, `import`, `doclint`, `check`, and `symbolicate`.
- **10 Graduated Interactive Examples, Live Showcase & CI Suite:** Added `examples/01-counter` through `examples/10-parallel-workers`, Chromium E2E security/hydration/worker harness (`bench/e2e`), SolidJS/React conformance suites (`testkit/conformance`), 23-scenario Chromium benchmark vs. Vanilla JS and React 19.2.4 (`bench/vs-react`), and GitHub Actions CI/security/fuzz workflows.
