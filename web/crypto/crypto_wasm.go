//go:build js && wasm

package crypto

import "syscall/js"

const maxGetRandomValuesBytes = 65536

// RandomBytes returns n cryptographically secure random bytes using
// crypto.getRandomValues.
func RandomBytes(n int) ([]byte, error) {
	if n < 0 {
		return nil, ErrNegativeLength
	}
	if n == 0 {
		return []byte{}, nil
	}
	jsCrypto := js.Global().Get("crypto")
	if jsCrypto.IsUndefined() || jsCrypto.IsNull() {
		return nil, ErrUnavailable
	}
	out := make([]byte, n)
	u8Ctor := js.Global().Get("Uint8Array")
	for off := 0; off < n; off += maxGetRandomValuesBytes {
		chunk := n - off
		if chunk > maxGetRandomValuesBytes {
			chunk = maxGetRandomValuesBytes
		}
		buf := u8Ctor.New(chunk)
		jsCrypto.Call("getRandomValues", buf)
		js.CopyBytesToGo(out[off:off+chunk], buf)
	}
	return out, nil
}

// RandomUUID returns a randomly generated RFC 4122 version 4 UUID string using
// crypto.randomUUID when available, or RandomBytes otherwise.
func RandomUUID() (string, error) {
	jsCrypto := js.Global().Get("crypto")
	if jsCrypto.IsUndefined() || jsCrypto.IsNull() {
		return "", ErrUnavailable
	}
	if fn := jsCrypto.Get("randomUUID"); fn.Type() == js.TypeFunction {
		return jsCrypto.Call("randomUUID").String(), nil
	}
	raw, err := RandomBytes(16)
	if err != nil {
		return "", err
	}
	var b [16]byte
	copy(b[:], raw)
	return formatUUIDv4(b), nil
}
