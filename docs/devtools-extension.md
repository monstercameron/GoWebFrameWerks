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

The CI workflow `.github/workflows/devtools-extension.yml` runs the unit tests, the static checks and the real-Chrome tests, then uploads the same zip as the workflow artifact `gowebframewerks-devtools-extension`. CI publishes nothing and has no secrets.

**Chrome Web Store publishing is not automated.** It needs the owner's developer account and a listing, so a person uploads the artifact. The store listing also needs screenshots and a privacy statement: the extension collects nothing and makes no network requests.

## The panel

The panel is in the DevTools tab bar. Every view polls the page once a second, and **Pause** stops the polling.

- **Components.** The component tree with names, keys, route and source line. Selecting a component reveals its element in Elements. Selecting an element in Elements selects its component here. The details list the owner, kind, source link, the signals it reads, its effects and the causal events that name it or one of its reads.
- **Signals.** Every registered signal with its value. Only dev-keyed signals (`DevKey`) can be edited, as JSON. The write goes through the same `restoreSignals` path that `fw_signal_set` uses, so an int signal receives an int. A value of the wrong type is refused with a message. The component details also edit the dev-keyed signals a component reads.
- **Causality.** The causal ring as a timeline, oldest first. The checkbox turns on the Performance tracks (`__FW_DEVTOOLS__.perfTracks`), so the same events appear on the Chrome Performance timeline.
- **Breaks.** Break points from `devtools.Break` with an **off**, **record** or **pause** switch for each, and the recorded snapshots: fields, Go stack and the causal events around them.
- **Probes.** Enable and disable probe patterns such as `cart.*`, and read the probe records.

**Source links.** The component details link to the Go source with an editor template, set in the **Editor link** box in the header. The default is `vscode://file/{file}:{line}`. `{file}` is the path as the framework recorded it, and `{line}` is the line. The template is kept in the panel's own storage, not in `fw.json`. Allowed schemes are `vscode`, `vscode-insiders`, `cursor` and `zed`. Any other scheme, a path with `..`, or a template with whitespace gets no link, and the location is shown as text.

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

The browser target, `fw replay run --session <id>` or `fw_replay_run` with a `sessionId`, plays the same file in a managed browser. The **Replay** button of the plugin does not run the file: it says to use `fw replay run`.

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

- **Go language plugin for Sources.** It depends on the #145 research, which has not landed, so there is no Go line-table mapping to build on. Chrome still cannot step Go source (#124).
- **Async stacks (`console.createTask`).** Wrapping effects, timers, RPC callbacks and event handlers needs hooks in `app` and `rx`, which the extension does not own. Not started.
- **Causality per component.** The causal ring is not tagged by owner, so the details match events by component name or read key.
- **Editor settings from `fw.json`.** The editor template is stored in the panel.
