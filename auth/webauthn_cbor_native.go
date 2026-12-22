//go:build !js || !wasm

package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/binary"
	"math"
	"math/big"
	"unicode/utf8"
)

func parseCOSEPublicKey(val any) (crypto.PublicKey, int, error) {
	m, ok := val.(cborMap)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}

	ktyRaw, ok := m.getInt(1)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}
	kty, ok := ktyRaw.(int64)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}

	algRaw, ok := m.getInt(3)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}
	algVal, ok := algRaw.(int64)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}

	switch kty {
	case coseKeyTypeEC2:
		if algVal != COSEAlgES256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		crvRaw, ok := m.getInt(-1)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		crv, ok := crvRaw.(int64)
		if !ok || crv != coseCurveP256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		xRaw, ok := m.getInt(-2)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		xBytes, ok := xRaw.([]byte)
		if !ok || len(xBytes) != p256CoordBytes {
			return nil, 0, ErrPasskeyInvalid
		}
		yRaw, ok := m.getInt(-3)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		yBytes, ok := yRaw.([]byte)
		if !ok || len(yBytes) != p256CoordBytes {
			return nil, 0, ErrPasskeyInvalid
		}

		pub := &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		if _, err := pub.ECDH(); err != nil {
			return nil, 0, ErrPasskeyInvalid
		}
		return pub, COSEAlgES256, nil

	case coseKeyTypeRSA:
		if algVal != COSEAlgRS256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		nRaw, ok := m.getInt(-1)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		nBytes, ok := nRaw.([]byte)
		if !ok || len(nBytes) == 0 {
			return nil, 0, ErrPasskeyInvalid
		}
		eRaw, ok := m.getInt(-2)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		eBytes, ok := eRaw.([]byte)
		if !ok || len(eBytes) == 0 || len(eBytes) > 8 {
			return nil, 0, ErrPasskeyInvalid
		}

		nInt := new(big.Int).SetBytes(nBytes)
		if nInt.BitLen() < minRSAModulusBits || nInt.BitLen() > maxRSAModulusBits {
			return nil, 0, ErrPasskeyInvalid
		}
		eInt := new(big.Int).SetBytes(eBytes)
		if !eInt.IsInt64() {
			return nil, 0, ErrPasskeyInvalid
		}
		ev := eInt.Int64()
		if ev < 3 || ev > math.MaxInt32 || ev%2 == 0 {
			return nil, 0, ErrPasskeyInvalid
		}
		return &rsa.PublicKey{N: nInt, E: int(ev)}, COSEAlgRS256, nil

	default:
		return nil, 0, ErrPasskeyUnsupportedAlg
	}
}

// --- Minimal, bounds-checked, DoS-safe CBOR decoder (RFC 8949 subset) ---

type cborMapEntry struct {
	key any
	val any
}

// cborMap stores decoded CBOR map entries as a slice rather than a Go map so
// unhashable CBOR map keys (such as byte strings or arrays) can never panic.
type cborMap []cborMapEntry

func (m cborMap) getString(k string) (any, bool) {
	for _, e := range m {
		if ks, ok := e.key.(string); ok && ks == k {
			return e.val, true
		}
	}
	return nil, false
}

func (m cborMap) getInt(k int64) (any, bool) {
	for _, e := range m {
		if ki, ok := e.key.(int64); ok && ki == k {
			return e.val, true
		}
	}
	return nil, false
}

type cborDecoder struct {
	data       []byte
	pos        int
	totalItems int
}

func decodeCBORItem(data []byte) (any, []byte, error) {
	if len(data) == 0 || len(data) > maxCBORInputBytes {
		return nil, nil, ErrPasskeyMalformedCBOR
	}
	d := &cborDecoder{data: data}
	val, err := d.readValue(0)
	if err != nil {
		return nil, nil, err
	}
	return val, data[d.pos:], nil
}

func (d *cborDecoder) remaining() int {
	return len(d.data) - d.pos
}

func (d *cborDecoder) readByte() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, ErrPasskeyMalformedCBOR
	}
	b := d.data[d.pos]
	d.pos++
	return b, nil
}

