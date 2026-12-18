//go:build !js || !wasm

package idb_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func ExampleOpen() {
	ctx := idb.WithManager(context.Background(), idb.NewMemoryManager())

	db, err := idb.Open(ctx, "app_db", idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "notes"})
				},
			},
		},
	})
	if err != nil {
		panic(err)
	}
	defer db.Close()

	if err := idb.Put(ctx, db, "notes", "n1", "Hello IndexedDB"); err != nil {
		panic(err)
	}
	val, found, err := idb.Get[string](ctx, db, "notes", "n1")
	if err != nil {
		panic(err)
	}
	fmt.Println(found, val)
	// Output:
	// true Hello IndexedDB
}

func ExampleRecordCodec() {
	type task struct {
		ID    string
		Title string
		Done  bool
	}

	codec := idb.RecordCodec(
		1,
		func(w *idb.RecordWriter, t task) {
			w.String(t.ID).String(t.Title).Bool(t.Done)
		},
		func(r *idb.RecordReader) (task, error) {
			return task{
				ID:    r.String(),
				Title: r.String(),
				Done:  r.Bool(),
			}, r.Err()
		},
	)

	raw, err := codec.Encode(task{ID: "t1", Title: "Ship v1", Done: true})
	if err != nil {
		panic(err)
	}
	decoded, err := codec.Decode(raw)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%s: %s (done=%v)\n", decoded.ID, decoded.Title, decoded.Done)
	// Output:
	// t1: Ship v1 (done=true)
}

func ExampleNewCollection() {
	type note struct {
		ID    string
		Title string
	}

	codec := idb.RecordCodec(
		1,
		func(w *idb.RecordWriter, n note) {
			w.String(n.ID).String(n.Title)
		},
		func(r *idb.RecordReader) (note, error) {
			return note{ID: r.String(), Title: r.String()}, r.Err()
		},
	)

	base := idb.WithManager(context.Background(), idb.NewMemoryManager())
	ctx, owner := rx.NewRootContext(base)
	defer owner.Dispose()

	db, err := idb.Open(ctx, "notes_collection_db", idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "notes"})
				},
			},
		},
	})
	if err != nil {
		panic(err)
	}
	defer db.Close()

	col := idb.NewCollection(ctx, db, idb.CollectionOptions[note]{
		Store: "notes",
		Codec: codec,
		Key:   func(n note) string { return n.ID },
		Less:  func(a, b note) bool { return a.Title < b.Title },
	})
	defer col.Close()

	col.Put(note{ID: "2", Title: "Beta"})
	col.Put(note{ID: "1", Title: "Alpha"})
	if err := col.Flush(ctx); err != nil {
		panic(err)
	}

	for _, n := range col.List().PeekAll() {
		fmt.Printf("%s:%s\n", n.ID, n.Title)
	}
	// Output:
	// 1:Alpha
	// 2:Beta
}
