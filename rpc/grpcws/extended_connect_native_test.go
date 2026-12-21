//go:build !js || !wasm

package grpcws

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExtendedConnectNativeClientRoundTrip(t *testing.T) {
	protocol := make(chan string, 1)
	srv := NewServer()
	RegisterUnary(srv, "/test.Extended/Echo", StringCodec{}, StringCodec{}, func(_ context.Context, value string) (string, error) {
		return "response:" + value, nil
	})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocol <- r.Proto + " " + r.Method + " " + r.Header.Get(":protocol")
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewUnstartedServer(handler)
	ts.EnableHTTP2 = true
	enableExtendedConnect(t, ts.Config)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	wsURL := "wss" + strings.TrimPrefix(ts.URL, "https") + "/_fw/grpc-ws"
	client := dialExtendedTestClient(t, wsURL, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, WithExtendedConnect(true))
	defer client.Close()
	got, err := Unary(t.Context(), client, "/test.Extended/Echo", "request", StringCodec{}, StringCodec{})
	if err != nil || got != "response:request" {
		t.Fatalf("Unary = (%q, %v), want response:request", got, err)
	}
	if got := <-protocol; got != "HTTP/2.0 CONNECT websocket" {
		t.Fatalf("server handshake = %q, want HTTP/2.0 CONNECT websocket", got)
	}
}

func dialExtendedTestClient(t *testing.T, wsURL string, tlsConfig *tls.Config, opts ...ClientOption) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := clientConfig{maxMessageBytes: DefaultMaxMessageBytes}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	conn, err := dialWS(ctx, wsURL, dialOptions{
		maxFrameBytes:   DefaultMaxMessageBytes + 64*1024,
		extendedConnect: cfg.extendedConnect,
		tlsClientConfig: tlsConfig,
	})
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	close(ready)
	c := &Client{wsURL: wsURL, cfg: cfg, conn: conn, connReadyCh: ready, streams: make(map[uint32]*clientStream), closeCh: make(chan struct{})}
	if c.cfg.maxMessageBytes == 0 {
		c.cfg.maxMessageBytes = DefaultMaxMessageBytes
	}
	c.wg.Add(1)
	go c.readLoop()
	return c
}

