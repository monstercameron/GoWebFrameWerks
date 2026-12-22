package parallel

import (
	"math"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Zero-reflect binary wire fast paths for Bytes, []byte, string, int, int64, uint64, float64, bool, struct{}.
const (
	wireTagCodec byte = 0
	wireTagBytes byte = 1
	wireTagSlice byte = 2
	wireTagStr   byte = 3
	wireTagInt   byte = 4
	wireTagInt64 byte = 5
	wireTagUint  byte = 6
	wireTagFloat byte = 7
	wireTagBool  byte = 8
	wireTagUnit  byte = 9
)

func putUint64LE(b []byte, v uint64) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
	b[4] = byte(v >> 32)
	b[5] = byte(v >> 40)
	b[6] = byte(v >> 48)
	b[7] = byte(v >> 56)
}

func uint64LE(b []byte) uint64 {
	return uint64(b[0]) |
		uint64(b[1])<<8 |
		uint64(b[2])<<16 |
		uint64(b[3])<<24 |
		uint64(b[4])<<32 |
		uint64(b[5])<<40 |
		uint64(b[6])<<48 |
		uint64(b[7])<<56
}

func supportsWireType[T any](codec rx.Codec) bool {
	if codec != nil {
		return true
	}
	var zero T
	switch any(zero).(type) {
	case Bytes, []byte, string, int, int64, uint64, float64, bool, struct{}:
		return true
	default:
		return false
	}
}

func encodeValue[T any](v T, codec rx.Codec) ([]byte, bool, error) {
	var zero T
	switch any(zero).(type) {
	case Bytes:
		x := any(v).(Bytes)
		buf := make([]byte, 1+len(x))
		buf[0] = wireTagBytes
		copy(buf[1:], x)
		return buf, true, nil
	case []byte:
		x := any(v).([]byte)
		buf := make([]byte, 1+len(x))
		buf[0] = wireTagSlice
		copy(buf[1:], x)
		return buf, false, nil
	case string:
		x := any(v).(string)
		buf := make([]byte, 1+len(x))
		buf[0] = wireTagStr
		copy(buf[1:], x)
		return buf, false, nil
	case int:
		x := any(v).(int)
		var buf [9]byte
		buf[0] = wireTagInt
		putUint64LE(buf[1:], uint64(x))
		return buf[:], false, nil
	case int64:
		x := any(v).(int64)
		var buf [9]byte
		buf[0] = wireTagInt64
		putUint64LE(buf[1:], uint64(x))
		return buf[:], false, nil
	case uint64:
		x := any(v).(uint64)
		var buf [9]byte
		buf[0] = wireTagUint
		putUint64LE(buf[1:], x)
		return buf[:], false, nil
	case float64:
		x := any(v).(float64)
		var buf [9]byte
		buf[0] = wireTagFloat
		putUint64LE(buf[1:], math.Float64bits(x))
		return buf[:], false, nil
	case bool:
		x := any(v).(bool)
		var buf [2]byte
		buf[0] = wireTagBool
		if x {
			buf[1] = 1
		}
		return buf[:], false, nil
	case struct{}:
		return []byte{wireTagUnit}, false, nil
	default:
		if codec == nil {
			return nil, false, ErrRejected
		}
		raw, err := codec.Marshal(v)
		if err != nil {
			return nil, false, err
		}
		buf := make([]byte, 1+len(raw))
		buf[0] = wireTagCodec
		copy(buf[1:], raw)
		return buf, false, nil
	}
}

func decodeValue[T any](data []byte, codec rx.Codec) (T, error) {
	var zero T
	if len(data) == 0 {
		return zero, ErrRejected
	}
	tag := data[0]
	body := data[1:]

	switch any(zero).(type) {
	case Bytes:
		if tag != wireTagBytes {
			return zero, ErrRejected
		}
		cp := make(Bytes, len(body))
		copy(cp, body)
		return any(cp).(T), nil
	case []byte:
		if tag != wireTagSlice {
			return zero, ErrRejected
		}
		cp := make([]byte, len(body))
		copy(cp, body)
		return any(cp).(T), nil
	case string:
		if tag != wireTagStr {
			return zero, ErrRejected
		}
		return any(string(body)).(T), nil
	case int:
		if tag != wireTagInt || len(body) != 8 {
			return zero, ErrRejected
		}
		v := int(int64(uint64LE(body)))
		return any(v).(T), nil
	case int64:
		if tag != wireTagInt64 || len(body) != 8 {
			return zero, ErrRejected
		}
		v := int64(uint64LE(body))
		return any(v).(T), nil
	case uint64:
		if tag != wireTagUint || len(body) != 8 {
			return zero, ErrRejected
		}
		v := uint64LE(body)
		return any(v).(T), nil
	case float64:
		if tag != wireTagFloat || len(body) != 8 {
			return zero, ErrRejected
		}
		v := math.Float64frombits(uint64LE(body))
		return any(v).(T), nil
	case bool:
		if tag != wireTagBool || len(body) != 1 {
			return zero, ErrRejected
		}
		return any(body[0] != 0).(T), nil
	case struct{}:
		if tag != wireTagUnit || len(body) != 0 {
			return zero, ErrRejected
		}
		return any(struct{}{}).(T), nil
	default:
		if tag != wireTagCodec || codec == nil {
			return zero, ErrRejected
		}
		var out T
		if err := codec.Unmarshal(body, &out); err != nil {
			return zero, err
		}
		return out, nil
	}
}
