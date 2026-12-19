# Open Agent-Writability Benchmark Suite (`bench/agent-bench`)

An open, executable benchmark suite measuring how accurately LLM coding agents write real-world, Strict-CSP-safe, leak-free web UIs given **only** a framework's concise documentation (`llms.txt` for GoWebFrameWerks vs. token-matched official cheat sheets for React 19, SolidJS, and Svelte 5).

## Files in This Suite

- [tasks.json](./tasks.json) — Machine-readable specification for all 10 standardized tasks (`T01-counter-derived` through `T10-parallel-worker-map`) with acceptance criteria and rubric weights.
- [grader_test.go](./grader_test.go) — Executable Go reference solutions & grading harness verifying compilation, Wasm-clean imports, SSR + hydration + reactive DOM behavior, Strict-CSP/XSS safety, zero leaks (`env.AssertNoLeaks()`), and 1:1 `tasks.json` schema parity.
- [context_packs.md](./context_packs.md) — Fair cross-framework evaluation protocol (identical prompts, token-matched concise docs packs, hermetic zero-repo-peeking rules, 0-shot + 1-shot repair scoring).
- [results-v1.json](./results-v1.json) — Reference grader verification results (`10/10`), honest historical `v0.2.0` blind LLM evaluation baseline (`7/10` 0-shot, `10/10` 1-shot repair, `0` alias errors, plus the 3 `llms.txt` gaps fixed in `v0.2.2 -> v1.0.0`), and open cross-framework submission slots.

## The 10 Standardized Tasks

| ID | Task | Difficulty | Core Capabilities Tested |
| --- | --- | --- | --- |
| `T01-counter-derived` | Reactive Counter + Derived Memo + Typed CSS State | Beginner | `rx.New`, `rx.NewMemo`, `css.Style`, `css.When`, `h.TextInt`, `h.BindBoolAttr` |
| `T02-todo-keyed-crud` | Keyed Todo CRUD + O(1) Filter Selector | Intermediate | `rx.NewKeyedList`, `h.For`, `rx.NewSelector`, `rx.NewMemo`, `rx.WatchSync` |
| `T03-validated-form` | Controlled Signup Form + RPC Errors + A11y | Intermediate | `validate.NewSchema`, `validate.NewForm`, `ApplyRPCError`, `a11y.Announce` |
| `T04-i18n-rtl-switcher` | Multi-Locale `en`/`ar` RTL + CLDR Plurals | Intermediate | `i18n.NewBundle`, `i18n.BindT`, `i18n.BindPlural`, `i18n.BindDir`, `i18n.SetLocale` |
| `T05-guarded-nested-router` | Nested `/admin` Layout + Auth Guard (303) + Param | Intermediate | `router.New`, `Prefix`, `Layout`, `WithGuard`, `SafeLocalRedirect`, `router.From` |
| `T06-rpc-action-suspense` | Typed RPC Query + Action + Suspense/Await + ErrorBoundary | Advanced | `rpc.Query`, `rpc.Action`, `rpc.Handle`, `ActionDef.Bind`, `h.Suspense`, `h.Await`, `h.ErrorBoundary` |
| `T07-a11y-dialog-tabs` | Headless Accessible Modal Dialog & Keyboard Tabs | Intermediate | `a11y.NewDialog`, Escape close, `aria-modal`, `a11y.NewTabs`, ArrowRight/Home/End |
| `T08-virtual-10k-list` | Windowed Virtual List over 10,000 Rows | Intermediate | `virtual.List`, `virtual.ComputeRange`, bounded DOM slice, `css.BindPx` |
| `T09-strict-csp-xss-safety` | Strict-CSP & XSS Safety (`javascript:`, HTML, `css.BindPx`) | Intermediate | `h.Href` URL sanitization, `sanitize.HTML` + `h.RawHTML`, `h.T` escaping, `css.BindPx` |
| `T10-parallel-worker-map` | Off-Thread `parallel.Map` + `parallel.Bytes` Transfer | Advanced | `parallel.Define`, `parallel.NewPool`, `parallel.Map`, `parallel.Bytes`, zero goroutine leaks |

## Running the Reference Grader

From the repository root:

```bash
go test -v -count=1 ./bench/agent-bench
```

To run with the Go race detector:

```bash
go test -race -v -count=1 ./bench/agent-bench
```

## Contributing Cross-Framework Model Evaluation Runs

We welcome honest, reproducible evaluation runs across **GoWebFrameWerks**, **React 19**, **SolidJS**, and **Svelte 5**!

1. Follow the hermetic protocol in [context_packs.md](./context_packs.md) (no internet/repo peeking, token-matched concise docs pack, verbatim 1-shot compiler/linter feedback only).
2. Run all 10 tasks from [tasks.json](./tasks.json) against your target model and framework harness.
3. Add a new entry under `crossFrameworkSubmissions` in [results-v1.json](./results-v1.json) containing:
   - `framework`, `frameworkVersion`, `model`, `dateUTC`, `temperature`
   - `contextPackPath`, `contextPackTokens`, `contextPackSha256`
   - Per-task `0-shot` and `1-shot` compile, behavior, security, and leak-free outcomes
   - Link to the reproducible prompt/response transcript archive
4. Verify schema parity locally with `go test -v -count=1 ./bench/agent-bench` before opening your PR.

> **Integrity Policy:** Competitor slots default to `"status": "open_submission"`. Never estimate, extrapolate, or fabricate scores for unexecuted models or frameworks.
