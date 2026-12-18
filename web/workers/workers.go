// Package workers provides low-level bindings for browser Dedicated Workers,
// SharedWorkers, and MessagePorts, including Transferable Uint8Array support
// for separate-artifact worker.<hash>.wasm engines and external scripts.
//
// On non-Wasm targets, the package provides an in-memory loopback pair
// (NewMockWorkerPair) for deterministic unit testing with zero goroutine leaks.
package workers

import "errors"

// ErrClosed indicates an operation was attempted on a terminated Worker or closed MessagePort.
var ErrClosed = errors.New("workers: worker or port is closed")

// ErrUnsupported indicates the requested worker primitive is unavailable in the current environment.
var ErrUnsupported = errors.New("workers: unsupported in current environment")

// ErrInvalidURL indicates an empty or disallowed worker script URL.
var ErrInvalidURL = errors.New("workers: invalid script URL")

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
	if scriptURL == "" {
		return ErrInvalidURL
	}
	// Reject javascript:, vbscript:, and data: schemes to preserve strict CSP.
	for i := 0; i < len(scriptURL); i++ {
		c := scriptURL[i]
		if c == ':' {
			scheme := toLowerASCII(scriptURL[:i])
			if scheme == "javascript" || scheme == "vbscript" || scheme == "data" {
				return ErrInvalidURL
			}
			break
		}
		if c == '/' || c == '?' || c == '#' {
			break
		}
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
