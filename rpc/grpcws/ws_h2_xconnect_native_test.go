//go:build !js && !go1.28

package grpcws

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

// Before Go 1.28 the standard library accepts HTTP/2 Extended CONNECT only
// when the process starts with GODEBUG=http2xconnect=1, which it reads once at
// init. TestXConnectServer therefore re-executes the test binary and runs the
// real checks in the child. Go 1.28 and later cover this path through
// HTTP2Config.EnableConnectProtocol in extended_connect_native_test.go.
//
// The standard library HTTP/2 client refuses a ":protocol" header, so the
// child speaks the few HTTP/2 frames it needs by hand over TLS with ALPN h2.

const xconnectChildEnv = "FW_GRPCWS_XCONNECT_CHILD"

const h2Preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

// huffGrpcWsV1 is the HPACK Huffman coding (RFC 7541 appendix B) of grpc-ws.v1.
var huffGrpcWsV1 = []byte{0x9a, 0xca, 0xc8, 0xb7, 0x84, 0x2f, 0xdc, 0x3f}

func hasXConnectDebug() bool {
	return strings.Contains(os.Getenv("GODEBUG"), "http2xconnect=1")
}

type h2Result struct {
	status int
	block  []byte
	reset  bool
}

type h2Tunnel struct {
	t              *testing.T
	nc             net.Conn
	wmu            sync.Mutex
	headers        chan h2Result
	dataR          io.Reader
	serverSettings map[uint16]uint32
}

func hpackLiteral(buf []byte, name, value string) []byte {
	buf = append(buf, 0x00, byte(len(name)))
	buf = append(buf, name...)
	buf = append(buf, byte(len(value)))
	return append(buf, value...)
}

func (tn *h2Tunnel) writeFrame(typ, flags byte, stream uint32, payload []byte) error {
	tn.wmu.Lock()
	defer tn.wmu.Unlock()
	h := []byte{byte(len(payload) >> 16), byte(len(payload) >> 8), byte(len(payload)), typ, flags,
		byte(stream >> 24), byte(stream >> 16), byte(stream >> 8), byte(stream)}
	_, err := tn.nc.Write(append(h, payload...))
	return err
}

// decodeStatus reads the :status of a header block that starts with it, either
// as an indexed static entry or as a literal (plain or Huffman coded digits).
func decodeStatus(block []byte) int {
	if len(block) == 0 {
		return 0
	}
	if block[0]&0x80 != 0 {
		return map[byte]int{8: 200, 9: 204, 10: 206, 11: 304, 12: 400, 13: 404, 14: 500}[block[0]&0x7f]
	}
	if block[0]&0xc0 != 0x40 && block[0]&0xf0 != 0x00 || len(block) < 2 {
		return 0
	}
	n, huff, val := int(block[1]&0x7f), block[1]&0x80 != 0, block[2:]
	if n > len(val) {
		return 0
	}
	val = val[:n]
	if !huff {
		code, _ := strconv.Atoi(string(val))
		return code
	}
	digits := map[[2]int]int{{5, 0}: 0, {5, 1}: 1, {5, 2}: 2, {6, 25}: 3, {6, 26}: 4, {6, 27}: 5, {6, 28}: 6, {6, 29}: 7, {6, 30}: 8, {6, 31}: 9}
	out, acc, bits := 0, 0, 0
	for _, by := range val {
		for k := 7; k >= 0; k-- {
			acc, bits = acc<<1|int(by>>k&1), bits+1
			if d, ok := digits[[2]int{bits, acc}]; ok {
				out, acc, bits = out*10+d, 0, 0
			}
		}
	}
	return out
}

