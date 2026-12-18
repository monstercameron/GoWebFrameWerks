package idbjson

import (
	"context"
	"math"
	"runtime"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type sampleDoc struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Tags    []string `json:"tags,omitempty"`
	Pinned  bool     `json:"pinned"`
	Version int64    `json:"version"`
}

func TestCodecRoundTripAndInvalidJSON(t *testing.T) {
	c := Codec[sampleDoc]()

	want := sampleDoc{
		ID:      "doc-1",
		Title:   "Quarterly Plan",
		Tags:    []string{"work", "q4"},
		Pinned:  true,
		Version: 7,
	}

	raw, err := c.Encode(want)
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}

	got, err := c.Decode(raw)
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}
	if got.ID != want.ID || got.Title != want.Title || got.Pinned != want.Pinned || got.Version != want.Version ||
		len(got.Tags) != len(want.Tags) || got.Tags[0] != want.Tags[0] || got.Tags[1] != want.Tags[1] {
		t.Fatalf("Decode got %+v, want %+v", got, want)
	}

	// Invalid JSON returns an error and zero value.
	bad, err := c.Decode([]byte(`{"id": "doc-1", "title": `))
	if err == nil {
		t.Fatal("expected error for truncated JSON")
	}
	if bad.ID != "" || bad.Title != "" || bad.Pinned || bad.Version != 0 || bad.Tags != nil {
		t.Fatalf("expected zero value on decode error, got %+v", bad)
	}

	// Wrong JSON type returns an error.
	if _, err := c.Decode([]byte(`{"version":"not-a-number"}`)); err == nil {
		t.Fatal("expected error for mismatched JSON field type")
	}

	// Unencodable float64 (NaN) returns an error.
	fc := Codec[float64]()
	if _, err := fc.Encode(math.NaN()); err == nil {
		t.Fatal("expected error encoding NaN")
	}
}

func TestCodecWithIDBStoreAndCollection(t *testing.T) {
	if runtime.GOOS == "js" && runtime.GOARCH == "wasm" {
		t.Skip("native MemoryManager integration test")
	}

	mgr := idb.NewMemoryManager()
	ctx, owner := rx.NewRootContext(idb.WithManager(context.Background(), mgr))
	defer owner.Dispose()

	db, err := idb.Open(ctx, "idbjson_test_db", idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "docs"})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open error: %v", err)
	}
	defer db.Close()

	codec := Codec[sampleDoc]()
	doc := sampleDoc{ID: "d1", Title: "Hello", Tags: []string{"go", "wasm"}, Pinned: true, Version: 2}
	if err := idb.Put(ctx, db, "docs", doc.ID, doc, codec); err != nil {
		t.Fatalf("Put error: %v", err)
	}

	got, found, err := idb.Get[sampleDoc](ctx, db, "docs", "d1", codec)
	if err != nil || !found {
		t.Fatalf("Get = (%+v, %v, %v), want found", got, found, err)
	}
	if got.Title != "Hello" || len(got.Tags) != 2 || !got.Pinned || got.Version != 2 {
		t.Fatalf("Get mismatch: %+v", got)
	}

	col := idb.NewCollection(ctx, db, idb.CollectionOptions[sampleDoc]{
		Store: "docs",
		Codec: codec,
		Key:   func(d sampleDoc) string { return d.ID },
	})
	if err := col.Load(ctx); err != nil {
		t.Fatalf("Collection.Load error: %v", err)
	}
	if col.List().PeekLen() != 1 {
		t.Fatalf("Collection length = %d, want 1", col.List().PeekLen())
	}
}
