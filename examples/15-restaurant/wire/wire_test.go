package wire

import (
	"math"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	ints := []int64{0, 1, -1, 63, -64, 64, 1 << 40, -(1 << 40), math.MaxInt64, math.MinInt64}
	strs := []string{"", "a", "héllo", "مرحبا", string(make([]byte, 300))}
	var w Writer
	for _, v := range ints {
		w.Int(v)
	}
	for _, s := range strs {
		w.Str(s)
	}
	w.Bool(true)
	w.Bool(false)
	w.Uint(math.MaxUint64)
	r := NewReader(w.Text())
	for _, want := range ints {
		if got := r.Int(); got != want {
			t.Errorf("Int: got %d, want %d", got, want)
		}
	}
	for _, want := range strs {
		if got := r.Str(); got != want {
			t.Errorf("Str: got %q, want %q", got, want)
		}
	}
	if !r.Bool() || r.Bool() {
		t.Error("Bool round trip failed")
	}
	if got := r.Uint(); got != math.MaxUint64 {
		t.Errorf("Uint: got %d, want max", got)
	}
	if r.Err() != nil {
		t.Errorf("Err: got %v, want nil", r.Err())
	}
}

func TestPaddingLengths(t *testing.T) {
	for n := 0; n < 12; n++ {
		var w Writer
		for i := 0; i < n; i++ {
			w.Int(int64(i * 977))
		}
		r := NewReader(w.Text())
		for i := 0; i < n; i++ {
			if got := r.Int(); got != int64(i*977) {
				t.Fatalf("n=%d i=%d: got %d", n, i, got)
			}
		}
		if r.Err() != nil {
			t.Fatalf("n=%d: %v", n, r.Err())
		}
	}
}

func TestCorrupt(t *testing.T) {
	var w Writer
	w.Str("hello")
	good := w.Text()
	tests := []struct {
		name string
		text string
		read func(*Reader)
	}{
		{"bad alphabet", "ab+/", func(r *Reader) { r.Str() }},
		{"truncated string", good[:len(good)-3], func(r *Reader) { r.Str() }},
		{"empty", "", func(r *Reader) { r.Int() }},
		{"huge length", "_____________A", func(r *Reader) { r.Len() }},
		{"endless varint", "__________________________", func(r *Reader) { r.Uint() }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(tc.text)
			tc.read(r)
			if r.Err() == nil {
				t.Error("got nil error, want ErrCorrupt")
			}
		})
	}
}
