//go:build !js || !wasm

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/bench/hydration"
)

func main() {
	distDir := flag.String("dist", "", "path to built dist directory")
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()

	if *distDir == "" {
		log.Fatal("-dist flag is required")
	}

	a := hydration.NewApp()
	handler := a.Handler(
		app.WithAssets(os.DirFS(*distDir)),
		app.WithSSRMode(app.SSRBuffered),
	)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	fmt.Printf("HYDRATION_SERVER_LISTENING=http://%s\n", ln.Addr().String())

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	case err := <-errCh:
		if err != nil {
			log.Fatalf("serve error: %v", err)
		}
	}
}