// openH2Tunnel dials base (an https URL served by ts), waits for the server
// SETTINGS and sends one request HEADERS frame on stream 1: an Extended CONNECT
// when protocol is set.
func openH2Tunnel(t *testing.T, ts *httptest.Server, hdr map[string]string, method, protocol string) *h2Tunnel {
	t.Helper()
	host := strings.TrimPrefix(ts.URL, "https://")
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	nc, err := tls.Dial("tcp", host, &tls.Config{RootCAs: roots, NextProtos: []string{"h2"}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nc.Close() })
	tn := &h2Tunnel{t: t, nc: nc, headers: make(chan h2Result, 8)}
	settings := make(chan map[uint16]uint32, 1)
	dataR, dataW := io.Pipe()
	tn.dataR = dataR
	push := func(r h2Result) {
		select {
		case tn.headers <- r:
		default:
		}
	}
	// The preface and our SETTINGS must reach the server before the reader
	// goroutine can answer the server SETTINGS with an ack: the server sends its
	// SETTINGS first, and an ack ahead of the preface is a "bogus greeting".
	_, _ = nc.Write([]byte(h2Preface))
	_ = tn.writeFrame(0x4, 0, 0, nil)
	go func() {
		defer func() { _ = dataW.Close() }()
		seen := false
		br := bufio.NewReader(nc)
		for {
			var h [9]byte
			if _, err := io.ReadFull(br, h[:]); err != nil {
				push(h2Result{reset: true})
				return
			}
			payload := make([]byte, int(h[0])<<16|int(h[1])<<8|int(h[2]))
			if _, err := io.ReadFull(br, payload); err != nil {
				return
			}
			switch h[3] {
			case 0x4: // SETTINGS
				if h[4]&1 != 0 {
					continue
				}
				m := map[uint16]uint32{}
				for i := 0; i+6 <= len(payload); i += 6 {
					m[binary.BigEndian.Uint16(payload[i:])] = binary.BigEndian.Uint32(payload[i+2:])
				}
				_ = tn.writeFrame(0x4, 0x1, 0, nil)
				if !seen {
					seen = true
					settings <- m
				}
			case 0x6: // PING
				if h[4]&1 == 0 {
					_ = tn.writeFrame(0x6, 0x1, 0, payload)
				}
			case 0x1: // HEADERS
				push(h2Result{status: decodeStatus(payload), block: payload})
			case 0x3, 0x7: // RST_STREAM, GOAWAY
				push(h2Result{reset: true})
				return
			case 0x0: // DATA
				_, _ = dataW.Write(payload)
				if h[4]&1 != 0 {
					return
				}
			}
		}
	}()
	select {
	case tn.serverSettings = <-settings:
	case <-time.After(5 * time.Second):
		t.Fatal("no server SETTINGS")
	}
	var blk []byte
	blk = hpackLiteral(blk, ":method", method)
	blk = hpackLiteral(blk, ":scheme", "https")
	blk = hpackLiteral(blk, ":path", "/_fw/grpc-ws")
	blk = hpackLiteral(blk, ":authority", host)
	if protocol != "" {
		blk = hpackLiteral(blk, ":protocol", protocol)
	}
	for k, v := range hdr {
		blk = hpackLiteral(blk, strings.ToLower(k), v)
	}
	if err := tn.writeFrame(0x1, 0x4, 1, blk); err != nil {
		t.Fatal(err)
	}
	return tn
}

func (tn *h2Tunnel) result() h2Result {
	tn.t.Helper()
	select {
	case r := <-tn.headers:
		return r
	case <-time.After(10 * time.Second):
		tn.t.Fatal("no response to the request")
		return h2Result{}
	}
}

// Write carries the client's WebSocket bytes in HTTP/2 DATA frames.
func (tn *h2Tunnel) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		n := min(len(p), 16384)
		if err := tn.writeFrame(0x0, 0, 1, p[:n]); err != nil {
			return 0, err
		}
		p = p[n:]
	}
	return total, nil
}

