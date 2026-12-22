//go:build !js || !wasm

package rx

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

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

// TestKeepOnErrorSendsNoBootValue checks that a server never sends a kept value
// as if it were a fresh one: the browser has no way to learn that the load failed.
func TestKeepOnErrorSendsNoBootValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := NewRootContext(context.Background())
		defer root.Dispose()
		root.Runtime().enableBootRecording()
		var fail error
		res := NewResource(ctx, func(context.Context) (int, error) { return 1, fail },
			WithKey[int]("k"), WithTypedCodec[int](bootTestTyped{}), WithKeepOnError[int]())
		synctest.Wait()
		if got := string(root.Runtime().drainBootRecords()["k"]); got != "t" {
			t.Fatalf("boot value after a load got %q, want %q", got, "t")
		}
		res.Refetch()
		synctest.Wait()
		fail = errors.New("load failed")
		res.Refetch()
		synctest.Wait()
		if _, ok := res.Data(Untracked()); !ok {
			t.Fatal("Data after the failure got no value, want the kept one")
		}
		if got, ok := root.Runtime().drainBootRecords()["k"]; ok {
			t.Fatalf("boot value after a failure got %q, want none", got)
		}
	})
}
