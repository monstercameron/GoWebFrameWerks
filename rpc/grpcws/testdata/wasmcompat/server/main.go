// Command server is the grpc-ws.v1 fixture used by the previous-release Wasm
// compatibility test. The test builds it from the current tree and from the
// previous release tag, prints its tunnel URL, and then drives the /ctl
// endpoints: wait for a browser-style cancel, wait for a held call to start,
// and drain while that call is in flight.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

const (
	echoPath  = "/compat.Service/Echo"
	ticksPath = "/compat.Service/Ticks"
	holdPath  = "/compat.Service/Hold"
)

func main() {
	canceled := make(chan struct{}, 1)
	holdReady := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once

	srv := grpcws.NewServer(grpcws.WithRequireOrigin(false))
	grpcws.RegisterUnary(srv, echoPath, grpcws.StringCodec{}, grpcws.StringCodec{}, func(_ context.Context, in string) (string, error) {
		return "echo:" + in, nil
	})
	// Ticks reports the first message and then blocks until the client resets
	// the stream, which must cancel the handler context.
	grpcws.RegisterServerStream(srv, ticksPath, grpcws.StringCodec{}, grpcws.StringCodec{}, func(ctx context.Context, _ string, w *grpcws.ServerStreamWriter[string]) error {
		if err := w.Send("ready"); err != nil {
			return err
		}
		<-ctx.Done()
		select {
		case canceled <- struct{}{}:
		default:
		}
		return nil
	})
	// Hold keeps one call in flight until the drain has begun refusing new
	// upgrades, then finishes it. Drain must let it complete.
	grpcws.RegisterServerStream(srv, holdPath, grpcws.StringCodec{}, grpcws.StringCodec{}, func(ctx context.Context, _ string, w *grpcws.ServerStreamWriter[string]) error {
		if err := w.Send("ready"); err != nil {
			return err
		}
		select {
		case holdReady <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return w.Send("done")
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fail(err)
	}
	wsURL := "ws://" + listener.Addr().String() + "/_fw/grpc-ws"
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", srv)
	mux.HandleFunc("GET /ctl/canceled", func(w http.ResponseWriter, r *http.Request) {
		if !waitFor(r.Context(), canceled, 20*time.Second) {
			http.Error(w, "cancel not observed", http.StatusGatewayTimeout)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /ctl/hold-ready", func(w http.ResponseWriter, r *http.Request) {
		if !waitFor(r.Context(), holdReady, 20*time.Second) {
			http.Error(w, "hold call did not start", http.StatusGatewayTimeout)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /ctl/drain", func(w http.ResponseWriter, r *http.Request) {
		drainErr := make(chan error, 1)
		go func() { drainErr <- srv.Drain(context.Background()) }()
		refused := waitRefused(wsURL, 15*time.Second)
		releaseOnce.Do(func() { close(release) })
		var drained error
		select {
		case drained = <-drainErr:
		case <-time.After(30 * time.Second):
			drained = fmt.Errorf("drain did not return")
		}
		out := map[string]any{"refusedDuringDrain": refused, "drainError": ""}
		if drained != nil {
			out["drainError"] = drained.Error()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})

	fmt.Printf("READY %s\n", wsURL)
	if err := http.Serve(listener, mux); err != nil {
		fail(err)
	}
}

// waitFor reports whether ch delivered a value before the deadline or the
// request ended.
func waitFor(ctx context.Context, ch <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

// waitRefused dials until the server rejects a new WebSocket, which is how the
// drain state is observed from outside the process.
func waitRefused(wsURL string, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c, err := grpcws.Dial(ctx, wsURL)
		cancel()
		if err != nil {
			return true
		}
		_ = c.Close()
	}
	return false
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
