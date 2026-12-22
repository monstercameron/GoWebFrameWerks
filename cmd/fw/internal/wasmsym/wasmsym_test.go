package wasmsym

import (
	"bytes"
	"testing"
)

func TestCheckVersion(t *testing.T) {
	ok := map[string]int{"go1.25.5": 25, "go1.26.0": 26, "go1.27.5": 27}
	for v, want := range ok {
		got, err := checkVersion(v)
		if err != nil || got != want {
			t.Errorf("checkVersion(%q) = %d, %v; want %d, nil", v, got, err, want)
		}
	}
	// go1.24 predates the layout, and go1.28rc1 changed the Wasm PC encoding
	// (1<<63 + PC_F<<16 plus a call_indirect table handle), so both are refused.
	for _, v := range []string{"", "devel", "go1.24.9", "go1.28rc1", "go1.29.0", "go2.0"} {
		if _, err := checkVersion(v); err == nil {
			t.Errorf("checkVersion(%q) accepted an unsupported release", v)
		}
	}
}

func TestULEBBounds(t *testing.T) {
	tests := []struct {
		name string
		b    []byte
		bits uint
		want uint64
		fail bool
	}{
		{name: "max u32", b: []byte{0xff, 0xff, 0xff, 0xff, 0x0f}, bits: 32, want: 0xffffffff},
		{name: "u32 overflow in fifth byte", b: []byte{0xff, 0xff, 0xff, 0xff, 0x1f}, bits: 32, fail: true},
		{name: "sixth byte past width", b: []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x00}, bits: 32, fail: true},
		{name: "truncated", b: []byte{0x80, 0x80}, bits: 32, fail: true},
		{name: "empty", b: nil, bits: 32, fail: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &reader{b: tt.b, end: len(tt.b)}
			got, err := r.uleb(tt.bits)
			if tt.fail {
				if err == nil {
					t.Fatalf("uleb = %d, want an error", got)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("uleb = %d, %v; want %d", got, err, tt.want)
			}
		})
	}
}

func TestOpenRejectsMalformed(t *testing.T) {
	header := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
	tests := map[string][]byte{
		"empty":        nil,
		"bad magic":    []byte{0x00, 'x', 's', 'm', 0x01, 0x00, 0x00, 0x00},
		"bad version":  []byte{0x00, 'a', 's', 'm', 0x02, 0x00, 0x00, 0x00},
		"truncated":    append(bytes.Clone(header), 0x01, 0x80),
		"no producers": header,
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Open(data); err == nil {
				t.Fatal("Open accepted malformed or non-Go input")
			}
		})
	}
}

func FuzzOpen(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00})
	f.Add([]byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00, 0x01, 0xff, 0xff, 0xff, 0xff, 0x0f})
	f.Fuzz(func(t *testing.T, data []byte) {
		// Open must return an error or a module; it must never panic.
		m, err := Open(data)
		if err == nil && m == nil {
			t.Fatal("Open returned nil module and nil error")
		}
	})
}

func FuzzDecodeBody(f *testing.F) {
	f.Add([]byte{0x20, 0x00, 0x0e, 0x01, 0x00, 0x0b, 0x0b})
	f.Add([]byte{0x02, 0x40, 0x20, 0x00, 0x0e, 0x00, 0x0b, 0x0b})
	f.Add([]byte{0xfc, 0x0a, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, code []byte) {
		// decodeBody reads one function body; it must bound its work and
		// never index outside code.
		_, _ = decodeBody(code, 0, len(code))
	})
}
