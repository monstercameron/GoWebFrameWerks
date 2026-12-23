//go:build !js || !wasm

package grpcws

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func assertNoGoroutineLeaks(t *testing.T) {
	t.Helper()
	if p := pprof.Lookup("goroutineleak"); p != nil && p.Count() > 0 {
		t.Fatalf("goroutineleak profile reported %d leaked goroutines", p.Count())
	}
}

// testProtoMsg implements ProtoMessage (vtprotobuf-style) and encoding.BinaryMarshaler/Unmarshaler.
type testProtoMsg struct {
	Text string
	Num  uint32
}

func (m *testProtoMsg) MarshalVT() ([]byte, error) {
	b := make([]byte, 4+len(m.Text))
	binary.BigEndian.PutUint32(b[:4], m.Num)
	copy(b[4:], m.Text)
	return b, nil
}

func (m *testProtoMsg) UnmarshalVT(data []byte) error {
	if len(data) < 4 {
		return errors.New("short proto payload")
	}
	m.Num = binary.BigEndian.Uint32(data[:4])
	m.Text = string(data[4:])
	return nil
}

func (m *testProtoMsg) MarshalBinary() ([]byte, error) {
	return m.MarshalVT()
}

func (m *testProtoMsg) UnmarshalBinary(data []byte) error {
	return m.UnmarshalVT(data)
}

type fakeAnyCodec struct{}

func (fakeAnyCodec) Marshal(v any) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, errors.New("expected string")
	}
	return []byte("any:" + s), nil
}

func (fakeAnyCodec) Unmarshal(data []byte, dst any) error {
	p, ok := dst.(*string)
	if !ok {
		return errors.New("expected *string")
	}
	*p = strings.TrimPrefix(string(data), "any:")
	return nil
}

type fakeTypedCodec struct{}

func (fakeTypedCodec) Encode(v string) ([]byte, error) { return []byte("typed:" + v), nil }
func (fakeTypedCodec) Decode(data []byte) (string, error) {
	return strings.TrimPrefix(string(data), "typed:"), nil
}

func TestCodesAndStatus(t *testing.T) {
	cases := []struct {
		code     Code
		wantName string
		wantHTTP int
	}{
		{OK, "OK", 200},
		{Canceled, "Canceled", 499},
		{Unknown, "Unknown", 500},
		{InvalidArgument, "InvalidArgument", 400},
		{DeadlineExceeded, "DeadlineExceeded", 504},
		{NotFound, "NotFound", 404},
		{AlreadyExists, "AlreadyExists", 409},
		{PermissionDenied, "PermissionDenied", 403},
		{ResourceExhausted, "ResourceExhausted", 429},
		{FailedPrecondition, "FailedPrecondition", 400},
		{Aborted, "Aborted", 409},
		{OutOfRange, "OutOfRange", 400},
		{Unimplemented, "Unimplemented", 501},
		{Internal, "Internal", 500},
		{Unavailable, "Unavailable", 503},
		{DataLoss, "DataLoss", 500},
		{Unauthenticated, "Unauthenticated", 401},
		{Code(99), "Code(99)", 500},
	}

	for _, tc := range cases {
		t.Run(tc.wantName, func(t *testing.T) {
			if got := tc.code.String(); got != tc.wantName {
				t.Errorf("Code(%d).String() = %q, want %q", tc.code, got, tc.wantName)
			}
			if got := tc.code.HTTPStatus(); got != tc.wantHTTP {
				t.Errorf("Code(%d).HTTPStatus() = %d, want %d", tc.code, got, tc.wantHTTP)
			}
		})
	}

	httpCases := []struct {
		httpStatus int
		want       Code
	}{
		{200, OK},
		{400, InvalidArgument},
		{401, Unauthenticated},
		{403, PermissionDenied},
		{404, NotFound},
		{409, Aborted},
		{429, ResourceExhausted},
		{499, Canceled},
		{500, Internal},
		{501, Unimplemented},
		{503, Unavailable},
		{504, DeadlineExceeded},
		{418, Unknown},
	}
	for _, tc := range httpCases {
		if got := CodeFromHTTPStatus(tc.httpStatus); got != tc.want {
			t.Errorf("CodeFromHTTPStatus(%d) = %v, want %v", tc.httpStatus, got, tc.want)
		}
	}

	var nilStatus *Status
	if got := nilStatus.Error(); got != "" {
		t.Errorf("nil Status.Error() = %q, want empty", got)
	}
	if got := nilStatus.HTTPStatus(); got != 200 {
		t.Errorf("nil Status.HTTPStatus() = %d, want 200", got)
	}

	st := NewStatusWithTrailers(PermissionDenied, "denied", Pairs("reason", "acl"))
	if !strings.Contains(st.Error(), "PermissionDenied") || st.HTTPStatus() != 403 {
		t.Fatalf("unexpected Status: %v / %d", st, st.HTTPStatus())
	}
	if got := st.Trailers.Get("reason"); len(got) != 1 || got[0] != "acl" {
		t.Fatalf("trailers = %v, want [acl]", got)
	}

	if got, ok := FromError(nil); !ok || got.Code != OK {
		t.Fatalf("FromError(nil) = (%v, %v), want (OK, true)", got, ok)
	}
	if got, ok := FromError(context.Canceled); ok || got.Code != Canceled {
		t.Fatalf("FromError(Canceled) = (%v, %v), want (Canceled, false)", got, ok)
	}
	if got, ok := FromError(context.DeadlineExceeded); ok || got.Code != DeadlineExceeded {
		t.Fatalf("FromError(DeadlineExceeded) = (%v, %v), want (DeadlineExceeded, false)", got, ok)
	}
	if got, _ := FromError(errcode.New(errcode.RPCTooLarge, "too big", nil)); got.Code != ResourceExhausted {
		t.Fatalf("FromError(RPCTooLarge) = %v, want ResourceExhausted", got.Code)
	}
	if got, _ := FromError(errcode.New(errcode.RPCTimeout, "slow", nil)); got.Code != DeadlineExceeded {
		t.Fatalf("FromError(RPCTimeout) = %v, want DeadlineExceeded", got.Code)
	}
	if got, _ := FromError(errcode.New(errcode.RPCBadRequest, "bad", nil)); got.Code != InvalidArgument {
		t.Fatalf("FromError(RPCBadRequest) = %v, want InvalidArgument", got.Code)
	}
	if got, _ := FromError(errcode.New(errcode.RPCCSRF, "csrf", nil)); got.Code != PermissionDenied {
		t.Fatalf("FromError(RPCCSRF) = %v, want PermissionDenied", got.Code)
	}
	if got, _ := FromError(errcode.New(errcode.RPCUnregistered, "missing", nil)); got.Code != Unimplemented {
		t.Fatalf("FromError(RPCUnregistered) = %v, want Unimplemented", got.Code)
	}
	if got, _ := FromError(errcode.New(errcode.RPCInternal, "boom", nil)); got.Code != Internal {
		t.Fatalf("FromError(RPCInternal) = %v, want Internal", got.Code)
	}
}

func TestMetadataOperations(t *testing.T) {
	md := Pairs("X-Trace-ID", "abc", "x-trace-id", "def", "Authorization", "Bearer tok")
	if got := md.Get("X-TRACE-ID"); len(got) != 2 || got[0] != "abc" || got[1] != "def" {
		t.Fatalf("md.Get(X-TRACE-ID) = %v, want [abc def]", got)
	}
	md.Set("X-Trace-ID", "only")
	if got := md.Get("x-trace-id"); len(got) != 1 || got[0] != "only" {
		t.Fatalf("md.Set failed: %v", got)
	}
	cloned := md.Clone()
	cloned.Append("x-trace-id", "second")
	if len(md.Get("x-trace-id")) != 1 {
		t.Fatalf("Clone aliased original metadata")
	}
	normalized := MD(map[string][]string{"X-Mixed": {"v1"}})
	if got := normalized.Get("x-mixed"); len(got) != 1 || got[0] != "v1" {
		t.Fatalf("MD normalization failed: %v", got)
	}

	ctx := WithOutgoingMetadata(context.Background(), Pairs("k1", "v1"))
	ctx = WithOutgoingMetadata(ctx, Pairs("K1", "v2", "k2", "v3"))
	out, ok := OutgoingMetadata(ctx)
	if !ok || len(out.Get("k1")) != 2 || out.Get("k2")[0] != "v3" {
		t.Fatalf("OutgoingMetadata = (%v, %v)", out, ok)
	}

	defer func() {
		rec := recover()
		if rec == nil {
			t.Fatalf("expected panic on odd Pairs count")
		}
		err, _ := rec.(error)
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.RPCBadRequest {
			t.Fatalf("panic code = (%q, %v), want RPCBadRequest", code, ok)
		}
	}()
	Pairs("odd")
}

func TestLPMAndTunnelFrames(t *testing.T) {
	msg := bytes.Repeat([]byte("hello-grpcws-"), 64)
	for _, compress := range []bool{false, true} {
		encoded, err := EncodeLPM(msg, compress)
		if err != nil {
			t.Fatalf("EncodeLPM(compress=%v) err = %v", compress, err)
		}
		got, gotComp, consumed, err := DecodeLPM(encoded, DefaultMaxMessageBytes)
		if err != nil {
			t.Fatalf("DecodeLPM(compress=%v) err = %v", compress, err)
		}
		if gotComp != compress || consumed != len(encoded) || !bytes.Equal(got, msg) {
			t.Fatalf("DecodeLPM mismatch: comp=%v consumed=%d len=%d", gotComp, consumed, len(got))
		}
	}

	// Truncated header & body
	if _, _, _, err := DecodeLPM([]byte{0, 0, 0}, 1024); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated header err = %v, want ErrUnexpectedEOF", err)
	}
	if _, _, _, err := DecodeLPM([]byte{0, 0, 0, 0, 10, 1, 2}, 1024); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated body err = %v, want ErrUnexpectedEOF", err)
	}
	// Invalid flag
	if _, _, _, err := DecodeLPM([]byte{0x02, 0, 0, 0, 0}, 1024); err == nil {
		t.Fatalf("expected error on invalid LPM compression flag")
	}
	// Oversized LPM & gzip bomb cap
	bigComp, err := EncodeLPM(bytes.Repeat([]byte("A"), 2048), true)
	if err != nil {
		t.Fatalf("EncodeLPM big err = %v", err)
	}
	if _, _, _, err := DecodeLPM(bigComp, 512); err == nil {
		t.Fatalf("expected RPCTooLarge on decompressed gzip exceeding maxBytes")
	} else if c, _ := errcode.CodeOf(err); c != errcode.RPCTooLarge {
		t.Fatalf("errcode = %q, want RPCTooLarge", c)
	}

	// Frame types + round-trip
	types := []FrameType{FrameOpen, FrameData, FrameHalfClose, FrameTrailers, FrameReset, FramePing, FramePong}
	for _, ft := range types {
		if ft.String() == "" {
			t.Fatalf("empty FrameType.String()")
		}
		raw, err := EncodeFrame(Frame{StreamID: 42, Type: ft, Flags: 0x03, Payload: []byte("abc")})
		if err != nil {
			t.Fatalf("EncodeFrame err = %v", err)
		}
		dec, err := DecodeFrame(raw, 1024)
		if err != nil {
			t.Fatalf("DecodeFrame err = %v", err)
		}
		if dec.StreamID != 42 || dec.Type != ft || dec.Flags != 0x03 || string(dec.Payload) != "abc" {
			t.Fatalf("decoded frame mismatch: %+v", dec)
		}
	}

	// Open & Trailers payloads
	opRaw, err := EncodeOpenPayload(OpenPayload{
		Method:     "/pkg.Echo/Say",
		DeadlineMs: 1234,
		Metadata:   Pairs("x-user", "alice", "x-role", "admin"),
	})
	if err != nil {
		t.Fatalf("EncodeOpenPayload err = %v", err)
	}
	opDec, err := DecodeOpenPayload(opRaw)
	if err != nil || opDec.Method != "/pkg.Echo/Say" || opDec.DeadlineMs != 1234 || opDec.Metadata.Get("x-user")[0] != "alice" {
		t.Fatalf("DecodeOpenPayload = (%+v, %v)", opDec, err)
	}

	trRaw, err := EncodeTrailersPayload(TrailersPayload{
		Code:     NotFound,
		Message:  "missing item",
		Trailers: Pairs("x-detail", "42"),
	})
	if err != nil {
		t.Fatalf("EncodeTrailersPayload err = %v", err)
	}
	trDec, err := DecodeTrailersPayload(trRaw)
	if err != nil || trDec.Code != NotFound || trDec.Message != "missing item" || trDec.Trailers.Get("x-detail")[0] != "42" {
		t.Fatalf("DecodeTrailersPayload = (%+v, %v)", trDec, err)
	}

	if got := DecodeResetPayload(EncodeResetPayload(Aborted)); got != Aborted {
		t.Fatalf("DecodeResetPayload = %v, want Aborted", got)
	}
	if got := DecodeResetPayload(nil); got != Canceled {
		t.Fatalf("DecodeResetPayload(nil) = %v, want Canceled", got)
	}
}

