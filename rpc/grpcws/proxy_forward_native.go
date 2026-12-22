//go:build !js || !wasm

package grpcws

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func (p *UpstreamProxy) forwardStream(ps *proxyStream, open OpenPayload, sendFrame func(Frame) error) {
	call := ProxyCall{FullMethod: open.Method, Metadata: open.Metadata.Clone()}
	if open.DeadlineMs > 0 {
		call.Deadline = time.Now().Add(clampTimeoutMs(open.DeadlineMs))
	}
	result := ProxyResult{Code: Unknown}
	rawSend := sendFrame
	defer func() {
		if p.complete != nil {
			p.complete(ps.ctx, call, result)
		}
	}()
	terminalSend := func(f Frame) error {
		if f.Type == FrameTrailers {
			if tp, err := DecodeTrailersPayload(f.Payload); err == nil {
				result.Code = tp.Code
			}
		}
		return rawSend(f)
	}
	sendFrame = terminalSend
	if !isValidFullMethod(open.Method) {
		if !ps.resetByPeer.Load() {
			result.Code = InvalidArgument
			_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{
				Code:    InvalidArgument,
				Message: "invalid gRPC method name",
			})
		}
		return
	}
	targetBase, ok := p.routes[open.Method]
	if !ok {
		if p.strict {
			result.Code = Unimplemented
			if !ps.resetByPeer.Load() {
				_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{Code: Unimplemented, Message: "unimplemented method"})
			}
			return
		}
		targetBase = p.targetBase
	}
	if p.admit != nil {
		if err := p.admit(ps.ctx, call); err != nil {
			st, valid := FromError(err)
			if !valid || st.Code == OK {
				st = NewStatus(PermissionDenied, "call rejected")
			}
			result.Code = st.Code
			if !ps.resetByPeer.Load() {
				_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{Code: st.Code, Message: st.Message})
			}
			return
		}
	}
	ps.delivery = p.cfg.delivery.guard(StreamInfo{FullMethod: open.Method})
	ps.md = call.Metadata
	targetURL := targetBase + open.Method
	req, err := http.NewRequestWithContext(ps.ctx, http.MethodPost, targetURL, ps)
	if err != nil {
		if p.cfg.errorLogger != nil {
			p.cfg.errorLogger(open.Method, err)
		}
		if !ps.resetByPeer.Load() {
			_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{
				Code:    InvalidArgument,
				Message: "invalid request",
			})
		}
		return
	}

	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")
	req.Header.Set("Grpc-Accept-Encoding", "gzip")
	if open.DeadlineMs > 0 {
		dl := open.DeadlineMs
		if dl > maxDeadlineMs {
			dl = maxDeadlineMs
		}
		req.Header.Set("Grpc-Timeout", strconv.FormatInt(dl, 10)+"m")
	}
	for k, vals := range open.Metadata {
		lk := toLowerASCII(k)
		if isReservedGRPCHeader(lk) {
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		if !ps.resetByPeer.Load() {
			if abortErr := ps.getAbortErr(); abortErr != nil {
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    abortErr.Code,
					Message: abortErr.Message,
				})
				return
			}
			if tp, ended := ps.contextTrailers(err); ended {
				_ = sendTrailersFrame(sendFrame, ps.id, tp)
				return
			}
			if p.cfg.errorLogger != nil {
				p.cfg.errorLogger(open.Method, err)
			}
			st, isStatus := FromError(err)
			if isStatus {
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    st.Code,
					Message: st.Message,
				})
				return
			}
			code := st.Code
			if code == Unknown || code == OK {
				code = Unavailable
			}
			_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
				Code:    code,
				Message: sanitizedStatusMessage(code),
			})
		}
		return
	}
	defer func() { _ = resp.Body.Close() }()
	// The HTTP/2 transport does not notice a canceled context while the request
	// body is blocked on flow control after the response started, so a stalled
	// stream rejected by its queue budget would never unwind. Closing the body
	// resets the upstream stream and wakes the reads below.
	stopClose := context.AfterFunc(ps.ctx, func() { _ = resp.Body.Close() })
	defer stopClose()

	if resp.StatusCode != http.StatusOK && !strings.HasPrefix(toLowerASCII(resp.Header.Get("Content-Type")), "application/grpc") {
		if !ps.resetByPeer.Load() {
			tp := extractUpstreamTrailers(resp)
			_ = sendTrailersFrame(sendFrame, ps.id, tp)
		}
		return
	}

	var hdr [lpmHeaderSize]byte
	for {
		_, err := io.ReadFull(resp.Body, hdr[:])
		if err == io.EOF {
			break
		}
		if err != nil {
			if !ps.resetByPeer.Load() {
				if abortErr := ps.getAbortErr(); abortErr != nil {
					_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
						Code:    abortErr.Code,
						Message: abortErr.Message,
					})
					return
				}
				if tp, ended := ps.contextTrailers(err); ended {
					_ = sendTrailersFrame(sendFrame, ps.id, tp)
					return
				}
				if p.cfg.errorLogger != nil {
					p.cfg.errorLogger(open.Method, err)
				}
				st, isStatus := FromError(err)
				if isStatus {
					_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
						Code:    st.Code,
						Message: st.Message,
					})
					return
				}
				code := st.Code
				if code == Unknown || code == OK {
					code = Internal
				}
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    code,
					Message: sanitizedStatusMessage(code),
				})
			}
			return
		}
		msgLen := uint32BE(hdr[1:5])
		if uint64(msgLen) > uint64(p.cfg.maxMessageBytes) {
			if !ps.resetByPeer.Load() {
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    ResourceExhausted,
					Message: "upstream LPM exceeds max message bytes",
				})
			}
			return
		}
		lpm := make([]byte, lpmHeaderSize+int(msgLen))
		copy(lpm[:lpmHeaderSize], hdr[:])
		if msgLen > 0 {
			if _, err := io.ReadFull(resp.Body, lpm[lpmHeaderSize:]); err != nil {
				if !ps.resetByPeer.Load() {
					if abortErr := ps.getAbortErr(); abortErr != nil {
						_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
							Code:    abortErr.Code,
							Message: abortErr.Message,
						})
						return
					}
					if tp, ended := ps.contextTrailers(err); ended {
						_ = sendTrailersFrame(sendFrame, ps.id, tp)
						return
					}
					if p.cfg.errorLogger != nil {
						p.cfg.errorLogger(open.Method, err)
					}
					_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
						Code:    Internal,
						Message: "internal server error",
					})
				}
				return
			}
		}
		if err := ps.checkDelivery(); err != nil {
			if !ps.resetByPeer.Load() {
				st, _ := FromError(err)
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{Code: st.Code, Message: st.Message})
			}
			return
		}
		if err := sendFrame(Frame{
			StreamID: ps.id,
			Type:     FrameData,
			Payload:  lpm,
		}); err != nil {
			return
		}
	}

	if ps.resetByPeer.Load() {
		return
	}
	if abortErr := ps.getAbortErr(); abortErr != nil {
		_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
			Code:    abortErr.Code,
			Message: abortErr.Message,
		})
		return
	}

	tp := extractUpstreamTrailers(resp)
	// A deadline or cancel can end the upstream stream with a reset that reads
	// as a clean end without a status; report why the stream really ended.
	if tp.Code == Unavailable || tp.Code == Internal || tp.Code == Unknown {
		if ctp, ended := ps.contextTrailers(nil); ended {
			tp = ctp
		}
	}
	_ = sendTrailersFrame(sendFrame, ps.id, tp)
}

