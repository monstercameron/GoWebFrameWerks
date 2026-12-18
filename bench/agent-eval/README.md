# Reproducible Agent First-Try Benchmark Harness (`bench/agent-eval`)

`bench/agent-eval` implements **TST-10** and **ECO-4**: a reproducible evaluation harness measuring **LLM first-try accuracy** when generating GoWebFrameWerks applications using **`llms.txt` alone** (with comparable functional prompts for React and Solid).

## Suite Contents

- [tasks.json](./tasks.json) — Machine-readable specification for 10 realistic UI engineering tasks (`E01`–`E10`), covering reactivity, keyed lists, stores + forms, WAI-ARIA dialogs & menus, keyboard shortcuts + undo/redo, typed routing + query params, offline drafts + autosave, optimistic RPC rollback, and multi-tab / blocked-storage resilience.
- [eval_test.go](./eval_test.go) — Canonical reference implementations + automated scoring harness that verifies:
  1. **Native & `js/wasm` Compilation** (`go build ./...` and `GOOS=js GOARCH=wasm go build ./...`),
  2. **Static Policy Cleanliness** (`cmd/fw --json vet`, zero errors and zero warnings),
  3. **Behavioral Correctness** (`testkit` headless DOM, SSR + hydration round-trips, Strict-CSP HTML safety, and `env.AssertNoLeaks()`),
  4. **1:1 Schema Parity** between `tasks.json` and `eval_test.go`.

## The 10 Standardized Tasks

| # | ID | Task | Key GWFW Primitives |
| --- | --- | --- | --- |
| 1 | `E01-counter-derived` | Counter with derived doubled memo & reset | `rx.New`, `rx.NewMemo`, `h.BindInt`, `h.BindBoolAttr`, `css.Style`, `css.When` |
| 2 | `E02-filterable-keyed-todos` | Filterable keyed todo list | `rx.NewKeyedList`, `rx.NewSelector`, `h.For`, `rx.NewMemo` |
| 3 | `E03-store-form-validation` | Two-way bound form with store & validation | `rx.NewStore`, `rx.NewLens`, `rx.Field`, `h.BindValueTo`, `validate.NewForm` |
| 4 | `E04-accessible-modal-dialog` | Accessible modal dialog | `a11y.NewDialog`, `InitialFocus`, Escape handling, `h.If` |
| 5 | `E05-dropdown-menu` | Dropdown menu with reactive disabled item | `a11y.NewMenu`, `DisabledFn`, `h.Group`, `tw.Class` |
| 6 | `E06-shortcut-undo-redo` | Keyboard shortcut + undo/redo editor | `h.Shortcut("Mod+Z")`, `rx.NewHistoryEqual`, `h.DisabledIf`, `rx.Not` |
| 7 | `E07-typed-route-query` | Typed route + query params | `router.NewTypedRoute`, `router.QueryInt`, `router.From` |
| 8 | `E08-offline-draft-autosave` | Offline draft + autosave | `storage.NewDraft`, `rx.AutoSave`, `app.OnBeforeUnload`, `app.Go` |
| 9 | `E09-optimistic-rpc-mutation` | Optimistic RPC mutation with rollback | `rpc.UseOptimistic`, `OptimisticAction.Bind`, `rx.KeyedList` |
| 10 | `E10-multitab-blocked-storage` | Multi-tab sync & blocked-storage fallback | `storage.LocalSignal`, `idb.OpenWithFallback`, `testkit.NewMultiTab`, `testkit.BlockStorage` |

## Running the Reference Suite

From the repository root:

```bash
go test -v -count=1 ./bench/agent-eval/...
```

With the Go race detector:

```bash
go test -race -v -count=1 ./bench/agent-eval/...
```

`TestEval_ScorecardAndVet` extracts the 10 portable reference components, compiles them for both the host target and `GOOS=js GOARCH=wasm`, builds `cmd/fw`, runs `fw --json vet`, and logs the scorecard (`10/10` compile, `10/10` vet-clean, `10/10` behavioral pass).

## Running Against Any LLM

Follow this hermetic protocol to score any model fairly:

1. **Prepare the Context Pack:**
   - For **GoWebFrameWerks**, provide **only** the root [llms.txt](../../llms.txt) plus the task's `prompt` from [tasks.json](./tasks.json). Do not allow repository browsing or web search.
   - For **React** or **Solid**, provide a token-matched official cheat sheet (~4k tokens, e.g., see [../agent-bench/context_packs.md](../agent-bench/context_packs.md)) and the task's `comparableReactSolidPrompt`.
2. **Collect First-Try Output (0-Shot):**
   - Save the model's generated Go component file (e.g., `task_e01.go`) into an isolated Go package that imports `github.com/monstercameron/GoWebFrameWerks`.
   - Record model name, date, temperature, and context pack SHA-256.
3. **Measure the Three Core Rates:**
   - **Compile Rate (`0-shot`):**
     ```bash
     go test -c ./...
     GOOS=js GOARCH=wasm go build ./...
     ```
     Score `1` if both native test compilation and `js/wasm` component compilation succeed on the first output without edits.
   - **`fw vet` Clean Rate:**
     ```bash
     fw --json vet
     ```
     Score `1` if `ok == true` and `diagnostics` contains `0` errors and `0` warnings (`FW-VET-*`).
   - **Behavioral Pass Rate:**
     Run the task's `testkit` behavioral test (`TestEval_E01_*` .. `TestEval_E10_*`) checking SSR/hydration parity, DOM state transitions, Strict-CSP safety (zero inline `style=`, zero `javascript:`, zero `on*=`), and `env.AssertNoLeaks()`. Score `1` if all assertions pass.
4. **Optional 1-Shot Repair Pass:**
   - If a 0-shot attempt fails compile or `fw vet`, feed back **only** the verbatim `go build` / `fw --json vet` stderr (no human hints) for one repair turn and record `1-shot` rates separately.
5. **Compute Weighted Score:**
   - For each task, combine `compile` (20–25%), `vet` (20%), `behavior` (40–45%), `security` (10%), and `leakFree` (5%) per `rubricWeights` in [tasks.json](./tasks.json), and report:
     - **First-Try Compile Rate:** `passed / 10`
     - **Vet-Clean Rate:** `passed / 10`
     - **Behavioral Pass Rate:** `passed / 10`
     - **Weighted Total Score:** `0–1000` (or `0–100%`)
