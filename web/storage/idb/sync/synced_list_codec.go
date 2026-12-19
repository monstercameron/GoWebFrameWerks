package idbsync

import (
	"context"
	"math"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func waitOp(ctx context.Context, done <-chan error) error {
	if ctx.Done() == nil {
		return <-done
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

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

func encodeSyncedItem[T any](v T, codec idb.Codec[T]) ([]byte, error) {
	if codec != nil {
		return codec.Encode(v)
	}
	switch x := any(v).(type) {
	case []byte:
		cp := make([]byte, len(x))
		copy(cp, x)
		return cp, nil
	case string:
		return []byte(x), nil
	case int:
		var buf [8]byte
		putUint64LE(buf[:], uint64(int64(x)))
		return buf[:], nil
	case int64:
		var buf [8]byte
		putUint64LE(buf[:], uint64(x))
		return buf[:], nil
	case float64:
		var buf [8]byte
		putUint64LE(buf[:], math.Float64bits(x))
		return buf[:], nil
	case bool:
		if x {
			return []byte{1}, nil
		}
		return []byte{0}, nil
	default:
		return nil, idb.ErrNoCodec
	}
}

func decodeSyncedItem[T any](codec idb.Codec[T], data []byte) (T, error) {
	if codec != nil {
		return codec.Decode(data)
	}
	var zero T
	switch any(zero).(type) {
	case []byte:
		cp := make([]byte, len(data))
		copy(cp, data)
		return any(cp).(T), nil
	case string:
		return any(string(data)).(T), nil
	case int:
		if len(data) != 8 {
			return zero, idb.ErrCodec
		}
		return any(int(int64(uint64LE(data)))).(T), nil
	case int64:
		if len(data) != 8 {
			return zero, idb.ErrCodec
		}
		return any(int64(uint64LE(data))).(T), nil
	case float64:
		if len(data) != 8 {
			return zero, idb.ErrCodec
		}
		return any(math.Float64frombits(uint64LE(data))).(T), nil
	case bool:
		if len(data) != 1 || (data[0] != 0 && data[0] != 1) {
			return zero, idb.ErrCodec
		}
		return any(data[0] == 1).(T), nil
	default:
		return zero, idb.ErrNoCodec
	}
}

func defaultEncodeKey[K comparable](k K) string {
	switch v := any(k).(type) {
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uintptr:
		return strconv.FormatUint(uint64(v), 10)
	default:
		return ""
	}
}

func defaultDecodeKey[K comparable](s string) (K, error) {
	var zero K
	switch any(zero).(type) {
	case string:
		return any(s).(K), nil
	case int:
		v, err := strconv.Atoi(s)
		return any(v).(K), err
	case int64:
		v, err := strconv.ParseInt(s, 10, 64)
		return any(v).(K), err
	case int32:
		v, err := strconv.ParseInt(s, 10, 32)
		return any(int32(v)).(K), err
	case int16:
		v, err := strconv.ParseInt(s, 10, 16)
		return any(int16(v)).(K), err
	case int8:
		v, err := strconv.ParseInt(s, 10, 8)
		return any(int8(v)).(K), err
	case uint:
		v, err := strconv.ParseUint(s, 10, 64)
		return any(uint(v)).(K), err
	case uint64:
		v, err := strconv.ParseUint(s, 10, 64)
		return any(v).(K), err
	case uint32:
		v, err := strconv.ParseUint(s, 10, 32)
		return any(uint32(v)).(K), err
	case uint16:
		v, err := strconv.ParseUint(s, 10, 16)
		return any(uint16(v)).(K), err
	case uint8:
		v, err := strconv.ParseUint(s, 10, 8)
		return any(uint8(v)).(K), err
	case uintptr:
		v, err := strconv.ParseUint(s, 10, 64)
		return any(uintptr(v)).(K), err
	default:
		return zero, ErrInvalidOptions
	}
}
