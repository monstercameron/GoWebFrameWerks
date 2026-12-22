//go:build !js || !wasm

// Command streamcancel is the cancelled-stream consumer for the downstream lane.
// It serves a page that opens a grpc-ws.v1 server stream from the browser and
// resets it after the first message. The server records whether the backend
// stream's context ended, and /ctl/canceled reports that. The lane's browser
// driver checks it with -scenario cancel.
//
// Usage: streamcancel -addr 127.0.0.1:18090
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

//go:embed page.html
var page []byte

const ticksPath = "/downstream.Stream/Ticks"

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	wait := flag.Duration("wait", 15*time.Second, "how long /ctl/canceled waits for the server to see the cancel")
	flag.Parse()

	canceled := make(chan struct{})
	var once sync.Once

	srv := grpcws.NewServer()
	grpcws.RegisterServerStream(srv, ticksPath, grpcws.StringCodec{}, grpcws.StringCodec{},
		func(ctx context.Context, _ string, w *grpcws.ServerStreamWriter[string]) error {
			if err := w.Send("ready"); err != nil {
				return err
			}
			<-ctx.Done()
			once.Do(func() { close(canceled) })
			return ctx.Err()
		})

	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", srv)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("/ctl/canceled", func(w http.ResponseWriter, r *http.Request) {
		timer := time.NewTimer(*wait)
		defer timer.Stop()
		seen := false
		select {
		case <-canceled:
			seen = true
		case <-timer.C:
		case <-r.Context().Done():
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"canceled": seen})
	})

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("READY http://%s\n", ln.Addr())
	log.Fatal(http.Serve(ln, mux))
}
