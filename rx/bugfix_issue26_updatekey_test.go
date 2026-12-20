package rx_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type issue26Row struct {
	ID string
	N  int
}

// TestBugfixIssue26UpdateKeyRejectsRowRemovedDuringFn guards RX2-04: UpdateKey must not
// write into a row that was removed (and recycled into the row pool) while its update
// callback ran outside the list lock. The callback removes its own key, so the update
// must report false and leave the list and the recycled row untouched.
func TestBugfixIssue26UpdateKeyRejectsRowRemovedDuringFn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		initial []issue26Row
		key     string
	}{
		{name: "first row", initial: []issue26Row{{"a", 1}, {"b", 2}}, key: "a"},
		{name: "last row", initial: []issue26Row{{"a", 1}, {"b", 2}}, key: "b"},
		{name: "only row", initial: []issue26Row{{"a", 1}}, key: "a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := rx.NewKeyedList(tc.initial, func(r issue26Row) string { return r.ID })
			ok := l.UpdateKey(tc.key, func(v *issue26Row) {
				l.RemoveKey(tc.key)
				v.N = 99
			})
			if ok {
				t.Fatalf("UpdateKey(%q) returned true for a row removed during fn, want false", tc.key)
			}
			if got := l.Len(rx.Untracked()); got != len(tc.initial)-1 {
				t.Fatalf("Len got %d, want %d", got, len(tc.initial)-1)
			}
			if _, found := l.Peek(tc.key); found {
				t.Fatalf("Peek(%q) found the removed key", tc.key)
			}
			l.Append(issue26Row{"z", 7})
			if got, _ := l.Peek("z"); got != (issue26Row{"z", 7}) {
				t.Fatalf("Peek(z) after reuse got %+v, want {z 7}", got)
			}
		})
	}
}
