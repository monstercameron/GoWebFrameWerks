# Compatibility & Stability Policy

GoWebFrameWerks follows **Semantic Versioning 2.0.0** (`https://semver.org/`) and Go module compatibility rules (`go.dev/doc/modules/version-numbers`). This policy governs API stability, deprecations, Go toolchain support, and browser compatibility starting with **`v1.0.0`**.

---

## 1. Package Stability Tiers

GoWebFrameWerks divides its packages into two explicit stability tiers (see [docs/v1-scope.md](./docs/v1-scope.md) for the full package inventory):

| Tier | Packages | Compatibility Promise in `v1.x` |
| --- | --- | --- |
| **Tier 1 — Frozen Core** | `rx`, `h`, `css`, `router` *(excluding `LazyBinary`)*, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`, `__fw_boot` v1 wire schema, canonical `FW-*` error codes | **Strictly backwards-compatible across all `v1.x` releases.** Exported symbols, function/method signatures, interface contracts, and observable normative behavior will not break before `v2.0.0` (`/v2`). |
| **Tier 2 — Provisional / Experimental** | `css/tw`, `parallel`, `rpc/grpcws`, `web/*`, `router.LazyBinary`, `anim`, `virtual`, `i18n`, `flags`, `devtools`, `replay`, `cmd/fw` | Shipped and tested in CI, but APIs may undergo documented adjustments in `v1.x` minor releases while maturing toward Tier 1 promotion. Breaking changes in Tier 2 are always announced in [CHANGELOG.md](./CHANGELOG.md) with migration notes. |

### Automated Enforcement (`scripts/ci apidiff`)

Tier-1 core API stability (`rx`, `h`, `css`, `router`, `app`) is mechanically enforced in CI using `go run ./scripts/ci apidiff` ([scripts/ci/v1_gates.go](./scripts/ci/v1_gates.go)). Any accidental removal or incompatible signature modification to a frozen exported symbol fails the build immediately.

---

## 2. SemVer & Deprecation Policy

1. **Patch releases (`v1.y.(z+1)`):** Bug fixes, security hardening, performance improvements, and documentation updates only. Zero breaking changes; zero new exported APIs.
2. **Minor releases (`v1.(y+1).0`):** Backwards-compatible new APIs, options, packages, Tier-2 promotions, and optional performance optimizations.
3. **Major releases (`v2.0.0+`):** Required for any breaking change to Tier-1 Frozen Core APIs, `__fw_boot` v1 wire format, or canonical `FW-*` error codes, published under a new Go major module path suffix (`github.com/monstercameron/GoWebFrameWerks/v2`).
4. **Deprecation Window:** Before any Tier-1 symbol is removed in `v2.0.0` (or before a Tier-2 symbol is removed once stabilized), it MUST:
   - Carry a standard GoDoc `// Deprecated: ...` notice pointing to its canonical replacement,
   - Remain functional for **at least one full minor release cycle** (`>= 1` minor version) after deprecation is announced in [CHANGELOG.md](./CHANGELOG.md), and
   - Never be silently removed in a patch release.
5. **Security Exception:** If an exported behavior creates an exploitable security vulnerability (such as an XSS, CSRF, or open-redirect bypass), GoWebFrameWerks reserves the right to tighten validation in a patch release and disclose the change prominently in [CHANGELOG.md](./CHANGELOG.md) and [SECURITY.md](./SECURITY.md).

---

## 3. Go Toolchain Support Floor

- **Minimum Version for `v1.0.0`:** **Go `1.25.0`** (declared in [go.mod](./go.mod)).
- **Rolling Support Policy:** GoWebFrameWerks supports the **two most recent major Go releases** (matching the upstream Go release policy) while keeping the root `go.mod` floor at `go 1.25.0` until a feature or upstream security policy requires bumping it in a minor release.
- **Optional Toolchain Features:**
  - Go `1.26+` / `1.27+` `pprof.Lookup("goroutineleak")` is activated automatically in `testkit` when present.
  - Go `1.27+` `GOEXPERIMENT=simd` (`simd/archsimd`) is opt-in (`fw build --simd`) with zero-dependency pure-Go scalar fallbacks on Go `1.25+`.
- **WebAssembly Target:** Standard Go `GOOS=js GOARCH=wasm` is the sole Tier-1 CI-verified Wasm compiler in `v1.0.0`. TinyGo remains a planned post-1.0 target ([spec.md §14](./spec.md)).

---

## 4. Browser Support Matrix

GoWebFrameWerks targets modern evergreen browsers supporting WebAssembly (`WebAssembly.instantiateStreaming`), CSS Cascade Layers (`@layer`), `AbortController`, and Strict CSP (`'wasm-unsafe-eval'`):

| Browser Engine | Supported Versions | CI Verification |
| --- | --- | --- |
| **Chromium** (Chrome, Edge, Brave, Opera) | Current stable and previous 2 major releases (`N`, `N-1`, `N-2`) | Automated Playwright Chromium E2E (`11/11` checks) + 23-scenario benchmark in [.github/workflows/ci.yml](./.github/workflows/ci.yml) |
| **Gecko** (Firefox) | Current stable and previous 2 major releases (`N`, `N-1`, `N-2`) | Automated Playwright Firefox E2E (`11/11` checks) in [.github/workflows/ci.yml](./.github/workflows/ci.yml) |
| **WebKit** (Safari macOS & iOS) | Current stable and previous 2 major releases (`N`, `N-1`, `N-2`) | Automated Playwright WebKit E2E (`11/11` checks) in [.github/workflows/ci.yml](./.github/workflows/ci.yml) |

### Optional Feature Degradation
- **`SharedArrayBuffer` (`parallel.SharedRing`):** Requires cross-origin isolation (`app.WithCrossOriginIsolation()`); when unavailable, returns `FW-PARALLEL-COI-REQUIRED` cleanly while standard `parallel.Pool` + Transferable `parallel.Bytes` continues to work on plain static hosting.
- **View Transitions (`router.WithViewTransition()`):** Gracefully falls back to immediate synchronous DOM commit when `document.startViewTransition` is unavailable or `prefers-reduced-motion: reduce` is active.
- **Strict-CSP Command Bridge (`window.__FW_DOM__`):** Falls back transparently to pure `syscall/js` DOM calls when absent or when Trusted Types blocks `template.innerHTML`.
