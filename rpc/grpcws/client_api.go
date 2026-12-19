package grpcws

import (
	"context"
	"errors"
	"io"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Unary invokes a unary RPC over c and waits for a single response and terminal status.
func Unary[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	req Req,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (Resp, error) {
	var zero Resp
	if reqCodec == nil || respCodec == nil {
		return zero, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	rawReq, err := reqCodec.Marshal(req)
	if err != nil {
		return zero, err
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return zero, err
	}
	if err := cs.sendRaw(rawReq); err != nil {
		_ = cs.closeLocal()
		return zero, err
	}
	if err := cs.halfClose(); err != nil {
		_ = cs.closeLocal()
		return zero, err
	}

	rawResp, err := cs.recvRaw()
	if err != nil {
		_ = cs.closeLocal()
		if errors.Is(err, io.EOF) {
			return zero, NewStatus(Internal, "unary RPC completed without response message")
		}
		return zero, err
	}
	// Wait for terminal trailers status after receiving the single response payload.
	if extra, tailErr := cs.recvRaw(); tailErr != nil && !errors.Is(tailErr, io.EOF) {
		_ = cs.closeLocal()
		return zero, tailErr
	} else if tailErr == nil && extra != nil {
		_ = cs.closeLocal()
		return zero, NewStatus(Internal, "unary RPC received multiple response messages")
	}

	resp, err := respCodec.Unmarshal(rawResp)
	if err != nil {
		return zero, err
	}
	return resp, nil
}

// ServerStream receives messages from a server-streaming RPC.
type ServerStream[Resp any] struct {
	cs    *clientStream
	codec Codec[Resp]
}

// OpenServerStream starts a server-streaming RPC by sending the initial request.
func OpenServerStream[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	req Req,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (*ServerStream[Resp], error) {
	if reqCodec == nil || respCodec == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	rawReq, err := reqCodec.Marshal(req)
	if err != nil {
		return nil, err
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return nil, err
	}
	if err := cs.sendRaw(rawReq); err != nil {
		_ = cs.closeLocal()
		return nil, err
	}
	if err := cs.halfClose(); err != nil {
		_ = cs.closeLocal()
		return nil, err
	}
	return &ServerStream[Resp]{cs: cs, codec: respCodec}, nil
}

// Recv reads the next message from the server stream, returning io.EOF on clean completion.
func (s *ServerStream[Resp]) Recv() (Resp, error) {
	var zero Resp
	raw, err := s.cs.recvRaw()
	if err != nil {
		return zero, err
	}
	return s.codec.Unmarshal(raw)
}

// Trailer returns trailing metadata received after the stream terminates.
func (s *ServerStream[Resp]) Trailer() Metadata {
	return s.cs.trailerSnapshot()
}

// Close cancels and releases the stream if not already terminated.
func (s *ServerStream[Resp]) Close() error {
	return s.cs.closeLocal()
}

// ClientStream sends messages to a client-streaming RPC and receives one response.
type ClientStream[Req, Resp any] struct {
	cs        *clientStream
	reqCodec  Codec[Req]
	respCodec Codec[Resp]
}

// OpenClientStream starts a client-streaming RPC.
func OpenClientStream[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (*ClientStream[Req, Resp], error) {
	if reqCodec == nil || respCodec == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return nil, err
	}
	return &ClientStream[Req, Resp]{
		cs:        cs,
		reqCodec:  reqCodec,
		respCodec: respCodec,
	}, nil
}

// Send encodes and transmits one request message on the stream.
func (s *ClientStream[Req, Resp]) Send(req Req) error {
	raw, err := s.reqCodec.Marshal(req)
	if err != nil {
		return err
	}
	return s.cs.sendRaw(raw)
}

// CloseAndRecv signals half-close and awaits the single server response and status.
func (s *ClientStream[Req, Resp]) CloseAndRecv() (Resp, error) {
	var zero Resp
	if err := s.cs.halfClose(); err != nil {
		_ = s.cs.closeLocal()
		return zero, err
	}
	rawResp, err := s.cs.recvRaw()
	if err != nil {
		_ = s.cs.closeLocal()
		if errors.Is(err, io.EOF) {
			return zero, NewStatus(Internal, "client stream completed without response message")
		}
		return zero, err
	}
	if extra, tailErr := s.cs.recvRaw(); tailErr != nil && !errors.Is(tailErr, io.EOF) {
		_ = s.cs.closeLocal()
		return zero, tailErr
	} else if tailErr == nil && extra != nil {
		_ = s.cs.closeLocal()
		return zero, NewStatus(Internal, "client stream received multiple response messages")
	}
	return s.respCodec.Unmarshal(rawResp)
}

// Trailer returns trailing metadata received after the stream terminates.
func (s *ClientStream[Req, Resp]) Trailer() Metadata {
	return s.cs.trailerSnapshot()
}

// Close cancels and releases the stream.
func (s *ClientStream[Req, Resp]) Close() error {
	return s.cs.closeLocal()
}

// BidiStream supports full-duplex concurrent Send and Recv over one multiplexed stream.
type BidiStream[Req, Resp any] struct {
	cs        *clientStream
	reqCodec  Codec[Req]
	respCodec Codec[Resp]
}

// OpenBidiStream opens a bidirectional streaming RPC.
func OpenBidiStream[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (*BidiStream[Req, Resp], error) {
	if reqCodec == nil || respCodec == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return nil, err
	}
	return &BidiStream[Req, Resp]{
		cs:        cs,
		reqCodec:  reqCodec,
		respCodec: respCodec,
	}, nil
}

// Send encodes and sends a request message to the server.
func (s *BidiStream[Req, Resp]) Send(req Req) error {
	raw, err := s.reqCodec.Marshal(req)
	if err != nil {
		return err
	}
	return s.cs.sendRaw(raw)
}

// CloseSend half-closes the client send direction while keeping Recv open.
func (s *BidiStream[Req, Resp]) CloseSend() error {
	return s.cs.halfClose()
}

// Recv receives the next response message from the server, returning io.EOF on completion.
func (s *BidiStream[Req, Resp]) Recv() (Resp, error) {
	var zero Resp
	raw, err := s.cs.recvRaw()
	if err != nil {
		return zero, err
	}
	return s.respCodec.Unmarshal(raw)
}

// Trailer returns trailing metadata received after the stream terminates.
func (s *BidiStream[Req, Resp]) Trailer() Metadata {
	return s.cs.trailerSnapshot()
}

// Close cancels and releases the bidirectional stream.
func (s *BidiStream[Req, Resp]) Close() error {
	return s.cs.closeLocal()
}
