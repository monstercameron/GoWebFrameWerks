package devserver

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestProxyKeepsAStreamThatStartsBeforeTheBodyEnds has the app answer before it
// has read the whole request, as a stream handler does. The response must reach
// the client and the upload must continue; otherwise the proxy drops the
// upstream connection, and with it the stream.
func TestProxyKeepsAStreamThatStartsBeforeTheBodyEnds(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			t.Error(err)
		}
		first := make([]byte, 1)
		_, _ = io.ReadFull(r.Body, first)
		_, _ = io.WriteString(w, "started\n")
		w.(http.Flusher).Flush()
		rest, err := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, "rest="+string(rest)+"\n")
		if err != nil {
			t.Errorf("app: read the rest of the body: %v", err)
		}
	}))
	defer app.Close()
	proxy := httptest.NewServer(newAppProxyHandler(func() string { return app.URL }, nil, t.TempDir(), "", "", "", "", false, false, ""))
	defer proxy.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	send := func(s string) {
		t.Helper()
		if _, err := io.WriteString(conn, s); err != nil {
			t.Fatal(err)
		}
	}
	send("POST /_fw/rpc/ticks HTTP/1.1\r\nHost: x\r\nContent-Length: 3\r\n\r\na")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no response before the body ended: %v", err)
	}
	defer resp.Body.Close()
	body := bufio.NewReader(resp.Body)
	if line, err := body.ReadString('\n'); err != nil || line != "started\n" {
		t.Fatalf("first line = %q, %v", line, err)
	}
	send("bc")
	if line, err := body.ReadString('\n'); err != nil || line != "rest=bc\n" {
		t.Fatalf("second line = %q, %v, want the stream to go on", line, err)
	}
}
