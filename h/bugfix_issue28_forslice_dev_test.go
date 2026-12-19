//go:build !production

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue28ForSliceDevDupPanicNamesForSlice checks that the dev panic
// for a duplicate h.ForSlice key names h.ForSlice, not rx.KeyedList.
func TestBugfixIssue28ForSliceDevDupPanicNamesForSlice(t *testing.T) {
	type row struct{ ID int }
	sig := rx.NewEqual([]row{{1}, {1}}, nil)
	node := h.ForSlice(sig.Get, func(r row) int { return r.ID }, func(a, b row) bool { return a == b },
		func(_ context.Context, _ rx.Read[row], _ rx.Read[int]) h.Node {
			return h.T("x")
		}).(*view.ForNode)

	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok {
			t.Fatalf("got panic %v (%T), want error", r, r)
		}
		if code, _ := errcode.CodeOf(err); code != errcode.RXDupKey {
			t.Fatalf("got code %q, want %q", code, errcode.RXDupKey)
		}
		if msg := err.Error(); !strings.Contains(msg, "h.ForSlice") || strings.Contains(msg, "rx.KeyedList") {
			t.Fatalf("got %q, want message naming h.ForSlice and not rx.KeyedList", msg)
		}
	}()
	_ = node.Rows(rx.Untracked())
	t.Fatal("expected duplicate-key panic, got none")
}
