//go:build !js || !wasm

package device

import (
	"context"
	"errors"
	"testing"
)

func TestShrinkNativeIsUnavailable(t *testing.T) {
	for name, data := range map[string][]byte{"large": testPNG(t, 33, 44), "unknown": []byte("hello"), "empty": nil} {
		f := NewMemoryFile(name, "image/png", data)
		if _, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 20}); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: got error %v, want ErrUnavailable", name, err)
		}
	}
}

func TestShrinkNativeKeepsSmallPictures(t *testing.T) {
	f := NewMemoryFile("a.png", "image/png", testPNG(t, 12, 8))
	got, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 12})
	if err != nil || got.Name != "a.png" || got.Size != f.Size {
		t.Fatalf("Shrink of a small picture = %+v, %v", got, err)
	}
	if _, err := f.Shrink(context.Background(), ShrinkOptions{}); err == nil {
		t.Error("MaxEdge 0 should be an error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Shrink(ctx, ShrinkOptions{MaxEdge: 12}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context: %v", err)
	}
}

func TestImageTypeNames(t *testing.T) {
	for in, want := range map[string]string{" Image/JPG; q=1": "image/jpeg", "image/PNG": "image/png", "": ""} {
		if got := normalizeImageType(in); got != want {
			t.Errorf("normalizeImageType(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sizedInfo("image/webp", 0, 5); got.w != 0 || got.h != 0 || got.typ != "image/webp" {
		t.Errorf("a size that no picture has was kept: %+v", got)
	}
}
