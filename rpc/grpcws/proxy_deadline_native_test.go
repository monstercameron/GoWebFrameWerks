//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestProxyStreamContextTrailers(t *testing.T) {
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	near, cancelNear := context.WithTimeout(context.Background(), deadlineSlack/2)
	defer cancelNear()
	far, cancelFar := context.WithTimeout(context.Background(), time.Hour)
	defer cancelFar()
	live, cancelLive := context.WithCancel(context.Background())
	defer cancelLive()
	reset := errors.New("stream error: CANCEL; received from peer")

	tests := []struct {
		name     string
		ctx      context.Context
		err      error
		wantCode Code
		wantOK   bool
	}{
		{name: "expired deadline", ctx: expired, err: reset, wantCode: DeadlineExceeded, wantOK: true},
		{name: "expired deadline without error", ctx: expired, wantCode: DeadlineExceeded, wantOK: true},
		{name: "client cancel", ctx: canceled, err: reset, wantCode: Canceled, wantOK: true},
		{name: "upstream reset just before the deadline", ctx: near, err: reset, wantCode: DeadlineExceeded, wantOK: true},
		{name: "near deadline without error", ctx: near},
		{name: "upstream failure far from the deadline", ctx: far, err: reset},
		{name: "upstream failure with no deadline", ctx: live, err: reset},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ps := &proxyStream{ctx: tc.ctx}
			tp, ok := ps.contextTrailers(tc.err)
			if ok != tc.wantOK || (ok && tp.Code != tc.wantCode) {
				t.Fatalf("got %v, %v, want %v, %v", tp.Code, ok, tc.wantCode, tc.wantOK)
			}
		})
	}
}

// TestProxyUpstreamResetNearDeadline forces the interop race: the upstream
// resets the stream a moment before the proxy's own timer fires. The reset must
// not read as Unavailable when the call's deadline is that close, and must
// still read as Unavailable when it is not.
func TestProxyUpstreamResetNearDeadline(t *testing.T) {
	upstream := startH2C(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	wsURL, _ := startTunnel(t, NewUpstreamProxy(upstream, nil))

	tests := []struct {
		name       string
		deadlineMs int64
		want       Code
	}{
		{name: "deadline about to expire", deadlineMs: 20, want: DeadlineExceeded},
		{name: "deadline far away", deadlineMs: 600000, want: Unavailable},
		{name: "no deadline", want: Unavailable},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := dialE2E(t, wsURL)
			op, err := EncodeOpenPayload(OpenPayload{Method: "/pkg.Reset/Call", DeadlineMs: tc.deadlineMs})
			if err != nil {
				t.Fatal(err)
			}
			id := uint32(i*2 + 1)
			c.send(Frame{StreamID: id, Type: FrameOpen, Payload: op})
			if got := c.trailers(id).Code; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