func TestZeroReflectCodecs(t *testing.T) {
	// RawBytesCodec
	rb := RawBytesCodec{}
	rawOut, err := rb.Marshal([]byte{1, 2, 3})
	if err != nil || !bytes.Equal(rawOut, []byte{1, 2, 3}) {
		t.Fatalf("RawBytesCodec.Marshal = (%v, %v)", rawOut, err)
	}
	rawIn, err := rb.Unmarshal(rawOut)
	if err != nil || !bytes.Equal(rawIn, []byte{1, 2, 3}) {
		t.Fatalf("RawBytesCodec.Unmarshal = (%v, %v)", rawIn, err)
	}

	// ProtoCodec
	pc := NewProtoStructCodec[testProtoMsg]()
	b, err := pc.Marshal(&testProtoMsg{Text: "hi", Num: 7})
	if err != nil {
		t.Fatalf("ProtoCodec.Marshal err = %v", err)
	}
	pm, err := pc.Unmarshal(b)
	if err != nil || pm.Text != "hi" || pm.Num != 7 {
		t.Fatalf("ProtoCodec.Unmarshal = (%+v, %v)", pm, err)
	}
	if _, err := (ProtoCodec[*testProtoMsg]{}).Unmarshal(b); err == nil {
		t.Fatalf("expected error for ProtoCodec with nil New factory")
	}

	// BinaryCodec
	bc := NewBinaryStructCodec[testProtoMsg]()
	b2, err := bc.Marshal(&testProtoMsg{Text: "bin", Num: 9})
	if err != nil {
		t.Fatalf("BinaryCodec.Marshal err = %v", err)
	}
	bm, err := bc.Unmarshal(b2)
	if err != nil || bm.Text != "bin" || bm.Num != 9 {
		t.Fatalf("BinaryCodec.Unmarshal = (%+v, %v)", bm, err)
	}
	if _, err := (BinaryCodec[*testProtoMsg]{}).Unmarshal(b2); err == nil {
		t.Fatalf("expected error for BinaryCodec with nil New factory")
	}

	// RXCodec & RXTypedCodec
	rxc := RXCodec[string](fakeAnyCodec{})
	enc, err := rxc.Marshal("world")
	if err != nil || string(enc) != "any:world" {
		t.Fatalf("RXCodec.Marshal = (%q, %v)", enc, err)
	}
	dec, err := rxc.Unmarshal(enc)
	if err != nil || dec != "world" {
		t.Fatalf("RXCodec.Unmarshal = (%q, %v)", dec, err)
	}

	rxt := RXTypedCodec[string](fakeTypedCodec{})
	enc2, err := rxt.Marshal("fast")
	if err != nil || string(enc2) != "typed:fast" {
		t.Fatalf("RXTypedCodec.Marshal = (%q, %v)", enc2, err)
	}
	dec2, err := rxt.Unmarshal(enc2)
	if err != nil || dec2 != "fast" {
		t.Fatalf("RXTypedCodec.Unmarshal = (%q, %v)", dec2, err)
	}
}

func startTestServer(t *testing.T, srv *Server) (*httptest.Server, string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", srv)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"
	return ts, wsURL
}

func TestUnaryEndToEndCompressedMetadataErrorsAndPanic(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer(WithServerCompression(true))
	protoCodec := NewProtoStructCodec[testProtoMsg]()

	var interceptorOrder []string
	var icMu sync.Mutex
	srv.Use(
		func(ctx context.Context, info *StreamInfo, next Handler) error {
			icMu.Lock()
			interceptorOrder = append(interceptorOrder, "first:"+info.FullMethod)
			icMu.Unlock()
			SetTrailer(ctx, Pairs("x-ic", "1"))
			return next(ctx)
		},
		func(ctx context.Context, info *StreamInfo, next Handler) error {
			icMu.Lock()
			interceptorOrder = append(interceptorOrder, "second:"+info.FullMethod)
			icMu.Unlock()
			return next(ctx)
		},
	)

	RegisterUnary(srv, "/test.Echo/Say", protoCodec, protoCodec, func(ctx context.Context, req *testProtoMsg) (*testProtoMsg, error) {
		md, _ := IncomingMetadata(ctx)
		user := ""
		if vals := md.Get("x-user"); len(vals) > 0 {
			user = vals[0]
		}
		if _, hasDL := ctx.Deadline(); !hasDL {
			return nil, NewStatus(InvalidArgument, "missing deadline")
		}
		if req.Text == "fail" {
			return nil, NewStatusWithTrailers(NotFound, "entity missing", Pairs("x-err-code", "E404"))
		}
		if req.Text == "panic" {
			panic("kaboom")
		}
		return &testProtoMsg{
			Text: req.Text + ":" + user,
			Num:  req.Num + 1,
		}, nil
	})

	_, wsURL := startTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL, WithCompression(true), WithPingInterval(50*time.Millisecond))
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	// Success with metadata + deadline + gzip compression
	reqCtx := WithOutgoingMetadata(ctx, Pairs("X-User", "gopher"))
	resp, err := Unary(reqCtx, client, "/test.Echo/Say", &testProtoMsg{Text: "hello", Num: 41}, protoCodec, protoCodec)
	if err != nil {
		t.Fatalf("Unary err = %v", err)
	}
	if resp.Text != "hello:gopher" || resp.Num != 42 {
		t.Fatalf("Unary resp = %+v, want {hello:gopher, 42}", resp)
	}

	// Status error with trailers
	_, err = Unary(reqCtx, client, "/test.Echo/Say", &testProtoMsg{Text: "fail"}, protoCodec, protoCodec)
	var st *Status
	if !errors.As(err, &st) {
		t.Fatalf("expected *Status error, got %v", err)
	}
	if st.Code != NotFound || st.Message != "entity missing" {
		t.Fatalf("status = (%v, %q), want (NotFound, entity missing)", st.Code, st.Message)
	}
	if got := st.Trailers.Get("x-err-code"); len(got) != 1 || got[0] != "E404" {
		t.Fatalf("error trailers = %v, want [E404]", got)
	}
	if got := st.Trailers.Get("x-ic"); len(got) != 1 || got[0] != "1" {
		t.Fatalf("interceptor trailer = %v, want [1]", got)
	}

	// Panic recovery returns Code Internal
	_, err = Unary(reqCtx, client, "/test.Echo/Say", &testProtoMsg{Text: "panic"}, protoCodec, protoCodec)
	if !errors.As(err, &st) || st.Code != Internal {
		t.Fatalf("panic status = (%v, %v), want Internal", st, err)
	}

	// Unimplemented method
	_, err = Unary(reqCtx, client, "/test.Echo/Missing", &testProtoMsg{}, protoCodec, protoCodec)
	if !errors.As(err, &st) || st.Code != Unimplemented {
		t.Fatalf("unimplemented status = (%v, %v), want Unimplemented", st, err)
	}

	icMu.Lock()
	gotOrder := append([]string(nil), interceptorOrder...)
	icMu.Unlock()
	if len(gotOrder) < 2 || gotOrder[0] != "first:/test.Echo/Say" || gotOrder[1] != "second:/test.Echo/Say" {
		t.Fatalf("interceptor order = %v", gotOrder)
	}
}

func TestServerStreamingEndToEnd(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterServerStream(srv, "/test.Stream/Count", StringCodec{}, StringCodec{}, func(ctx context.Context, req string, w *ServerStreamWriter[string]) error {
		w.SetTrailer(Pairs("x-count", "3"))
		for i := 1; i <= 3; i++ {
			if err := w.Send(req + "-" + strconv.Itoa(i)); err != nil {
				return err
			}
		}
		return nil
	})

	_, wsURL := startTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	stream, err := OpenServerStream(ctx, client, "/test.Stream/Count", "item", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenServerStream err = %v", err)
	}
	defer func() { _ = stream.Close() }()

	var got []string
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Recv err = %v", err)
		}
		got = append(got, msg)
	}
	if len(got) != 3 || got[0] != "item-1" || got[1] != "item-2" || got[2] != "item-3" {
		t.Fatalf("stream msgs = %v, want [item-1 item-2 item-3]", got)
	}
	if tr := stream.Trailer().Get("x-count"); len(tr) != 1 || tr[0] != "3" {
		t.Fatalf("stream trailer x-count = %v, want [3]", tr)
	}
}

func TestClientStreamingEndToEnd(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterClientStream(srv, "/test.Stream/Join", StringCodec{}, StringCodec{}, func(ctx context.Context, r *ClientStreamReader[string]) (string, error) {
		var parts []string
		for {
			msg, err := r.Recv()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return "", err
			}
			parts = append(parts, msg)
		}
		SetTrailer(ctx, Pairs("x-total", strconv.Itoa(len(parts))))
		return strings.Join(parts, ","), nil
	})

	_, wsURL := startTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	cs, err := OpenClientStream(ctx, client, "/test.Stream/Join", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenClientStream err = %v", err)
	}
	for _, p := range []string{"alpha", "beta", "gamma"} {
		if err := cs.Send(p); err != nil {
			t.Fatalf("Send(%q) err = %v", p, err)
		}
	}
	res, err := cs.CloseAndRecv()
	if err != nil {
		t.Fatalf("CloseAndRecv err = %v", err)
	}
	if res != "alpha,beta,gamma" {
		t.Fatalf("CloseAndRecv = %q, want alpha,beta,gamma", res)
	}
	if tr := cs.Trailer().Get("x-total"); len(tr) != 1 || tr[0] != "3" {
		t.Fatalf("trailer x-total = %v, want [3]", tr)
	}
}

