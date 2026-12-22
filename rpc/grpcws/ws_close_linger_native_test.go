//go:build !js || !wasm

package grpcws

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

// TestCloseCodeSurvivesUnreadPeerData closes a socket whose peer has sent data
// nobody read. An immediate TCP close would reset the connection: the peer's
// next write fails, and depending on the system the close frame it has not read
// yet is lost.
func TestCloseCodeSurvivesUnreadPeerData(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peer, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(make([]byte, 32<<10)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}

	ws := newWSFrameConn(conn, nil, false, 0)
	if err := ws.closeWithCode(1008, "session no longer authorized"); err != nil {
		t.Fatalf("closeWithCode: %v", err)
	}
	if err := ws.Send([]byte("late")); err == nil {
		t.Error("Send after close succeeded, want an error")
	}

	_ = peer.SetReadDeadline(time.Now().Add(10 * time.Second))
	got, err := io.ReadAll(peer)
	if err != nil {
		t.Fatalf("peer read: %v, want the close frame and EOF", err)
	}
	if len(got) < 4 || got[0] != 0x80|wsOpcodeClose || binary.BigEndian.Uint16(got[2:4]) != 1008 {
		t.Fatalf("peer read % x, want a 1008 close frame", got)
	}
}

// TestRecvStopsAfterCloseCode proves that a frame that arrives while the socket
// is lingering is not handed to the caller.
func TestRecvStopsAfterCloseCode(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peer, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	client := newWSFrameConn(peer, nil, true, 0)
	for range 64 {
		if err := client.Send([]byte("queued")); err != nil {
			t.Fatal(err)
		}
	}
	ws := newWSFrameConn(conn, nil, false, 0)
	if _, err := ws.Recv(); err != nil {
		t.Fatalf("first Recv: %v", err)
	}
	if err := ws.closeWithCode(1002, "bad"); err != nil {
		t.Fatal(err)
	}
	if msg, err := ws.Recv(); err == nil {
		t.Fatalf("Recv after close returned %q, want an error", msg)
	}
	_ = peer.Close()
}
