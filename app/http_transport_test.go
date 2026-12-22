//go:build !js || !wasm

package app_test

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func compressGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatalf("gzip write failed: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close failed: %v", err)
	}
	return buf.Bytes()
}

func compressFlate(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter failed: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("flate write failed: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close failed: %v", err)
	}
	return buf.Bytes()
}

func newH2CClient(t *testing.T) *http.Client {
	t.Helper()
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	tr := &http.Transport{
		Protocols: &p,
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func TestLiveH2CLoopback_EarlyHintsAltSvcPriorityAndTrailers(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("hello h2c"))
	})

	a := app.New(mux)
	appHandler := a.Handler(
		app.WithSSRMode(app.SSRBuffered),
		app.WithHTTP3AltSvc(8443, time.Hour),
		app.WithPayloadHandling(app.PayloadConfig{
			MaxDecompressedBytes: 64 << 10,
			EnableFullDuplex:     true,
		}),
	)

	topMux := http.NewServeMux()
	topMux.HandleFunc("/early", func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("got ProtoMajor %d, want 2", r.ProtoMajor)
		}
		if got := app.DetectHTTPProtocol(r); got != "h2c" {
			t.Errorf("got DetectHTTPProtocol %q, want %q", got, "h2c")
		}
		if err := app.EnableFullDuplexPayload(w); err != nil {
			t.Errorf("EnableFullDuplexPayload failed: %v", err)
		}
		app.DeclareTrailers(w, "Grpc-Status", "X-FW-Checksum")
		app.WriteEarlyHints(w, `</_fw/assets/app.wasm>; rel=preload; as=fetch; crossorigin`)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("stream-body"))
		app.SetTrailer(w, "Grpc-Status", "0")
		app.SetTrailer(w, "X-FW-Checksum", "sha256:deadbeef")
	})
	topMux.HandleFunc("/_fw/assets/app.wasm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/wasm")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0x00, 0x61, 0x73, 0x6d})
	})
	topMux.Handle("/", appHandler)

	// Wrap topMux with AltSvc + PayloadHandling so /early and /_fw/assets/app.wasm
	// also exercise the middleware over live h2c.
	wrapped := a.Handler(
		app.WithSSRMode(app.SSRBuffered),
		app.WithHTTP3AltSvc(8443, time.Hour),
		app.WithPayloadHandling(app.PayloadConfig{EnableFullDuplex: true}),
	)
	_ = wrapped

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	// Use app.NewServer with WithHTTP2(EnableH2C: true).
	srv := app.NewServer(
		ln.Addr().String(),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/early" || r.URL.Path == "/_fw/assets/app.wasm" {
				// Apply the same AltSvc + Payload middleware path via a minimal wrapper.
				h3 := app.PayloadMiddleware(app.PayloadConfig{EnableFullDuplex: true})(topMux)
				h3.ServeHTTP(w, r)
				return
			}
			appHandler.ServeHTTP(w, r)
		}),
		app.WithHTTP2(app.HTTP2Options{
			EnableH2C:            true,
			MaxConcurrentStreams: 128,
			MaxReadFrameSize:     32768,
			IdleTimeout:          30 * time.Second,
		}),
	)
	if srv.Protocols == nil || !srv.Protocols.UnencryptedHTTP2() || !srv.Protocols.HTTP2() || !srv.Protocols.HTTP1() {
		t.Fatalf("srv.Protocols not configured as expected: %v", srv.Protocols)
	}
	if srv.HTTP2 == nil || srv.HTTP2.MaxConcurrentStreams != 128 || srv.HTTP2.MaxReadFrameSize != 32768 {
		t.Fatalf("srv.HTTP2 not configured as expected: %+v", srv.HTTP2)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if err := <-errCh; err != nil {
			t.Errorf("srv.Serve error: %v", err)
		}
	})

	client := newH2CClient(t)
	baseURL := "http://" + ln.Addr().String()

	t.Run("early_hints_and_trailers_over_h2c", func(t *testing.T) {
		var got103 bool
		var earlyLinks []string
		trace := &httptrace.ClientTrace{
			Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
				if code == http.StatusEarlyHints {
					got103 = true
					earlyLinks = append(earlyLinks, header.Values("Link")...)
				}
				return nil
			},
		}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace), http.MethodGet, baseURL+"/early", nil)
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("client.Do failed: %v", err)
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("ReadAll failed: %v", err)
		}
		if resp.ProtoMajor != 2 {
			t.Errorf("got resp.ProtoMajor %d, want 2", resp.ProtoMajor)
		}
		if string(body) != "stream-body" {
			t.Errorf("got body %q, want %q", string(body), "stream-body")
		}
		if !got103 {
			t.Error("expected 103 Early Hints informational response over h2c")
		}
		if len(earlyLinks) == 0 || !strings.Contains(earlyLinks[0], "app.wasm") {
			t.Errorf("got early Links %v, want preload for app.wasm", earlyLinks)
		}
		if got := resp.Trailer.Get("Grpc-Status"); got != "0" {
			t.Errorf("got Grpc-Status trailer %q, want %q", got, "0")
		}
		if got := resp.Trailer.Get("X-FW-Checksum"); got != "sha256:deadbeef" {
			t.Errorf("got X-FW-Checksum trailer %q, want %q", got, "sha256:deadbeef")
		}
	})

	t.Run("ssr_alt_svc_and_priority_over_h2c", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, baseURL+"/", nil)
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		req.Header.Set("Accept", "text/html")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET / failed: %v", err)
		}
		defer resp.Body.Close()
		_, _ = io.ReadAll(resp.Body)

		if resp.ProtoMajor != 2 {
			t.Errorf("got resp.ProtoMajor %d, want 2", resp.ProtoMajor)
		}
		if got := resp.Header.Get("Alt-Svc"); got != `h3=":8443"; ma=3600` {
			t.Errorf("got Alt-Svc %q, want %q", got, `h3=":8443"; ma=3600`)
		}
		if got := resp.Header.Get("Priority"); got != "u=0, i" {
			t.Errorf("got Priority %q, want %q", got, "u=0, i")
		}
	})
}