// wsClientFrame builds a masked client frame.
func wsClientFrame(fin bool, opcode byte, payload []byte) []byte {
	b0 := opcode
	if fin {
		b0 |= 0x80
	}
	frame := []byte{b0}
	switch {
	case len(payload) < 126:
		frame = append(frame, 0x80|byte(len(payload)))
	default:
		frame = append(frame, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	}
	mask := [4]byte{9, 8, 7, 6}
	frame = append(frame, mask[:]...)
	for i, b := range payload {
		frame = append(frame, b^mask[i&3])
	}
	return frame
}

// readWS reads one unmasked server frame and returns its opcode and payload.
func (tn *h2Tunnel) readWS() (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(tn.dataR, h[:]); err != nil {
		return 0, nil, err
	}
	n := int(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(tn.dataR, b[:]); err != nil {
			return 0, nil, err
		}
		n = int(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(tn.dataR, b[:]); err != nil {
			return 0, nil, err
		}
		n = int(binary.BigEndian.Uint64(b[:]))
	}
	payload := make([]byte, n)
	_, err := io.ReadFull(tn.dataR, payload)
	return h[0] & 0x0f, payload, err
}

func (tn *h2Tunnel) sendFrame(f Frame) {
	tn.t.Helper()
	raw, err := EncodeFrame(f)
	if err != nil {
		tn.t.Fatal(err)
	}
	if _, err := tn.Write(wsClientFrame(true, wsOpcodeBinary, raw)); err != nil {
		tn.t.Fatal(err)
	}
}

// nextFrame returns the next grpc-ws frame, skipping WebSocket control frames.
func (tn *h2Tunnel) nextFrame() Frame {
	tn.t.Helper()
	for {
		op, payload, err := tn.readWS()
		if err != nil {
			tn.t.Fatalf("read WebSocket frame: %v", err)
		}
		if op != wsOpcodeBinary {
			continue
		}
		f, err := DecodeFrame(payload, DefaultMaxMessageBytes+64*1024)
		if err != nil {
			tn.t.Fatal(err)
		}
		return f
	}
}

// TestXConnectServer re-executes the test binary with GODEBUG=http2xconnect=1
// and runs TestXConnectServerChild there.
func TestXConnectServer(t *testing.T) {
	if os.Getenv(xconnectChildEnv) != "" {
		t.Skip("child process")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestXConnectServerChild$", "-test.count=1", "-test.v"}
	// Hand the child the coverage directory of a "go test -cover" run so the
	// code it exercises is counted in the parent's profile.
	if f := flag.Lookup("test.gocoverdir"); f != nil && f.Value.String() != "" {
		args = append(args, "-test.gocoverdir="+f.Value.String())
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), xconnectChildEnv+"=1", "GODEBUG="+os.Getenv("GODEBUG")+",http2xconnect=1")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "--- FAIL") || !strings.Contains(string(out), "--- PASS: TestXConnectServerChild/unary_call") {
		t.Fatalf("child failed: %v\n%s", err, out)
	}
}

func startXConnectServer(t *testing.T, srv *Server, peer *peerctx.Peer) *httptest.Server {
	t.Helper()
	var h http.Handler = srv
	if peer != nil {
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			srv.ServeHTTP(w, r.WithContext(peerctx.With(r.Context(), *peer)))
		})
	}
	ts := httptest.NewUnstartedServer(h)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

