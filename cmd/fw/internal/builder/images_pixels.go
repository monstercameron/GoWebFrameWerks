package builder

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
)

// Limits that keep a picture from exhausting memory before it is decoded.
const (
	imagesMaxSide      = 30000
	imagesDefaultPixel = 40000000
)

// checkImageHeader reads only the header and rejects pictures whose dimensions
// are out of range, so a decompression bomb is refused before any pixel is
// allocated.
func checkImageHeader(data []byte, maxPixels int64) (image.Config, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return cfg, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return cfg, format, fmt.Errorf("picture has no pixels (%dx%d)", cfg.Width, cfg.Height)
	}
	if cfg.Width > imagesMaxSide || cfg.Height > imagesMaxSide {
		return cfg, format, fmt.Errorf("picture is %dx%d; each side must be at most %d", cfg.Width, cfg.Height, imagesMaxSide)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return cfg, format, fmt.Errorf("picture is %dx%d (%d pixels), over images.maxPixels %d", cfg.Width, cfg.Height, int64(cfg.Width)*int64(cfg.Height), maxPixels)
	}
	return cfg, format, nil
}

// hasAlpha reports whether any pixel is not fully opaque. Pictures that report
// Opaque directly are not scanned.
func hasAlpha(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return !o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return true
			}
		}
	}
	return false
}

// jpegExifOrientation returns the EXIF orientation tag (1 to 8) of a JPEG, or 1
// when there is none. Only APP1 Exif segments in a JPEG are read; PNG and WebP
// orientation metadata is not honoured (see the images documentation).
func jpegExifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 1
	}
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xff {
			return 1
		}
		marker := data[i+1]
		if marker == 0xda || marker == 0xd9 { // SOS or EOI: no more metadata
			return 1
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if segLen < 2 || i+2+segLen > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+segLen]
		if marker == 0xe1 && len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00" {
			return exifOrientationTag(seg[6:])
		}
		i += 2 + segLen
	}
	return 1
}

// exifOrientationTag reads IFD0 of a TIFF block for tag 0x0112.
func exifOrientationTag(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(tiff[4:8]))
	if ifd < 0 || ifd+2 > len(tiff) {
		return 1
	}
	n := int(order.Uint16(tiff[ifd : ifd+2]))
	for k := 0; k < n; k++ {
		at := ifd + 2 + k*12
		if at+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[at:at+2]) != 0x0112 {
			continue
		}
		if order.Uint16(tiff[at+2:at+4]) != 3 { // SHORT
			return 1
		}
		v := int(order.Uint16(tiff[at+8 : at+10]))
		if v >= 1 && v <= 8 {
			return v
		}
		return 1
	}
	return 1
}

// orientImage applies an EXIF orientation so the pixels are upright. The result
// is a new NRGBA image whose size is swapped for the 90-degree orientations.
func orientImage(src image.Image, orientation int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	ow, oh := w, h
	if orientation >= 5 {
		ow, oh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			var sx, sy int
			switch orientation {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			dst.SetNRGBA(x, y, nrgbaAt(src, b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

// encodeJPEG and encodePNG are the stdlib encoders used for the universal
// fallback. Their output is deterministic.
func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
