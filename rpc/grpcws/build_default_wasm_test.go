//go:build js && wasm

package grpcws

import (
	"syscall/js"
	"testing"
)

func newObj() js.Value { return js.Global().Get("Object").New() }

// fakeDoc returns a document whose querySelector yields a meta element whose
// getAttribute returns content, or null when hasContent is false.
func fakeDoc(t *testing.T, withMeta, hasContent bool, content string) js.Value {
	t.Helper()
	doc := newObj()
	fn := js.FuncOf(func(this js.Value, args []js.Value) any {
		if !withMeta {
			return js.Null()
		}
		meta := newObj()
		get := js.FuncOf(func(js.Value, []js.Value) any {
			if !hasContent {
				return js.Null()
			}
			return content
		})
		t.Cleanup(get.Release)
		meta.Set("getAttribute", get)
		return meta
	})
	t.Cleanup(fn.Release)
	doc.Set("querySelector", fn)
	return doc
}

func fakeScope(hash any) js.Value {
	scope := newObj()
	loader := newObj()
	if hash != nil {
		loader.Set("buildHash", hash)
	}
	scope.Set("__FW_LOADER__", loader)
	return scope
}

func TestDefaultClientBuildReads(t *testing.T) {
	tests := []struct {
		name  string
		scope js.Value
		doc   js.Value
		want  string
	}{
		{"loader buildHash set", fakeScope("abc123"), js.Undefined(), "abc123"},
		{"dev ignored", fakeScope("dev"), js.Undefined(), ""},
		{"dev loader falls back to meta", fakeScope("dev"), fakeDoc(t, true, true, "m1"), "m1"},
		{"meta present", newObj(), fakeDoc(t, true, true, " m2 "), "m2"},
		{"meta without content", newObj(), fakeDoc(t, true, false, ""), ""},
		{"meta with empty content", newObj(), fakeDoc(t, true, true, ""), ""},
		{"meta dev", newObj(), fakeDoc(t, true, true, "dev"), ""},
		{"neither present", newObj(), fakeDoc(t, false, false, ""), ""},
		{"no document", js.Undefined(), js.Undefined(), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := loaderBuild(tc.scope)
			if got == "" {
				got = metaBuild(tc.doc)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
