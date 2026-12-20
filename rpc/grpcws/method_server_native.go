//go:build !js || !wasm

package grpcws

import "context"

// RegisterUnaryMethod binds a unary handler to the descriptor shared with clients.
func RegisterUnaryMethod[Req, Resp any](s *Server, method Method[Req, Resp], handler func(context.Context, Req) (Resp, error)) {
	if err := method.validate(UnaryMode); err != nil {
		panic(err)
	}
	RegisterUnary(s, method.fullPath, method.request, method.response, handler)
}

// RegisterServerStreamMethod binds a server-streaming handler to its descriptor.
func RegisterServerStreamMethod[Req, Resp any](s *Server, method Method[Req, Resp], handler func(context.Context, Req, *ServerStreamWriter[Resp]) error) {
	if err := method.validate(ServerStreamMode); err != nil {
		panic(err)
	}
	RegisterServerStream(s, method.fullPath, method.request, method.response, handler)
}

// RegisterClientStreamMethod binds a client-streaming handler to its descriptor.
func RegisterClientStreamMethod[Req, Resp any](s *Server, method Method[Req, Resp], handler func(context.Context, *ClientStreamReader[Req]) (Resp, error)) {
	if err := method.validate(ClientStreamMode); err != nil {
		panic(err)
	}
	RegisterClientStream(s, method.fullPath, method.request, method.response, handler)
}

// RegisterBidiStreamMethod binds a bidirectional handler to its descriptor.
func RegisterBidiStreamMethod[Req, Resp any](s *Server, method Method[Req, Resp], handler func(context.Context, *BidiServerStream[Req, Resp]) error) {
	if err := method.validate(BidiStreamMode); err != nil {
		panic(err)
	}
	RegisterBidiStream(s, method.fullPath, method.request, method.response, handler)
}
