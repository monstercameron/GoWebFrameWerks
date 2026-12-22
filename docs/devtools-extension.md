# Chrome DevTools Extension: GoWebFrameWerks Panel and Recorder Export

The extension in `devtools-extension/` adds a **GoWebFrameWerks** panel to Chrome DevTools and a Recorder export for `.fwreplay.json`. It is a Manifest V3 extension with plain JavaScript: no bundler, no npm dependencies and no remote code. It needs no permissions.

It reads the same `window.__FW_DEVTOOLS__` object that the `fw mcp` tools read, so the panel and an agent see the same state. It works with any build made with `-tags fwdev`, with or without `fw dev`. A page without that build shows "No __FW_DEVTOOLS__ on this page" in the status line.

## Install (developer)

Build the store package, then load the folder it produces:

```sh
cd devtools-extension
npm run check
npm run pack          # writes dist/gowebframewerks-devtools.zip
```

Unzip it, open `chrome://extensions`, turn on **Developer mode**, choose **Load unpacked** and pick the unzipped folder. Open DevTools on a `-tags fwdev` page and use the **GoWebFrameWerks** tab.

To load the source folder directly, choose `devtools-extension/` instead. It also contains the tests, so the packed zip is the clean copy.

**Release artifact.** Each GitHub release built from a `v` tag attaches the same zip, `gowebframewerks-devtools-extension.zip`, next to the `fw` binaries. Its SHA-256 is in `SHA256SUMS.txt`, and it has a SLSA build attestation like the binaries. The extension version is the repository `VERSION`, and `npm run check` fails if they differ. The release job only packs the zip; it uploads nothing to a store.

The CI workflow `.github/workflows/devtools-extension.yml` runs the unit tests, the static checks and the real-Chrome tests on every pull request, then uploads the zip as the workflow artifact `gowebframewerks-devtools-extension`. CI publishes nothing and has no secrets.

**Chrome Web Store publishing is not automated.** It needs the owner's developer account and a listing, so a person uploads the artifact. The store listing also needs screenshots and a privacy statement: the extension collects nothing and makes no network requests.

## The panel

The panel is in the DevTools tab bar. Every view polls the page once a second, and **Pause** stops the polling.

- **Components.** The component tree with names, keys, route and source line. Selecting a component reveals its element in Elements. Selecting an element in Elements selects its component here. The details list the owner, kind, source link, the signals it reads, its effects and the causal events that name it or one of its reads.
- **Signals.** Every registered signal with its value. Only dev-keyed signals (`DevKey`) can be edited, as JSON. The write goes through the same `restoreSignals` path that `fw_signal_set` uses, so an int signal receives an int. A value of the wrong type is refused with a message. The component details also edit the dev-keyed signals a component reads.
- **Causality.** The causal ring as a timeline, oldest first. The checkbox turns on the Performance tracks (`__FW_DEVTOOLS__.perfTracks`), so the same events appear on the Chrome Performance timeline.
- **Breaks.** Break points from `devtools.Break` with an **off**, **record** or **pause** switch for each, and the recorded snapshots: fields, Go stack and the causal events around them.
- **Probes.** Enable and disable probe patterns such as `cart.*`, and read the probe records.

**Source links.** The component details link to the Go source with an editor template, set in the **Editor link** box in the header. The default is `vscode://file/{file}:{line}`. `{file}` is the path as the framework recorded it, and `{line}` is the line. The template is kept in the panel's own storage, not in `fw.json`. Allowed schemes are `vscode`, `vscode-insiders`, `cursor` and `zed`. Any other scheme, a path with `..`, or a template with whitespace gets no link, and the location is shown as text.

## Async stacks

With `-tags fwdev`, the framework's scheduled work runs inside `console.createTask` tasks. The task is created where the work is scheduled and runs when it fires, so DevTools shows who scheduled it. These tasks are labelled:

- `event:<type>` for an event handler, run at once;
- `event:<type>` for a debounced or throttled handler, created by the event and run when its timer fires;
- `effect` for an `rx.Effect`, run at once;
- `rpc:awaitPromise` for the completion of an RPC `fetch`, created when the request is sent and run when the browser settles it.

A task created inside another records the outer task as its async parent. For example, an effect's timer that a click caused shows, in its async stack, `setTimeout`, then `effect`, then `event:click`. A debounced handler's timer shows `setTimeout`, then `event:click`. An RPC completion shows `setTimeout`, then `rpc:awaitPromise`, then the click that made the request.

