# Changelog

All notable changes to **GoWebFrameWerks** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project strictly adheres to [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html). Detailed chronological engineering logs live in [notes/DEVLOG.md](./notes/DEVLOG.md).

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
