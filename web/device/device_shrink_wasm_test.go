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

// fakeImaging replaces the browser's picture APIs, which Node does not have,
// with recorders. Real decoding is covered by tests/browser/shrink.test.mjs.
//
//	decodes  arguments of every createImageBitmap call
//	settle   finishes a decode that hold kept waiting
//	open     bitmaps not closed yet
//	types    types the canvas can write; it writes a PNG for others
//	alpha    alpha of the last pixel; the others are opaque
const fakeImagingJS = `
const s = { decodes: [], canvases: [], calls: [], asked: [], open: 0, hold: false, fail: false, settle: null,
  types: ["image/jpeg", "image/png", "image/webp"], alpha: 255, natural: [400, 300] };
s.createImageBitmap = (blob, opts) => {
  s.decodes.push({ blob, opts });
  const [nw, nh] = s.natural;
  const scale = opts && opts.resizeWidth ? opts.resizeWidth / nw : opts && opts.resizeHeight ? opts.resizeHeight / nh : 1;
  let closed = false;
  const make = () => { s.open++; return { width: nw * scale, height: nh * scale, close() { if (!closed) { closed = true; s.open--; } } }; };
  if (s.fail) return Promise.reject(new DOMException("The source image could not be decoded.", "InvalidStateError"));
  if (s.hold) return new Promise((r) => { s.settle = () => r(make()); });
  return Promise.resolve(make());
};
const context = () => ({
  fillRect() { s.calls.push("fill"); }, drawImage() { s.calls.push("draw"); },
  setTransform(...m) { s.calls.push("transform " + m.join(",")); },
  getImageData(x, y, w, h) { const data = new Uint8ClampedArray(w * h * 4).fill(255);
    if (y + h === s.canvases.at(-1).height) data[data.length - 1] = s.alpha; return { data }; },
});
const write = (o) => { s.asked.push(o.type + (o.quality === undefined ? "" : " " + o.quality));
  return new Blob(["x"], { type: s.types.includes(o.type) ? o.type : "image/png" }); };
s.OffscreenCanvas = class { constructor(w, h) { this.width = w; this.height = h; this.size = w + "x" + h; s.canvases.push(this); }
  getContext() { return context(); } convertToBlob(o) { return Promise.resolve(write(o)); } };
s.document = { createElement() { const c = { getContext: context, toBlob(cb, type, quality) { setTimeout(() => cb(write({ type, quality })), 0); } }; s.canvases.push(c); return c; } };
return s;`

func setGlobal(t *testing.T, name string, val js.Value) {
	t.Helper()
	g := js.Global()
	had, old := g.Get("Object").Call("hasOwn", g, name).Bool(), g.Get(name)
	g.Set(name, val)
	t.Cleanup(func() {
		if had {
			g.Set(name, old)
		} else {
			g.Delete(name)
		}
	})
}

func fakeImaging(t *testing.T) js.Value {
	t.Helper()
	s := js.Global().Get("Function").New(fakeImagingJS).Invoke()
	setGlobal(t, "createImageBitmap", s.Get("createImageBitmap"))
	setGlobal(t, "OffscreenCanvas", s.Get("OffscreenCanvas"))
	return s
}

func checkFreed(t *testing.T, s js.Value) {
	t.Helper()
	if n := s.Get("open").Int(); n != 0 {
		t.Errorf("got %d open bitmaps, want 0", n)
	}
	for i := range s.Get("canvases").Length() {
		if w := s.Get("canvases").Index(i).Get("width").Int(); w != 0 {
			t.Errorf("canvas %d keeps width %d, want 0", i, w)
		}
	}
}

func joined(v js.Value) string { return v.Call("join", "; ").String() }

