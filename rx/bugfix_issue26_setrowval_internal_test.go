package rx

import "testing"

// TestBugfixIssue26SetRowValIfGenRejectsRemovedRow guards RX2-04: a write that was
// looked up under l.mu must not land in a row removed after l.mu was released, since
// the removal may already have pooled the row for another key.
func TestBugfixIssue26SetRowValIfGenRejectsRemovedRow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		remove  bool
		wantOK  bool
		wantVal int
	}{
		{name: "live row accepts write", remove: false, wantOK: true, wantVal: 42},
		{name: "removed row rejects write", remove: true, wantOK: false, wantVal: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := NewKeyedList([]int{1, 2}, func(v int) int { return v })
			l.mu.RLock()
			r := l.rows[0]
			gen := r.generation.Load()
			l.mu.RUnlock()
			if tc.remove {
				l.RemoveKey(1)
			}
			if got := l.setRowValIfGen(r, gen, 42); got != tc.wantOK {
				t.Fatalf("setRowValIfGen returned %v, want %v", got, tc.wantOK)
			}
			if got := r.val.Peek(); got != tc.wantVal {
				t.Fatalf("row value got %d, want %d", got, tc.wantVal)
			}
		})
	}
}
