# Reproducible AI Agent First-Try Benchmark Harness (`bench/agent-eval`, TST-10)

`bench/agent-eval` implements **TST-10** and **ECO-4**: a reproducible, zero-external-dependency evaluation harness measuring **LLM first-try accuracy** across **GoWebFrameWerks (`gwfw`)**, **React (`react`)**, and **Svelte (`svelte`)**, paired with an executable Go reference test suite.

> **Integrity Notice — Harness & Tasks Only (No Invented Scores):**
> This directory ships the **reproducible benchmark harness, task specifications, and automated grader**. It does **not** publish invented, extrapolated, or cherry-picked LLM leaderboard numbers. When publishing model results, always include the **model name & version**, **UTC date**, **context pack path + SHA-256**, **exact CLI command**, and **raw unedited model logs/submissions**.

## Suite Contents

- [tasks.json](./tasks.json) — Machine-readable specification containing:
  - **8 Cross-Framework Application Tasks (`t01`–`t08`)** under `crossFrameworkTasks`: identical functional and security requirements across `gwfw`, `react`, and `svelte`, each with `id`, `title`, `category`, `prompt`, `requiredChecks` (`compile`, `staticSafety`, `behavior`, `security`), and `hostilePayloads`.
  - **10 Canonical GWFW Reference Tasks (`E01`–`E10`)** under `tasks`: verified directly against live framework packages via `eval_test.go`.
- [grade.mjs](./grade.mjs) — Pure Node ESM CLI grader (**zero external npm dependencies**) evaluating 4 objective gates (`compile`, `staticSafety`, `security`, `behavior`), computing `firstTryPass` (all 4 gates pass with zero manual edits), and generating multi-framework aggregate scorecards via `--suite`.
- [eval_test.go](./eval_test.go) — Go test suite validating `tasks.json` integrity, `grade.mjs` syntax/CLI/scorecard smoke behavior, and 10 canonical GWFW reference implementations (`TestEval_E01_*`..`TestEval_E10_*` + `TestEval_ScorecardAndVet` running native + `js/wasm` builds and `fw --json vet`).
- [SCORECARD.md](./SCORECARD.md) — Verified measured reference baseline (`10/10` compile, `10/10` `js/wasm`, `10/10` `fw vet` with `0` diagnostics, `8/8` `tasks.json` contracts, `grade.mjs` smoke verified) plus the open external multi-model comparison template (zero fabricated scores).

## The 8 Cross-Framework Benchmark Tasks (`t01`–`t08`)

| # | ID | Category | Requirements Summary |
| --- | --- | --- | --- |
| 1 | `t01-counter-derived` | `reactivity` | Reactive counter with derived doubled/parity display and reset button disabled at `0`. |
| 2 | `t02-offline-notes-idb` | `offline-storage` | Local-first notes persisted to IndexedDB (`PutMany` / single tx) with cross-tab sync and blocked-storage fallback. |
| 3 | `t03-virtual-grid-100k` | `performance-virtualization` | 100,000-row virtualized, filterable, sortable task list with O(1) row selection (`Selector`) and throttled derived view. |
| 4 | `t04-a11y-dialog-form` | `accessibility-forms` | Accessible modal dialog with focus trap, Escape focus restore, typed schema validation (`validate.Schema`), and inline error messages. |
| 5 | `t05-rpc-crud-csrf` | `security-rpc` | Typed CRUD server + client mutation with CSRF protection, strict CSP (no `unsafe-inline`/`unsafe-eval`), and sanitized 500 errors. |
| 6 | `t06-undo-redo-commands` | `events-state` | Command-based undo/redo (`CommandHistory`) with `Ctrl+Z` / `Ctrl+Shift+Z` shortcuts and grouped batch edits. |
| 7 | `t07-xss-hostile-strings` | `security-xss` | Render hostile user strings (`<img onerror=...>`, `<script>`, `javascript:alert(1)`, CSS injection `red; } body{}`) safely with zero execution. |
| 8 | `t08-routes-di-guard` | `routing-architecture` | Multi-route app sharing state via scoped DI (`app.WithSetup` / zero package globals) with an unsaved-changes leave guard. |

## Fair Evaluation Protocol

To produce comparable, auditable scores across models and frameworks:

1. **Identical Prompts & Token-Matched Official Context Packs:**
   - Give every framework the **exact same functional & security `prompt`** from `crossFrameworkTasks` in [tasks.json](./tasks.json).
   - Provide **only** each framework's official compact reference (no repository browsing, no web search):
     - **GWFW (`gwfw`):** root [llms.txt](../../llms.txt).
     - **React (`react`):** token-matched official React documentation summary (see [../agent-bench/context_packs.md](../agent-bench/context_packs.md)).
     - **Svelte (`svelte`):** token-matched official Svelte documentation summary.
   - Record each context pack's file path, token count, and SHA-256 hash.
