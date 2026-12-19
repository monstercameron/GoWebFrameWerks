// Package grpcws implements native gRPC tunneled over WebSockets with
// binary stream multiplexing, standard 5-byte gRPC Length-Prefixed Message
// (LPM) framing, zero-reflection generic codecs, and an HTTP/2 upstream
// gRPC proxy bridge.
//
// The client and wire layers share one portable API across native Go and
// js/wasm without importing reflect, fmt, regexp, encoding/json, or net/http
// on WebAssembly builds.
package grpcws

import (
	"context"
	"errors"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	// Subprotocol is the WebSocket subprotocol negotiated by grpcws tunnels.
	Subprotocol = "grpc-ws.v1"

	// DefaultMaxMessageBytes is the default 4 MiB per-message LPM payload cap.
	DefaultMaxMessageBytes = 4 << 20

	// DefaultMaxConcurrentStreams is the default per-connection cap on active multiplexed streams.
	DefaultMaxConcurrentStreams = 128

	// DefaultMaxStreamQueueBytes is the default 4 MiB per-stream inbound queue cap.
	DefaultMaxStreamQueueBytes = 4 << 20

	// FrameHeaderSize is the fixed 10-byte binary tunnel header size:
	// [streamID: 4B BE][frameType: 1B][flags: 1B][len: 4B BE].
	FrameHeaderSize = 10

	lpmHeaderSize       = 5
	lpmFlagUncompressed = 0x00
	lpmFlagCompressed   = 0x01
)

// Code represents a canonical gRPC status code (0..16).
type Code uint32

const (
	// OK indicates the RPC completed successfully.
	OK Code = 0
	// Canceled indicates the operation was canceled (typically by the caller).
	Canceled Code = 1
	// Unknown indicates an unknown or non-status error.
	Unknown Code = 2
	// InvalidArgument indicates the client specified an invalid argument.
	InvalidArgument Code = 3
	// DeadlineExceeded indicates the operation expired before completion.
	DeadlineExceeded Code = 4
	// NotFound indicates a requested entity was not found.
	NotFound Code = 5
	// AlreadyExists indicates an entity attempted to be created already exists.
	AlreadyExists Code = 6
	// PermissionDenied indicates the caller does not have permission.
	PermissionDenied Code = 7
	// ResourceExhausted indicates a resource or quota limit was exceeded.
	ResourceExhausted Code = 8
	// FailedPrecondition indicates the system is not in the required state.
	FailedPrecondition Code = 9
	// Aborted indicates the operation was aborted (e.g., concurrency conflict).
	Aborted Code = 10
	// OutOfRange indicates the operation was attempted past the valid range.
	OutOfRange Code = 11
	// Unimplemented indicates the operation is not implemented or supported.
	Unimplemented Code = 12
	// Internal indicates an internal invariant failure or panic.
	Internal Code = 13
	// Unavailable indicates the service is currently unavailable.
	Unavailable Code = 14
	// DataLoss indicates unrecoverable data loss or corruption.
	DataLoss Code = 15
	// Unauthenticated indicates missing or invalid authentication credentials.
	Unauthenticated Code = 16
)

// String returns the canonical gRPC name of c.
func (c Code) String() string {
	switch c {
	case OK:
		return "OK"
	case Canceled:
		return "Canceled"
	case Unknown:
		return "Unknown"
	case InvalidArgument:
		return "InvalidArgument"
	case DeadlineExceeded:
		return "DeadlineExceeded"
	case NotFound:
		return "NotFound"
	case AlreadyExists:
		return "AlreadyExists"
	case PermissionDenied:
		return "PermissionDenied"
	case ResourceExhausted:
		return "ResourceExhausted"
	case FailedPrecondition:
		return "FailedPrecondition"
	case Aborted:
		return "Aborted"
	case OutOfRange:
		return "OutOfRange"
	case Unimplemented:
		return "Unimplemented"
	case Internal:
		return "Internal"
	case Unavailable:
		return "Unavailable"
	case DataLoss:
		return "DataLoss"
	case Unauthenticated:
		return "Unauthenticated"
	default:
		return "Code(" + strconv.FormatUint(uint64(c), 10) + ")"
	}
}

