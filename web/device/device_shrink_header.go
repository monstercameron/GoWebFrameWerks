package device

// byteOrder reads unsigned numbers from a header. encoding/binary would bring
// reflect into the Wasm binary.
type byteOrder bool

const (
	bigEndian    byteOrder = false
	littleEndian byteOrder = true
)

func (o byteOrder) uint16(b []byte) uint16 {
	if o == littleEndian {
		return uint16(b[0]) | uint16(b[1])<<8
	}
	return uint16(b[1]) | uint16(b[0])<<8
}

func (o byteOrder) uint32(b []byte) uint32 {
	if o == littleEndian {
		return uint32(o.uint16(b)) | uint32(o.uint16(b[2:]))<<16
	}
	return uint32(o.uint16(b[2:])) | uint32(o.uint16(b))<<16
}

// imageInfo is what the header of a picture says, read without decoding it.
type imageInfo struct {
	typ string // MIME type; empty when the format is not known
	// w and h are the stored size, before any EXIF rotation. Both are 0 when the
	// header does not give a size.
	w, h int
	// orient is the EXIF orientation of a JPEG, 1 to 8, or 0 when it has none.
	// orientAt is where its two bytes are in the file, in byte order.
	orient   int
	orientAt int64
	order    byteOrder
}

// maxJPEGSegments bounds the walk over a JPEG's segments, so a hostile file
// cannot cause endless small reads. Photos have a few dozen at most.
const maxJPEGSegments = 512

// readImageInfo reads the size and orientation from the header of a JPEG, PNG,
// WebP or GIF. at returns the n bytes at offset off, or fewer at the end of the
// file. An unknown or damaged header gives an imageInfo without a size and no
// error; an error only comes from at.
func readImageInfo(at func(off int64, n int) ([]byte, error)) (imageInfo, error) {
	b, err := at(0, 30)
	if err != nil {
		return imageInfo{}, err
	}
	le, be := littleEndian, bigEndian
	switch {
	case len(b) >= 3 && string(b[:3]) == "\xff\xd8\xff":
		return readJPEGInfo(at)
	case len(b) >= 24 && string(b[:8]) == "\x89PNG\r\n\x1a\n" && string(b[12:16]) == "IHDR":
		return sizedInfo("image/png", int64(be.uint32(b[16:])), int64(be.uint32(b[20:]))), nil
	case len(b) >= 10 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return sizedInfo("image/gif", int64(le.uint16(b[6:])), int64(le.uint16(b[8:]))), nil
	case len(b) >= 30 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		var w, h int64
		switch string(b[12:16]) {
		case "VP8 ":
			if string(b[23:26]) == "\x9d\x01\x2a" {
				w, h = int64(le.uint16(b[26:])&0x3fff), int64(le.uint16(b[28:])&0x3fff)
			}
		case "VP8L":
			if b[20] == 0x2f {
				bits := le.uint32(b[21:])
				w, h = int64(bits&0x3fff)+1, int64(bits>>14&0x3fff)+1
			}
		case "VP8X":
			w = int64(b[24]) | int64(b[25])<<8 | int64(b[26])<<16 + 1
			h = int64(b[27]) | int64(b[28])<<8 | int64(b[29])<<16 + 1
		}
		return sizedInfo("image/webp", w, h), nil
	}
	return imageInfo{}, nil
}

// sizedInfo leaves the size out when it is not one a picture can have.
func sizedInfo(typ string, w, h int64) imageInfo {
	if w <= 0 || h <= 0 || w > 1<<30 || h > 1<<30 {
		return imageInfo{typ: typ}
	}
	return imageInfo{typ: typ, w: int(w), h: int(h)}
}

// readJPEGInfo walks the segments of a JPEG up to its frame header, and jumps
// over the ones it does not need, such as an embedded thumbnail.
func readJPEGInfo(at func(off int64, n int) ([]byte, error)) (imageInfo, error) {
	info := imageInfo{typ: "image/jpeg"}
	off := int64(2)
	for range maxJPEGSegments {
		b, err := at(off, 9)
		if err != nil {
			return imageInfo{}, err
		}
		if len(b) < 4 || b[0] != 0xff {
			return info, nil
		}
		marker := b[1]
		switch {
		case marker == 0xff: // padding before a marker
			off++
			continue
		case marker == 0x01 || marker >= 0xd0 && marker <= 0xd7: // no length
			off += 2
			continue
		case marker == 0xd9 || marker == 0xda: // image data before a frame header
			return info, nil
		}
		size := int(bigEndian.uint16(b[2:]))
		if size < 2 {
			return info, nil
		}
		if marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc {
			if len(b) < 9 {
				return info, nil
			}
			s := sizedInfo(info.typ, int64(bigEndian.uint16(b[7:])), int64(bigEndian.uint16(b[5:])))
			info.w, info.h = s.w, s.h
			return info, nil
		}
		if marker == 0xe1 && info.orient == 0 {
			seg, err := at(off+4, size-2)
			if err != nil {
				return imageInfo{}, err
			}
			var pos int
			if info.orient, pos, info.order = exifOrientation(seg); info.orient != 0 {
				info.orientAt = off + 4 + int64(pos)
			}
		}
		off += 2 + int64(size)
	}
	return info, nil
}

// exifOrientation returns the orientation in an APP1 segment, 1 to 8, and where
// its two bytes are in seg. It returns 0 when there is none.
func exifOrientation(seg []byte) (orient, pos int, order byteOrder) {
	const tiff = 6 // offsets count from after "Exif\0\0"
	if len(seg) < tiff+8 || string(seg[:tiff]) != "Exif\x00\x00" {
		return 0, 0, bigEndian
	}
	switch string(seg[tiff : tiff+4]) {
	case "II*\x00":
		order = littleEndian
	case "MM\x00*":
		order = bigEndian
	default:
		return 0, 0, bigEndian
	}
	ifd := int64(tiff) + int64(order.uint32(seg[tiff+4:]))
	if ifd+2 > int64(len(seg)) {
		return 0, 0, bigEndian
	}
	entries := int(order.uint16(seg[ifd:]))
	for i := range entries {
		e := int(ifd) + 2 + i*12
		if e+12 > len(seg) {
			break
		}
		const orientationTag, shortType = 0x0112, 3
		if order.uint16(seg[e:]) != orientationTag {
			continue
		}
		v := int(order.uint16(seg[e+8:]))
		if order.uint16(seg[e+2:]) != shortType || v < 1 || v > 8 {
			break
		}
		return v, e + 8, order
	}
	return 0, 0, bigEndian
}
