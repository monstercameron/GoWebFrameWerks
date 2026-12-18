package simdfast

import (
	"strings"
	"testing"
)

func TestEnabledFlag(t *testing.T) {
	t.Logf("simdfast.Enabled = %v", Enabled)
}

func TestFindHTMLEscapeTextDifferential(t *testing.T) {
	// Empty and single-byte exhaustive check (all 256 byte values)
	if got := FindHTMLEscapeText(""); got != -1 {
		t.Fatalf("empty string: got %d, want -1", got)
	}
	for b := 0; b < 256; b++ {
		s := string([]byte{byte(b)})
		if got, want := FindHTMLEscapeText(s), findHTMLEscapeTextScalar(s); got != want {
			t.Fatalf("byte 0x%02x: got %d, want %d", b, got, want)
		}
	}

	// Exhaustive 256-byte scan placed inside 32-byte vectors to verify zero false positives
	for b := 0; b < 256; b++ {
		buf := make([]byte, 64)
		for i := range buf {
			buf[i] = 'a'
		}
		buf[17] = byte(b)
		buf[49] = byte(b)
		s := string(buf)
		if got, want := FindHTMLEscapeText(s), findHTMLEscapeTextScalar(s); got != want {
			t.Fatalf("64-byte buf with byte 0x%02x: got %d, want %d", b, got, want)
		}
	}

	// Lengths 0..512 with every target byte at every lane offset 0..31 and end
	targets := []byte{'&', '<', '>'}
	for length := 0; length <= 512; length++ {
		base := strings.Repeat("a", length)
		if got, want := FindHTMLEscapeText(base), findHTMLEscapeTextScalar(base); got != want {
			t.Fatalf("clean len=%d: got %d, want %d", length, got, want)
		}
		if length == 0 {
			continue
		}
		for _, ch := range targets {
			for off := 0; off < 32 && off < length; off++ {
				buf := []byte(base)
				buf[off] = ch
				s := string(buf)
				if got, want := FindHTMLEscapeText(s), findHTMLEscapeTextScalar(s); got != want {
					t.Fatalf("len=%d ch=%q off=%d: got %d, want %d", length, ch, off, got, want)
				}
			}
			// Also test at very last byte and near tail boundary
			for _, pos := range []int{length - 1, length / 2} {
				buf := []byte(base)
				buf[pos] = ch
				s := string(buf)
				if got, want := FindHTMLEscapeText(s), findHTMLEscapeTextScalar(s); got != want {
					t.Fatalf("len=%d ch=%q pos=%d: got %d, want %d", length, ch, pos, got, want)
				}
			}
		}
	}

	// Unicode/UTF-8 and adversarial inputs
	cases := []string{
		"Hello, 世界! 🚀 日本語テスト文字列で十分長いテキストを作成する",
		"Hello, 世界! 🚀 日本語テスト <script>alert(1)</script>",
		"\"quotes\" and 'single quotes' are NOT text escapes in long text buffers 0123456789abcdef",
		"0123456789abcdef0123456789abcdef&<>",
		"0123456789abcdef0123456789abcdef>",
	}
	for _, s := range cases {
		if got, want := FindHTMLEscapeText(s), findHTMLEscapeTextScalar(s); got != want {
			t.Fatalf("case %q: got %d, want %d", s, got, want)
		}
	}
}

func TestFindHTMLEscapeAttrDifferential(t *testing.T) {
	if got := FindHTMLEscapeAttr(""); got != -1 {
		t.Fatalf("empty string: got %d, want -1", got)
	}
	// Exhaustive all 256 byte values in 64-byte SIMD buffer (proves nibble table exactness!)
	for b := 0; b < 256; b++ {
		buf := make([]byte, 64)
		for i := range buf {
			buf[i] = 'x'
		}
		buf[15] = byte(b)
		buf[33] = byte(b)
		s := string(buf)
		if got, want := FindHTMLEscapeAttr(s), findHTMLEscapeAttrScalar(s); got != want {
			t.Fatalf("64-byte buf with byte 0x%02x: got %d, want %d", b, got, want)
		}
	}

	targets := []byte{'&', '<', '>', '"', '\''}
	for length := 0; length <= 512; length++ {
		base := strings.Repeat("z", length)
		if got, want := FindHTMLEscapeAttr(base), findHTMLEscapeAttrScalar(base); got != want {
			t.Fatalf("clean len=%d: got %d, want %d", length, got, want)
		}
		if length == 0 {
			continue
		}
		for _, ch := range targets {
			for off := 0; off < 32 && off < length; off++ {
				buf := []byte(base)
				buf[off] = ch
				s := string(buf)
				if got, want := FindHTMLEscapeAttr(s), findHTMLEscapeAttrScalar(s); got != want {
					t.Fatalf("len=%d ch=%q off=%d: got %d, want %d", length, ch, off, got, want)
				}
			}
			buf := []byte(base)
			buf[length-1] = ch
			s := string(buf)
			if got, want := FindHTMLEscapeAttr(s), findHTMLEscapeAttrScalar(s); got != want {
				t.Fatalf("len=%d ch=%q end: got %d, want %d", length, ch, got, want)
			}
		}
	}
}

