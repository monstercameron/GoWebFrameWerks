//go:build !js || !wasm

package h_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestPreviewURLIsSealed(t *testing.T) {
	typ := reflect.TypeOf(h.PreviewURL{})
	if typ.NumField() != 1 {
		t.Fatalf("PreviewURL has %d fields, want 1", typ.NumField())
	}
	if f := typ.Field(0); f.IsExported() {
		t.Errorf("PreviewURL field %q is exported, want unexported", f.Name)
	}
}

func TestPreviewURLNativeIsZero(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	f := h.EventFile{Name: "a.png", Type: "image/png"}
	if got := f.PreviewURL(ctx); !got.IsZero() {
		t.Errorf("EventFile.PreviewURL on native = %+v, want the zero value", got)
	}
	if got := h.NewPreviewURL(ctx, nil); !got.IsZero() {
		t.Errorf("NewPreviewURL(nil) = %+v, want the zero value", got)
	}
}

func TestPreviewURLZeroRendersNoSrc(t *testing.T) {
	tests := []struct {
		name string
		node h.Node
	}{
		{"ImagePreview", h.ImagePreview(h.PreviewURL{}, "photo")},
		{"Img with SrcPreview", h.Img(h.SrcPreview(h.PreviewURL{}), h.Alt("photo"))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := renderSSR(t, tc.node)
			if strings.Contains(got, "src") {
				t.Errorf("zero PreviewURL rendered %q, want no src attribute", got)
			}
			if !strings.Contains(got, `alt="photo"`) {
				t.Errorf("rendered %q, want alt=photo", got)
			}
		})
	}
}

func TestStringBlobURLStaysRejected(t *testing.T) {
	for _, raw := range []string{"blob:http://localhost/1234", "data:image/png;base64,AAAA", "BLOB:http://localhost/1"} {
		t.Run(raw, func(t *testing.T) {
			for name, node := range map[string]h.Node{
				"Src":   h.Img(h.Src(raw), h.Alt("x")),
				"Image": h.Image(raw, "x"),
			} {
				got := renderSSR(t, node)
				if strings.Contains(got, "blob:") || strings.Contains(got, "data:") {
					t.Errorf("%s(%q) rendered %q, want the URL rejected", name, raw, got)
				}
			}
		})
	}
}
