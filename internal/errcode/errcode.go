// Package errcode is the single-source registry of structured FW-* error codes
// across GoWebFrameWerks. It uses only the Go standard library with zero
// reflection so it stays tiny in both native and WebAssembly builds.
package errcode

import "errors"

// Code identifies a canonical GoWebFrameWerks diagnostic or runtime error.
type Code string

const (
	// Reactivity (rx)
	RXCycle Code = "FW-RX-CYCLE"
	// RXStaleTrack reports: Signal.Get called with nil or escaped *rx.Track.
	RXStaleTrack Code = "FW-RX-STALE-TRACK"
	// RXMemoWrite reports: Signal.Set called inside rx.Memo computation.
	RXMemoWrite Code = "FW-RX-MEMO-WRITE"
	// RXDupKey reports: Duplicate key in rx.KeyedList.
	RXDupKey Code = "FW-RX-DUP-KEY"
	// RXNoOwner reports: Reactive scope requires an rx.Owner.
	RXNoOwner Code = "FW-RX-NO-OWNER"
	// RXPersistNilCodec reports: rx.Persist given a nil codec Encode or Decode.
	RXPersistNilCodec Code = "FW-RX-PERSIST-NIL-CODEC"
	// RXPersistNilLoader reports: rx.Persist given a nil loader function.
	RXPersistNilLoader Code = "FW-RX-PERSIST-NIL-LOADER"
	// RXPersistNilBag reports: persist operation on a nil rx.PersistBag.
	RXPersistNilBag Code = "FW-RX-PERSIST-NIL-BAG"
	// RXPersistWire reports: persist wire payload that does not decode.
	RXPersistWire Code = "FW-RX-PERSIST-WIRE"

	// Parallelism (parallel)
	ParallelNoPool Code = "FW-PARALLEL-NO-POOL"
	// ParallelDupTask reports: Duplicate or invalid parallel task name.
	ParallelDupTask Code = "FW-PARALLEL-DUP-TASK"
	// ParallelWorkerDied reports: Parallel worker crashed or terminated unexpectedly.
	ParallelWorkerDied Code = "FW-PARALLEL-WORKER-DIED"
	// ParallelCOIRequired reports: SharedArrayBuffer requires cross-origin isolation.
	ParallelCOIRequired Code = "FW-PARALLEL-COI-REQUIRED"
	// ParallelFallback reports: Parallel pool fell back from Web Workers to main-thread goroutines.
	ParallelFallback Code = "FW-PARALLEL-FALLBACK"
	// ParallelFallbackAlias is the spelling the worker-pool trace marker has always
	// emitted for ParallelFallback; it is kept as a second code string so existing
	// trace consumers keep matching. Both names describe the same condition.
	ParallelFallbackAlias Code = "FW-PAR-FALLBACK"

	// Hydration & SSR (app)
	HydrateMismatch Code = "FW-HYDRATE-MISMATCH"
	// HydrateVersionSkew reports: SSR build hash differs from loaded Wasm binary.
	HydrateVersionSkew Code = "FW-HYDRATE-VERSION-SKEW"
	// HydrateBootCorrupt reports: Invalid __fw_boot JSON payload.
	HydrateBootCorrupt Code = "FW-HYDRATE-BOOT-CORRUPT"
	// HydrateMissingRoot reports: Mount target selector not found in DOM.
	HydrateMissingRoot Code = "FW-HYDRATE-MISSING-ROOT"
	// AppBlockingHandler reports: Blocking async or Promise call inside synchronous DOM event handler.
	AppBlockingHandler Code = "FW-APP-BLOCKING-HANDLER"
	// SSRHeadersFlushed reports: Attempted to write cookies or headers after streaming flush.
	SSRHeadersFlushed Code = "FW-SSR-HEADERS-FLUSHED"
	// SSRHeadFlushed reports: head.* invoked inside a deferred Suspense branch after flush.
	SSRHeadFlushed Code = "FW-SSR-HEAD-FLUSHED"
	// SSRStreamErr reports: Streaming SSR Suspense chunk failed on the server.
	SSRStreamErr Code = "FW-SSR-STREAM-ERR"

	// UI Builders & Control Flow (h)
	ForUnstringableKey Code = "FW-FOR-UNSTRINGABLE-KEY"
	// IFrameInvalid reports: h.IFrame got an option it cannot render, such as an empty Title or an unknown Sandbox, Allow, ReferrerPolicy or Loading value.
	IFrameInvalid Code = "FW-IFRAME-INVALID"

	// Router (router)
	RouterConflict Code = "FW-ROUTER-CONFLICT"
	// RouterRedirectLoop reports: Router exceeded maximum redirect depth (8).
	RouterRedirectLoop Code = "FW-ROUTER-REDIRECT-LOOP"
	// RouterHashWithSSR reports: router.WithHashMode cannot be combined with SSR.
	RouterHashWithSSR Code = "FW-ROUTER-HASH-WITH-SSR"

	// RPC (rpc)
	RPCUnregistered Code = "FW-RPC-UNREGISTERED"
	// RPCDupName reports: Duplicate RPC procedure name in registry.
	RPCDupName Code = "FW-RPC-DUP-NAME"
	// RPCInvalidName reports: Invalid RPC procedure name.
	RPCInvalidName Code = "FW-RPC-INVALID-NAME"
	// RPCActionInSSR reports: rpc.Action called during SSR GET render.
	RPCActionInSSR Code = "FW-RPC-ACTION-IN-SSR"
	// RPCCSRF reports: Cross-origin RPC request blocked by CSRF protection.
	RPCCSRF Code = "FW-RPC-CSRF"
	// RPCTooLarge reports: RPC request body exceeded MaxBodyBytes limit.
	RPCTooLarge Code = "FW-RPC-TOO-LARGE"
	// RPCTimeout reports: RPC handler exceeded execution timeout.
	RPCTimeout Code = "FW-RPC-TIMEOUT"
	// RPCBadRequest reports: Malformed RPC request payload.
	RPCBadRequest Code = "FW-RPC-BAD-REQUEST"
	// RPCInternal reports: Internal server error during RPC execution.
	RPCInternal Code = "FW-RPC-INTERNAL"
	// RPCFormBusy reports: A form submission is already in flight.
	RPCFormBusy Code = "FW-RPC-FORM-BUSY"
	// RPCUnauthorized reports: HTTP 401 response without a framework error body.
	RPCUnauthorized Code = "FW-RPC-UNAUTHORIZED"
	// RPCNotFound reports: HTTP 404 response without a framework error body.
	RPCNotFound Code = "FW-RPC-NOT-FOUND"
	// RPCRateLimited reports: HTTP 429 response without a framework error body.
	RPCRateLimited Code = "FW-RPC-RATE-LIMITED"
	// RPCUnavailable reports: HTTP 503 response without a framework error body.
	RPCUnavailable Code = "FW-RPC-UNAVAILABLE"

	// Security (h, css, sanitize)
	SecUnsafeURL Code = "FW-SEC-UNSAFE-URL"
	// SecUnsafeAttr reports: Blocked unsafe HTML attribute (on*, srcdoc, or style).
	SecUnsafeAttr Code = "FW-SEC-UNSAFE-ATTR"
	// SecCSPViolation reports: Content Security Policy violation detected.
	SecCSPViolation Code = "FW-SEC-CSP-VIOLATION"
	// SecRawCSSEscape reports: Rejected unsafe characters in CSS custom property or raw declaration.
	SecRawCSSEscape Code = "FW-SEC-RAW-CSS-ESCAPE"

	// CSS class collisions (css)
	CSSClassCollision Code = "FW-CSS-CLASS-COLLISION"
	// CSSBadDecl reports: css.Decls got a malformed declaration list or an unknown property.
	CSSBadDecl Code = "FW-CSS-BAD-DECL"

	// Images (h at runtime, cmd/fw at build time)
	// ImageManifest reports: fw-images.json is not valid or names an unsafe path.
	ImageManifest Code = "FW-IMAGE-MANIFEST"
	// ImageSource reports: fw build rejected a source picture (symlink, bad header, too many pixels, unreadable).
	ImageSource Code = "FW-IMAGE-SOURCE"
	// ImageEncoder reports: fw build needs an external encoder that is not on PATH, or the encoder failed.
	ImageEncoder Code = "FW-IMAGE-ENCODER"
	// ImageVariant reports: a variant listed in fw-images.json is missing or has the wrong size on disk.
	ImageVariant Code = "FW-IMAGE-VARIANT"

	// Build, Vet & MCP (cmd/fw)
	BuildType Code = "FW-BUILD-TYPE"
	// BuildFailed reports: a build failed for a reason no compiler diagnostic names.
	BuildFailed Code = "FW-BUILD-FAILED"
	// DevServer reports: fw dev built the app server but it did not start or accept connections.
	DevServer Code = "FW-DEV-SERVER"
	// BuildIslands reports: fw build --islands cannot resolve the project module path.
	BuildIslands Code = "FW-BUILD-ISLANDS"
	// BuildTinyGoScheduler reports: TinyGo -scheduler=none incompatible with async packages.
	BuildTinyGoScheduler Code = "FW-BUILD-TINYGO-SCHEDULER"
	// ExportCollision reports: fw export would overwrite a public file with a generated file of the same name.
	ExportCollision Code = "FW-EXPORT-COLLISION"
	// CheckVersion reports: fw check found a framework or Wire module requirement that names no release or that the selected versions cannot satisfy together.
	CheckVersion Code = "FW-CHECK-VERSION"
	// CheckProvider reports: fw check found a Wire provider package imported without its module required in go.mod.
	CheckProvider Code = "FW-CHECK-PROVIDER"
	// CheckBinding reports: fw check found a typed procedure that is called but not served, or registered but never called, in the project source.
	CheckBinding Code = "FW-CHECK-BINDING"
	// CheckDeploy reports: fw check found deployment settings that cannot be used together, or a production build or Wire document that refers to the development MCP endpoint.
	CheckDeploy Code = "FW-CHECK-DEPLOY"
	// MCPAmbiguousTarget reports: Ambiguous Go AST edit target.
	MCPAmbiguousTarget Code = "FW-MCP-AMBIGUOUS-TARGET"
	// MCPASTVerify reports: Generated Go AST edit failed type verification.
	MCPASTVerify Code = "FW-MCP-AST-VERIFY"
	// MCPA11y reports: fw_a11y_audit could not finish.
	MCPA11y Code = "FW-MCP-A11Y"
	// MCPStyles reports: fw_styles or fw_css_coverage could not finish.
	MCPStyles Code = "FW-MCP-STYLES"
	// MCPScreenshotUnsupported reports: fw_snapshot includeScreenshot=true returned no screenshot.
	MCPScreenshotUnsupported Code = "FW-MCP-SCREENSHOT-UNSUPPORTED"
	// MCPEmulate reports: fw_emulate or fw_matrix could not apply or measure a browser environment.
	MCPEmulate Code = "FW-MCP-EMULATE"
	// MCPPageLost reports: the page disconnected after a call that can change state reached it, so the call may or may not have run; it was not sent again.
	MCPPageLost Code = "FW-MCP-PAGE-LOST"
	// VetGlobalSignal reports: Package-level mutable rx.Signal in shared/SSR package.
	VetGlobalSignal Code = "FW-VET-GLOBAL-SIGNAL"
	// VetEffectSSR reports: rx.Effect writes component state skipped during SSR initial render.
	VetEffectSSR Code = "FW-VET-EFFECT-SSR"
	// VetCSPWildcard reports: a CSP source given to app.CSPSources is a bare scheme or a wildcard.
	VetCSPWildcard Code = "FW-VET-CSP-WILDCARD"
	// VetBranchContext reports: a branch callback of h.If, h.Key, h.For or a
	// similar builder shadows a page context that was rebound with rx.Provide,
	// context.WithValue or i18n.WithLocale, and the builder is not wrapped in h.WithContext.
	VetBranchContext Code = "FW-VET-BRANCH-CTX"
	// VetDevtoolsTest reports: devtools.Break or devtools.Probe is called from a _test.go file outside the devtools package.
	VetDevtoolsTest Code = "FW-VET-DEVTOOLS-TEST"

	// Dev tools (devtools)
	// DevtoolsUnavailable reports: a devtools break point or probe was used in a build without -tags fwdev.
	DevtoolsUnavailable Code = "FW-DEVTOOLS-UNAVAILABLE"
	// DevtoolsBreakConfig reports: devtools.ConfigureBreak got a bad label, mode or hit limit, or the break table is full.
	DevtoolsBreakConfig Code = "FW-DEVTOOLS-BREAK-CONFIG"
	// DevtoolsBreakCondition reports: a devtools break condition is not of the form field op value.
	DevtoolsBreakCondition Code = "FW-DEVTOOLS-BREAK-CONDITION"

	// Concurrency & Runtime (app, runtime)
	ConcPanic Code = "FW-CONC-PANIC"
	// ConcLeak reports: Leaked reactive Owner, JS listener, worker, or goroutine detected.
	ConcLeak Code = "FW-CONC-LEAK"
	// RuntimeExit reports: Fatal Go WebAssembly runtime exit, OOM, or unrecovered raw JS callback panic.
	RuntimeExit Code = "FW-RUNTIME-EXIT"

	// App Config & Router/Parallel extensions
	AppInvalidConfig Code = "FW-APP-INVALID-CONFIG"
	// AppCSPSource reports: a Content-Security-Policy source from app.CSP or app.CSPForPath is empty or holds a separator, whitespace, control or non-ASCII byte.
	AppCSPSource Code = "FW-APP-CSP-SOURCE"
	// RouterLoaderEncode reports: Loader result could not be encoded for SSR hydration.
	RouterLoaderEncode Code = "FW-ROUTER-LOADER-ENCODE"
	// RouterNotFound reports: No route matched request path.
	RouterNotFound Code = "FW-ROUTER-NOT-FOUND"
	// ParallelNoCodec reports: Parallel task payload requires WithCodec for wire round-trip.
	ParallelNoCodec Code = "FW-PARALLEL-NO-CODEC"
	// AppMaintenance reports: Write rejected while the app is in read-only maintenance mode.
	AppMaintenance Code = "FW-APP-MAINTENANCE"
	// DBInvalidArgument reports: Nil or invalid argument passed to a db bind helper.
	DBInvalidArgument Code = "FW-DB-INVALID-ARG"
	// ColumnCapacity reports: String pool exceeded its uint32 ID capacity.
	ColumnCapacity Code = "FW-COLUMN-CAPACITY"

	// Performance diagnostics (devtools)
	PerfHeapBudget Code = "FW-PERF-HEAP-BUDGET"

	// Web workers (web/workers)
	WorkersClosed      Code = "FW-WORKERS-CLOSED"
	WorkersUnsupported Code = "FW-WORKERS-UNSUPPORTED"
	WorkersInvalidURL  Code = "FW-WORKERS-INVALID-URL"
	WorkersError       Code = "FW-WORKERS-ERROR"

	// Chrome DevTools Protocol client (cmd/fw/internal/cdp)
	CDPConnect Code = "FW-CDP-CONNECT"
	// CDPTimeout reports: A Chrome DevTools Protocol command received no reply before its deadline.
	CDPTimeout Code = "FW-CDP-TIMEOUT"
	// CDPClosed reports: The Chrome DevTools Protocol connection closed while a command was pending or before it was sent.
	CDPClosed Code = "FW-CDP-CLOSED"
	// CDPProtocol reports: The browser answered a Chrome DevTools Protocol command with an error.
	CDPProtocol Code = "FW-CDP-PROTOCOL"
	// CDPTooLarge reports: A Chrome DevTools Protocol message exceeded the size limit.
	CDPTooLarge Code = "FW-CDP-TOO-LARGE"
	// CDPUnsupported reports: The browser does not implement a Chrome DevTools Protocol method the framework tooling needs.
	CDPUnsupported Code = "FW-CDP-UNSUPPORTED"

	// Managed browsers (cmd/fw dev server)
	BrowserNotFound Code = "FW-BROWSER-NOT-FOUND"
	// BrowserLaunch reports: A managed headless browser failed to start or to report its DevTools endpoint.
	BrowserLaunch Code = "FW-BROWSER-LAUNCH"
	// BrowserLimit reports: The dev server already owns the maximum number of managed browsers.
	BrowserLimit Code = "FW-BROWSER-LIMIT"
	// BrowserConnectTimeout reports: A managed browser opened its page but the page never connected to the agent hub.
	BrowserConnectTimeout Code = "FW-BROWSER-CONNECT-TIMEOUT"
	// BrowserUnknown reports: No managed browser has the requested id.
	BrowserUnknown Code = "FW-BROWSER-UNKNOWN"
	// BrowserNotManaged reports: The operation needs a browser the dev server started, and the session is a manual tab.
	BrowserNotManaged Code = "FW-BROWSER-NOT-MANAGED"
	// BrowserCleanup reports: A stopped managed browser left a process or its profile directory behind.
	BrowserCleanup Code = "FW-BROWSER-CLEANUP"

	// Live session telemetry (cmd/fw dev server: fw_console, fw_network, fw_wait_for, fw_screenshot)
	TelemetryWaitTimeout Code = "FW-TELEMETRY-WAIT-TIMEOUT"
	// TelemetryWaitInvalid reports: fw_wait_for got an unknown condition or lacks a field the condition needs.
	TelemetryWaitInvalid Code = "FW-TELEMETRY-WAIT-INVALID"
	// TelemetrySelectorNotFound reports: fw_screenshot selector is invalid or matched no element with a visible area.
	TelemetrySelectorNotFound Code = "FW-TELEMETRY-SELECTOR-NOT-FOUND"

	// Network fault injection (cmd/fw dev server: fw_net_fault, fw_offline)
	// NetFaultInvalid reports: fw_net_fault got a rule that matches nothing, does nothing or contradicts itself.
	NetFaultInvalid Code = "FW-NETFAULT-INVALID"
	// NetFaultNoSocket reports: fw_net_fault closeSockets matched no open WebSocket.
	NetFaultNoSocket Code = "FW-NETFAULT-NO-SOCKET"
	// Performance recording (cmd/fw dev server: fw_trace, fw_cpu_profile, fw_metrics)
	// PerfRecord reports: A trace, CPU profile or metrics read could not be completed.
	PerfRecord Code = "FW-PERF-RECORD"
	// Debugging with Delve (cmd/fw)
	// DebugDlvMissing reports: The dlv (Delve) debugger is not installed or FW_DLV points to nothing.
	DebugDlvMissing Code = "FW-DEBUG-DLV-MISSING"
	// DebugStart reports: dlv failed to start or never reported its API address.
	DebugStart Code = "FW-DEBUG-START"
	// DebugTarget reports: A debug target is malformed or could not be prepared.
	DebugTarget Code = "FW-DEBUG-TARGET"
	// DebugLimit reports: The maximum number of debug sessions is already running.
	DebugLimit Code = "FW-DEBUG-LIMIT"
	// DebugUnknown reports: No debug session has the requested id, or it was stopped.
	DebugUnknown Code = "FW-DEBUG-UNKNOWN"
	// DebugBreakpoint reports: dlv refused to set or clear a breakpoint.
	DebugBreakpoint Code = "FW-DEBUG-BREAKPOINT"
	// DebugRunning reports: The request needs a stopped program but a command is still running.
	DebugRunning Code = "FW-DEBUG-RUNNING"
	// DebugExited reports: The debugged program or dlv has exited.
	DebugExited Code = "FW-DEBUG-EXITED"
	// DebugTimeout reports: A debug command did not stop in time and the program was halted.
	DebugTimeout Code = "FW-DEBUG-TIMEOUT"
	// DebugRPC reports: dlv answered a request with an error.
	DebugRPC Code = "FW-DEBUG-RPC"
	// DebugEvalRefused reports: The expression could call a function or is not a single Go expression.
	DebugEvalRefused Code = "FW-DEBUG-EVAL-REFUSED"
	// DebugVSCode reports: launch.json cannot be updated without losing data.
	DebugVSCode Code = "FW-DEBUG-VSCODE"

	// Replay JSON decoding (replay)
	ReplayDecode Code = "FW-REPLAY-DECODE"
	// ReplayDiverged reports a replayed step whose DOM differs from its recorded hash.
	ReplayDiverged Code = "FW-REPLAY-DIVERGED"
	// ReplayRun reports a replay that could not run on its target.
	ReplayRun Code = "FW-REPLAY-RUN"

	// Content frontmatter (content)
	ContentFrontmatter Code = "FW-CONTENT-FRONTMATTER"

	// Validation (validate)
	ValidatePattern Code = "FW-VALIDATE-PATTERN"

	// Tailwind-style utilities (css/tw)
	TWInvalidToken Code = "FW-TW-INVALID-TOKEN"
)

