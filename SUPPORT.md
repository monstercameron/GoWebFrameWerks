# Support Policy

This document describes the supported Go toolchains, browsers, release lifecycle, and help channels for **GoWebFrameWerks**.

---

## 1. Supported Versions & Stabilization Policy

GoWebFrameWerks follows Semantic Versioning 2.0.0 (see [COMPATIBILITY.md](COMPATIBILITY.md) for full Tier-1 and Tier-2 guarantees):

| Release Line | Status | Support & Fixes |
| --- | --- | --- |
| **`v1.1.x`** | Current (`v1.x` stabilization) | Active bug fixes, security patches, documentation updates, and backwards-compatible additive features. |
| **`v1.0.x`** | Maintenance | Critical security fixes and upgrade path to `v1.1.x`. |
| **`< v1.0.0`** | End-of-life | Pre-1.0 development snapshots; upgrade to `v1.1.x`. |

During the `v1.x` stabilization phase, Tier-1 core packages (`rx`, `h`, `css`, `router` excluding `LazyBinary`, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`) receive **zero breaking removals**. Any symbol slated for future `v2.0.0` removal is marked `// Deprecated:` and remains functional throughout `v1.x`.

---

## 2. Supported Go Toolchains

- **Minimum `go.mod` floor:** **Go `1.25.0`** ([go.mod](go.mod)).
- **Rolling support window:** GoWebFrameWerks supports the **two most recent major Go releases** (currently Go `1.25` and Go `1.26+`, matching upstream Go security support).
- **Wasm compiler target:** Standard Go (`GOOS=js GOARCH=wasm`) is the Tier-1 CI-verified target. TinyGo remains experimental (`-tags production`, `-scheduler=asyncify`).
- **Optional SIMD (`GOEXPERIMENT=simd`):** Opt-in experimental acceleration (`fw build --simd`); default release builds use scalar paths.

---

## 3. Supported Browsers

Every release is verified in automated Playwright CI across:

| Browser Engine | Supported Versions | Notes |
| --- | --- | --- |
| **Chromium** (Chrome, Edge, Brave, Opera) | Current stable and previous 2 major releases | Verified with Strict CSP (`'wasm-unsafe-eval'`) and 23-scenario benchmarks. |
| **Gecko** (Firefox) | Current stable and previous 2 major releases | Verified in Playwright Firefox E2E suite. |
| **WebKit** (Safari macOS & iOS) | Current stable and previous 2 major releases | Verified in Playwright WebKit E2E suite; storage-blocked private modes degrade in-memory via `idb.OpenWithFallback`. |

---

## 4. Security Vulnerabilities

**Do not open public GitHub issues for security vulnerabilities.**

Follow the private disclosure process in [SECURITY.md](SECURITY.md) (GitHub Security Advisories). Reports are acknowledged within 72 hours.

---

## 5. Getting Help & Reporting Bugs

Before filing an issue, run the built-in diagnostics and check the guides:

1. Run `fw doctor` to verify your Go, `wasm-opt`, and Node toolchain setup.
2. Run `fw vet --json` and `fw check` to surface static AST issues (`FW-VET-*`, `FW-DOC-*`).
3. Search [docs/error-codes.md](docs/error-codes.md) and [docs/18-troubleshooting.md](docs/18-troubleshooting.md) for any `FW-*` code or runtime symptom.
4. For reproducible bug reports, capture a `.fwreplay.json` session (`replay/`) or a minimal `testkit` test case with `env.AssertNoLeaks()`, and open an issue in the repository issue tracker.
5. For proposing new Tier-1 APIs or Tier-2 promotions, follow the lightweight RFC process in [docs/rfcs/README.md](docs/rfcs/README.md).
