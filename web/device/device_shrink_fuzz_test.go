//go:build !js || !wasm

package device

import (
	"encoding/binary"
	"testing"
)

func FuzzReadImageInfo(f *testing.F) {
	jpg := testJPEG(f, 8, 6)
	f.Add(jpg)
	f.Add(withSegments(jpg, exifSegment(binary.BigEndian, 6)))
	f.Add(testPNG(f, 8, 6))
	f.Add(riffWebP("VP8X", make([]byte, 10)))
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := readImageInfo(sliceAt(data))
		if err != nil {
			t.Fatal(err)
		}
		if (info.w > 0) != (info.h > 0) || info.w < 0 {
			t.Errorf("got size %dx%d, want both sides or none", info.w, info.h)
		}
		if info.orient != 0 && int(info.order.uint16(data[info.orientAt:])) != info.orient {
			t.Errorf("orientAt %d does not point at orientation %d", info.orientAt, info.orient)
		}
	})
}
