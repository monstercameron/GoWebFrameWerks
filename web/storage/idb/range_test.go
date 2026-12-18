package idb

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func openRangeTestDB(t *testing.T, ctx context.Context, name string) *DB {
	t.Helper()
	db, err := Open(ctx, name, OpenOpts{
		Migrations: []Migration{
			{
				Version: 1,
				Up: func(u *Upgrader) error {
					return u.CreateStore(StoreSchema{Name: "items"})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open(%q): %v", name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestKeyRangeContains(t *testing.T) {
	var nilRange *KeyRange
	if !nilRange.Contains("anything") || !nilRange.Contains("") {
		t.Fatal("nil KeyRange must match all keys")
	}

	only := KeyRangeOnly("b")
	if !only.Contains("b") || only.Contains("a") || only.Contains("c") || only.Contains("") {
		t.Fatalf("KeyRangeOnly(b) failed: %+v", only)
	}

	onlyEmpty := KeyRangeOnly("")
	if !onlyEmpty.Contains("") || onlyEmpty.Contains("a") {
		t.Fatalf("KeyRangeOnly(\"\") failed: %+v", onlyEmpty)
	}

	lowerClosed := KeyRangeLower("b", false)
	if lowerClosed.Contains("a") || !lowerClosed.Contains("b") || !lowerClosed.Contains("c") {
		t.Fatalf("KeyRangeLower(b, false) failed")
	}

	lowerOpen := KeyRangeLower("b", true)
	if lowerOpen.Contains("a") || lowerOpen.Contains("b") || !lowerOpen.Contains("c") {
		t.Fatalf("KeyRangeLower(b, true) failed")
	}

	upperClosed := KeyRangeUpper("b", false)
	if !upperClosed.Contains("a") || !upperClosed.Contains("b") || upperClosed.Contains("c") {
		t.Fatalf("KeyRangeUpper(b, false) failed")
	}

	upperOpen := KeyRangeUpper("b", true)
	if !upperOpen.Contains("a") || upperOpen.Contains("b") || upperOpen.Contains("c") {
		t.Fatalf("KeyRangeUpper(b, true) failed")
	}

	bound := KeyRangeBound("b", "d", false, true)
	for _, tc := range []struct {
		k    string
		want bool
	}{
		{"a", false},
		{"b", true},
		{"c", true},
		{"d", false},
		{"e", false},
	} {
		if got := bound.Contains(tc.k); got != tc.want {
			t.Errorf("KeyRangeBound(b,d,false,true).Contains(%q): got %v, want %v", tc.k, got, tc.want)
		}
	}

	inverted := KeyRangeBound("d", "b", false, false)
	if inverted.Contains("b") || inverted.Contains("c") || inverted.Contains("d") {
		t.Fatal("inverted KeyRangeBound must match no keys")
	}
}

func TestTxGetRangeAndPagination(t *testing.T) {
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test")
	}
	ctx := testCtx(t)
	db := openRangeTestDB(t, ctx, "rangedb")

	entries := []struct{ k, v string }{
		{"k1", "v1"},
		{"k2", "v2"},
		{"k3", "v3"},
		{"k4", "v4"},
		{"k5", "v5"},
	}
	for _, e := range entries {
		if err := Put(ctx, db, "items", e.k, e.v); err != nil {
			t.Fatalf("Put(%q): %v", e.k, err)
		}
	}

	// Page 1 forward over bounded range [k2, k5).
	p1, err := GetRange[string](ctx, db, "items", PageOptions{
		Range:  KeyRangeBound("k2", "k5", false, true),
		Offset: 0,
		Limit:  2,
	})
	if err != nil {
		t.Fatalf("GetRange p1: %v", err)
	}
	if p1.Total != 3 || !p1.HasMore || p1.NextOffset != 2 || strings.Join(p1.Items, ",") != "v2,v3" {
		t.Fatalf("p1 mismatch: %+v", p1)
	}

	// Page 2 forward.
	p2, err := GetRange[string](ctx, db, "items", PageOptions{
		Range:  KeyRangeBound("k2", "k5", false, true),
		Offset: p1.NextOffset,
		Limit:  2,
	})
	if err != nil {
		t.Fatalf("GetRange p2: %v", err)
	}
	if p2.Total != 3 || p2.HasMore || p2.NextOffset != 3 || strings.Join(p2.Items, ",") != "v4" {
		t.Fatalf("p2 mismatch: %+v", p2)
	}

	// Offset past end.
	pEmpty, err := GetRange[string](ctx, db, "items", PageOptions{
		Range:  KeyRangeBound("k2", "k5", false, true),
		Offset: 10,
		Limit:  2,
	})
	if err != nil {
		t.Fatalf("GetRange empty: %v", err)
	}
	if pEmpty.Total != 3 || pEmpty.HasMore || len(pEmpty.Items) != 0 || pEmpty.NextOffset != 3 {
		t.Fatalf("pEmpty mismatch: %+v", pEmpty)
	}

	// Reverse order with limit.
	rev, err := GetRange[string](ctx, db, "items", PageOptions{
		Range:   KeyRangeLower("k2", false),
		Offset:  1,
		Limit:   2,
		Reverse: true,
	})
	if err != nil {
		t.Fatalf("GetRange reverse: %v", err)
	}
	// Matching keys reversed: k5, k4, k3, k2 -> offset 1, limit 2 => v4, v3.
	if rev.Total != 4 || !rev.HasMore || rev.NextOffset != 3 || strings.Join(rev.Items, ",") != "v4,v3" {
		t.Fatalf("rev mismatch: %+v", rev)
	}

	// Direct TxForEach with early stop.
	var seen []string
	err = ForEach[string](ctx, db, "items", PageOptions{
		Range:   KeyRangeUpper("k4", false),
		Reverse: true,
	}, func(v string) bool {
		seen = append(seen, v)
		return len(seen) < 2
	})
	if err != nil {
		t.Fatalf("ForEach: %v", err)
	}
	if strings.Join(seen, ",") != "v4,v3" {
		t.Fatalf("ForEach early stop got %v, want [v4 v3]", seen)
	}

	// Nil DB returns ErrClosed.
	if _, err := GetRange[string](ctx, nil, "items", PageOptions{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("GetRange(nil DB): got %v, want ErrClosed", err)
	}
}

func TestTxCountRange(t *testing.T) {
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test")
	}
	ctx := testCtx(t)
	db := openRangeTestDB(t, ctx, "countdb")

	for _, k := range []string{"a1", "a2", "b1", "b2", "c1"} {
		if err := Put(ctx, db, "items", k, k); err != nil {
			t.Fatalf("Put(%q): %v", k, err)
		}
	}

	all, err := CountRange(ctx, db, "items", nil)
	if err != nil || all != 5 {
		t.Fatalf("CountRange(nil): got (%d, %v), want (5, nil)", all, err)
	}

	onlyB, err := CountRange(ctx, db, "items", KeyRangeBound("b", "c", false, true))
	if err != nil || onlyB != 2 {
		t.Fatalf("CountRange([b,c)): got (%d, %v), want (2, nil)", onlyB, err)
	}

	exact, err := CountRange(ctx, db, "items", KeyRangeOnly("a2"))
	if err != nil || exact != 1 {
		t.Fatalf("CountRange(only a2): got (%d, %v), want (1, nil)", exact, err)
	}

	none, err := CountRange(ctx, db, "items", KeyRangeLower("z", false))
	if err != nil || none != 0 {
		t.Fatalf("CountRange(>=z): got (%d, %v), want (0, nil)", none, err)
	}

	if _, err := CountRange(ctx, nil, "items", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("CountRange(nil DB): got %v, want ErrClosed", err)
	}
}

func TestVersionedCodecMigrationAndLegacyFallback(t *testing.T) {
	if isWasmTarget() {
		t.Skip("native MemoryManager Open test")
	}

	type note struct {
		Title string
		Body  string
		Tag   string
	}

	// Verify compile-time Codec[T] satisfaction.
	var _ Codec[note] = VersionedCodec[note]{}

	v1Codec := NewVersionedCodec[note](
		1,
		func(n note) ([]byte, error) {
			return []byte(n.Title + "|" + n.Body), nil
		},
		map[uint16]func([]byte) (note, error){
			1: func(b []byte) (note, error) {
				parts := strings.SplitN(string(b), "|", 2)
				if len(parts) != 2 {
					return note{}, errors.New("bad v1 note")
				}
				return note{Title: parts[0], Body: parts[1]}, nil
			},
		},
		nil,
	)

	v2Codec := NewVersionedCodec[note](
		2,
		func(n note) ([]byte, error) {
			return []byte(n.Title + "|" + n.Body + "|" + n.Tag), nil
		},
		map[uint16]func([]byte) (note, error){
			1: func(b []byte) (note, error) {
				parts := strings.SplitN(string(b), "|", 2)
				if len(parts) != 2 {
					return note{}, errors.New("bad v1 note")
				}
				return note{Title: parts[0], Body: parts[1], Tag: "migrated-v1"}, nil
			},
			2: func(b []byte) (note, error) {
				parts := strings.SplitN(string(b), "|", 3)
				if len(parts) != 3 {
					return note{}, errors.New("bad v2 note")
				}
				return note{Title: parts[0], Body: parts[1], Tag: parts[2]}, nil
			},
		},
		func(raw []byte) (note, error) {
			return note{Title: string(raw), Body: "", Tag: "legacy"}, nil
		},
	)

	// Verify exact 6-byte magic + big-endian uint16 header.
	encV2, err := v2Codec.Encode(note{Title: "Hello", Body: "World", Tag: "work"})
	if err != nil {
		t.Fatalf("v2 Encode: %v", err)
	}
	wantPrefix := []byte{'F', 'W', 'V', 0x00, 0x00, 0x02}
	if !bytes.HasPrefix(encV2, wantPrefix) {
		t.Fatalf("encoded header: got %x, want prefix %x", encV2[:6], wantPrefix)
	}
	if ver, ok := InspectRecordVersion(encV2); !ok || ver != 2 {
		t.Fatalf("InspectRecordVersion: got (%d, %v), want (2, true)", ver, ok)
	}

	// Store legacy raw record, v1 record, and v2 record in the same IDB store
	// and verify v2Codec reads all three cleanly via GetRange!
	ctx := testCtx(t)
	db := openRangeTestDB(t, ctx, "versioneddb")

	if err := Put(ctx, db, "items", "1-legacy", []byte("Plain Legacy Title")); err != nil {
		t.Fatalf("Put legacy: %v", err)
	}
	if err := Put(ctx, db, "items", "2-v1", note{Title: "Old", Body: "Text"}, v1Codec); err != nil {
		t.Fatalf("Put v1: %v", err)
	}
	if err := Put(ctx, db, "items", "3-v2", note{Title: "New", Body: "Body", Tag: "pinned"}, v2Codec); err != nil {
		t.Fatalf("Put v2: %v", err)
	}

	page, err := GetRange[note](ctx, db, "items", PageOptions{}, v2Codec)
	if err != nil {
		t.Fatalf("GetRange with v2Codec: %v", err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(page.Items))
	}
	if page.Items[0] != (note{Title: "Plain Legacy Title", Tag: "legacy"}) {
		t.Errorf("legacy item mismatch: %+v", page.Items[0])
	}
	if page.Items[1] != (note{Title: "Old", Body: "Text", Tag: "migrated-v1"}) {
		t.Errorf("v1 item mismatch: %+v", page.Items[1])
	}
	if page.Items[2] != (note{Title: "New", Body: "Body", Tag: "pinned"}) {
		t.Errorf("v2 item mismatch: %+v", page.Items[2])
	}

	// Unsupported version returns ErrCodec.
	if _, err := v1Codec.Decode(encV2); !errors.Is(err, ErrCodec) {
		t.Fatalf("unsupported version: got %v, want ErrCodec", err)
	}

	// Unversioned payload without LegacyDecoder returns ErrCodec.
	if _, err := v1Codec.Decode([]byte("plain")); !errors.Is(err, ErrCodec) {
		t.Fatalf("unversioned without legacy decoder: got %v, want ErrCodec", err)
	}

	// Nil EncodeFn returns ErrCodec.
	var emptyCodec VersionedCodec[note]
	if _, err := emptyCodec.Encode(note{}); !errors.Is(err, ErrCodec) {
		t.Fatalf("nil EncodeFn: got %v, want ErrCodec", err)
	}
}
