package grpcws

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// MethodMode identifies the message flow required by a gRPC method.
type MethodMode uint8

const (
	// UnaryMode identifies one request and one response.
	UnaryMode MethodMode = iota
	// ServerStreamMode identifies one request and multiple responses.
	ServerStreamMode
	// ClientStreamMode identifies multiple requests and one response.
	ClientStreamMode
	// BidiStreamMode identifies multiple requests and multiple responses.
	BidiStreamMode
)

// Method binds a full gRPC path, streaming mode, and typed codecs. Its fields
// are private so clients and handlers share one immutable wire contract.
type Method[Req, Resp any] struct {
	fullPath string
	mode     MethodMode
	request  Codec[Req]
	response Codec[Resp]
}

func (m Method[Req, Resp]) validate(mode MethodMode) error {
	if m.fullPath == "" || !isValidFullMethod(m.fullPath) || m.mode != mode || m.request == nil || m.response == nil {
		return errcode.New(errcode.RPCBadRequest, "grpcws: invalid method descriptor or streaming mode", nil)
	}
	return nil
}

// NewMethod validates and binds a typed gRPC method contract.
func NewMethod[Req, Resp any](fullPath string, mode MethodMode, request Codec[Req], response Codec[Resp]) (Method[Req, Resp], error) {
	if !isValidFullMethod(fullPath) {
		return Method[Req, Resp]{}, errcode.New(errcode.RPCInvalidName, "grpcws: invalid full method name: "+fullPath, nil)
	}
	if mode > BidiStreamMode || request == nil || response == nil {
		return Method[Req, Resp]{}, errcode.New(errcode.RPCBadRequest, "grpcws: invalid method mode or nil codec", nil)
	}
	return Method[Req, Resp]{fullPath: fullPath, mode: mode, request: request, response: response}, nil
}

// FullPath returns the method's canonical full path.
func (m Method[Req, Resp]) FullPath() string { return m.fullPath }

// Mode returns the method's required streaming mode.
func (m Method[Req, Resp]) Mode() MethodMode { return m.mode }

// UnaryMethod invokes a descriptor-bound unary method.
func UnaryMethod[Req, Resp any](ctx context.Context, c *Client, method Method[Req, Resp], req Req) (Resp, error) {
	if err := method.validate(UnaryMode); err != nil {
		var zero Resp
		return zero, err
	}
	return Unary(ctx, c, method.fullPath, req, method.request, method.response)
}

// OpenServerStreamMethod starts a server stream using its typed descriptor.
func OpenServerStreamMethod[Req, Resp any](ctx context.Context, c *Client, method Method[Req, Resp], req Req) (*ServerStream[Resp], error) {
	if err := method.validate(ServerStreamMode); err != nil {
		return nil, err
	}
	return OpenServerStream(ctx, c, method.fullPath, req, method.request, method.response)
}

// OpenClientStreamMethod starts a client stream using its typed descriptor.
func OpenClientStreamMethod[Req, Resp any](ctx context.Context, c *Client, method Method[Req, Resp]) (*ClientStream[Req, Resp], error) {
	if err := method.validate(ClientStreamMode); err != nil {
		return nil, err
	}
	return OpenClientStream(ctx, c, method.fullPath, method.request, method.response)
}

// OpenBidiStreamMethod opens a bidirectional stream using its typed descriptor.
func OpenBidiStreamMethod[Req, Resp any](ctx context.Context, c *Client, method Method[Req, Resp]) (*BidiStream[Req, Resp], error) {
	if err := method.validate(BidiStreamMode); err != nil {
		return nil, err
	}
	return OpenBidiStream(ctx, c, method.fullPath, method.request, method.response)
}
