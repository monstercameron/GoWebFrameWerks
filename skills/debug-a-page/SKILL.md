---
name: debug-a-page
description: One loop for "a page is broken": reproduce it in a managed browser, localize the cause with signals and causal traces, record it, decide whether it is browser-only or shared logic, step through the shared case, lock it in as a test, then clean up. Uses the fw MCP tools in that order.
---

# Debug a page

Use this when a page renders wrong, reacts late, or fails in a way the code does not explain. The loop is: reproduce, localize, record, decide the layer, step, lock in, clean up. Do not skip to editing code before step 2 has named a signal, an owner, or a route.

Every tool below is an MCP tool of `fw mcp`. Pass `sessionId` from `fw_browser_open` when more than one browser is active. Write tools need a lease: call `fw_lease_acquire {holder, reason}` first, pass its `leaseId`, and call `fw_lease_release` at the end. Read tools need no lease.

## 0. Preflight

- `fw_session_list` and `fw_browser_list`: see what is already open. Reuse a session; do not open a second browser for the same page.
- `fw_server_log {lines}`: the dev server's own log. A compile error or a panic here explains many "the page is blank" reports before any browser step.
- Wrong turn: debugging the browser while the dev server is down or serving an old build. Check `fw_server_log` first.

## 1. Reproduce

1. `fw_browser_open {url, viewport?, locale?, colorScheme?}`. Success: a `sessionId` and the page is connected.
2. `fw_drive {actions: [...]}` to perform the user's steps. Actions take `type`, `ref` or `selector`, `text`, `key`, `url`, and `waitFor` items (`selectorVisible`, `textPresent`, `signalEquals`, `networkIdle`, `consoleMatch`). Success: the symptom appears after the steps.
3. `fw_wait_for {condition, selector|text|key|value|quietMs|level|contains}` when the symptom is asynchronous. Do not sleep; wait on a condition.
4. `fw_console {level?, source?, since?}` and `fw_network {failed?, filter?, includeBodies?}` to read what the page logged and which requests failed. Keep the `lastSeq` cursor and pass it back as `since`.
5. `fw_snapshot` gives element `ref` IDs and the accessibility tree. Use the refs in the later calls.

Wrong turns: reproducing with a different viewport or locale than the report; reading only `fw_console` at `error` level and missing a `warn` from `source: "framework"`.

## 2. Localize

1. `fw_why {ref}` or `fw_why {selector}`: which signal, owner, and expression produced the element's current text or attribute. This is the first stop when the DOM value is wrong.
2. `fw_signal_list` and `fw_signal_get {key}`: the current value of each dev-keyed signal. Compare with what the UI shows. A signal that is right while the UI is wrong points at rendering; a signal that is wrong points upstream.
3. `fw_trace_causal`: the causal chain of signal writes and effects that led to the current state. Read it from the write that set the wrong value back to the user action. The cause is often an effect that writes a signal the symptom never mentions.
4. `fw_owner_tree` and `fw_component_tree {filter?}`: which component owns the element, and which components are mounted. `fw_component {name|ref|selector|ownerId, key?}` returns one component's HTML, accessibility subtree, and screenshot.
5. `fw_breaks {label?, since?}` after `fw_break_config {label, mode: "record"|"pause"|"off", condition?, hitLimit?}` when the code has `devtools.Break` points. `record` keeps snapshots and keeps running. Use `pause` only with a debugger attached.
6. `fw_probes {enable?, label?, since?}` after turning on probes with `enable: ["cart.*"]`. Probes record values at labelled points without stopping the page.
7. `fw_stack` for the current JavaScript and Go stack when the page is stopped at a break.

Wrong turns: reading the DOM for the cause when `fw_why` names the signal; chasing `fw_trace_causal` into a framework internal instead of the first application write that is wrong.

Stop localizing when you can name the signal key or the Go function that writes the wrong value, and the write's trigger.

## 3. Record

1. `fw_recording_start {label}` before the reproduction, or before `fw_drive` runs the steps again.
2. Reproduce once more with `fw_drive`.
3. `fw_recording_stop {recordingId}`. It returns a recording whose session can be replayed.
4. `fw_replay_inspect {path}` reads a saved `.fwreplay.json` and summarizes its steps. Use it to check the recording holds the steps you meant.

Wrong turns: recording after the bug already happened; forgetting that a recording that includes unrelated clicks is harder to shrink.