func TestShrinkDecodesAtTargetSize(t *testing.T) {
	s := fakeImaging(t)
	data := withSegments(testJPEG(t, 400, 300), exifSegment(binary.LittleEndian, 6))
	f := NewMemoryFile("IMG.JPG", "image/jpeg", data)
	f.LastModified = 42
	got, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 200, Quality: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "IMG.JPG" || got.Type != "image/jpeg" || got.LastModified != 42 || got.Size != 1 {
		t.Errorf("got %q %q modified %d size %d, want IMG.JPG image/jpeg modified 42 size 1", got.Name, got.Type, got.LastModified, got.Size)
	}
	if _, ok := got.JSBlob(); !ok {
		t.Error("the result has no Blob")
	}
	if n := s.Get("decodes").Length(); n != 1 {
		t.Fatalf("got %d decodes, want 1", n)
	}
	call := s.Get("decodes").Index(0)
	if w := call.Get("opts").Get("resizeWidth"); w.Type() != js.TypeNumber || w.Int() != 200 {
		t.Errorf("resizeWidth = %v, want 200", w)
	}
	// The browser gets the same file, but upright.
	seen, err := File{native: filePlatform{jsVal: call.Get("blob"), isJS: true}}.Bytes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	info, err := readImageInfo(sliceAt(seen))
	if err != nil || info.orient != 1 || info.w != 400 || len(seen) != len(data) {
		t.Errorf("decoded blob: orientation %d, width %d, %d bytes, error %v; want 1, 400, %d", info.orient, info.w, len(seen), err, len(data))
	}
	if size := s.Get("canvases").Index(0).Get("size").String(); size != "150x200" {
		t.Errorf("canvas is %s, want 150x200", size)
	}
	if calls := joined(s.Get("calls")); calls != "fill; transform 0,1,-1,0,150,0; draw" {
		t.Errorf("canvas calls = %s", calls)
	}
	if asked := joined(s.Get("asked")); asked != "image/jpeg 0.5" {
		t.Errorf("encoded as %s, want image/jpeg 0.5", asked)
	}
	checkFreed(t, s)
}

func TestShrinkSmallPictureIsNotDecoded(t *testing.T) {
	s := fakeImaging(t)
	blob, err := NewMemoryFile("a.png", "image/png", testPNG(t, 33, 44)).browserBlob()
	if err != nil {
		t.Fatal(err)
	}
	f := File{Name: "a.png", native: filePlatform{jsVal: blob, isJS: true}}
	got, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 44})
	if err != nil || !got.native.jsVal.Equal(blob) {
		t.Errorf("got another file (error %v), want the file itself", err)
	}
	if n := s.Get("decodes").Length(); n != 0 {
		t.Errorf("got %d decodes, want 0", n)
	}
}

func TestShrinkUnknownHeader(t *testing.T) {
	s := fakeImaging(t)
	f := NewMemoryFile("a.heic", "image/heic", []byte("not a header Shrink knows, yet the browser reads it"))
	got, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 400})
	if err != nil || got.Name != "a.heic" || got.native.hasJS() {
		t.Errorf("small: got %+v, error %v, want the file itself", got, err)
	}
	checkFreed(t, s)
	got, err = f.Shrink(context.Background(), ShrinkOptions{MaxEdge: 100})
	if err != nil || got.Name != "a.jpg" || got.Type != "image/jpeg" {
		t.Errorf("large: got %q %q, error %v, want a.jpg image/jpeg", got.Name, got.Type, err)
	}
	if size := s.Get("canvases").Index(0).Get("size").String(); size != "100x75" {
		t.Errorf("canvas is %s, want 100x75", size)
	}
	checkFreed(t, s)
}

