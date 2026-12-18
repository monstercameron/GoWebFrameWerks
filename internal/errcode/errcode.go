// Package errcode is the single-source registry of structured FW-* error codes
// across GoWebFrameWerks. It uses only the Go standard library with zero
// reflection so it stays tiny in both native and WebAssembly builds.
package errcode

import "errors"

// Code identifies a canonical GoWebFrameWerks diagnostic or runtime error.
type Code string

const (
	// Reactivity (rx)
	RXCycle      Code = "FW-RX-CYCLE"
	RXStaleTrack Code = "FW-RX-STALE-TRACK"
	RXMemoWrite  Code = "FW-RX-MEMO-WRITE"
	RXDupKey     Code = "FW-RX-DUP-KEY"
	RXNoOwner    Code = "FW-RX-NO-OWNER"

	// Parallelism (parallel)
	ParallelNoPool      Code = "FW-PARALLEL-NO-POOL"
	ParallelDupTask     Code = "FW-PARALLEL-DUP-TASK"
	ParallelWorkerDied  Code = "FW-PARALLEL-WORKER-DIED"
	ParallelCOIRequired Code = "FW-PARALLEL-COI-REQUIRED"
	ParallelFallback    Code = "FW-PARALLEL-FALLBACK"

	// Hydration & SSR (app)
	HydrateMismatch    Code = "FW-HYDRATE-MISMATCH"
	HydrateVersionSkew Code = "FW-HYDRATE-VERSION-SKEW"
	HydrateBootCorrupt Code = "FW-HYDRATE-BOOT-CORRUPT"
	HydrateMissingRoot Code = "FW-HYDRATE-MISSING-ROOT"
	AppBlockingHandler Code = "FW-APP-BLOCKING-HANDLER"
	SSRHeadersFlushed  Code = "FW-SSR-HEADERS-FLUSHED"
	SSRHeadFlushed     Code = "FW-SSR-HEAD-FLUSHED"
	SSRStreamErr       Code = "FW-SSR-STREAM-ERR"

	// UI Builders & Control Flow (h)
	ForUnstringableKey Code = "FW-FOR-UNSTRINGABLE-KEY"

	// Router (router)
	RouterConflict     Code = "FW-ROUTER-CONFLICT"
	RouterRedirectLoop Code = "FW-ROUTER-REDIRECT-LOOP"
	RouterHashWithSSR  Code = "FW-ROUTER-HASH-WITH-SSR"

	// RPC (rpc)
	RPCUnregistered Code = "FW-RPC-UNREGISTERED"
	RPCDupName      Code = "FW-RPC-DUP-NAME"
	RPCInvalidName  Code = "FW-RPC-INVALID-NAME"
	RPCActionInSSR  Code = "FW-RPC-ACTION-IN-SSR"
	RPCCSRF         Code = "FW-RPC-CSRF"
	RPCTooLarge     Code = "FW-RPC-TOO-LARGE"
	RPCTimeout      Code = "FW-RPC-TIMEOUT"
	RPCBadRequest   Code = "FW-RPC-BAD-REQUEST"
	RPCInternal     Code = "FW-RPC-INTERNAL"

	// Security (h, css, sanitize)
	SecUnsafeURL    Code = "FW-SEC-UNSAFE-URL"
	SecUnsafeAttr   Code = "FW-SEC-UNSAFE-ATTR"
	SecCSPViolation Code = "FW-SEC-CSP-VIOLATION"
	SecRawCSSEscape Code = "FW-SEC-RAW-CSS-ESCAPE"

	// Build, Vet & MCP (cmd/fw)
	BuildType            Code = "FW-BUILD-TYPE"
	BuildTinyGoScheduler Code = "FW-BUILD-TINYGO-SCHEDULER"
	MCPAmbiguousTarget   Code = "FW-MCP-AMBIGUOUS-TARGET"
	MCPASTVerify         Code = "FW-MCP-AST-VERIFY"
	VetGlobalSignal      Code = "FW-VET-GLOBAL-SIGNAL"
	VetEffectSSR         Code = "FW-VET-EFFECT-SSR"

	// Concurrency (app)
	ConcPanic Code = "FW-CONC-PANIC"
	ConcLeak  Code = "FW-CONC-LEAK"

	// Validation (validate)
	ValidatePattern Code = "FW-VALIDATE-PATTERN"
)

