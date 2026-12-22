//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"io"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// RegisterUnary registers a unary RPC handler on s.
func RegisterUnary[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, Req) (Resp, error),
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod},
		run: func(ctx context.Context, ss *serverStream) error {
			rawReq, err := ss.recvRaw()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return NewStatus(InvalidArgument, "missing unary request message")
				}
				return err
			}
			req, err := reqCodec.Unmarshal(rawReq)
			if err != nil {
				return NewStatus(InvalidArgument, "decode request: "+err.Error())
			}
			resp, err := handler(ctx, req)
			if err != nil {
				return err
			}
			rawResp, err := respCodec.Marshal(resp)
			if err != nil {
				return errcode.New(errcode.RPCInternal, "encode response", err)
			}
			return ss.sendRaw(rawResp)
		},
	})
}

// ServerStreamWriter writes typed responses for a server-streaming RPC.
type ServerStreamWriter[Resp any] struct {
	ss    *serverStream
	codec Codec[Resp]
}

// Send encodes and transmits one response message to the client.
func (w *ServerStreamWriter[Resp]) Send(resp Resp) error {
	raw, err := w.codec.Marshal(resp)
	if err != nil {
		return errcode.New(errcode.RPCInternal, "encode response", err)
	}
	return w.ss.sendRaw(raw)
}

// SetTrailer attaches trailing metadata to the response.
func (w *ServerStreamWriter[Resp]) SetTrailer(md Metadata) {
	w.ss.trailers.add(md)
}

// RegisterServerStream registers a server-streaming RPC handler on s.
func RegisterServerStream[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, Req, *ServerStreamWriter[Resp]) error,
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod, IsServerStream: true},
		run: func(ctx context.Context, ss *serverStream) error {
			rawReq, err := ss.recvRaw()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return NewStatus(InvalidArgument, "missing server-stream request message")
				}
				return err
			}
			req, err := reqCodec.Unmarshal(rawReq)
			if err != nil {
				return NewStatus(InvalidArgument, "decode request: "+err.Error())
			}
			return handler(ctx, req, &ServerStreamWriter[Resp]{ss: ss, codec: respCodec})
		},
	})
}

// ClientStreamReader reads typed request messages in a client-streaming RPC.
type ClientStreamReader[Req any] struct {
	ss    *serverStream
	codec Codec[Req]
}

// Recv reads the next client request message, returning io.EOF after half-close.
func (r *ClientStreamReader[Req]) Recv() (Req, error) {
	var zero Req
	raw, err := r.ss.recvRaw()
	if err != nil {
		return zero, err
	}
	req, err := r.codec.Unmarshal(raw)
	if err != nil {
		return zero, NewStatus(InvalidArgument, "decode request: "+err.Error())
	}
	return req, nil
}

// RegisterClientStream registers a client-streaming RPC handler on s.
func RegisterClientStream[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, *ClientStreamReader[Req]) (Resp, error),
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod, IsClientStream: true},
		run: func(ctx context.Context, ss *serverStream) error {
			resp, err := handler(ctx, &ClientStreamReader[Req]{ss: ss, codec: reqCodec})
			if err != nil {
				return err
			}
			rawResp, err := respCodec.Marshal(resp)
			if err != nil {
				return errcode.New(errcode.RPCInternal, "encode response", err)
			}
			return ss.sendRaw(rawResp)
		},
	})
}

// BidiServerStream provides full-duplex Send and Recv for bidirectional RPC handlers.
type BidiServerStream[Req, Resp any] struct {
	ss        *serverStream
	reqCodec  Codec[Req]
	respCodec Codec[Resp]
}

// Recv reads the next client request message, returning io.EOF after half-close.
func (b *BidiServerStream[Req, Resp]) Recv() (Req, error) {
	var zero Req
	raw, err := b.ss.recvRaw()
	if err != nil {
		return zero, err
	}
	req, err := b.reqCodec.Unmarshal(raw)
	if err != nil {
		return zero, NewStatus(InvalidArgument, "decode request: "+err.Error())
	}
	return req, nil
}

// Send encodes and sends one response message to the client.
func (b *BidiServerStream[Req, Resp]) Send(resp Resp) error {
	raw, err := b.respCodec.Marshal(resp)
	if err != nil {
		return errcode.New(errcode.RPCInternal, "encode response", err)
	}
	return b.ss.sendRaw(raw)
}

// SetTrailer attaches trailing metadata to the response.
func (b *BidiServerStream[Req, Resp]) SetTrailer(md Metadata) {
	b.ss.trailers.add(md)
}

// RegisterBidiStream registers a bidirectional streaming RPC handler on s.
func RegisterBidiStream[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, *BidiServerStream[Req, Resp]) error,
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod, IsClientStream: true, IsServerStream: true},
		run: func(ctx context.Context, ss *serverStream) error {
			return handler(ctx, &BidiServerStream[Req, Resp]{
				ss:        ss,
				reqCodec:  reqCodec,
				respCodec: respCodec,
			})
		},
	})
}