- Without `-tags fwdev` the wrapping is compiled out: the hook is a constant false in an `if`, so production and default wasm builds have the same bytes as before. `scripts/ci prodbytes` and `scripts/ci wasm-deps` pass. A probe program that imports `app`, `rpc` and `rx` gives the same production size as the previous commit (3,620,580 bytes) and a default size one byte smaller (3,661,450 against 3,661,451). The bytes are not identical: the edited source moves line numbers, which the binary records, and one blank line added to `rx/timers.go` alone changes 43 bytes at the same size. So byte identity with the previous commit is not met, and the claim that it is should not be relied on.
- Chrome's `console.createTask` is feature-detected. Where it is missing, the handler runs directly.
- Setting `window.__FW_ASYNC_STACKS = false` before the app starts turns the wrapping off, so you can compare with and without.
- Only the non-blocking part of an RPC completion runs in its task: the send to the waiting goroutine. The wait for the response is outside it, so a request that never settles does not block the page. The browser test `a pending RPC does not stop the page` checks this.
- `rx` timers (`After`, debounce, throttle, `Debouncer`, `Throttler`) and the RPC batch flush timer are wrapped the same way as the event timers. `app/after.go` is native-only (`//go:build !js || !wasm`), so it runs on the server and has no browser async stack.
- `web/scheduler`, the Resource and Action goroutines in `rx/async.go`, and the RPC upload and subscription paths are **not** wrapped.
- A timer a page script creates inside an effect is covered, because it is created inside the effect's task.

The browser tests `devtools-extension/test/e2e/async-stacks.e2e.test.mjs` prove each chain with the Debugger domain (`Debugger.setAsyncCallStackDepth`) on an exception thrown by a probe timer: the effect, the debounced timer and the RPC completion each list their scheduling task. With the hooks turned off, the three chain tests fail, and the pending-RPC test still passes. Every wait is bounded (20 seconds). Run that negative check with `FW_ASYNC_HOOKS_OFF=1`, through `gw env` so the variable is not dropped.

**Cost (headless Chrome, `devtools-extension/test/bench/async-cost.mjs`).** Measured with DevTools **closed** (headless, no DevTools panel or window open). Per click of a fixture button whose handler and effect run in the tasks, with the probe timer replaced by a no-op. The latest run, after the console lookup was cached, gave a median of 359 µs per click with the hooks on and 290 µs off, over 5 rounds (rounds on: 345 to 402 µs; off: 279 to 329 µs). The rounds overlap, so the difference is roughly 0.05 to 0.07 ms per click on this machine. Earlier runs on a more loaded machine gave 1119 µs on and 562 µs off (5 rounds) and 1402 µs on and 962 µs off (9 rounds), a gap of 0.4 to 0.6 ms. Those figures are older and do not reflect the current code.

With DevTools closed the cost is paid, because `createTask` records a stack for each task, so it is not free. The reduction made here: the console object is looked up once and cached, so each task only reads the page flag and calls `createTask`. Further reduction is not planned: removing the stack capture would remove the feature.

**Custom Performance tracks.** The tracks are emitted by `emitPerfToChrome`, which calls `console.timeStamp` with track arguments and then `performance.measure`. Per span, median of 5 rounds:

| Call | Idle | With Chrome tracing running |
| --- | --- | --- |
| Full path, `__FW_DEVTOOLS__.traceSpan` (what the app calls) | 181 µs | 135 µs |
| `console.timeStamp` alone | 0.085 µs | 1.4 µs |
| `performance.measure` alone | 2.4 µs | 2.3 µs |

The 9-round rerun gave 271, 240, 0.095, 1.7 and 3.2 µs. `timeStamp` is cheaper per call, but the full path costs 100 times more, and most of that is on the Go side, not in either browser call. Moving the tracks would save about 2 µs of roughly 180 µs per span and would drop the `performance.measure` entries that the tracks also create. So the tracks are **not moved**. The Go-side cost of the span path is a separate question, and it is not explained here.

## Recorder export (`.fwreplay.json`)

The extension registers a Recorder export plugin named **GoWebFrameWerks replay** (media type `application/vnd.gowebframewerks.fwreplay+json`). In the Recorder panel, choose the export format and save the file.

The export maps Chrome Recorder steps to `replay.Session` (formatVersion 1):

