//go:build !goexperiment.simd || (!arm64 && !wasm && !amd64)

package simdfast

// Enabled reports whether hardware SIMD kernels are active in this build.
const Enabled = false

// FindHTMLEscapeText returns the index of the first '&', '<', or '>' in s, or -1.
func FindHTMLEscapeText(s string) int {
	return findHTMLEscapeTextScalar(s)
}

// FindHTMLEscapeAttr returns the index of the first '&', '<', '>', '"', or '\” in s, or -1.
func FindHTMLEscapeAttr(s string) int {
	return findHTMLEscapeAttrScalar(s)
}

// FindCSSUnsafeByte returns the index of the first ';', '{', '}', '\\', '"', '\”, '<', or '\x00' in s, or -1.
func FindCSSUnsafeByte(s string) int {
	return findCSSUnsafeByteScalar(s)
}

// FindURLSpecialByte returns the index of the first byte <= 0x20, ':', or 0x7f in s, or -1.
func FindURLSpecialByte(s string) int {
	return findURLSpecialByteScalar(s)
}

// SumUint32 returns the exact 64-bit sum of xs.
func SumUint32(xs []uint32) uint64 {
	return sumUint32Scalar(xs)
}

// CountByteEq returns the number of elements in xs equal to target.
func CountByteEq(xs []uint8, target uint8) int {
	return countByteEqScalar(xs, target)
}
