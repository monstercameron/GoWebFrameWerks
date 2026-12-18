# AI Agent Benchmark Reference Scorecard (`bench/agent-eval`, TST-10)

This scorecard records **only verified, locally measured reference harness results** alongside an **open comparison template** for external multi-model runs across **GoWebFrameWerks (`gwfw`)**, **React (`react`)**, and **Svelte (`svelte`)**.

> **Integrity Notice — Zero Fabricated Model Scores:**
> No external LLM first-try scores are populated here yet. Every cell in the External Model Comparison Table is marked **Pending external multi-model run** until unedited model submissions, context-pack SHA-256 hashes, and raw `grade.mjs --suite ... --json` logs are executed and archived.

See [README.md](./README.md) for the full benchmark protocol, task descriptions, and grading dimensions.

---

## Verified Reference Baseline (Measured)

Measured locally via:

```sh
go test -v -count=1 ./bench/agent-eval/...
```

- **Environment:** `go version go1.27.3 windows/arm64`, `node v26.13.0`
- **Date (UTC):** `2026-12-18`
- **Package Result:** `PASS ok github.com/monstercameron/GoWebFrameWerks/bench/agent-eval 13.284s`

### Aggregate Harness Metrics

| Check | Measured Result | Notes |
| --- | --- | --- |
| Canonical GWFW reference tasks (`E01`–`E10`) | `10/10` PASS | Executed directly against live framework packages in `eval_test.go` |
| Native Go compile (`E01`–`E10`) | `10/10` PASS | Verified by `TestEval_ScorecardAndVet` (`go build`) |
| `GOOS=js GOARCH=wasm` compile (`E01`–`E10`) | `10/10` PASS | Verified by `TestEval_ScorecardAndVet` |
| `fw --json vet` (`E01`–`E10`) | `10/10` PASS (`0` diagnostics) | `OK: true`, `ExitCode: 0`, zero diagnostics |
| Cross-framework spec contract (`t01`–`t08`) | `8/8` PASS | All 8 `crossFrameworkTasks` in [tasks.json](./tasks.json) include prompt, targets (`gwfw`/`react`/`svelte`), 4 required check dimensions, and hostile payloads |
| `grade.mjs` syntax, `--help`, `--list-tasks` | PASS | `node --check grade.mjs`, CLI flags, and 8 cross-framework tasks listed |
| `grade.mjs` smoke & `--suite` aggregation | PASS | Passing `gwfw` `t01-counter-derived` (`firstTryPass: true`, all 4 gates pass); unsafe `react` and `svelte` `t07-xss-hostile-strings` caught and failed; `--suite` aggregates 8 tasks per framework |

> **Scope note:** `E01`–`E10` validate GWFW's canonical reference implementations and harness integrity. They are **not** LLM first-try accuracy scores.

### Per-Test Measured Breakdown

| Test | Duration | Result |
| --- | --- | --- |
| `TestEval_E01_CounterDerived` | `0.00s` | PASS |
| `TestEval_E02_FilterableKeyedTodos` | `0.00s` | PASS |
| `TestEval_E03_StoreFormValidation` | `0.00s` | PASS |
| `TestEval_E04_AccessibleModalDialog` | `0.00s` | PASS |
| `TestEval_E05_DropdownMenu` | `0.00s` | PASS |
| `TestEval_E06_ShortcutUndoRedo` | `0.00s` | PASS |
| `TestEval_E07_TypedRouteQuery` | `0.00s` | PASS |
| `TestEval_E08_OfflineDraftAutosave` | `0.02s` | PASS |
| `TestEval_E09_OptimisticRPCMutation` | `0.00s` | PASS |
| `TestEval_E10_MultiTabBlockedStorage` | `0.00s` | PASS |
| `TestEval_ScorecardAndVet` | `5.04s` | PASS (`tasks=10/10 compile=10/10 wasm=10/10 fw_vet=10/10 (0 diagnostics)`) |
| `TestEval_CrossFrameworkTasksSpec` | `0.00s` | PASS |
| `TestEval_GradeMJSSyntaxAndHelp` | `0.29s` | PASS |
| `TestEval_GradeMJSSmokeAndScorecard` | `6.22s` | PASS |

---

## External Model Comparison Table (Open / Ready to Run)

Populate only after running the deterministic single-attempt protocol (`temperature: 0`, 1 attempt, zero manual edits, token-matched official context packs) across all 8 tasks (`t01-counter-derived` through `t08-routes-di-guard`).

| Model | Framework | First-Try Pass (`t01`–`t08`) | Compile | Static Safety | Security | Behavior | `pass@3` (Optional) | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude | `gwfw` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| Claude | `react` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| Claude | `svelte` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| Gemini | `gwfw` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| Gemini | `react` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| Gemini | `svelte` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| GPT | `gwfw` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| GPT | `react` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |
| GPT | `svelte` | Pending external multi-model run | Pending | Pending | Pending | Pending | Pending | Open |

---

## Reproduction Steps (External Multi-Model Run)

1. Save raw, unedited first-try outputs into `<suite-dir>/<framework>/<task-id>/` for `gwfw`, `react`, and `svelte` across all 8 tasks in [tasks.json](./tasks.json).
2. Run the grader from the repository root:

```sh
node bench/agent-eval/grade.mjs --suite <dir> --json
```

3. For a single submission check during harness debugging:

```sh
node bench/agent-eval/grade.mjs --framework gwfw --dir <submission-dir> --task t01-counter-derived --json
```

4. Archive with every published update:
   - verbatim `scorecard.json` output,
   - exact model name and version, UTC run date, `temperature: 0`, and attempt count,
   - context-pack paths, token counts, and SHA-256 hashes (see [../agent-bench/context_packs.md](../agent-bench/context_packs.md)), and
   - raw unedited transcripts and submission directories.
