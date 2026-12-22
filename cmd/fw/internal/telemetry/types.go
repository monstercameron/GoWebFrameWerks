// Package telemetry holds what fw_console, fw_network and fw_wait_for report:
// bounded per-session rings of console and network entries, the rules that
// redact them, and the collector that fills them from the DevTools protocol.
//
// The same entry shapes are produced by the dev client for tabs a person
// opened, so a tool result reads the same whichever side captured it.
package telemetry

// Where an entry came from. Every console entry has exactly one.
const (
	// SourceGo is Go program output (println, fwlog lines, panics).
	SourceGo = "go"
	// SourceFramework is an FW-* warning or error from the framework.
	SourceFramework = "framework"
	// SourceJS is a JavaScript console call, uncaught error or rejection.
	SourceJS = "js"
	// SourceCSP is a Content Security Policy violation.
	SourceCSP = "csp"
	// SourceAudit is a browser Audits issue other than a CSP violation.
	SourceAudit = "audit"
	// SourceNetwork is a browser message about a failed or blocked request.
	SourceNetwork = "network"
)

// What produced a console entry.
const (
	// KindConsole is a console.* call or Go output.
	KindConsole = "console"
	// KindException is an uncaught error.
	KindException = "exception"
	// KindRejection is an unhandled promise rejection.
	KindRejection = "rejection"
	// KindLog is a browser log message (Log.entryAdded).
	KindLog = "log"
	// KindIssue is an Audits issue.
	KindIssue = "issue"
)

// Capture names where a result was read from.
const (
	// CaptureCDP means the dev server collected the entries over the DevTools protocol.
	CaptureCDP = "cdp"
	// CapturePage means the dev client in the page collected them.
	CapturePage = "page"
)

// Ring sizes. They bound memory per session and exist only in the dev server.
const (
	// ConsoleCap is how many console entries a session keeps.
	ConsoleCap = 500
	// NetworkCap is how many network entries a session keeps.
	NetworkCap = 200
)

// Frame is one stack frame. For Go code compiled to Wasm the function is the
// Wasm function name; mapping it to a file and line is a separate step.
type Frame struct {
	Function string `json:"function,omitempty"`
	URL      string `json:"url,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}

// ConsoleEntry is one console message, uncaught error, rejection, CSP
// violation or audit issue.
type ConsoleEntry struct {
	Seq    uint64 `json:"seq"`
	Time   string `json:"time"`
	Level  string `json:"level"`
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	// Code is the first FW-* code found in the text, or the audit issue code.
	Code  string  `json:"code,omitempty"`
	URL   string  `json:"url,omitempty"`
	Line  int     `json:"line,omitempty"`
	Stack []Frame `json:"stack,omitempty"`
	// Build is the file name of the Wasm module the entry's Wasm positions are
	// in, when it has any.
	Build string `json:"build,omitempty"`
	// Target labels the worker or frame that produced the entry; empty means the page.
	Target string `json:"target,omitempty"`
}

// NetworkEntry is one request. Bodies and headers are filled only when the
// capture kept them and the caller asked for them.
type NetworkEntry struct {
	Seq    uint64 `json:"seq"`
	Time   string `json:"time"`
	Method string `json:"method"`
	// URL has credentials and sensitive query values removed.
	URL  string `json:"url"`
	Path string `json:"path"`
	// RPC is the procedure name when Path is an fw rpc endpoint.
	RPC        string  `json:"rpc,omitempty"`
	Type       string  `json:"type,omitempty"`
	Status     int     `json:"status,omitempty"`
	StatusText string  `json:"statusText,omitempty"`
	MimeType   string  `json:"mimeType,omitempty"`
	DurationMs float64 `json:"durationMs,omitempty"`
	Size       int64   `json:"size,omitempty"`
	Pending    bool    `json:"pending,omitempty"`
	Failed     bool    `json:"failed,omitempty"`
	ErrorText  string  `json:"errorText,omitempty"`
	// Code is the "code" of a JSON error body or an FW-* value from an x-fw-* header.
	Code            string            `json:"code,omitempty"`
	RequestHeaders  map[string]string `json:"requestHeaders,omitempty"`
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`
	RequestBody     string            `json:"requestBody,omitempty"`
	ResponseBody    string            `json:"responseBody,omitempty"`
	// Frames are a WebSocket's newest frames, captured in managed browsers only.
	Frames []WSFrame `json:"frames,omitempty"`
	// FramesDropped counts older frames the entry no longer holds.
	FramesDropped uint64 `json:"framesDropped,omitempty"`
	// Target labels the worker or frame that made the request; empty means the page.
	Target string `json:"target,omitempty"`
}

// Alert is a compact notice about something an agent should be told about.
type Alert struct {
	// Name is the SSE event name: console-error, uncaught-exception or csp-violation.
	Name    string
	Payload map[string]any
}

// ConsoleQuery filters a console read.
type ConsoleQuery struct {
	// Level keeps entries at this severity or worse (debug, log, info, warn, error).
	Level string `json:"level,omitempty"`
	// Source keeps one source only.
	Source string `json:"source,omitempty"`
	// Since keeps entries whose Seq is greater than this cursor.
	Since uint64 `json:"since,omitempty"`
	// Limit keeps only the newest N entries after filtering.
	Limit int `json:"limit,omitempty"`
}

