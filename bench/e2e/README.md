# GoWebFrameWerks Browser E2E & Verification Suite (`bench/e2e`)

This directory contains the Go/Wasm E2E application (`client/`, `server/`, `shared/`, `ui/`, `build/`, `dist/`) and zero-npm-dependency Node.js browser verification harnesses.

All harnesses reuse either the built-in zero-dependency Chromium DevTools Protocol (CDP) client (discovering local Chromium/Chrome/Edge or `~/.cache/ms-playwright` / `%LOCALAPPDATA%\ms-playwright` binaries) or an existing Playwright installation via `NODE_PATH`.

## Building the Wasm Bundle

Rebuild `bench/e2e/dist/` before running browser suites after changing Go client/UI code:

```sh
go run ./bench/e2e/build
```

---

## 1. `run-e2e.mjs` — Full-Stack Integration & Conformance Suite

Runs the end-to-end browser suite against the Go E2E server (`./bench/e2e/server`):

- SSR HTML + `__fw_boot` XSS escaping and strict CSP headers
- Hydration + pre-boot dirty `<input>` adoption + reactive counter + `en`/`ar` RTL i18n switching
- Automated accessibility audit (`lang`, `img[alt]`, control accessible names, unique IDs, `tabindex`, ARIA IDREFs)
- Precompressed `.wasm` headers (`Content-Type: application/wasm`, `br`/`gzip`)
- RPC security (cross-origin CSRF `403`, >1 MiB `413`, same-origin `200`)
- Streaming SSR (`/stream` fallback-to-chunk swap)
- PWA manifest and service worker (`/manifest.webmanifest`, `/sw.js`)
- Same-binary parallel Web Worker pool (`/parallel`, 0 extra `.wasm` fetches)
- Cross-Origin Isolation + `SharedRing` (`/coi`, COOP/COEP headers)
- 1,000x mount/unmount stress (`/stress`, DOM node & listener delta checks)
- Stress performance gate (`/stress`): a 5,000-row live list, 5,000 single-row updates and 20 swaps, within `TRACKER_BUDGETS` in `run-e2e.mjs` (times are enforced on Chromium, the Go heap on every browser)
- Zero runtime page exceptions / console errors and strict-CSP inline-script negative proof

### Usage

```sh
node bench/e2e/run-e2e.mjs
node bench/e2e/run-e2e.mjs --browser=chromium
node bench/e2e/run-e2e.mjs --browser=firefox
node bench/e2e/run-e2e.mjs --browser=webkit
node bench/e2e/run-e2e.mjs --browser=all
```

---

## 2. `mxss-diff.mjs` — Differential mXSS Sanitization Harness

Differential browser harness verifying mutation-XSS (mXSS) sanitization invariants between server-side HTML sanitization/SSR output and real browser DOM parsing/serialization across browsers.

### Usage

```sh
node bench/e2e/mxss-diff.mjs
```

---

## 3. `visual-diff.mjs` — Visual Regression Screenshot Diff Harness (TST-7)

Captures deterministic `1280x800` screenshots of the 5 audited E2E routes (`/`, `/stream`, `/parallel`, `/stress`, `/coi`) defined in [baselines/manifest.json](./baselines/manifest.json) with CSS animations/transitions disabled and `prefers-reduced-motion: reduce` enabled, and compares them pixel-by-pixel using a pure Node.js PNG decoder (`node:zlib` `inflateSync` + PNG scanline unfiltering — zero external `pngjs` or `pixelmatch` dependencies).

### Usage

Capture or refresh baselines under `bench/e2e/baselines/<browser>/`:

```sh
node bench/e2e/visual-diff.mjs --update-baselines
node bench/e2e/visual-diff.mjs --update-baselines --browser=chromium
```

(`--update` is kept as a backward-compatible alias for `--update-baselines`.)

Compare current renders against baselines (`--check` is the default mode; exits non-zero on regression, dimension mismatch, or missing baseline; uses per-route thresholds from `baselines/manifest.json` unless overridden by `--threshold` / `--channel-tolerance`):

