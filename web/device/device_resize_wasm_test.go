//go:build js && wasm

package device

import (
	"context"
	"encoding/binary"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

func TestResizeImage(t *testing.T) {
	photo := withSegments(testJPEG(t, 400, 300), exifSegment(binary.BigEndian, 6))
	png := testPNG(t, 400, 300)
	tests := []struct {
		name     string
		data     []byte
		o        ResizeOptions
		alpha    int
		noWebP   bool
		resize   int // resizeWidth asked of the decoder, 0 for none
		wantType string
		w, h     int
		asked    string
		calls    string
	}{
		{name: "large photo", data: photo, o: ResizeOptions{MaxEdge: 200}, resize: 200,
			wantType: "image/jpeg", w: 150, h: 200, asked: "image/jpeg 0.85", calls: "fill; transform 0,1,-1,0,150,0; draw"},
		{name: "small photo is written again, upright", data: photo, o: ResizeOptions{MaxEdge: 400},
			wantType: "image/jpeg", w: 300, h: 400, asked: "image/jpeg 0.85", calls: "fill; transform 0,1,-1,0,300,0; draw"},
		{name: "never made larger", data: photo, o: ResizeOptions{MaxEdge: 5000, Quality: 0.4},
			wantType: "image/jpeg", w: 300, h: 400, asked: "image/jpeg 0.4", calls: "fill; transform 0,1,-1,0,300,0; draw"},
		{name: "png becomes jpeg on a matte", data: png, o: ResizeOptions{MaxEdge: 200, Matte: "#eee"}, resize: 200,
			wantType: "image/jpeg", w: 200, h: 150, asked: "image/jpeg 0.85", calls: "fill; fill; draw"},
		{name: "webp needs no matte", data: png, o: ResizeOptions{MaxEdge: 200, Type: "image/webp", Matte: "#eee"}, resize: 200,
			wantType: "image/webp", w: 200, h: 150, asked: "image/webp 0.85", calls: "draw"},
		{name: "no webp, transparent", data: png, o: ResizeOptions{MaxEdge: 200, Type: "image/webp"}, noWebP: true, alpha: 9, resize: 200,
			wantType: "image/png", w: 200, h: 150, asked: "image/webp 0.85", calls: "draw"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeImaging(t)
			s.Set("alpha", tc.alpha)
			if tc.noWebP {
				s.Get("types").Call("pop")
			}
			got, err := ResizeImage(context.Background(), "", tc.data, tc.o)
			if err != nil {
				t.Fatal(err)
			}
			if got.Type != tc.wantType || got.Width != tc.w || got.Height != tc.h || string(got.Data) != "x" {
				t.Errorf("got %q %dx%d with data %q, want %q %dx%d with the encoder's", got.Type, got.Width, got.Height, got.Data, tc.wantType, tc.w, tc.h)
			}
			opts := s.Get("decodes").Index(0).Get("opts")
			if tc.resize == 0 && !opts.IsUndefined() {
				t.Errorf("decoded with %s, want no size", js.Global().Get("JSON").Call("stringify", opts))
			}
			if tc.resize != 0 && (opts.IsUndefined() || opts.Get("resizeWidth").Int() != tc.resize) {
				t.Errorf("decoded without resizeWidth %d", tc.resize)
			}
			if asked := joined(s.Get("asked")); asked != tc.asked {
				t.Errorf("encoded as %s, want %s", asked, tc.asked)
			}
			if calls := joined(s.Get("calls")); calls != tc.calls {
				t.Errorf("canvas calls: got %s, want %s", calls, tc.calls)
			}
			checkFreed(t, s)
		})
	}
}

func TestResizeImageErrors(t *testing.T) {
	photo := testJPEG(t, 400, 300)
	o := ResizeOptions{MaxEdge: 200}
	t.Run("not a picture", func(t *testing.T) {
		s := fakeImaging(t)
		s.Set("fail", true)
		_, err := ResizeImage(context.Background(), "image/jpeg", photo, o)
		if !errors.Is(err, ErrUnsupportedType) || errors.Is(err, ErrUnavailable) {
			t.Errorf("got error %v, want ErrUnsupportedType only", err)
		}
	})
	t.Run("bad matte", func(t *testing.T) {
		s := fakeImaging(t)
		// Like a real canvas: a color it cannot read leaves the old one.
		setGlobal(t, "OffscreenCanvas", js.Global().Get("Function").New("s", `return class extends s.OffscreenCanvas {
			getContext() { let v = "#000000"; const c = super.getContext();
				Object.defineProperty(c, "fillStyle", { get: () => v, set: (n) => { if (/^#[0-9a-f]+$/.test(n)) v = n; } }); return c; } };`).Invoke(s))
		for matte, want := range map[string]error{"#eeeeee": nil, "#fff": nil, "#000": nil, "#nope": errResizeMatte} {
			o := o
			o.Matte = matte
			if _, err := ResizeImage(context.Background(), "image/jpeg", photo, o); !errors.Is(err, want) {
				t.Errorf("Matte %q: got error %v, want %v", matte, err, want)
			}
		}
		checkFreed(t, s)
	})
	t.Run("event handler", func(t *testing.T) {
		s := fakeImaging(t)
		ctx, exit := jsutil.WithEventDispatch(context.Background())
		defer exit()
		if _, err := ResizeImage(ctx, "image/jpeg", photo, o); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Errorf("got error %v, want ErrBlockingInEventHandler", err)
		}
		if n := s.Get("decodes").Length(); n != 0 {
			t.Errorf("got %d decodes, want 0", n)
		}
	})
}
