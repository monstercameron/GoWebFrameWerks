package builder

import "testing"

func TestWasmWarnLimitFollowsBudget(t *testing.T) {
	if got := wasmWarnLimit(0); got != largeWasmWarningBytes {
		t.Fatalf("no budget: limit = %d, want %d", got, largeWasmWarningBytes)
	}
	if got := wasmWarnLimit(1 << 20); got != 1<<20 {
		t.Fatalf("budget 1 MiB: limit = %d, want %d", got, 1<<20)
	}
}
