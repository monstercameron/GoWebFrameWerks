package parallel

import (
	"errors"
	"testing"
)

func TestDecodeValueFixedSizeRejectsTrailingAndShortBytes(t *testing.T) {
	t.Run("struct{} trailing bytes", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			raw  []byte
			want error
		}{
			{name: "valid empty body", raw: []byte{wireTagUnit}, want: nil},
			{name: "one trailing byte", raw: []byte{wireTagUnit, 0x01}, want: ErrRejected},
			{name: "multiple trailing bytes", raw: []byte{wireTagUnit, 0xde, 0xad}, want: ErrRejected},
			{name: "wrong tag", raw: []byte{wireTagBool}, want: ErrRejected},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := decodeValue[struct{}](tc.raw, nil)
				if !errors.Is(err, tc.want) {
					t.Errorf("decodeValue[struct{}](%v) got err=%v, want %v", tc.raw, err, tc.want)
				}
			})
		}
	})

	t.Run("bool length checks", func(t *testing.T) {
		for _, raw := range [][]byte{{wireTagBool}, {wireTagBool, 1, 0}} {
			if _, err := decodeValue[bool](raw, nil); !errors.Is(err, ErrRejected) {
				t.Errorf("decodeValue[bool](%v) got err=%v, want %v", raw, err, ErrRejected)
			}
		}
	})

	t.Run("int length checks", func(t *testing.T) {
		for _, raw := range [][]byte{{wireTagInt, 1, 2, 3, 4, 5, 6, 7}, {wireTagInt, 1, 2, 3, 4, 5, 6, 7, 8, 9}} {
			if _, err := decodeValue[int](raw, nil); !errors.Is(err, ErrRejected) {
				t.Errorf("decodeValue[int](%v) got err=%v, want %v", raw, err, ErrRejected)
			}
		}
	})

	t.Run("int64 length checks", func(t *testing.T) {
		for _, raw := range [][]byte{{wireTagInt64, 1, 2, 3, 4, 5, 6, 7}, {wireTagInt64, 1, 2, 3, 4, 5, 6, 7, 8, 9}} {
			if _, err := decodeValue[int64](raw, nil); !errors.Is(err, ErrRejected) {
				t.Errorf("decodeValue[int64](%v) got err=%v, want %v", raw, err, ErrRejected)
			}
		}
	})

	t.Run("uint64 length checks", func(t *testing.T) {
		for _, raw := range [][]byte{{wireTagUint, 1, 2, 3, 4, 5, 6, 7}, {wireTagUint, 1, 2, 3, 4, 5, 6, 7, 8, 9}} {
			if _, err := decodeValue[uint64](raw, nil); !errors.Is(err, ErrRejected) {
				t.Errorf("decodeValue[uint64](%v) got err=%v, want %v", raw, err, ErrRejected)
			}
		}
	})

	t.Run("float64 length checks", func(t *testing.T) {
		for _, raw := range [][]byte{{wireTagFloat, 1, 2, 3, 4, 5, 6, 7}, {wireTagFloat, 1, 2, 3, 4, 5, 6, 7, 8, 9}} {
			if _, err := decodeValue[float64](raw, nil); !errors.Is(err, ErrRejected) {
				t.Errorf("decodeValue[float64](%v) got err=%v, want %v", raw, err, ErrRejected)
			}
		}
	})
}