// HTTPStatus maps c to the canonical HTTP status code per gRPC-over-HTTP conventions.
func (c Code) HTTPStatus() int {
	switch c {
	case OK:
		return 200
	case Canceled:
		return 499
	case Unknown:
		return 500
	case InvalidArgument:
		return 400
	case DeadlineExceeded:
		return 504
	case NotFound:
		return 404
	case AlreadyExists:
		return 409
	case PermissionDenied:
		return 403
	case ResourceExhausted:
		return 429
	case FailedPrecondition:
		return 400
	case Aborted:
		return 409
	case OutOfRange:
		return 400
	case Unimplemented:
		return 501
	case Internal:
		return 500
	case Unavailable:
		return 503
	case DataLoss:
		return 500
	case Unauthenticated:
		return 401
	default:
		return 500
	}
}

// CodeFromHTTPStatus maps an HTTP status code to the nearest canonical gRPC Code.
func CodeFromHTTPStatus(status int) Code {
	switch status {
	case 200:
		return OK
	case 400:
		return InvalidArgument
	case 401:
		return Unauthenticated
	case 403:
		return PermissionDenied
	case 404:
		return NotFound
	case 409:
		return Aborted
	case 429:
		return ResourceExhausted
	case 499:
		return Canceled
	case 501:
		return Unimplemented
	case 503:
		return Unavailable
	case 504:
		return DeadlineExceeded
	case 500:
		return Internal
	default:
		return Unknown
	}
}

// Status represents a gRPC completion status with Code, Message, and optional Trailers.
type Status struct {
	Code     Code
	Message  string
	Trailers Metadata
}

// NewStatus constructs a *Status error for code and message.
func NewStatus(code Code, message string) *Status {
	return &Status{
		Code:    code,
		Message: message,
	}
}

// NewStatusWithTrailers constructs a *Status error carrying response trailers.
func NewStatusWithTrailers(code Code, message string, trailers Metadata) *Status {
	return &Status{
		Code:     code,
		Message:  message,
		Trailers: trailers.Clone(),
	}
}

// Error implements the error interface.
func (s *Status) Error() string {
	if s == nil {
		return ""
	}
	if s.Message == "" {
		return "rpc error: code = " + s.Code.String()
	}
	return "rpc error: code = " + s.Code.String() + " desc = " + s.Message
}

// HTTPStatus returns the HTTP status code corresponding to s.Code.
func (s *Status) HTTPStatus() int {
	if s == nil {
		return 200
	}
	return s.Code.HTTPStatus()
}

// FromError converts err into a *Status. The boolean reports whether err was nil
// or already a *Status.
func FromError(err error) (*Status, bool) {
	if err == nil {
		return &Status{Code: OK}, true
	}
	var st *Status
	if errors.As(err, &st) && st != nil {
		return st, true
	}
	if errors.Is(err, context.Canceled) {
		return &Status{Code: Canceled, Message: err.Error()}, false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Status{Code: DeadlineExceeded, Message: err.Error()}, false
	}
	var fwErr *errcode.Error
	if errors.As(err, &fwErr) && fwErr != nil {
		switch fwErr.Code {
		case errcode.RPCTooLarge:
			return &Status{Code: ResourceExhausted, Message: fwErr.Error()}, false
		case errcode.RPCTimeout:
			return &Status{Code: DeadlineExceeded, Message: fwErr.Error()}, false
		case errcode.RPCBadRequest:
			return &Status{Code: InvalidArgument, Message: fwErr.Error()}, false
		case errcode.RPCCSRF:
			return &Status{Code: PermissionDenied, Message: fwErr.Error()}, false
		case errcode.RPCUnregistered:
			return &Status{Code: Unimplemented, Message: fwErr.Error()}, false
		case errcode.RPCInternal:
			return &Status{Code: Internal, Message: fwErr.Error()}, false
		}
	}
	return &Status{Code: Unknown, Message: err.Error()}, false
}
