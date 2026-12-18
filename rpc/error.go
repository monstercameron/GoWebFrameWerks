// Package rpc provides zero-codegen, type-safe Query, Action, Stream, and
// Upload primitives shared across native SSR servers and WebAssembly clients.
package rpc

import (
	"strconv"
)

// StatusError represents an application-level RPC error that is safe to
// serialize to clients with an HTTP status code, canonical code, message, and
// optional per-field validation errors.
type StatusError struct {
	Status  int               `json:"status,omitempty"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// Error implements the error interface.
func (e *StatusError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != "" && e.Message != "" {
		return e.Code + ": " + e.Message
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	return "rpc error " + strconv.Itoa(e.Status)
}

// HTTPStatus returns the HTTP status code associated with this error.
func (e *StatusError) HTTPStatus() int {
	if e == nil {
		return 0
	}
	return e.Status
}

// FieldErrors returns the per-field validation error map, if any.
func (e *StatusError) FieldErrors() map[string]string {
	if e == nil {
		return nil
	}
	return e.Fields
}

// Error constructs a *StatusError safe to serialize to RPC clients.
func Error(status int, code, message string, fields ...map[string]string) error {
	var merged map[string]string
	for _, fm := range fields {
		if len(fm) == 0 {
			continue
		}
		if merged == nil {
			merged = make(map[string]string, len(fm))
		}
		for k, v := range fm {
			merged[k] = v
		}
	}
	return &StatusError{
		Status:  status,
		Code:    code,
		Message: message,
		Fields:  merged,
	}
}