func TestBidiStreamingMultiplexedEndToEnd(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterBidiStream(srv, "/test.Chat/Duplex", StringCodec{}, StringCodec{}, func(ctx context.Context, s *BidiServerStream[string, string]) error {
		s.SetTrailer(Pairs("x-mode", "bidi"))
		for {
			msg, err := s.Recv()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if err := s.Send("echo:" + msg); err != nil {
				return err
			}
		}
	})
	RegisterUnary(srv, "/test.Chat/Ping", StringCodec{}, StringCodec{}, func(_ context.Context, req string) (string, error) {
		return "pong:" + req, nil
	})

	_, wsURL := startTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// ONE WebSocket connection shared across multiple concurrent bidi + unary streams!
	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	const streams = 4
	const msgsPerStream = 10
	var wg sync.WaitGroup
	errCh := make(chan error, streams*2)

	for sIdx := range streams {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			bs, err := OpenBidiStream(ctx, client, "/test.Chat/Duplex", StringCodec{}, StringCodec{})
			if err != nil {
				errCh <- err
				return
			}
			defer func() { _ = bs.Close() }()

			sendDone := make(chan error, 1)
			go func() {
				for m := range msgsPerStream {
					if err := bs.Send("s" + strconv.Itoa(id) + "-m" + strconv.Itoa(m)); err != nil {
						sendDone <- err
						return
					}
				}
				sendDone <- bs.CloseSend()
			}()

			var recvd []string
			for {
				msg, err := bs.Recv()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					errCh <- err
					return
				}
				recvd = append(recvd, msg)
			}
			if sErr := <-sendDone; sErr != nil {
				errCh <- sErr
				return
			}
			if len(recvd) != msgsPerStream {
				errCh <- errors.New("unexpected received count")
				return
			}
			for m := range msgsPerStream {
				want := "echo:s" + strconv.Itoa(id) + "-m" + strconv.Itoa(m)
				if recvd[m] != want {
					errCh <- errors.New("mismatch: got " + recvd[m] + " want " + want)
					return
				}
			}
			if tr := bs.Trailer().Get("x-mode"); len(tr) != 1 || tr[0] != "bidi" {
				errCh <- errors.New("missing x-mode trailer")
			}
		}(sIdx)

		// Concurrent unary call on the exact same WebSocket client!
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			got, err := Unary(ctx, client, "/test.Chat/Ping", strconv.Itoa(id), StringCodec{}, StringCodec{})
			if err != nil {
				errCh <- err
				return
			}
			if got != "pong:"+strconv.Itoa(id) {
				errCh <- errors.New("unary mismatch: " + got)
			}
		}(sIdx)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("multiplexed RPC error: %v", err)
		}
	}
}

func TestContextCancellationSendsFrameReset(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	handlerStarted := make(chan struct{})
	handlerCanceled := make(chan struct{})

	RegisterUnary(srv, "/test.Cancel/Wait", StringCodec{}, StringCodec{}, func(ctx context.Context, _ string) (string, error) {
		close(handlerStarted)
		<-ctx.Done()
		close(handlerCanceled)
		return "", ctx.Err()
	})

	_, wsURL := startTestServer(t, srv)
	connCtx, connCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer connCancel()

	client, err := Dial(connCtx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	callCtx, callCancel := context.WithCancel(connCtx)
	callErrCh := make(chan error, 1)
	go func() {
		_, err := Unary(callCtx, client, "/test.Cancel/Wait", "go", StringCodec{}, StringCodec{})
		callErrCh <- err
	}()

	<-handlerStarted
	callCancel()

	select {
	case <-handlerCanceled:
	case <-time.After(2 * time.Second):
		t.Fatalf("server handler context was not canceled via FrameReset")
	}

	err = <-callErrCh
	var st *Status
	if !errors.As(err, &st) || st.Code != Canceled {
		t.Fatalf("Unary err after cancel = %v, want Canceled", err)
	}
}

func TestOriginValidationAndUpgradeSecurity(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	// 1. Default same-origin policy rejects evil cross-origin
	srvDefault := NewServer()
	RegisterUnary(srvDefault, "/test.Sec/Ping", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return s, nil
	})
	ts1, wsURL1 := startTestServer(t, srvDefault)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := Dial(ctx, wsURL1, WithOrigin("https://evil.example.com")); err == nil {
		t.Fatalf("expected 403 rejection for cross-origin WebSocket hijack")
	} else if !strings.Contains(err.Error(), "403") {
		t.Fatalf("cross-origin err = %v, want HTTP 403", err)
	}

	// Same-origin succeeds
	c1, err := Dial(ctx, wsURL1, WithOrigin(ts1.URL))
	if err != nil {
		t.Fatalf("same-origin Dial err = %v", err)
	}
	got, err := Unary(ctx, c1, "/test.Sec/Ping", "ok", StringCodec{}, StringCodec{})
	_ = c1.Close()
	if err != nil || got != "ok" {
		t.Fatalf("same-origin Unary = (%q, %v)", got, err)
	}

	// 2. Explicit WithAllowedOrigins & WithRequireOrigin
	srvStrict := NewServer(WithAllowedOrigins("https://trusted.example.com"), WithRequireOrigin(true))
	RegisterUnary(srvStrict, "/test.Sec/Ping", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return s, nil
	})
	ts2, wsURL2 := startTestServer(t, srvStrict)

	if _, err := Dial(ctx, wsURL2); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("missing origin with WithRequireOrigin err = %v, want 403", err)
	}
	if _, err := Dial(ctx, wsURL2, WithOrigin("https://evil.example.com")); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("untrusted origin err = %v, want 403", err)
	}
	c2, err := Dial(ctx, wsURL2, WithOrigin("https://trusted.example.com"))
	if err != nil {
		t.Fatalf("trusted origin Dial err = %v", err)
	}
	_ = c2.Close()

	// 3. Invalid upgrade method / headers / subprotocol
	resp, err := ts2.Client().Post(ts2.URL+"/_fw/grpc-ws", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST upgrade err = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, ts2.URL+"/_fw/grpc-ws", nil)
	req.Header.Set("Origin", "https://trusted.example.com")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Sec-WebSocket-Protocol", "wrong-proto")
	resp2, err := ts2.Client().Do(req)
	if err != nil {
		t.Fatalf("bad proto req err = %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad proto status = %d, want 400", resp2.StatusCode)
	}
}

func TestRFC6455FragmentationAndPingPong(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterUnary(srv, "/test.Frag/Echo", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return "frag:" + s, nil
	})
	ts, _ := startTestServer(t, srv)

	u, _ := url.Parse(ts.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatalf("net.Dial err = %v", err)
	}
	defer func() { _ = conn.Close() }()

	var keyRaw [16]byte
	_, _ = rand.Read(keyRaw[:])
	wsKey := base64.StdEncoding.EncodeToString(keyRaw[:])

	upgradeReq := "GET /_fw/grpc-ws HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + wsKey + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"Sec-WebSocket-Protocol: " + Subprotocol + "\r\n\r\n"
	if err := writeAll(conn, []byte(upgradeReq)); err != nil {
		t.Fatalf("write upgrade err = %v", err)
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade resp = (%v, %v)", resp, err)
	}
	_ = resp.Body.Close()

	writeRawWSFrame := func(fin bool, opcode byte, payload []byte) {
		var mask [4]byte
		_, _ = rand.Read(mask[:])
		var hdr [6]byte
		if fin {
			hdr[0] = 0x80 | opcode
		} else {
			hdr[0] = opcode
		}
		hdr[1] = 0x80 | byte(len(payload))
		copy(hdr[2:6], mask[:])
		buf := make([]byte, 6+len(payload))
		copy(buf[:6], hdr[:])
		copy(buf[6:], payload)
		for i := range buf[6:] {
			buf[6+i] ^= mask[i&3]
		}
		if err := writeAll(conn, buf); err != nil {
			t.Fatalf("writeRawWSFrame err = %v", err)
		}
	}

	// Send FrameOpen as fragmented WS frames with an interleaved WS Ping!
	opBytes, _ := EncodeOpenPayload(OpenPayload{Method: "/test.Frag/Echo"})
	fullOpenFrame, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameOpen, Payload: opBytes})
	mid := len(fullOpenFrame) / 2
	writeRawWSFrame(false, wsOpcodeBinary, fullOpenFrame[:mid])
	writeRawWSFrame(true, wsOpcodePing, []byte("hi"))
	writeRawWSFrame(true, wsOpcodeCont, fullOpenFrame[mid:])

	lpm, _ := EncodeLPM([]byte("chunked"), false)
	dataFrame, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameData, Payload: lpm})
	writeRawWSFrame(true, wsOpcodeBinary, dataFrame)
	halfFrame, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameHalfClose})
	writeRawWSFrame(true, wsOpcodeBinary, halfFrame)

	fc := newWSFrameConn(conn, br, true, DefaultMaxMessageBytes)
	// First, verify WS Pong was returned for the interleaved Ping, then FrameData + FrameTrailers
	var hdr [2]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		t.Fatalf("read pong hdr err = %v", err)
	}
	if hdr[0]&0x0f != wsOpcodePong || hdr[1]&0x7f != 2 {
		t.Fatalf("expected Pong frame, got hdr=%v", hdr)
	}
	var pongBody [2]byte
	if _, err := io.ReadFull(br, pongBody[:]); err != nil || string(pongBody[:]) != "hi" {
		t.Fatalf("pong body = (%q, %v), want hi", pongBody, err)
	}

	msgBytes, err := fc.Recv()
	if err != nil {
		t.Fatalf("fc.Recv data err = %v", err)
	}
	df, err := DecodeFrame(msgBytes, DefaultMaxMessageBytes)
	if err != nil || df.Type != FrameData {
		t.Fatalf("expected FrameData, got (%+v, %v)", df, err)
	}
	payload, _, _, err := DecodeLPM(df.Payload, DefaultMaxMessageBytes)
	if err != nil || string(payload) != "frag:chunked" {
		t.Fatalf("decoded LPM = (%q, %v), want frag:chunked", payload, err)
	}
}

func TestClientReconnectOnDrop(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	var connCount atomic.Int32
	srv := NewServer()
	RegisterUnary(srv, "/test.Reconn/Ping", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return "ok:" + s, nil
	})

	droppedFirst := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/_fw/grpc-ws", func(w http.ResponseWriter, r *http.Request) {
		n := connCount.Add(1)
		if n == 1 {
			ws, err := acceptWebSocket(w, r, nil, false, DefaultMaxMessageBytes)
			if err != nil {
				return
			}
			// Drop the first connection right after receiving or immediately.
			_ = ws.Close()
			close(droppedFirst)
			return
		}
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL, WithReconnect(15*time.Millisecond, 50*time.Millisecond, 10))
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	<-droppedFirst
	// Wait briefly until reconnect establishes connection #2 and Unary succeeds.
	var got string
	pollUntil(2*time.Second, 15*time.Millisecond, func() bool {
		got, err = Unary(ctx, client, "/test.Reconn/Ping", "after", StringCodec{}, StringCodec{})
		return err == nil
	})
	if err != nil || got != "ok:after" {
		t.Fatalf("Unary after reconnect = (%q, %v), want ok:after", got, err)
	}
}

// pollUntil reports whether cond became true within d, checking every tick. It
// waits on real sockets and OS timers that a synctest bubble cannot drive, so it
// is bounded by a deadline instead of a fixed sleep.
func pollUntil(d, every time.Duration, cond func() bool) bool {
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if cond() {
			return true
		}
		select {
		case <-deadline.C:
			return cond()
		case <-tick.C:
		}
	}
}