```sh
node bench/e2e/visual-diff.mjs --check
node bench/e2e/visual-diff.mjs --check --browser=chromium --threshold=0.01
node bench/e2e/visual-diff.mjs --check --browser=firefox --threshold=0.01
node bench/e2e/visual-diff.mjs --check --browser=webkit --threshold=0.01
```

Run the zero-dependency CI unit test suite (PNG filter round-trips, diff math, threshold/dimension enforcement, CLI flag parsing, and `baselines/manifest.json` integrity — no browser required):

```sh
node --test bench/e2e/visual-diff.test.mjs
node bench/e2e/visual-diff.mjs --self-test
```

### Options

- `--check`: Compare current captures against baseline PNGs and exit non-zero on regression (default; mutually exclusive with `--update-baselines`).
- `--update-baselines`: Write/refresh captured PNG baselines to `--baseline-dir` (default `bench/e2e/baselines/<browser>`; alias: `--update`).
- `--browser=chromium|firefox|webkit`: Target browser engine (default `chromium`).
- `--threshold=0.01`: Override per-route allowed differing pixel ratio in `[0, 1]` (default `0.01`).
- `--channel-tolerance=0`: Override per-route per-channel RGBA delta tolerance in `[0, 255]` (default `0` for exact RGBA match).
- `--routes=/,/stream,/parallel,/stress,/coi`: Comma-separated routes to capture.
- `--baseline-dir=DIR`: Override baseline PNG directory.
- `--manifest=FILE`: Override baseline manifest JSON path (default `bench/e2e/baselines/manifest.json`).
- `--diff-dir=DIR`: Optional directory to write visual diff highlight PNGs.
- `--report=FILE`: Optional path to write the JSON diff summary.
- `--url=URL`: Run against an already-running server instead of building `./bench/e2e/server`.
- `--self-test`: Verify the PNG encoder/decoder and pixel-diff engine in isolation.

---

## 4. `soak.mjs` — Browser Memory, Owner & Callback Stability Soak Harness (TST-9)

Runs a deterministic seeded Chromium soak loop against the Go E2E server (or `--url`) to detect uncaught JS/Wasm errors, CSP violations, DOM node leaks, event-listener leaks, owner cleanup mismatches, and unbounded post-GC heap growth.

### Usage

Fast verification soak (30 seconds default):

```sh
node bench/e2e/soak.mjs
node bench/e2e/soak.mjs --duration-sec=30 --seed=1337
```

Nightly CI soak (1 hour):

```sh
node bench/e2e/soak.mjs --duration-sec=3600 --report=soak-report.json
```

### Options

- `--duration-sec=30`: Total soak duration in seconds (default `30`).
- `--sample-interval-sec=5`: Steady-state sampling interval in seconds (default `5`).
- `--seed=1337`: Deterministic Mulberry32 PRNG seed for action ordering and inputs.
- `--max-dom-growth=10`: Maximum allowed growth in `document.querySelectorAll('*').length` across steady-state samples.
- `--max-listener-growth=8`: Maximum allowed growth in CDP `JSEventListeners`.
- `--max-heap-slope-kb-per-sec=4`: Maximum allowed post-GC heap linear regression slope in KB/s (enforced alongside `--min-heap-net-growth-kb`).
- `--min-heap-net-growth-kb=2048`: Minimum net post-GC heap increase (KB) before slope triggers a failure (filters short-run GC jitter).
- `--report=FILE`: Optional path to write the structured JSON soak report.
- `--url=URL`: Target an already-running server URL instead of building `./bench/e2e/server`.

### Failure Criteria

`soak.mjs` exits non-zero if any of the following occur:

1. Any `pageerror` (uncaught JS/Wasm exception) or `console.error`
2. Any `securitypolicyviolation` (CSP violation)
3. Owner mount/cleanup count mismatch or leaked subtree on `/stress`
4. Steady-state DOM node count growth exceeding `--max-dom-growth`
5. CDP `JSEventListeners` growth exceeding `--max-listener-growth`
6. Post-GC heap slope exceeding `--max-heap-slope-kb-per-sec` with net growth exceeding `--min-heap-net-growth-kb`
