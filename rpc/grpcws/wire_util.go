package grpcws

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func encodeMetadataBytes(md Metadata) []byte {
	if len(md) == 0 {
		return []byte{0, 0}
	}
	count := len(md)
	if count > 0xffff {
		count = 0xffff
	}
	out := make([]byte, 0, 64)
	out = appendUint16BE(out, uint16(count))
	written := 0
	for k, vals := range md {
		if written >= count {
			break
		}
		written++
		lk := toLowerASCII(k)
		if len(lk) > 0xffff {
			lk = lk[:0xffff]
		}
		out = appendUint16BE(out, uint16(len(lk)))
		out = append(out, lk...)
		vc := len(vals)
		if vc > 0xffff {
			vc = 0xffff
		}
		out = appendUint16BE(out, uint16(vc))
		for i := 0; i < vc; i++ {
			v := vals[i]
			if len(v) > 0xffff {
				v = v[:0xffff]
			}
			out = appendUint16BE(out, uint16(len(v)))
			out = append(out, v...)
		}
	}
	return out
}

func decodeMetadataBytes(b []byte) (Metadata, error) {
	if len(b) == 0 {
		return nil, nil
	}
	if len(b) < 2 {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata count", nil)
	}
	count := int(uint16BE(b[0:2]))
	off := 2
	if count == 0 {
		return nil, nil
	}
	md := make(Metadata, count)
	for i := 0; i < count; i++ {
		if len(b) < off+2 {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata key length", nil)
		}
		kLen := int(uint16BE(b[off : off+2]))
		off += 2
		if len(b) < off+kLen+2 {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata key", nil)
		}
		k := toLowerASCII(string(b[off : off+kLen]))
		off += kLen
		vCount := int(uint16BE(b[off : off+2]))
		off += 2
		vals := make([]string, 0, vCount)
		for j := 0; j < vCount; j++ {
			if len(b) < off+2 {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata value length", nil)
			}
			vLen := int(uint16BE(b[off : off+2]))
			off += 2
			if len(b) < off+vLen {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata value", nil)
			}
			vals = append(vals, string(b[off:off+vLen]))
			off += vLen
		}
		if k != "" {
			md[k] = append(md[k], vals...)
		}
	}
	return md, nil
}

func toLowerASCII(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return s
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func mergeMetadata(dst, src Metadata) Metadata {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(Metadata, len(src))
	}
	for k, vals := range src {
		dst.Append(k, vals...)
	}
	return dst
}

func validateWSURL(raw string) error {
	if raw == "" {
		return errcode.New(errcode.RPCBadRequest, "grpcws: empty WebSocket URL", nil)
	}
	lower := toLowerASCII(raw)
	if strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://") {
		return nil
	}
	// Allow relative paths in browser environments (e.g. "/_fw/grpc-ws") if they
	// do not contain a dangerous scheme.
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return nil
	}
	return errcode.New(errcode.RPCBadRequest, "grpcws: invalid WebSocket URL scheme", nil)
}

func isValidFullMethod(method string) bool {
	if len(method) == 0 || method[0] != '/' {
		return false
	}
	rest := method[1:]
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 || slash >= len(rest)-1 {
		return false
	}
	svc := rest[:slash]
	rpc := rest[slash+1:]
	if strings.IndexByte(rpc, '/') >= 0 {
		return false
	}
	if strings.Contains(method, "..") {
		return false
	}
	return isSafeMethodSegment(svc) && isSafeMethodSegment(rpc)
}

func isSafeMethodSegment(seg string) bool {
	if len(seg) == 0 {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !((c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func putUint32BE(b []byte, v uint32) {
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}

func uint32BE(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func uint16BE(b []byte) uint16 {
	return uint16(b[0])<<8 | uint16(b[1])
}

func uint64BE(b []byte) uint64 {
	return uint64(b[0])<<56 | uint64(b[1])<<48 | uint64(b[2])<<40 | uint64(b[3])<<32 |
		uint64(b[4])<<24 | uint64(b[5])<<16 | uint64(b[6])<<8 | uint64(b[7])
}

func appendUint16BE(dst []byte, v uint16) []byte {
	return append(dst, byte(v>>8), byte(v))
}

func appendUint32BE(dst []byte, v uint32) []byte {
	return append(dst, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

func appendUint64BE(dst []byte, v uint64) []byte {
	return append(dst,
		byte(v>>56), byte(v>>48), byte(v>>40), byte(v>>32),
		byte(v>>24), byte(v>>16), byte(v>>8), byte(v),
	)
}