func TestUpstreamHTTP2Proxy(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	// Start a native HTTP/2 h2c upstream gRPC server (exercises SetUnencryptedHTTP2(true) when httpClient == nil!).
	upstreamStarted := make(chan struct{})
	var canceledOnUpstream atomic.Bool
	upstreamHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			http.Error(w, "expected HTTP/2", http.StatusHTTPVersionNotSupported)
			return
		}
		if r.Header.Get("Content-Type") != "application/grpc" {
			http.Error(w, "bad content-type", http.StatusUnsupportedMediaType)
			return
		}
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		w.Header().Add("Trailer", "Grpc-Message")
		w.Header().Add("Trailer", "X-Upstream-Trailer")

		switch r.URL.Path {
		case "/pkg.Native/Unary":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.Header().Set("Grpc-Status", strconv.Itoa(int(Internal)))
				return
			}
			msg, _, _, err := DecodeLPM(body, DefaultMaxMessageBytes)
			if err != nil {
				w.Header().Set("Grpc-Status", strconv.Itoa(int(InvalidArgument)))
				w.Header().Set("Grpc-Message", err.Error())
				return
			}
			token := r.Header.Get("X-Auth")
			out, _ := EncodeLPM([]byte("h2:"+string(msg)+":"+token), false)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
			w.Header().Set("Grpc-Status", "0")
			w.Header().Set("X-Upstream-Trailer", "ok-h2")

		case "/pkg.Native/Error":
			w.WriteHeader(http.StatusOK)
			w.Header().Set("Grpc-Status", strconv.Itoa(int(PermissionDenied)))
			w.Header().Set("Grpc-Message", url.PathEscape("forbidden%resource"))

		case "/pkg.Native/MissingStatusEmpty":
			w.WriteHeader(http.StatusOK)

		case "/pkg.Native/MissingStatusMessage":
			w.WriteHeader(http.StatusOK)
			out, _ := EncodeLPM([]byte("incomplete"), false)
			_, _ = w.Write(out)

		case "/pkg.Native/MissingStatusStream":
			w.WriteHeader(http.StatusOK)
			out, _ := EncodeLPM([]byte("partial"), false)
			_, _ = w.Write(out)

		case "/pkg.Native/Stream":
			body, _ := io.ReadAll(r.Body)
			msg, _, _, _ := DecodeLPM(body, DefaultMaxMessageBytes)
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			for i := 1; i <= 2; i++ {
				out, _ := EncodeLPM([]byte(string(msg)+"#"+strconv.Itoa(i)), false)
				_, _ = w.Write(out)
				if fl != nil {
					fl.Flush()
				}
			}
			w.Header().Set("Grpc-Status", "0")
			w.Header().Set("X-Upstream-Trailer", "stream-done")

		case "/pkg.Native/CancelWatch":
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			close(upstreamStarted)
			<-r.Context().Done()
			canceledOnUpstream.Store(true)

		default:
			w.Header().Set("Grpc-Status", strconv.Itoa(int(Unimplemented)))
			w.Header().Set("Grpc-Message", "unknown")
		}
	})

	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	h2Srv := &http.Server{
		Handler:   upstreamHandler,
		Protocols: &protos,
	}
	go func() { _ = h2Srv.Serve(ln) }()
	t.Cleanup(func() { _ = h2Srv.Close() })

	proxy := NewUpstreamProxy("http://"+ln.Addr().String(), nil)
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	wsTS := httptest.NewServer(mux)
	t.Cleanup(wsTS.Close)
	wsURL := "ws" + strings.TrimPrefix(wsTS.URL, "http") + "/_fw/grpc-ws"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial proxy err = %v", err)
	}
	defer func() { _ = client.Close() }()

	// 1. Unary via HTTP/2 proxy
	uCtx := WithOutgoingMetadata(ctx, Pairs("x-auth", "secret"))
	got, err := Unary(uCtx, client, "/pkg.Native/Unary", "ping", StringCodec{}, StringCodec{})
	if err != nil || got != "h2:ping:secret" {
		t.Fatalf("proxy Unary = (%q, %v), want h2:ping:secret", got, err)
	}

	// 2. Upstream Grpc-Status error + percent-decoded Grpc-Message
	_, err = Unary(ctx, client, "/pkg.Native/Error", "x", StringCodec{}, StringCodec{})
	var st *Status
	if !errors.As(err, &st) || st.Code != PermissionDenied || st.Message != "forbidden%resource" {
		t.Fatalf("proxy Error = (%+v, %v), want PermissionDenied forbidden%%resource", st, err)
	}

	// Missing final statuses must fail even when the HTTP/2 body ends cleanly.
	for _, method := range []string{"/pkg.Native/MissingStatusEmpty", "/pkg.Native/MissingStatusMessage"} {
		_, err := Unary(ctx, client, method, "x", StringCodec{}, StringCodec{})
		if !errors.As(err, &st) || st.Code != Internal {
			t.Errorf("proxy %s = (%+v, %v), want Internal terminal status error", method, st, err)
		}
	}
	missing, err := OpenServerStream(ctx, client, "/pkg.Native/MissingStatusStream", "x", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenServerStream missing status err = %v", err)
	}
	if item, err := missing.Recv(); err != nil || item != "partial" {
		t.Fatalf("missing status first Recv = (%q, %v), want partial", item, err)
	}
	if _, err := missing.Recv(); !errors.As(err, &st) || st.Code != Internal {
		t.Fatalf("missing status terminal Recv = (%+v, %v), want Internal", st, err)
	}
	if _, err := missing.Recv(); !errors.As(err, &st) || st.Code != Internal {
		t.Fatalf("missing status repeated terminal Recv = %v, want same Internal terminal result", err)
	}
	_ = missing.Close()

	// 3. Server-streaming via HTTP/2 proxy
	ss, err := OpenServerStream(ctx, client, "/pkg.Native/Stream", "ev", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("proxy OpenServerStream err = %v", err)
	}
	var items []string
	for {
		item, err := ss.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("proxy stream Recv err = %v", err)
		}
		items = append(items, item)
	}
	if len(items) != 2 || items[0] != "ev#1" || items[1] != "ev#2" {
		t.Fatalf("proxy stream items = %v, want [ev#1 ev#2]", items)
	}
	if tr := ss.Trailer().Get("x-upstream-trailer"); len(tr) != 1 || tr[0] != "stream-done" {
		t.Fatalf("proxy stream trailer = %v, want [stream-done]", tr)
	}
	_ = ss.Close()

	// 4. Cancel propagation through proxy
	cCtx, cCancel := context.WithCancel(ctx)
	bs, err := OpenBidiStream(cCtx, client, "/pkg.Native/CancelWatch", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("proxy OpenBidiStream err = %v", err)
	}
	select {
	case <-upstreamStarted:
	case <-time.After(2 * time.Second):
		t.Fatalf("upstream CancelWatch handler did not start")
	}
	cCancel()
	_, _ = bs.Recv()
	_ = bs.Close()

	pollUntil(2*time.Second, 10*time.Millisecond, canceledOnUpstream.Load)
	if !canceledOnUpstream.Load() {
		t.Fatalf("expected upstream HTTP/2 request context cancellation")
	}
}

func TestExtractUpstreamTrailersRequiresStatus(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		header     http.Header
		trailer    http.Header
		want       Code
	}{
		{name: "explicit ok", statusCode: http.StatusOK, trailer: http.Header{"Grpc-Status": []string{"0"}}, want: OK},
		{name: "trailers only nonzero in headers", statusCode: http.StatusOK, header: http.Header{"Grpc-Status": []string{"7"}, "Grpc-Message": []string{"denied"}}, want: PermissionDenied},
		{name: "malformed", statusCode: http.StatusOK, trailer: http.Header{"Grpc-Status": []string{"bad"}}, want: Unknown},
		{name: "non-200 fallback", statusCode: http.StatusBadGateway, want: CodeFromHTTPStatus(http.StatusBadGateway)},
		{name: "missing status", statusCode: http.StatusOK, want: Internal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := extractUpstreamTrailers(&http.Response{StatusCode: tc.statusCode, Header: tc.header, Trailer: tc.trailer})
			if got.Code != tc.want {
				t.Fatalf("got code %v, want %v", got.Code, tc.want)
			}
			if tc.name == "missing status" && !strings.Contains(got.Message, "FW-RPC-") {
				t.Fatalf("got missing-status message %q, want coded FW-RPC error", got.Message)
			}
		})
	}
}

func TestEdgeCasesLimitsAndLargeFrames(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	// URL validation cases
	for _, bad := range []string{"", "http://example.com", "javascript:alert(1)", "//evil.com/ws"} {
		if err := validateWSURL(bad); err == nil {
			t.Errorf("validateWSURL(%q) = nil, want error", bad)
		}
	}
	for _, good := range []string{"ws://localhost/ws", "wss://example.com/ws", "/_fw/grpc-ws"} {
		if err := validateWSURL(good); err != nil {
			t.Errorf("validateWSURL(%q) err = %v", good, err)
		}
	}

	// Constructor & codec edge cases
	pc := NewProtoCodec(func() *testProtoMsg { return &testProtoMsg{} })
	bc := NewBinaryCodec(func() *testProtoMsg { return &testProtoMsg{} })
	if _, err := pc.Marshal(&testProtoMsg{Text: "a", Num: 1}); err != nil {
		t.Fatalf("NewProtoCodec Marshal err = %v", err)
	}
	if _, err := bc.Marshal(&testProtoMsg{Text: "b", Num: 2}); err != nil {
		t.Fatalf("NewBinaryCodec Marshal err = %v", err)
	}
	if _, err := DecodeFrame([]byte{1, 2, 3}, 100); err == nil {
		t.Fatalf("expected error on truncated DecodeFrame")
	}
	if _, err := DecodeFrame(make([]byte, FrameHeaderSize+1), 100); err == nil {
		t.Fatalf("expected error on length mismatch DecodeFrame")
	}
	if _, err := DecodeOpenPayload([]byte{0}); err == nil {
		t.Fatalf("expected error on truncated DecodeOpenPayload")
	}
	if _, err := DecodeTrailersPayload([]byte{0, 1}); err == nil {
		t.Fatalf("expected error on truncated DecodeTrailersPayload")
	}

	// Registration panics
	badSrv := NewServer()
	for _, badMethod := range []string{"", "noLeadingSlash"} {
		func(m string) {
			defer func() {
				if recover() == nil {
					t.Errorf("expected panic for invalid method %q", m)
				}
			}()
			RegisterUnary(badSrv, m, StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) { return s, nil })
		}(badMethod)
	}
	RegisterUnary(badSrv, "/dup.Svc/Call", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) { return s, nil })
	func() {
		defer func() {
			if recover() == nil {
				t.Errorf("expected panic on duplicate method registration")
			}
		}()
		RegisterUnary(badSrv, "/dup.Svc/Call", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) { return s, nil })
	}()

	// Large payloads (64-bit WebSocket length >= 65536 bytes) + message size caps
	srv := NewServer(WithServerMaxMessageBytes(128 << 10))
	RegisterUnary(srv, "/test.Large/Echo", RawBytesCodec{}, RawBytesCodec{}, func(_ context.Context, b []byte) ([]byte, error) {
		return b, nil
	})
	RegisterClientStream(srv, "/test.Large/Drop", StringCodec{}, StringCodec{}, func(ctx context.Context, r *ClientStreamReader[string]) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Dial with already-canceled context
	cCtx, cCancel := context.WithCancel(ctx)
	cCancel()
	if _, err := Dial(cCtx, wsURL); err == nil {
		t.Fatalf("expected error dialing with canceled context")
	}

	client, err := Dial(ctx, wsURL, WithMaxMessageBytes(128<<10))
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	// >64KiB payload exercises 64-bit RFC 6455 extended length header (127)
	big := bytes.Repeat([]byte{0x5a}, 70*1024)
	gotBig, err := Unary(ctx, client, "/test.Large/Echo", big, RawBytesCodec{}, RawBytesCodec{})
	if err != nil || !bytes.Equal(gotBig, big) {
		t.Fatalf("large Unary len=%d err=%v", len(gotBig), err)
	}

	// Medium payload (126..65535 bytes) exercises 16-bit RFC 6455 length header (126)
	med := bytes.Repeat([]byte{0x3c}, 1024)
	gotMed, err := Unary(ctx, client, "/test.Large/Echo", med, RawBytesCodec{}, RawBytesCodec{})
	if err != nil || !bytes.Equal(gotMed, med) {
		t.Fatalf("medium Unary len=%d err=%v", len(gotMed), err)
	}

	// ClientStream.Close() cancels gracefully
	cs, err := OpenClientStream(ctx, client, "/test.Large/Drop", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenClientStream err = %v", err)
	}
	_ = cs.Send("hello")
	_ = cs.Close()

	// Exceeding maxMessageBytes fails cleanly
	smallClient, err := Dial(ctx, wsURL, WithMaxMessageBytes(32))
	if err != nil {
		t.Fatalf("Dial smallClient err = %v", err)
	}
	defer func() { _ = smallClient.Close() }()
	if _, err := Unary(ctx, smallClient, "/test.Large/Echo", bytes.Repeat([]byte{'x'}, 128), RawBytesCodec{}, RawBytesCodec{}); err == nil {
		t.Fatalf("expected error when exceeding WithMaxMessageBytes")
	}
}

