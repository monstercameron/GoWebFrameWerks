// Package idbjson provides an opt-in encoding/json-backed idb.Codec[T].
//
// Importing this subpackage pulls encoding/json (and reflect) into a js/wasm
// bundle; applications optimizing for minimal Wasm size should write a small
// manual idb.Codec[T] instead.
package idbjson

import (
	"encoding/json"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type jsonCodec[T any] struct{}

func (jsonCodec[T]) Encode(v T) ([]byte, error) {
	return json.Marshal(v)
}

func (jsonCodec[T]) Decode(data []byte) (T, error) {
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

// Codec returns an idb.Codec[T] backed by encoding/json.
func Codec[T any]() idb.Codec[T] {
	return jsonCodec[T]{}
}
