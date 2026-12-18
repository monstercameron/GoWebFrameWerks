//go:build js && wasm

package grpcws

import (
	"hash/crc32"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// gzipCompress writes a valid RFC 1952 gzip stream using RFC 1951 stored
// DEFLATE blocks so js/wasm stays free of compress/gzip (which imports reflect/fmt).
func gzipCompress(data []byte) ([]byte, error) {
	const maxBlock = 65535
	blocks := 1
	if len(data) > 0 {
		blocks = (len(data) + maxBlock - 1) / maxBlock
	}
	out := make([]byte, 0, 10+len(data)+blocks*5+8)
	// RFC 1952 10-byte header: ID1, ID2, CM=8 (deflate), FLG=0, MTIME=0, XFL=0, OS=255.
	out = append(out, 0x1f, 0x8b, 0x08, 0x00, 0, 0, 0, 0, 0x00, 0xff)

	off := 0
	for b := 0; b < blocks; b++ {
		end := off + maxBlock
		if end > len(data) {
			end = len(data)
		}
		chunk := data[off:end]
		bfinal := byte(0)
		if b == blocks-1 {
			bfinal = 1
		}
		n := uint16(len(chunk))
		nlen := ^n
		out = append(out, bfinal, byte(n), byte(n>>8), byte(nlen), byte(nlen>>8))
		out = append(out, chunk...)
		off = end
	}

	sum := crc32.ChecksumIEEE(data)
	isize := uint32(len(data))
	out = append(out,
		byte(sum), byte(sum>>8), byte(sum>>16), byte(sum>>24),
		byte(isize), byte(isize>>8), byte(isize>>16), byte(isize>>24),
	)
	return out, nil
}

// gzipDecompress parses an RFC 1952 gzip stream and inflates RFC 1951 DEFLATE
// (stored, fixed Huffman, and dynamic Huffman) without importing reflect or fmt.
func gzipDecompress(data []byte, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxMessageBytes
	}
	if len(data) < 18 {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated gzip payload", nil)
	}
	if data[0] != 0x1f || data[1] != 0x8b || data[2] != 0x08 {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid gzip header", nil)
	}
	flg := data[3]
	pos := 10
	if flg&0x04 != 0 { // FEXTRA
		if pos+2 > len(data) {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated gzip extra field", nil)
		}
		xlen := int(data[pos]) | int(data[pos+1])<<8
		pos += 2 + xlen
	}
	if flg&0x08 != 0 { // FNAME
		for pos < len(data) && data[pos] != 0 {
			pos++
		}
		pos++
	}
	if flg&0x10 != 0 { // FCOMMENT
		for pos < len(data) && data[pos] != 0 {
			pos++
		}
		pos++
	}
	if flg&0x02 != 0 { // FHCRC
		pos += 2
	}
	if pos+8 > len(data) {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated gzip body", nil)
	}

	br := &bitReader{src: data[:len(data)-8], pos: pos}
	out, err := inflateStream(br, maxBytes)
	if err != nil {
		return nil, err
	}

	trailerPos := br.bytePos()
	if trailerPos+8 > len(data) {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated gzip trailer", nil)
	}
	wantCRC := uint32(data[trailerPos]) | uint32(data[trailerPos+1])<<8 |
		uint32(data[trailerPos+2])<<16 | uint32(data[trailerPos+3])<<24
	wantSize := uint32(data[trailerPos+4]) | uint32(data[trailerPos+5])<<8 |
		uint32(data[trailerPos+6])<<16 | uint32(data[trailerPos+7])<<24

	if crc32.ChecksumIEEE(out) != wantCRC || uint32(len(out)) != wantSize {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: gzip checksum or length mismatch", nil)
	}
	return out, nil
}

type bitReader struct {
	src  []byte
	pos  int
	bits uint32
	n    uint
}

func (r *bitReader) ensure(count uint) bool {
	for r.n < count {
		if r.pos >= len(r.src) {
			return false
		}
		r.bits |= uint32(r.src[r.pos]) << r.n
		r.pos++
		r.n += 8
	}
	return true
}