func TestClientCloseMidFlightReconnectExhaustedAndProxyStreaming(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	// 1. Metadata & Status nil/empty edge paths + codec nil errors
	var emptyMD Metadata
	if got := emptyMD.Get("a"); got != nil {
		t.Fatalf("emptyMD.Get = %v, want nil", got)
	}
	emptyMD.Set("a", "b")
	emptyMD.Append("a", "b")
	if MD(nil) != nil || Pairs() != nil || emptyMD.Clone() != nil {
		t.Fatalf("expected nil on empty metadata helpers")
	}
	if got := NewStatus(NotFound, "").Error(); got != "rpc error: code = NotFound" {
		t.Fatalf("empty Status.Error() = %q", got)
	}
	if _, err := RXCodec[string](nil).Marshal("a"); err == nil {
		t.Fatalf("expected error on nil RXCodec.Marshal")
	}
	if _, err := RXCodec[string](nil).Unmarshal([]byte("a")); err == nil {
		t.Fatalf("expected error on nil RXCodec.Unmarshal")
	}
	if _, err := RXTypedCodec[string](nil).Marshal("a"); err == nil {
		t.Fatalf("expected error on nil RXTypedCodec.Marshal")
	}
	if _, err := RXTypedCodec[string](nil).Unmarshal([]byte("a")); err == nil {
		t.Fatalf("expected error on nil RXTypedCodec.Unmarshal")
	}
	if got := FrameType(99).String(); got != "FrameType(99)" {
		t.Fatalf("FrameType(99).String() = %q", got)
	}

	// 2. Client.Close mid-flight fails active stream & idempotent Close()
	srv := NewServer()
	started := make(chan struct{})
	RegisterUnary(srv, "/test.Mid/Block", StringCodec{}, StringCodec{}, func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	RegisterClientStream(srv, "/test.Mid/ClientErr", StringCodec{}, StringCodec{}, func(_ context.Context, r *ClientStreamReader[string]) (string, error) {
		for {
			if _, err := r.Recv(); errors.Is(err, io.EOF) {
				break
			}
		}
		return "", NewStatus(FailedPrecondition, "bad state")
	})
	RegisterServerStream(srv, "/test.Mid/ServerErr", StringCodec{}, StringCodec{}, func(_ context.Context, _ string, _ *ServerStreamWriter[string]) error {
		return NewStatus(OutOfRange, "oor")
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c1, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial c1 err = %v", err)
	}
	// ClientStream error + ServerStream error
	csErr, err := OpenClientStream(ctx, c1, "/test.Mid/ClientErr", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenClientStream err = %v", err)
	}
	_ = csErr.Send("one")
	if _, err := csErr.CloseAndRecv(); err == nil {
		t.Fatalf("expected FailedPrecondition from CloseAndRecv")
	}
	ssErr, err := OpenServerStream(ctx, c1, "/test.Mid/ServerErr", "go", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenServerStream err = %v", err)
	}
	if _, err := ssErr.Recv(); err == nil {
		t.Fatalf("expected OutOfRange from ServerStream.Recv")
	}
	_ = ssErr.Close()

	// Mid-flight Close()
	errCh := make(chan error, 1)
	go func() {
		_, err := Unary(ctx, c1, "/test.Mid/Block", "go", StringCodec{}, StringCodec{})
		errCh <- err
	}()
	<-started
	_ = c1.Close()
	_ = c1.Close() // idempotent
	if err := <-errCh; err == nil {
		t.Fatalf("expected error after Client.Close mid-flight")
	}
	// Calls after Close fail cleanly
	if _, err := Unary(ctx, c1, "/test.Mid/Block", "go", StringCodec{}, StringCodec{}); err == nil {
		t.Fatalf("expected error calling Unary on closed Client")
	}
	if _, err := Unary(ctx, c1, "badMethod", "go", StringCodec{}, StringCodec{}); err == nil {
		t.Fatalf("expected error calling Unary with invalid method")
	}
	if _, err := Unary[string, string](ctx, c1, "/a/b", "go", nil, StringCodec{}); err == nil {
		t.Fatalf("expected error with nil codec")
	}
	if _, err := OpenServerStream[string, string](ctx, c1, "/a/b", "go", nil, StringCodec{}); err == nil {
		t.Fatalf("expected error OpenServerStream nil codec")
	}
	if _, err := OpenClientStream[string, string](ctx, c1, "/a/b", nil, StringCodec{}); err == nil {
		t.Fatalf("expected error OpenClientStream nil codec")
	}
	if _, err := OpenBidiStream[string, string](ctx, c1, "/a/b", nil, StringCodec{}); err == nil {
		t.Fatalf("expected error OpenBidiStream nil codec")
	}

	// 3. Reconnect exhaustion (maxRetries reached -> markClosedOnDrop)
	var dropCount atomic.Int32
	dropMux := http.NewServeMux()
	dropMux.HandleFunc("/_fw/grpc-ws", func(w http.ResponseWriter, r *http.Request) {
		if dropCount.Add(1) == 1 {
			ws, err := acceptWebSocket(w, r, nil, false, DefaultMaxMessageBytes)
			if err == nil {
				_ = ws.Close()
			}
			return
		}
		http.Error(w, "down", http.StatusServiceUnavailable)
	})
	dropTS := httptest.NewServer(dropMux)
	defer dropTS.Close()
	dropURL := "ws" + strings.TrimPrefix(dropTS.URL, "http") + "/_fw/grpc-ws"

	cDrop, err := Dial(ctx, dropURL, WithReconnect(5*time.Millisecond, 10*time.Millisecond, 2))
	if err != nil {
		t.Fatalf("Dial dropTS err = %v", err)
	}
	pollUntil(2*time.Second, 10*time.Millisecond, cDrop.isClosed)
	if !cDrop.isClosed() {
		t.Fatalf("expected reconnect exhaustion to mark client closed")
	}
	_ = cDrop.Close()

	// 4. Proxy Client-Stream + HTTP 503 non-gRPC upstream + invalid upgrade checks
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	h2Srv := &http.Server{
		Protocols: &protos,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/pkg.Up/Unavailable" {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Add("Trailer", "Grpc-Status")
			body, _ := io.ReadAll(r.Body)
			var parts []string
			for len(body) > 0 {
				msg, _, consumed, err := DecodeLPM(body, DefaultMaxMessageBytes)
				if err != nil {
					break
				}
				parts = append(parts, string(msg))
				body = body[consumed:]
			}
			out, _ := EncodeLPM([]byte(strings.Join(parts, "+")+":"+r.Header.Get("Grpc-Timeout")), false)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
			w.Header().Set("Grpc-Status", "0")
		}),
	}
	go func() { _ = h2Srv.Serve(ln) }()
	defer func() { _ = h2Srv.Close() }()

	proxy := NewUpstreamProxy("http://"+ln.Addr().String(), nil, WithServerMaxMessageBytes(64<<10))
	pMux := http.NewServeMux()
	pMux.Handle("/_fw/grpc-ws", proxy)
	pTS := httptest.NewServer(pMux)
	defer pTS.Close()

	pc, err := Dial(ctx, "ws"+strings.TrimPrefix(pTS.URL, "http")+"/_fw/grpc-ws")
	if err != nil {
		t.Fatalf("Dial proxy err = %v", err)
	}
	defer func() { _ = pc.Close() }()

	// ClientStream over HTTP/2 proxy with deadline -> Grpc-Timeout header
	dlCtx, dlCancel := context.WithTimeout(ctx, 3*time.Second)
	defer dlCancel()
	pcs, err := OpenClientStream(dlCtx, pc, "/pkg.Up/Join", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("proxy OpenClientStream err = %v", err)
	}
	_ = pcs.Send("x")
	_ = pcs.Send("y")
	joined, err := pcs.CloseAndRecv()
	if err != nil || !strings.HasPrefix(joined, "x+y:") || !strings.HasSuffix(joined, "m") {
		t.Fatalf("proxy CloseAndRecv = (%q, %v)", joined, err)
	}

	// Non-gRPC 503 maps to Unavailable
	_, err = Unary(ctx, pc, "/pkg.Up/Unavailable", "q", StringCodec{}, StringCodec{})
	var st *Status
	if !errors.As(err, &st) || st.Code != Unavailable {
		t.Fatalf("proxy 503 status = (%+v, %v), want Unavailable", st, err)
	}

	// Tunnel FramePing -> FramePong on proxy
	if err := pc.sendFrame(Frame{StreamID: 0, Type: FramePing, Payload: []byte("ping")}); err != nil {
		t.Fatalf("proxy sendFrame ping err = %v", err)
	}

	// Invalid method sent to proxy returns InvalidArgument
	_, err = Unary(ctx, pc, "noSlash", "q", StringCodec{}, StringCodec{})
	if err == nil {
		t.Fatalf("expected error on invalid method")
	}

	// Proxy WithAllowedOrigins rejects evil origin with 403
	strictProxy := NewUpstreamProxy("http://"+ln.Addr().String(), nil, WithAllowedOrigins("https://good.example.com"))
	spMux := http.NewServeMux()
	spMux.Handle("/_fw/grpc-ws", strictProxy)
	spTS := httptest.NewServer(spMux)
	defer spTS.Close()
	if _, err := Dial(ctx, "ws"+strings.TrimPrefix(spTS.URL, "http")+"/_fw/grpc-ws", WithOrigin("https://evil.example.com")); err == nil {
		t.Fatalf("expected 403 from strict proxy")
	}
}