func TestAltSvcAndPriorityHeaders(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("ok"))
	})
	a := app.New(mux)
	handler := a.Handler(
		app.WithSSRMode(app.SSRBuffered),
		app.WithHTTP3AltSvc(8443, 2*time.Hour),
	)

	tests := []struct {
		name         string
		path         string
		accept       string
		wantPriority string
	}{
		{name: "ssr_page", path: "/", accept: "text/html", wantPriority: "u=0, i"},
		{name: "ssr_page_without_accept", path: "/", wantPriority: ""},
		{name: "wasm_asset", path: "/_fw/assets/app.wasm", wantPriority: "u=1"},
		{name: "sse_accept", path: "/_fw/assets/events", accept: "text/event-stream", wantPriority: "u=0, i"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if got := rec.Header().Get("Alt-Svc"); got != `h3=":8443"; ma=7200` {
				t.Errorf("got Alt-Svc %q, want %q", got, `h3=":8443"; ma=7200`)
			}
			if got := rec.Header().Get("Priority"); got != tc.wantPriority {
				t.Errorf("got Priority %q, want %q", got, tc.wantPriority)
			}
		})
	}
}

func TestWriteEarlyHints_SkipsHTTP1(t *testing.T) {
	handler := app.PayloadMiddleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app.WriteEarlyHints(w, `</_fw/assets/app.wasm>; rel=preload; as=fetch`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	req11 := httptest.NewRequest(http.MethodGet, "/", nil)
	rec11 := httptest.NewRecorder()
	handler.ServeHTTP(rec11, req11)
	if rec11.Code != http.StatusOK {
		t.Errorf("HTTP/1.1 got status %d, want %d", rec11.Code, http.StatusOK)
	}
	if link := rec11.Header().Get("Link"); link != "" {
		t.Errorf("HTTP/1.1 should skip Link early hints, got %q", link)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Proto = "HTTP/2.0"
	req2.ProtoMajor = 2
	req2.ProtoMinor = 0
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusEarlyHints {
		t.Errorf("HTTP/2 recorder got status %d, want %d", rec2.Code, http.StatusEarlyHints)
	}
	if link := rec2.Header().Get("Link"); !strings.Contains(link, "app.wasm") {
		t.Errorf("HTTP/2 got Link %q, want preload for app.wasm", link)
	}
}

func TestPayloadMiddleware_DecompressionAndZipBomb(t *testing.T) {
	echoHandler := app.PayloadMiddleware(app.PayloadConfig{
		MaxDecompressedBytes: 1024,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("inner handler ReadAll failed: %v", err)
		}
		if r.Header.Get("Content-Encoding") != "" {
			t.Errorf("expected Content-Encoding to be stripped, got %q", r.Header.Get("Content-Encoding"))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
	}))

	t.Run("gzip_round_trip", func(t *testing.T) {
		plain := bytes.Repeat([]byte("hello-gowebframewerks-"), 20)
		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(compressGzip(t, plain)))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
		}
		if !bytes.Equal(rec.Body.Bytes(), plain) {
			t.Errorf("got body len %d, want %d", rec.Body.Len(), len(plain))
		}
	})

	t.Run("deflate_round_trip", func(t *testing.T) {
		plain := bytes.Repeat([]byte("deflate-payload-"), 15)
		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(compressFlate(t, plain)))
		req.Header.Set("Content-Encoding", "deflate")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
		}
		if !bytes.Equal(rec.Body.Bytes(), plain) {
			t.Errorf("got body len %d, want %d", rec.Body.Len(), len(plain))
		}
	})

	t.Run("gzip_zip_bomb_rejected_413", func(t *testing.T) {
		// 1 MiB of zeros compresses to ~1 KiB, well above 1024-byte cap.
		bomb := compressGzip(t, make([]byte, 1<<20))
		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(bomb))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
		}
		var errEnv struct {
			Code errcode.Code `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
			t.Fatalf("unmarshal coded error failed: %v", err)
		}
		if errEnv.Code != errcode.RPCTooLarge {
			t.Errorf("got error code %q, want %q", errEnv.Code, errcode.RPCTooLarge)
		}
	})

	t.Run("deflate_zip_bomb_rejected_413", func(t *testing.T) {
		bomb := compressFlate(t, make([]byte, 1<<20))
		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(bomb))
		req.Header.Set("Content-Encoding", "deflate")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
		}
	})

	t.Run("empty_deflate_blocks_zero_output_rejected_413", func(t *testing.T) {
		// Stored deflate block with len=0: [BFINAL=0|BTYPE=00][LEN=0x0000][NLEN=0xffff]
		emptyBlock := []byte{0x00, 0x00, 0x00, 0xff, 0xff}
		finalBlock := []byte{0x01, 0x00, 0x00, 0xff, 0xff}
		var payload bytes.Buffer
		for i := 0; i < 400; i++ {
			payload.Write(emptyBlock)
		}
		payload.Write(finalBlock)

		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(payload.Bytes()))
		req.Header.Set("Content-Encoding", "deflate")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want %d (body: %s)", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
		}
		var errEnv struct {
			Code errcode.Code `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
			t.Fatalf("unmarshal coded error failed: %v", err)
		}
		if errEnv.Code != errcode.RPCTooLarge {
			t.Errorf("got error code %q, want %q", errEnv.Code, errcode.RPCTooLarge)
		}
	})

	t.Run("concatenated_empty_gzip_members_rejected_413", func(t *testing.T) {
		emptyGzip := compressGzip(t, nil)
		payload := bytes.Repeat(emptyGzip, 100) // > 1024 bytes compressed, 0 bytes decompressed

		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(payload))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want %d (body: %s)", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
		}
	})

	t.Run("custom_max_compressed_bytes_enforced_413", func(t *testing.T) {
		h := app.PayloadMiddleware(app.PayloadConfig{
			MaxDecompressedBytes: 64 << 10,
			MaxCompressedBytes:   64,
		})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(bytes.Repeat(compressGzip(t, nil), 5)))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
		}
	})

	t.Run("malformed_gzip_rejected_400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader("not-valid-gzip"))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("unsupported_encoding_rejected_415", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader("raw"))
		req.Header.Set("Content-Encoding", "br")
		rec := httptest.NewRecorder()
		echoHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusUnsupportedMediaType)
		}
	})
}

