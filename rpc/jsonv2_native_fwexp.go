//go:build (!js || !wasm) && fwexp && go1.27

package rpc

import jsonv2 "encoding/json/v2"

// JSONv2Codec encodes and decodes RPC payloads using Go 1.27's native encoding/json/v2.
type JSONv2Codec struct{}

// Marshal serializes v using encoding/json/v2.
func (JSONv2Codec) Marshal(v any) ([]byte, error) {
	return jsonv2.Marshal(v)
}

// Unmarshal deserializes data into dst using encoding/json/v2.
func (JSONv2Codec) Unmarshal(data []byte, dst any) error {
	return jsonv2.Unmarshal(data, dst)
}

// UsingJSONv2 reports whether the default RPC JSON codec uses encoding/json/v2.
func UsingJSONv2() bool { return true }

func marshalJSON(v any) ([]byte, error)        { return jsonv2.Marshal(v) }
func unmarshalJSON(data []byte, dst any) error { return jsonv2.Unmarshal(data, dst) }
