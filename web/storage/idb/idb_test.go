package idb

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func isWasmTarget() bool {
	return runtime.GOOS == "js" && runtime.GOARCH == "wasm"
}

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
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test; js/wasm fallback covered in TestOpenWithFallbackDegradedMode")
	}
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
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test; js/wasm fallback covered in TestOpenWithFallbackDegradedMode")
	}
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
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test; js/wasm fallback covered in TestOpenWithFallbackDegradedMode")
	}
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
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test; js/wasm fallback covered in TestOpenWithFallbackDegradedMode")
	}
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
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test; js/wasm fallback covered in TestOpenWithFallbackDegradedMode")
	}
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
	if f := TxGet[string](nil, "s", "k"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxPut[string](nil, "s", "k", "v"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxDelete(nil, "s", "k"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxPutIndex(nil, "s", "i", "ik", "pk"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxGetByIndex[string](nil, "s", "i", "ik"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := TxCount(nil, "s"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := Count(nil, "s"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := GetAllKeys(nil, "s"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
	if f := GetAll[string](nil, "s"); f.immediateErr() == nil {
		t.Fatal("expected error for nil tx")
	}
}

func TestGetAllGetAllKeysAndCountInTx(t *testing.T) {
	ctx := testCtx(t)
	dbName := "getall_test_db"
	db, _, err := OpenWithFallback(ctx, dbName, OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					if err := u.CreateStore(StoreSchema{Name: "notes"}); err != nil {
						return err
					}
					return u.CreateStore(StoreSchema{Name: "items"})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("OpenWithFallback error: %v", err)
	}
	defer db.Close()

	// Empty store returns empty slices and count 0.
	var emptyKeys []string
	var emptyVals []string
	var emptyCount int
	err = db.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, GetAllKeys(tx, "notes"), func(keys []string) error {
			emptyKeys = keys
			return nil
		})
		Then(tx, GetAll[string](tx, "notes"), func(vals []string) error {
			emptyVals = vals
			return nil
		})
		Then(tx, Count(tx, "notes"), func(n int) error {
			emptyCount = n
			return nil
		})
		return nil
	})
	if err != nil {
		t.Fatalf("empty ReadTx error: %v", err)
	}
	if len(emptyKeys) != 0 || len(emptyVals) != 0 || emptyCount != 0 {
		t.Fatalf("expected empty store, got keys=%v vals=%v count=%d", emptyKeys, emptyVals, emptyCount)
	}

	// Insert out of sorted key order and verify GetAllKeys/GetAll return sorted order + Count matches.
	if err := Put(ctx, db, "notes", "k3", "third"); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db, "notes", "k1", "first"); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db, "notes", "k2", "second"); err != nil {
		t.Fatal(err)
	}

	// Chain Count -> GetAllKeys -> GetAll -> conditional Put inside a single WriteTx without yielding!
	var gotKeys []string
	var gotVals []string
	var gotCount int
	var finalCount int
	err = db.WriteTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, Count(tx, "notes"), func(n int) error {
			gotCount = n
			Then(tx, GetAllKeys(tx, "notes"), func(keys []string) error {
				gotKeys = keys
				Then(tx, GetAll[string](tx, "notes"), func(vals []string) error {
					gotVals = vals
					Then(tx, TxPut(tx, "notes", "k4", "fourth"), func(_ struct{}) error {
						Then(tx, Count(tx, "notes"), func(n2 int) error {
							finalCount = n2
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
		return nil
	})
	if err != nil {
		t.Fatalf("chained WriteTx error: %v", err)
	}
	if gotCount != 3 || finalCount != 4 {
		t.Fatalf("got counts (%d, %d), want (3, 4)", gotCount, finalCount)
	}
	wantKeys := []string{"k1", "k2", "k3"}
	if len(gotKeys) != len(wantKeys) {
		t.Fatalf("gotKeys=%v, want %v", gotKeys, wantKeys)
	}
	for i := range wantKeys {
		if gotKeys[i] != wantKeys[i] {
			t.Fatalf("gotKeys[%d]=%q, want %q", i, gotKeys[i], wantKeys[i])
		}
	}
	wantVals := []string{"first", "second", "third"}
	if len(gotVals) != len(wantVals) {
		t.Fatalf("gotVals=%v, want %v", gotVals, wantVals)
	}
	for i := range wantVals {
		if gotVals[i] != wantVals[i] {
			t.Fatalf("gotVals[%d]=%q, want %q", i, gotVals[i], wantVals[i])
		}
	}

	// Test GetAll with custom Codec[T].
	codec := itemCodec{}
	if err := Put(ctx, db, "items", "b", item{ID: "b", Name: "beta"}, codec); err != nil {
		t.Fatal(err)
	}
	if err := Put(ctx, db, "items", "a", item{ID: "a", Name: "alpha"}, codec); err != nil {
		t.Fatal(err)
	}
	var gotItems []item
	err = db.ReadTx(ctx, []string{"items"}, func(tx *Tx) error {
		Then(tx, GetAll[item](tx, "items", codec), func(items []item) error {
			gotItems = items
			return nil
		})
		return nil
	})
	if err != nil {
		t.Fatalf("GetAll custom codec error: %v", err)
	}
	if len(gotItems) != 2 || gotItems[0].Name != "alpha" || gotItems[1].Name != "beta" {
		t.Fatalf("gotItems=%+v, want [alpha, beta]", gotItems)
	}

	// Missing store returns ErrNotFound for GetAllKeys/GetAll/Count.
	err = db.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, GetAllKeys(tx, "missing"), func(_ []string) error { return nil })
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAllKeys missing store got %v, want ErrNotFound", err)
	}
	err = db.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, GetAll[string](tx, "missing"), func(_ []string) error { return nil })
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAll missing store got %v, want ErrNotFound", err)
	}
	err = db.ReadTx(ctx, []string{"notes"}, func(tx *Tx) error {
		Then(tx, Count(tx, "missing"), func(_ int) error { return nil })
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Count missing store got %v, want ErrNotFound", err)
	}
}

func TestOpenWithFallbackDegradedMode(t *testing.T) {
	mgr := NewMemoryManager()
	// On native, simulate private-browsing SecurityError / ErrUnavailable.
	// On js/wasm (Node.js), window.indexedDB is natively undefined (ErrUnavailable).
	mgr.SetOpenError(ErrSecurity)

	ctx, owner := rx.NewRootContext(WithManager(context.Background(), mgr))
	t.Cleanup(owner.Dispose)

	// Invalid inputs and migration errors must NOT be swallowed by OpenWithFallback.
	if _, _, err := OpenWithFallback(ctx, "", OpenOpts{}); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("empty name got %v, want ErrInvalidName", err)
	}
	migBoom := errors.New("migration syntax error")
	if _, _, err := OpenWithFallback(ctx, "fallback_mig_fail", OpenOpts{
		Migrations: []Migration{
			{Version: 1, Up: func(_ *Upgrader) error { return migBoom }},
		},
	}); !errors.Is(err, migBoom) {
		t.Fatalf("migration error got %v, want %v", err, migBoom)
	}

	// Open v1 in degraded in-memory mode.
	v1 := []Migration{
		{
			Version: 1,
			Up: func(u *Upgrader) error {
				if err := u.CreateStore(StoreSchema{Name: "drafts"}); err != nil {
					return err
				}
				return u.AddIndex("drafts", IndexSchema{Name: "by_tag", Unique: true})
			},
		},
	}

	db, degraded, err := OpenWithFallback(ctx, "fallback_app_db", OpenOpts{Migrations: v1})
	if err != nil {
		t.Fatalf("OpenWithFallback v1 error: %v", err)
	}
	if !degraded {
		t.Fatal("expected degraded=true when IndexedDB is unavailable/blocked")
	}

	// Full CRUD + GetAllKeys + GetAll + Count + Rollback in degraded mode!
	if err := Put(ctx, db, "drafts", "d2", "second"); err != nil {
		t.Fatalf("Put d2 error: %v", err)
	}
	if err := Put(ctx, db, "drafts", "d1", "first"); err != nil {
		t.Fatalf("Put d1 error: %v", err)
	}

	got, ok, err := Get[string](ctx, db, "drafts", "d1")
	if err != nil || !ok || got != "first" {
		t.Fatalf("Get d1 got (%q, %v, %v), want (%q, true, nil)", got, ok, err, "first")
	}

	// Rollback check in degraded mode.
	rollbackErr := errors.New("abort degraded tx")
	err = db.WriteTx(ctx, []string{"drafts"}, func(tx *Tx) error {
		Then(tx, TxPut(tx, "drafts", "d1", "corrupted"), func(_ struct{}) error {
			return rollbackErr
		})
		return nil
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("got %v, want %v", err, rollbackErr)
	}
	gotAfterRollback, _, _ := Get[string](ctx, db, "drafts", "d1")
	if gotAfterRollback != "first" {
		t.Fatalf("rollback in degraded mode failed: got %q, want %q", gotAfterRollback, "first")
	}

	var keys []string
	var vals []string
	var cnt int
	err = db.ReadTx(ctx, []string{"drafts"}, func(tx *Tx) error {
		Then(tx, GetAllKeys(tx, "drafts"), func(k []string) error { keys = k; return nil })
		Then(tx, GetAll[string](tx, "drafts"), func(v []string) error { vals = v; return nil })
		Then(tx, Count(tx, "drafts"), func(n int) error { cnt = n; return nil })
		return nil
	})
	if err != nil {
		t.Fatalf("degraded ReadTx error: %v", err)
	}
	if cnt != 2 || len(keys) != 2 || keys[0] != "d1" || keys[1] != "d2" || vals[0] != "first" || vals[1] != "second" {
		t.Fatalf("degraded read got keys=%v vals=%v cnt=%d", keys, vals, cnt)
	}

	if err := Delete(ctx, db, "drafts", "d2"); err != nil {
		t.Fatalf("Delete d2 error: %v", err)
	}
	if _, ok, err := Get[string](ctx, db, "drafts", "d2"); err != nil || ok {
		t.Fatalf("expected d2 deleted, got (%v, %v)", ok, err)
	}
	_ = db.Close()

	// Upgrade v1 -> v2 with Backfill in degraded mode!
	v2 := append(v1, Migration{
		Version: 2,
		Up: func(u *Upgrader) error {
			return u.Backfill("drafts", func(_ string, val []byte) ([]byte, bool, error) {
				return append([]byte("migrated:"), val...), true, nil
			})
		},
	})
	db2, degraded2, err := OpenWithFallback(ctx, "fallback_app_db", OpenOpts{Migrations: v2})
	if err != nil {
		t.Fatalf("OpenWithFallback v2 error: %v", err)
	}
	if !degraded2 {
		t.Fatal("expected degraded=true on v2")
	}
	defer db2.Close()

	gotMigrated, ok, err := Get[string](ctx, db2, "drafts", "d1")
	if err != nil || !ok || gotMigrated != "migrated:first" {
		t.Fatalf("degraded v2 backfill got (%q, %v, %v), want (%q, true, nil)", gotMigrated, ok, err, "migrated:first")
	}

	// On native, clearing openErr makes OpenWithFallback return degraded=false.
	if !isWasmTarget() {
		mgr.SetOpenError(nil)
		normalDB, normalDegraded, err := OpenWithFallback(ctx, "normal_db", OpenOpts{Migrations: v1})
		if err != nil {
			t.Fatalf("normal OpenWithFallback error: %v", err)
		}
		defer normalDB.Close()
		if normalDegraded {
			t.Fatal("expected degraded=false when IndexedDB succeeds")
		}
	}
}

func TestWriteQueueStrictFIFOOrdering(t *testing.T) {
	mgr := NewMemoryManager()
	ctx, owner := rx.NewRootContext(WithManager(context.Background(), mgr))

	db, _, err := OpenWithFallback(ctx, "write_queue_fifo_db", OpenOpts{
		Migrations: []Migration{
			{Version: 1, Up: func(u *Upgrader) error { return u.CreateStore(StoreSchema{Name: "doc"}) }},
		},
	})
	if err != nil {
		t.Fatalf("OpenWithFallback error: %v", err)
	}
	defer db.Close()

	// Warm up Go runtime timer/js goroutines and settle scheduler before taking WriteQueue baseline.
	time.Sleep(1 * time.Millisecond)
	runtime.Gosched()
	baseline := runtime.NumGoroutine()

	q := NewWriteQueue(ctx)

	// Enqueue slow save #1 ("v1") then fast save #2 ("v2") concurrently;
	// strict FIFO guarantees "v1" runs first and "v2" ALWAYS lands last.
	var mu sync.Mutex
	var order []string

	v1Started := make(chan struct{})
	releaseV1 := make(chan struct{})

	ch1 := q.Enqueue(func(wctx context.Context) error {
		close(v1Started)
		<-releaseV1
		time.Sleep(25 * time.Millisecond)
		if err := Put(wctx, db, "doc", "active", "v1"); err != nil {
			return err
		}
		mu.Lock()
		order = append(order, "v1")
		mu.Unlock()
		return nil
	})

	// Wait until v1 is actively in flight before enqueuing fast v2 from another goroutine.
	<-v1Started

	ch2Done := make(chan (<-chan error), 1)
	go func() {
		ch2Done <- q.Enqueue(func(wctx context.Context) error {
			if err := Put(wctx, db, "doc", "active", "v2"); err != nil {
				return err
			}
			mu.Lock()
			order = append(order, "v2")
			mu.Unlock()
			return nil
		})
	}()
	ch2 := <-ch2Done

	// Also enqueue a failing job followed by a final "v3" job to verify errors don't wedge FIFO.
	sentinel := errors.New("transient save failure")
	chErr := q.Enqueue(func(_ context.Context) error {
		return sentinel
	})
	ch3 := q.Enqueue(func(wctx context.Context) error {
		if err := Put(wctx, db, "doc", "active", "v2"); err != nil {
			return err
		}
		mu.Lock()
		order = append(order, "v2-final")
		mu.Unlock()
		return nil
	})

	// Unblock slow save #1 now that v2 is already queued behind it.
	close(releaseV1)

	if err := q.Flush(ctx); err != nil {
		t.Fatalf("Flush error: %v", err)
	}
	if err := <-ch1; err != nil {
		t.Fatalf("save #1 error: %v", err)
	}
	if err := <-ch2; err != nil {
		t.Fatalf("save #2 error: %v", err)
	}
	if err := <-chErr; !errors.Is(err, sentinel) {
		t.Fatalf("err job got %v, want %v", err, sentinel)
	}
	if err := <-ch3; err != nil {
		t.Fatalf("save #3 error: %v", err)
	}

	mu.Lock()
	gotOrder := append([]string(nil), order...)
	mu.Unlock()
	if len(gotOrder) != 3 || gotOrder[0] != "v1" || gotOrder[1] != "v2" || gotOrder[2] != "v2-final" {
		t.Fatalf("unexpected execution order %v, want [v1 v2 v2-final]", gotOrder)
	}

	latest, ok, err := Get[string](ctx, db, "doc", "active")
	if err != nil || !ok || latest != "v2" {
		t.Fatalf("latest saved value got (%q, %v, %v), want (%q, true, nil)", latest, ok, err, "v2")
	}

	// Disposing Owner stops the worker goroutine cleanly with zero goroutine leaks.
	owner.Dispose()

	select {
	case <-q.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("WriteQueue worker did not stop after Owner.Dispose()")
	}

	// Enqueue after Owner.Dispose() returns ErrClosed immediately and Close is idempotent.
	q.Close()
	q.Close()
	if err := <-q.Enqueue(func(_ context.Context) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("Enqueue after Close got %v, want ErrClosed", err)
	}

	// Verify zero goroutine leaks after worker exit.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.Gosched()
		if runtime.NumGoroutine() <= baseline {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("goroutine leak detected: before=%d after=%d", baseline, runtime.NumGoroutine())
}

func TestTxDeleteCleansUpIndexes(t *testing.T) {
	if isWasmTarget() {
		t.Skip("native in-memory index cleanup test")
	}
	ctx := testCtx(t)
	db, err := Open(ctx, "idx_delete_db", OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					if err := u.CreateStore(StoreSchema{Name: "users"}); err != nil {
						return err
					}
					if err := u.AddIndex("users", IndexSchema{Name: "email", Unique: true}); err != nil {
						return err
					}
					return u.AddIndex("users", IndexSchema{Name: "role", Unique: false})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open error: %v", err)
	}
	defer db.Close()

	err = db.WriteTx(ctx, []string{"users"}, func(tx *Tx) error {
		Then(tx, TxPut(tx, "users", "u1", "alice"), func(_ struct{}) error { return nil })
		Then(tx, TxPut(tx, "users", "u2", "bob"), func(_ struct{}) error { return nil })
		Then(tx, TxPutIndex(tx, "users", "email", "alice@example.com", "u1"), func(_ struct{}) error { return nil })
		Then(tx, TxPutIndex(tx, "users", "role", "admin", "u1"), func(_ struct{}) error { return nil })
		Then(tx, TxPutIndex(tx, "users", "role", "admin", "u2"), func(_ struct{}) error { return nil })
		return nil
	})
	if err != nil {
		t.Fatalf("seed WriteTx error: %v", err)
	}

	// Delete u1 and verify both unique and non-unique indexes pruned u1.
	if err := Delete(ctx, db, "users", "u1"); err != nil {
		t.Fatalf("Delete u1 error: %v", err)
	}

	err = db.ReadTx(ctx, []string{"users"}, func(tx *Tx) error {
		Then(tx, TxGetByIndex[string](tx, "users", "email", "alice@example.com"), func(_ string) error { return nil })
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("lookup deleted unique index key got %v, want ErrNotFound", err)
	}

	// Reusing the freed unique email for u2 must succeed (no stale ErrConstraint).
	err = db.WriteTx(ctx, []string{"users"}, func(tx *Tx) error {
		Then(tx, TxPutIndex(tx, "users", "email", "alice@example.com", "u2"), func(_ struct{}) error { return nil })
		return nil
	})
	if err != nil {
		t.Fatalf("reusing deleted unique index key failed: %v", err)
	}

	var byRole string
	err = db.ReadTx(ctx, []string{"users"}, func(tx *Tx) error {
		Then(tx, TxGetByIndex[string](tx, "users", "role", "admin"), func(v string) error {
			byRole = v
			return nil
		})
		return nil
	})
	if err != nil || byRole != "bob" {
		t.Fatalf("non-unique index after deleting u1 got (%q, %v), want (%q, nil)", byRole, err, "bob")
	}

	// Deleting u2 leaves the role index empty -> ErrNotFound.
	if err := Delete(ctx, db, "users", "u2"); err != nil {
		t.Fatalf("Delete u2 error: %v", err)
	}
	err = db.ReadTx(ctx, []string{"users"}, func(tx *Tx) error {
		Then(tx, TxGetByIndex[string](tx, "users", "role", "admin"), func(_ string) error { return nil })
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("lookup emptied non-unique index key got %v, want ErrNotFound", err)
	}
}
