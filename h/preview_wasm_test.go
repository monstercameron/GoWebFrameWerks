//go:build js && wasm

package h_test

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// spyURL replaces URL.createObjectURL and URL.revokeObjectURL with recorders
// for one test and returns the recorded calls.
func spyURL(t *testing.T) (created, revoked *[]string) {
	t.Helper()
	urlAPI := js.Global().Get("URL")
	origCreate, origRevoke := urlAPI.Get("createObjectURL"), urlAPI.Get("revokeObjectURL")
	created, revoked = new([]string), new([]string)
	create := js.FuncOf(func(this js.Value, args []js.Value) any {
		u := "blob:test/" + string(rune('a'+len(*created)))
		*created = append(*created, u)
		return u
	})
	revoke := js.FuncOf(func(this js.Value, args []js.Value) any {
		*revoked = append(*revoked, args[0].String())
		return nil
	})
	urlAPI.Set("createObjectURL", create)
	urlAPI.Set("revokeObjectURL", revoke)
	t.Cleanup(func() {
		urlAPI.Set("createObjectURL", origCreate)
		urlAPI.Set("revokeObjectURL", origRevoke)
		create.Release()
		revoke.Release()
	})
	return created, revoked
}

func blobFile(t *testing.T) h.EventFile {
	t.Helper()
	parts := js.Global().Get("Array").New()
	parts.Call("push", "x")
	blob := js.Global().Get("File").New(parts, "a.png")
	ev := js.Global().Get("Object").New()
	dt := js.Global().Get("Object").New()
	list := js.Global().Get("Array").New()
	list.Call("push", blob)
	dt.Set("files", list)
	ev.Set("dataTransfer", dt)
	files := h.NewEvent(view.EventData{RawVal: ev}).Files()
	if len(files) != 1 {
		t.Fatalf("got %d files, want 1", len(files))
	}
	return files[0]
}

func TestPreviewURLCreatesOnceAndRevokesOnDispose(t *testing.T) {
	created, revoked := spyURL(t)
	ctx, owner := rx.NewRootContext(context.Background())
	p := blobFile(t).PreviewURL(ctx)
	if p.IsZero() {
		t.Fatal("PreviewURL is zero for a browser Blob")
	}
	if got, want := len(*created), 1; got != want {
		t.Fatalf("createObjectURL called %d times, want %d", got, want)
	}
	if got := len(*revoked); got != 0 {
		t.Fatalf("revokeObjectURL called %d times before dispose, want 0", got)
	}
	owner.Dispose()
	if len(*revoked) != 1 || (*revoked)[0] != (*created)[0] {
		t.Errorf("revoked = %v, want %v", *revoked, *created)
	}
}

func TestPreviewURLRefusesNonBlobAndOwnerless(t *testing.T) {
	created, _ := spyURL(t)
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	if p := h.NewPreviewURL(ctx, fakeBlobSource{js.Global().Get("Object").New()}); !p.IsZero() {
		t.Error("PreviewURL for a plain object is not zero, want zero")
	}
	if p := h.NewPreviewURL(context.Background(), fakeBlobSource{js.Global().Get("Blob").New()}); !p.IsZero() {
		t.Error("PreviewURL without an owner is not zero, want zero")
	}
	if len(*created) != 0 {
		t.Errorf("createObjectURL called %d times, want 0", len(*created))
	}
}

type fakeBlobSource struct{ v js.Value }

func (f fakeBlobSource) JSBlob() (any, bool) { return f.v, true }
