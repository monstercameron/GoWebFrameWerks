//go:build !js || !wasm

package device

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// PrintWithOptions opens the browser's print window for the page, once pending
// renders are on it. See the js/wasm build for the behaviour in a browser.
//
// Native builds have no print window, so it returns ErrUnavailable. With a Mock
// in ctx it applies pending updates, records opts in Mock.Prints, calls
// Mock.OnPrint and returns Mock.PrintErr.
func PrintWithOptions(ctx context.Context, opts PrintOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	rx.FlushMicrotasks(ctx)
	rx.Flush(ctx)

	m.mu.Lock()
	err, onPrint := m.PrintErr, m.OnPrint
	if err == nil {
		m.Prints = append(m.Prints, opts)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if onPrint != nil {
		onPrint(opts)
	}
	return ctx.Err()
}
