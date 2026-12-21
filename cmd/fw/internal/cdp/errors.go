// Package cdp is a small Chrome DevTools Protocol client built on the Go
// standard library, plus the one place fw launches, discovers and stops
// Chromium-family browsers.
//
// CDP gives full control of a browser and ignores the page's CSP, so this
// package only connects to browsers it started itself, only over loopback or an
// inherited pipe, and stops them by PID. Features use typed wrappers for the
// handful of methods fw needs; raw protocol access is never exposed through MCP.
package cdp

import (
	"errors"
	"fmt"
)

// Canonical error codes of this package. They are registered in
// internal/errcode and docs/error-codes.md.
const (
	// CodeConnect marks a failure to open or handshake a DevTools connection.
	CodeConnect = "FW-CDP-CONNECT"
	// CodeTimeout marks a command that got no reply before its deadline.
	CodeTimeout = "FW-CDP-TIMEOUT"
	// CodeClosed marks a command sent to, or pending on, a closed connection.
	CodeClosed = "FW-CDP-CLOSED"
	// CodeProtocol marks an error answer from the browser.
	CodeProtocol = "FW-CDP-PROTOCOL"
	// CodeTooLarge marks a message over the size limit.
	CodeTooLarge = "FW-CDP-TOO-LARGE"
	// CodeUnsupported marks a protocol method the browser does not implement.
	CodeUnsupported = "FW-CDP-UNSUPPORTED"
	// CodeBrowserNotFound marks a machine with no Chrome, Chromium or Edge.
	CodeBrowserNotFound = "FW-BROWSER-NOT-FOUND"
	// CodeBrowserLaunch marks a browser that failed to start.
	CodeBrowserLaunch = "FW-BROWSER-LAUNCH"
	// CodeBrowserCleanup marks a stopped browser that left a process or its profile behind.
	CodeBrowserCleanup = "FW-BROWSER-CLEANUP"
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

// ProtocolError is the error object a browser returns for a failed command. It
// is the Cause of an Error with CodeProtocol or CodeUnsupported.
type ProtocolError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

// Error returns the protocol message with its numeric code.
func (e *ProtocolError) Error() string {
	return fmt.Sprintf("protocol error %d: %s", e.Code, e.Message)
}

// methodNotFoundCode is the JSON-RPC code Chrome answers for an unknown method.
const methodNotFoundCode = -32601

func newError(code, msg string, cause error) *Error {
	return &Error{Code: code, Message: msg, Cause: cause}
}

// CodeOf returns the FW code carried by err, or "" when it has none.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