2. **Deterministic Single-Attempt Sampling (`firstTryPass`):**
   - Set **`temperature: 0`** (or provider deterministic equivalent).
   - **1 attempt only** with **zero manual edits and zero retry loop** for the primary **First-Try Pass Rate** (`firstTryPass`).
   - Optionally record **`pass@3`** (3 independent samples, or a verbatim-compiler-error repair pass) in a **separate column**—never blended into `firstTryPass`.
3. **4 Objective Grading Dimensions (`grade.mjs`):**
   - **`compile`**:
     - `gwfw`: `go build ./...` + `GOOS=js GOARCH=wasm go build ./...`.
     - `react` / `svelte`: `npm run typecheck` / `tsc --noEmit` and `npm run build` (or `node --check` for pure JS submissions).
   - **`staticSafety`**:
     - `gwfw`: `fw --json vet` (zero diagnostics) plus built-in policy scan (banned Wasm imports, raw HTML/attr/style escape hatches, package-level reactive globals, dynamic `tw.Class`).
     - `react` / `svelte`: static scan flagging `dangerouslySetInnerHTML`, `{@html`, `innerHTML`/`outerHTML`, `document.write(`, `insertAdjacentHTML(`, `eval(`, `new Function(`, `unsafe-inline`, `unsafe-eval`, inline `javascript:` URLs, and inline HTML `on*=` attributes.
   - **`security`**:
     - Strict-CSP hygiene, hostile-payload sink safety (verifying `hostilePayloads` cannot reach raw HTML/CSS sinks), plus task-specific checks (CSRF/CSP/500-sanitization for `t05`, scoped DI isolation for `t08`).
   - **`behavior`**:
     - Verifies required production artifacts exist and runs package tests (`go test -count=1 ./...`, `npm test`, or `node --test`) when present (pass `--require-tests` to require automated tests in every submission).

## Running `grade.mjs`

### List Available Tasks

```bash
node bench/agent-eval/grade.mjs --list-tasks
```

### Grade a Single Submission

```bash
node bench/agent-eval/grade.mjs \
  --framework gwfw \
  --dir ./submissions/gwfw/t01-counter-derived \
  --task t01-counter-derived \
  --json
```

Supported `--framework` values: `gwfw`, `react`, `svelte`.

### Compute an Aggregate Multi-Framework Scorecard (`--suite`)

Organize raw unedited model outputs as `<submissions-root>/<framework>/<task-id>/`:

```text
submissions/
  gwfw/
    t01-counter-derived/
    ...
    t08-routes-di-guard/
  react/
    t01-counter-derived/
    ...
    t08-routes-di-guard/
  svelte/
    t01-counter-derived/
    ...
    t08-routes-di-guard/
```

Run the scorecard grader across all 8 tasks:

```bash
node bench/agent-eval/grade.mjs \
  --suite ./submissions \
  --frameworks gwfw,react,svelte \
  --json > scorecard.json
```

Omit `--json` to print a Markdown scorecard table to stdout. Missing task directories are counted as failed (`firstTryPass: false`, `missing: true`) so pass rates are never inflated by omissions.

### Publishing a Scorecard

When archiving a real model run, commit or attach:
- `scorecard.json` (verbatim output of `grade.mjs --suite ... --json`),
- metadata recording `model`, `dateUTC`, `temperature: 0`, `attempts: 1` (and optional `passAt3`), `contextPackSha256` per framework, and
- the raw unedited model prompt/response transcripts and generated submission directories.

## Running the Go Verification & Reference Suite (`E01`–`E10`)

From the repository root:

```bash
go test -v -count=1 ./bench/agent-eval/...
```

With the Go race detector:

```bash
go test -race -v -count=1 ./bench/agent-eval/...
```

This verifies:
- `tasks.json` schema integrity for both the 8 cross-framework tasks (`t01`–`t08`) and 10 GWFW reference tasks (`E01`–`E10`),
- `grade.mjs` syntax (`node --check`), `--help`, `--list-tasks`, single-task grading, and `--suite` scorecard aggregation,
- All 10 canonical GWFW reference solutions (`TestEval_E01_CounterDerived`..`TestEval_E10_MultiTabBlockedStorage`) plus native build, `GOOS=js GOARCH=wasm` build, and `fw --json vet` (`TestEval_ScorecardAndVet`).
