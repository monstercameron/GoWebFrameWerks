//go:build !js || !wasm

package grpcws

import (
	"encoding/hex"
	"testing"
)

func FuzzDecodeFrame(f *testing.F) {
	for _, seed := range []string{"00000001010000000000", "0102030402020000000200ff", "00000007030000000000", "0000000904000000000400000000", "0000000b05000000000400000001", "", "00000001010000000001"} {
		b, err := hex.DecodeString(seed)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = DecodeFrame(b, 1<<20) })
}
