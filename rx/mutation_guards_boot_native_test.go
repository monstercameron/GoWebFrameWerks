//go:build !js || !wasm

package rx

import "testing"

type bootTestCodec struct{}

func (bootTestCodec) Marshal(any) ([]byte, error) { return []byte("c"), nil }
func (bootTestCodec) Unmarshal([]byte, any) error { return nil }

type bootTestTyped struct{}

func (bootTestTyped) Encode(int) ([]byte, error) { return []byte("t"), nil }
func (bootTestTyped) Decode([]byte) (int, error) { return 0, nil }

// TestBootEncoder pins which resource configurations get a boot encoder.
func TestBootEncoder(t *testing.T) {
	tests := []struct {
		name string
		cfg  resourceConfig[int]
		want bool
	}{
		{"no key, typed codec", resourceConfig[int]{typedCodec: bootTestTyped{}}, false},
		{"no key, codec", resourceConfig[int]{codec: bootTestCodec{}}, false},
		{"key, no codec", resourceConfig[int]{key: "k"}, false},
		{"key, typed codec", resourceConfig[int]{key: "k", typedCodec: bootTestTyped{}}, true},
		{"key, codec", resourceConfig[int]{key: "k", codec: bootTestCodec{}}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			enc := bootEncoder(&tc.cfg)
			if got := enc != nil; got != tc.want {
				t.Fatalf("bootEncoder != nil is %v, want %v", got, tc.want)
			}
			if enc == nil {
				return
			}
			raw, err := enc(1)
			if err != nil || len(raw) != 1 {
				t.Errorf("encode = (%q, %v), want one byte and nil error", raw, err)
			}
		})
	}
}