## 4. Decide browser-only or shared

Run the recorded session in both places:

- `fw_replay_run {path, target: "browser", sessionId, leaseId, stampHashes: true, withHTML: true}`: replays into the managed browser. If the bug reproduces here and not in testkit, the cause is in the browser layer (DOM, CSS, event order, storage).
- `fw_replay_run {path, target: "testkit", appFactory, imports, headless: true, stampHashes: true, withHTML: true}`: replays against the Go app in the headless harness. If the bug reproduces here, the cause is shared Go logic and the browser is irrelevant.

`stampHashes` returns the DOM hash of every step, and `withHTML` keeps each step's DOM so a divergence has a diff. `stopAtStep` replays a prefix.

Wrong turns: reading a passing testkit replay as "not a Go bug" when the testkit `appFactory` builds a different app than the one served.

## 5. Step through the shared case

When the bug is in shared Go code, use the Go debugger through the MCP tools:

1. `fw_debug_start {target: {test: {pkg, run}} | {replay: {file, appFactory, imports, pkg}}, breakpoints?}` returns a `debugSessionId`.
2. `fw_debug_break {id, file, line, condition?}` to add breakpoints. `fw_debug_clear {id, breakpointId}` removes them.
3. `fw_debug_continue {id}` runs to the next stop. `fw_debug_step {id, kind: "over"|"into"|"out"}` steps.
4. `fw_debug_state {id, frame?, depth?, stackDepth?}` shows locals, arguments, and goroutines at the stop.
5. `fw_debug_eval {id, expr, frame?}` evaluates a Go expression in the stopped frame.
6. `fw_debug_list` and `fw_debug_stop {id}` when finished. Always stop the session in step 7.

Wrong turns: setting a breakpoint on a line the test never reaches; evaluating side-effecting expressions.

## 6. Lock it in

1. `fw_replay_to_test {path, appFactory?, packageName?, testName?}` writes a regression test from the recording. Run it against the unfixed code first and confirm it fails.
2. Make the fix in the owning package.
3. `fw_test_run {lanes: ["unit"]}` or the lane that matches the change (see the `test-a-change` skill). On failure, `fw_test_failures {runId}` lists the artifacts (`failure.json`, `dom.html`, `session.fwreplay.json`).
4. Replay the recording again with `fw_replay_run` against the browser, so the fix is proven in the page as well as in the test.

If the regression test passes before the fix, it does not test the bug. Rewrite it.

## 7. Clean up

1. `fw_browser_close {sessionId, leaseId}` for each browser you opened.
2. `fw_debug_stop {id}` for each debug session.
3. `fw_recording_stop` for any recording still open.
4. Reset anything you changed in the page: `fw_emulate {reset: true}`, `fw_net_fault {clear: true}`, `fw_probes {disableAll: true}`, `fw_break_config {mode: "off"}`.
5. `fw_lease_release {leaseId}`.

Leaving a browser, debug session, or net fault rule running changes the next person's results. The agent-eval scoring counts leftovers.

## Other tools in the loop

- Performance: `fw_trace {actions?, durationMs?, cpuThrottle?, network?}` records a Chrome trace; `fw_cpu_profile` records a CPU profile; `fw_profile {actions?, topN?}` reads the scale profile counters; `fw_metrics` returns page metrics.
- Styles: `fw_styles {ref|selector, properties?, pseudo?}` explains computed styles and the rule that set them; `fw_css_coverage {routes?}` reports unused CSS per route.
- Network faults: `fw_net_fault {rules: [{rpc?, status?, body?, delayMs?, abort?, hang?, once?}], clear?}` injects failures; `fw_net_fault {clear: true}` removes them.
- Environment: `fw_emulate {colorScheme?, contrast?, locale?, timezone?, network?, cpuThrottle?, width?, height?, reset?}` and `fw_matrix {axes, checks?}` run the same check across many environment cells.
- Storage and identity: `fw_storage {area, op: "list"|"get"|"clear", key?}`, `fw_targets` for workers and frames, `fw_webauthn {op: "add"|"list"|"remove"|"setUserVerified"}` for passkey flows.
- Accessibility and crashes: `fw_a11y_audit {ref?}`, `fw_crash_report`, `fw_symbolicate {symFile, trace}` for a stripped Wasm stack.
- Signals: `fw_signal_set {key, value}` changes a signal to test a hypothesis; it needs a lease.