func extractUpstreamTrailers(resp *http.Response) TrailersPayload {
	statusStr := resp.Trailer.Get("Grpc-Status")
	if statusStr == "" {
		statusStr = resp.Header.Get("Grpc-Status")
	}
	msgStr := resp.Trailer.Get("Grpc-Message")
	if msgStr == "" {
		msgStr = resp.Header.Get("Grpc-Message")
	}
	if msgStr != "" {
		if unescaped, err := url.PathUnescape(msgStr); err == nil {
			msgStr = unescaped
		}
	}

	code := OK
	if statusStr != "" {
		if parsed, err := strconv.ParseUint(strings.TrimSpace(statusStr), 10, 32); err == nil {
			code = Code(parsed)
		} else {
			code = Unknown
		}
	} else if resp.StatusCode != http.StatusOK {
		code = CodeFromHTTPStatus(resp.StatusCode)
		if msgStr == "" {
			msgStr = http.StatusText(resp.StatusCode)
		}
	} else {
		code = Internal
		msgStr = errcode.New(errcode.RPCInternal, "grpcws: upstream response ended without grpc-status", nil).Error()
	}

	var trailers Metadata
	for k, vals := range resp.Trailer {
		lk := toLowerASCII(k)
		if lk == "grpc-status" || lk == "grpc-message" {
			continue
		}
		if trailers == nil {
			trailers = make(Metadata)
		}
		trailers.Append(lk, vals...)
	}
	// A trailers-only response (an error before any message) carries the status
	// and its metadata in the response headers, so no HTTP trailers arrive.
	if resp.Trailer.Get("Grpc-Status") == "" && resp.Header.Get("Grpc-Status") != "" {
		for k, vals := range resp.Header {
			lk := toLowerASCII(k)
			if lk == "grpc-status" || lk == "grpc-message" || lk == "date" || isReservedGRPCHeader(lk) || strings.HasPrefix(lk, "grpc-accept-") || lk == "grpc-encoding" {
				continue
			}
			if trailers == nil {
				trailers = make(Metadata)
			}
			trailers.Append(lk, vals...)
		}
	}

	return TrailersPayload{
		Code:     code,
		Message:  msgStr,
		Trailers: trailers,
	}
}

func isReservedGRPCHeader(lk string) bool {
	switch lk {
	case "content-type", "content-length", "host", "connection", "upgrade", "te", "transfer-encoding", "grpc-timeout":
		return true
	}
	return strings.HasPrefix(lk, ":")
}