// Spec describes static metadata for one canonical error code.
type Spec struct {
	Code        Code
	Family      string
	Headline    string
	Remediation string
	Recoverable bool
}

var catalog = []Spec{
	{RXCycle, "rx", "Reactive flush cycle limit exceeded", "Break the circular Signal.Set inside Effect or guard with equality checks.", false},
	{RXStaleTrack, "rx", "Signal.Get called with nil or escaped *rx.Track", "Use sig.Get(t) only synchronously inside the reactive closure that received t, or call sig.Peek() / sig.Get(rx.Untracked).", false},
	{RXMemoWrite, "rx", "Signal.Set called inside rx.Memo computation", "Memos must be pure derived computations; move side-effect writes into rx.Effect or event handlers.", false},
	{RXDupKey, "rx", "Duplicate key in rx.KeyedList", "Ensure keyFn returns a unique key per row.", true},
	{RXNoOwner, "rx", "Reactive scope requires an rx.Owner", "Pass the component or branch ctx carrying an active rx.Owner.", false},

	{ParallelNoPool, "parallel", "Worker booted without an app.ParallelRunner", "Register app.WithParallel(parallel.NewPool(reg)) in app.New.", false},
	{ParallelDupTask, "parallel", "Duplicate or invalid parallel task name", "Use a unique valid task identifier in parallel.Define / DefineStream.", false},
	{ParallelWorkerDied, "parallel", "Parallel worker crashed or terminated unexpectedly", "Check worker panic logs; the pool restarts crashed workers automatically.", true},
	{ParallelCOIRequired, "parallel", "SharedArrayBuffer requires cross-origin isolation", "Enable app.WithCrossOriginIsolation() or use parallel.Bytes (Transferable).", true},
	{ParallelFallback, "parallel", "Parallel pool fell back from Web Workers to main-thread goroutines", "Load the app via the GoWebFrameWerks loader (window.__FW_LOADER__) in a Web Worker-capable browser to enable multi-core execution.", true},

	{HydrateMismatch, "hydrate", "SSR DOM did not match client hydration tree", "Ensure SSR and initial client render produce identical markup and avoid browser-only branches during initial mount.", true},
	{HydrateVersionSkew, "hydrate", "SSR build hash differs from loaded Wasm binary", "Falling back to clean CSR mount; reload page to sync client and server versions.", true},
	{HydrateBootCorrupt, "hydrate", "Invalid __fw_boot JSON payload", "Inspect server boot serialization for malformed JSON.", true},
	{HydrateMissingRoot, "hydrate", "Mount target selector not found in DOM", "Ensure the document contains the target mount element (e.g. #app).", false},
	{AppBlockingHandler, "app", "Blocking async or Promise call inside synchronous DOM event handler", "Move async work or Promise awaits into app.Go(ctx, fn) or rx.Action instead of blocking inside a synchronous DOM event callback.", false},
	{SSRHeadersFlushed, "ssr", "Attempted to write cookies or headers after streaming flush", "Move rpc.SetCookie / rpc.ResponseHeader into a blocking router.Loaded loader or guard.", true},
	{SSRHeadFlushed, "ssr", "head.* invoked inside a deferred Suspense branch after flush", "Place SEO head.* tags outside deferred h.Suspense boundaries.", true},
	{SSRStreamErr, "ssr", "Streaming SSR Suspense chunk failed on the server", "Inspect server error handler logs (app.WithErrorHandler) for full cause.", false},
	{ForUnstringableKey, "for", "h.For key type cannot be stringified without fmt or reflect", "Use a primitive comparable key (string, int, uint, float, bool) or implement KeyString() string or String() string.", false},

	{RouterConflict, "router", "Conflicting route patterns in router.Mux", "Disambiguate overlapping route patterns following Go net/http.ServeMux precedence.", false},
	{RouterRedirectLoop, "router", "Router exceeded maximum redirect depth (8)", "Check guard redirect conditions to prevent cyclic redirects.", true},
	{RouterHashWithSSR, "router", "router.WithHashMode cannot be combined with SSR", "Use History mode for SSR or set ssrMode to csr for Hash mode.", false},

	{RPCUnregistered, "rpc", "Registered RPC contract has no server handler", "Attach a server handler with rpc.Handle(app, proc, fn) before calling a.Handler().", false},
	{RPCDupName, "rpc", "Duplicate RPC procedure name in registry", "Assign a unique name to each rpc.Query, rpc.Action, or rpc.Stream.", false},
	{RPCInvalidName, "rpc", "Invalid RPC procedure name", "Names must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$.", false},
	{RPCActionInSSR, "rpc", "rpc.Action called during SSR GET render", "Only rpc.Query may run during SSR; invoke rpc.Action from client events.", true},
	{RPCCSRF, "rpc", "Cross-origin RPC request blocked by CSRF protection", "Ensure requests originate from a trusted origin with matching Content-Type.", true},
	{RPCTooLarge, "rpc", "RPC request body exceeded MaxBodyBytes limit", "Reduce payload size or configure rpc.WithMaxBodyBytes.", true},
	{RPCTimeout, "rpc", "RPC handler exceeded execution timeout", "Optimize the handler or configure rpc.WithTimeout.", true},
	{RPCBadRequest, "rpc", "Malformed RPC request payload", "Verify client and server request DTO schemas match.", true},
	{RPCInternal, "rpc", "Internal server error during RPC execution", "Inspect server logs using the returned request_id.", true},

	{SecUnsafeURL, "sec", "Blocked disallowed URL protocol", "Use http, https, mailto, tel, or relative URLs (or explicit h.UnsafeURL if audited).", true},
	{SecUnsafeAttr, "sec", "Blocked unsafe HTML attribute (on* or srcdoc)", "Use typed h.On* event builders instead of raw on* attributes.", true},
	{SecCSPViolation, "sec", "Content Security Policy violation detected", "Avoid inline scripts/styles; use css.Style/Bind* and nonce-bearing tags.", true},
	{SecRawCSSEscape, "sec", "Rejected unsafe characters in CSS custom property or raw declaration", "Remove ';', '{', '}', '</style', or disallowed url() values.", true},

	{BuildType, "build", "Go type or compilation error", "Inspect the reported file:line and hint.", true},
	{BuildTinyGoScheduler, "build", "TinyGo -scheduler=none incompatible with async packages", "Use -scheduler=asyncify or remove goroutine/RPC/Resource/parallel imports.", false},
	{MCPAmbiguousTarget, "mcp", "Ambiguous Go AST edit target", "Specify explicit file paths in fw.json targets.", true},
	{MCPASTVerify, "mcp", "Generated Go AST edit failed type verification", "Review the dryRun diff and fix target types.", true},
	{VetGlobalSignal, "vet", "Package-level mutable rx.Signal in shared/SSR package", "Move signal into a component struct or request-scoped rx.Provide.", true},
	{VetEffectSSR, "vet", "rx.Effect writes component state skipped during SSR initial render", "Use rx.WatchSync for synchronous reactive updates or rx.NewMemo for derived values; reserve rx.Effect for post-mount client side effects.", true},

	{ConcPanic, "conc", "Recovered panic inside app.Go or event boundary", "Fix the panic root cause; ErrorBoundary contained the crash.", true},
	{ConcLeak, "conc", "Leaked reactive Owner, JS listener, worker, or goroutine detected", "Ensure async resources attach to component ctx and release on disposal.", true},

	{ValidatePattern, "validate", "Invalid regular expression pattern syntax", "Fix the pattern syntax passed to validate.CompilePattern or validate.PatternString.", true},
}

var byCode = func() map[Code]Spec {
	m := make(map[Code]Spec, len(catalog))
	for _, s := range catalog {
		m[s.Code] = s
	}
	return m
}()

// All returns a copy of the complete canonical error catalog.
func All() []Spec {
	out := make([]Spec, len(catalog))
	copy(out, catalog)
	return out
}

// Lookup returns metadata for a canonical error code.
func Lookup(c Code) (Spec, bool) {
	s, ok := byCode[c]
	return s, ok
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
	spec, ok := byCode[c]
	if msg == "" && ok {
		msg = spec.Headline
	}
	return &Error{
		Code:    c,
		Message: msg,
		Hint:    spec.Remediation,
		Cause:   cause,
	}
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return "[" + string(e.Code) + "]"
	}
	return "[" + string(e.Code) + "] " + e.Message
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// CodeOf extracts the canonical errcode.Code from err if present.
func CodeOf(err error) (Code, bool) {
	var target *Error
	if errors.As(err, &target) && target != nil {
		return target.Code, true
	}
	return "", false
}
