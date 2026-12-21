//go:build !js || !wasm

package devcomp

import "testing"

func TestTaggingFollowsTagEnv(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{value: "", want: false},
		{value: "0", want: false},
		{value: "true", want: false},
		{value: "1", want: true},
	}
	for _, tc := range tests {
		t.Run("value="+tc.value, func(t *testing.T) {
			t.Setenv(TagEnv, tc.value)
			previous := tagState.Swap(tagUnread)
			t.Cleanup(func() { tagState.Store(previous) })
			if got := tagging(); got != tc.want {
				t.Errorf("tagging() = %v with %s=%q, want %v", got, TagEnv, tc.value, tc.want)
			}
			// The first answer is kept.
			t.Setenv(TagEnv, "1")
			if got := tagging(); got != tc.want {
				t.Errorf("tagging() = %v after the variable changed, want the cached %v", got, tc.want)
			}
		})
	}
}

func TestSetTaggingRestores(t *testing.T) {
	previous := tagState.Swap(tagOff)
	t.Cleanup(func() { tagState.Store(previous) })

	restore := SetTagging(true)
	if !tagging() {
		t.Errorf("tagging() = false after SetTagging(true)")
	}
	restore()
	if tagging() {
		t.Errorf("tagging() = true after restore, want the previous false")
	}
}
