package a11y

import (
	"context"
	"testing"
)

func TestToastManagerKeyedItems(t *testing.T) {
	tm := NewToastManager(context.Background(), WithDefaultDuration(-1))
	list := tm.KeyedItems()
	if list.PeekLen() != 0 {
		t.Fatalf("got %v items, want 0", list.PeekLen())
	}

	id := tm.Push(ToastItem{ID: "first", Title: "First", Duration: -1})
	if id != "first" {
		t.Fatalf("got ID %q, want %q", id, "first")
	}
	items := list.PeekAll()
	if len(items) != 1 || items[0].ID != "first" || items[0].Title != "First" {
		t.Fatalf("got items %v, want first toast", items)
	}

	tm.Push(ToastItem{ID: "first", Title: "Updated", Duration: -1})
	items = list.PeekAll()
	if len(items) != 1 || items[0].Title != "Updated" {
		t.Fatalf("got items %v, want updated toast", items)
	}

	tm.Dismiss("first")
	if got := list.PeekLen(); got != 0 {
		t.Fatalf("got %v items after dismiss, want 0", got)
	}
}
