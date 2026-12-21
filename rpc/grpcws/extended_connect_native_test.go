//go:build !js || !wasm

package grpcws

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestExtendedConnectWebSocket(t *testing.T) {
	if os.Getenv("FW_TEST_EXTENDED_CONNECT") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExtendedConnectWebSocket$")
		cmd.Env = replaceTestEnv(os.Environ(), "FW_TEST_EXTENDED_CONNECT", "1")
		cmd.Env = replaceTestEnv(cmd.Env, "GODEBUG", "http2xconnect=1")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Run(); err != nil {
			t.Fatalf("extended CONNECT subprocess: %v\n%s", err, output.String())
		}
		return
	}

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := acceptWebSocket(w, r, nil, true, DefaultMaxMessageBytes)
		if err != nil {
			t.Errorf("acceptWebSocket: %v", err)
			return
		}
		defer conn.Close()
		msg, err := conn.Recv()
		if err != nil {
			t.Errorf("receive WebSocket frame: %v", err)
			return
		}
		if err := conn.Send(msg); err != nil {
			t.Errorf("send WebSocket frame: %v", err)
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)

	authority := strings.TrimPrefix(server.URL, "https://")
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	conn, err := tls.Dial("tcp", authority, &tls.Config{RootCAs: roots, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if got := conn.ConnectionState().NegotiatedProtocol; got != "h2" {
		t.Fatalf("negotiated protocol = %q, want h2", got)
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	if _, err := rw.WriteString("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := writeH2Frame(rw, 4, 0, 0, nil); err != nil { // SETTINGS
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.typ == 4 && frame.flags&1 == 0 { // acknowledge peer SETTINGS
			if err := writeH2Frame(rw, 4, 1, 0, nil); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := writeH2Frame(rw, 1, 4, 1, extendedConnectHeaders(authority)); err != nil { // HEADERS, END_HEADERS
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.streamID == 1 && frame.typ == 1 {
			break
		}
	}
	if err := writeH2Frame(rw, 0, 0, 1, maskedWebSocketFrame([]byte("through h2"))); err != nil { // DATA
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.streamID != 1 || frame.typ != 0 || len(frame.payload) == 0 {
			continue
		}
		if len(frame.payload) < 2 || frame.payload[0] != 0x82 || int(frame.payload[1]&0x7f) != len(frame.payload)-2 || string(frame.payload[2:]) != "through h2" {
			t.Fatalf("extended CONNECT DATA = %x, want an echoed binary WebSocket frame", frame.payload)
		}
		return
	}
}

func TestExtendedConnectDrain(t *testing.T) {
	if os.Getenv("FW_TEST_EXTENDED_CONNECT_DRAIN") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExtendedConnectDrain$")
		cmd.Env = replaceTestEnv(os.Environ(), "FW_TEST_EXTENDED_CONNECT_DRAIN", "1")
		cmd.Env = replaceTestEnv(cmd.Env, "GODEBUG", "http2xconnect=1")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Run(); err != nil {
			t.Fatalf("extended CONNECT drain subprocess: %v\n%s", err, output.String())
		}
		return
	}

	srv := NewServer()
	server := httptest.NewUnstartedServer(srv)
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	conn, rw := dialExtendedConnectForTest(t, server)
	t.Cleanup(func() { _ = conn.Close() })
	if err := srv.Drain(t.Context()); err != nil {
		t.Fatalf("Drain = %v, want nil", err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.streamID == 1 && frame.typ == 0 && len(frame.payload) >= 2 && frame.payload[0] == 0x88 {
			return
		}
	}
}

func TestExtendedConnectProxyDrain(t *testing.T) {
	if os.Getenv("FW_TEST_EXTENDED_CONNECT_PROXY_DRAIN") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExtendedConnectProxyDrain$")
		cmd.Env = replaceTestEnv(os.Environ(), "FW_TEST_EXTENDED_CONNECT_PROXY_DRAIN", "1")
		cmd.Env = replaceTestEnv(cmd.Env, "GODEBUG", "http2xconnect=1")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Run(); err != nil {
			t.Fatalf("extended CONNECT proxy drain subprocess: %v\n%s", err, output.String())
		}
		return
	}

	proxy := NewDrainableUpstreamProxy("https://127.0.0.1:1", nil)
	server := httptest.NewUnstartedServer(proxy)
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	conn, rw := dialExtendedConnectForTest(t, server)
	t.Cleanup(func() { _ = conn.Close() })
	if err := proxy.Drain(t.Context()); err != nil {
		t.Fatalf("Drain = %v, want nil", err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.streamID == 1 && frame.typ == 0 && len(frame.payload) >= 2 && frame.payload[0] == 0x88 {
			return
		}
	}
}

func dialExtendedConnectForTest(t *testing.T, server *httptest.Server) (*tls.Conn, *bufio.ReadWriter) {
	t.Helper()
	authority := strings.TrimPrefix(server.URL, "https://")
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	conn, err := tls.Dial("tcp", authority, &tls.Config{RootCAs: roots, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	if _, err := rw.WriteString("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := writeH2Frame(rw, 4, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.typ == 4 && frame.flags&1 == 0 {
			if err := writeH2Frame(rw, 4, 1, 0, nil); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := writeH2Frame(rw, 1, 4, 1, extendedConnectHeaders(authority)); err != nil {
		t.Fatal(err)
	}
	if err := rw.Flush(); err != nil {
		t.Fatal(err)
	}
	for {
		frame, err := readH2Frame(rw)
		if err != nil {
			t.Fatal(err)
		}
		if frame.streamID == 1 && frame.typ == 1 {
			return conn, rw
		}
	}
}

type h2TestFrame struct {
	typ, flags byte
	streamID   uint32
	payload    []byte
}

func readH2Frame(r io.Reader) (h2TestFrame, error) {
	var header [9]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return h2TestFrame{}, err
	}
	n := int(header[0])<<16 | int(header[1])<<8 | int(header[2])
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return h2TestFrame{}, err
	}
	return h2TestFrame{typ: header[3], flags: header[4], streamID: binary.BigEndian.Uint32(header[5:]) & 0x7fffffff, payload: payload}, nil
}

func writeH2Frame(w io.Writer, typ, flags byte, streamID uint32, payload []byte) error {
	var header [9]byte
	header[0], header[1], header[2] = byte(len(payload)>>16), byte(len(payload)>>8), byte(len(payload))
	header[3], header[4] = typ, flags
	binary.BigEndian.PutUint32(header[5:], streamID)
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func extendedConnectHeaders(authority string) []byte {
	var b []byte
	b = append(b, 0x02) // indexed name :method
	b = appendHPACKString(b, "CONNECT")
	b = append(b, 0x00) // literal name and value without indexing
	b = appendHPACKString(b, ":protocol")
	b = appendHPACKString(b, "websocket")
	b = append(b, 0x87) // indexed :scheme https
	b = append(b, 0x01) // indexed name :authority
	b = appendHPACKString(b, authority)
	b = append(b, 0x04) // indexed name :path
	b = appendHPACKString(b, "/ws")
	for _, header := range [][2]string{
		{"origin", "https://" + authority},
		{"sec-websocket-version", "13"},
		{"sec-websocket-protocol", Subprotocol},
	} {
		b = append(b, 0x00) // literal name and value without indexing
		b = appendHPACKString(b, header[0])
		b = appendHPACKString(b, header[1])
	}
	return b
}

func appendHPACKString(dst []byte, value string) []byte {
	dst = append(dst, byte(len(value))) // Huffman bit clear; values fit one length byte.
	return append(dst, value...)
}

func maskedWebSocketFrame(payload []byte) []byte {
	mask := [4]byte{1, 2, 3, 4}
	frame := []byte{0x82, 0x80 | byte(len(payload)), mask[0], mask[1], mask[2], mask[3]}
	for i, b := range payload {
		frame = append(frame, b^mask[i%len(mask)])
	}
	return frame
}

func replaceTestEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	prefix := key + "="
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}
