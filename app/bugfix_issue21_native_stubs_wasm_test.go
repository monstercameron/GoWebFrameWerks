//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// Issue #21 APP-05: native-only app exports need js/wasm counterparts with the
// same signatures so shared code compiles on both targets.

func TestBugfixIssue21AfterRunsOnWasm(t *testing.T) {
	var got context.Context
	After(context.Background(), func(c context.Context) { got = c })
	if got == nil {
		t.Fatal("After did not run fn on js/wasm")
	}
	After(context.Background(), nil)
}

func TestBugfixIssue21CacheComponentRendersDirectlyOnWasm(t *testing.T) {
	calls := 0
	node := CacheComponent(context.Background(), "k", func(context.Context) h.Node {
		calls++
		return h.T("x")
	}, CacheTTL(0), CachePublic())
	if node == nil || calls != 1 {
		t.Fatalf("CacheComponent rendered %d times, want 1", calls)
	}
	if got := CacheComponent(context.Background(), "k", nil); got == nil {
		t.Fatal("CacheComponent with nil render returned nil node")
	}
}

func TestBugfixIssue21ComponentCacheNoOpOnWasm(t *testing.T) {
	c := NewComponentCache(4)
	ctx := WithComponentCache(context.Background(), c)
	if _, ok := ComponentCacheFromContext(ctx); ok {
		t.Fatal("ComponentCacheFromContext reported a cache on js/wasm")
	}
	if n := RevalidateTag(ctx, "a"); n != 0 {
		t.Fatalf("RevalidateTag got %d, want 0", n)
	}
	if s := c.Stats(); s != (ComponentCacheStats{}) {
		t.Fatalf("Stats got %+v, want zero", s)
	}
}
