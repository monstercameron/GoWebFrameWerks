# GoWebFrameWerks Error Code Catalog

Generated from `internal/errcode/errcode.go` and registered `fwerr` application codes. Every framework panic and structured error uses a canonical `FW-*` code from this catalog.

| Code | Family | Recoverable | Headline | Remediation | Mode Behavior |
| --- | --- | --- | --- | --- | --- |
| `FW-APP-BLOCKING-HANDLER` | `app` | false | Blocking async or Promise call inside synchronous DOM event handler | Move async work or Promise awaits into app.Go(ctx, fn) or rx.Action instead of blocking inside a synchronous DOM event callback. | `dev-panic-prod-skip` |
| `FW-APP-CSP-SOURCE` | `app` | false | A Content-Security-Policy source is empty or holds a separator, whitespace, control or non-ASCII byte | Pass each source as one token with no ';', ',' or whitespace, such as https://cdn.example.com or 'self'. Use CSPSources.Validate to check the value before app.CSP panics with this code. | `always-panic` |
| `FW-APP-INVALID-CONFIG` | `app` | false | Invalid application configuration | Fix the invalid option or argument passed to app.New or runtime setup. | `always-panic` |
| `FW-APP-MAINTENANCE` | `app` | true | Write rejected while the app is in read-only maintenance mode | Retry after the Retry-After interval; maintenance ends when the WithMaintenanceMode predicate returns false. | `always-error` |
| `FW-BROWSER-CLEANUP` | `browser` | true | A stopped managed browser left a process or its profile directory behind | Close what still holds a file in the profile directory named in the message, then delete the directory. | `always-error` |
| `FW-BROWSER-CONNECT-TIMEOUT` | `browser` | true | A managed browser opened its page but the page never connected to the agent hub | Check that the URL is served by this dev server with the dev client injected and that the page loads without errors. | `always-error` |
| `FW-BROWSER-LAUNCH` | `browser` | true | A managed headless browser failed to start or to report its DevTools endpoint | Check the browser's stderr tail in the message and that the profile directory is writable. | `always-error` |
| `FW-BROWSER-LIMIT` | `browser` | true | The dev server already owns the maximum number of managed browsers | Close a session with fw_browser_close, or raise dev.maxBrowsers in fw.json. | `always-error` |
| `FW-BROWSER-NOT-FOUND` | `browser` | false | No Chrome, Chromium or Edge executable was found | Install Chrome, Chromium or Edge, or set FW_CHROME to the browser executable path. | `always-error` |
| `FW-BROWSER-NOT-MANAGED` | `browser` | true | The operation needs a browser the dev server started, and the session is a manual tab | Open a session with fw_browser_open; screenshots and other protocol features work only in browsers fw dev owns. | `always-error` |
| `FW-BROWSER-UNKNOWN` | `browser` | true | No managed browser has the requested id | List the sessions with fw_browser_list; a closed browser's id is not reused. | `always-error` |
| `FW-BUILD-FAILED` | `build` | true | A build failed for a reason no compiler diagnostic names, such as an output directory that cannot be written | Read the message; fix the disk, permission or tool it names and build again. | `always-error` |
| `FW-BUILD-ISLANDS` | `build` | true | fw build --islands cannot resolve the project module path | Run fw build --islands in a project whose go.mod has a module directive. | `always-error` |
| `FW-BUILD-TINYGO-SCHEDULER` | `build` | false | TinyGo -scheduler=none incompatible with async packages | Use -scheduler=asyncify or remove goroutine/RPC/Resource/parallel imports. | `always-error` |
| `FW-BUILD-TYPE` | `build` | true | Go type or compilation error | Inspect the reported file:line and hint. | `always-error` |
| `FW-CDP-CLOSED` | `cdp` | true | The Chrome DevTools Protocol connection closed while a command was pending or before it was sent | The browser exited or was closed; open a new managed browser session. | `always-error` |
| `FW-CDP-CONNECT` | `cdp` | true | Could not connect to the browser's Chrome DevTools Protocol endpoint | Check that the browser started with a loopback debugging endpoint and was not closed; the CLI connects only to browsers it launched. | `always-error` |
| `FW-CDP-PROTOCOL` | `cdp` | true | The browser answered a Chrome DevTools Protocol command with an error | Read the protocol error message and code in the details; the arguments or the page state were rejected by the browser. | `always-error` |
| `FW-CDP-TIMEOUT` | `cdp` | true | A Chrome DevTools Protocol command received no reply before its deadline | Retry with a longer timeout, or check that the page is not blocked in a dialog or a long-running script. | `always-error` |
| `FW-CDP-TOO-LARGE` | `cdp` | true | A Chrome DevTools Protocol message exceeded the size limit | Ask for less data (a smaller clip or a lower image quality) or raise the client's message limit. | `always-error` |
| `FW-CDP-UNSUPPORTED` | `cdp` | false | The browser does not implement a Chrome DevTools Protocol method the framework tooling needs | Update Chrome or Edge, or set FW_CHROME to a newer browser; the version is reported in the details. | `always-error` |
| `FW-CHECK-BINDING` | `check` | true | fw check found a typed procedure that is called but not served, or registered but never called, in the project source | Register the handler with rpc.Handle, bind the procedure from the client, or remove the unused declaration. | `always-error` |
| `FW-CHECK-DEPLOY` | `check` | true | fw check found mixed gateway and in-app deployment settings, or a production reference to the development MCP endpoint | Keep one deployment mode per program and Wire document, and keep /_fw/mcp behind //go:build fwdev. | `always-error` |
| `FW-CHECK-PROVIDER` | `check` | true | fw check found a Wire provider package imported without its module in go.mod | Require the provider module at the same version as GoWebFrameWire, or remove the import. | `always-error` |
| `FW-CHECK-VERSION` | `check` | true | fw check found a framework or Wire module requirement that names no release, or versions that cannot be used together | Require a released GoWebFrameWerks version and a Wire version whose minimum framework version is no newer than the required one; run go mod tidy after changing go.mod. | `always-error` |
| `FW-COLUMN-CAPACITY` | `column` | false | String pool exceeded its uint32 ID capacity | Reduce the number of distinct strings interned in one column table, or split the data across tables. | `always-panic` |
| `FW-CONC-LEAK` | `conc` | true | Leaked reactive Owner, JS listener, worker, or goroutine detected | Ensure async resources attach to component ctx and release on disposal. | `always-error` |
| `FW-CONC-PANIC` | `conc` | true | Recovered panic inside app.Go or event boundary | Fix the panic root cause; ErrorBoundary contained the crash. | `always-error` |
| `FW-CONTENT-FRONTMATTER` | `content` | true | Malformed frontmatter in a content document | Fix the frontmatter block (the YAML subset) at the reported line. | `always-error` |
| `FW-CSS-BAD-DECL` | `css` | false | css.Decls got a malformed declaration list or an unknown property | Write 'property: value' pairs separated by ';' and spell each property as a known CSS property or a custom property (a name that starts with two hyphens). | `always-panic` |
| `FW-CSS-CLASS-COLLISION` | `css` | false | Two different CSS rules hash to the same class name | Rename one of the colliding rules or change its declarations so the 64-bit hash differs; production builds keep the first rule seen. | `dev-panic-prod-skip` |
| `FW-DB-INVALID-ARG` | `db` | false | Nil or invalid argument passed to a db bind helper | Pass a non-nil Queryer and handler function to db.BindQuery or db.BindAction. | `always-panic` |
| `FW-DEBUG-BREAKPOINT` | `debug` | true | dlv refused to set or clear a breakpoint | Check that the file is part of the debugged package and the line has code; the message carries dlv's reason. | `always-error` |
| `FW-DEBUG-DLV-MISSING` | `debug` | false | The dlv (Delve) debugger is not installed or FW_DLV points to nothing | Install it with go install github.com/go-delve/delve/cmd/dlv@latest, or set FW_DLV to the dlv executable; Delve does not support windows/arm64. | `always-error` |
| `FW-DEBUG-EVAL-REFUSED` | `debug` | false | The expression could call a function or is not a single Go expression | fw_debug_eval is read-only: use variables, fields, indexes and arithmetic; len, cap and conversions to predeclared types are allowed. | `always-error` |
| `FW-DEBUG-EXITED` | `debug` | true | The debugged program or dlv has exited | Read the output tail in the message; start a new session to debug again. | `always-error` |
| `FW-DEBUG-LIMIT` | `debug` | true | The maximum number of debug sessions is already running | Stop a session with fw_debug_stop and start again. | `always-error` |
| `FW-DEBUG-RPC` | `debug` | true | dlv answered a request with an error | Read dlv's message in the error; the arguments or the program state were rejected. | `always-error` |
| `FW-DEBUG-RUNNING` | `debug` | true | The request needs a stopped program but a command is still running | Wait for the running fw_debug_continue or fw_debug_step to return, or end the session with fw_debug_stop. | `always-error` |
| `FW-DEBUG-START` | `debug` | true | dlv failed to start or never reported its API address | Read the dlv output in the message: a compile error in the test package or a bad package path is the usual cause. | `always-error` |
| `FW-DEBUG-TARGET` | `debug` | false | A debug target is malformed or could not be prepared | Give a test target with pkg (and run) or a replay target with file and appFactory; check the message for the field. | `always-error` |
| `FW-DEBUG-TIMEOUT` | `debug` | true | A debug command did not stop in time and the program was halted | The session is still open at the halt location; inspect it with fw_debug_state or pass a larger timeoutMs. | `always-error` |
| `FW-DEBUG-UNKNOWN` | `debug` | true | No debug session has the requested id, or it was stopped | Start a session with fw_debug_start; a stopped session's id is not reused. | `always-error` |
| `FW-DEBUG-VSCODE` | `debug` | false | launch.json cannot be updated without losing data | Add the printed configuration to .vscode/launch.json by hand, or remove the comments from the file. | `always-error` |
| `FW-DEV-SERVER` | `dev` | true | fw dev built the app server but it did not start or accept connections | Read the server's output on the terminal or with fw_server_log; the server must listen on the ADDR it is given. | `always-error` |
| `FW-DEVTOOLS-BREAK-CONDITION` | `devtools` | true | A devtools break condition is not of the form field op value | Write the condition as a field name, one of == != < > <= >=, and a number, true, false, a quoted string or a bare word, for example n > 4. | `always-error` |
| `FW-DEVTOOLS-BREAK-CONFIG` | `devtools` | true | devtools.ConfigureBreak got a bad label, mode or hit limit, or the break table is full | Pass a non-empty label, a mode of off, record or pause, a hit limit of zero or more, and call devtools.ResetBreaks when too many break points exist. | `always-error` |
| `FW-DEVTOOLS-UNAVAILABLE` | `devtools` | false | A devtools break point or probe was used in a build without -tags fwdev | Build the app with -tags fwdev (fw dev does this); a default or production build compiles Break and Probe to nothing. | `always-error` |
| `FW-EXPORT-COLLISION` | `export` | true | fw export would overwrite a public file with a generated file of the same name | Rename or remove the public file named in the error; the export owns that path. | `always-error` |
| `FW-FOR-UNSTRINGABLE-KEY` | `for` | false | No longer raised by h.For/h.ForSlice: keys of any comparable type are interned | No action needed; any comparable key works. Implement KeyString() string or String() string only to control the SSR hydration marker text. | `always-panic` |
| `FW-HYDRATE-BOOT-CORRUPT` | `hydrate` | true | Invalid __fw_boot JSON payload | Inspect server boot serialization for malformed JSON. | `always-error` |
| `FW-HYDRATE-MISMATCH` | `hydrate` | true | SSR DOM did not match client hydration tree | Ensure SSR and initial client render produce identical markup and avoid browser-only branches during initial mount. | `always-error` |
| `FW-HYDRATE-MISSING-ROOT` | `hydrate` | false | Mount target selector not found in DOM | Ensure the document contains the target mount element (e.g. #app). | `always-error` |
| `FW-HYDRATE-VERSION-SKEW` | `hydrate` | true | SSR build hash differs from loaded Wasm binary | Falling back to clean CSR mount; reload page to sync client and server versions. | `always-error` |
| `FW-IFRAME-INVALID` | `iframe` | true | h.IFrame option cannot be rendered: missing Title, an unknown Sandbox, Allow, ReferrerPolicy or Loading value, or an attribute set twice | Give h.IFrame a non-empty Title and use only the documented Sandbox, Allow, ReferrerPolicy and Loading values; set src and the other frame attributes through IFrameOpts. | `always-error` |
| `FW-IMAGE-ENCODER` | `image` | true | fw build needs an external encoder (avifenc for avif, cwebp for webp) that is missing or failed | Install avifenc or cwebp and put it on PATH, or remove the format from images.formats in fw.json. | `always-error` |
| `FW-IMAGE-MANIFEST` | `image` | true | fw-images.json is not valid JSON, has an unsupported schema, or names an unsafe path | Rebuild with fw build so the manifest is written by this release, and embed that file unchanged. | `always-error` |
| `FW-IMAGE-SOURCE` | `image` | true | fw build rejected a source picture: symlink, unreadable, unsupported type, or more pixels than images.maxPixels | Replace the file with a regular JPEG, PNG or WebP picture of a sane size, or raise images.maxPixels in fw.json. | `always-error` |
| `FW-IMAGE-VARIANT` | `image` | true | A generated image variant is missing or does not match its recorded size | Run fw build again; never serve a picture whose variant file was removed from the output directory. | `always-error` |
| `FW-MCP-A11Y` | `mcp` | true | fw_a11y_audit could not finish | Check that the managed browser and its page are still open (fw_browser_list), then run the audit again. | `always-error` |
| `FW-MCP-AMBIGUOUS-TARGET` | `mcp` | true | Ambiguous Go AST edit target | Specify explicit file paths in fw.json targets. | `always-error` |
| `FW-MCP-AST-VERIFY` | `mcp` | true | Generated Go AST edit failed type verification | Review the dryRun diff and fix target types. | `always-error` |
| `FW-MCP-EMULATE` | `mcp` | true | fw_emulate or fw_matrix could not apply or measure a browser environment | Check the message; if the browser stopped answering, close the session with fw_browser_close and open a new one. | `always-error` |
| `FW-MCP-PAGE-LOST` | `mcp` | false | The page disconnected after a call that can change state reached it, so the action may or may not have run; it was not sent again | Check the page state (fw_signal_list, fw_snapshot) before repeating the action; a read is sent again on its own. | `always-error` |
| `FW-MCP-SCREENSHOT-UNSUPPORTED` | `mcp` | false | fw_snapshot was asked for a screenshot but the runtime returned none | Call fw_snapshot without includeScreenshot, or use a browser session that captures screenshots. | `always-error` |
| `FW-MCP-STYLES` | `mcp` | true | fw_styles or fw_css_coverage could not finish | Check that the managed browser and its page are still open (fw_browser_list) and that the element still exists, then run the tool again. | `always-error` |
| `FW-NETFAULT-INVALID` | `netfault` | false | fw_net_fault got a rule that matches nothing, does nothing or contradicts itself | Give each rule url or rpc and one of status, abort, hang or delayMs. | `always-error` |
| `FW-NETFAULT-NO-SOCKET` | `netfault` | true | fw_net_fault closeSockets matched no open WebSocket | Check the open sockets with fw_network and pass part of one URL, or omit url. | `always-error` |
| `FW-PAR-FALLBACK` | `par` | true | Alias of FW-PARALLEL-FALLBACK emitted by the worker-pool trace marker | Same as FW-PARALLEL-FALLBACK: load the app via the GoWebFrameWerks loader (window.__FW_LOADER__) in a Web Worker-capable browser to enable multi-core execution. | `always-error` |
| `FW-PARALLEL-COI-REQUIRED` | `parallel` | true | SharedArrayBuffer requires cross-origin isolation | Enable app.WithCrossOriginIsolation() or use parallel.Bytes (Transferable). | `always-error` |
| `FW-PARALLEL-DUP-TASK` | `parallel` | false | Duplicate or invalid parallel task name | Use a unique valid task identifier in parallel.Define / DefineStream. | `always-panic` |
| `FW-PARALLEL-FALLBACK` | `parallel` | true | Parallel pool fell back from Web Workers to main-thread goroutines | Load the app via the GoWebFrameWerks loader (window.__FW_LOADER__) in a Web Worker-capable browser to enable multi-core execution. | `always-error` |
| `FW-PARALLEL-NO-CODEC` | `parallel` | true | Parallel task payload requires WithCodec for wire round-trip | Pass parallel.WithCodec(...) on Define / DefineStream for non-primitive payloads. | `always-error` |
| `FW-PARALLEL-NO-POOL` | `parallel` | false | Worker booted without an app.ParallelRunner | Register app.WithParallel(parallel.NewPool(reg)) in app.New. | `always-error` |
| `FW-PARALLEL-WORKER-DIED` | `parallel` | true | Parallel worker crashed or terminated unexpectedly | Check worker panic logs; the pool restarts crashed workers automatically. | `always-error` |
| `FW-PERF-HEAP-BUDGET` | `perf` | true | Heap high-water mark exceeded the devtools.HeapBudgetConfig threshold | Move large datasets to IndexedDB or Web Workers, or raise HeapBudgetConfig.WarnBytes. | `always-error` |
| `FW-PERF-RECORD` | `perf` | true | A trace, CPU profile or metrics read could not be completed | Read the message: keep cpuThrottle between 1 and 100 and durationMs at most 60000, name a known network preset, or reopen the browser with fw_browser_open. | `always-error` |
| `FW-REPLAY-DECODE` | `replay` | true | Malformed replay session JSON | Check the session file is complete, valid UTF-8 JSON as written by replay.EncodeJSON. | `always-error` |
| `FW-REPLAY-DIVERGED` | `replay` | true | A replayed step produced a DOM that differs from its recorded hash | Read the divergence: the step, the structural DOM diff and the why explanation name the node that changed. Fix the handler, or re-record the session if the change is intended. | `always-error` |
| `FW-REPLAY-RUN` | `replay` | true | The replay could not run on its target | Check the session file. A browser run needs a managed session from fw_browser_open, and a testkit run needs an appFactory expression that compiles in the project. | `always-error` |
| `FW-ROUTER-CONFLICT` | `router` | false | Conflicting route patterns in router.Mux | Disambiguate overlapping route patterns following Go net/http.ServeMux precedence. | `always-panic` |
| `FW-ROUTER-HASH-WITH-SSR` | `router` | false | router.WithHashMode cannot be combined with SSR | Use History mode for SSR or set ssrMode to csr for Hash mode. | `always-error` |
| `FW-ROUTER-LOADER-ENCODE` | `router` | false | Loader result could not be encoded for SSR hydration | Make the loader result type encodable by its route codec, or remove the codec. | `always-error` |
| `FW-ROUTER-NOT-FOUND` | `router` | true | No route matched request path | Register mux.NotFound(...) to customize the 404 response. | `always-error` |
| `FW-ROUTER-REDIRECT-LOOP` | `router` | true | Router exceeded maximum redirect depth (8) | Check guard redirect conditions to prevent cyclic redirects. | `always-error` |
| `FW-RPC-ACTION-IN-SSR` | `rpc` | true | rpc.Action called during SSR GET render | Only rpc.Query may run during SSR; invoke rpc.Action from client events. | `always-error` |
| `FW-RPC-BAD-REQUEST` | `rpc` | true | Malformed RPC request payload | Verify client and server request DTO schemas match. | `always-error` |
| `FW-RPC-CSRF` | `rpc` | true | Cross-origin RPC request blocked by CSRF protection | Ensure requests originate from a trusted origin with matching Content-Type. | `always-error` |
| `FW-RPC-DUP-NAME` | `rpc` | false | Duplicate RPC procedure name in registry | Assign a unique name to each rpc.Query, rpc.Action, or rpc.Stream. | `always-panic` |
| `FW-RPC-FORM-BUSY` | `rpc` | true | A form submission is already in flight | Wait for the pending submission to settle (IsPending) before submitting again. | `always-error` |
| `FW-RPC-INTERNAL` | `rpc` | true | Internal server error during RPC execution | Inspect server logs using the returned request_id. | `always-error` |
| `FW-RPC-INVALID-NAME` | `rpc` | false | Invalid RPC procedure name | Names must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$. | `always-panic` |
| `FW-RPC-NOT-FOUND` | `rpc` | true | RPC endpoint or procedure was not found (HTTP 404) | Check the endpoint URL/prefix and that the server registers this procedure. | `always-error` |
| `FW-RPC-RATE-LIMITED` | `rpc` | true | RPC request was rate limited (HTTP 429) | Respect Retry-After if present and retry with backoff. | `always-error` |
| `FW-RPC-TIMEOUT` | `rpc` | true | RPC handler exceeded execution timeout | Optimize the handler or configure rpc.WithTimeout. | `always-error` |
| `FW-RPC-TOO-LARGE` | `rpc` | true | RPC request body exceeded MaxBodyBytes limit | Reduce payload size or configure rpc.WithMaxBodyBytes. | `always-error` |
| `FW-RPC-UNAUTHORIZED` | `rpc` | true | RPC request was not authorized (HTTP 401) | Re-authenticate or supply valid credentials and retry. | `always-error` |
| `FW-RPC-UNAVAILABLE` | `rpc` | true | RPC service is temporarily unavailable (HTTP 503) | Retry after a short backoff or check upstream health. | `always-error` |
| `FW-RPC-UNREGISTERED` | `rpc` | false | Registered RPC contract has no server handler | Attach a server handler with rpc.Handle(app, proc, fn) before calling a.Handler(). | `always-panic` |
| `FW-RUNTIME-EXIT` | `runtime` | false | Fatal Go WebAssembly runtime exit, OOM, or unrecovered raw JS callback panic | Inspect crash beacon/console, wrap custom JS callbacks with app.Expose/interop.SafeFunc, and bound Wasm memory below 4 GiB. | `fatal-exit` |
| `FW-RX-CYCLE` | `rx` | false | Reactive flush cycle limit exceeded | Break the circular Signal.Set inside Effect or guard with equality checks. | `always-panic` |
| `FW-RX-DUP-KEY` | `rx` | true | Duplicate key in rx.KeyedList | Ensure keyFn returns a unique key per row. | `always-panic` |
| `FW-RX-MEMO-WRITE` | `rx` | false | Signal.Set called inside rx.Memo computation | Memos must be pure derived computations; move side-effect writes into rx.Effect or event handlers. | `always-panic` |
| `FW-RX-NO-OWNER` | `rx` | false | Reactive scope requires an rx.Owner | Pass the component or branch ctx carrying an active rx.Owner. | `always-panic` |
| `FW-RX-PERSIST-NIL-BAG` | `rx` | false | Persist operation on a nil rx.PersistBag | Attach a PersistBag to the request context before rendering. | `always-error` |
| `FW-RX-PERSIST-NIL-CODEC` | `rx` | false | rx.Persist codec Encode or Decode is nil | Pass a PersistCodec with both Encode and Decode set. | `always-error` |
| `FW-RX-PERSIST-NIL-LOADER` | `rx` | false | rx.Persist loader function is nil | Pass a non-nil loader to rx.Persist. | `always-error` |
| `FW-RX-PERSIST-WIRE` | `rx` | true | Persist wire payload does not decode | Discard the payload; it was not produced by a matching server render. | `always-error` |
| `FW-RX-STALE-TRACK` | `rx` | false | Signal.Get called with nil or escaped *rx.Track | Use sig.Get(t) only synchronously inside the reactive closure that received t, or call sig.Peek() / sig.Get(rx.Untracked). | `always-panic` |
| `FW-SEC-CSP-VIOLATION` | `sec` | true | Content Security Policy violation detected | Avoid inline scripts/styles; use css.Style/Bind* and nonce-bearing tags. | `always-error` |
| `FW-SEC-RAW-CSS-ESCAPE` | `sec` | true | Rejected unsafe characters in CSS custom property or raw declaration | Remove ';', '{', '}', '</style', or disallowed url() values. | `always-error` |
| `FW-SEC-UNSAFE-ATTR` | `sec` | true | Blocked unsafe HTML attribute (on*, srcdoc, or style) | Use typed h.On* event builders instead of raw on* attributes, and css.Style / css.CustomProp or data-* attributes instead of inline style. | `always-error` |
| `FW-SEC-UNSAFE-URL` | `sec` | true | Blocked disallowed URL protocol | Use http, https, mailto, tel, or relative URLs (or explicit h.UnsafeURL if audited). | `always-error` |
| `FW-SSR-HEAD-FLUSHED` | `ssr` | true | head.* invoked inside a deferred Suspense branch after flush | Place SEO head.* tags outside deferred h.Suspense boundaries. | `always-error` |
| `FW-SSR-HEADERS-FLUSHED` | `ssr` | true | Attempted to write cookies or headers after streaming flush | Move rpc.SetCookie / rpc.ResponseHeader into a blocking router.Loaded loader or guard. | `always-error` |
| `FW-SSR-STREAM-ERR` | `ssr` | false | Streaming SSR Suspense chunk failed on the server | Inspect server error handler logs (app.WithErrorHandler) for full cause. | `always-error` |
| `FW-TELEMETRY-SELECTOR-NOT-FOUND` | `telemetry` | true | fw_screenshot selector is invalid or matched no element with a visible area | Check the selector with fw_snapshot or fw_wait_for selectorVisible first, or capture the whole page without a selector. | `always-error` |
| `FW-TELEMETRY-WAIT-INVALID` | `telemetry` | false | fw_wait_for got an unknown condition or lacks a field the condition needs | Use one of selectorVisible, textPresent, signalEquals, networkIdle or consoleMatch with its field: selector, text, key, or level, contains or source. | `always-error` |
| `FW-TELEMETRY-WAIT-TIMEOUT` | `telemetry` | true | A fw_wait_for condition did not hold before its timeout | Read the detail in the message for what the page showed last, check the condition, or raise timeoutMs (at most 100000). | `always-error` |
| `FW-TW-INVALID-TOKEN` | `tw` | true | Unknown or malformed Tailwind-style utility token | Use a supported utility or variant, or fix the token syntax passed to tw.Parse. | `always-error` |
| `FW-VALIDATE-PATTERN` | `validate` | true | Invalid regular expression pattern syntax | Fix the pattern syntax passed to validate.CompilePattern or validate.PatternString. | `always-error` |
| `FW-VET-BRANCH-CTX` | `vet` | true | A branch callback's ctx parameter shadows a page context that holds values added with rx.Provide, context.WithValue or i18n.WithLocale, and the builder is not wrapped in h.WithContext | Wrap the builder call in h.WithContext(ctx, ...) with the context the values were added to, or name the callback parameter differently. | `always-error` |
| `FW-VET-CSP-WILDCARD` | `vet` | true | A Content-Security-Policy source is a bare scheme or a wildcard that allows every host of that scheme | Name the hosts the page needs, such as https://cdn.example.com. Keep a wildcard only when it is intended, and say why in a //fw:ignore comment. | `always-error` |
| `FW-VET-DEVTOOLS-TEST` | `vet` | true | devtools.Break or devtools.Probe is called from a _test.go file outside the devtools package | Remove the call from the test helper and keep it in the component or handler under test. The devtools package's own tests are exempt. | `always-error` |
| `FW-VET-EFFECT-SSR` | `vet` | true | rx.Effect writes component state skipped during SSR initial render | Use rx.WatchSync for synchronous reactive updates or rx.NewMemo for derived values; reserve rx.Effect for post-mount client side effects. | `always-error` |
| `FW-VET-GLOBAL-SIGNAL` | `vet` | true | Package-level mutable rx.Signal in shared/SSR package | Move signal into a component struct or request-scoped rx.Provide. | `always-error` |
| `FW-WORKERS-CLOSED` | `workers` | false | Worker or MessagePort used after it was closed | Create a new worker or port; a terminated worker or closed port cannot be reused. | `always-error` |
| `FW-WORKERS-ERROR` | `workers` | true | Worker reported a runtime error | Inspect the message reported by the worker; the worker script threw or posted an error. | `always-error` |
| `FW-WORKERS-INVALID-URL` | `workers` | false | Worker script URL is empty or uses a disallowed scheme | Pass a same-origin http, https or relative script URL; javascript:, vbscript: and data: URLs are refused. | `always-error` |
| `FW-WORKERS-UNSUPPORTED` | `workers` | true | Worker primitive unavailable in the current environment | Check the environment before creating a worker, or run the work on the main thread. | `always-error` |

---

## Detailed Examples & Fixes

The subsections below show minimal triggers, root causes, and canonical fixes for the most common framework diagnostics.

### FW-RX-CYCLE

**Trigger:**

```go
a := rx.New(0)
b := rx.New(0)
rx.WatchSync(ctx, func(t *rx.Track) {
	b.Set(a.Get(t) + 1)
})
rx.WatchSync(ctx, func(t *rx.Track) {
	a.Set(b.Get(t) + 1)
})
```

**Why it happens:** Two watchers form an unbounded feedback loop — each `Signal.Set` schedules the other until the scheduler hits its flush cycle limit and panics to prevent hanging the browser tab.

**Fix:** Derive dependent state with a pure `rx.NewMemo`, or guard writes so the cycle converges:

```go
a := rx.New(0)
b := rx.NewMemo(ctx, func(t *rx.Track) int {
	return a.Get(t) + 1
})
_ = b
```

---

### FW-RX-STALE-TRACK

**Trigger:**

```go
count := rx.New(0)
// Passing nil instead of an active *rx.Track (or capturing t into an async closure).
_ = count.Get(nil)
```

**Why it happens:** `sig.Get(t)` requires a live `*rx.Track` scoped strictly to the synchronous execution of the reactive closure that received it. Passing `nil` or calling `sig.Get(capturedT)` later inside a timer, goroutine, or click handler corrupts dependency tracking, so GoWebFrameWerks panics immediately.

**Fix:** Pass `t` only synchronously inside the tracked closure, and use `Peek()` or `rx.Untracked()` everywhere else:

```go
count := rx.New(0)
label := h.Text(func(t *rx.Track) string {
	return strconv.Itoa(count.Get(t))
})
onClick := func() {
	next := count.Peek() + 1
	count.Set(next)
}
_ = label
_ = onClick
```

---

### FW-RX-NO-OWNER

**Trigger:**

```go
// context.Background() carries no rx.Owner.
rx.Effect(context.Background(), func(_ context.Context, _ *rx.Track) {
	// Never has an owner to clean up timers or listeners.
})
```

**Why it happens:** `rx.Effect`, `rx.WatchSync`, `rx.NewMemo`, and `rx.MustUse` attach subscriptions and cleanup callbacks to the `rx.Owner` carried by `ctx`. Calling them with `context.Background()` (or a context detached from the component tree) leaks resources.

**Fix:** Pass the component, route, or branch `ctx` into reactive primitives (in tests, use `testkit.Mount` or `rx.NewRoot`):

```go
func MyWidget(ctx context.Context) h.Node {
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		// Automatically disposed when MyWidget unmounts.
	})
	return h.Div(h.T("Ready"))
}
```

---

### FW-RX-PERSIST-NIL-CODEC

**Trigger:** `rx.Persist` or `rx.PersistString` is given a `PersistCodec` whose `Encode` or `Decode` is nil.

**Why it happens:** The codec is needed to serialize the value for hydration. Without both functions the value cannot be transferred.

**Fix:** Set both `Encode` and `Decode`, or use `rx.StringPersistCodec` for string values.

### FW-RX-PERSIST-NIL-LOADER

**Trigger:** `rx.Persist` is given a nil loader function.

**Why it happens:** The loader produces the value on the server when no persisted state exists.

**Fix:** Pass a non-nil loader.

### FW-RX-PERSIST-NIL-BAG

**Trigger:** A persist operation runs on a nil `rx.PersistBag`.

**Why it happens:** The bag is created and attached to the request context by the SSR renderer. Running outside a render, with no bag, has nowhere to store the state.

**Fix:** Run persist operations inside a render, or attach a bag with `rx.WithPersistBag` on the context.

### FW-RX-PERSIST-WIRE

**Trigger:** A persist wire payload does not decode.

**Why it happens:** The payload is malformed or was produced by a different version of the server render.

**Fix:** Discard the payload. The value is loaded again rather than trusted.

### FW-APP-BLOCKING-HANDLER

**Trigger:**

```go
type reportReq struct{ Period string }
reg := rpc.NewRegistry()
loadReport := rpc.Query[reportReq, string](reg, "reports.load")
h.Button(
	h.Click(func() {
		// Synchronous blocking RPC or wait inside a DOM event callback.
		_, _ = loadReport.Call(ctx, reportReq{})
	}),
	h.T("Load"),
)
```

**Why it happens:** DOM event callbacks run synchronously on the browser main thread. Blocking inside them stalls input, layout, and event propagation.

**Fix:** Move async work into `rx.Action.Bind(ctx)` or `app.Go(ctx, fn)`:

```go
type reportReq struct{ Period string }
reg := rpc.NewRegistry()
loadReportAction := rpc.Action[reportReq, string](reg, "reports.load")
load := loadReportAction.Bind(ctx)
h.Button(
	h.Click(func() {
		load.Submit(reportReq{})
	}),
	h.T("Load"),
)
```

---

### FW-HYDRATE-MISMATCH

**Trigger:**

```go
func Status(ctx context.Context) h.Node {
	// Diverges between server render and client hydration time.
	return h.P(h.T(time.Now().Format(time.RFC3339)))
}
```

**Why it happens:** Hydration walks the server-rendered DOM and matches it node-for-node against the client's initial tree. Browser-only branches, non-deterministic values (like `time.Now()` or `math/rand`), missing `h.Tbody` inside `h.Table`, or state written only in `rx.Effect` cause server HTML and client DOM to diverge (triggering a clean CSR fallback).

**Fix:** Keep the initial render deterministic on both SSR and client, and read browser-only or live-clock values inside `rx.Effect` or `h.OnMount`:

```go
func Status(ctx context.Context) h.Node {
	clock := rx.New("—")
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		clock.Set(time.Now().Format(time.RFC3339))
	})
	return h.P(h.Text(clock.Get))
}
```

---

### FW-RPC-CSRF

**Trigger:**

```go
// A cross-origin browser page POSTs to /_fw/rpc/notes.save without being trusted.
// Server rejects the request with HTTP 403 and code FW-RPC-CSRF.
```

**Why it happens:** GoWebFrameWerks protects state-changing RPC endpoints with Go's `http.CrossOriginProtection`. Any cross-origin browser request whose `Origin` / `Sec-Fetch-Site` header does not match the server host is blocked with `FW-RPC-CSRF`.

**Fix:** Send requests from the same origin, or explicitly allow trusted cross-origin frontends with `rpc.WithTrustedOrigins` on the server handler:

```go
// Server-only (!js || !wasm)
rpc.WithTrustedOrigins("https://app.example.com")
```

---

### FW-RUNTIME-EXIT

**Trigger:**

```go
// Raw syscall/js callback panics without recovery, or Wasm hits the 4 GiB limit.
js.Global().Set("myHook", js.FuncOf(func(_ js.Value, args []js.Value) any {
	return args[0].String() // Panics if args is empty, exiting the Go Wasm runtime.
}))
```

**Why it happens:** An unrecovered panic inside a raw `js.FuncOf` callback — or an out-of-memory trap at the 4 GiB `wasm32` linear-memory ceiling — terminates the Go WebAssembly runtime permanently until page reload.

**Fix:** Wrap JS-facing callbacks with `app.Expose` (or `interop.SafeFunc`) and read arguments with `interop.Arg*` helpers. Monitor heap growth proactively with `app.WatchMemoryPressure` (see [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md)):

```go
app.Expose(ctx, "myHook", func(args []any) any {
	s, _ := interop.ArgString(args, 0)
	return s
})
```

---

### FW-CONC-PANIC

**Trigger:**

```go
app.Go(ctx, func(_ context.Context) {
	panic("unexpected nil record")
})
```

**Why it happens:** GoWebFrameWerks recovers panics inside `app.Go`, event handlers, render, and flush boundaries and wraps them with code `FW-CONC-PANIC` so a single bug does not tear down the whole application.

**Fix:** Fix the root panic condition, and wrap fragile subtrees in `h.ErrorBoundary` (or register `app.WithOnError`) so failures degrade gracefully and surface diagnostics:

```go
h.ErrorBoundary(
	func(err error, reset func()) h.Node {
		return h.Div(
			h.P(h.T(err.Error())),
			h.Button(h.Type("button"), h.Click(reset), h.T("Retry")),
		)
	},
	func(bCtx context.Context) h.Node {
		return h.Div(h.T("Protected subtree"))
	},
)
```

---

### FW-VET-GLOBAL-SIGNAL

**Trigger:**

```go
// Package-level mutable signal shared across every SSR request and test.
var currentUser = rx.New("guest")
```

**Why it happens:** On the SSR server, package-level mutable signals persist across concurrent requests from different users, leaking private state and introducing data races. `fw vet` reports `FW-VET-GLOBAL-SIGNAL` statically before runtime.

**Fix:** Scope state to a component instance or request context using `rx.NewKey[T]()` with `rx.Provide` / `rx.Use`:

```go
var userKey = rx.NewKey[*rx.Signal[string]]()

func WithUser(ctx context.Context, name string) context.Context {
	return rx.Provide(ctx, userKey, rx.New(name))
}

func UserBadge(ctx context.Context) h.Node {
	user, ok := rx.Use(ctx, userKey)
	if !ok {
		return h.Span(h.T("guest"))
	}
	return h.Span(h.Text(user.Get))
}
```

**Build tags:** `fw vet` checks only the files the server can build. A file named `*_js.go` or `*_wasm.go`, or one whose `//go:build` line needs the `js` or `wasm` tag (such as `js && wasm`), is skipped. A file that some server build includes, such as `js || linux`, is checked. A signal that only exists in the browser can therefore go in a `//go:build js && wasm` file, with a server-side stand-in in a `//go:build !(js && wasm)` file. The hint names this split.

---

## Inspecting & Registering Codes in Application Code

Use package `fwerr` (zero `fmt`, zero `reflect` — safe in both native and `js/wasm` builds) to branch on canonical `FW-*` codes or register your own domain codes:

```go
package myapp

import (
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/fwerr"
)

const ErrQuotaExceeded fwerr.Code = "MYAPP-QUOTA-EXCEEDED"

func init() {
	_ = fwerr.Register(fwerr.Entry{
		Code:        ErrQuotaExceeded,
		Recoverable: true,
		Headline:    "Workspace storage quota exceeded",
		Fix:         "Archive unused records or upgrade the workspace plan.",
	})
}

func HandleError(err error) string {
	// Checks the full error unwrap chain (app.CodeOf and app.IsCode are aliases).
	if fwerr.Is(err, "FW-RPC-CSRF") {
		return "Session origin was rejected. Refresh the page and try again."
	}
	if fwerr.Is(err, string(ErrQuotaExceeded)) {
		return "Storage limit reached."
	}
	if code := fwerr.CodeOf(err); code != "" {
		return "Request failed (" + code + ")."
	}
	return err.Error()
}

func NewQuotaError(cause error) error {
	return errors.Join(fwerr.New(ErrQuotaExceeded, "", cause))
}
```

Custom codes must follow uppercase `PREFIX-NAME` syntax and cannot use the reserved `FW-` prefix (`fwerr.ErrReservedCode`).
