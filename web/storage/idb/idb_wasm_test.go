//go:build js && wasm

package idb

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestOpenAndFallbackWhenIndexedDBGetterThrows(t *testing.T) {
	global := js.Global()
	obj := global.Get("Object")
	origDesc := obj.Call("getOwnPropertyDescriptor", global, "indexedDB")
	defer func() {
		if origDesc.IsUndefined() || origDesc.IsNull() {
			global.Get("Reflect").Call("deleteProperty", global, "indexedDB")
		} else {
			obj.Call("defineProperty", global, "indexedDB", origDesc)
		}
	}()

	throwingGetter := global.Get("Function").New(`throw new Error("SecurityError: blocked");`)
	desc := obj.New()
	desc.Set("get", throwingGetter)
	desc.Set("configurable", true)
	obj.Call("defineProperty", global, "indexedDB", desc)

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	opts := OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					return u.CreateStore(StoreSchema{Name: "notes"})
				},
			},
		},
	}

	// Open must catch the throwing getter via jsutil.SafeGet and return ErrSecurity.
	if _, err := Open(ctx, "wasm_throw_idb_test", opts); !errors.Is(err, ErrSecurity) {
		t.Fatalf("Open with throwing indexedDB getter got %v, want ErrSecurity", err)
	}

	// OpenWithFallback must degrade cleanly into working in-memory mode.
	db, degraded, err := OpenWithFallback(ctx, "wasm_throw_idb_fallback_test", opts)
	if err != nil {
		t.Fatalf("OpenWithFallback error: %v", err)
	}
	if !degraded {
		t.Fatal("expected degraded=true when indexedDB getter throws")
	}
	defer db.Close()

	if err := Put(ctx, db, "notes", "k2", "second"); err != nil {
		t.Fatalf("Put k2 error: %v", err)
	}
	if err := Put(ctx, db, "notes", "k1", "first"); err != nil {
		t.Fatalf("Put k1 error: %v", err)
	}

	var got []string
	err = db.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, GetAll[string](tx, "notes"), func(vals []string) error {
			got = vals
			return nil
		})
		return nil
	})
	if err != nil {
		t.Fatalf("ReadTx GetAll error: %v", err)
	}
	if len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("GetAll got %v, want [first second]", got)
	}
}
