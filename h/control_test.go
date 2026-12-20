package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type keyStringCustom struct {
	id string
}

func (k keyStringCustom) KeyString() string { return "ks:" + k.id }
func (k keyStringCustom) String() string    { return "str:" + k.id }

type stringerOnlyCustom struct {
	id string
}

func (s stringerOnlyCustom) String() string { return "s:" + s.id }

type namedID string

func (id namedID) KeyString() string { return string(id) }

type unstringableNamedID string

type unstringableStructKey struct {
	ID int
}

func isProdBuild() bool {
	defer func() { _ = recover() }()
	return h.Attr("onclick", "x") == nil
}

func TestControlKeyStringAndStringer(t *testing.T) {
	if got := h.KeyString(keyStringCustom{id: "42"}); got != "ks:42" {
		t.Fatalf("KeyString() method priority got %q, want %q", got, "ks:42")
	}
	if got := h.KeyString(stringerOnlyCustom{id: "7"}); got != "s:7" {
		t.Fatalf("String() fallback got %q, want %q", got, "s:7")
	}
	if got := h.KeyString(namedID("user-1")); got != "user-1" {
		t.Fatalf("namedID.KeyString() got %q, want %q", got, "user-1")
	}

	// Primitives through h.For.
	list := rx.NewKeyedList(
		[]string{"a", "b"},
		func(s string) string { return s },
	)
	forNode := h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
		return h.T(item.Peek())
	}).(*view.ForNode)
	rows := forNode.Rows(nil)
	if len(rows) != 2 || rows[0].Key != "a" || rows[1].Key != "b" {
		t.Fatalf("unexpected For string keys: %+v", rows)
	}
	cur := forNode.RowsFast(nil)
	if cur.Len() != 2 || cur.Key(0) != "a" || cur.Key(1) != "b" {
		t.Fatalf("unexpected ForCursor string keys: len=%d k0=%q k1=%q", cur.Len(), cur.Key(0), cur.Key(1))
	}

	// Int keys through ForCursor fast path.
	intList := rx.NewKeyedList([]int{10, 20}, func(v int) int { return v })
	intCur := h.For(intList, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
		return h.Int(item.Peek())
	}).(*view.ForNode).RowsFast(nil)
	if intCur.Len() != 2 || intCur.Key(0) != "10" || intCur.Key(1) != "20" {
		t.Fatalf("unexpected ForCursor int keys: len=%d k0=%q k1=%q", intCur.Len(), intCur.Key(0), intCur.Key(1))
	}

	// Named primitive with KeyString() through h.ForSlice.
	items := rx.NewEqual([]namedID{"n1", "n2"}, nil)
	sliceNode := h.ForSlice(items.Get, func(v namedID) namedID { return v }, func(a, b namedID) bool { return a == b },
		func(_ context.Context, _ rx.Read[namedID], _ rx.Read[int]) h.Node {
			return h.T("ok")
		}).(*view.ForNode)
	sRows := sliceNode.Rows(nil)
	if len(sRows) != 2 || sRows[0].Key != "n1" || sRows[1].Key != "n2" {
		t.Fatalf("unexpected ForSlice KeyString() keys: %+v", sRows)
	}

	// KeyString() and String() custom structs through h.For.
	ksList := rx.NewKeyedList(
		[]keyStringCustom{{id: "1"}},
		func(k keyStringCustom) keyStringCustom { return k },
	)
	ksRows := h.For(ksList, func(_ context.Context, _ rx.Read[keyStringCustom], _ rx.Read[int]) h.Node {
		return h.T("ok")
	}).(*view.ForNode).Rows(nil)
	if len(ksRows) != 1 || ksRows[0].Key != "ks:1" {
		t.Fatalf("unexpected KeyString() row keys: %+v", ksRows)
	}

	strList := rx.NewKeyedList(
		[]stringerOnlyCustom{{id: "2"}},
		func(k stringerOnlyCustom) stringerOnlyCustom { return k },
	)
	strRows := h.For(strList, func(_ context.Context, _ rx.Read[stringerOnlyCustom], _ rx.Read[int]) h.Node {
		return h.T("ok")
	}).(*view.ForNode).Rows(nil)
	if len(strRows) != 1 || strRows[0].Key != "s:2" {
		t.Fatalf("unexpected String() row keys: %+v", strRows)
	}
}

// TestForInternsUnstringableKeys checks that keys formatKey cannot print (a
// struct key, a defined string type) get distinct, stable row keys in every
// build instead of panicking or falling back to positional keys.
func TestForInternsUnstringableKeys(t *testing.T) {
	structList := rx.NewKeyedList(
		[]unstringableStructKey{{ID: 1}, {ID: 2}},
		func(k unstringableStructKey) unstringableStructKey { return k },
	)
	forNode := h.For(structList, func(_ context.Context, _ rx.Read[unstringableStructKey], _ rx.Read[int]) h.Node {
		return h.T("row")
	}).(*view.ForNode)

	namedSig := rx.NewEqual([]unstringableNamedID{"a", "b"}, nil)
	sliceNode := h.ForSlice(namedSig.Get, func(v unstringableNamedID) unstringableNamedID { return v }, func(a, b unstringableNamedID) bool { return a == b },
		func(_ context.Context, _ rx.Read[unstringableNamedID], _ rx.Read[int]) h.Node {
			return h.T("row")
		}).(*view.ForNode)

	for name, node := range map[string]*view.ForNode{"For": forNode, "ForSlice": sliceNode} {
		rows := node.Rows(nil)
		if len(rows) != 2 || rows[0].Key == "" || rows[1].Key == "" || rows[0].Key == rows[1].Key {
			t.Fatalf("%s: keys should be non-empty and distinct, got: %+v", name, rows)
		}
		again := node.Rows(nil)
		if again[0].Key != rows[0].Key || again[1].Key != rows[1].Key {
			t.Fatalf("%s: keys changed between renders: %q,%q then %q,%q", name, rows[0].Key, rows[1].Key, again[0].Key, again[1].Key)
		}
	}
}
