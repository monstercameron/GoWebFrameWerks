//go:build !js || !wasm

package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type fixedBootCodec struct{ rx.Codec }

func TestBootCodecDefaultsToRPCRegistry(t *testing.T) {
	withRPC := New(router.New(), WithRPC(rpc.NewRegistry()))
	if withRPC.bootCodec == nil {
		t.Fatal("WithRPC left bootCodec nil; loaders would re-run on hydration")
	}

	plain := New(router.New())
	if plain.bootCodec != nil {
		t.Fatalf("app without WithRPC got bootCodec %T, want nil", plain.bootCodec)
	}
}

func TestBootCodecExplicitOptionWins(t *testing.T) {
	explicit := fixedBootCodec{rpc.JSONCodec()}
	for name, opts := range map[string][]Option{
		"before_rpc": {WithBootCodec(explicit), WithRPC(rpc.NewRegistry())},
		"after_rpc":  {WithRPC(rpc.NewRegistry()), WithBootCodec(explicit)},
	} {
		t.Run(name, func(t *testing.T) {
			a := New(router.New(), opts...)
			if a.bootCodec != (rx.Codec)(explicit) {
				t.Fatalf("bootCodec got %T, want the explicit codec", a.bootCodec)
			}
		})
	}
}

func TestJSONCodecRoundTrips(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	codec := rpc.JSONCodec()
	raw, err := codec.Marshal(payload{Name: "ada"})
	if err != nil {
		t.Fatalf("Marshal error: %v", err)
	}
	var got payload
	if err := codec.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}
	if got.Name != "ada" {
		t.Fatalf("round trip got %+v, want name ada", got)
	}
}
