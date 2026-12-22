//go:build js && wasm

package device

import (
	"context"
	"time"
)

// ErrPrintWhileRendering exposes errPrintWhileRendering to the external tests.
var ErrPrintWhileRendering = errPrintWhileRendering

// PrintWithTiming is PrintWithOptions with its waits chosen by the test.
func PrintWithTiming(ctx context.Context, opts PrintOptions, render, open, closed time.Duration) error {
	return printPage(ctx, opts, printTiming{render: render, open: open, closed: closed})
}
