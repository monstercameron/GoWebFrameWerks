// Package workers provides low-level bindings for browser Dedicated Workers,
// SharedWorkers, and MessagePorts, including Transferable Uint8Array support
// for separate-artifact worker.<hash>.wasm engines and external scripts.
//
// On non-Wasm targets, the package provides an in-memory loopback pair
// (NewMockWorkerPair) for deterministic unit testing with zero goroutine leaks.
package workers

import "github.com/monstercameron/GoWebFrameWerks/internal/errcode"

// ErrClosed indicates an operation was attempted on a terminated Worker or closed MessagePort.
var ErrClosed error = errcode.New(errcode.WorkersClosed, "worker or port is closed", nil)

// ErrUnsupported indicates the requested worker primitive is unavailable in the current environment.
var ErrUnsupported error = errcode.New(errcode.WorkersUnsupported, "unsupported in current environment", nil)

// ErrInvalidURL indicates an empty or disallowed worker script URL.
var ErrInvalidURL error = errcode.New(errcode.WorkersInvalidURL, "invalid script URL", nil)

// Type specifies the execution mode of a browser Worker.
type Type string

const (
	// TypeClassic loads the worker script as a classic script.
	TypeClassic Type = "classic"
	// TypeModule loads the worker script as an ES module.
	TypeModule Type = "module"
)

// Options configures a Dedicated Worker spawned via Spawn.
type Options struct {
	// Name sets the Worker's identifying name (self.name inside the worker).
	Name string
	// Type selects classic or module script evaluation. Defaults to TypeClassic.
	Type Type
	// Credentials sets fetch credentials mode ("omit", "same-origin", "include").
	Credentials string
}

func validateScriptURL(scriptURL string) error {
	// Normalize per WHATWG URL §4.3 before scheme inspection: trim leading/trailing
	// C0 controls and ASCII space, strip embedded tab/LF/CR, and reject control/space
	// bytes in the scheme so browser-normalized dangerous schemes cannot bypass checks.
	start := 0
	end := len(scriptURL)
	for start < end && (scriptURL[start] <= 0x20 || scriptURL[start] == 0x7f) {
		start++
	}
	for end > start && (scriptURL[end-1] <= 0x20 || scriptURL[end-1] == 0x7f) {
		end--
	}
	if start >= end {
		return ErrInvalidURL
	}

	var scheme [16]byte
	schemeLen := 0
	badSchemeChar := false
	for i := start; i < end; i++ {
		c := scriptURL[i]
		if c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if c == ':' {
			if schemeLen == 0 || badSchemeChar {
				return ErrInvalidURL
			}
			if schemeLen <= len(scheme) {
				s := string(scheme[:schemeLen])
				if s == "javascript" || s == "vbscript" || s == "data" {
					return ErrInvalidURL
				}
			}
			return nil
		}
		if c == '/' || c == '?' || c == '#' {
			return nil
		}
		if c <= 0x20 || c == 0x7f {
			badSchemeChar = true
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if schemeLen < len(scheme) {
			scheme[schemeLen] = c
		}
		schemeLen++
	}
	return nil
}

func toLowerASCII(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}
