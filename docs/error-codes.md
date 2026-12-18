# GoWebFrameWerks Error Code Catalog

Generated from `internal/errcode/errcode.go`. Every framework panic and structured error uses a canonical `FW-*` code from this catalog.

| Code | Family | Recoverable | Headline | Remediation |
| --- | --- | --- | --- | --- |
| `FW-RX-CYCLE` | `rx` | false | Reactive flush cycle limit exceeded | Break the circular Signal.Set inside Effect or guard with equality checks. |
| `FW-RX-STALE-TRACK` | `rx` | false | Signal.Get called with nil or escaped *rx.Track | Use sig.Get(t) only synchronously inside the reactive closure that received t, or call sig.Peek() / sig.Get(rx.Untracked). |
| `FW-RX-MEMO-WRITE` | `rx` | false | Signal.Set called inside rx.Memo computation | Memos must be pure derived computations; move side-effect writes into rx.Effect or event handlers. |
| `FW-RX-DUP-KEY` | `rx` | true | Duplicate key in rx.KeyedList | Ensure keyFn returns a unique key per row. |
| `FW-RX-NO-OWNER` | `rx` | false | Reactive scope requires an rx.Owner | Pass the component or branch ctx carrying an active rx.Owner. |
| `FW-PARALLEL-NO-POOL` | `parallel` | false | Worker booted without an app.ParallelRunner | Register app.WithParallel(parallel.NewPool(reg)) in app.New. |
| `FW-PARALLEL-DUP-TASK` | `parallel` | false | Duplicate or invalid parallel task name | Use a unique valid task identifier in parallel.Define / DefineStream. |
| `FW-PARALLEL-WORKER-DIED` | `parallel` | true | Parallel worker crashed or terminated unexpectedly | Check worker panic logs; the pool restarts crashed workers automatically. |
| `FW-PARALLEL-COI-REQUIRED` | `parallel` | true | SharedArrayBuffer requires cross-origin isolation | Enable app.WithCrossOriginIsolation() or use parallel.Bytes (Transferable). |
| `FW-PARALLEL-FALLBACK` | `parallel` | true | Parallel pool fell back from Web Workers to main-thread goroutines | Load the app via the GoWebFrameWerks loader (window.__FW_LOADER__) in a Web Worker-capable browser to enable multi-core execution. |
| `FW-HYDRATE-MISMATCH` | `hydrate` | true | SSR DOM did not match client hydration tree | Ensure SSR and initial client render produce identical markup and avoid browser-only branches during initial mount. |
| `FW-HYDRATE-VERSION-SKEW` | `hydrate` | true | SSR build hash differs from loaded Wasm binary | Falling back to clean CSR mount; reload page to sync client and server versions. |
| `FW-HYDRATE-BOOT-CORRUPT` | `hydrate` | true | Invalid __fw_boot JSON payload | Inspect server boot serialization for malformed JSON. |
| `FW-HYDRATE-MISSING-ROOT` | `hydrate` | false | Mount target selector not found in DOM | Ensure the document contains the target mount element (e.g. #app). |
| `FW-APP-BLOCKING-HANDLER` | `app` | false | Blocking async or Promise call inside synchronous DOM event handler | Move async work or Promise awaits into app.Go(ctx, fn) or rx.Action instead of blocking inside a synchronous DOM event callback. |
| `FW-SSR-HEADERS-FLUSHED` | `ssr` | true | Attempted to write cookies or headers after streaming flush | Move rpc.SetCookie / rpc.ResponseHeader into a blocking router.Loaded loader or guard. |
| `FW-SSR-HEAD-FLUSHED` | `ssr` | true | head.* invoked inside a deferred Suspense branch after flush | Place SEO head.* tags outside deferred h.Suspense boundaries. |
| `FW-FOR-UNSTRINGABLE-KEY` | `for` | false | h.For key type cannot be stringified without fmt or reflect | Use a primitive comparable key (string, int, uint, float, bool) or implement KeyString() string or String() string. |
| `FW-ROUTER-CONFLICT` | `router` | false | Conflicting route patterns in router.Mux | Disambiguate overlapping route patterns following Go net/http.ServeMux precedence. |
| `FW-ROUTER-REDIRECT-LOOP` | `router` | true | Router exceeded maximum redirect depth (8) | Check guard redirect conditions to prevent cyclic redirects. |
| `FW-ROUTER-HASH-WITH-SSR` | `router` | false | router.WithHashMode cannot be combined with SSR | Use History mode for SSR or set ssrMode to csr for Hash mode. |
| `FW-RPC-UNREGISTERED` | `rpc` | false | Registered RPC contract has no server handler | Attach a server handler with rpc.Handle(app, proc, fn) before calling a.Handler(). |
| `FW-RPC-DUP-NAME` | `rpc` | false | Duplicate RPC procedure name in registry | Assign a unique name to each rpc.Query, rpc.Action, or rpc.Stream. |
| `FW-RPC-INVALID-NAME` | `rpc` | false | Invalid RPC procedure name | Names must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$. |
| `FW-RPC-ACTION-IN-SSR` | `rpc` | true | rpc.Action called during SSR GET render | Only rpc.Query may run during SSR; invoke rpc.Action from client events. |
| `FW-RPC-CSRF` | `rpc` | true | Cross-origin RPC request blocked by CSRF protection | Ensure requests originate from a trusted origin with matching Content-Type. |
| `FW-RPC-TOO-LARGE` | `rpc` | true | RPC request body exceeded MaxBodyBytes limit | Reduce payload size or configure rpc.WithMaxBodyBytes. |
| `FW-RPC-TIMEOUT` | `rpc` | true | RPC handler exceeded execution timeout | Optimize the handler or configure rpc.WithTimeout. |
| `FW-RPC-BAD-REQUEST` | `rpc` | true | Malformed RPC request payload | Verify client and server request DTO schemas match. |
| `FW-RPC-INTERNAL` | `rpc` | true | Internal server error during RPC execution | Inspect server logs using the returned request_id. |
| `FW-SEC-UNSAFE-URL` | `sec` | true | Blocked disallowed URL protocol | Use http, https, mailto, tel, or relative URLs (or explicit h.UnsafeURL if audited). |
| `FW-SEC-UNSAFE-ATTR` | `sec` | true | Blocked unsafe HTML attribute (on* or srcdoc) | Use typed h.On* event builders instead of raw on* attributes. |
| `FW-SEC-CSP-VIOLATION` | `sec` | true | Content Security Policy violation detected | Avoid inline scripts/styles; use css.Style/Bind* and nonce-bearing tags. |
| `FW-SEC-RAW-CSS-ESCAPE` | `sec` | true | Rejected unsafe characters in CSS custom property or raw declaration | Remove ';', '{', '}', '</style', or disallowed url() values. |
| `FW-BUILD-TYPE` | `build` | true | Go type or compilation error | Inspect the reported file:line and hint. |
| `FW-BUILD-TINYGO-SCHEDULER` | `build` | false | TinyGo -scheduler=none incompatible with async packages | Use -scheduler=asyncify or remove goroutine/RPC/Resource/parallel imports. |
| `FW-MCP-AMBIGUOUS-TARGET` | `mcp` | true | Ambiguous Go AST edit target | Specify explicit file paths in fw.json targets. |
| `FW-MCP-AST-VERIFY` | `mcp` | true | Generated Go AST edit failed type verification | Review the dryRun diff and fix target types. |
| `FW-VET-GLOBAL-SIGNAL` | `vet` | true | Package-level mutable rx.Signal in shared/SSR package | Move signal into a component struct or request-scoped rx.Provide. |
| `FW-VET-EFFECT-SSR` | `vet` | true | rx.Effect writes component state skipped during SSR initial render | Use rx.WatchSync for synchronous reactive updates or rx.NewMemo for derived values; reserve rx.Effect for post-mount client side effects. |
| `FW-CONC-PANIC` | `conc` | true | Recovered panic inside app.Go or event boundary | Fix the panic root cause; ErrorBoundary contained the crash. |
| `FW-CONC-LEAK` | `conc` | true | Leaked reactive Owner, JS listener, worker, or goroutine detected | Ensure async resources attach to component ctx and release on disposal. |
| `FW-SSR-STREAM-ERR` | `ssr` | false | Streaming SSR Suspense chunk failed on the server (sanitized client error) | Inspect server error handler logs (`app.WithErrorHandler`) for full cause. |
