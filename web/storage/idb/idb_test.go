//go:build !js || !wasm

package idb

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func testCtx(t *testing.T) context.Context {
	t.Helper()
	mgr := NewMemoryManager()
	ctx, owner := rx.NewRootContext(WithManager(context.Background(), mgr))
	t.Cleanup(owner.Dispose)
	return ctx
}

type itemCodec struct{}

type item struct {
	ID   string
	Name string
}

func (itemCodec) Encode(v item) ([]byte, error) {
	return []byte(v.ID + ":" + v.Name), nil
}

func (itemCodec) Decode(data []byte) (item, error) {
	idx := bytes.IndexByte(data, ':')
	if idx < 0 {
		return item{}, errors.New("bad item")
	}
	return item{ID: string(data[:idx]), Name: string(data[idx+1:])}, nil
}

func TestMigrationValidation(t *testing.T) {
	ctx := testCtx(t)

	cases := []struct {
		name string
		db   string
		migs []Migration
		want error
	}{
		{
			name: "empty db name",
			db:   "",
			want: ErrInvalidName,
		},
		{
			name: "non-ascending version",
			db:   "app",
			migs: []Migration{
				{Version: 2, Up: func(u *Upgrader) error { return nil }},
			},
			want: ErrInvalidMigration,
		},
		{
			name: "gap in versions",
			db:   "app",
			migs: []Migration{
				{Version: 1, Up: func(u *Upgrader) error { return nil }},
				{Version: 3, Up: func(u *Upgrader) error { return nil }},
			},
			want: ErrInvalidMigration,
		},
		{
			name: "nil Up func",
			db:   "app",
			migs: []Migration{
				{Version: 1, Up: nil},
			},
			want: ErrInvalidMigration,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Open(ctx, tc.db, OpenOpts{Migrations: tc.migs})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUpgradeBackfillAndCRUD(t *testing.T) {
	ctx := testCtx(t)

	v1 := []Migration{
		{
			Version: 1,
			Up: func(u *Upgrader) error {
				if err := u.CreateStore(StoreSchema{Name: "notes", KeyPath: "id"}); err != nil {
					return err
				}
				return u.CreateStore(StoreSchema{Name: "temp"})
			},
		},
	}

	db, err := Open(ctx, "notesdb", OpenOpts{Migrations: v1, BlockedTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("Open v1 error: %v", err)
	}

	if err := Put(ctx, db, "notes", "n1", "hello"); err != nil {
		t.Fatalf("Put error: %v", err)
	}
	if err := Put(ctx, db, "notes", "n2", "world"); err != nil {
		t.Fatalf("Put error: %v", err)
	}
	_ = db.Close()

	// Upgrade to v2: backfill notes, add index, delete temp store.
	v2 := append(v1, Migration{
		Version: 2,
		Up: func(u *Upgrader) error {
			if err := u.AddIndex("notes", IndexSchema{Name: "by_slug", KeyPath: "slug", Unique: true}); err != nil {
				return err
			}
			if err := u.Backfill("notes", func(key string, val []byte) ([]byte, bool, error) {
				return append([]byte("v2:"), val...), true, nil
			}); err != nil {
				return err
			}
			return u.DeleteStore("temp")
		},
	})

	db2, err := Open(ctx, "notesdb", OpenOpts{Migrations: v2})
	if err != nil {
		t.Fatalf("Open v2 error: %v", err)
	}
	defer db2.Close()

	got, ok, err := Get[string](ctx, db2, "notes", "n1")
	if err != nil || !ok || got != "v2:hello" {
		t.Fatalf("Get got (%q, %v, %v), want (%q, true, nil)", got, ok, err, "v2:hello")
	}

	if err := Delete(ctx, db2, "notes", "n2"); err != nil {
		t.Fatalf("Delete error: %v", err)
	}
	_, ok, err = Get[string](ctx, db2, "notes", "n2")
	if err != nil || ok {
		t.Fatalf("expected n2 deleted, got (%v, %v)", ok, err)
	}

	// Missing store returns ErrNotFound from ReadTx.
	if err := db2.ReadTx(ctx, []string{"temp"}, func(tx *Tx) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}

	// Upgrade to v3: DeleteIndex.
	_ = db2.Close()
	v3 := append(v2, Migration{
		Version: 3,
		Up: func(u *Upgrader) error {
			return u.DeleteIndex("notes", "by_slug")
		},
	})
	db3, err := Open(ctx, "notesdb", OpenOpts{Migrations: v3})
	if err != nil {
		t.Fatalf("Open v3 error: %v", err)
	}
	defer db3.Close()
	err = db3.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, TxGetByIndex[string](tx, "notes", "by_slug", "any"), func(_ string) error { return nil })
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after DeleteIndex, got %v", err)
	}
}

func TestPrimitiveAndCustomCodecs(t *testing.T) {
	ctx := testCtx(t)
	db, err := Open(ctx, "typesdb", OpenOpts{
		Migrations: []Migration{
			{Version: 1, Up: func(u *Upgrader) error { return u.CreateStore(StoreSchema{Name: "kv"}) }},
		},
	})
	if err != nil {
		t.Fatalf("Open error: %v", err)
	}
	defer db.Close()

	if err := Put(ctx, db, "kv", "i", 42); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Get[int](ctx, db, "kv", "i"); err != nil || !ok || v != 42 {
		t.Fatalf("int got (%d, %v, %v)", v, ok, err)
	}

	if err := Put(ctx, db, "kv", "i64", int64(9999999999)); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Get[int64](ctx, db, "kv", "i64"); err != nil || !ok || v != 9999999999 {
		t.Fatalf("int64 got (%d, %v, %v)", v, ok, err)
	}

	if err := Put(ctx, db, "kv", "f", 2.5); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Get[float64](ctx, db, "kv", "f"); err != nil || !ok || v != 2.5 {
		t.Fatalf("float64 got (%v, %v, %v)", v, ok, err)
	}

	if err := Put(ctx, db, "kv", "b", true); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Get[bool](ctx, db, "kv", "b"); err != nil || !ok || !v {
		t.Fatalf("bool got (%v, %v, %v)", v, ok, err)
	}

	if err := Put(ctx, db, "kv", "raw", []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Get[[]byte](ctx, db, "kv", "raw"); err != nil || !ok || !bytes.Equal(v, []byte{1, 2, 3}) {
		t.Fatalf("bytes got (%v, %v, %v)", v, ok, err)
	}

	c := itemCodec{}
	if err := Put(ctx, db, "kv", "custom", item{ID: "1", Name: "alpha"}, c); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Get[item](ctx, db, "kv", "custom", c); err != nil || !ok || v.Name != "alpha" {
		t.Fatalf("custom got (%+v, %v, %v)", v, ok, err)
	}
	if err := Put(ctx, db, "kv", "nocodec", item{ID: "1", Name: "x"}); !errors.Is(err, ErrNoCodec) {
		t.Fatalf("got %v, want ErrNoCodec", err)
	}
}

func TestTxChainingAndRollback(t *testing.T) {
	ctx := testCtx(t)
	db, err := Open(ctx, "txdb", OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					if err := u.CreateStore(StoreSchema{Name: "accounts"}); err != nil {
						return err
					}
					return u.AddIndex("accounts", IndexSchema{Name: "email", Unique: true})
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := Put(ctx, db, "accounts", "a1", 100); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db, "accounts", "a2", 50); err != nil {
		t.Fatal(err)
	}

	// Non-yielding chained transfer inside WriteTx.
	err = db.WriteTx(ctx, []string{"accounts"}, func(tx *Tx) error {
		Then(tx, TxGet[int](tx, "accounts", "a1"), func(bal1 int) error {
			Then(tx, TxPut(tx, "accounts", "a1", bal1-30), func(_ struct{}) error {
				Then(tx, TxGet[int](tx, "accounts", "a2"), func(bal2 int) error {
					Then(tx, TxPut(tx, "accounts", "a2", bal2+30), func(_ struct{}) error {
						return nil
					})
					return nil
				})
				return nil
			})
			return nil
		})
		return nil
	})
	if err != nil {
		t.Fatalf("WriteTx transfer failed: %v", err)
	}

	v1, _, _ := Get[int](ctx, db, "accounts", "a1")
	v2, _, _ := Get[int](ctx, db, "accounts", "a2")
	if v1 != 70 || v2 != 80 {
		t.Fatalf("got balances (%d, %d), want (70, 80)", v1, v2)
	}

	// Rollback when a chained Then callback returns an error.
	sentinel := errors.New("insufficient funds")
	err = db.WriteTx(ctx, []string{"accounts"}, func(tx *Tx) error {
		Then(tx, TxPut(tx, "accounts", "a1", 0), func(_ struct{}) error {
			return sentinel
		})
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("got %v, want %v", err, sentinel)
	}
	v1After, _, _ := Get[int](ctx, db, "accounts", "a1")
	if v1After != 70 {
		t.Fatalf("rollback failed: got %d, want 70", v1After)
	}

	// Index put & lookup + unique constraint error.
	err = db.WriteTx(ctx, []string{"accounts"}, func(tx *Tx) error {
		Then(tx, TxPutIndex(tx, "accounts", "email", "a@example.com", "a1"), func(_ struct{}) error {
			return nil
		})
		return nil
	})
	if err != nil {
		t.Fatalf("TxPutIndex error: %v", err)
	}

	var count int
	var byEmail int
	err = db.ReadTx(ctx, []string{"accounts"}, func(tx *Tx) error {
		Then(tx, TxCount(tx, "accounts"), func(n int) error {
			count = n
			return nil
		})
		Then(tx, TxGetByIndex[int](tx, "accounts", "email", "a@example.com"), func(v int) error {
			byEmail = v
			return nil
		})
		return nil
	})
	if err != nil || count != 2 || byEmail != 70 {
		t.Fatalf("ReadTx got (count=%d, byEmail=%d, err=%v)", count, byEmail, err)
	}

	err = db.WriteTx(ctx, []string{"accounts"}, func(tx *Tx) error {
		Then(tx, TxPutIndex(tx, "accounts", "email", "a@example.com", "a2"), func(_ struct{}) error {
			return nil
		})
		return nil
	})
	if !errors.Is(err, ErrConstraint) {
		t.Fatalf("got %v, want ErrConstraint", err)
	}
}

func TestVersionChangeReactive(t *testing.T) {
	ctx := testCtx(t)
	db, err := Open(ctx, "verdb", OpenOpts{
		Migrations: []Migration{
			{Version: 1, Up: func(u *Upgrader) error { return u.CreateStore(StoreSchema{Name: "s"}) }},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var outdated bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		outdated = db.VersionOutdated().Get(tr)
	})
	if outdated {
		t.Fatal("expected VersionOutdated=false initially")
	}

	db.TriggerVersionChange()
	if !outdated {
		t.Fatal("expected VersionOutdated=true after TriggerVersionChange")
	}
	if err := Put(ctx, db, "s", "k", "v"); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed after versionchange, got %v", err)
	}
}

func TestErrorPaths(t *testing.T) {
	ctx := testCtx(t)
	canceled, cancel := context.WithCancel(ctx)
	cancel()

	if _, err := Open(canceled, "x", OpenOpts{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}

	db, err := Open(ctx, "errdb", OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					if err := u.CreateStore(StoreSchema{Name: "s"}); err != nil {
						return err
					}
					if err := u.CreateStore(StoreSchema{Name: "s"}); !errors.Is(err, ErrStoreExists) {
						t.Fatalf("expected ErrStoreExists, got %v", err)
					}
					if err := u.AddIndex("s", IndexSchema{Name: "i"}); err != nil {
						return err
					}
					if err := u.AddIndex("s", IndexSchema{Name: "i"}); !errors.Is(err, ErrIndexExists) {
						t.Fatalf("expected ErrIndexExists, got %v", err)
					}
					return nil
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if v, ok, err := Get[string](ctx, db, "s", "missing"); err != nil || ok || v != "" {
		t.Fatalf("missing Get got (%q, %v, %v)", v, ok, err)
	}
	if err := db.ReadTx(canceled, []string{"s"}, func(tx *Tx) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}

	_ = db.Close()
	if err := Delete(ctx, db, "s", "k"); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v, want ErrClosed", err)
	}
	if _, _, err := Get[string](ctx, nil, "s", "k"); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v, want ErrClosed", err)
	}
	if err := Put(ctx, nil, "s", "k", "v"); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v, want ErrClosed", err)
	}
	if err := Delete(ctx, nil, "s", "k"); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v, want ErrClosed", err)
	}

	// Upgrader error paths & Backfill rollback.
	sentinel := errors.New("backfill boom")
	_, err = Open(ctx, "upgrader_errs", OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					if err := u.CreateStore(StoreSchema{Name: ""}); !errors.Is(err, ErrInvalidName) {
						t.Fatalf("expected ErrInvalidName, got %v", err)
					}
					if err := u.DeleteStore("missing"); !errors.Is(err, ErrNotFound) {
						t.Fatalf("expected ErrNotFound, got %v", err)
					}
					if err := u.AddIndex("missing", IndexSchema{Name: "i"}); !errors.Is(err, ErrNotFound) {
						t.Fatalf("expected ErrNotFound, got %v", err)
					}
					if err := u.DeleteIndex("missing", "i"); !errors.Is(err, ErrNotFound) {
						t.Fatalf("expected ErrNotFound, got %v", err)
					}
					if err := u.Backfill("missing", nil); !errors.Is(err, ErrNotFound) {
						t.Fatalf("expected ErrNotFound, got %v", err)
					}
					if err := u.CreateStore(StoreSchema{Name: "s"}); err != nil {
						return err
					}
					if err := u.AddIndex("s", IndexSchema{Name: ""}); !errors.Is(err, ErrInvalidName) {
						t.Fatalf("expected ErrInvalidName, got %v", err)
					}
					if err := u.DeleteIndex("s", "missing"); !errors.Is(err, ErrNotFound) {
						t.Fatalf("expected ErrNotFound, got %v", err)
					}
					return nil
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, func() *DB {
		d, _ := Open(ctx, "upgrader_errs", OpenOpts{
			Migrations: []Migration{{Version: 1, Up: func(u *Upgrader) error { return nil }}},
		})
		return d
	}(), "s", "k1", "v1"); err != nil {
		t.Fatal(err)
	}
	_, err = Open(ctx, "upgrader_errs", OpenOpts{
		Migrations: []Migration{
			{Version: 1, Up: func(u *Upgrader) error { return nil }},
			{
				Version: 2,
				Up: func(u *Upgrader) error {
					return u.Backfill("s", func(_ string, _ []byte) ([]byte, bool, error) {
						return nil, false, sentinel
					})
				},
			},
		},
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("got %v, want %v", err, sentinel)
	}

	// Nil Tx guards.
	if f := TxGet[string](nil, "s", "k"); f.err == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxPut[string](nil, "s", "k", "v"); f.err == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxDelete(nil, "s", "k"); f.err == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxPutIndex(nil, "s", "i", "ik", "pk"); f.err == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxGetByIndex[string](nil, "s", "i", "ik"); f.err == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxCount(nil, "s"); f.err == nil {
		t.Fatal("expected error for nil tx")
	}
}