func TestFindCSSUnsafeByteDifferential(t *testing.T) {
	if got := FindCSSUnsafeByte(""); got != -1 {
		t.Fatalf("empty string: got %d, want -1", got)
	}
	// Exhaustive all 256 byte values in 64-byte SIMD buffer (proves nibble table exactness!)
	for b := 0; b < 256; b++ {
		buf := make([]byte, 64)
		for i := range buf {
			buf[i] = 'a'
		}
		buf[7] = byte(b)
		buf[38] = byte(b)
		s := string(buf)
		if got, want := FindCSSUnsafeByte(s), findCSSUnsafeByteScalar(s); got != want {
			t.Fatalf("64-byte buf with byte 0x%02x: got %d, want %d", b, got, want)
		}
	}

	targets := []byte{';', '{', '}', '\\', '"', '\'', '<', 0x00}
	for length := 0; length <= 512; length++ {
		base := strings.Repeat("1px solid #e2e8f0 ", (length/18)+1)[:length]
		if got, want := FindCSSUnsafeByte(base), findCSSUnsafeByteScalar(base); got != want {
			t.Fatalf("clean len=%d: got %d, want %d", length, got, want)
		}
		if length == 0 {
			continue
		}
		for _, ch := range targets {
			for off := 0; off < 32 && off < length; off++ {
				buf := []byte(base)
				buf[off] = ch
				s := string(buf)
				if got, want := FindCSSUnsafeByte(s), findCSSUnsafeByteScalar(s); got != want {
					t.Fatalf("len=%d ch=0x%02x off=%d: got %d, want %d", length, ch, off, got, want)
				}
			}
			buf := []byte(base)
			buf[length-1] = ch
			s := string(buf)
			if got, want := FindCSSUnsafeByte(s), findCSSUnsafeByteScalar(s); got != want {
				t.Fatalf("len=%d ch=0x%02x end: got %d, want %d", length, ch, got, want)
			}
		}
	}
}

func TestFindURLSpecialByteDifferential(t *testing.T) {
	if got := FindURLSpecialByte(""); got != -1 {
		t.Fatalf("empty string: got %d, want -1", got)
	}
	// Exhaustive all 256 byte values (checks unsigned comparison for 0x00..0x20, ':', 0x7f, and 0x80..0xff!)
	for b := 0; b < 256; b++ {
		buf := make([]byte, 64)
		for i := range buf {
			buf[i] = 'a'
		}
		buf[11] = byte(b)
		buf[45] = byte(b)
		s := string(buf)
		if got, want := FindURLSpecialByte(s), findURLSpecialByteScalar(s); got != want {
			t.Fatalf("64-byte buf with byte 0x%02x: got %d, want %d", b, got, want)
		}
	}

	targets := []byte{0x00, 0x09, 0x0a, 0x0d, 0x1f, 0x20, ':', 0x7f}
	for length := 0; length <= 512; length++ {
		base := strings.Repeat("/docs/api/v1/resource", (length/21)+1)[:length]
		if got, want := FindURLSpecialByte(base), findURLSpecialByteScalar(base); got != want {
			t.Fatalf("clean len=%d: got %d, want %d", length, got, want)
		}
		if length == 0 {
			continue
		}
		for _, ch := range targets {
			for off := 0; off < 32 && off < length; off++ {
				buf := []byte(base)
				buf[off] = ch
				s := string(buf)
				if got, want := FindURLSpecialByte(s), findURLSpecialByteScalar(s); got != want {
					t.Fatalf("len=%d ch=0x%02x off=%d: got %d, want %d", length, ch, off, got, want)
				}
			}
			buf := []byte(base)
			buf[length-1] = ch
			s := string(buf)
			if got, want := FindURLSpecialByte(s), findURLSpecialByteScalar(s); got != want {
				t.Fatalf("len=%d ch=0x%02x end: got %d, want %d", length, ch, got, want)
			}
		}
	}
}

