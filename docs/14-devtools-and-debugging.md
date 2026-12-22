# 14 — Chrome DevTools, Replay & Debugging Guide

GoWebFrameWerks gives you full browser-native debugging, stripped-Wasm crash symbolication, and deterministic bug-report replay — with **zero bytes of debug overhead** in default and production builds.

---

## 1. Enabling `-tags fwdev` (Zero Cost in Production)

Package `devtools` (`github.com/monstercameron/GoWebFrameWerks/devtools`) uses build-tag separation:

- **Default and `-tags production` builds (`!fwdev`):** Every function in `devtools` (`Install`, `Memory`, `TraceSpan`, `TraceMarker`, `Signals`, etc.) compiles to an empty inlineable no-op contributing **0 bytes** to your production `.wasm`.
- **Development builds (`-tags fwdev`, enabled automatically by `fw dev`):** Wiring `app.WithOnMount(devtools.Install)` installs Chrome Performance custom tracks, Console custom formatters, and the `window.__FW_DEVTOOLS__` inspector bridge.
- **Recovered panics in development builds:** A panic recovered from an event handler or a render shows in the dev overlay (`#fw-dev-runtime-overlay`) with its FW code, its headline and the hint, as well as in the console. A handler that calls `sig.Get(nil)` stops at that call, so the writes before it have already committed; read with `sig.Peek()` or `sig.Get(rx.Untracked())` in handlers. Production builds show nothing extra. The overlay shows whether or not the app registers `app.WithOnError`.

```go
package debugguide

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func CounterView(ctx context.Context) h.Node {
	// .DevKey registers this signal in __FW_DEVTOOLS__.signals() under -tags fwdev.
	// Without a DevKey, the signal is still listed, under its file:line.
	count := rx.New(0).DevKey("counter.value")
	return h.Main(
		h.P(h.T("Count: "), h.Span(h.TextInt(count.Get))),
		h.Button(
			h.Type("button"),
			h.Click(func() {
				start := devtools.NowMs()
				count.Update(func(n int) int { return n + 1 })
				devtools.TraceSpan("User", "counter.increment", "primary", start, "clicked +1")
			}),
			h.T("+1"),
		),
	)
}

func BootClient() {
	// Safe to leave in production code: compiles to 0 bytes without -tags fwdev.
	_ = app.Mount("#app", CounterView, app.WithOnMount(devtools.Install))
}
```

To build a standalone Wasm bundle with DevTools hooks enabled manually:

```bash
GOOS=js GOARCH=wasm go build -tags fwdev -o dist/app.wasm ./client
```

---

## 2. Chrome Performance Panel Custom Tracks (`GoWebFrameWerks`)

When built with `-tags fwdev`, GoWebFrameWerks emits Chrome User Timing `devtools` track entries grouped under **`GoWebFrameWerks`** (`devtools.TrackGroup`):

1. Open **Chrome DevTools -> Performance** and click **Record**.
2. Interact with your application and stop recording.
3. Expand the **`GoWebFrameWerks`** track group to inspect:
   - Reactive flush spans and causal update durations
   - Mount and SSR hydration spans
   - Parallel worker dispatches
   - Go GC pause markers alongside Blink layout/paint frames
   - Any custom app spans (`devtools.TraceSpan`) or markers (`devtools.TraceMarker`)

Toggle Chrome Performance track emission at runtime without rebuilding via `devtools.SetPerfTracksEnabled(false)` or `__FW_DEVTOOLS__.perfTracks(false)`.

---

## 3. Custom Console Formatters (`window.devtoolsFormatters`)

`devtools.Install` registers a custom object formatter on `window.devtoolsFormatters` that pretty-prints GoWebFrameWerks objects (`fw.signal`, `fw.owner`, `fw.span`, `fw.memory`) with color-coded badges and expandable trees directly in Chrome's Console.

**One-time Chrome setup:**
1. Open Chrome DevTools -> **Settings (gear icon)** -> **Preferences**.
2. Under **Console**, check **Enable custom formatters**.

Once enabled, logging the output of `__FW_DEVTOOLS__.inspect($0)`, `__FW_DEVTOOLS__.signals()`, or `__FW_DEVTOOLS__.memory()` renders structured GoWebFrameWerks cards instead of raw JS objects.

---

## 4. `window.__FW_DEVTOOLS__` Console Reference

Run these helpers directly in the Chrome DevTools Console while running `fw dev` or `-tags fwdev`:

| Console Command | What It Does |
| --- | --- |
| `__FW_DEVTOOLS__.inspect($0)` | Inspects the DOM element currently selected in Chrome's **Elements** panel (`$0`), showing its owning `*rx.Owner` ID, parent ID, binding count, and registered signals. |
| `__FW_DEVTOOLS__.memory()` | Returns a live Go runtime + Wasm linear memory snapshot (`heapAllocBytes`, `heapSysBytes`, `heapObjects`, `wasmLinearBytes`, `numGC`, `lastGCPauseUs`, `goroutines`). |
| `__FW_DEVTOOLS__.traceUpdates(true)` | Flashes a visual highlight overlay on every DOM node mutated by a reactive binding (pass `false` to disable). |
| `__FW_DEVTOOLS__.signals()` | Lists every signal of a `-tags fwdev` build, sorted by key with type tag and current value. A signal with `.DevKey("...")` is listed under that name. A signal without one is listed under its creation site, such as `ui/app.go:16`, with `auto: true`; a DevKey replaces the automatic name. |
| `__FW_DEVTOOLS__.setSignal("counter.value", 42)` | Mutates a signal live from the Console, by DevKey or by automatic name, to test edge states immediately. Dev builds only. |
| `__FW_DEVTOOLS__.causalTrace()` | Prints the recent reactive causal transaction ring buffer (which signal write triggered which memo/effect). |
| `__FW_DEVTOOLS__.perfTrace()` | Returns recorded `PerfSpan` entries from the ring buffer (clear with `__FW_DEVTOOLS__.resetPerfTrace()`). |
| `__FW_DEVTOOLS__.highlight($0)` | Briefly outlines a DOM element in the viewport. |
| `__FW_DEVTOOLS__.lastError()` | Returns the most recent structured error envelope captured by the runtime. |
| `__FW_DEVTOOLS__.help()` | Prints a quick summary of all available inspector methods. |