| Recorder step | Replay step | Notes |
| --- | --- | --- |
| `navigate` | `navigate` with `target` | An absolute URL keeps only its path, query and hash. The first one becomes `initialURL`. |
| `click`, `doubleClick` | `click` with `selector` | The first CSS candidate. `aria/`, `text/`, `xpath/` and `pierce/` candidates are skipped. |
| `change` | `input` with `selector` and `value` | |
| `submit` | `submit` with `selector` | |

Every other step, such as `setViewport`, `keyDown`, `hover`, `scroll` and `waitForElement`, is **not exported**. The converter reports it in `skipped` with the reason, and the export does not guess. A click with no CSS candidate is also skipped, so the replay can differ from the recording in those steps. Check the step list before relying on an export.

Replay the file with the CLI, which needs no browser:

```sh
fw replay run path/to/recording.fwreplay.json --app-factory "mypkg.NewApp()" --import example.com/mod/mypkg
```

The browser target, `fw replay run --session <id>` or `fw_replay_run` with a `sessionId`, plays the same file in a managed browser. The plugin defines no replay method, so the Recorder shows no Replay button for it, and it defines no `stringifySection`, which is not part of the Recorder extension API. The unit test `test/unit/devtools.test.mjs` loads `devtools.js` with a stubbed `chrome` and checks the registration arguments, the media type and that no `replay` is defined. Replay the saved file with `fw replay run`, which checks each step's DOM hash, as above.

## Security

- The panel renders page data with `textContent` only. There is no `innerHTML`, `outerHTML`, `insertAdjacentHTML` or `document.write`, and the static check fails the build if one appears.
- Every expression sent to `inspectedWindow.eval` is built from a fixed body. The only values in it are numbers, and strings and booleans that pass through `JSON.stringify`, so page data is never run as code. Each body returns a JSON string, which the panel parses.
- The manifest asks for **no permissions** and no host permissions. Its CSP is `default-src 'none'; script-src 'self'; style-src 'self'; object-src 'none'`, with no inline script, no eval and no remote source.
- Source links use an allowlist of editor schemes, and the file path is percent-encoded per segment.
- The panel runs in the page's main world, through the same `window.__FW_DEVTOOLS__` the MCP tools call. A page can lie to the panel, as it can to its own console; the panel only shows what the page returns.

## Testing

Run from `devtools-extension/`:

```sh
npm test                                         # unit tests, node:test, no dependencies
npm run check                                    # manifest, CSP, sinks, remote code, parse
node --test test/e2e/replay-run.e2e.test.mjs     # builds fw, runs fw replay run on the export
FW_CHROME=/usr/bin/google-chrome node --test test/e2e/panel.e2e.test.mjs
```

The real-Chrome test loads the staged extension with `Extensions.loadUnpacked` over `--remote-debugging-pipe` and `--enable-unsafe-extension-debugging`, in a temporary profile. The inspected page is a `-tags fwdev` fixture (`devtools-extension/test/fixture`), with a dev-keyed counter, an unkeyed signal, a keyed list of named rows, a component named with markup, a `devtools.Break` and a `devtools.Probe`.

What is mocked, stated exactly: the only mock is `window.chrome.devtools` in the panel page, injected before the page loads. Its `inspectedWindow.eval` forwards each expression to the fixture over CDP `Runtime.evaluate` with the command-line API, so `$0` and `inspect()` are real. `panels.elements.onSelectionChanged` fires when the test calls the mock, after the test sets `$0` with `DOM.setInspectedNode`. The Recorder API is a stub: the export is tested by converting the recording in the unit tests and by running the result through `fw replay run`. Clicks are DOM `click()` calls, not mouse events.

## Not done

- **Async stacks for `web/scheduler`, `rx/async.go` goroutines, and RPC upload and subscription paths.** Only the timers and the RPC completion listed under Async stacks are wrapped.
- **Go language plugin for Sources (left out on purpose).** The Go line table maps Wasm offsets to Go lines
  (see [Wasm line mapping](wasm-line-mapping.md)), but only per block, and it holds no variable names or locations. A
  plugin would have to parse the module again in JavaScript, and its breakpoints and stepping show only in the DevTools
  window, which the browser tests cannot open. For Go breakpoints use `fw_wasm_debug`, which uses the same mapping and is
  tested in Chrome, or `fw debug` on a native replay.
- **Causality per component.** The causal ring is not tagged by owner, so the details match events by component name or read key.
- **Editor settings from `fw.json`.** The editor template is stored in the panel.
