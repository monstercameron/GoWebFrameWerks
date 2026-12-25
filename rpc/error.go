// Package rpc provides zero-codegen, type-safe Query, Action, Stream, and
// Upload primitives shared across native SSR servers and WebAssembly clients.
package rpc

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// StatusError represents an application-level RPC error that is safe to
// serialize to clients with an HTTP status code, canonical code, message, and
// optional per-field validation errors.
//
// When a non-framework HTTP response (for example from a reverse proxy) does
// not carry a JSON StatusError body, the client maps common statuses (400, 401,
// 403, 404, 413, 429, 503, 504) to their corresponding FW-RPC-* code and falls
// back to FW-RPC-INTERNAL for other statuses. Callers deciding on arbitrary
// upstream responses should inspect Status alongside Code.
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

func httpStatusErrorCode(status int) string {
	switch status {
	case 400:
		return string(errcode.RPCBadRequest)
	case 401:
		return string(errcode.RPCUnauthorized)
	case 403:
		return string(errcode.RPCCSRF)
	case 404:
		return string(errcode.RPCNotFound)
	case 413:
		return string(errcode.RPCTooLarge)
	case 429:
		return string(errcode.RPCRateLimited)
	case 503:
		return string(errcode.RPCUnavailable)
	case 504:
		return string(errcode.RPCTimeout)
	default:
		return string(errcode.RPCInternal)
	}
}
