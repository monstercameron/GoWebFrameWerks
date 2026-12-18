//go:build js && wasm

package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/bench/e2e/shared"
	"github.com/monstercameron/GoWebFrameWerks/bench/e2e/ui"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

func main() {
	pool := parallel.NewPool(shared.ParallelReg, parallel.WithMaxWorkers(2))
	defer func() { _ = pool.Close() }()

	a := ui.NewApp(
		app.WithParallel(pool),
		app.WithOnError(func(_ context.Context, err error) {
			println("FW_ON_ERROR:", err.Error())
		}),
	)
	_ = a.Mount("#app")
}