// Spec describes static metadata for one canonical error code.
type Spec struct {
	Code         Code
	Family       string
	Headline     string
	Remediation  string
	Recoverable  bool
	ModeBehavior string
}

var catalog = []Spec{
	{RXCycle, "rx", "Reactive flush cycle limit exceeded", "Break the circular Signal.Set inside Effect or guard with equality checks.", false, "always-panic"},
	{RXStaleTrack, "rx", "Signal.Get called with nil or escaped *rx.Track", "Use sig.Get(t) only synchronously inside the reactive closure that received t, or call sig.Peek() / sig.Get(rx.Untracked).", false, "always-panic"},
	{RXMemoWrite, "rx", "Signal.Set called inside rx.Memo computation", "Memos must be pure derived computations; move side-effect writes into rx.Effect or event handlers.", false, "always-panic"},
	{RXDupKey, "rx", "Duplicate key in rx.KeyedList", "Ensure keyFn returns a unique key per row.", true, "always-panic"},
	{RXNoOwner, "rx", "Reactive scope requires an rx.Owner", "Pass the component or branch ctx carrying an active rx.Owner.", false, "always-panic"},
	{RXPersistNilCodec, "rx", "rx.Persist codec Encode or Decode is nil", "Pass a PersistCodec with both Encode and Decode set.", false, "always-error"},
	{RXPersistNilLoader, "rx", "rx.Persist loader function is nil", "Pass a non-nil loader to rx.Persist.", false, "always-error"},
	{RXPersistNilBag, "rx", "Persist operation on a nil rx.PersistBag", "Attach a PersistBag to the request context before rendering.", false, "always-error"},
	{RXPersistWire, "rx", "Persist wire payload does not decode", "Discard the payload; it was not produced by a matching server render.", true, "always-error"},

	{ParallelNoPool, "parallel", "Worker booted without an app.ParallelRunner", "Register app.WithParallel(parallel.NewPool(reg)) in app.New.", false, "always-error"},
	{ParallelDupTask, "parallel", "Duplicate or invalid parallel task name", "Use a unique valid task identifier in parallel.Define / DefineStream.", false, "always-panic"},
	{ParallelWorkerDied, "parallel", "Parallel worker crashed or terminated unexpectedly", "Check worker panic logs; the pool restarts crashed workers automatically.", true, "always-error"},
	{ParallelCOIRequired, "parallel", "SharedArrayBuffer requires cross-origin isolation", "Enable app.WithCrossOriginIsolation() or use parallel.Bytes (Transferable).", true, "always-error"},
	{ParallelFallback, "parallel", "Parallel pool fell back from Web Workers to main-thread goroutines", "Load the app via the GoWebFrameWerks loader (window.__FW_LOADER__) in a Web Worker-capable browser to enable multi-core execution.", true, "always-error"},
	{ParallelFallbackAlias, "par", "Alias of FW-PARALLEL-FALLBACK emitted by the worker-pool trace marker", "Same as FW-PARALLEL-FALLBACK: load the app via the GoWebFrameWerks loader (window.__FW_LOADER__) in a Web Worker-capable browser to enable multi-core execution.", true, "always-error"},
	{ParallelNoCodec, "parallel", "Parallel task payload requires WithCodec for wire round-trip", "Pass parallel.WithCodec(...) on Define / DefineStream for non-primitive payloads.", true, "always-error"},

	{HydrateMismatch, "hydrate", "SSR DOM did not match client hydration tree", "Ensure SSR and initial client render produce identical markup and avoid browser-only branches during initial mount.", true, "always-error"},
	{HydrateVersionSkew, "hydrate", "SSR build hash differs from loaded Wasm binary", "Falling back to clean CSR mount; reload page to sync client and server versions.", true, "always-error"},
	{HydrateBootCorrupt, "hydrate", "Invalid __fw_boot JSON payload", "Inspect server boot serialization for malformed JSON.", true, "always-error"},
	{HydrateMissingRoot, "hydrate", "Mount target selector not found in DOM", "Ensure the document contains the target mount element (e.g. #app).", false, "always-error"},
	{AppBlockingHandler, "app", "Blocking async or Promise call inside synchronous DOM event handler", "Move async work or Promise awaits into app.Go(ctx, fn) or rx.Action instead of blocking inside a synchronous DOM event callback.", false, "dev-panic-prod-skip"},
	{AppInvalidConfig, "app", "Invalid application configuration", "Fix the invalid option or argument passed to app.New or runtime setup.", false, "always-panic"},
	{AppCSPSource, "app", "A Content-Security-Policy source is empty or holds a separator, whitespace, control or non-ASCII byte", "Pass each source as one token with no ';', ',' or whitespace, such as https://cdn.example.com or 'self'. Use CSPSources.Validate to check the value before app.CSP panics with this code.", false, "always-panic"},
	{SSRHeadersFlushed, "ssr", "Attempted to write cookies or headers after streaming flush", "Move rpc.SetCookie / rpc.ResponseHeader into a blocking router.Loaded loader or guard.", true, "always-error"},
	{SSRHeadFlushed, "ssr", "head.* invoked inside a deferred Suspense branch after flush", "Place SEO head.* tags outside deferred h.Suspense boundaries.", true, "always-error"},
	{SSRStreamErr, "ssr", "Streaming SSR Suspense chunk failed on the server", "Inspect server error handler logs (app.WithErrorHandler) for full cause.", false, "always-error"},
	{ForUnstringableKey, "for", "No longer raised by h.For/h.ForSlice: keys of any comparable type are interned", "No action needed; any comparable key works. Implement KeyString() string or String() string only to control the SSR hydration marker text.", false, "always-panic"},
	{IFrameInvalid, "iframe", "h.IFrame option cannot be rendered: missing Title, an unknown Sandbox, Allow, ReferrerPolicy or Loading value, or an attribute set twice", "Give h.IFrame a non-empty Title and use only the documented Sandbox, Allow, ReferrerPolicy and Loading values; set src and the other frame attributes through IFrameOpts.", true, "always-error"},

	{RouterConflict, "router", "Conflicting route patterns in router.Mux", "Disambiguate overlapping route patterns following Go net/http.ServeMux precedence.", false, "always-panic"},
	{RouterRedirectLoop, "router", "Router exceeded maximum redirect depth (8)", "Check guard redirect conditions to prevent cyclic redirects.", true, "always-error"},
	{RouterHashWithSSR, "router", "router.WithHashMode cannot be combined with SSR", "Use History mode for SSR or set ssrMode to csr for Hash mode.", false, "always-error"},
	{RouterLoaderEncode, "router", "Loader result could not be encoded for SSR hydration", "Make the loader result type encodable by its route codec, or remove the codec.", false, "always-error"},
	{RouterNotFound, "router", "No route matched request path", "Register mux.NotFound(...) to customize the 404 response.", true, "always-error"},

	{RPCUnregistered, "rpc", "Registered RPC contract has no server handler", "Attach a server handler with rpc.Handle(app, proc, fn) before calling a.Handler().", false, "always-panic"},
	{RPCDupName, "rpc", "Duplicate RPC procedure name in registry", "Assign a unique name to each rpc.Query, rpc.Action, or rpc.Stream.", false, "always-panic"},
	{RPCInvalidName, "rpc", "Invalid RPC procedure name", "Names must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$.", false, "always-panic"},
	{RPCActionInSSR, "rpc", "rpc.Action called during SSR GET render", "Only rpc.Query may run during SSR; invoke rpc.Action from client events.", true, "always-error"},
	{RPCCSRF, "rpc", "Cross-origin RPC request blocked by CSRF protection", "Ensure requests originate from a trusted origin with matching Content-Type.", true, "always-error"},
	{RPCTooLarge, "rpc", "RPC request body exceeded MaxBodyBytes limit", "Reduce payload size or configure rpc.WithMaxBodyBytes.", true, "always-error"},
	{RPCTimeout, "rpc", "RPC handler exceeded execution timeout", "Optimize the handler or configure rpc.WithTimeout.", true, "always-error"},
	{RPCBadRequest, "rpc", "Malformed RPC request payload", "Verify client and server request DTO schemas match.", true, "always-error"},
	{RPCInternal, "rpc", "Internal server error during RPC execution", "Inspect server logs using the returned request_id.", true, "always-error"},
	{RPCFormBusy, "rpc", "A form submission is already in flight", "Wait for the pending submission to settle (IsPending) before submitting again.", true, "always-error"},
	{RPCUnauthorized, "rpc", "RPC request was not authorized (HTTP 401)", "Re-authenticate or supply valid credentials and retry.", true, "always-error"},
	{RPCNotFound, "rpc", "RPC endpoint or procedure was not found (HTTP 404)", "Check the endpoint URL/prefix and that the server registers this procedure.", true, "always-error"},
	{RPCRateLimited, "rpc", "RPC request was rate limited (HTTP 429)", "Respect Retry-After if present and retry with backoff.", true, "always-error"},
	{RPCUnavailable, "rpc", "RPC service is temporarily unavailable (HTTP 503)", "Retry after a short backoff or check upstream health.", true, "always-error"},

	{SecUnsafeURL, "sec", "Blocked disallowed URL protocol", "Use http, https, mailto, tel, or relative URLs (or explicit h.UnsafeURL if audited).", true, "always-error"},
	{SecUnsafeAttr, "sec", "Blocked unsafe HTML attribute (on*, srcdoc, or style)", "Use typed h.On* event builders instead of raw on* attributes, and css.Style / css.CustomProp or data-* attributes instead of inline style.", true, "always-error"},
	{SecCSPViolation, "sec", "Content Security Policy violation detected", "Avoid inline scripts/styles; use css.Style/Bind* and nonce-bearing tags.", true, "always-error"},
	{SecRawCSSEscape, "sec", "Rejected unsafe characters in CSS custom property or raw declaration", "Remove ';', '{', '}', '</style', or disallowed url() values.", true, "always-error"},
	{CSSClassCollision, "css", "Two different CSS rules hash to the same class name", "Rename one of the colliding rules or change its declarations so the 64-bit hash differs; production builds keep the first rule seen.", false, "dev-panic-prod-skip"},
	{CSSBadDecl, "css", "css.Decls got a malformed declaration list or an unknown property", "Write 'property: value' pairs separated by ';' and spell each property as a known CSS property or a custom property (a name that starts with two hyphens).", false, "always-panic"},

	{BuildType, "build", "Go type or compilation error", "Inspect the reported file:line and hint.", true, "always-error"},
	{BuildFailed, "build", "A build failed for a reason no compiler diagnostic names, such as an output directory that cannot be written", "Read the message; fix the disk, permission or tool it names and build again.", true, "always-error"},
	{DevServer, "dev", "fw dev built the app server but it did not start or accept connections", "Read the server's output on the terminal or with fw_server_log; the server must listen on the ADDR it is given.", true, "always-error"},
	{BuildIslands, "build", "fw build --islands cannot resolve the project module path", "Run fw build --islands in a project whose go.mod has a module directive.", true, "always-error"},
	{BuildTinyGoScheduler, "build", "TinyGo -scheduler=none incompatible with async packages", "Use -scheduler=asyncify or remove goroutine/RPC/Resource/parallel imports.", false, "always-error"},
	{ImageManifest, "image", "fw-images.json is not valid JSON, has an unsupported schema, or names an unsafe path", "Rebuild with fw build so the manifest is written by this release, and embed that file unchanged.", true, "always-error"},
	{ImageSource, "image", "fw build rejected a source picture: symlink, unreadable, unsupported type, or more pixels than images.maxPixels", "Replace the file with a regular JPEG, PNG or WebP picture of a sane size, or raise images.maxPixels in fw.json.", true, "always-error"},
	{ImageEncoder, "image", "fw build needs an external encoder (avifenc for avif, cwebp for webp) that is missing or failed", "Install avifenc or cwebp and put it on PATH, or remove the format from images.formats in fw.json.", true, "always-error"},
	{ImageVariant, "image", "A generated image variant is missing or does not match its recorded size", "Run fw build again; never serve a picture whose variant file was removed from the output directory.", true, "always-error"},
	{ExportCollision, "export", "fw export would overwrite a public file with a generated file of the same name", "Rename or remove the public file named in the error; the export owns that path.", true, "always-error"},
	{CheckVersion, "check", "fw check found a framework or Wire module requirement that names no release, or versions that cannot be used together", "Require a released GoWebFrameWerks version and a Wire version whose minimum framework version is no newer than the required one; run go mod tidy after changing go.mod.", true, "always-error"},
	{CheckProvider, "check", "fw check found a Wire provider package imported without its module in go.mod", "Require the provider module at the same version as GoWebFrameWire, or remove the import.", true, "always-error"},
	{CheckBinding, "check", "fw check found a typed procedure that is called but not served, or registered but never called, in the project source", "Register the handler with rpc.Handle, bind the procedure from the client, or remove the unused declaration.", true, "always-error"},
	{CheckDeploy, "check", "fw check found mixed gateway and in-app deployment settings, or a production reference to the development MCP endpoint", "Keep one deployment mode per program and Wire document, and keep /_fw/mcp behind //go:build fwdev.", true, "always-error"},
	{MCPAmbiguousTarget, "mcp", "Ambiguous Go AST edit target", "Specify explicit file paths in fw.json targets.", true, "always-error"},
	{MCPASTVerify, "mcp", "Generated Go AST edit failed type verification", "Review the dryRun diff and fix target types.", true, "always-error"},
	{MCPA11y, "mcp", "fw_a11y_audit could not finish", "Check that the managed browser and its page are still open (fw_browser_list), then run the audit again.", true, "always-error"},
	{MCPStyles, "mcp", "fw_styles or fw_css_coverage could not finish", "Check that the managed browser and its page are still open (fw_browser_list) and that the element still exists, then run the tool again.", true, "always-error"},
	{MCPScreenshotUnsupported, "mcp", "fw_snapshot was asked for a screenshot but the runtime returned none", "Call fw_snapshot without includeScreenshot, or use a browser session that captures screenshots.", false, "always-error"},
	{MCPEmulate, "mcp", "fw_emulate or fw_matrix could not apply or measure a browser environment", "Check the message; if the browser stopped answering, close the session with fw_browser_close and open a new one.", true, "always-error"},
	{MCPPageLost, "mcp", "The page disconnected after a call that can change state reached it, so the action may or may not have run; it was not sent again", "Check the page state (fw_signal_list, fw_snapshot) before repeating the action; a read is sent again on its own.", false, "always-error"},
	{VetGlobalSignal, "vet", "Package-level mutable rx.Signal in shared/SSR package", "Move signal into a component struct or request-scoped rx.Provide.", true, "always-error"},
	{VetEffectSSR, "vet", "rx.Effect writes component state skipped during SSR initial render", "Use rx.WatchSync for synchronous reactive updates or rx.NewMemo for derived values; reserve rx.Effect for post-mount client side effects.", true, "always-error"},
	{VetCSPWildcard, "vet", "A Content-Security-Policy source is a bare scheme or a wildcard that allows every host of that scheme", "Name the hosts the page needs, such as https://cdn.example.com. Keep a wildcard only when it is intended, and say why in a //fw:ignore comment.", true, "always-error"},
	{VetBranchContext, "vet", "A branch callback's ctx parameter shadows a page context that holds values added with rx.Provide, context.WithValue or i18n.WithLocale, and the builder is not wrapped in h.WithContext", "Wrap the builder call in h.WithContext(ctx, ...) with the context the values were added to, or name the callback parameter differently.", true, "always-error"},
	{VetDevtoolsTest, "vet", "devtools.Break or devtools.Probe is called from a _test.go file outside the devtools package", "Remove the call from the test helper and keep it in the component or handler under test. The devtools package's own tests are exempt.", true, "always-error"},

	{DevtoolsUnavailable, "devtools", "A devtools break point or probe was used in a build without -tags fwdev", "Build the app with -tags fwdev (fw dev does this); a default or production build compiles Break and Probe to nothing.", false, "always-error"},
	{DevtoolsBreakConfig, "devtools", "devtools.ConfigureBreak got a bad label, mode or hit limit, or the break table is full", "Pass a non-empty label, a mode of off, record or pause, a hit limit of zero or more, and call devtools.ResetBreaks when too many break points exist.", true, "always-error"},
	{DevtoolsBreakCondition, "devtools", "A devtools break condition is not of the form field op value", "Write the condition as a field name, one of == != < > <= >=, and a number, true, false, a quoted string or a bare word, for example n > 4.", true, "always-error"},

	{ConcPanic, "conc", "Recovered panic inside app.Go or event boundary", "Fix the panic root cause; ErrorBoundary contained the crash.", true, "always-error"},
	{ConcLeak, "conc", "Leaked reactive Owner, JS listener, worker, or goroutine detected", "Ensure async resources attach to component ctx and release on disposal.", true, "always-error"},
	{RuntimeExit, "runtime", "Fatal Go WebAssembly runtime exit, OOM, or unrecovered raw JS callback panic", "Inspect crash beacon/console, wrap custom JS callbacks with app.Expose/interop.SafeFunc, and bound Wasm memory below 4 GiB.", false, "fatal-exit"},

	{ReplayDecode, "replay", "Malformed replay session JSON", "Check the session file is complete, valid UTF-8 JSON as written by replay.EncodeJSON.", true, "always-error"},
	{ReplayDiverged, "replay", "A replayed step produced a DOM that differs from its recorded hash", "Read the divergence: the step, the structural DOM diff and the why explanation name the node that changed. Fix the handler, or re-record the session if the change is intended.", true, "always-error"},
	{ReplayRun, "replay", "The replay could not run on its target", "Check the session file. A browser run needs a managed session from fw_browser_open, and a testkit run needs an appFactory expression that compiles in the project.", true, "always-error"},
	{ContentFrontmatter, "content", "Malformed frontmatter in a content document", "Fix the frontmatter block (the YAML subset) at the reported line.", true, "always-error"},
	{ValidatePattern, "validate", "Invalid regular expression pattern syntax", "Fix the pattern syntax passed to validate.CompilePattern or validate.PatternString.", true, "always-error"},
	{TWInvalidToken, "tw", "Unknown or malformed Tailwind-style utility token", "Use a supported utility or variant, or fix the token syntax passed to tw.Parse.", true, "always-error"},

	{AppMaintenance, "app", "Write rejected while the app is in read-only maintenance mode", "Retry after the Retry-After interval; maintenance ends when the WithMaintenanceMode predicate returns false.", true, "always-error"},
	{DBInvalidArgument, "db", "Nil or invalid argument passed to a db bind helper", "Pass a non-nil Queryer and handler function to db.BindQuery or db.BindAction.", false, "always-panic"},
	{ColumnCapacity, "column", "String pool exceeded its uint32 ID capacity", "Reduce the number of distinct strings interned in one column table, or split the data across tables.", false, "always-panic"},
	{PerfHeapBudget, "perf", "Heap high-water mark exceeded the devtools.HeapBudgetConfig threshold", "Move large datasets to IndexedDB or Web Workers, or raise HeapBudgetConfig.WarnBytes.", true, "always-error"},

	{WorkersClosed, "workers", "Worker or MessagePort used after it was closed", "Create a new worker or port; a terminated worker or closed port cannot be reused.", false, "always-error"},
	{WorkersUnsupported, "workers", "Worker primitive unavailable in the current environment", "Check the environment before creating a worker, or run the work on the main thread.", true, "always-error"},
	{WorkersInvalidURL, "workers", "Worker script URL is empty or uses a disallowed scheme", "Pass a same-origin http, https or relative script URL; javascript:, vbscript: and data: URLs are refused.", false, "always-error"},
	{WorkersError, "workers", "Worker reported a runtime error", "Inspect the message reported by the worker; the worker script threw or posted an error.", true, "always-error"},
	{CDPConnect, "cdp", "Could not connect to the browser's Chrome DevTools Protocol endpoint", "Check that the browser started with a loopback debugging endpoint and was not closed; the CLI connects only to browsers it launched.", true, "always-error"},
	{CDPTimeout, "cdp", "A Chrome DevTools Protocol command received no reply before its deadline", "Retry with a longer timeout, or check that the page is not blocked in a dialog or a long-running script.", true, "always-error"},
	{CDPClosed, "cdp", "The Chrome DevTools Protocol connection closed while a command was pending or before it was sent", "The browser exited or was closed; open a new managed browser session.", true, "always-error"},
	{CDPProtocol, "cdp", "The browser answered a Chrome DevTools Protocol command with an error", "Read the protocol error message and code in the details; the arguments or the page state were rejected by the browser.", true, "always-error"},
	{CDPTooLarge, "cdp", "A Chrome DevTools Protocol message exceeded the size limit", "Ask for less data (a smaller clip or a lower image quality) or raise the client's message limit.", true, "always-error"},
	{CDPUnsupported, "cdp", "The browser does not implement a Chrome DevTools Protocol method the framework tooling needs", "Update Chrome or Edge, or set FW_CHROME to a newer browser; the version is reported in the details.", false, "always-error"},
	{BrowserNotFound, "browser", "No Chrome, Chromium or Edge executable was found", "Install Chrome, Chromium or Edge, or set FW_CHROME to the browser executable path.", false, "always-error"},
	{BrowserLaunch, "browser", "A managed headless browser failed to start or to report its DevTools endpoint", "Check the browser's stderr tail in the message and that the profile directory is writable.", true, "always-error"},
	{BrowserLimit, "browser", "The dev server already owns the maximum number of managed browsers", "Close a session with fw_browser_close, or raise dev.maxBrowsers in fw.json.", true, "always-error"},
	{BrowserConnectTimeout, "browser", "A managed browser opened its page but the page never connected to the agent hub", "Check that the URL is served by this dev server with the dev client injected and that the page loads without errors.", true, "always-error"},
	{BrowserUnknown, "browser", "No managed browser has the requested id", "List the sessions with fw_browser_list; a closed browser's id is not reused.", true, "always-error"},
	{TelemetryWaitTimeout, "telemetry", "A fw_wait_for condition did not hold before its timeout", "Read the detail in the message for what the page showed last, check the condition, or raise timeoutMs (at most 100000).", true, "always-error"},
	{TelemetryWaitInvalid, "telemetry", "fw_wait_for got an unknown condition or lacks a field the condition needs", "Use one of selectorVisible, textPresent, signalEquals, networkIdle or consoleMatch with its field: selector, text, key, or level, contains or source.", false, "always-error"},
	{TelemetrySelectorNotFound, "telemetry", "fw_screenshot selector is invalid or matched no element with a visible area", "Check the selector with fw_snapshot or fw_wait_for selectorVisible first, or capture the whole page without a selector.", true, "always-error"},
	{NetFaultInvalid, "netfault", "fw_net_fault got a rule that matches nothing, does nothing or contradicts itself", "Give each rule url or rpc and one of status, abort, hang or delayMs.", false, "always-error"},
	{NetFaultNoSocket, "netfault", "fw_net_fault closeSockets matched no open WebSocket", "Check the open sockets with fw_network and pass part of one URL, or omit url.", true, "always-error"},
	{PerfRecord, "perf", "A trace, CPU profile or metrics read could not be completed", "Read the message: keep cpuThrottle between 1 and 100 and durationMs at most 60000, name a known network preset, or reopen the browser with fw_browser_open.", true, "always-error"},
	{BrowserNotManaged, "browser", "The operation needs a browser the dev server started, and the session is a manual tab", "Open a session with fw_browser_open; screenshots and other protocol features work only in browsers fw dev owns.", true, "always-error"},
	{BrowserCleanup, "browser", "A stopped managed browser left a process or its profile directory behind", "Close what still holds a file in the profile directory named in the message, then delete the directory.", true, "always-error"},
	{DebugDlvMissing, "debug", "The dlv (Delve) debugger is not installed or FW_DLV points to nothing", "Install it with go install github.com/go-delve/delve/cmd/dlv@latest, or set FW_DLV to the dlv executable; Delve does not support windows/arm64.", false, "always-error"},
	{DebugStart, "debug", "dlv failed to start or never reported its API address", "Read the dlv output in the message: a compile error in the test package or a bad package path is the usual cause.", true, "always-error"},
	{DebugTarget, "debug", "A debug target is malformed or could not be prepared", "Give a test target with pkg (and run) or a replay target with file and appFactory; check the message for the field.", false, "always-error"},
	{DebugLimit, "debug", "The maximum number of debug sessions is already running", "Stop a session with fw_debug_stop and start again.", true, "always-error"},
	{DebugUnknown, "debug", "No debug session has the requested id, or it was stopped", "Start a session with fw_debug_start; a stopped session's id is not reused.", true, "always-error"},
	{DebugBreakpoint, "debug", "dlv refused to set or clear a breakpoint", "Check that the file is part of the debugged package and the line has code; the message carries dlv's reason.", true, "always-error"},
	{DebugRunning, "debug", "The request needs a stopped program but a command is still running", "Wait for the running fw_debug_continue or fw_debug_step to return, or end the session with fw_debug_stop.", true, "always-error"},
	{DebugExited, "debug", "The debugged program or dlv has exited", "Read the output tail in the message; start a new session to debug again.", true, "always-error"},
	{DebugTimeout, "debug", "A debug command did not stop in time and the program was halted", "The session is still open at the halt location; inspect it with fw_debug_state or pass a larger timeoutMs.", true, "always-error"},
	{DebugRPC, "debug", "dlv answered a request with an error", "Read dlv's message in the error; the arguments or the program state were rejected.", true, "always-error"},
	{DebugEvalRefused, "debug", "The expression could call a function or is not a single Go expression", "fw_debug_eval is read-only: use variables, fields, indexes and arithmetic; len, cap and conversions to predeclared types are allowed.", false, "always-error"},
	{DebugVSCode, "debug", "launch.json cannot be updated without losing data", "Add the printed configuration to .vscode/launch.json by hand, or remove the comments from the file.", false, "always-error"},
}

