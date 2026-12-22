---
name: test-a-change
description: Which test lanes to run for which kind of change, how to start them with fw_test_run, and how to read the failure artifacts that fw_test_failures returns. Use before declaring any change done.
---

# Test a change

Run the lanes that match what you changed, read the artifacts for every failure, and report the lane names you ran. A green `go test ./...` alone does not cover browser, Wasm, or hydration behaviour.

## Start a run

- `fw_test_run {lanes?: [...], async?: true}` runs test lanes. The lane names are `unit`, `race`, `wasm`, `tinygo`, `hydration`, `browser`, and `perf`. Without `lanes`, only `unit` runs, so name every lane the change needs.
- `browser` and `perf` run in managed browsers of the running dev server. They fail without one: start `fw dev` and open a session with `fw_browser_open` first.
- With `async: true` the call returns a job. Poll `fw_job_status {jobId}`; cancel with `fw_job_cancel {jobId}`.
- The result includes `runId` and `artifactDir`.

Wrong turns: running only `unit` for a change to a Wasm-only file; running `browser` without a dev server and reading the failure as a product bug.

## Pick the lanes

| Change | Lanes |
| --- | --- |
| Pure Go logic in a package with native tests (`rx`, `router`, `rpc`, `validate`) | `unit`, then `race` if it touches goroutines, owners, or shared state |
| Code under `h`, `app`, `css`, `web/*` that runs in the browser | `unit`, `wasm`, and `browser` if the page behaviour changed |
| SSR output, hydration, or the render-mode split | `unit`, `hydration` |
| Anything that claims tinygo support | `tinygo` |
| A change that could move a benchmark or bundle size | `perf`, and `fw_size_analyze` (see below) |
| Docs, error-code text, or CLI help only | `unit` plus `fw_doclint`; the docs-snippets test for any `go` sample |

For a change to `fw` itself (`cmd/fw`), run `gw go test ./internal/mcpserver ./internal/tools` in `cmd/fw` and the lanes that exercise the change. Commands are listed in the repository's AGENTS.md.

## Read the failure

1. `fw_test_failures {runId}` lists the artifacts for a run.
2. For a failing testkit test, read in this order:
   - `failure.json`: the test name, the assertion, and the stack.
   - `dom.html`: the DOM at the failure point. Compare the element the assertion named.
   - `session.fwreplay.json`: the recorded steps. Feed it to `fw_replay_inspect {path}` or `fw_replay_run {path, target: "testkit", stampHashes: true, withHTML: true}` to find the first step whose DOM hash diverges.
3. For a browser lane failure, `fw_console {level: "error"}` and `fw_network {failed: true}` on the session that ran it.
4. A failure that only appears in one lane is usually a build-tag or environment problem. Check the lane's build constraints before editing the code under test.

Do not weaken, skip, or delete a test to get green. If a test is wrong, say so and explain why.

## Size and performance changes

- `fw_size_analyze {wasmPath?, page?, async?}` reports Wasm size, heavy imports, and the CSS split by source. Pass `page` for the CSS split.
- `fw_budget_check {sizeBudgetBytes?, interactionBudgetMs?, wasmPath?, reportPath?}` checks the numbers against the budget.
- `fw_cpu_profile` and `fw_trace` for a page-level regression; they need a managed browser.

## Report

Name in the final message: the lanes run, the `runId` of each run, the result per lane, and any artifact you read for a failure. Report a lane you did not run as not run.
