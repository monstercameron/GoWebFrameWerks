package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// Expose registers a panic-contained Go callback on the browser global object
// (and window.__FW_EXPOSED__[name] for browser test harnesses such as
// `fw test --browser`) scoped to ctx's rx.Owner and cancellation lifecycle.
//
// Any panic inside fn is recovered and routed to rx.Owner.ReportError /
// app.WithOnError instead of crashing the Go WebAssembly runtime. Use
// interop.ArgString, interop.ArgInt, interop.ArgFloat, and interop.ArgBool to
// read JavaScript arguments without type-mismatch panics.
func Expose(ctx context.Context, name string, fn func(args []any) any) (release func()) {
	return interop.ExposeFunc(ctx, name, fn)
}
