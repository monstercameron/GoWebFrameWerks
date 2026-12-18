// Package simdfast provides hardware-accelerated SIMD byte-scanning and
// columnar reduction kernels via Go's experimental simd/archsimd package
// (ARM64 NEON, WebAssembly simd128, and AMD64 AVX2), with a zero-overhead
// pure-Go scalar fallback when GOEXPERIMENT=simd is disabled.
//
// This package intentionally imports ONLY simd/archsimd (never simd),
// preserving zero fmt/reflect/regexp dependencies on GOOS=js GOARCH=wasm.
package simdfast

// findHTMLEscapeTextScalar returns the index of the first '&', '<', or '>' in s, or -1.
func findHTMLEscapeTextScalar(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= '>' && (c == '&' || c == '<' || c == '>') {
			return i
		}
	}
	return -1
}

// findHTMLEscapeAttrScalar returns the index of the first '&', '<', '>', '"', or '\” in s, or -1.
func findHTMLEscapeAttrScalar(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= '>' && (c == '&' || c == '<' || c == '>' || c == '"' || c == '\'') {
			return i
		}
	}
	return -1
}

// findCSSUnsafeByteScalar returns the index of the first ';', '{', '}', '\\', '"', '\”, '<', or '\x00' in s, or -1.
func findCSSUnsafeByteScalar(s string) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ';', '{', '}', '\\', '"', '\'', '<', 0:
			return i
		}
	}
	return -1
}

// findURLSpecialByteScalar returns the index of the first byte <= 0x20, ':', or 0x7f in s, or -1.
func findURLSpecialByteScalar(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == ':' || c == 0x7f {
			return i
		}
	}
	return -1
}

// sumUint32Scalar computes the exact 64-bit sum of xs.
func sumUint32Scalar(xs []uint32) uint64 {
	var sum uint64
	for _, x := range xs {
		sum += uint64(x)
	}
	return sum
}

// countByteEqScalar returns the number of elements in xs equal to target.
func countByteEqScalar(xs []uint8, target uint8) int {
	count := 0
	for _, x := range xs {
		if x == target {
			count++
		}
	}
	return count
}