func (r *bitReader) readBits(count uint) (uint32, bool) {
	if count == 0 {
		return 0, true
	}
	if !r.ensure(count) {
		return 0, false
	}
	v := r.bits & ((1 << count) - 1)
	r.bits >>= count
	r.n -= count
	return v, true
}

func (r *bitReader) alignByte() {
	drop := r.n % 8
	r.bits >>= drop
	r.n -= drop
}

func (r *bitReader) bytePos() int {
	r.alignByte()
	return r.pos - int(r.n/8)
}

func (r *bitReader) readBytes(n int) ([]byte, bool) {
	r.alignByte()
	p := r.bytePos()
	if p+n > len(r.src) {
		return nil, false
	}
	r.pos = p + n
	r.bits = 0
	r.n = 0
	return r.src[p : p+n], true
}

type huffTable struct {
	counts  [16]uint16
	symbols []uint16
}

func buildHuff(lengths []uint8) (*huffTable, bool) {
	var t huffTable
	for _, l := range lengths {
		if l > 15 {
			return nil, false
		}
		if l > 0 {
			t.counts[l]++
		}
	}
	var offs [16]uint16
	total := uint16(0)
	for b := 1; b <= 15; b++ {
		offs[b] = total
		total += t.counts[b]
	}
	t.symbols = make([]uint16, total)
	for sym, l := range lengths {
		if l != 0 {
			t.symbols[offs[l]] = uint16(sym)
			offs[l]++
		}
	}
	return &t, true
}

func (t *huffTable) decode(r *bitReader) (uint16, bool) {
	var code, first, index int
	for length := 1; length <= 15; length++ {
		bit, ok := r.readBits(1)
		if !ok {
			return 0, false
		}
		code |= int(bit)
		cnt := int(t.counts[length])
		if code-cnt < first {
			return t.symbols[index+(code-first)], true
		}
		index += cnt
		first += cnt
		first <<= 1
		code <<= 1
	}
	return 0, false
}

var (
	lenBase  = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenExtra = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	dstBase  = [30]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	dstExtra = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	clOrder  = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

func fixedTables() (*huffTable, *huffTable) {
	var litLen [288]uint8
	for i := 0; i <= 143; i++ {
		litLen[i] = 8
	}
	for i := 144; i <= 255; i++ {
		litLen[i] = 9
	}
	for i := 256; i <= 279; i++ {
		litLen[i] = 7
	}
	for i := 280; i <= 287; i++ {
		litLen[i] = 8
	}
	var dstLen [32]uint8
	for i := range dstLen {
		dstLen[i] = 5
	}
	lt, _ := buildHuff(litLen[:])
	dt, _ := buildHuff(dstLen[:])
	return lt, dt
}

func inflateStream(r *bitReader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		bfinal, ok := r.readBits(1)
		if !ok {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected EOF in deflate block", nil)
		}
		btype, ok := r.readBits(2)
		if !ok {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected EOF in deflate block header", nil)
		}
		switch btype {
		case 0: // stored
			hdr, ok := r.readBytes(4)
			if !ok {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated deflate stored block", nil)
			}
			n := uint16(hdr[0]) | uint16(hdr[1])<<8
			nlen := uint16(hdr[2]) | uint16(hdr[3])<<8
			if n != ^nlen {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: corrupt deflate stored block length", nil)
			}
			if len(out)+int(n) > maxBytes {
				return nil, errcode.New(errcode.RPCTooLarge, "grpcws: decompressed LPM exceeds max message bytes", nil)
			}
			chunk, ok := r.readBytes(int(n))
			if !ok {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated deflate stored data", nil)
			}
			out = append(out, chunk...)
		case 1, 2:
			var lt, dt *huffTable
			if btype == 1 {
				lt, dt = fixedTables()
			} else {
				var err error
				lt, dt, err = readDynamicTables(r)
				if err != nil {
					return nil, err
				}
			}
			for {
				sym, ok := lt.decode(r)
				if !ok {
					return nil, errcode.New(errcode.RPCBadRequest, "grpcws: corrupt deflate symbol", nil)
				}
				if sym < 256 {
					if len(out)+1 > maxBytes {
						return nil, errcode.New(errcode.RPCTooLarge, "grpcws: decompressed LPM exceeds max message bytes", nil)
					}
					out = append(out, byte(sym))
					continue
				}
				if sym == 256 {
					break
				}
				li := int(sym) - 257
				if li < 0 || li >= len(lenBase) {
					return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid deflate length code", nil)
				}
				ex, ok := r.readBits(uint(lenExtra[li]))
				if !ok {
					return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated deflate length extra bits", nil)
				}
				matchLen := int(lenBase[li]) + int(ex)

				dsym, ok := dt.decode(r)
				if !ok || int(dsym) >= len(dstBase) {
					return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid deflate distance code", nil)
				}
				dex, ok := r.readBits(uint(dstExtra[dsym]))
				if !ok {
					return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated deflate distance extra bits", nil)
				}
				dist := int(dstBase[dsym]) + int(dex)
				if dist <= 0 || dist > len(out) {
					return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid deflate backreference distance", nil)
				}
				if len(out)+matchLen > maxBytes {
					return nil, errcode.New(errcode.RPCTooLarge, "grpcws: decompressed LPM exceeds max message bytes", nil)
				}
				for i := 0; i < matchLen; i++ {
					out = append(out, out[len(out)-dist])
				}
			}
		default:
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: reserved deflate block type", nil)
		}
		if bfinal == 1 {
			break
		}
	}
	return out, nil
}

