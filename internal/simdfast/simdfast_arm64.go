//go:build goexperiment.simd && arm64

package simdfast

import (
	"math/bits"
	"simd/archsimd"
	"unsafe"
)

// Enabled reports whether hardware SIMD kernels are active in this build.
const Enabled = true

// Plain Go lookup tables (never package-level archsimd vectors) for nibble-based
// NEON TBL matching. Each target byte receives a distinct bit 1<<k so
// (loTable[b&0x0f] & hiTable[b>>4]) != 0 is exact with zero false positives.
var (
	// HTML attr targets: '"' (0x22), '&' (0x26), '\'' (0x27), '<' (0x3c), '>' (0x3e)
	attrLoTable = [16]uint8{
		0x2: 0x01, // '"'
		0x6: 0x02, // '&'
		0x7: 0x04, // '\''
		0xc: 0x08, // '<'
		0xe: 0x10, // '>'
	}
	attrHiTable = [16]uint8{
		0x2: 0x01 | 0x02 | 0x04, // '"', '&', '\''
		0x3: 0x08 | 0x10,        // '<', '>'
	}

	// CSS unsafe targets: '\x00' (0x00), '"' (0x22), '\'' (0x27), ';' (0x3b),
	// '<' (0x3c), '\\' (0x5c), '{' (0x7b), '}' (0x7d)
	cssLoTable = [16]uint8{
		0x0: 0x01,        // '\x00'
		0x2: 0x02,        // '"'
		0x7: 0x04,        // '\''
		0xb: 0x08 | 0x40, // ';', '{'
		0xc: 0x10 | 0x20, // '<', '\\'
		0xd: 0x80,        // '}'
	}
	cssHiTable = [16]uint8{
		0x0: 0x01,        // '\x00'
		0x2: 0x02 | 0x04, // '"', '\''
		0x3: 0x08 | 0x10, // ';', '<'
		0x5: 0x20,        // '\\'
		0x7: 0x40 | 0x80, // '{', '}'
	}
)

// firstNonZeroLaneUint8x16 returns the lowest index (0..15) of a nonzero byte
// in v, or -1 if all 16 bytes are zero.
func firstNonZeroLaneUint8x16(v archsimd.Uint8x16) int {
	u := v.ReshapeToUint64s()
	lo := u.GetElem(0)
	if lo != 0 {
		return bits.TrailingZeros64(lo) >> 3
	}
	hi := u.GetElem(1)
	if hi != 0 {
		return 8 + (bits.TrailingZeros64(hi) >> 3)
	}
	return -1
}

