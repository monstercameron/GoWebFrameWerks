package h_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestIssue28DeferLoadPanicIsCodedError pins issue #28 H-10: a panic inside
// Options.Load must not crash the process. It must reach the Error fallback as
// a coded FW-CONC-PANIC error, the same way a returned load error does.
func TestIssue28DeferLoadPanicIsCodedError(t *testing.T) {
	tests := []struct {
		name  string
		panic any
	}{
		{name: "string panic", panic: "load boom"},
		{name: "error panic", panic: issue28DeferErrString("load error boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, owner := rx.NewRootContext(context.Background())
				defer owner.Dispose()

				node := h.Defer(ctx, h.DeferOptions{
					Trigger:     h.DeferImmediate,
					Placeholder: h.T("placeholder"),
					Loading:     h.T("loading"),
					Load: func(context.Context) error {
						panic(tc.panic)
					},
					Error: func(err error) h.Node {
						code, _ := errcode.CodeOf(err)
						return h.T("code:" + string(code))
					},
				}, func(context.Context) h.Node {
					return h.T("should-not-render")
				})

				_, sw, mounts, _ := inspectDefer(t, node)
				for _, mh := range mounts {
					mh.Fn(ctx, nil)
				}

				waitUntil(t, 500*time.Millisecond, func() bool {
					return evalSwitchText(t, ctx, sw) == "code:FW-CONC-PANIC"
				}, "load panic did not reach the Error fallback as FW-CONC-PANIC")
			})
		})
	}
}

// issue28DeferErrString is a plain error value used as a panic payload.
type issue28DeferErrString string

func (e issue28DeferErrString) Error() string { return string(e) }