func readDynamicTables(r *bitReader) (*huffTable, *huffTable, error) {
	hlitBits, ok1 := r.readBits(5)
	hdistBits, ok2 := r.readBits(5)
	hclenBits, ok3 := r.readBits(4)
	if !ok1 || !ok2 || !ok3 {
		return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated dynamic huffman header", nil)
	}
	hlit := int(hlitBits) + 257
	hdist := int(hdistBits) + 1
	hclen := int(hclenBits) + 4
	if hlit > 286 || hdist > 30 {
		return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid dynamic huffman counts", nil)
	}

	var clLens [19]uint8
	for i := 0; i < hclen; i++ {
		v, ok := r.readBits(3)
		if !ok {
			return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated code-length table", nil)
		}
		clLens[clOrder[i]] = uint8(v)
	}
	clTable, ok := buildHuff(clLens[:])
	if !ok {
		return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid code-length table", nil)
	}

	total := hlit + hdist
	lens := make([]uint8, 0, total)
	for len(lens) < total {
		sym, ok := clTable.decode(r)
		if !ok {
			return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: corrupt dynamic huffman code length", nil)
		}
		switch {
		case sym < 16:
			lens = append(lens, uint8(sym))
		case sym == 16:
			if len(lens) == 0 {
				return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid repeat in dynamic huffman", nil)
			}
			rep, ok := r.readBits(2)
			if !ok {
				return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated dynamic huffman repeat", nil)
			}
			prev := lens[len(lens)-1]
			for i := 0; i < int(rep)+3 && len(lens) < total; i++ {
				lens = append(lens, prev)
			}
		case sym == 17:
			rep, ok := r.readBits(3)
			if !ok {
				return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated dynamic huffman zero repeat", nil)
			}
			for i := 0; i < int(rep)+3 && len(lens) < total; i++ {
				lens = append(lens, 0)
			}
		case sym == 18:
			rep, ok := r.readBits(7)
			if !ok {
				return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated dynamic huffman long zero repeat", nil)
			}
			for i := 0; i < int(rep)+11 && len(lens) < total; i++ {
				lens = append(lens, 0)
			}
		default:
			return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid code-length symbol", nil)
		}
	}
	lt, okL := buildHuff(lens[:hlit])
	dt, okD := buildHuff(lens[hlit:])
	if !okL || !okD {
		return nil, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid dynamic huffman tree", nil)
	}
	return lt, dt, nil
}