func TestXConnectServerChild(t *testing.T) {
	if os.Getenv(xconnectChildEnv) == "" || !hasXConnectDebug() {
		t.Skip("runs only as the child of TestXConnectServer")
	}
	newSrv := func(opts ...ServerOption) *Server {
		srv := NewServer(opts...)
		RegisterUnary(srv, "/test.Echo/Say", RawBytesCodec{}, RawBytesCodec{},
			func(_ context.Context, b []byte) ([]byte, error) { return append([]byte("echo:"), b...), nil })
		return srv
	}
	ts := startXConnectServer(t, newSrv(), nil)
	host := strings.TrimPrefix(ts.URL, "https://")
	connectHdr := func(extra map[string]string) map[string]string {
		h := map[string]string{"Sec-WebSocket-Version": "13", "Sec-WebSocket-Protocol": Subprotocol}
		for k, v := range extra {
			h[k] = v
		}
		return h
	}
	open := func(t *testing.T, ts *httptest.Server, hdr map[string]string) (*h2Tunnel, h2Result) {
		t.Helper()
		tn := openH2Tunnel(t, ts, hdr, http.MethodConnect, "websocket")
		return tn, tn.result()
	}
	unary := func(t *testing.T, tn *h2Tunnel) {
		t.Helper()
		op, err := EncodeOpenPayload(OpenPayload{Method: "/test.Echo/Say"})
		if err != nil {
			t.Fatal(err)
		}
		tn.sendFrame(Frame{StreamID: 1, Type: FrameOpen, Payload: op})
		lpm, err := EncodeLPM([]byte("hi"), false)
		if err != nil {
			t.Fatal(err)
		}
		tn.sendFrame(Frame{StreamID: 1, Type: FrameData, Payload: lpm})
		tn.sendFrame(Frame{StreamID: 1, Type: FrameHalfClose})
		f := tn.nextFrame()
		if f.Type != FrameData {
			t.Fatalf("first frame type = %v, want data", f.Type)
		}
		msg, _, _, err := DecodeLPM(f.Payload, 0)
		if err != nil {
			t.Fatal(err)
		}
		if string(msg) != "echo:hi" {
			t.Errorf("got %q, want %q", msg, "echo:hi")
		}
		tp, err := DecodeTrailersPayload(tn.nextFrame().Payload)
		if err != nil {
			t.Fatal(err)
		}
		if tp.Code != OK {
			t.Errorf("got status code %v, want OK", tp.Code)
		}
	}

	t.Run("unary call", func(t *testing.T) {
		tn, res := open(t, ts, connectHdr(map[string]string{"Origin": ts.URL}))
		if res.status != http.StatusOK {
			t.Fatalf("got status %d, want 200", res.status)
		}
		if tn.serverSettings[0x8] != 1 {
			t.Errorf("got ENABLE_CONNECT_PROTOCOL %d, want 1", tn.serverSettings[0x8])
		}
		if !bytes.Contains(res.block, huffGrpcWsV1) {
			t.Errorf("response headers % x do not select %s", res.block, Subprotocol)
		}
		unary(t, tn)
	})

	t.Run("ping fragments and close", func(t *testing.T) {
		tn, res := open(t, ts, connectHdr(map[string]string{"Origin": ts.URL}))
		if res.status != http.StatusOK {
			t.Fatalf("got status %d, want 200", res.status)
		}
		if _, err := tn.Write(wsClientFrame(true, wsOpcodePing, []byte("beat"))); err != nil {
			t.Fatal(err)
		}
		if op, p, err := tn.readWS(); err != nil || op != wsOpcodePong || string(p) != "beat" {
			t.Fatalf("got (%d, %q, %v), want a pong echoing the ping", op, p, err)
		}
		// One message split into a binary frame and a continuation frame.
		op, err := EncodeOpenPayload(OpenPayload{Method: "/test.Echo/Say"})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := EncodeFrame(Frame{StreamID: 1, Type: FrameOpen, Payload: op})
		if err != nil {
			t.Fatal(err)
		}
		half := len(raw) / 2
		for _, f := range [][]byte{wsClientFrame(false, wsOpcodeBinary, raw[:half]), wsClientFrame(true, wsOpcodeCont, raw[half:])} {
			if _, err := tn.Write(f); err != nil {
				t.Fatal(err)
			}
		}
		lpm, err := EncodeLPM([]byte("x"), false)
		if err != nil {
			t.Fatal(err)
		}
		tn.sendFrame(Frame{StreamID: 1, Type: FrameData, Payload: lpm})
		tn.sendFrame(Frame{StreamID: 1, Type: FrameHalfClose})
		msg, _, _, err := DecodeLPM(tn.nextFrame().Payload, 0)
		if err != nil || string(msg) != "echo:x" {
			t.Fatalf("got (%q, %v), want echo:x from the reassembled open frame", msg, err)
		}
		tn.nextFrame() // trailers
		if _, err := tn.Write(wsClientFrame(true, wsOpcodeClose, []byte{0x03, 0xe8})); err != nil {
			t.Fatal(err)
		}
		for {
			op, p, err := tn.readWS()
			if err != nil {
				t.Fatalf("no close frame echoed: %v", err)
			}
			if op == wsOpcodeClose {
				if len(p) < 2 || binary.BigEndian.Uint16(p) != 1000 {
					t.Errorf("close payload % x, want code 1000", p)
				}
				break
			}
		}
	})

	t.Run("unmasked client frame closes the tunnel", func(t *testing.T) {
		tn, res := open(t, ts, connectHdr(nil))
		if res.status != http.StatusOK {
			t.Fatalf("got status %d, want 200", res.status)
		}
		if _, err := tn.Write([]byte{0x82, 0x01, 0x00}); err != nil {
			t.Fatal(err)
		}
		for {
			op, _, err := tn.readWS()
			if err != nil {
				return // stream ended without serving the unmasked frame
			}
			if op == wsOpcodeBinary {
				t.Fatal("server answered an unmasked client frame")
			}
		}
	})

	refused := []struct {
		name     string
		hdr      map[string]string
		method   string
		protocol string
		want     int
	}{
		{"cross origin", connectHdr(map[string]string{"Origin": "https://evil.example"}), http.MethodConnect, "websocket", http.StatusForbidden},
		{"scheme mismatch origin", connectHdr(map[string]string{"Origin": "http://" + host}), http.MethodConnect, "websocket", http.StatusForbidden},
		{"unsupported subprotocol", map[string]string{"Sec-WebSocket-Version": "13", "Sec-WebSocket-Protocol": "grpc-ws.v2"}, http.MethodConnect, "websocket", http.StatusBadRequest},
		{"missing subprotocol", map[string]string{"Sec-WebSocket-Version": "13"}, http.MethodConnect, "websocket", http.StatusBadRequest},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			_, res := open(t, ts, tc.hdr)
			if res.status != tc.want {
				t.Errorf("got status %d (reset %v), want %d", res.status, res.reset, tc.want)
			}
		})
	}

	t.Run("connect without protocol", func(t *testing.T) {
		// The HTTP/2 layer resets a plain CONNECT that carries :path; if a
		// build lets it through, the handler must refuse it, not serve it.
		tn := openH2Tunnel(t, ts, connectHdr(nil), http.MethodConnect, "")
		res := tn.result()
		if !res.reset && res.status == http.StatusOK {
			t.Errorf("got status %d, want a reset or an error status", res.status)
		}
	})

	t.Run("require origin", func(t *testing.T) {
		strict := startXConnectServer(t, newSrv(WithRequireOrigin(true)), nil)
		_, res := open(t, strict, connectHdr(nil))
		if res.status != http.StatusForbidden {
			t.Errorf("got status %d, want 403", res.status)
		}
	})

	peer := &peerctx.Peer{Host: "app.example.com", Scheme: "https"}
	peerTests := []struct {
		name     string
		resolved bool
		origin   string // "" means the server's own URL
		want     int
	}{
		{"resolved peer allows the external origin", true, "https://app.example.com", http.StatusOK},
		{"resolved peer rejects the internal host", true, "", http.StatusForbidden},
		{"without the option the external origin is rejected", false, "https://app.example.com", http.StatusForbidden},
		{"without the option the request host is allowed", false, "", http.StatusOK},
	}
	for _, tc := range peerTests {
		t.Run(tc.name, func(t *testing.T) {
			var opts []ServerOption
			if tc.resolved {
				opts = append(opts, WithResolvedPeer())
			}
			s := startXConnectServer(t, newSrv(opts...), peer)
			origin := tc.origin
			if origin == "" {
				origin = s.URL
			}
			tn, res := open(t, s, connectHdr(map[string]string{"Origin": origin}))
			if res.status != tc.want {
				t.Fatalf("got status %d, want %d", res.status, tc.want)
			}
			if tc.want == http.StatusOK {
				unary(t, tn)
			}
		})
	}
}