**The in-page overlay.** `Ctrl+Shift+D` in a `-tags fwdev` page, or `__FW_DEVTOOLS__.toggleOverlay()`, opens an overlay in any browser. **Signals** shows live values and edits the ones named with `DevKey`. **Tree** lists the components with their source lines and outlines the one you point at. **Why** explains the last update of the component you select there. Profiler, Scale, Lifetimes and Stores follow. See [the dev overlay](devtools-extension.md#the-dev-overlay-without-an-extension).

**Automatic names in `fw_signal_list`.** The MCP server reads the project source and adds the variable or struct field to each automatic name, such as `ui/home.go:95 menuOpen`, `ui/home.go:96 s.open` or `ui/home.go:97 title`. A second signal created on the same line is `ui/home.go:97#2`, and so on in evaluation order. `fw_signal_get` and `fw_signal_set` accept the listed name or the location alone. A name stays the same across reloads as long as the source line does not move. The location is shown without a variable name when the source does not say it for certain: the signal is not assigned to a name (an argument, a return value, a slice or map element), two calls on the line belong to different statements, or two files of the project end in the same `dir/file.go`. There is one entry per call, holding the newest signal, so signals made in a loop or in list rows do not add entries. The browser console API lists the location alone.

**Component identity and `FW_DEV_COMPONENTS`.** `__FW_DEVTOOLS__.components()`, `__FW_DEVTOOLS__.component(id)` and the `fw mcp` tools `fw_component_tree`, `fw_component` and `fw_highlight` name each component by its function, source line and row key, and mark its root elements with `data-fw-owner`. A page built with `-tags fwdev` always does this. A native server renderer does it only when `FW_DEV_COMPONENTS=1`, which `fw dev` sets on the SSR server it starts so that the first HTML already carries the attribute. Without it, tests and other native processes built with `-tags fwdev` render the same HTML as any other build. Set it yourself only if you run a `-tags fwdev` server without `fw dev`. `fw_highlight` in a managed browser draws its outline with the CDP Overlay domain, painted above the page, so the page's DOM is not changed; a person's tab keeps a DOM outline. The outline is the union of the component's root boxes, because Overlay draws one rectangle per call. A component is only named when its function is a component: a plain function call such as `CartRow(ctx, item)` made inside another component has no owner of its own, so it does not appear as a component in the tree. Give such a function its own name with `rx.DevName(ctx, "CartRow")` as its first statement, which is the same name the inspector then lists.

**Network faults and WebSocket frames (managed browsers).** In a browser started with `fw_browser_open`, these `fw mcp` tools make the network misbehave so error paths run in a real page:

| Tool | What It Does |
| --- | --- |
| `fw_net_fault` with `rules` | Matches requests by `url` (substring or `*` glob) or `rpc` (procedure name) and answers with `status` (plus optional `body` and `headers`), `abort`s, `hang`s or delays them (`delayMs`), limited by `once` or `times`. `body` is JSON. `bodyBase64` is the exact bytes of a typed codec's binary output, sent as `application/octet-stream`: encode the value with the app's codec, then base64 it. `clear` removes every rule; with no argument it reports rules and hit counts. |
| `fw_net_fault` with `closeSockets` | Closes open WebSockets with code 1000 or 3000-4999. `url` matches like a rule's URL. `method` closes the socket that carried a gRPC-WS call of that method, found from the frames the dev server recorded; it cannot be combined with `url`, and matching no socket fails with `FW-NETFAULT-NO-SOCKET`. |
| `fw_offline` | Emulates going offline and back: new requests fail and the page gets `offline` and `online` events. |
| `fw_network` | Lists each WebSocket's newest 200 frames with direction and size, and for gRPC-WS v1 the frame type, stream ID and method. Payloads need `includeBodies`, are redacted, and binary ones appear only when they are JSON. |

For example, `{"rules":[{"rpc":"flaky","status":503,"times":2}]}` shows a query's `rpc.WithRetry` policy succeeding on the third attempt. Faults end with the browser session. Batched calls (`/_rpc/batch`), individual WebSocket frames and requests a service worker makes cannot be faulted, and `rpc` streams on `js/wasm` do not reconnect by themselves, so an app resumes from its own cursor. Tabs a person opened fail with `FW-BROWSER-NOT-MANAGED`.

**Accessibility.** In a managed browser (`fw_browser_open`), `fw_snapshot` returns Chrome's own accessibility tree (`source: "chrome"`); a tab a person opened gets a tree the page builds from tags and attributes (`source: "page"`), whose names leave out hidden text as Chrome's do. `fw_a11y_audit` `{sessionId, ref?}` needs a managed browser and reports low contrast, missing names, broken ARIA and label references, widgets the keyboard cannot reach, focusable elements under `aria-hidden`, duplicate IDs, the Tab order and focus traps, each with its ref, component and source line. It audits the current media state, so run it once per theme. It presses Tab, and Escape when focus loops. Contrast is computed from CSS colours, so text over a background image is not checked.

**Performance recording (managed browsers).** These `fw mcp` tools record a browser started with `fw_browser_open` through the DevTools protocol:

| Tool | What It Does |
| --- | --- |
| `fw_trace` | Records a Chrome trace while running optional `fw_drive` `actions`. Writes `.fw/traces/run-*.json`, which the Performance panel opens, and returns long animation frames and long tasks with the reactive flush or event handler inside them, layout, style recalculation, paint, layout shifts, GC and the `GoWebFrameWerks` track spans. A dev build records an `Events` span such as `on:click` (`button#save`) around each handler and the flush it causes. The saved file is checked against the Trace Event Format that the Performance panel reads (a `traceEvents` array, and each event with a name, a known phase, a finite `ts`, integer `pid` and `tid`, and the `dur`, `id` or `args` its phase needs), and an invalid trace fails the call. |
| `fw_cpu_profile` | Samples the CPU while running optional `actions`. Writes `.fw/profiles/run-*.pb.gz` for `go tool pprof` and returns the top functions by self time (`top`) and the application's own by total time (`appTop`), with Go names for Wasm frames, and the Go `file` and `line` of each Wasm function when the module's line table can be read. In the browser runs checked, Chrome reported each Wasm sample at the function's start, so the line is the function's declaration line. If the module cannot be read (for example a Go release the line table does not support), the answer keeps the names and says why in `warnings`. Web Workers are not sampled. |
| `fw_wasm_debug` | Breaks at a Go source line (`file`, `line`) in a managed browser's Go Wasm code, runs optional `actions`, waits up to `timeoutMs` for the pause, and returns the Go stack at it (`stack`, innermost first, with `file:line`). `step` then steps that many Go lines (`stepInto` enters calls), and `memory` `{addr, len}` returns up to 4096 bytes of raw, unredacted page memory. It removes the breakpoints and resumes the page before it returns. Lines are block-granular except at calls, and it does not read variables; see [wasm-line-mapping.md](wasm-line-mapping.md) for the precision. |
| `fw_metrics` | Returns LCP, FCP, TTFB, CLS and INP (after trusted input such as `fw_drive`) with `Performance.getMetrics` values. |

To find why an interaction is slow, run `fw_trace` with the click as an action and read `longFrames[].causes`, then `fw_cpu_profile` with the same action and read `appTop`. `fw_trace` and `fw_cpu_profile` also take `cpuThrottle` (1 to 100) and `network` (the `fw_emulate` presets such as `slow-3g`) for the length of the recording; afterwards the page is back to what `fw_emulate` and `fw_offline` have in force. The newest 20 files of each kind are kept. `fw_profile` is the separate reactive view: watcher recompute timings and `KeyedList.All` copies. Tabs a person opened fail with `FW-BROWSER-NOT-MANAGED`.

**Styles and CSS coverage (managed browsers).** `fw_styles` `{sessionId, ref | selector | ownerId, properties?, pseudo?}` answers why an element looks as it does: for each property the computed value, the winning rule with its `@layer`, selector and the Go `file:line` of the `css.Style`, `css.When` or global rule that wrote it, the rules it overrode, and each `var(--...)` it resolved through with the source of that token. `pseudo` forces `hover`, `focus`, `focus-visible`, `focus-within`, `active` or `checked` for that call only. `fw_css_coverage` `{sessionId, routes?}` visits the routes and lists the `css.Style` values no element took, and global rules that match nothing, with their source; rules that only wait for a state or media condition are listed apart as `neverApplied`. It sees the styles the app has compiled, so a style built inside a function that never ran is not listed. Go sources need a `-tags fwdev` build (`fw dev` does this); a production build records nothing. A bare rule such as `css.Color("red")` passed straight to an element has no source of its own.

---

### Managed browsers, capture and pause points

`fw dev` can own headless Chrome or Edge sessions, so no person has to keep a tab open. Start one with `fw_browser_open`, `fw browser open` or `fw dev --browser`, and set `FW_CHROME` if `fw` does not find a browser. The session ID works with every live tool.

- `fw_console` and `fw_network` read Go output and panics, uncaught errors, CSP violations, `FW-*` warnings and redacted fetch and RPC traffic. `fw_wait_for` waits for a selector, a text, a signal value, an idle network or a console entry. `fw_screenshot` captures a PNG.
- `fw_drive` sends trusted input through the browser: click, hover, drag, tap, swipe, wheel, typing with IME composition and key chords. A covered target is reported and not sent. A tab a person opened keeps the in-page driver and the result says `trusted:false`.
- `fw_emulate` sets viewport, color scheme, contrast, forced colors, reduced motion, locale, timezone, CPU and network throttling and vision deficiencies; `reset` restores them. `fw_matrix` runs these checks over a grid of environments and writes screenshots under `.fw/matrix`: `screenshot` (the page), `overflow` (horizontal scroll and the elements that cause it), `console` (errors, warnings and CSP violations), `text` (clipped text, and i18n keys that have no message in the cell's locale, read from the dev build's warning), `layoutShift` (the layout shift while the page loads; needs a reload), and `a11y` (the `fw_a11y_audit` findings). `components` names `fw_component` components; each cell keeps a cropped PNG of every one the page has and reports one it lacks. The default grid is the AGENTS.md set, 48 cells, and the default checks are screenshot, overflow and console. Measured locally against a small fixture page on a loaded arm64 Linux machine: about 20 seconds with the default checks and 23 seconds with every check; CI hardware is not measured yet, and `fw test --lane matrix` prints its own duration so the first CI run records it. `fw test --lane matrix` runs the grid against the running dev server with `dev.matrix` from fw.json (axes, checks, url, baseline, timeoutMs). A finding that the baseline (`matrix-baseline.json` unless `dev.matrix.baseline` names another file) does not list fails the lane. The lane never writes the baseline; copy a run's findings into it to accept them.

To run the matrix in CI, a consumer repository needs its app served by `fw dev`, which keeps running while the lane reads its managed browser through `.fw/dev.json`:

```sh
fw dev &                       # the dev server; wait until .fw/dev.json exists
fw test --lane matrix          # exit 0 when every finding is in matrix-baseline.json
kill "$(cat .fw/dev.json | sed -n 's/.*"pid": *\([0-9]*\).*/\1/p')"   # stop the dev server
```

Commit matrix-baseline.json next to fw.json. The lane's info line reports the run's duration and the machine it ran on, which is how a CI run records the time budget.

Mark a place in Go that you want to look at without rebuilding each time:

```go
func addToCart(qty int, total float64) {
	devtools.Break("cart.add", devtools.Int("qty", qty))
	devtools.Probe("cart.total", devtools.Float("total", total))
}
```

`Break` records the fields, the Go stack, the owner chain, dev-keyed signals and recent causal events, and the page keeps running. `fw_breaks` reads the snapshots; `fw_break_config` turns a label off, to record or to pause, with an optional condition such as `qty > 1`. With no `fw_break_config`, a `Break` in a person's tab records the snapshot and runs a `debugger` statement, so Chrome pauses there when DevTools is open, and the page keeps running when it is closed. In a managed agent session (`fw_browser_open`) an unconfigured `Break` records only and never pauses. An explicit mode keeps its meaning: `record` never pauses, and `pause` pauses in every session, including managed ones, so use it only for a person's own debugging. A `Break` or `Probe` belongs in the code under test, not in a `_test.go` helper; `fw vet` reports `FW-VET-DEVTOOLS-TEST` for one. `Probe` records only while `fw_probes` has enabled a matching label. `fw_stack` returns the goroutine stacks. All of this compiles to nothing without `-tags fwdev`, field values pass the `fwlog` redaction rules, and it covers the page only, not Web Workers.

On macOS a force-killed `fw` leaves the app server running; a normal exit stops it.

### Step debugging with Delve

Install Delve with `go install github.com/go-delve/delve/cmd/dlv@latest`. Delve does not support `windows/arm64`.

```bash
# Stop at a line in one test.
fw debug test ./cart -run TestAdd --break cart/cart.go:19

# Step through a recorded bug report, and add a VS Code launch entry.
fw debug replay bug.fwreplay.json --app-factory "newApp()" --vscode
```

Agents use `fw_debug_start`, `fw_debug_break`, `fw_debug_continue`, `fw_debug_step`, `fw_debug_state` and `fw_debug_eval`. `fw_debug_eval` is read-only: it refuses function calls other than `len`, `cap` and predeclared conversions.

### Workers, tabs, storage, permissions and passkeys

In managed browsers, Web Workers (including the `parallel` pool) and service workers are attached automatically: their console output and requests carry a `target` label such as `worker-1`.

| Tool | What it does |
| --- | --- |
| `fw_targets` | Lists the session's pages, iframes, workers and service workers with their labels. |
| `fw_browser_open` with `sameContext` | Opens a second tab that shares cookies and storage, for cross-tab tests. Closing the first session closes its tabs. |
| `fw_storage` | `list`, `get` or `clear` for `localStorage`, `sessionStorage`, `indexedDB`, `cacheStorage`, `cookies` and `serviceWorkers`. Values are redacted like `fw_network`; cookie values need `includeValues`. |
| `fw_permissions` | Grants or denies `geolocation`, `notifications`, `camera`, `microphone`, `clipboard`, `midi` and `persistent-storage`, and emulates `geolocation` and `orientation`. `reset` undoes it. |
| `fw_webauthn` | Adds a virtual passkey authenticator, lists its credentials without private keys, makes verification fail with `userVerified: false`, and removes it. `prf` on `add` picks when it answers the WebAuthn prf extension: `none` (default), `signin` (results only at sign-in) or `create` (also at creation). Open the app on `http://localhost:<port>/`: passkeys refuse IP addresses. |

Everything these tools change ends with the session. Tabs a person opened fail with `FW-BROWSER-NOT-MANAGED`. `fw_stack`, `fw_breaks` and `fw_probes` still cover the page only, not workers.

## 5. Symbolicating Stripped Production Wasm Panics (`fw symbolicate`)

Production Wasm binaries built with `-ldflags="-s -w"` (and `wasm-opt`) lose the `name` section that holds Go function names (about 35 KB on a small probe module), turning browser panic traces into raw Wasm function indices (`wasm-function[1482]:0x4a2f1`).

Keep the unstripped binary or symbol map emitted by `fw release` in your CI artifact store (never deploy the symbol map publicly), and translate any user crash stack back to exact Go `package.Func` and `file.go:line` frames with `fw symbolicate`:

```bash
# Symbolicate from a saved stack trace file using an unstripped .wasm or .sym file:
fw symbolicate --wasm dist/app.unstripped.wasm --stack crash.txt

# Or pass a generated symbol map with --sym and emit structured JSON:
fw symbolicate --sym dist/app.wasm.sym --stack crash.txt --json

# Or pipe the browser console stack trace via stdin:
cat crash.txt | fw symbolicate --sym dist/app.wasm.sym
```

---

## 6. Scale Profile Overlay, `fw soak` & Chrome DevTools Wasm Debugging Limits (`DX-2`)

### Scale Profile (`devtools.ScaleProfile()` & Overlay **Scale** Tab)

Under `-tags fwdev` (zero bytes and zero allocations in `-tags production`), GoWebFrameWerks tracks the two most common large-app performance traps automatically:

- **Full-list `KeyedList.All(t)` copies:** counts how many times each `KeyedList` copied its full backing slice and how many total rows were copied, pointing straight at hot watchers that should switch to `list.ContentVersion(t) + list.At(rx.Untracked(), i)` or `rx.NewDerivedList`.
- **Slow watcher/memo recomputes (`>= 0.5 ms` or `DevKey`-named):** records run count, total time, and worst-case `maxMs` per reactive computation.

Inspect the live Scale Profile either in the in-page DevTools overlay (**Scale** tab) or from the browser console:

```js
window.__FW_DEVTOOLS__.scaleProfile();
window.__FW_DEVTOOLS__.resetScaleProfile();
```

### Browser Test Harness & Randomized Soak Testing (`fw test --browser` & `fw soak`)

- **`fw test --browser --url http://127.0.0.1:8080 --script tests/browser/app.test.mjs`**: preloads the bundled browser harness (`seed`, `waitForStable`, `createErrorCollector`, `collectMetrics`) so browser tests invoke `app.Expose(...)` hooks safely without writing raw `syscall/js` boilerplate.
- **`fw soak --url http://127.0.0.1:8080 --duration 30s --seed 1 --json`**: drives deterministic randomized clicks, text input, keyboard navigation, and scrolling in headless Chromium while reporting JS heap, Go heap/goroutines, DOM node count, and zero-error assertions (catching `pageerror`, `console.error`, and fatal `fw:exit` Wasm crashes).

### Chrome DevTools Wasm Debugging Limits

Standard Go (`GOOS=js GOARCH=wasm`) writes **no DWARF** debug sections, with or without `-tags fwdev`. The C/C++ DevTools Support (DWARF) extension therefore has nothing to read, and Chrome **cannot** set breakpoints on `.go` lines or show Go local variables in the Scope pane. We checked this on 2026-12-20 with Go 1.27.3: `GOOS=js GOARCH=wasm go build -tags fwdev ./examples/01-counter/client` (no `-s -w`) produces a module whose only custom sections are `go:buildid`, `producers` and `name`. The regression test `TestWasmCustomSectionsMatchDebugDocs` (`cmd/fw/internal/builder`) keeps that fact checked.

What Chrome does give you on a dev build:

- **Go function names in Wasm frames and stacks.** The `name` section lets DevTools show names such as `main.main` instead of raw `wasm-function[N]` indices.
- **Pausing on Wasm instructions.** You can pause at the Wasm instruction level in DevTools. That is compiler output, not Go source, so it is for low-level inspection only.
- **The `fwdev` tools:** `devtools.Install`, `devtools.MountOverlay` with the Scale tab, the Performance `GoWebFrameWerks` tracks, and `window.__FW_DEVTOOLS__`.

For Go source-level stepping, use **native** Delve on a reproduction. Native builds have full debug info:

1. Reproduce the bug in a `testkit` test, or replay a recorded `.fwreplay.json` session as a test (`replay` / `fw_replay_to_test`).
2. Step through it natively: `fw debug test ./path/to/pkg -run TestName`, or `dlv test ./path/to/pkg -- -run TestName`.

`fw build --fast-no-dwarf` adds `-ldflags=-w` and does **not** remove the `name` section on `js/wasm`, so it does not cost you function names. Production `-ldflags="-s -w"` does remove the `name` section, which is why production panics show `wasm-function[N]` indices; translate them with `fw symbolicate`.

**TinyGo is different (spike #134, TinyGo 0.45.0, 2026-12-21).** `tinygo build -target=wasm` writes DWARF by default (`-no-debug` turns it off), and Chrome reports such a module as `debugSymbols: EmbeddedDWARF`. Chrome accepted a breakpoint at a DWARF line-table address and paused there, but the function it reported was an asyncify wrapper, not the Go function that the DWARF names at that address. Without the extension, Chrome shows the wasm locals only as `$var0`, `$var1` and so on. Mapping to `.go` lines and Go-typed locals needs the C/C++ DWARF extension, which we did not run, so that part is unverified. The `-tags fwdev` build does not compile under TinyGo 0.45.0 (`runtime.MemStats.PauseNs` is missing). `fw dev` has no compiler option and always builds with the standard toolchain, so there is no TinyGo debug path in `fw dev`. `fw build --profile tinygo` builds without `fwdev`, and `fw test --lane tinygo` runs a `tinygo build -target=wasm -opt=z` of the client package when `tinygo` is on `PATH`.

For the standard toolchain, Go locals and source breakpoints are not available in Chrome, so **`-tags fwdev` (`devtools.Install`, `devtools.MountOverlay` + Scale tab, Performance `GoWebFrameWerks` tracks, `window.__FW_DEVTOOLS__`), `replay.FlightRecorder`, `fw symbolicate`, `fw soak`, and headless `testkit` + `go test -race` with Delve remain the primary debugging workflow.**

---

## 7. Deterministic Bug-Report Replay (`replay/` & MCP Tools)

Package `replay` (`github.com/monstercameron/GoWebFrameWerks/replay`) records user interactions and runtime transitions into a compact, zero-`reflect`, deterministic `.fwreplay.json` session that replays bit-for-bit inside headless `testkit` — turning production bug reports directly into Go regression tests.

### Recording & Replaying a Session in Go

```go
package debugguide

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/replay"
)

func RecordBugSession() ([]byte, error) {
	rec := replay.NewRecorder(
		"/",
		replay.WithAppVersion("2.4.0"),
		replay.WithLocale("en"),
		replay.WithSeed(42),
	)
	rec.RecordInput("testid:title-input", "Ship the release")
	rec.RecordClick("testid:save-btn")
	rec.RecordTimerAdvance(250)
	return replay.EncodeJSON(rec.Snapshot())
}

func ReplayAndGenerateTest(t *testing.T, a *app.App, raw []byte) string {
	sess, err := replay.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	res := replay.Run(t, a, sess)
	if res.Error != nil {
		t.Fatalf("replay failed at hash %s: %v", res.FinalDOMHash, res.Error)
	}
	// Produces gofmt-formatted Go testkit code with env.AssertNoLeaks():
	return replay.GenerateRegressionTest("myapp_test", "TestBug42Regression", sess)
}
```

Supported deterministic event kinds (`replay.EventKind`): `click`, `input`, `submit`, `navigate`, `timer_advance`, `signal_set`, `rpc_response`, `online`, and `reduced_motion`. Every step computes a 64-bit FNV-1a DOM snapshot hash (`replay.HashDOM`) so regressions are caught at the exact diverging step.

### Turning Bug Reports into Tests via MCP (`fw mcp`)

When working with an AI coding agent connected to `fw mcp`, two read-only MCP tools automate replay triage safely within `os.Root`:

- **`fw_replay_inspect`:** Validates and summarizes a project-scoped `.fwreplay.json` file (format version, initial URL/locale, step count, step timeline, `expectedError`, and `expectedDOMHash`).
- **`fw_replay_to_test`:** Accepts either a project-scoped `path` or inline `sessionJson` (plus optional `packageName` and `testName`) and returns a `gofmt`-formatted, runnable `testkit` Go regression test preview with `env.AssertNoLeaks()`.

### Replaying a Session and Finding the First Divergence

`fw_replay_run` plays a `.fwreplay.json` into a managed browser (`sessionId`, through the same driver as `fw_drive`) or into the `testkit` (`headless: true`, which compiles a generated runner in the project and needs `appFactory`). Each step reports its DOM hash, its duration, the console errors it raised and, in a browser, its causal events.

A step's expected hash lives in `Step.Meta` under `domHash` (and the optional serialized `domHTML`), so the `.fwreplay.json` wire format does not change. Run once with `stampHashes: true` (add `withHTML: true` to keep the HTML) to record a baseline from a known-good app. The next replay compares every step against it. On the first step that differs, the result carries:

- the step (`seq`, `kind`, selector);
- a structural DOM diff: added, removed and changed nodes, attributes and text, listed up to a cap with CSS paths such as `main:nth-child(2) > p:nth-child(2)`;
- the signal writes of the step (testkit replays report `signal_set` steps);
- a `why` line, plus a `fw_why` explanation of the first differing node in a browser.

The replay never evaluates code from the file. Session size, step count, hash format and HTML size are validated before anything runs.

### Browser and perf lanes, and failure artifacts

`fw test --lane browser` replays every `tests/replay/*.fwreplay.json` in its own managed browser. It needs a running `fw dev`, and a session passes when every step runs and matches its recorded hash. With no sessions the lane is skipped and says where to put them. The bundled Node harness still runs under `fw test --browser --url ... --script ...`.

`fw test --lane perf` opens a managed browser on `/` and checks the page's Web Vitals against fixed good thresholds: LCP at most 2500 ms, INP at most 200 ms when an interaction was measured, and CLS at most 0.1. A missing LCP fails the lane. The thresholds are not configurable yet.

`fw_test_run` takes the same lanes, sync or `async=true`. `fw_test_failures {runId}` lists the failing tests of a run with their artifacts. A failed browser replay writes `.fw/test-artifacts/<runId>/<name>/run-1/` with `failure.json`, `session.fwreplay.json` (reproduce it with `fw_replay_run`), `snapshot.json`, `screenshot.png`, `console.json` and `network.json`. A failed testkit replay writes `dom.html` and the same session and failure files. Text in the artifacts is redacted by the telemetry redactor.

Verification status: the lanes and their artifacts are tested on Linux with Chrome (`TestManagedBrowserLanes`). Windows and macOS are not verified, and the GitHub-hosted runners are not verified; the path handling for those platforms has not been run.

From the command line, `fw replay run <file.fwreplay.json> --app-factory "newApp()" --import <path>` runs the testkit target, and `--session <id>` runs a managed browser. `--stamp <out.fwreplay.json> --with-html` writes the stamped session, `--stop-at <n>` replays a prefix, and `--json` prints the envelope. The command exits 1 when a step diverges, and the diagnostic `FW-REPLAY-DIVERGED` names the step.

---

## 8. Daily `fw vet` + `testkit` Debugging Workflow

When diagnosing any bug, follow this fast, deterministic loop before reaching for a browser:

1. **Run static checks first:**
   ```bash
   fw vet --json
   ```
   Catches package-level mutable signals (`FW-VET-GLOBAL-SIGNAL`), SSR-skipped effects (`FW-VET-EFFECT-SSR`), missing `<tbody>` hydration mismatches (`FW-VET-TABLE-TBODY`), accidental heavy Wasm imports (`FW-VET-BANNED-WASM-IMPORT`), and worker closure captures (`FW-VET-PARALLEL-CLOSURE`).
2. **Reproduce deterministically in `testkit`:**
   Use `env.HydrateSSR(path)` (or `testkit.RoundTripHydrate` / `testkit.RoundTripHydrateMismatch`), deterministic `testkit.MockQuery` / `testkit.DeferredAction`, `env.Clock().Advance(...)`, and `defer env.AssertNoLeaks()` (`FW-CONC-LEAK`) so the bug reproduces in milliseconds under `go test -race`.
3. **Inspect live browser behavior with `-tags fwdev`:**
   Run `fw dev`, open Chrome DevTools, enable `__FW_DEVTOOLS__.traceUpdates(true)`, record a Performance trace under the `GoWebFrameWerks` track group, and inspect DOM owners via `__FW_DEVTOOLS__.inspect($0)`.
4. **Look up any `FW-*` code immediately:**
   Check [error-codes.md](error-codes.md) or query the MCP tool `fw_error_code_lookup` for exact root causes and remediations.
5. **Lock in the fix with the full verification gate:**
   ```bash
   fw check
   ```


## 9. Debugging MCP Tools: One Example Each

The agent loop that uses these tools is written up in the `debug-a-page` and `test-a-change` skills (`fw_skill_read {name}`). Each row gives one example call in the shape `fw_*` takes. Every example is checked against its tool's input schema by `TestDebugDocsExamplesMatchSchemas` in `cmd/fw/internal/mcpserver`.

| Tool | Use it to | One example call |
| --- | --- | --- |
| `fw_browser_open` | Start a managed browser on a dev-server page | `{"name":"fw_browser_open","arguments":{"url":"/cart","colorScheme":"dark"}}` |
| `fw_browser_list` | List managed browser sessions | `{"name":"fw_browser_list","arguments":{}}` |
| `fw_browser_close` | Close one managed browser | `{"name":"fw_browser_close","arguments":{"sessionId":"sess-1","leaseId":"lease-1"}}` |
| `fw_drive` | Run user steps (click, type, key, wait) in a browser | `{"name":"fw_drive","arguments":{"sessionId":"sess-1","leaseId":"lease-1","actions":[{"type":"click","selector":"#add-item"}]}}` |
| `fw_wait_for` | Wait for a selector, text, signal, network idle or console line | `{"name":"fw_wait_for","arguments":{"sessionId":"sess-1","condition":"textPresent","text":"Total: 3"}}` |
| `fw_console` | Read console and framework log entries since a cursor | `{"name":"fw_console","arguments":{"sessionId":"sess-1","level":"warn","since":0}}` |
| `fw_network` | Read requests, responses and failures | `{"name":"fw_network","arguments":{"sessionId":"sess-1","failed":true,"includeBodies":false}}` |
| `fw_snapshot` | Element refs and the accessibility tree of the page | `{"name":"fw_snapshot","arguments":{"sessionId":"sess-1"}}` |
| `fw_why` | Which signal, owner and expression produced an element's value | `{"name":"fw_why","arguments":{"sessionId":"sess-1","selector":"#badge"}}` |
| `fw_signal_list` | List the dev-keyed signals and their values | `{"name":"fw_signal_list","arguments":{"sessionId":"sess-1"}}` |
| `fw_signal_get` | Read one signal's current value | `{"name":"fw_signal_get","arguments":{"sessionId":"sess-1","key":"cart.count"}}` |
| `fw_signal_set` | Set a signal to test a hypothesis (needs a lease) | `{"name":"fw_signal_set","arguments":{"sessionId":"sess-1","leaseId":"lease-1","key":"cart.count","value":3}}` |
| `fw_trace_causal` | Causal chain of signal writes and effects | `{"name":"fw_trace_causal","arguments":{"sessionId":"sess-1"}}` |
| `fw_owner_tree` | Reactive owner tree of the mounted page | `{"name":"fw_owner_tree","arguments":{"sessionId":"sess-1"}}` |
| `fw_component_tree` | Mounted components with owner IDs | `{"name":"fw_component_tree","arguments":{"sessionId":"sess-1"}}` |
| `fw_component` | One component's HTML, accessibility subtree and screenshot | `{"name":"fw_component","arguments":{"sessionId":"sess-1","name":"CartBadge"}}` |
| `fw_styles` | Computed styles and the rules that set them | `{"name":"fw_styles","arguments":{"sessionId":"sess-1","selector":"#badge","properties":["background-color"]}}` |
| `fw_css_coverage` | Unused CSS per route | `{"name":"fw_css_coverage","arguments":{"sessionId":"sess-1","routes":["/","/cart"]}}` |
| `fw_breaks` | Snapshots recorded at devtools.Break points | `{"name":"fw_breaks","arguments":{"sessionId":"sess-1","label":"after-add","limit":5}}` |
| `fw_break_config` | Turn a devtools.Break point off, record or pause | `{"name":"fw_break_config","arguments":{"sessionId":"sess-1","leaseId":"lease-1","label":"after-add","mode":"record"}}` |
| `fw_probes` | Read or enable labelled value probes | `{"name":"fw_probes","arguments":{"sessionId":"sess-1","leaseId":"lease-1","enable":["cart.*"]}}` |
| `fw_stack` | Stack of the stopped page at a break | `{"name":"fw_stack","arguments":{"sessionId":"sess-1"}}` |
| `fw_recording_start` | Start recording a reproduction | `{"name":"fw_recording_start","arguments":{"sessionId":"sess-1","label":"badge-wrong"}}` |
| `fw_recording_stop` | Stop a recording and keep its session | `{"name":"fw_recording_stop","arguments":{"recordingId":"rec-1"}}` |
| `fw_replay_inspect` | Summarize a saved .fwreplay.json file | `{"name":"fw_replay_inspect","arguments":{"path":"testdata/cart.fwreplay.json"}}` |
| `fw_replay_run` | Replay a recording in the browser or the testkit | `{"name":"fw_replay_run","arguments":{"path":"testdata/cart.fwreplay.json","target":"testkit","appFactory":"cart.NewApp()","imports":["example.com/shop/cart"],"headless":true,"stampHashes":true}}` |
| `fw_replay_to_test` | Write a regression test from a recording | `{"name":"fw_replay_to_test","arguments":{"path":"testdata/cart.fwreplay.json","packageName":"cart_test","testName":"TestBadgeRegression"}}` |
| `fw_debug_start` | Start a Go debugger session on a test or replay | `{"name":"fw_debug_start","arguments":{"leaseId":"lease-1","target":{"test":{"pkg":"./internal/cart","run":"^TestAdd$"}}}}` |
| `fw_debug_break` | Add a Go breakpoint in a debug session | `{"name":"fw_debug_break","arguments":{"id":"dbg-1","file":"internal/cart/cart.go","line":42}}` |
| `fw_debug_clear` | Remove a Go breakpoint | `{"name":"fw_debug_clear","arguments":{"id":"dbg-1","breakpointId":1}}` |
| `fw_debug_continue` | Run a debug session to its next stop | `{"name":"fw_debug_continue","arguments":{"id":"dbg-1"}}` |
| `fw_debug_step` | Step over, into or out of the current line | `{"name":"fw_debug_step","arguments":{"id":"dbg-1","kind":"over"}}` |
| `fw_debug_state` | Locals, arguments and goroutines at the stop | `{"name":"fw_debug_state","arguments":{"id":"dbg-1","depth":2}}` |
| `fw_debug_eval` | Evaluate a Go expression in the stopped frame | `{"name":"fw_debug_eval","arguments":{"id":"dbg-1","expr":"len(items)"}}` |
| `fw_debug_list` | List debug sessions | `{"name":"fw_debug_list","arguments":{}}` |
| `fw_debug_stop` | End a debug session | `{"name":"fw_debug_stop","arguments":{"id":"dbg-1","leaseId":"lease-1"}}` |
| `fw_test_run` | Run test lanes (unit, race, wasm, browser, ...) | `{"name":"fw_test_run","arguments":{"lanes":["unit"]}}` |
| `fw_test_failures` | Artifacts of a failed test run | `{"name":"fw_test_failures","arguments":{"runId":"run-1"}}` |
| `fw_server_log` | Recent lines of the dev server log | `{"name":"fw_server_log","arguments":{"lines":100}}` |
| `fw_trace` | Record a Chrome trace while running steps | `{"name":"fw_trace","arguments":{"sessionId":"sess-1","durationMs":2000}}` |
| `fw_cpu_profile` | Record a CPU profile while running steps | `{"name":"fw_cpu_profile","arguments":{"sessionId":"sess-1","durationMs":2000,"topN":10}}` |
| `fw_profile` | Scale profile counters of the watchers and lists | `{"name":"fw_profile","arguments":{"sessionId":"sess-1","topN":5}}` |
| `fw_metrics` | Page metrics of the managed browser | `{"name":"fw_metrics","arguments":{"sessionId":"sess-1"}}` |
| `fw_net_fault` | Inject failures, delays or hangs into requests | `{"name":"fw_net_fault","arguments":{"sessionId":"sess-1","leaseId":"lease-1","rules":[{"rpc":"cart.Add","status":500,"once":true}]}}` |
| `fw_targets` | Workers, frames and other targets of the page | `{"name":"fw_targets","arguments":{"sessionId":"sess-1"}}` |
| `fw_storage` | List, read or clear browser storage | `{"name":"fw_storage","arguments":{"sessionId":"sess-1","area":"localStorage","op":"list","limit":20}}` |
| `fw_webauthn` | Virtual passkey authenticator | `{"name":"fw_webauthn","arguments":{"sessionId":"sess-1","op":"list"}}` |
| `fw_emulate` | Emulate colour scheme, locale, network, CPU or viewport | `{"name":"fw_emulate","arguments":{"sessionId":"sess-1","leaseId":"lease-1","colorScheme":"dark"}}` |
| `fw_matrix` | Run the same checks across environment cells | `{"name":"fw_matrix","arguments":{"sessionId":"sess-1","leaseId":"lease-1","axes":{"colorScheme":["light","dark"]},"checks":["console","overflow"]}}` |
| `fw_a11y_audit` | Accessibility findings for the page or one element | `{"name":"fw_a11y_audit","arguments":{"sessionId":"sess-1"}}` |
| `fw_crash_report` | Crash report of the page's last failure | `{"name":"fw_crash_report","arguments":{"sessionId":"sess-1"}}` |
| `fw_symbolicate` | Map a stripped Wasm stack trace back to source | `{"name":"fw_symbolicate","arguments":{"symFile":"dist/app.sym.json","trace":"wasm-function[12]"}}` |
| `fw_size_analyze` | Wasm size, heavy imports and CSS split by source | `{"name":"fw_size_analyze","arguments":{"wasmPath":"dist/app.wasm"}}` |
| `fw_budget_check` | Check size and interaction numbers against budgets | `{"name":"fw_budget_check","arguments":{"sizeBudgetBytes":300000,"wasmPath":"dist/app.wasm"}}` |
| `fw_doclint` | Check docs pages for the five-pillar rules | `{"name":"fw_doclint","arguments":{"rootDir":"docs"}}` |
| `fw_session_list` | List connected browser sessions | `{"name":"fw_session_list","arguments":{}}` |

---

**Previous:** [&larr; 13 — Performance &amp; Scaling Playbook](13-performance-and-scaling-playbook.md) &middot; **Up:** [Documentation Index](README.md)
