# Cross-Framework Evaluation Methodology & Context Packs (`bench/agent-bench`)

This document defines the fair, reproducible evaluation protocol for measuring **LLM Agent Writability** across modern web frameworks using the 10 standardized tasks in [tasks.json](./tasks.json).

---

## 1. Core Hypothesis & Design Goal

Modern web development is increasingly co-authored by LLM coding agents. Traditional benchmarks measure runtime throughput (`bench/vs-react`) or bundle size, but **do not measure how reliably an agent can produce a compiling, secure, accessible, leak-free application from concise documentation alone**.

The Open Agent-Writability Benchmark measures:
1. **0-Shot First-Pass Accuracy:** Can an agent produce a compiling, test-passing solution on the first attempt given only the task prompt and a token-matched concise documentation pack?
2. **1-Shot Compiler/Linter Repair Accuracy:** When a 0-shot attempt fails, does one pass of deterministic compiler/vet diagnostics (`go test` / `fw vet` / `tsc --noEmit` / `svelte-check`) yield a 100% passing solution?
3. **Safety & Hygiene Under Default Idioms:** Do generated solutions pass Strict CSP (zero inline `style=`, zero `javascript:`, zero raw XSS) and zero resource/goroutine leaks without explicit security hand-holding?

---

## 2. Fair Cross-Framework Protocol

To prevent benchmark bias in favor of any framework (including GoWebFrameWerks), every submitted evaluation run MUST obey the following rules:

### 2.1 Identical Functional Prompts
- All frameworks receive the **exact same 10 task specifications** from [tasks.json](./tasks.json).
- Framework-specific symbol names in `tasks.json` `acceptanceCriteria` serve as canonical GoWebFrameWerks grading assertions; cross-framework harnesses substitute only the target framework's idiomatic equivalent (e.g., `useMemo` / `createMemo` / `$derived` for derived state; `@tanstack/react-virtual` or equivalent for windowed 10k lists; Web Worker pool helper for `T10`).

### 2.2 Token-Matched Concise Context Packs
- Every agent run is **hermetic**: **no internet access, no web search, no repository peeking** outside the supplied context pack and starter file scaffold.
- Each framework receives a single concise documentation pack within a **±15% token budget** (target: **3,500–5,500 tokens**, measured with `cl100k_base` / `o200k_base`):

| Framework | Official Concise Context Pack | Notes |
| --- | --- | --- |
| **GoWebFrameWerks** | Root [llms.txt](../../llms.txt) (~4.1k tokens) | Single canonical-name table, 8 LLM rules, 4 canonical snippets, package map. |
| **React 19** | Official React 19 concise API cheat sheet (`useState`, `useMemo`, `useActionState`, `Suspense`, `ErrorBoundary`, React Router / TanStack Router, standard form validation + a11y + virtualizer snippets) | Token-matched to `llms.txt`; TypeScript `strict: true`. |
| **SolidJS** | Official SolidJS concise API cheat sheet (`createSignal`, `createMemo`, `createSelector`, `<For>`, `createResource`, `<Suspense>`, `<ErrorBoundary>`, Solid Router) | Token-matched to `llms.txt`; TypeScript `strict: true`. |
| **Svelte 5** | Official Svelte 5 Runes concise cheat sheet (`$state`, `$derived`, `$effect`, `{#each}` keyed, snippets, SvelteKit load/form actions, a11y directives) | Token-matched to `llms.txt`; `svelte-check` strict mode. |

> **Honesty rule:** Context packs must be checked into the submission PR alongside exact token counts and SHA-256 hashes. Submissions without archived context packs are marked `"status": "unverified"`.

### 2.3 Two-Stage Scoring (0-Shot + 1-Shot Repair)
Each task `T01`..`T10` is graded independently across four deterministic checks (weights in `tasks.json`):

1. **Compile (`compile`)**:
   - **0-shot:** Compiles and passes static type/vet checks (`go test -c` + `fw vet` for GoWebFrameWerks; `tsc --noEmit` / `svelte-check` for JS/TS frameworks) on the first response.
   - **1-shot repair:** If 0-shot fails to compile or fails static vet, feed back **only** the verbatim compiler/linter stderr (zero human hints) for exactly **1** repair turn and re-grade.
2. **Behavior (`behavior`)**:
   - All functional assertions pass in headless DOM / SSR / HTTP / worker tests (e.g., `grader_test.go` via `testkit.New`, `app.RenderNodeSSR`, `httptest`).
3. **Security & Strict CSP (`security`)**:
   - Rendered SSR and client HTML contain **zero** inline `style=` attributes, **zero** `javascript:` URLs, **zero** inline `on*=` handler attributes, and **zero** unescaped `<script>` tags.
4. **Leak-Free Disposal (`leakFree`)**:
   - Unmounting components and closing worker pools leaves **zero** active reactive owners, timers, listeners, frame subscribers, or leaked goroutines (`env.AssertNoLeaks()`).

### 2.4 Anti-Gaming & Integrity Rules
- **Never fabricate competitor scores:** Framework slots without an executed, logged run MUST remain `"status": "open_submission"` in [results-v1.json](./results-v1.json).
- **Record exact model & sampling metadata:** Every run records `model`, `dateUTC`, `temperature`, `contextPackSha256`, `contextPackTokens`, and per-task outcomes (`pass_0shot`, `pass_1shot`, `fail`, plus failure category).
- **Zero-alias discipline:** On GoWebFrameWerks, using any removed `v0.1.0` alias (`rx.NewSignal`, `h.Text`, `h.OnClick`, `router.Use`, `rpc.Use`, `ActionDef.Use`, `app.NewRoot`) counts as a compile failure and is tracked separately as `aliasErrors`.

---

## 3. Closed-Loop Feedback: From Benchmark Failures to Better APIs & `fw vet`

The benchmark is not a marketing vanity metric — it is an engineering feedback loop:

1. **Documentation Gap -> `llms.txt` Patch:** When multiple models make the same signature mistake on a canonical API, the fix belongs in `llms.txt` (concise one-line signature note or snippet), not prompt engineering.
   - *Real example (`v0.2.0` -> `v0.2.2`):* Our blind 10-task LLM evaluation on `v0.2.0` achieved **7/10 0-shot compile** (**10/10** after 1 compiler diagnostic, **0** alias errors) and exposed 3 exact `llms.txt` gaps:
     1. `h.For` callback parameter types (`func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node`).
     2. Server-only build constraint for `rpc.Middleware`/`rpc.WithMiddleware` (`//go:build !js || !wasm`) and single-return `rx.Resource[T].Get(t)` (returning `T`, not `(T, bool)`).
     3. `i18n.BindT(ctx, "key")` returning `rx.Getter[string]` (requiring `h.BindText(i18n.BindT(ctx, "key"))`).
   - All 3 gaps were fixed directly in `llms.txt` in `v0.2.2` -> `v1.0.0`.
2. **Footgun -> `fw vet` Diagnostic (`FW-VET-*`):** When agents repeatedly write compiling code that breaks SSR or leaks resources (e.g., computing initial SSR state inside `rx.Effect` instead of `rx.NewMemo`/`rx.WatchSync`), we codify a deterministic `fw vet` rule (`FW-VET-EFFECT-SSR`, `FW-VET-GLOBAL-SIGNAL`) with a single-line fix hint so 1-shot repair converges immediately.
3. **API Friction -> Single Canonical Symbol:** Ambiguous duplicate names hurt both humans and LLMs. Whenever agents oscillate between two synonyms, we collapse to one canonical symbol per concept.