func TestWSFrameConnProtocolChecksAndClientReset(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	writeAndDrain := func(peer net.Conn, data []byte) chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if len(data) > 0 {
				_, _ = peer.Write(data)
			}
			_, _ = io.Copy(io.Discard, peer)
		}()
		return done
	}

	// 1. net.Pipe tests for RFC 6455 error branches & server->client FrameReset
	cConn, sConn := net.Pipe()
	clientFC := newWSFrameConn(cConn, nil, true, 1024)
	d1 := writeAndDrain(sConn, []byte{0x82, 0x81, 0, 0, 0, 0, 'x'})
	if _, err := clientFC.Recv(); err == nil {
		t.Fatalf("expected error when client receives masked frame")
	}
	_ = clientFC.Close()
	_ = sConn.Close()
	<-d1

	// Unmasked client frame -> server must reject
	cConn2, sConn2 := net.Pipe()
	serverFC2 := newWSFrameConn(sConn2, nil, false, 1024)
	d2 := writeAndDrain(cConn2, []byte{0x82, 0x01, 'x'})
	if _, err := serverFC2.Recv(); err == nil {
		t.Fatalf("expected error when server receives unmasked frame")
	}
	_ = serverFC2.Close()
	_ = cConn2.Close()
	<-d2

	// Reserved bits set -> rejected
	cConn3, sConn3 := net.Pipe()
	clientFC3 := newWSFrameConn(cConn3, nil, true, 1024)
	d3 := writeAndDrain(sConn3, []byte{0xc2, 0x00})
	if _, err := clientFC3.Recv(); err == nil {
		t.Fatalf("expected error on RSV1 bit set")
	}
	_ = clientFC3.Close()
	_ = sConn3.Close()
	<-d3

	// Fragmented control frame -> rejected
	cConn4, sConn4 := net.Pipe()
	clientFC4 := newWSFrameConn(cConn4, nil, true, 1024)
	d4 := writeAndDrain(sConn4, []byte{wsOpcodePing, 0x00})
	if _, err := clientFC4.Recv(); err == nil {
		t.Fatalf("expected error on fragmented control frame")
	}
	_ = clientFC4.Close()
	_ = sConn4.Close()
	<-d4

	// 2. Server sending FrameReset directly to client finishes stream with status
	rawTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := acceptWebSocket(w, r, nil, false, DefaultMaxMessageBytes)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()
		raw, err := ws.Recv()
		if err != nil {
			return
		}
		f, err := DecodeFrame(raw, DefaultMaxMessageBytes)
		if err != nil {
			return
		}
		resetFrame, _ := EncodeFrame(Frame{
			StreamID: f.StreamID,
			Type:     FrameReset,
			Payload:  EncodeResetPayload(Aborted),
		})
		_ = ws.Send(resetFrame)
		// Wait until client closes.
		_, _ = ws.Recv()
	}))
	defer rawTS.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, "ws"+strings.TrimPrefix(rawTS.URL, "http"))
	if err != nil {
		t.Fatalf("Dial rawTS err = %v", err)
	}
	defer func() { _ = c.Close() }()

	_, err = Unary(ctx, c, "/test.Reset/Server", "x", StringCodec{}, StringCodec{})
	var st *Status
	if !errors.As(err, &st) || st.Code != Aborted {
		t.Fatalf("Unary after server FrameReset = (%+v, %v), want Aborted", st, err)
	}
}

func TestAdditionalTransportAndFragmentationBranches(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	writeAndDrain := func(peer net.Conn, data []byte) chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if len(data) > 0 {
				_, _ = peer.Write(data)
			}
			_, _ = io.Copy(io.Discard, peer)
		}()
		return done
	}

	// Unexpected continuation frame & unsupported opcode & pong ignored before valid binary frame
	cConn, sConn := net.Pipe()
	fc := newWSFrameConn(cConn, nil, true, 1024)
	d1 := writeAndDrain(sConn, []byte{0x80 | wsOpcodeCont, 0x00})
	if _, err := fc.Recv(); err == nil {
		t.Fatalf("expected error on unexpected continuation frame")
	}
	_ = fc.Close()
	_ = sConn.Close()
	<-d1

	cConn2, sConn2 := net.Pipe()
	fc2 := newWSFrameConn(cConn2, nil, true, 1024)
	d2 := writeAndDrain(sConn2, []byte{0x80 | wsOpcodePong, 0x00, 0x80 | wsOpcodeBinary, 0x02, 'o', 'k'})
	got, err := fc2.Recv()
	if err != nil || string(got) != "ok" {
		t.Fatalf("Recv after Pong = (%q, %v), want ok", got, err)
	}
	_ = fc2.Close()
	_ = sConn2.Close()
	<-d2

	cConn3, sConn3 := net.Pipe()
	fc3 := newWSFrameConn(cConn3, nil, true, 1024)
	d3 := writeAndDrain(sConn3, []byte{0x80 | 0x0f, 0x00})
	if _, err := fc3.Recv(); err == nil {
		t.Fatalf("expected error on unsupported control opcode")
	}
	_ = fc3.Close()
	_ = sConn3.Close()
	<-d3

	// wss:// TLS dial exercises TLS client branch (rejects self-signed httptest cert cleanly)
	tlsSrv := httptest.NewTLSServer(NewServer())
	defer tlsSrv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Dial(ctx, "wss"+strings.TrimPrefix(tlsSrv.URL, "https")); err == nil {
		t.Fatalf("expected TLS verification error against self-signed httptest cert")
	}

	// OpenBidiStream / OpenServerStream / Unary failure on invalid URL
	if _, err := Dial(ctx, "http://127.0.0.1:1/ws"); err == nil {
		t.Fatalf("expected error for http:// scheme")
	}

	// EncodeLPM / DecodeLPM error branches & gzip corrupt input
	if _, err := gzipDecompress([]byte("not-gzip"), 1024); err == nil {
		t.Fatalf("expected error on corrupt gzip data")
	}
	if _, err := DecodeFrame(append(make([]byte, FrameHeaderSize), 1, 2), 1); err == nil {
		t.Fatalf("expected RPCTooLarge on DecodeFrame exceeding maxPayload")
	}

	// Server duplicate streamID & invalid OpenPayload
	srv := NewServer()
	RegisterUnary(srv, "/test.Hold/Wait", StringCodec{}, StringCodec{}, func(ctx context.Context, s string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	_, wsURL := startTestServer(t, srv)
	rawConn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS err = %v", err)
	}
	defer func() { _ = rawConn.Close() }()

	// Invalid OpenPayload -> FrameTrailers InvalidArgument
	badOpen, _ := EncodeFrame(Frame{StreamID: 7, Type: FrameOpen, Payload: []byte{0xff}})
	_ = rawConn.Send(badOpen)
	respBytes, err := rawConn.Recv()
	if err != nil {
		t.Fatalf("rawConn.Recv err = %v", err)
	}
	tf, err := DecodeFrame(respBytes, DefaultMaxMessageBytes)
	if err != nil || tf.Type != FrameTrailers {
		t.Fatalf("expected FrameTrailers for bad open, got (%+v, %v)", tf, err)
	}

	// Duplicate StreamID -> FrameReset
	opBytes, _ := EncodeOpenPayload(OpenPayload{Method: "/test.Hold/Wait"})
	openF, _ := EncodeFrame(Frame{StreamID: 9, Type: FrameOpen, Payload: opBytes})
	_ = rawConn.Send(openF)
	_ = rawConn.Send(openF)
	dupResp, err := rawConn.Recv()
	if err != nil {
		t.Fatalf("rawConn.Recv dup err = %v", err)
	}
	rf, err := DecodeFrame(dupResp, DefaultMaxMessageBytes)
	if err != nil || rf.Type != FrameReset {
		t.Fatalf("expected FrameReset for duplicate StreamID, got (%+v, %v)", rf, err)
	}

	// Fragmented frame followed by unexpected new opBinary & exceeding maxFrameBytes
	cFrag, sFrag := net.Pipe()
	fcFrag := newWSFrameConn(cFrag, nil, true, 16)
	dFrag1 := writeAndDrain(sFrag, []byte{wsOpcodeBinary, 0x02, 'a', 'b', 0x80 | wsOpcodeBinary, 0x01, 'c'})
	if _, err := fcFrag.Recv(); err == nil {
		t.Fatalf("expected error on data frame during open fragment")
	}
	_ = fcFrag.Close()
	_ = sFrag.Close()
	<-dFrag1

	cFrag2, sFrag2 := net.Pipe()
	fcFrag2 := newWSFrameConn(cFrag2, nil, true, 4)
	dFrag2 := writeAndDrain(sFrag2, []byte{wsOpcodeBinary, 0x03, 'a', 'b', 'c', 0x80 | wsOpcodeCont, 0x03, 'd', 'e', 'f'})
	if _, err := fcFrag2.Recv(); err == nil {
		t.Fatalf("expected error on fragmented message exceeding maxFrameBytes")
	}
	_ = fcFrag2.Close()
	_ = sFrag2.Close()
	<-dFrag2

	// Long close reason truncation + waitConn during reconnect
	cLong, sLong := net.Pipe()
	fcLong := newWSFrameConn(cLong, nil, true, 64)
	dLong := writeAndDrain(sLong, nil)
	_ = fcLong.writeCloseFrame(1000, strings.Repeat("r", 200))
	_ = fcLong.Close()
	_ = sLong.Close()
	<-dLong
}

func TestSecurityFullMethodValidation(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	badMethods := []string{
		"",
		"noSlash",
		"/",
		"/svc",
		"/svc/",
		"//method",
		"/svc/m/extra",
		"/../../admin?x=1",
		"/pkg.Svc/..",
		"/pkg.Svc/M?x=1",
		"/pkg.Svc/M#frag",
		`/pkg.Svc/M\x`,
		"/pkg.Svc/M%20",
		"/pkg.Svc/M ",
	}

	srv := NewServer()
	RegisterUnary(srv, "/pkg.Svc/Ok", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return s, nil
	})
	_, wsURL := startTestServer(t, srv)

	var upstreamHits atomic.Int32
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	h2Srv := &http.Server{
		Protocols: &protos,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamHits.Add(1)
			http.Error(w, "should not be reached", http.StatusInternalServerError)
		}),
	}
	go func() { _ = h2Srv.Serve(ln) }()
	defer func() { _ = h2Srv.Close() }()

	proxy := NewUpstreamProxy("http://"+ln.Addr().String(), nil)
	pMux := http.NewServeMux()
	pMux.Handle("/_fw/grpc-ws", proxy)
	pTS := httptest.NewServer(pMux)
	defer pTS.Close()
	proxyWSURL := "ws" + strings.TrimPrefix(pTS.URL, "http") + "/_fw/grpc-ws"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, tc := range []struct {
		name string
		url  string
	}{
		{name: "server", url: wsURL},
		{name: "proxy", url: proxyWSURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawConn, err := dialWS(ctx, tc.url, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
			if err != nil {
				t.Fatalf("dialWS err = %v", err)
			}
			defer func() { _ = rawConn.Close() }()

			for i, method := range badMethods {
				opBytes, err := EncodeOpenPayload(OpenPayload{Method: method})
				if err != nil {
					t.Fatalf("EncodeOpenPayload(%q) err = %v", method, err)
				}
				fBytes, _ := EncodeFrame(Frame{StreamID: uint32(i + 1), Type: FrameOpen, Payload: opBytes})
				if err := rawConn.Send(fBytes); err != nil {
					t.Fatalf("Send err = %v", err)
				}
				respBytes, err := rawConn.Recv()
				if err != nil {
					t.Fatalf("Recv err for %q = %v", method, err)
				}
				rf, err := DecodeFrame(respBytes, DefaultMaxMessageBytes)
				if err != nil || rf.Type != FrameTrailers {
					t.Fatalf("method %q: expected FrameTrailers, got (%+v, %v)", method, rf, err)
				}
				tp, err := DecodeTrailersPayload(rf.Payload)
				if err != nil || tp.Code != InvalidArgument {
					t.Fatalf("method %q: expected InvalidArgument, got (%+v, %v)", method, tp, err)
				}
			}
		})
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("expected 0 upstream hits for invalid methods, got %d", upstreamHits.Load())
	}
}

