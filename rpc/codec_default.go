//go:build js || wasm || !fwexp || !go1.27

package rpc

import "encoding/json"

func marshalJSON(v any) ([]byte, error)        { return json.Marshal(v) }
func unmarshalJSON(data []byte, dst any) error { return json.Unmarshal(data, dst) }
