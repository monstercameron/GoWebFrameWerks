//go:build goexperiment.simd && amd64

package simdfast

import (
	"math/bits"
	"simd/archsimd"
	"unsafe"
)

// Enabled reports whether hardware SIMD kernels are active in this build.
const Enabled = true

// FindHTMLEscapeText returns the index of the first '&', '<', or '>' in s, or -1.
func FindHTMLEscapeText(s string) int {
	n := len(s)
	if n < 32 || !archsimd.X86.AVX2() {
		return findHTMLEscapeTextScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	vAmp := archsimd.BroadcastUint8x32('&')
	vLt := archsimd.BroadcastUint8x32('<')
	vGt := archsimd.BroadcastUint8x32('>')

	i := 0
	for ; i+32 <= n; i += 32 {
		v := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i)))
		m := v.Equal(vAmp).Or(v.Equal(vLt)).Or(v.Equal(vGt))
		if mask := m.ToBits(); mask != 0 {
			return i + bits.TrailingZeros32(mask)
		}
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
	if n < 32 || !archsimd.X86.AVX2() {
		return findHTMLEscapeAttrScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	vAmp := archsimd.BroadcastUint8x32('&')
	vLt := archsimd.BroadcastUint8x32('<')
	vGt := archsimd.BroadcastUint8x32('>')
	vQuot := archsimd.BroadcastUint8x32('"')
	vApos := archsimd.BroadcastUint8x32('\'')

	i := 0
	for ; i+32 <= n; i += 32 {
		v := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i)))
		m := v.Equal(vAmp).Or(v.Equal(vLt)).Or(v.Equal(vGt)).Or(v.Equal(vQuot)).Or(v.Equal(vApos))
		if mask := m.ToBits(); mask != 0 {
			return i + bits.TrailingZeros32(mask)
		}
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
	if n < 32 || !archsimd.X86.AVX2() {
		return findCSSUnsafeByteScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	vSemi := archsimd.BroadcastUint8x32(';')
	vLBrace := archsimd.BroadcastUint8x32('{')
	vRBrace := archsimd.BroadcastUint8x32('}')
	vSlash := archsimd.BroadcastUint8x32('\\')
	vQuot := archsimd.BroadcastUint8x32('"')
	vApos := archsimd.BroadcastUint8x32('\'')
	vLt := archsimd.BroadcastUint8x32('<')
	vNul := archsimd.BroadcastUint8x32(0)

	i := 0
	for ; i+32 <= n; i += 32 {
		v := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i)))
		m := v.Equal(vSemi).Or(v.Equal(vLBrace)).Or(v.Equal(vRBrace)).Or(v.Equal(vSlash)).
			Or(v.Equal(vQuot)).Or(v.Equal(vApos)).Or(v.Equal(vLt)).Or(v.Equal(vNul))
		if mask := m.ToBits(); mask != 0 {
			return i + bits.TrailingZeros32(mask)
		}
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
	if n < 32 || !archsimd.X86.AVX2() {
		return findURLSpecialByteScalar(s)
	}
	base := unsafe.Pointer(unsafe.StringData(s))
	v20 := archsimd.BroadcastUint8x32(0x20)
	vZero := archsimd.BroadcastUint8x32(0)
	vColon := archsimd.BroadcastUint8x32(':')
	v7f := archsimd.BroadcastUint8x32(0x7f)

	i := 0
	for ; i+32 <= n; i += 32 {
		v := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i)))
		// Unsigned saturating subtract by 0x20 equals 0 iff byte <= 0x20.
		m := v.SubSaturated(v20).Equal(vZero).Or(v.Equal(vColon)).Or(v.Equal(v7f))
		if mask := m.ToBits(); mask != 0 {
			return i + bits.TrailingZeros32(mask)
		}
	}
	if i < n {
		if tail := findURLSpecialByteScalar(s[i:]); tail >= 0 {
			return i + tail
		}
	}
	return -1
}

// SumUint32 returns the exact 64-bit sum of xs using AVX2 256-bit widening accumulators.
func SumUint32(xs []uint32) uint64 {
	n := len(xs)
	if n < 8 || !archsimd.X86.AVX2() {
		return sumUint32Scalar(xs)
	}
	base := unsafe.Pointer(unsafe.SliceData(xs))
	maskLo32 := archsimd.BroadcastUint64x4(0xffffffff)
	var accLo, accHi archsimd.Uint64x4

	i := 0
	for ; i+8 <= n; i += 8 {
		v := archsimd.LoadUint32x8Array((*[8]uint32)(unsafe.Add(base, uintptr(i)*4))).ReshapeToUint64s()
		accLo = accLo.Add(v.And(maskLo32))
		accHi = accHi.Add(v.ShiftAllRight(32))
	}
	sumVec := accLo.Add(accHi)
	red := sumVec.GetLo().Add(sumVec.GetHi())
	sum := red.GetElem(0) + red.GetElem(1)
	for ; i < n; i++ {
		sum += uint64(xs[i])
	}
	return sum
}

// CountByteEq returns the number of elements in xs equal to target using AVX2 VPMOVMSKB + POPCNT.
func CountByteEq(xs []uint8, target uint8) int {
	n := len(xs)
	if n < 32 || !archsimd.X86.AVX2() {
		return countByteEqScalar(xs, target)
	}
	base := unsafe.Pointer(unsafe.SliceData(xs))
	vt := archsimd.BroadcastUint8x32(target)

	total := 0
	i := 0
	for ; i+64 <= n; i += 64 {
		v0 := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i)))
		v1 := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i+32)))
		total += bits.OnesCount32(v0.Equal(vt).ToBits()) + bits.OnesCount32(v1.Equal(vt).ToBits())
	}
	if i+32 <= n {
		v := archsimd.LoadUint8x32Array((*[32]uint8)(unsafe.Add(base, i)))
		total += bits.OnesCount32(v.Equal(vt).ToBits())
		i += 32
	}
	if i < n {
		total += countByteEqScalar(xs[i:], target)
	}
	return total
}
