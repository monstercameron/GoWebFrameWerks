//go:build js && wasm

package h_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func fakeFile(name, typ string, size int) js.Value {
	f := js.Global().Get("Object").New()
	f.Set("name", name)
	f.Set("type", typ)
	f.Set("size", size)
	f.Set("lastModified", 7)
	return f
}

func fakeList(files ...js.Value) js.Value {
	arr := js.Global().Get("Array").New()
	for _, f := range files {
		arr.Call("push", f)
	}
	return arr
}

func TestEventFilesWasm(t *testing.T) {
	list := func() js.Value { return fakeList(fakeFile("a.txt", "text/plain", 2), fakeFile("ü", "", 0)) }
	tests := []struct {
		name  string
		build func() js.Value
		want  int
	}{
		{name: "drop", build: func() js.Value {
			ev := js.Global().Get("Object").New()
			dt := js.Global().Get("Object").New()
			dt.Set("files", list())
			ev.Set("dataTransfer", dt)
			return ev
		}, want: 2},
		{name: "paste", build: func() js.Value {
			ev := js.Global().Get("Object").New()
			cd := js.Global().Get("Object").New()
			cd.Set("files", list())
			ev.Set("clipboardData", cd)
			return ev
		}, want: 2},
		{name: "input change", build: func() js.Value {
			ev := js.Global().Get("Object").New()
			tg := js.Global().Get("Object").New()
			tg.Set("files", list())
			ev.Set("target", tg)
			return ev
		}, want: 2},
		{name: "empty list", build: func() js.Value {
			ev := js.Global().Get("Object").New()
			dt := js.Global().Get("Object").New()
			dt.Set("files", fakeList())
			ev.Set("dataTransfer", dt)
			return ev
		}, want: 0},
		{name: "no payload", build: func() js.Value { return js.Global().Get("Object").New() }, want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := h.NewEvent(view.EventData{RawVal: tc.build()}).Files()
			if len(got) != tc.want {
				t.Fatalf("len(Files()) = %d, want %d", len(got), tc.want)
			}
			if tc.want == 0 {
				return
			}
			if got[0].Name != "a.txt" || got[0].Type != "text/plain" || got[0].Size != 2 || got[0].LastModified != 7 || got[1].Name != "ü" {
				t.Errorf("Files() = %+v, want ordered a.txt then ü", got)
			}
			if _, ok := got[0].JSBlob(); !ok {
				t.Error("JSBlob ok = false, want true")
			}
			if _, err := got[0].Bytes(context.Background()); !errors.Is(err, h.ErrEventFileBlob) {
				t.Errorf("Bytes() err = %v, want ErrEventFileBlob", err)
			}
		})
	}
	t.Run("custom element list without File properties", func(t *testing.T) {
		item := js.Global().Get("Object").New()
		item.Set("name", "remote.txt")
		target := js.Global().Get("Object").New()
		target.Set("files", fakeList(item))
		ev := js.Global().Get("Object").New()
		ev.Set("target", target)
		got := h.NewEvent(view.EventData{RawVal: ev}).Files()
		if len(got) != 1 || got[0].Name != "remote.txt" || got[0].Type != "" || got[0].Size != 0 || got[0].LastModified != 0 {
			t.Errorf("Files() = %+v, want one entry with only the name set", got)
		}
	})
	if got := h.NewEvent(view.EventData{}).Files(); got != nil {
		t.Errorf("Files() without payload = %v, want nil", got)
	}
}