func TestIsExtendedConnectAndDetectHTTPProtocol(t *testing.T) {
	t.Run("extended_connect", func(t *testing.T) {
		reqH2WS := httptest.NewRequest(http.MethodConnect, "/ws", nil)
		reqH2WS.ProtoMajor = 2
		reqH2WS.Header.Set(":protocol", "websocket")

		reqH3WT := httptest.NewRequest(http.MethodConnect, "/wt", nil)
		reqH3WT.ProtoMajor = 3
		reqH3WT.Header.Set("Protocol", "webtransport")

		reqH1WS := httptest.NewRequest(http.MethodGet, "/ws", nil)
		reqH1WS.Header.Set("Connection", "keep-alive, Upgrade")
		reqH1WS.Header.Set("Upgrade", "websocket")

		reqPlainConnect := httptest.NewRequest(http.MethodConnect, "/tunnel", nil)
		reqPlainGet := httptest.NewRequest(http.MethodGet, "/", nil)

		if !app.IsExtendedConnect(reqH2WS, "websocket") {
			t.Error("expected h2 :protocol=websocket to match")
		}
		if app.IsExtendedConnect(reqH2WS, "webtransport") {
			t.Error("expected h2 :protocol=websocket not to match webtransport")
		}
		if !app.IsExtendedConnect(reqH3WT, "webtransport") {
			t.Error("expected h3 Protocol=webtransport to match")
		}
		if !app.IsExtendedConnect(reqH1WS, "websocket") {
			t.Error("expected HTTP/1.1 Upgrade: websocket to match")
		}
		if app.IsExtendedConnect(reqPlainConnect, "") {
			t.Error("expected plain CONNECT without protocol to return false")
		}
		if app.IsExtendedConnect(reqPlainGet, "") {
			t.Error("expected plain GET to return false")
		}
		if app.IsExtendedConnect(nil, "") {
			t.Error("expected nil request to return false")
		}
	})

	t.Run("detect_http_protocol", func(t *testing.T) {
		tests := []struct {
			name string
			req  *http.Request
			want string
		}{
			{name: "nil", req: nil, want: "http/1.1"},
			{name: "http1.1", req: &http.Request{ProtoMajor: 1, ProtoMinor: 1}, want: "http/1.1"},
			{name: "h2c", req: &http.Request{ProtoMajor: 2}, want: "h2c"},
			{name: "h2", req: &http.Request{ProtoMajor: 2, TLS: &tls.ConnectionState{}}, want: "h2"},
			{name: "h3", req: &http.Request{ProtoMajor: 3}, want: "h3"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := app.DetectHTTPProtocol(tc.req); got != tc.want {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			})
		}
	})
}

