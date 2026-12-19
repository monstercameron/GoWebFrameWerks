//go:build !js || !wasm

package main

import (
	"log/slog"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/07-animations-flip-virtual"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	a := motion.NewApp()
	handler := a.Handler(
		app.WithAssets(assets.MustOpen("examples/07-animations-flip-virtual")),
		app.WithLogger(logger),
		app.WithHealthChecks("/healthz", "/readyz"),
	)

	logger.Info("starting example 07 server", "addr", addr)
	if err := app.ListenAndServe(addr, handler); err != nil {
		logger.Error("server exited", "err", err)
		os.Exit(1)
	}
}