func TestExtendedConnectServerRoundTrip(t *testing.T) {
	srv := NewServer()
	RegisterUnary(srv, "/test.Extended/Echo", StringCodec{}, StringCodec{}, func(_ context.Context, value string) (string, error) {
		return "response:" + value, nil
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	enableExtendedConnect(t, ts.Config)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true, HTTP2: &http.HTTP2Config{}}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport}
	reader, writer := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodConnect, ts.URL+"/_fw/grpc-ws", reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(":protocol", "websocket")
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-WebSocket-Protocol", Subprotocol)
	responseCh := make(chan *http.Response, 1)
	errCh := make(chan error, 1)
	go func() {
		response, err := client.Do(req)
		if err != nil {
			errCh <- err
			return
		}
		responseCh <- response
	}()
	open, err := EncodeOpenPayload(OpenPayload{Method: "/test.Extended/Echo"})
	if err != nil {
		t.Fatal(err)
	}
	openFrame, err := EncodeFrame(Frame{StreamID: 1, Type: FrameOpen, Payload: open})
	if err != nil {
		t.Fatal(err)
	}
	data, err := EncodeLPM([]byte("request"), false)
	if err != nil {
		t.Fatal(err)
	}
	dataFrame, err := EncodeFrame(Frame{StreamID: 1, Type: FrameData, Payload: data})
	if err != nil {
		t.Fatal(err)
	}
	halfClose, err := EncodeFrame(Frame{StreamID: 1, Type: FrameHalfClose})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range [][]byte{openFrame, dataFrame, halfClose} {
		if err := writeMaskedWebSocketMessage(writer, frame); err != nil {
			t.Fatal(err)
		}
	}
	var response *http.Response
	select {
	case response = <-responseCh:
	case err := <-errCh:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer response.Body.Close()
	if response.ProtoMajor != 2 || response.StatusCode != http.StatusOK || response.Header.Get("Sec-WebSocket-Protocol") != Subprotocol {
		t.Fatalf("response protocol=%q status=%d subprotocol=%q", response.Proto, response.StatusCode, response.Header.Get("Sec-WebSocket-Protocol"))
	}
	gotData := false
	gotTrailers := false
	for !gotTrailers {
		payload, err := readUnmaskedWebSocketMessage(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := DecodeFrame(payload, DefaultMaxMessageBytes+64*1024)
		if err != nil {
			t.Fatal(err)
		}
		switch frame.Type {
		case FrameData:
			message, compressed, consumed, err := DecodeLPM(frame.Payload, DefaultMaxMessageBytes)
			if err != nil || compressed || consumed != len(frame.Payload) || !bytes.Equal(message, []byte("response:request")) {
				t.Fatalf("response data=%q compressed=%v consumed=%d err=%v", message, compressed, consumed, err)
			}
			gotData = true
		case FrameTrailers:
			trailers, err := DecodeTrailersPayload(frame.Payload)
			if err != nil || trailers.Code != OK {
				t.Fatalf("trailers=%+v err=%v", trailers, err)
			}
			gotTrailers = true
		default:
			t.Fatalf("unexpected frame type %v", frame.Type)
		}
	}
	if !gotData {
		t.Fatal("missing server response data")
	}
	if err := writeMaskedWebSocketMessage(writer, []byte{0x88, 0x80, 1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
}

func TestExtendedConnectProxyRoundTrip(t *testing.T) {
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.URL.Path != "/test.Extended/Echo" {
			t.Errorf("backend request = %s %s", r.Proto, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		message, compressed, consumed, err := DecodeLPM(body, DefaultMaxMessageBytes)
		if err != nil || compressed || consumed != len(body) {
			t.Errorf("invalid backend LPM compressed=%v consumed=%d err=%v", compressed, consumed, err)
			return
		}
		response, err := EncodeLPM(append([]byte("proxy:"), message...), false)
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(response)
		w.Header().Set("Grpc-Status", "0")
	}))
	backend.EnableHTTP2 = true
	backend.StartTLS()
	t.Cleanup(backend.Close)
	proxy := NewUpstreamProxy(backend.URL, backend.Client())
	front := httptest.NewUnstartedServer(proxy)
	front.EnableHTTP2 = true
	enableExtendedConnect(t, front.Config)
	front.StartTLS()
	t.Cleanup(front.Close)
	roots := x509.NewCertPool()
	roots.AddCert(front.Certificate())
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true}}
	t.Cleanup(client.CloseIdleConnections)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	requestBody, requestWriter := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodConnect, front.URL+"/_fw/grpc-ws", requestBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(":protocol", "websocket")
	req.Header.Set("Origin", front.URL)
	req.Header.Set("Sec-WebSocket-Protocol", Subprotocol)
	responseCh := make(chan *http.Response, 1)
	errCh := make(chan error, 1)
	go func() {
		response, err := client.Do(req)
		if err != nil {
			errCh <- err
			return
		}
		responseCh <- response
	}()
	open, _ := EncodeOpenPayload(OpenPayload{Method: "/test.Extended/Echo"})
	openFrame, _ := EncodeFrame(Frame{StreamID: 9, Type: FrameOpen, Payload: open})
	data, _ := EncodeLPM([]byte("request"), false)
	dataFrame, _ := EncodeFrame(Frame{StreamID: 9, Type: FrameData, Payload: data})
	halfClose, _ := EncodeFrame(Frame{StreamID: 9, Type: FrameHalfClose})
	for _, frame := range [][]byte{openFrame, dataFrame, halfClose} {
		if err := writeMaskedWebSocketMessage(requestWriter, frame); err != nil {
			t.Fatal(err)
		}
	}
	var response *http.Response
	select {
	case response = <-responseCh:
	case err := <-errCh:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer response.Body.Close()
	if response.ProtoMajor != 2 || response.StatusCode != http.StatusOK || response.Header.Get("Sec-WebSocket-Protocol") != Subprotocol {
		t.Fatalf("response protocol=%q status=%d", response.Proto, response.StatusCode)
	}
	gotData, gotTrailers := false, false
	for !gotTrailers {
		payload, err := readUnmaskedWebSocketMessage(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := DecodeFrame(payload, DefaultMaxMessageBytes+64*1024)
		if err != nil {
			t.Fatal(err)
		}
		switch frame.Type {
		case FrameData:
			message, _, _, err := DecodeLPM(frame.Payload, DefaultMaxMessageBytes)
			if err != nil || string(message) != "proxy:request" {
				t.Fatalf("proxy response = %q, err=%v", message, err)
			}
			gotData = true
		case FrameTrailers:
			trailers, err := DecodeTrailersPayload(frame.Payload)
			if err != nil || trailers.Code != OK {
				t.Fatalf("proxy trailers = %+v, err=%v", trailers, err)
			}
			gotTrailers = true
		default:
			t.Fatalf("unexpected proxy frame type %v", frame.Type)
		}
	}
	if !gotData {
		t.Fatal("proxy omitted response DATA")
	}
	_ = requestWriter.Close()
}

func enableExtendedConnect(t *testing.T, server *http.Server) {
	t.Helper()
	config := reflect.ValueOf(server).Elem().FieldByName("HTTP2")
	if !config.IsValid() || config.Kind() != reflect.Pointer {
		t.Skip("installed Go runtime does not expose HTTP/2 server configuration")
	}
	h2Config := reflect.New(config.Type().Elem())
	connect := h2Config.Elem().FieldByName("EnableConnectProtocol")
	if !connect.IsValid() || connect.Kind() != reflect.Bool {
		t.Skip("installed Go runtime does not support HTTP/2 Extended CONNECT")
	}
	connect.SetBool(true)
	config.Set(h2Config)
}

func writeMaskedWebSocketMessage(w io.Writer, payload []byte) error {
	if len(payload) >= 126 {
		return io.ErrShortBuffer
	}
	mask := [4]byte{1, 2, 3, 4}
	frame := []byte{0x82, 0x80 | byte(len(payload)), mask[0], mask[1], mask[2], mask[3]}
	for i, b := range payload {
		frame = append(frame, b^mask[i&3])
	}
	_, err := w.Write(frame)
	return err
}

func readUnmaskedWebSocketMessage(r io.Reader) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	if header[0]&0x80 == 0 || header[0]&0x70 != 0 || header[1]&0x80 != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	length := uint64(header[1] & 0x7f)
	if length == 126 {
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
	}
	if length == 127 {
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		length = binary.BigEndian.Uint64(b[:])
	}
	if length > DefaultMaxMessageBytes+64*1024 {
		return nil, io.ErrShortBuffer
	}
	payload := make([]byte, int(length))
	_, err := io.ReadFull(r, payload)
	return payload, err
}
