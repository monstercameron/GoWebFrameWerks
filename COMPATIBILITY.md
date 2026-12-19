# Compatibility & Stability Policy

GoWebFrameWerks follows **Semantic Versioning 2.0.0** (`https://semver.org/`) and Go module compatibility rules (`go.dev/doc/modules/version-numbers`). This policy governs API stability, deprecations, Go toolchain support, and browser compatibility starting with **`v1.0.0`**.

---

## 1. Package Stability Tiers

GoWebFrameWerks divides its packages and build-gated APIs into three explicit stability tiers (see [docs/v1-scope.md](./docs/v1-scope.md) for the full package inventory):

| Tier | Packages | Compatibility Promise in `v1.x` |
| --- | --- | --- |
| **Tier 1 — Frozen Core** | `rx`, `h`, `css`, `router` *(excluding `LazyBinary`)*, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`, `__fw_boot` v1 wire schema, canonical `FW-*` error codes | **Strictly backwards-compatible across all `v1.x` releases.** Exported symbols, function/method signatures, interface contracts, and observable normative behavior will not break before `v2.0.0` (`/v2`). |
| **Tier 2 — Standard Ecosystem (Provisional / Maturing)** | `auth`, `column`, `db`, `fwerr`, `fwlog`, `css/tw`, `parallel`, `rpc/grpcws`, `sim`, `web/*` (`cache`, `crypto`, `device`, `graphics`, `interop`, `intl`, `locks`, `media`, `observers`, `push`, `pwa`, `realtime`, `scheduler`, `storage`, `storage/idb`, `storage/idb/sync`, `vitals`, `workers`), `router.LazyBinary`, `anim`, `virtual`, `i18n`, `flags`, `devtools`, `replay`, `cmd/fw` | Shipped and tested in CI, but APIs may undergo documented adjustments in `v1.x` minor releases while maturing toward Tier 1 promotion. Breaking changes in Tier 2 are always announced in [CHANGELOG.md](./CHANGELOG.md) with migration notes. |
| **Tier 3 — Experimental (`-tags fwexp`)** | Opt-in Go 1.27+ / Go 1.28-ready APIs and `GOEXPERIMENT=simd` kernels (see [docs/EXPERIMENTAL_GO_APIS.md](./docs/EXPERIMENTAL_GO_APIS.md)) | Explicitly experimental and excluded from the frozen Tier-1 API snapshot. May change or be removed before promotion to Tier 2/Tier 1 or `v2.0.0`. |

#### Tier 2 Notable Footprint & Stability Notes (`fwerr`, `fwlog`)

- **`fwerr`** *(Tier 2)*: Zero-`fmt`/zero-`reflect` public error codes, structured `Error` type, and cross-package inspection/registration helpers (`CodeOf`, `Is`, `Register`, `Lookup`, `AllEntries`); breaking changes permitted only in minor releases with migration notes in [CHANGELOG.md](./CHANGELOG.md).
- **`fwlog`** *(Tier 2)*: Opt-in client `slog.Handler` with dynamic reactive levels and batched telemetry shipping, contributing **0 bytes** in Wasm builds that do not import it; breaking changes permitted only in minor releases with migration notes in [CHANGELOG.md](./CHANGELOG.md).
- **`column`** *(Tier 2)*: Zero-`fmt`/zero-`reflect` columnar (Struct-of-Arrays) reactive table using flat contiguous pointer-free slices (`[]int64`, `[]float64`, bit-packed `[]uint64`, and dictionary-interned `[]uint32`) so 100k-1M+ rows incur zero per-row Go GC pointer scanning.

### Tier 3 / Experimental (`-tags fwexp`)

APIs gated behind the `-tags fwexp` build tag (and matching `GOEXPERIMENT` flags where required, such as `GOEXPERIMENT=simd` or `GOEXPERIMENT=runtimesecret`) are documented in [docs/EXPERIMENTAL_GO_APIS.md](./docs/EXPERIMENTAL_GO_APIS.md). These APIs:

- Are **explicitly experimental (Tier 3)** and **excluded from the frozen Tier-1 API snapshot** (`docs/api-v1-snapshot.json`).
- Carry `go1.27` / `goexperiment.*` constraints so default builds on Go `1.25+` remain unaffected and compile cleanly.
- May change signature, behavior, or build gating in any release before promotion to Tier 2 / Tier 1 or `v2.0.0`.

### Automated Enforcement (`scripts/ci apidiff`)

All 11 Tier-1 core packages (`rx`, `h`, `css`, `router`, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`) are mechanically enforced in CI using `go run ./scripts/ci apidiff` ([scripts/ci/v1_gates.go](./scripts/ci/v1_gates.go)). Any accidental removal or incompatible signature modification to a frozen exported symbol fails the build immediately, and `--enforce-semver-patch` rejects additive exported API changes in patch releases (`v1.y.z`, `z > 0`). `-tags fwexp` APIs are excluded from `docs/api-v1-snapshot.json` and verified separately by the `experimental-go-apis` CI job.

---

## 2. `v1.0.x` / `v1.1.x` Stabilization Phase & SemVer Policy

GoWebFrameWerks is in its **`v1.0.x` / `v1.1.x` stabilization phase**:

- **Additive-only evolution in `v1.x`:** Minor releases (`v1.1.0`, `v1.2.0`, ...) only add backwards-compatible APIs, options, diagnostics, and Tier-2 graduations.
- **Zero breaking removals in `v1.x`:** No Tier-1 exported symbol, signature, or documented contract is removed during `v1.x`. Any symbol scheduled for future removal is marked `// Deprecated:` with a `v2.0.0` removal timeline and continues working throughout `v1.x`.

1. **Patch releases (`v1.y.(z+1)`):** Bug fixes, security hardening, performance improvements, and documentation updates only. Zero breaking changes; zero new exported APIs.
2. **Minor releases (`v1.(y+1).0`):** Backwards-compatible new APIs, options, packages, Tier-2 promotions, and optional performance optimizations.
3. **Major releases (`v2.0.0+`):** Required for any breaking change to Tier-1 Frozen Core APIs, `__fw_boot` v1 wire format, or canonical `FW-*` error codes, published under a new Go major module path suffix (`github.com/monstercameron/GoWebFrameWerks/v2`).
4. **Deprecation Window:** Before any Tier-1 symbol is removed in `v2.0.0` (or before a Tier-2 symbol is removed once stabilized), it MUST:
   - Carry a standard GoDoc `// Deprecated: ...` notice pointing to its canonical replacement,
   - Remain functional for **at least one full minor release cycle** (`>= 1` minor version) after deprecation is announced in [CHANGELOG.md](./CHANGELOG.md), and
   - Never be silently removed in a patch release.
5. **Security Exception:** If an exported behavior creates an exploitable security vulnerability (such as an XSS, CSRF, or open-redirect bypass), GoWebFrameWerks reserves the right to tighten validation in a patch release and disclose the change prominently in [CHANGELOG.md](./CHANGELOG.md) and [SECURITY.md](./SECURITY.md).

### `v1.6.0` Naming Exception

`v1.6.0` renamed and re-shaped about 270 Tier-1 symbols and removed the old spellings without a deprecation window, on the unchanged module path. It is a one-time, deliberate exception to the two rules above ("zero breaking removals in `v1.x`" and the deprecation window), taken by the maintainer to give the surface one naming scheme ([docs/api-naming.md](docs/api-naming.md)) before more code depends on the old names. The frozen snapshot `docs/api-v1-snapshot.json` was regenerated at `v1.6.0`; from that version on the additive-only policy applies again and `apidiff` enforces it against the new baseline. `fw update` migrates application code.

### `v1.3` Additive Policy Note (`REL-4`)

`v1.3.0` added backwards-compatible convenience helpers directly into existing Tier-1 packages (`rx`, `h`, `app`, `a11y`, `rpc`, `css`) as well as Tier-2 `virtual`. Starting with **`v1.4+`**, GoWebFrameWerks commits to placing **new features in Tier-2 packages or behind `-tags fwexp` (Tier 3) for at least one full minor release cycle** before any promotion into Tier 1 (aligned with PR review policy `ECO-7` in [GOVERNANCE.md](./GOVERNANCE.md)).

---

## 3. Go Toolchain Support Floor & Go 1.25 Target Decision (`API-9`)

- **Minimum Version for `v1.x`:** **Go `1.25.0`** (declared in [go.mod](./go.mod)).
- **Explicit Go 1.25 Minimum Target Decision (`API-9`):** All `v1.x` releases explicitly target **Go `1.25` minimum** so applications remain compatible with current production Go toolchains without requiring future Go `1.27+` language proposals (such as generic methods on types). Consequently, generic derivations, lenses, and projections remain package-level free functions throughout `v1.x` (e.g., `rx.NewMemo`, `rx.Field`, `rx.KeyedField`, `rx.ComposeLens`, `parallel.Map`, `router.Loaded`), and any API ergonomics depending on generic methods are explicitly deferred to **`v2.0.0`** (`/v2`).
- **Rolling Support Policy:** GoWebFrameWerks supports the **two most recent major Go releases** (matching the upstream Go release policy) while keeping the root `go.mod` floor at `go 1.25.0` until a feature or upstream security policy requires bumping it in a minor release.
- **Optional Toolchain Features:**
  - Go `1.26+` / `1.27+` `pprof.Lookup("goroutineleak")` is activated automatically in `testkit` when present.
  - Go `1.27+` `GOEXPERIMENT=simd` (`simd/archsimd` / Wasm SIMD128) is an **experimental opt-in** (`fw build --simd`); default release builds use verified pure-Go scalar paths on Go `1.25+`.
- **WebAssembly Target:** Standard Go `GOOS=js GOARCH=wasm` is the sole Tier-1 CI-verified Wasm compiler in `v1.x`. TinyGo remains a planned post-1.0 target ([spec.md §14](./spec.md)).
- **API Design & Evolution Policy:** See [docs/API_DESIGN_POLICY.md](./docs/API_DESIGN_POLICY.md) for the normative `v1.x`/`v2` rules on functional options vs. config structs (`API-5`), panic-vs-error semantics and `-tags fwdev` control-flow parity (`API-6`), `Resource.Value` vs. `Action.Value` alignment (`API-4`), `New`/`NewEqual` constructor pairing (`API-7`), canonical vs. deprecated aliases (`API-3`), and the Core vs. Advanced surface matrix (`API-8`).

---

## 4. Browser Support Matrix

GoWebFrameWerks targets modern evergreen browsers supporting WebAssembly (`WebAssembly.instantiateStreaming`), CSS Cascade Layers (`@layer`), `AbortController`, and Strict CSP (`'wasm-unsafe-eval'`):

| Browser Engine | Supported Versions | CI Verification |
| --- | --- | --- |
| **Chromium** (Chrome, Edge, Brave, Opera) | Current stable and previous 2 major releases (`N`, `N-1`, `N-2`) | Automated Playwright Chromium E2E (`12/12` checks including WCAG 2.1 A/AA audit) + 23-scenario benchmark in [.github/workflows/ci.yml](./.github/workflows/ci.yml) |
| **Gecko** (Firefox) | Current stable and previous 2 major releases (`N`, `N-1`, `N-2`) | Automated Playwright Firefox E2E (`12/12` checks including WCAG 2.1 A/AA audit) + weekly cross-browser benchmark |
| **WebKit** (Safari macOS & iOS) | Current stable and previous 2 major releases (`N`, `N-1`, `N-2`) | Automated Playwright WebKit E2E (`12/12` checks including WCAG 2.1 A/AA audit) + weekly cross-browser benchmark |

### Optional Feature Degradation
- **`SharedArrayBuffer` (`parallel.SharedRing`):** Requires cross-origin isolation (`app.WithCrossOriginIsolation()`); when unavailable, returns `FW-PARALLEL-COI-REQUIRED` cleanly while standard `parallel.Pool` + Transferable `parallel.Bytes` continues to work on plain static hosting.
- **View Transitions (`router.WithViewTransition()`):** Gracefully falls back to immediate synchronous DOM commit when `document.startViewTransition` is unavailable or `prefers-reduced-motion: reduce` is active.
- **Strict-CSP Command Bridge (`window.__FW_DOM__`):** Falls back transparently to pure `syscall/js` DOM calls when absent or when Trusted Types blocks `template.innerHTML`.