func TestShrinkType(t *testing.T) {
	tests := []struct {
		name     string
		jpeg     bool
		want     string
		noWebP   bool
		alpha    int
		wantType string
		wantName string
		asked    string
	}{
		{name: "png stays png", alpha: 0, wantType: "image/png", wantName: "a.png", asked: "image/png"},
		{name: "png to webp", want: "image/webp", alpha: 0, wantType: "image/webp", wantName: "a.webp", asked: "image/webp"},
		{name: "type is normalized", want: " Image/JPG ", alpha: 0, wantType: "image/jpeg", wantName: "a.jpg", asked: "image/jpeg"},
		{name: "no webp, transparent", want: "image/webp", noWebP: true, alpha: 254, wantType: "image/png", wantName: "a.png", asked: "image/webp"},
		{name: "no webp, opaque", want: "image/webp", noWebP: true, alpha: 255, wantType: "image/jpeg", wantName: "a.jpg", asked: "image/webp; image/jpeg"},
		{name: "no webp, from jpeg", jpeg: true, want: "image/webp", noWebP: true, alpha: 0, wantType: "image/jpeg", wantName: "a.png", asked: "image/webp; image/jpeg"},
		{name: "unknown type", want: "image/tiff", alpha: 255, wantType: "image/jpeg", wantName: "a.jpg", asked: "image/tiff; image/jpeg"},
	}
	for _, tc := range tests {
		for _, dom := range []bool{false, true} {
			name := tc.name
			if dom {
				name += ", canvas element"
			}
			t.Run(name, func(t *testing.T) {
				s := fakeImaging(t)
				if dom {
					setGlobal(t, "OffscreenCanvas", js.Undefined())
					setGlobal(t, "document", s.Get("document"))
				}
				s.Set("alpha", tc.alpha)
				if tc.noWebP {
					s.Get("types").Call("pop")
				}
				data := testPNG(t, 400, 300)
				if tc.jpeg {
					data = testJPEG(t, 400, 300) // the name keeps a type it already has
				}
				got, err := NewMemoryFile("a.png", "", data).Shrink(context.Background(), ShrinkOptions{MaxEdge: 200, Type: tc.want})
				if err != nil {
					t.Fatal(err)
				}
				if got.Type != tc.wantType || got.Name != tc.wantName {
					t.Errorf("got %q %q, want %q %q", got.Name, got.Type, tc.wantName, tc.wantType)
				}
				if asked := joined(s.Get("asked")); asked != tc.asked {
					t.Errorf("encoded as %s, want %s", asked, tc.asked)
				}
				checkFreed(t, s)
			})
		}
	}
}

func TestShrinkErrors(t *testing.T) {
	photo := NewMemoryFile("a.jpg", "image/jpeg", testJPEG(t, 400, 300))
	o := ShrinkOptions{MaxEdge: 200}

	t.Run("not a picture", func(t *testing.T) {
		s := fakeImaging(t)
		s.Set("fail", true)
		if _, err := photo.Shrink(context.Background(), o); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("got error %v, want ErrUnsupportedType", err)
		}
	})
	t.Run("no createImageBitmap", func(t *testing.T) {
		fakeImaging(t)
		setGlobal(t, "createImageBitmap", js.Undefined())
		if _, err := photo.Shrink(context.Background(), o); !errors.Is(err, ErrUnavailable) {
			t.Errorf("got error %v, want ErrUnavailable", err)
		}
	})
	t.Run("no canvas", func(t *testing.T) {
		s := fakeImaging(t)
		setGlobal(t, "OffscreenCanvas", js.Undefined())
		if _, err := photo.Shrink(context.Background(), o); !errors.Is(err, ErrUnavailable) {
			t.Errorf("got error %v, want ErrUnavailable", err)
		}
		checkFreed(t, s)
	})
	t.Run("event handler", func(t *testing.T) {
		s := fakeImaging(t)
		ctx, exit := jsutil.WithEventDispatch(context.Background())
		defer exit()
		if _, err := photo.Shrink(ctx, o); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Errorf("got error %v, want ErrBlockingInEventHandler", err)
		}
		if n := s.Get("decodes").Length(); n != 0 {
			t.Errorf("got %d decodes, want 0", n)
		}
	})
}

func TestShrinkCancelClosesLateBitmap(t *testing.T) {
	s := fakeImaging(t)
	s.Set("hold", true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Cancel once the decode has started, and learn when the late bitmap closes.
	decode := s.Get("createImageBitmap")
	closed := make(chan struct{})
	onClose := js.FuncOf(func(js.Value, []js.Value) any { close(closed); return nil })
	defer onClose.Release()
	started := js.FuncOf(func(_ js.Value, args []js.Value) any {
		p := decode.Invoke(args[0], args[1])
		cancel()
		return p
	})
	defer started.Release()
	setGlobal(t, "createImageBitmap", started.Value)

	_, err := NewMemoryFile("a.jpg", "image/jpeg", testJPEG(t, 400, 300)).Shrink(ctx, ShrinkOptions{MaxEdge: 200})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}
	js.Global().Get("Function").New("s", "cb", `let n = s.open; Object.defineProperty(s, "open", { get: () => n, set: (v) => { const less = v < n; n = v; if (less) cb(); } });`).Invoke(s, onClose)
	s.Call("settle")
	<-closed
	checkFreed(t, s)
}
