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
	"github.com/monstercameron/GoWebFrameWerks/bench/e2e/shared"
	"github.com/monstercameron/GoWebFrameWerks/bench/e2e/ui"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

func main() {
	distDir := flag.String("dist", "bench/e2e/dist", "path to dist directory")
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()

	pool := parallel.NewPool(shared.ParallelReg)
	defer func() { _ = pool.Close() }()

	a := ui.NewApp(app.WithParallel(pool))
	rpc.Handle(a, shared.Echo, func(_ context.Context, req shared.EchoReq) (shared.EchoRes, error) {
		return shared.EchoRes{Reply: "echo:" + req.Message}, nil
	})
	rpc.Handle(a, shared.SaveNote, func(_ context.Context, req shared.NoteReq) (shared.NoteRes, error) {
		return shared.NoteRes{Saved: req.Text, Bytes: len(req.Text)}, nil
	})

	distFS := os.DirFS(*distDir)
	pwaCfg := pwa.ServerConfig{
		Name:      "GoWebFrameWerks E2E",
		ShortName: "FWE2E",
		StartURL:  "/",
	}

	mainHandler := a.Handler(
		app.WithAssets(distFS),
		app.WithPWA(pwaCfg),
		app.WithPreWasmStreamSwap(),
	)
	coiHandler := a.Handler(
		app.WithAssets(distFS),
		app.WithPWA(pwaCfg),
		app.WithCrossOriginIsolation(),
	)

	rootHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/coi" {
			coiHandler.ServeHTTP(w, r)
			return
		}
		mainHandler.ServeHTTP(w, r)
	})

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}

	srv := &http.Server{
		Handler:           rootHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	fmt.Printf("E2E_SERVER_LISTENING=http://%s\n", ln.Addr().String())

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