// All returns a copy of the complete canonical error catalog.
func All() []Spec {
	out := make([]Spec, len(catalog))
	copy(out, catalog)
	return out
}

// Lookup returns metadata for a canonical error code.
func Lookup(c Code) (Spec, bool) {
	for _, s := range catalog {
		if s.Code == c {
			return s, true
		}
	}
	return Spec{}, false
}

// Error is a structured GoWebFrameWerks error carrying a canonical Code and remediation hint.
type Error struct {
	Code    Code
	Message string
	Hint    string
	Cause   error
}

// New constructs a structured error using default catalog metadata when Hint is omitted.
func New(c Code, msg string, cause error) *Error {
	return newError(c, msg, cause)
}

// Error returns the code and message as "[FW-CODE] message", or just the code when there is no message.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return "[" + string(e.Code) + "]"
	}
	return "[" + string(e.Code) + "] " + e.Message
}

// Unwrap returns the cause passed to New, so errors.Is and errors.As see through the code.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// FWCode returns the canonical error code string for cross-package error code inspection.
func (e *Error) FWCode() string {
	if e == nil {
		return ""
	}
	return string(e.Code)
}

// CodeOf extracts the canonical errcode.Code from err if present.
func CodeOf(err error) (Code, bool) {
	var target *Error
	if errors.As(err, &target) && target != nil {
		return target.Code, true
	}
	return "", false
}
