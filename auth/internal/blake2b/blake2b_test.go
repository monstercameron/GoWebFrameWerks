package blake2b

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// TestVectors pins digests. The "abc" BLAKE2b-512 case is RFC 7693 Appendix A.
// The others were produced by Python's hashlib.blake2b (an independent
// implementation); they cover the empty input, the 128-byte block boundary, and
// multi-block inputs.
func TestVectors(t *testing.T) {
	seq := make([]byte, 255)
	for i := range seq {
		seq[i] = byte(i)
	}
	tests := []struct {
		name string
		in   []byte
		size int
		want string
		src  string
	}{
		{"abc-512", []byte("abc"), 64,
			"ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d17d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923",
			"RFC 7693 Appendix A"},
		{"empty-512", nil, 64,
			"786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419d25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce",
			"python hashlib"},
		{"abc-256", []byte("abc"), 32,
			"bddd813c634239723171ef3fee98579b94964e3bb1cb3e427262c8c068d52319",
			"python hashlib"},
		{"a200-384", bytes.Repeat([]byte("a"), 200), 48,
			"95626f5748cefc58a0fb5f7d708a7d980ebea42348848f53648a980822679cd081fdaf6713885f3340ccb733207bbdec",
			"python hashlib"},
		{"a128-512", bytes.Repeat([]byte("a"), 128), 64,
			"fc6c71f688f43ea7d60817478808f3cac753e61571865c95adbc2d9122c943a76b92c2cb1047ef3fe7bf6e436ec1d0a99a9e5b216780bf7fed9d7ca91d3a8f3b",
			"python hashlib"},
		{"a256-512", bytes.Repeat([]byte("a"), 256), 64,
			"0eee13d0c73a2710c5015a8b4be0a16120bb88f826b662951ffe4b3b81441cfdce1f712c58e237dba72a0dad7f9c86b9745ea0b4b3b850ff3a260fb7df9d3e81",
			"python hashlib"},
		{"abc60-8bit", bytes.Repeat([]byte("abc"), 60), 1, "60", "python hashlib"},
		{"seq255-128", seq, 16, "192657d8c2d07da4ee7beb8c6f9951f4", "python hashlib"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := New(tc.size)
			d.Write(tc.in)
			got := hex.EncodeToString(d.Sum(nil))
			if got != tc.want {
				t.Fatalf("got %s, want %s (source: %s)", got, tc.want, tc.src)
			}
		})
	}
}

// TestStreamingMatchesOneShot checks that writes split at block boundaries
// produce the same digest, and that Sum does not change the state.
func TestStreamingMatchesOneShot(t *testing.T) {
	msg := bytes.Repeat([]byte("0123456789abcdef"), 20) // 320 bytes, three blocks
	want := New(64)
	want.Write(msg)
	wantSum := want.Sum(nil)
	for _, chunk := range []int{1, 7, 64, 127, 128, 129, 300} {
		d := New(64)
		for off := 0; off < len(msg); off += chunk {
			end := min(off+chunk, len(msg))
			d.Write(msg[off:end])
		}
		if got := d.Sum(nil); !bytes.Equal(got, wantSum) {
			t.Fatalf("chunk %d: got %x, want %x", chunk, got, wantSum)
		}
	}
	d := New(64)
	d.Write(msg[:200])
	_ = d.Sum(nil)
	d.Write(msg[200:])
	if got := d.Sum(nil); !bytes.Equal(got, wantSum) {
		t.Fatalf("Sum changed state: got %x, want %x", got, wantSum)
	}
}

func TestNewRejectsBadSize(t *testing.T) {
	for _, size := range []int{0, 65, -1} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("New(%d) did not panic", size)
				}
			}()
			New(size)
		}()
	}
}