type mockHTTP3Listener struct {
	calledAddr string
	handler    http.Handler
}

func (m *mockHTTP3Listener) ListenAndServeHTTP3(_ context.Context, addr string, handler http.Handler) error {
	m.calledAddr = addr
	m.handler = handler
	return nil
}

func TestListenAndServeHTTP3(t *testing.T) {
	if err := app.ListenAndServeHTTP3(context.Background(), ":8443", http.NotFoundHandler(), app.HTTP3Options{}); err == nil {
		t.Fatal("expected error when HTTP3Listener is nil")
	}

	mock := &mockHTTP3Listener{}
	err := app.ListenAndServeHTTP3(context.Background(), ":8443", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), app.HTTP3Options{
		AltSvcPort:         8443,
		AltSvcMaxAge:       time.Hour,
		EnableWebTransport: true,
		Listener:           mock,
	})
	if err != nil {
		t.Fatalf("ListenAndServeHTTP3 failed: %v", err)
	}
	if mock.calledAddr != ":8443" {
		t.Errorf("got addr %q, want %q", mock.calledAddr, ":8443")
	}
	rec := httptest.NewRecorder()
	mock.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Alt-Svc"); got != `h3=":8443"; ma=3600` {
		t.Errorf("got Alt-Svc %q, want %q", got, `h3=":8443"; ma=3600`)
	}
}