func (d *cborDecoder) readBytes(n int) ([]byte, error) {
	if n < 0 || n > d.remaining() {
		return nil, ErrPasskeyMalformedCBOR
	}
	out := d.data[d.pos : d.pos+n]
	d.pos += n
	return out, nil
}

func (d *cborDecoder) readUintArg(ai byte) (uint64, error) {
	switch {
	case ai < 24:
		return uint64(ai), nil
	case ai == 24:
		b, err := d.readByte()
		return uint64(b), err
	case ai == 25:
		b, err := d.readBytes(2)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint16(b)), nil
	case ai == 26:
		b, err := d.readBytes(4)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint32(b)), nil
	case ai == 27:
		b, err := d.readBytes(8)
		if err != nil {
			return 0, err
		}
		return binary.BigEndian.Uint64(b), nil
	default:
		// Reject reserved additional info (28..30) and indefinite length (31).
		return 0, ErrPasskeyMalformedCBOR
	}
}

func (d *cborDecoder) readValue(depth int) (any, error) {
	if depth > maxCBORDepth {
		return nil, ErrPasskeyMalformedCBOR
	}
	d.totalItems++
	if d.totalItems > maxCBORTotalItems {
		return nil, ErrPasskeyMalformedCBOR
	}

	head, err := d.readByte()
	if err != nil {
		return nil, err
	}
	major := head >> 5
	ai := head & 0x1f

	switch major {
	case 0: // Unsigned integer
		u, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if u <= math.MaxInt64 {
			return int64(u), nil
		}
		return u, nil

	case 1: // Negative integer (-1 - u)
		u, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if u > math.MaxInt64 {
			return nil, ErrPasskeyMalformedCBOR
		}
		return int64(-1) - int64(u), nil

	case 2: // Byte string
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		raw, err := d.readBytes(int(n))
		if err != nil {
			return nil, err
		}
		return cloneBytes(raw), nil

	case 3: // UTF-8 text string
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		raw, err := d.readBytes(int(n))
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(raw) {
			return nil, ErrPasskeyMalformedCBOR
		}
		return string(raw), nil

	case 4: // Array
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORItems || n > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		arr := make([]any, 0, int(n))
		for i := uint64(0); i < n; i++ {
			v, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil

	case 5: // Map
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORItems || n*2 > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		seenStr := make(map[string]struct{}, int(n))
		seenInt := make(map[int64]struct{}, int(n))
		m := make(cborMap, 0, int(n))
		for i := uint64(0); i < n; i++ {
			k, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			switch kv := k.(type) {
			case string:
				if _, dup := seenStr[kv]; dup {
					return nil, ErrPasskeyMalformedCBOR
				}
				seenStr[kv] = struct{}{}
			case int64:
				if _, dup := seenInt[kv]; dup {
					return nil, ErrPasskeyMalformedCBOR
				}
				seenInt[kv] = struct{}{}
			}
			v, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			m = append(m, cborMapEntry{key: k, val: v})
		}
		return m, nil

	case 6: // Semantic tag
		if _, err := d.readUintArg(ai); err != nil {
			return nil, err
		}
		return d.readValue(depth + 1)

	case 7: // Simple values & floats
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		case 24:
			b, err := d.readByte()
			if err != nil || b < 32 {
				return nil, ErrPasskeyMalformedCBOR
			}
			return b, nil
		case 25: // float16
			b, err := d.readBytes(2)
			if err != nil {
				return nil, err
			}
			return cloneBytes(b), nil
		case 26: // float32
			b, err := d.readBytes(4)
			if err != nil {
				return nil, err
			}
			return math.Float32frombits(binary.BigEndian.Uint32(b)), nil
		case 27: // float64
			b, err := d.readBytes(8)
			if err != nil {
				return nil, err
			}
			return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
		default:
			if ai < 20 {
				return ai, nil
			}
			return nil, ErrPasskeyMalformedCBOR
		}

	default:
		return nil, ErrPasskeyMalformedCBOR
	}
}
