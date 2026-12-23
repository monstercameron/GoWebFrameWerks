//go:build !js || !wasm

package h

import "strings"

func eventDataTypes(e Event) []string {
	if e.data.DataTypes == "" {
		return nil
	}
	types := strings.Split(e.data.DataTypes, ",")
	for i := range types {
		types[i] = strings.TrimSpace(types[i])
	}
	return types
}

func setEventDropEffect(e Event, effect DropEffect) {
	if e.data.DropEffectFn != nil {
		e.data.DropEffectFn(string(effect))
	}
}
