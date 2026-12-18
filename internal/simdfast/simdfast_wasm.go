//go:build goexperiment.simd && wasm

package simdfast

import (
	"math/bits"
	"simd/archsimd"
	"unsafe"
)

// Enabled reports whether hardware SIMD kernels are active in this build.
const Enabled = true

// Plain Go lookup tables (never package-level archsimd vectors) for nibble-based
// Wasm i8x16.swizzle matching.
var (
	attrLoTable = [16]int8{
		0x2: 0x01, // '"'
		0x6: 0x02, // '&'
		0x7: 0x04, // '\''
		0xc: 0x08, // '<'
		0xe: 0x10, // '>'
	}
	attrHiTable = [16]int8{
		0x2: 0x01 | 0x02 | 0x04, // '"', '&', '\''
		0x3: 0x08 | 0x10,        // '<', '>'
	}

	cssLoTable = [16]int8{
		0x0: 0x01,        // '\x00'
		0x2: 0x02,        // '"'
		0x7: 0x04,        // '\''
		0xb: 0x08 | 0x40, // ';', '{'
		0xc: 0x10 | 0x20, // '<', '\\'
		0xd: -128,        // '}' (0x80 as int8)
	}
	cssHiTable = [16]int8{
		0x0: 0x01,        // '\x00'
		0x2: 0x02 | 0x04, // '"', '\''
		0x3: 0x08 | 0x10, // ';', '<'
		0x5: 0x20,        // '\\'
		0x7: -64,         // '{' | '}' (0x40 | 0x80 = 0xc0 as int8)
	}
)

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
	loTbl := archsimd.LoadInt8x16Array(&attrLoTable)
	hiTbl := archsimd.LoadInt8x16Array(&attrHiTable)
	v0f := archsimd.BroadcastUint8x16(0x0f)

	i := 0
	for ; i+32 <= n; i += 32 {
		v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
		h0 := loTbl.LookupOrZero(v0.And(v0f).BitsToInt8()).And(hiTbl.LookupOrZero(v0.ShiftAllRight(4).BitsToInt8())).ToBits()
		h1 := loTbl.LookupOrZero(v1.And(v0f).BitsToInt8()).And(hiTbl.LookupOrZero(v1.ShiftAllRight(4).BitsToInt8())).ToBits()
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
		h := loTbl.LookupOrZero(v.And(v0f).BitsToInt8()).And(hiTbl.LookupOrZero(v.ShiftAllRight(4).BitsToInt8())).ToBits()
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
	loTbl := archsimd.LoadInt8x16Array(&cssLoTable)
	hiTbl := archsimd.LoadInt8x16Array(&cssHiTable)
	v0f := archsimd.BroadcastUint8x16(0x0f)

	i := 0
	for ; i+32 <= n; i += 32 {
		v0 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i+16)))
		h0 := loTbl.LookupOrZero(v0.And(v0f).BitsToInt8()).And(hiTbl.LookupOrZero(v0.ShiftAllRight(4).BitsToInt8())).ToBits()
		h1 := loTbl.LookupOrZero(v1.And(v0f).BitsToInt8()).And(hiTbl.LookupOrZero(v1.ShiftAllRight(4).BitsToInt8())).ToBits()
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
		h := loTbl.LookupOrZero(v.And(v0f).BitsToInt8()).And(hiTbl.LookupOrZero(v.ShiftAllRight(4).BitsToInt8())).ToBits()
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

// SumUint32 returns the exact 64-bit sum of xs using Wasm simd128 widening accumulators.
func SumUint32(xs []uint32) uint64 {
	n := len(xs)
	if n < 4 {
		return sumUint32Scalar(xs)
	}
	base := unsafe.Pointer(unsafe.SliceData(xs))
	var accLo, accHi archsimd.Uint64x2

	i := 0
	for ; i+4 <= n; i += 4 {
		v := archsimd.LoadUint32x4Array((*[4]uint32)(unsafe.Add(base, uintptr(i)*4)))
		accLo = accLo.Add(v.ExtendLo2ToUint64())
		accHi = accHi.Add(v.ExtendHi2ToUint64())
	}
	totalVec := accLo.Add(accHi)
	sum := totalVec.GetElem(0) + totalVec.GetElem(1)
	for ; i < n; i++ {
		sum += uint64(xs[i])
	}
	return sum
}

func flushCountVecWasm(acc archsimd.Uint8x16) int {
	s16 := acc.ExtendLo8ToUint16().Add(acc.ExtendHi8ToUint16())
	s32 := s16.ExtendLo4ToUint32().Add(s16.ExtendHi4ToUint32())
	return int(s32.GetElem(0) + s32.GetElem(1) + s32.GetElem(2) + s32.GetElem(3))
}

// CountByteEq returns the number of elements in xs equal to target using Wasm simd128.
func CountByteEq(xs []uint8, target uint8) int {
	n := len(xs)
	if n < 16 {
		return countByteEqScalar(xs, target)
	}
	base := unsafe.Pointer(unsafe.SliceData(xs))
	vt := archsimd.BroadcastUint8x16(target)

	total := 0
	i := 0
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
			acc = acc.Sub(v0.Equal(vt).ToInt8x16().ToBits())
			acc = acc.Sub(v1.Equal(vt).ToInt8x16().ToBits())
			acc = acc.Sub(v2.Equal(vt).ToInt8x16().ToBits())
			acc = acc.Sub(v3.Equal(vt).ToInt8x16().ToBits())
		}
		total += flushCountVecWasm(acc)
	}
	if i+16 <= n {
		var acc archsimd.Uint8x16
		for ; i+16 <= n; i += 16 {
			v := archsimd.LoadUint8x16Array((*[16]uint8)(unsafe.Add(base, i)))
			acc = acc.Sub(v.Equal(vt).ToInt8x16().ToBits())
		}
		total += flushCountVecWasm(acc)
	}
	if i < n {
		total += countByteEqScalar(xs[i:], target)
	}
	return total
}
