// Package delve drives the Delve debugger (dlv) for fw debug and the
// fw_debug_* MCP tools.
//
// fw runs the dlv binary as a headless child process and talks to it over
// Delve's JSON-RPC 2 API (version 2) on a loopback TCP connection. It never
// imports Delve, so no module outside the standard library is needed. Every
// debug session owns exactly one dlv process, which is stopped by PID when the
// session ends.
package delve

import "fmt"

// Canonical error codes of this package. They are registered in
// internal/errcode and docs/error-codes.md.
const (
	// CodeDlvMissing marks a machine where the dlv binary is not installed.
	CodeDlvMissing = "FW-DEBUG-DLV-MISSING"
	// CodeStart marks a dlv process that failed to start or never reported its address.
	CodeStart = "FW-DEBUG-START"
	// CodeTarget marks a debug target that is malformed or cannot be prepared.
	CodeTarget = "FW-DEBUG-TARGET"
	// CodeLimit marks a start request over the session cap.
	CodeLimit = "FW-DEBUG-LIMIT"
	// CodeUnknown marks a session id nothing owns.
	CodeUnknown = "FW-DEBUG-UNKNOWN"
	// CodeBreakpoint marks a breakpoint dlv refused to set or clear.
	CodeBreakpoint = "FW-DEBUG-BREAKPOINT"
	// CodeRunning marks a request that needs a stopped program while a command is running.
	CodeRunning = "FW-DEBUG-RUNNING"
	// CodeExited marks a request that needs a live program or dlv after either ended.
	CodeExited = "FW-DEBUG-EXITED"
	// CodeTimeout marks a command that did not stop in time; the program was halted.
	CodeTimeout = "FW-DEBUG-TIMEOUT"
	// CodeRPC marks an error answer from dlv.
	CodeRPC = "FW-DEBUG-RPC"
	// CodeEvalRefused marks an expression that could call a function.
	CodeEvalRefused = "FW-DEBUG-EVAL-REFUSED"
	// CodeVSCode marks a launch.json fw cannot merge without losing data.
	CodeVSCode = "FW-DEBUG-VSCODE"
)

// Error is a coded error from this package. It satisfies the structural
// FWCode() string interface the rest of fw uses to read canonical codes.
type Error struct {
	Code    string
	Message string
	Cause   error
}

// Error returns "[FW-CODE] message".
func (e *Error) Error() string {
	if e.Message == "" {
		return "[" + e.Code + "]"
	}
	return "[" + e.Code + "] " + e.Message
}

// Unwrap returns the underlying cause, so errors.Is and errors.As see through the code.
func (e *Error) Unwrap() error { return e.Cause }

// FWCode returns the canonical error code.
func (e *Error) FWCode() string { return e.Code }

func errorf(code string, cause error, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...), Cause: cause}
}

// InstallHint is the command that installs dlv.
const InstallHint = "go install github.com/go-delve/delve/cmd/dlv@latest"
