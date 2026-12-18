# Benchmark Governance (`bench/vs-react`)

This document defines the invariants, measurement boundaries, and change-control rules for the `bench/vs-react` Chromium benchmark suite.

## 1. Frozen-Harness Rule

- **Runtime and compiler optimizers MUST NOT edit files under `bench/vs-react/`** (`run.mjs`, `vanilla/*`, `react/*`, `fw/index.html`, `vendor/*`, or `BENCHMARK_GOVERNANCE.md`), nor weaken scenario workloads or pre-compute DOM strings in `bench/vs-react/fw/main.go` to game timings.
- Optimization work belongs exclusively in the framework packages (`rx/`, `h/`, `app/`, `css/`, etc.) and must produce **100% bit-for-bit identical** `domNodes` and FNV-1a DOM `checksum` across `vanilla`, `react`, and `fw`.
- Any change to the benchmark harness itself requires explicit governance review and re-baselining of all targets in the same `--target=all` Chromium session.

## 2. Exact Measurement Boundary

Every target (`vanilla/app.js`, `react/app.js`, `fw/index.html`) must measure each scenario using the following boundary:

1. **Unmeasured Setup & Frame Settle**:
   - Execute `setup()` outside the timer.
   - `await nextFrame()` (`requestAnimationFrame`) so initial layout/paint completes before timing starts.
2. **Timed Window (`t0` -> `offsetHeight`)**:
   - `const t0 = performance.now();`
   - Execute the state update + DOM mutation synchronously (`sc.run()` / `fw.run(name)` / `commit(...)`).
   - Force synchronous style/layout flush: `void benchRoot.offsetHeight;`
   - `const ms = performance.now() - t0;`
3. **Post-Measurement Verification**:
   - `await nextFrame()` to let paint settle.
   - Run the scenario DOM verifier (`verify(benchRoot)`).
   - Run `computeDomChecksum(benchRoot)` (FNV-1a over element tag names, `className`, `data-*` attributes, and non-empty text nodes).

**Forbidden patterns:**
- Deferring DOM creation, attribute writes, or reactive flushes to `requestAnimationFrame`, `setTimeout`, or post-`run()` microtasks to escape the `t0 .. offsetHeight` window.
- Skipping `void benchRoot.offsetHeight`.
- Pre-building live DOM elements during `setup()` for a scenario that is supposed to measure creation/mount (such as `krause-create-1k`, `krause-replace-1k`, `core-list-render`, `deep-render`, `content-render`).

## 3. Vanilla JS Ceiling Invariant

`bench/vs-react/vanilla/` implements all 23 scenarios in direct, idiomatic Vanilla JS (prototype `cloneNode(true)`, `DocumentFragment`, and direct DOM node references) using the identical CSS, layout, timing boundary, and checksum logic.

- Because Vanilla JS pays **zero** framework abstraction, **zero** Wasm execution cost, and **zero** `syscall/js` boundary crossing, it establishes the physical browser DOM + style + layout ceiling for each scenario.
- **Sanity Check Rule**: In `run.mjs --target=all`, if `fwMedianMs < vanillaMedianMs * 0.85` (more than 15% faster than raw Vanilla JS, beyond Chromium clock/scheduling jitter), `run.mjs` flags:
  ```text
  SANITY_WARN (beats vanilla ceiling!)
  ```
- Any `SANITY_WARN` must be treated as a suspected measurement-boundary bug, coalesced/skipped DOM work, or workload mismatch until proven otherwise.

## 4. Mount / First-Paint Subset vs. Full Suite

Incremental reactive updates (fine-grained signal updates, `Selector`, keyed swaps/removals) naturally outperform virtual-DOM re-renders. To ensure mount and bulk-DOM creation performance is never masked by incremental update speedups, `run.mjs` highlights the **Mount / First-Paint Subset (7 scenarios)** at the top of comparison reports:

- `krause-create-1k`
- `krause-replace-1k`
- `core-list-render`
- `deep-render`
- `content-render`
- `core-append`
- `primitive-append`

Both the 7-scenario Mount / First-Paint subset and the full 23-scenario suite must be reported together when evaluating runtime changes.

## 5. Separation of Native Go Microbenchmarks from Chromium Wasm Numbers

- **Native Go benchmarks** (`go test -bench ./...`) run on the host OS/CPU without `GOOS=js GOARCH=wasm`, without `syscall/js` call marshaling, without Wasm linear-memory GC pressure, and without browser DOM/layout costs.
- **Chromium Wasm benchmarks** (`node bench/vs-react/run.mjs --target=all`) measure end-to-end browser execution through `app.wasm` + `wasm_exec.js` + Chromium Blink layout.
- Native Go microbenchmark improvements **must never** be reported or extrapolated as browser Wasm speedups. Always verify browser impact with `node bench/vs-react/run.mjs --target=all` (and rebuild `fw/app.wasm` beforehand when testing `fw` changes).
