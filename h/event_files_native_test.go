//go:build !js || !wasm

package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type fixtureFiles []view.EventFileData

func (f fixtureFiles) EventFileList() []view.EventFileData { return f }

func TestEventFilesNative(t *testing.T) {
	two := fixtureFiles{
		{Name: "a.txt", Type: "text/plain", Size: 2, Data: []byte("hi")},
		{Name: "ü", Size: 0},
	}
	tests := []struct {
		name string
		raw  any
		want int
	}{
		{name: "nil payload", raw: nil, want: 0},
		{name: "not a provider", raw: "x", want: 0},
		{name: "empty provider", raw: fixtureFiles{}, want: 0},
		{name: "ordered files", raw: two, want: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := h.NewEvent(view.EventData{RawVal: tc.raw}).Files()
			if len(got) != tc.want {
				t.Fatalf("len(Files()) = %d, want %d", len(got), tc.want)
			}
			if tc.want == 0 {
				return
			}
			if got[0].Name != "a.txt" || got[0].Type != "text/plain" || got[0].Size != 2 || got[1].Name != "ü" {
				t.Errorf("Files() = %+v, want ordered a.txt then ü", got)
			}
			b, err := got[0].Bytes(context.Background())
			if err != nil || string(b) != "hi" {
				t.Errorf("Bytes() = %q, %v, want hi", b, err)
			}
			if _, ok := got[0].JSBlob(); ok {
				t.Error("JSBlob ok = true, want false for a harness file")
			}
		})
	}
}