func TestMaxConcurrentStreamsCap(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer(WithMaxConcurrentStreams(2))
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	RegisterUnary(srv, "/test.Cap/Hold", StringCodec{}, StringCodec{}, func(ctx context.Context, s string) (string, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return s, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS err = %v", err)
	}
	defer func() { _ = rawConn.Close() }()

	sendOpen := func(id uint32) {
		op, _ := EncodeOpenPayload(OpenPayload{Method: "/test.Cap/Hold"})
		f, _ := EncodeFrame(Frame{StreamID: id, Type: FrameOpen, Payload: op})
		if err := rawConn.Send(f); err != nil {
			t.Fatalf("Send open %d err = %v", id, err)
		}
		lpm, _ := EncodeLPM([]byte("hi"), false)
		df, _ := EncodeFrame(Frame{StreamID: id, Type: FrameData, Payload: lpm})
		_ = rawConn.Send(df)
		hf, _ := EncodeFrame(Frame{StreamID: id, Type: FrameHalfClose})
		_ = rawConn.Send(hf)
	}

	sendOpen(1)
	sendOpen(2)
	<-entered
	<-entered

	// 3rd stream exceeds MaxConcurrentStreams(2) -> FrameTrailers(ResourceExhausted)
	op3, _ := EncodeOpenPayload(OpenPayload{Method: "/test.Cap/Hold"})
	f3, _ := EncodeFrame(Frame{StreamID: 3, Type: FrameOpen, Payload: op3})
	if err := rawConn.Send(f3); err != nil {
		t.Fatalf("Send open 3 err = %v", err)
	}
	respBytes, err := rawConn.Recv()
	if err != nil {
		t.Fatalf("Recv 3 err = %v", err)
	}
	rf, err := DecodeFrame(respBytes, DefaultMaxMessageBytes)
	if err != nil || rf.StreamID != 3 || rf.Type != FrameTrailers {
		t.Fatalf("expected FrameTrailers on stream 3, got (%+v, %v)", rf, err)
	}
	tp, err := DecodeTrailersPayload(rf.Payload)
	if err != nil || tp.Code != ResourceExhausted {
		t.Fatalf("expected ResourceExhausted on stream 3, got (%+v, %v)", tp, err)
	}

	close(release)
}

func TestMaxStreamQueueBytesOverflow(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	// 1. Server queue overflow
	srv := NewServer(WithMaxStreamQueueBytes(64))
	blockRead := make(chan struct{})
	RegisterClientStream(srv, "/test.Queue/Ingest", RawBytesCodec{}, StringCodec{}, func(ctx context.Context, r *ClientStreamReader[[]byte]) (string, error) {
		select {
		case <-blockRead:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "done", nil
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS err = %v", err)
	}
	defer func() { _ = rawConn.Close() }()

	op, _ := EncodeOpenPayload(OpenPayload{Method: "/test.Queue/Ingest"})
	of, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameOpen, Payload: op})
	_ = rawConn.Send(of)
	chunk, _ := EncodeLPM(bytes.Repeat([]byte("A"), 70), false)
	df, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameData, Payload: chunk})
	_ = rawConn.Send(df) // 75 bytes > 64 bytes cap (deterministic regardless of reader scheduling)

	respBytes, err := rawConn.Recv()
	if err != nil {
		t.Fatalf("Recv err = %v", err)
	}
	rf, err := DecodeFrame(respBytes, DefaultMaxMessageBytes)
	if err != nil || rf.Type != FrameTrailers {
		t.Fatalf("expected FrameTrailers, got (%+v, %v)", rf, err)
	}
	tp, err := DecodeTrailersPayload(rf.Payload)
	if err != nil || tp.Code != ResourceExhausted {
		t.Fatalf("expected ResourceExhausted on server queue overflow, got (%+v, %v)", tp, err)
	}
	close(blockRead)

	// 2. UpstreamProxy queue overflow
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	h2Srv := &http.Server{
		Protocols: &protos,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}),
	}
	go func() { _ = h2Srv.Serve(ln) }()
	defer func() { _ = h2Srv.Close() }()

	proxy := NewUpstreamProxy("http://"+ln.Addr().String(), nil, WithMaxStreamQueueBytes(64))
	pMux := http.NewServeMux()
	pMux.Handle("/_fw/grpc-ws", proxy)
	pTS := httptest.NewServer(pMux)
	defer pTS.Close()

	pConn, err := dialWS(ctx, "ws"+strings.TrimPrefix(pTS.URL, "http")+"/_fw/grpc-ws", dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS proxy err = %v", err)
	}
	defer func() { _ = pConn.Close() }()

	_ = pConn.Send(of)
	_ = pConn.Send(df)
	_ = pConn.Send(df)

	pResp, err := pConn.Recv()
	if err != nil {
		t.Fatalf("pConn.Recv err = %v", err)
	}
	prf, err := DecodeFrame(pResp, DefaultMaxMessageBytes)
	if err != nil || prf.Type != FrameTrailers {
		t.Fatalf("proxy expected FrameTrailers, got (%+v, %v)", prf, err)
	}
	ptp, err := DecodeTrailersPayload(prf.Payload)
	if err != nil || ptp.Code != ResourceExhausted {
		t.Fatalf("proxy expected ResourceExhausted on queue overflow, got (%+v, %v)", ptp, err)
	}
}

func TestRejectExtraFrameDataOnUnaryAndServerStream(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterUnary(srv, "/test.Extra/Unary", StringCodec{}, StringCodec{}, func(ctx context.Context, s string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	RegisterServerStream(srv, "/test.Extra/Stream", StringCodec{}, StringCodec{}, func(ctx context.Context, s string, _ *ServerStreamWriter[string]) error {
		<-ctx.Done()
		return ctx.Err()
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS err = %v", err)
	}
	defer func() { _ = rawConn.Close() }()

	for idx, method := range []string{"/test.Extra/Unary", "/test.Extra/Stream"} {
		sid := uint32(idx + 1)
		op, _ := EncodeOpenPayload(OpenPayload{Method: method})
		of, _ := EncodeFrame(Frame{StreamID: sid, Type: FrameOpen, Payload: op})
		lpm, _ := EncodeLPM([]byte("one"), false)
		df, _ := EncodeFrame(Frame{StreamID: sid, Type: FrameData, Payload: lpm})
		_ = rawConn.Send(of)
		_ = rawConn.Send(df)
		_ = rawConn.Send(df) // illegal 2nd FrameData

		respBytes, err := rawConn.Recv()
		if err != nil {
			t.Fatalf("%s Recv err = %v", method, err)
		}
		rf, err := DecodeFrame(respBytes, DefaultMaxMessageBytes)
		if err != nil || rf.Type != FrameTrailers {
			t.Fatalf("%s expected FrameTrailers, got (%+v, %v)", method, rf, err)
		}
		tp, err := DecodeTrailersPayload(rf.Payload)
		if err != nil || tp.Code != InvalidArgument {
			t.Fatalf("%s expected InvalidArgument on extra FrameData, got (%+v, %v)", method, tp, err)
		}
	}
}

func TestSanitizedInternalErrorsAndPanic(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	var loggedMu sync.Mutex
	var logged []string
	logFn := func(method string, err error) {
		loggedMu.Lock()
		logged = append(logged, method+":"+err.Error())
		loggedMu.Unlock()
	}

	srv := NewServer(WithErrorLogger(logFn))
	RegisterUnary(srv, "/test.Err/Leak", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		switch s {
		case "panic":
			panic("secret-panic-token")
		case "raw":
			return "", errors.New("postgres://admin:supersecret@10.1.2.3/prod")
		default:
			return "", NewStatus(PermissionDenied, "explicit denied")
		}
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	_, err = Unary(ctx, client, "/test.Err/Leak", "panic", StringCodec{}, StringCodec{})
	var st *Status
	if !errors.As(err, &st) || st.Code != Internal || st.Message != "internal server error" {
		t.Fatalf("panic status = (%+v, %v), want (Internal, internal server error)", st, err)
	}
	if strings.Contains(st.Error(), "secret-panic-token") || strings.Contains(st.Error(), "panic recovered") {
		t.Fatalf("panic leaked raw text: %q", st.Error())
	}

	_, err = Unary(ctx, client, "/test.Err/Leak", "raw", StringCodec{}, StringCodec{})
	if !errors.As(err, &st) || st.Code != Internal || st.Message != "internal server error" {
		t.Fatalf("raw error status = (%+v, %v), want (Internal, internal server error)", st, err)
	}
	if strings.Contains(st.Error(), "supersecret") || strings.Contains(st.Error(), "postgres") {
		t.Fatalf("internal error leaked raw text: %q", st.Error())
	}

	_, err = Unary(ctx, client, "/test.Err/Leak", "status", StringCodec{}, StringCodec{})
	if !errors.As(err, &st) || st.Code != PermissionDenied || st.Message != "explicit denied" {
		t.Fatalf("explicit *Status = (%+v, %v), want PermissionDenied explicit denied", st, err)
	}

	// Proxy unreachable upstream must return sanitized "upstream unavailable"
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()

	proxy := NewUpstreamProxy("http://"+deadAddr, nil, WithErrorLogger(logFn))
	pMux := http.NewServeMux()
	pMux.Handle("/_fw/grpc-ws", proxy)
	pTS := httptest.NewServer(pMux)
	defer pTS.Close()

	pc, err := Dial(ctx, "ws"+strings.TrimPrefix(pTS.URL, "http")+"/_fw/grpc-ws")
	if err != nil {
		t.Fatalf("Dial proxy err = %v", err)
	}
	defer func() { _ = pc.Close() }()

	_, err = Unary(ctx, pc, "/test.Up/Down", "ping", StringCodec{}, StringCodec{})
	if !errors.As(err, &st) || st.Code != Unavailable || st.Message != "upstream unavailable" {
		t.Fatalf("proxy unavailable status = (%+v, %v), want (Unavailable, upstream unavailable)", st, err)
	}
	if strings.Contains(st.Error(), deadAddr) {
		t.Fatalf("proxy leaked internal upstream address %s in %q", deadAddr, st.Error())
	}

	loggedMu.Lock()
	gotLogs := strings.Join(logged, "\n")
	loggedMu.Unlock()
	if !strings.Contains(gotLogs, "secret-panic-token") || !strings.Contains(gotLogs, "supersecret") {
		t.Fatalf("expected errorLogger to capture internal errors, got: %s", gotLogs)
	}
}

func TestDeadlineMsOverflowClamped(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterUnary(srv, "/test.DL/Check", StringCodec{}, StringCodec{}, func(ctx context.Context, _ string) (string, error) {
		dl, ok := ctx.Deadline()
		if !ok {
			return "", NewStatus(InvalidArgument, "missing deadline")
		}
		if time.Until(dl) <= 0 {
			return "", NewStatus(DeadlineExceeded, "deadline wrapped negative")
		}
		return "ok", nil
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS err = %v", err)
	}
	defer func() { _ = rawConn.Close() }()

	op, _ := EncodeOpenPayload(OpenPayload{Method: "/test.DL/Check", DeadlineMs: math.MaxInt64})
	of, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameOpen, Payload: op})
	lpm, _ := EncodeLPM([]byte("q"), false)
	df, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameData, Payload: lpm})
	hf, _ := EncodeFrame(Frame{StreamID: 1, Type: FrameHalfClose})
	_ = rawConn.Send(of)
	_ = rawConn.Send(df)
	_ = rawConn.Send(hf)

	resp1, err := rawConn.Recv()
	if err != nil {
		t.Fatalf("Recv data err = %v", err)
	}
	f1, err := DecodeFrame(resp1, DefaultMaxMessageBytes)
	if err != nil || f1.Type != FrameData {
		t.Fatalf("expected FrameData, got (%+v, %v)", f1, err)
	}
	msg, _, _, err := DecodeLPM(f1.Payload, DefaultMaxMessageBytes)
	if err != nil || string(msg) != "ok" {
		t.Fatalf("decoded = (%q, %v), want ok", msg, err)
	}
}

func TestClientStreamIDWrapAroundSkipsZeroAndCollisions(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterUnary(srv, "/test.Wrap/Ping", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return s, nil
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	// Pre-populate stream ID 2 so wrap-around from MaxUint32 skips 0, picks 1, then skips 2 and picks 3.
	client.mu.Lock()
	client.streams[2] = &clientStream{id: 2, client: client, ctx: ctx, notifyCh: make(chan struct{}, 1)}
	client.mu.Unlock()
	client.nextStreamID.Store(math.MaxUint32)

	cs1, err := client.openStream(ctx, "/test.Wrap/Ping")
	if err != nil {
		t.Fatalf("openStream 1 err = %v", err)
	}
	if cs1.id != 1 {
		t.Fatalf("cs1.id = %d, want 1 (skipped 0)", cs1.id)
	}
	_ = cs1.closeLocal()

	cs2, err := client.openStream(ctx, "/test.Wrap/Ping")
	if err != nil {
		t.Fatalf("openStream 2 err = %v", err)
	}
	if cs2.id != 3 {
		t.Fatalf("cs2.id = %d, want 3 (skipped collision on 2)", cs2.id)
	}
	_ = cs2.closeLocal()

	client.removeStream(2)
}

func TestOriginSchemeTLSAndDefaultPortNormalization(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	cases := []struct {
		name      string
		origin    string
		reqHost   string
		isTLS     bool
		allowed   []string
		reqOrigin bool
		want      bool
	}{
		{name: "http_default_port_origin", origin: "http://example.com:80", reqHost: "example.com", isTLS: false, want: true},
		{name: "http_default_port_host", origin: "http://example.com", reqHost: "example.com:80", isTLS: false, want: true},
		{name: "https_default_port_origin", origin: "https://example.com:443", reqHost: "example.com", isTLS: true, want: true},
		{name: "https_ipv6_default_port", origin: "https://[::1]:443", reqHost: "[::1]", isTLS: true, want: true},
		{name: "scheme_mismatch_https_on_plain_http", origin: "https://example.com", reqHost: "example.com", isTLS: false, want: false},
		{name: "scheme_mismatch_http_on_tls", origin: "http://example.com", reqHost: "example.com", isTLS: true, want: false},
		{name: "non_default_port_mismatch", origin: "http://example.com:8080", reqHost: "example.com", isTLS: false, want: false},
		{name: "explicit_allowed_port_norm", origin: "https://trusted.example.com:443", reqHost: "internal:8080", isTLS: false, allowed: []string{"https://trusted.example.com"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isOriginAllowed(tc.origin, tc.reqHost, tc.isTLS, tc.allowed, tc.reqOrigin); got != tc.want {
				t.Errorf("isOriginAllowed(%q, %q, tls=%v) = %v, want %v", tc.origin, tc.reqHost, tc.isTLS, got, tc.want)
			}
		})
	}

	// Live TLS server rejects http:// origin (scheme mismatch)
	tlsSrv := httptest.NewTLSServer(NewServer())
	defer tlsSrv.Close()
	u, _ := url.Parse(tlsSrv.URL)
	req, _ := http.NewRequest(http.MethodGet, tlsSrv.URL+"/_fw/grpc-ws", nil)
	req.Header.Set("Origin", "http://"+u.Host)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	resp, err := tlsSrv.Client().Do(req)
	if err != nil {
		t.Fatalf("TLS upgrade req err = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("TLS server with http:// Origin status = %d, want 403", resp.StatusCode)
	}
}

func TestRFC6455SingleCloseFrameAndDecodeFrameErrorCloses(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	// 1. Verify readFrame 1002 + deferred Close() sends ONLY ONE close frame (1002), never a second 1000.
	cConn, sConn := net.Pipe()
	serverFC := newWSFrameConn(sConn, nil, false, 1024)
	received := make(chan []byte, 1)
	go func() {
		// Client sends RSV1 bit set (masked), then reads everything until server closes.
		_, _ = cConn.Write([]byte{0xc2, 0x80, 0, 0, 0, 0})
		all, _ := io.ReadAll(cConn)
		received <- all
	}()
	if _, err := serverFC.Recv(); err == nil {
		t.Fatalf("expected protocol error on RSV1 frame")
	}
	_ = serverFC.Close() // Simulate deferred ws.Close() in ServeHTTP
	_ = cConn.Close()

	wireOut := <-received
	// Expected single close frame: [0x88, len, code_hi, code_lo, reason...]
	if len(wireOut) < 4 || wireOut[0] != (0x80|wsOpcodeClose) {
		t.Fatalf("expected close frame, got %x", wireOut)
	}
	firstLen := int(wireOut[1] & 0x7f)
	if firstCode := binary.BigEndian.Uint16(wireOut[2:4]); firstCode != 1002 {
		t.Fatalf("close code = %d, want 1002", firstCode)
	}
	if len(wireOut) != 2+firstLen {
		t.Fatalf("expected exactly 1 close frame (len %d), got trailing bytes (total %d): %x", 2+firstLen, len(wireOut), wireOut)
	}

	// 2. DecodeFrame error on Server closes connection with 1002 instead of continuing.
	srv := NewServer()
	_, wsURL := startTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes})
	if err != nil {
		t.Fatalf("dialWS err = %v", err)
	}
	defer func() { _ = rawConn.Close() }()

	// Send truncated 3-byte tunnel payload -> DecodeFrame fails -> server closes WS with 1002 -> Recv returns io.EOF.
	if err := rawConn.Send([]byte{1, 2, 3}); err != nil {
		t.Fatalf("Send truncated frame err = %v", err)
	}
	if _, err := rawConn.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF after server closed connection on DecodeFrame error, got %v", err)
	}
}