// ConsoleResult is the fw_console payload.
type ConsoleResult struct {
	SessionID string `json:"sessionId,omitempty"`
	// Source is CaptureCDP or CapturePage.
	Source  string         `json:"source"`
	Entries []ConsoleEntry `json:"entries"`
	// LastSeq is the newest sequence number; pass it as since to read only new entries.
	LastSeq uint64 `json:"lastSeq"`
	// Missed counts entries older than the ring that a since cursor could not reach.
	Missed uint64 `json:"missed,omitempty"`
	// Dropped counts protocol events the collector could not keep up with.
	Dropped int64 `json:"dropped,omitempty"`
}

// NetworkQuery filters a network read.
type NetworkQuery struct {
	Since uint64 `json:"since,omitempty"`
	// Filter keeps entries whose URL, RPC name, status or code contains it.
	Filter string `json:"filter,omitempty"`
	// Failed keeps only failed requests and responses with status 400 or more.
	Failed         bool `json:"failed,omitempty"`
	Limit          int  `json:"limit,omitempty"`
	IncludeBodies  bool `json:"includeBodies,omitempty"`
	IncludeHeaders bool `json:"includeHeaders,omitempty"`
	// SinceFrame keeps only frames whose Seq is greater than this cursor, and
	// also returns a WebSocket older than Since that has such a frame.
	SinceFrame uint64 `json:"sinceFrame,omitempty"`
}

// NetworkResult is the fw_network payload.
type NetworkResult struct {
	SessionID string         `json:"sessionId,omitempty"`
	Source    string         `json:"source"`
	Entries   []NetworkEntry `json:"entries"`
	LastSeq   uint64         `json:"lastSeq"`
	InFlight  int            `json:"inFlight"`
	// LastFrameSeq is the newest WebSocket frame number; pass it as sinceFrame.
	LastFrameSeq uint64 `json:"lastFrameSeq,omitempty"`
	Missed       uint64 `json:"missed,omitempty"`
	Dropped      int64  `json:"dropped,omitempty"`
}

// Wait conditions accepted by fw_wait_for.
const (
	// WaitSelectorVisible waits for an element matching Selector to be rendered and visible.
	WaitSelectorVisible = "selectorVisible"
	// WaitTextPresent waits for Text to appear in the page text.
	WaitTextPresent = "textPresent"
	// WaitSignalEquals waits for the dev-keyed signal Key to equal Value.
	WaitSignalEquals = "signalEquals"
	// WaitNetworkIdle waits until no request has been in flight for QuietMs.
	WaitNetworkIdle = "networkIdle"
	// WaitNoPendingResources waits until no request is in flight at this moment.
	// Unlike networkIdle it does not wait for a quiet window, so a request that
	// starts a moment later still counts as pending for the next call.
	WaitNoPendingResources = "noPendingResources"
	// WaitConsoleMatch waits for a console entry at Level or worse whose text contains Contains.
	WaitConsoleMatch = "consoleMatch"
)

// DefaultQuietMs is how long the network must be silent for networkIdle.
const DefaultQuietMs = 500

// WaitRequest is the fw_wait_for input.
type WaitRequest struct {
	Condition string `json:"condition"`
	Selector  string `json:"selector,omitempty"`
	Text      string `json:"text,omitempty"`
	Key       string `json:"key,omitempty"`
	Value     any    `json:"value,omitempty"`
	QuietMs   int    `json:"quietMs,omitempty"`
	Level     string `json:"level,omitempty"`
	Contains  string `json:"contains,omitempty"`
	Source    string `json:"source,omitempty"`
	Since     uint64 `json:"since,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

// WaitResult is the fw_wait_for payload when the condition held.
type WaitResult struct {
	SessionID string `json:"sessionId,omitempty"`
	Condition string `json:"condition"`
	Matched   bool   `json:"matched"`
	// ElapsedMs is how long the wait took.
	ElapsedMs int64 `json:"elapsedMs"`
	// Detail says what matched, such as the element, the signal value or the console entry.
	Detail  string        `json:"detail,omitempty"`
	Entry   *ConsoleEntry `json:"entry,omitempty"`
	Capture string        `json:"source,omitempty"`
}

// ScreenshotRequest is the fw_screenshot input.
type ScreenshotRequest struct {
	Selector string `json:"selector,omitempty"`
	FullPage bool   `json:"fullPage,omitempty"`
}

// ScreenshotResult is the fw_screenshot payload.
type ScreenshotResult struct {
	SessionID string `json:"sessionId,omitempty"`
	Source    string `json:"source"`
	Format    string `json:"format"`
	// Data is the base64 PNG without a data: prefix.
	Data     string `json:"data"`
	Selector string `json:"selector,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	FullPage bool   `json:"fullPage,omitempty"`
}

// Codes returned by the telemetry tools. They are registered in internal/errcode.
const (
	// CodeWaitTimeout marks a fw_wait_for whose condition never held.
	CodeWaitTimeout = "FW-TELEMETRY-WAIT-TIMEOUT"
	// CodeWaitInvalid marks a fw_wait_for with an unknown condition or missing field.
	CodeWaitInvalid = "FW-TELEMETRY-WAIT-INVALID"
	// CodeSelectorNotFound marks a screenshot selector that matched nothing visible.
	CodeSelectorNotFound = "FW-TELEMETRY-SELECTOR-NOT-FOUND"
)

// Error is a coded telemetry error; FWCode lets the MCP layer report the code
// without importing this package.
type Error struct {
	Code    string
	Message string
}

// Error returns the message. The code travels in FWCode, and the tool result
// carries it as its own field, so it is not repeated in the text.
func (e *Error) Error() string { return e.Message }

// FWCode returns the canonical code.
func (e *Error) FWCode() string { return e.Code }
