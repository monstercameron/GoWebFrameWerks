package flags_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/flags"
)

func TestStaticProviderAndContext(t *testing.T) {
	// Without provider bound to context.
	bg := context.Background()
	if flags.Enabled(bg, "dark_nav") {
		t.Fatal("Enabled() without provider = true, want false")
	}
	if got := flags.Variant(bg, "cta"); got != "" {
		t.Fatalf("Variant() without provider = %q, want empty", got)
	}
	if snap := flags.Snapshot(bg); snap != nil {
		t.Fatalf("Snapshot() without provider = %v, want nil", snap)
	}

	bools := map[string]bool{"dark_nav": true, "beta": false}
	variants := map[string]string{"cta": "green"}
	p := flags.NewStatic(bools, variants)

	// Mutating caller maps must not affect StaticProvider.
	bools["dark_nav"] = false
	variants["cta"] = "red"

	ctx := flags.WithProvider(bg, p)
	if !flags.Enabled(ctx, "dark_nav") {
		t.Error("Enabled(dark_nav) = false, want true")
	}
	if flags.Enabled(ctx, "beta") {
		t.Error("Enabled(beta) = true, want false")
	}
	if flags.Enabled(ctx, "missing") {
		t.Error("Enabled(missing) = true, want false")
	}
	if got, want := flags.Variant(ctx, "cta"), "green"; got != want {
		t.Errorf("Variant(cta) = %q, want %q", got, want)
	}
	if got := flags.Variant(ctx, "missing"); got != "" {
		t.Errorf("Variant(missing) = %q, want empty", got)
	}

	snap := flags.Snapshot(ctx)
	if len(snap) != 2 || !snap["dark_nav"] || snap["beta"] {
		t.Fatalf("Snapshot() = %v, want dark_nav=true, beta=false", snap)
	}
	// Mutating Snapshot must not affect provider.
	snap["dark_nav"] = false
	if !flags.Enabled(ctx, "dark_nav") {
		t.Error("Snapshot mutation leaked into StaticProvider")
	}

	// Nil StaticProvider is safe.
	var nilStatic *flags.StaticProvider
	if nilStatic.Enabled(bg, "x") || nilStatic.Variant(bg, "x") != "" || nilStatic.Snapshot(bg) != nil {
		t.Error("nil StaticProvider returned non-zero values")
	}
}

func TestDeterministicBucket(t *testing.T) {
	b1 := flags.DeterministicBucket("user-42", "new_checkout")
	b2 := flags.DeterministicBucket("user-42", "new_checkout")
	if b1 != b2 {
		t.Fatalf("DeterministicBucket not deterministic: %d vs %d", b1, b2)
	}
	if b1 >= 100 {
		t.Fatalf("DeterministicBucket = %d, want < 100", b1)
	}

	// Separator prevents ("ab","c") == ("a","bc") collision.
	if flags.DeterministicBucket("ab", "c") == flags.DeterministicBucket("a", "bc") {
		t.Error("separator failed to distinguish ('ab','c') from ('a','bc')")
	}

	// Sanity distribution across 1000 users: all buckets in [0, 99] and non-degenerate.
	seen := make(map[uint32]bool, 100)
	for i := 0; i < 1000; i++ {
		b := flags.DeterministicBucket("user-"+strconv.Itoa(i), "rollout")
		if b >= 100 {
			t.Fatalf("bucket %d out of range [0, 99]", b)
		}
		seen[b] = true
	}
	if len(seen) < 80 {
		t.Errorf("poor bucket spread across 1000 users: only %d distinct buckets", len(seen))
	}
}