func TestWSFrameConnWriteDeadlineOnStalledPeer(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	cConn, sConn := net.Pipe()
	defer func() {
		_ = cConn.Close()
		_ = sConn.Close()
	}()

	fc := newWSFrameConn(cConn, nil, true, 1024)
	fc.writeTimeout = 25 * time.Millisecond

	start := time.Now()
	err := fc.Send([]byte("stalled"))
	if err == nil {
		t.Fatalf("expected write deadline error on stalled net.Pipe peer")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("write deadline took too long: %v", time.Since(start))
	}
}

// deadlineRecordingConn remembers the last write deadline set on it.
type deadlineRecordingConn struct {
	net.Conn
	last time.Time
	set  int
}

func (c *deadlineRecordingConn) SetWriteDeadline(d time.Time) error {
	c.last = d
	c.set++
	return c.Conn.SetWriteDeadline(d)
}

// TestWSFrameConnClearsWriteDeadline covers #230 for WebSocket frames: a written
// frame leaves no deadline behind on the idle connection.
func TestWSFrameConnClearsWriteDeadline(t *testing.T) {
	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close(); _ = sConn.Close() })
	go func() { _, _ = io.Copy(io.Discard, sConn) }()

	rec := &deadlineRecordingConn{Conn: cConn}
	if err := newWSFrameConn(rec, nil, true, 1024).Send([]byte("x")); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if rec.set != 2 || !rec.last.IsZero() {
		t.Fatalf("after a frame: got %d deadlines, last %v, want 2 and none left", rec.set, rec.last)
	}
}

func TestAcceptWebSocketSubprotocolRFC6455(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	ts, _ := startTestServer(t, srv)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("url.Parse err = %v", err)
	}

	doUpgrade := func(subproto string) (*http.Response, net.Conn) {
		t.Helper()
		conn, err := net.DialTimeout("tcp", u.Host, 2*time.Second)
		if err != nil {
			t.Fatalf("net.Dial err = %v", err)
		}
		req := "GET /_fw/grpc-ws HTTP/1.1\r\n" +
			"Host: " + u.Host + "\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
			"Sec-WebSocket-Version: 13\r\n"
		if subproto != "" {
			req += "Sec-WebSocket-Protocol: " + subproto + "\r\n"
		}
		req += "\r\n"
		if _, err := conn.Write([]byte(req)); err != nil {
			_ = conn.Close()
			t.Fatalf("write upgrade req err = %v", err)
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
		if err != nil {
			_ = conn.Close()
			t.Fatalf("ReadResponse err = %v", err)
		}
		return resp, conn
	}

	// 1. No Sec-WebSocket-Protocol in request => MUST NOT echo one in 101 response (RFC 6455 §4.1).
	resp, conn := doUpgrade("")
	_ = conn.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("no-subproto status = %d, want 101", resp.StatusCode)
	}
	if got := resp.Header.Get("Sec-WebSocket-Protocol"); got != "" {
		t.Fatalf("no-subproto response included Sec-WebSocket-Protocol=%q, want empty", got)
	}

	// 2. Valid Subprotocol in request => echoed in 101 response.
	resp2, conn2 := doUpgrade(Subprotocol)
	_ = conn2.Close()
	if resp2.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("with-subproto status = %d, want 101", resp2.StatusCode)
	}
	if got := resp2.Header.Get("Sec-WebSocket-Protocol"); got != Subprotocol {
		t.Fatalf("with-subproto response Sec-WebSocket-Protocol=%q, want %q", got, Subprotocol)
	}

	// 3. Unsupported subprotocol => 400 Bad Request.
	resp3, conn3 := doUpgrade("unsupported.v1")
	_ = conn3.Close()
	if resp3.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad-subproto status = %d, want 400", resp3.StatusCode)
	}
}

func TestClientStreamStopWatchConcurrency(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer()
	RegisterUnary(srv, "/test.Race/Quick", StringCodec{}, StringCodec{}, func(_ context.Context, s string) (string, error) {
		return "ok:" + s, nil
	})
	_, wsURL := startTestServer(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			callCtx, callCancel := context.WithCancel(ctx)
			if i%2 == 0 {
				go callCancel()
			} else {
				defer callCancel()
			}
			cs, err := client.openStream(callCtx, "/test.Race/Quick")
			if err != nil {
				return
			}
			// Race terminal paths concurrently with context cancellation.
			var inner sync.WaitGroup
			inner.Add(3)
			go func() {
				defer inner.Done()
				cs.finishRemote(TrailersPayload{Code: OK})
			}()
			go func() {
				defer inner.Done()
				cs.finishReset(Canceled)
			}()
			go func() {
				defer inner.Done()
				_ = cs.closeLocal()
			}()
			inner.Wait()
		}(i)
	}
	wg.Wait()
}

func TestClientStreamCloseAndRecvRejectsMultipleMessages(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/_fw/grpc-ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := acceptWebSocket(w, r, nil, false, DefaultMaxMessageBytes)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()

		var streamID uint32
		for {
			raw, err := ws.Recv()
			if err != nil {
				return
			}
			fr, err := DecodeFrame(raw, DefaultMaxMessageBytes)
			if err != nil {
				return
			}
			if fr.Type == FrameOpen {
				streamID = fr.StreamID
			}
			if fr.Type == FrameHalfClose {
				break
			}
		}

		// Violate client-streaming protocol by sending TWO response messages before OK trailers.
		for _, msg := range []string{"first", "second"} {
			lpm, _ := EncodeLPM([]byte(msg), false)
			out, _ := EncodeFrame(Frame{StreamID: streamID, Type: FrameData, Payload: lpm})
			_ = ws.Send(out)
		}
		trPayload, _ := EncodeTrailersPayload(TrailersPayload{Code: OK})
		trFrame, _ := EncodeFrame(Frame{StreamID: streamID, Type: FrameTrailers, Payload: trPayload})
		_ = ws.Send(trFrame)

		// Drain until client closes.
		for {
			if _, err := ws.Recv(); err != nil {
				return
			}
		}
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	cs, err := OpenClientStream(ctx, client, "/test.CS/MultiResp", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenClientStream err = %v", err)
	}
	if err := cs.Send("req1"); err != nil {
		t.Fatalf("Send err = %v", err)
	}
	_, err = cs.CloseAndRecv()
	var st *Status
	if !errors.As(err, &st) || st.Code != Internal || !strings.Contains(st.Message, "multiple response messages") {
		t.Fatalf("CloseAndRecv err = (%v, %+v), want Internal multiple response messages", err, st)
	}
}
