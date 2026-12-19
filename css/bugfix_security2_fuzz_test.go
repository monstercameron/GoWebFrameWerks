//go:build !js || !wasm

package css

import "testing"

func FuzzBugfixSec2BindProp(f *testing.F) {
	for _, seed := range []string{"a<b", "</x", "</style", "x\\y", "a;b", "10px", "<\\/"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, val string) {
		if ValidateCSSValue(val) != nil {
			return
		}
		bugfixSec2BindAndSink(t, val)
	})
}