// FindHTMLEscapeText returns the index of the first '&', '<', or '>' in s, or -1.
func FindHTMLEscapeText(s string) int {
	n := len(s)
	if n < 16 {
		return findHTMLEscapeTextScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	vAmp := archsimd.BroadcastUint8x16('&')
	vLt := archsimd.BroadcastUint8x16('<')
	vGt := archsimd.BroadcastUint8x16('>')

	i := 0
	for ; i+32 <= n; i += 32 {
		v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
		m0 := v0.Equal(vAmp).Or(v0.Equal(vLt)).Or(v0.Equal(vGt))
		m1 := v1.Equal(vAmp).Or(v1.Equal(vLt)).Or(v1.Equal(vGt))
		u := m0.Or(m1).ToInt8x16().ToBits().ReshapeToUint64s()
		if (u.GetElem(0) | u.GetElem(1)) != 0 {
			if lane := firstNonZeroLaneUint8x16(m0.ToInt8x16().ToBits()); lane >= 0 {
				return i + lane
			}
			return i + 16 + firstNonZeroLaneUint8x16(m1.ToInt8x16().ToBits())
		}
	}
	if i+16 <= n {
		v := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		m := v.Equal(vAmp).Or(v.Equal(vLt)).Or(v.Equal(vGt))
		if lane := firstNonZeroLaneUint8x16(m.ToInt8x16().ToBits()); lane >= 0 {
			return i + lane
		}
		i += 16
	}
	if i < n {
		if tail := findHTMLEscapeTextScalar(s[i:]); tail >= 0 {
			return i + tail
		}
	}
	return -1
}

// FindHTMLEscapeAttr returns the index of the first '&', '<', '>', '"', or '\” in s, or -1.
func FindHTMLEscapeAttr(s string) int {
	n := len(s)
	if n < 16 {
		return findHTMLEscapeAttrScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	loTbl := archsimd.LoadUint8x16Array(&attrLoTable)
	hiTbl := archsimd.LoadUint8x16Array(&attrHiTable)
	v0f := archsimd.BroadcastUint8x16(0x0f)

	i := 0
	for ; i+32 <= n; i += 32 {
		v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
		h0 := loTbl.LookupOrZero(v0.And(v0f)).And(hiTbl.LookupOrZero(v0.ShiftAllRight(4)))
		h1 := loTbl.LookupOrZero(v1.And(v0f)).And(hiTbl.LookupOrZero(v1.ShiftAllRight(4)))
		u := h0.Or(h1).ReshapeToUint64s()
		if (u.GetElem(0) | u.GetElem(1)) != 0 {
			if lane := firstNonZeroLaneUint8x16(h0); lane >= 0 {
				return i + lane
			}
			return i + 16 + firstNonZeroLaneUint8x16(h1)
		}
	}
	if i+16 <= n {
		v := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		h := loTbl.LookupOrZero(v.And(v0f)).And(hiTbl.LookupOrZero(v.ShiftAllRight(4)))
		if lane := firstNonZeroLaneUint8x16(h); lane >= 0 {
			return i + lane
		}
		i += 16
	}
	if i < n {
		if tail := findHTMLEscapeAttrScalar(s[i:]); tail >= 0 {
			return i + tail
		}
	}
	return -1
}

// FindCSSUnsafeByte returns the index of the first ';', '{', '}', '\\', '"', '\”, '<', or '\x00' in s, or -1.
func FindCSSUnsafeByte(s string) int {
	n := len(s)
	if n < 16 {
		return findCSSUnsafeByteScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	loTbl := archsimd.LoadUint8x16Array(&cssLoTable)
	hiTbl := archsimd.LoadUint8x16Array(&cssHiTable)
	v0f := archsimd.BroadcastUint8x16(0x0f)

	i := 0
	for ; i+32 <= n; i += 32 {
		v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
		h0 := loTbl.LookupOrZero(v0.And(v0f)).And(hiTbl.LookupOrZero(v0.ShiftAllRight(4)))
		h1 := loTbl.LookupOrZero(v1.And(v0f)).And(hiTbl.LookupOrZero(v1.ShiftAllRight(4)))
		u := h0.Or(h1).ReshapeToUint64s()
		if (u.GetElem(0) | u.GetElem(1)) != 0 {
			if lane := firstNonZeroLaneUint8x16(h0); lane >= 0 {
				return i + lane
			}
			return i + 16 + firstNonZeroLaneUint8x16(h1)
		}
	}
	if i+16 <= n {
		v := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		h := loTbl.LookupOrZero(v.And(v0f)).And(hiTbl.LookupOrZero(v.ShiftAllRight(4)))
		if lane := firstNonZeroLaneUint8x16(h); lane >= 0 {
			return i + lane
		}
		i += 16
	}
	if i < n {
		if tail := findCSSUnsafeByteScalar(s[i:]); tail >= 0 {
			return i + tail
		}
	}
	return -1
}

// FindURLSpecialByte returns the index of the first byte <= 0x20, ':', or 0x7f in s, or -1.
func FindURLSpecialByte(s string) int {
	n := len(s)
	if n < 16 {
		return findURLSpecialByteScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	v20 := archsimd.BroadcastUint8x16(0x20)
	vColon := archsimd.BroadcastUint8x16(':')
	v7f := archsimd.BroadcastUint8x16(0x7f)

	i := 0
	for ; i+32 <= n; i += 32 {
		v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
		m0 := v0.LessEqual(v20).Or(v0.Equal(vColon)).Or(v0.Equal(v7f))
		m1 := v1.LessEqual(v20).Or(v1.Equal(vColon)).Or(v1.Equal(v7f))
		u := m0.Or(m1).ToInt8x16().ToBits().ReshapeToUint64s()
		if (u.GetElem(0) | u.GetElem(1)) != 0 {
			if lane := firstNonZeroLaneUint8x16(m0.ToInt8x16().ToBits()); lane >= 0 {
				return i + lane
			}
			return i + 16 + firstNonZeroLaneUint8x16(m1.ToInt8x16().ToBits())
		}
	}
	if i+16 <= n {
		v := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		m := v.LessEqual(v20).Or(v.Equal(vColon)).Or(v.Equal(v7f))
		if lane := firstNonZeroLaneUint8x16(m.ToInt8x16().ToBits()); lane >= 0 {
			return i + lane
		}
		i += 16
	}
	if i < n {
		if tail := findURLSpecialByteScalar(s[i:]); tail >= 0 {
			return i + tail
		}
	}
	return -1
}

// SumUint32 returns the exact 64-bit sum of xs using NEON 64-bit widening accumulators.
func SumUint32(xs []uint32) uint64 {
	n := len(xs)
	if n < 4 {
		return sumUint32Scalar(xs)
	}
	base := unsafe.Pointer(unsafe.SliceData(xs))
	maskLo32 := archsimd.BroadcastUint64x2(0xffffffff)
	var accLo0, accHi0, accLo1, accHi1 archsimd.Uint64x2

	i := 0
	for ; i+8 <= n; i += 8 {
		v0 := archsimd.LoadUint32x4Array((*[4]uint32)(unsafe.Add(base, uintptr(i)*4))).ReshapeToUint64s()
		v1 := archsimd.LoadUint32x4Array((*[4]uint32)(unsafe.Add(base, uintptr(i+4)*4))).ReshapeToUint64s()
		accLo0 = accLo0.Add(v0.And(maskLo32))
		accHi0 = accHi0.Add(v0.ShiftAllRight(32))
		accLo1 = accLo1.Add(v1.And(maskLo32))
		accHi1 = accHi1.Add(v1.ShiftAllRight(32))
	}
	if i+4 <= n {
		v := archsimd.LoadUint32x4Array((*[4]uint32)(unsafe.Add(base, uintptr(i)*4))).ReshapeToUint64s()
		accLo0 = accLo0.Add(v.And(maskLo32))
		accHi0 = accHi0.Add(v.ShiftAllRight(32))
		i += 4
	}
	totalVec := accLo0.Add(accHi0).Add(accLo1.Add(accHi1))
	sum := totalVec.GetElem(0) + totalVec.GetElem(1)
	for ; i < n; i++ {
		sum += uint64(xs[i])
	}
	return sum
}

// CountByteEq returns the number of elements in xs equal to target using
// NEON 64-byte unrolled byte accumulators flushed every 4,032 bytes.
func CountByteEq(xs []uint8, target uint8) int {
	n := len(xs)
	if n < 16 {
		return countByteEqScalar(xs, target)
	}
	base := unsafe.Pointer(unsafe.SliceData(xs))
	vt := archsimd.BroadcastUint8x16(target)
	maskLo8 := archsimd.BroadcastUint16x8(0x00ff)

	total := 0
	i := 0
	// Inner loop unrolls 4x16=64 bytes per step; at most 63 steps (4,032 bytes)
	// before flushing so each uint8 lane stays <= 252 (never overflows 255).
	for i+64 <= n {
		var acc archsimd.Uint8x16
		end := i + 63*64
		if end > n {
			end = i + ((n - i) &^ 63)
		}
		for ; i < end; i += 64 {
			v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
			v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
			v2 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+32)))
			v3 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+48)))
			// Equal mask is 0xFF (-1) on match, 0x00 on mismatch; Sub adds +1 per match.
			acc = acc.Sub(v0.Equal(vt).ToInt8x16().ToBits())
			acc = acc.Sub(v1.Equal(vt).ToInt8x16().ToBits())
			acc = acc.Sub(v2.Equal(vt).ToInt8x16().ToBits())
			acc = acc.Sub(v3.Equal(vt).ToInt8x16().ToBits())
		}
		acc16 := acc.ReshapeToUint16s()
		total += int(acc16.And(maskLo8).ReduceSum()) + int(acc16.ShiftAllRight(8).ReduceSum())
	}
	if i+16 <= n {
		var acc archsimd.Uint8x16
		for ; i+16 <= n; i += 16 {
			v := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
			acc = acc.Sub(v.Equal(vt).ToInt8x16().ToBits())
		}
		acc16 := acc.ReshapeToUint16s()
		total += int(acc16.And(maskLo8).ReduceSum()) + int(acc16.ShiftAllRight(8).ReduceSum())
	}
	if i < n {
		total += countByteEqScalar(xs[i:], target)
	}
	return total
}
