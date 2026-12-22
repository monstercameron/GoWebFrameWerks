package device

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

func testJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegSegment(marker byte, body []byte) []byte {
	out := binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(body)+2))
	return append(out, body...)
}

// exifSegment is an APP1 segment with an orientation tag after another tag.
func exifSegment(order binary.AppendByteOrder, orient uint16) []byte {
	b := []byte("Exif\x00\x00")
	if order.String() == "LittleEndian" {
		b = append(b, "II*\x00"...)
	} else {
		b = append(b, "MM\x00*"...)
	}
	b = order.AppendUint32(b, 8)
	b = order.AppendUint16(b, 2)
	b = order.AppendUint16(order.AppendUint16(b, 0x0100), 4) // ImageWidth, LONG
	b = order.AppendUint32(order.AppendUint32(b, 1), 640)
	b = order.AppendUint16(order.AppendUint16(b, 0x0112), 3) // Orientation, SHORT
	b = order.AppendUint16(order.AppendUint16(order.AppendUint32(b, 1), orient), 0)
	b = order.AppendUint32(b, 0)
	return jpegSegment(0xe1, b)
}

// withSegments puts segments right after the start marker of a JPEG.
func withSegments(jpg []byte, segs ...[]byte) []byte {
	out := append([]byte{}, jpg[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, jpg[2:]...)
}

func riffWebP(chunk string, body []byte) []byte {
	b := append([]byte("RIFF\x00\x00\x00\x00WEBP"+chunk), 0, 0, 0, 0)
	b = append(b, body...)
	return append(b, make([]byte, 16)...)
}

func sliceAt(data []byte) func(int64, int) ([]byte, error) {
	return func(off int64, n int) ([]byte, error) {
		start := min(off, int64(len(data)))
		return data[start:min(start+int64(n), int64(len(data)))], nil
	}
}

func TestReadImageInfo(t *testing.T) {
	jpg := testJPEG(t, 40, 30)
	var gifBuf bytes.Buffer
	pal := image.NewPaletted(image.Rect(0, 0, 9, 8), color.Palette{color.Black, color.White})
	if err := gif.Encode(&gifBuf, pal, nil); err != nil {
		t.Fatal(err)
	}
	// A JPEG in a thumbnail must not be taken for the picture.
	thumb := jpegSegment(0xe2, testJPEG(t, 5, 5))
	tests := []struct {
		name   string
		data   []byte
		typ    string
		w, h   int
		orient int
	}{
		{name: "jpeg", data: jpg, typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg exif big endian", data: withSegments(jpg, exifSegment(binary.BigEndian, 6)), typ: "image/jpeg", w: 40, h: 30, orient: 6},
		{name: "jpeg exif little endian", data: withSegments(jpg, exifSegment(binary.LittleEndian, 8)), typ: "image/jpeg", w: 40, h: 30, orient: 8},
		{name: "jpeg first exif wins", data: withSegments(jpg, exifSegment(binary.BigEndian, 3), exifSegment(binary.BigEndian, 6)), typ: "image/jpeg", w: 40, h: 30, orient: 3},
		{name: "jpeg bad orientation", data: withSegments(jpg, exifSegment(binary.BigEndian, 9)), typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg embedded jpeg", data: withSegments(jpg, thumb), typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg padding", data: withSegments(jpg, []byte{0xff, 0xff}), typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg large segments", data: withSegments(jpg, jpegSegment(0xe2, make([]byte, 65000)), jpegSegment(0xe2, make([]byte, 65000)), exifSegment(binary.LittleEndian, 5)), typ: "image/jpeg", w: 40, h: 30, orient: 5},
		{name: "jpeg cut short", data: jpg[:20], typ: "image/jpeg"},
		{name: "jpeg endless segments", data: append([]byte{0xff, 0xd8}, bytes.Repeat(jpegSegment(0xe2, nil), 2*maxJPEGSegments)...), typ: "image/jpeg"},
		{name: "jpeg marker without length", data: withSegments(jpg, []byte{0xff, 0x01}), typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg data before a frame", data: []byte{0xff, 0xd8, 0xff, 0xda, 0, 4, 0, 0, 0, 0, 0, 0}, typ: "image/jpeg"},
		{name: "jpeg impossible length", data: []byte{0xff, 0xd8, 0xff, 0xe2, 0, 1, 0, 0, 0, 0, 0, 0}, typ: "image/jpeg"},
		{name: "jpeg cut in the frame header", data: []byte{0xff, 0xd8, 0xff, 0xc0, 0, 17, 8, 0, 9}, typ: "image/jpeg"},
		{name: "jpeg exif of an unknown order", data: withSegments(jpg, jpegSegment(0xe1, []byte("Exif\x00\x00XX\x00*\x00\x00\x00\x08"))), typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg exif past its end", data: withSegments(jpg, jpegSegment(0xe1, []byte("Exif\x00\x00MM\x00*\x00\x00\xff\x08"))), typ: "image/jpeg", w: 40, h: 30},
		{name: "jpeg exif cut short", data: withSegments(jpg, jpegSegment(0xe1, []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x05"))), typ: "image/jpeg", w: 40, h: 30},
		{name: "png", data: testPNG(t, 33, 44), typ: "image/png", w: 33, h: 44},
		{name: "gif", data: gifBuf.Bytes(), typ: "image/gif", w: 9, h: 8},
		{name: "webp lossy", data: riffWebP("VP8 ", []byte{0, 0, 0, 0x9d, 0x01, 0x2a, 0x20, 0x43, 0x10, 0x02}), typ: "image/webp", w: 0x320, h: 0x210},
		{name: "webp lossless", data: riffWebP("VP8L", binary.LittleEndian.AppendUint32([]byte{0x2f}, 799|599<<14)), typ: "image/webp", w: 800, h: 600},
		{name: "webp extended", data: riffWebP("VP8X", []byte{0, 0, 0, 0, 0xff, 0x01, 0, 0x57, 0x02, 0}), typ: "image/webp", w: 512, h: 600},
		{name: "heic", data: []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic0000000000000000")},
		{name: "text", data: []byte("hello")},
		{name: "empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readImageInfo(sliceAt(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			if got.typ != tc.typ || got.w != tc.w || got.h != tc.h || got.orient != tc.orient {
				t.Errorf("got %q %dx%d orientation %d, want %q %dx%d orientation %d",
					got.typ, got.w, got.h, got.orient, tc.typ, tc.w, tc.h, tc.orient)
			}
			if got.orient != 0 {
				if v := int(got.order.uint16(tc.data[got.orientAt:])); v != tc.orient {
					t.Errorf("orientAt points at %d, want %d", v, tc.orient)
				}
			}
		})
	}
}

func TestReadImageInfoReadError(t *testing.T) {
	want := errors.New("disk gone")
	jpg := testJPEG(t, 4, 4)
	for _, failAt := range []int{1, 2} {
		calls := 0
		_, err := readImageInfo(func(off int64, n int) ([]byte, error) {
			if calls++; calls == failAt {
				return nil, want
			}
			return sliceAt(jpg)(off, n)
		})
		if !errors.Is(err, want) {
			t.Errorf("read %d fails: got error %v, want %v", failAt, err, want)
		}
	}
}

func TestShrinkOptionErrors(t *testing.T) {
	f := NewMemoryFile("a.png", "image/png", testPNG(t, 4, 4))
	tests := []struct {
		name string
		o    ShrinkOptions
		want error
	}{
		{name: "zero options", want: errShrinkMaxEdge},
		{name: "negative edge", o: ShrinkOptions{MaxEdge: -1}, want: errShrinkMaxEdge},
		{name: "percent quality", o: ShrinkOptions{MaxEdge: 8, Quality: 80}, want: errShrinkQuality},
		{name: "negative quality", o: ShrinkOptions{MaxEdge: 8, Quality: -0.1}, want: errShrinkQuality},
		{name: "NaN quality", o: ShrinkOptions{MaxEdge: 8, Quality: math.NaN()}, want: errShrinkQuality},
		{name: "full quality", o: ShrinkOptions{MaxEdge: 8, Quality: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := f.Shrink(context.Background(), tc.o); !errors.Is(err, tc.want) {
				t.Errorf("got error %v, want %v", err, tc.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Shrink(ctx, ShrinkOptions{MaxEdge: 8}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: got error %v, want context.Canceled", err)
	}
}

func TestShrinkReturnsSmallPictureItself(t *testing.T) {
	for _, edge := range []int{44, 45, math.MaxInt} {
		f := NewMemoryFile("a.png", "image/png", testPNG(t, 33, 44))
		got, err := f.Shrink(context.Background(), ShrinkOptions{MaxEdge: edge, Type: "image/webp"})
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != f.Name || got.Type != f.Type || &got.data[0] != &f.data[0] {
			t.Errorf("MaxEdge %d: got %q of type %q, want the file itself", edge, got.Name, got.Type)
		}
	}
}

func TestShrunkName(t *testing.T) {
	tests := []struct{ name, typ, want string }{
		{"a.png", "image/jpeg", "a.jpg"},
		{"a.JPEG", "image/jpeg", "a.JPEG"},
		{"trip.2026.heic", "image/jpeg", "trip.2026.jpg"},
		{"a.jpg", "image/webp", "a.webp"},
		{"photo", "image/png", "photo.png"},
		{"receipt 12.5 EUR", "image/png", "receipt 12.5 EUR.png"},
		{".heic", "image/jpeg", ".heic.jpg"},
		{"", "image/jpeg", ""},
		{"a.png", "image/avif", "a.png"},
	}
	for _, tc := range tests {
		if got := shrunkName(tc.name, tc.typ); got != tc.want {
			t.Errorf("shrunkName(%q, %q) = %q, want %q", tc.name, tc.typ, got, tc.want)
		}
	}
}

func TestFitEdge(t *testing.T) {
	tests := []struct{ w, h, edge, wantW, wantH int }{
		{4000, 3000, 2000, 2000, 1500},
		{3000, 4000, 2000, 1500, 2000},
		{100, 50, 100, 100, 50},
		{10000, 1, 100, 100, 1},
	}
	for _, tc := range tests {
		if w, h := fitEdge(tc.w, tc.h, tc.edge); w != tc.wantW || h != tc.wantH {
			t.Errorf("fitEdge(%d, %d, %d) = %d, %d, want %d, %d", tc.w, tc.h, tc.edge, w, h, tc.wantW, tc.wantH)
		}
	}
}
