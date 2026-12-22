//go:build !js || !wasm

package auth

import (
	"encoding/base64"
	"strconv"
)

func itoa(n uint32) string { return strconv.FormatUint(uint64(n), 10) }

func b64(b []byte) string { return base64.RawStdEncoding.EncodeToString(b) }
