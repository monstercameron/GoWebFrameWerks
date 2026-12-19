//go:build !js || !wasm

package rpc

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue9OptimisticNonTopRollbackRebases covers #9 item 9: rolling back
// a non-top optimistic patch must remove its effect from the visible value, and
// the patches above it must be recomputed on the patch below.
func TestBugfixIssue9OptimisticNonTopRollbackRebases(t *testing.T) {
	reg := NewRegistry()
	listTasks := Query[struct{}, []string](reg, "bugfix9.rebase.list")
	cache := NewQueryCache()
	ctx, _ := newQueryMutationTestCtx(t, cache, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
		*(outPtr.(*[]string)) = []string{"a"}
		return nil
	})

	q := UseQueryStatic(ctx, listTasks, struct{}{})
	waitForCondition(t, "initial ready", func() bool {
		return q.IsReady(rx.Untracked())
	})

	appendItem := func(item string) func(cur []string) []string {
		return func(cur []string) []string { return append(slices.Clone(cur), item) }
	}
	rb := q.SetOptimistic(appendItem("b"))
	rc := q.SetOptimistic(appendItem("c"))
	rd := q.SetOptimistic(appendItem("d"))

	rc()
	if got := q.Value(rx.Untracked()); !slices.Equal(got, []string{"a", "b", "d"}) {
		t.Fatalf("after rolling back the middle patch = %v, want [a b d] (the rolled-back c removed, d kept)", got)
	}

	rd()
	if got := q.Value(rx.Untracked()); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("after rolling back the top patch = %v, want [a b]", got)
	}

	rb()
	if got := q.Value(rx.Untracked()); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("after all rollbacks = %v, want [a]", got)
	}
}