func TestSumUint32Differential(t *testing.T) {
	if got := SumUint32(nil); got != 0 {
		t.Fatalf("nil slice: got %d, want 0", got)
	}
	for n := 0; n <= 512; n++ {
		xs := make([]uint32, n)
		for i := range xs {
			// Include large values (> 2^31) to prove 64-bit widening never overflows 32 bits.
			xs[i] = uint32(0xf0000000) + uint32(i*997)
		}
		if got, want := SumUint32(xs), sumUint32Scalar(xs); got != want {
			t.Fatalf("len=%d: got %d, want %d", n, got, want)
		}
	}

	// Large 100,000-element max-uint32 overflow stress test
	big := make([]uint32, 100000)
	for i := range big {
		big[i] = ^uint32(0) - uint32(i&255)
	}
	if got, want := SumUint32(big), sumUint32Scalar(big); got != want {
		t.Fatalf("100k max-uint32: got %d, want %d", got, want)
	}
}

func TestCountByteEqDifferential(t *testing.T) {
	if got := CountByteEq(nil, 3); got != 0 {
		t.Fatalf("nil slice: got %d, want 0", got)
	}
	for n := 0; n <= 512; n++ {
		xs := make([]uint8, n)
		for i := range xs {
			xs[i] = uint8((i * 37) & 3)
		}
		for target := uint8(0); target <= 4; target++ {
			if got, want := CountByteEq(xs, target), countByteEqScalar(xs, target); got != want {
				t.Fatalf("len=%d target=%d: got %d, want %d", n, target, got, want)
			}
		}
	}

	// Stress test > 4,096 bytes with ALL bytes matching (proves uint8 accumulator flush never overflows!)
	for _, n := range []int{4031, 4032, 4033, 4096, 8192, 100000} {
		allMatch := make([]uint8, n)
		for i := range allMatch {
			allMatch[i] = 3
		}
		if got := CountByteEq(allMatch, 3); got != n {
			t.Fatalf("all-match len=%d: got %d, want %d", n, got, n)
		}
		if got := CountByteEq(allMatch, 2); got != 0 {
			t.Fatalf("zero-match len=%d: got %d, want 0", n, got)
		}
	}
}

var (
	benchSinkInt    int
	benchSinkUint64 uint64
)

func BenchmarkFindHTMLEscapeText(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps over the lazy dog 0123456789 ", 10) // 550 bytes, clean
	b.ReportAllocs()
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		benchSinkInt = FindHTMLEscapeText(s)
	}
}

func BenchmarkFindHTMLEscapeAttr(b *testing.B) {
	s := strings.Repeat("card-container flex-row items-center justify-between gap-4 ", 10) // 590 bytes, clean
	b.ReportAllocs()
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		benchSinkInt = FindHTMLEscapeAttr(s)
	}
}

func BenchmarkFindCSSUnsafeByte(b *testing.B) {
	s := strings.Repeat("linear-gradient(135deg, rgba(15, 23, 42, 0.95), rgba(30, 41, 59, 0.85)) ", 8) // 576 bytes, clean
	b.ReportAllocs()
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		benchSinkInt = FindCSSUnsafeByte(s)
	}
}

func BenchmarkFindURLSpecialByte(b *testing.B) {
	s := strings.Repeat("/api/v2/organizations/acme-corp/projects/gowebframewerks/assets/bundle.wasm", 7) // 525 bytes, clean
	b.ReportAllocs()
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		benchSinkInt = FindURLSpecialByte(s)
	}
}

func BenchmarkCountMatchingUint8(b *testing.B) {
	xs := make([]uint8, 100000)
	for i := range xs {
		xs[i] = uint8(i & 3)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(xs)))
	for b.Loop() {
		benchSinkInt = CountByteEq(xs, 3)
	}
}

func BenchmarkSumUint32(b *testing.B) {
	xs := make([]uint32, 100000)
	for i := range xs {
		xs[i] = uint32(80 + (i*17)%11920)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(xs) * 4))
	for b.Loop() {
		benchSinkUint64 = SumUint32(xs)
	}
}
