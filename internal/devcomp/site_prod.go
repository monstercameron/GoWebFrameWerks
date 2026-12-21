//go:build !fwdev

package devcomp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// intern and record are never reached outside -tags fwdev, where New returns
// nil first. record stands here so that production builds need no stub file in
// package rxinternal, which would add to the binary's line tables.
func intern(string, string, any) *Fn { return nil }

func record(context.Context, devhook.ComponentMeta) uint64 { return 0 }
