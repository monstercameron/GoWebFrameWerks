//go:build !js || !wasm

package rx

import (
	"runtime"
	"testing"
)

type bugfixPoolItem struct {
	ID string
	N  int
}

// TestBugfixKeyedListPeekSurvivesRowRecycle parks a reader on the row's signal
// mutex, then removes the row and reuses it for another key. The reader must
// still observe the value of the key it asked for, never a zeroed or reused row.
func TestBugfixKeyedListPeekSurvivesRowRecycle(t *testing.T) {
	reads := map[string]func(l *KeyedList[string, bugfixPoolItem]) (bugfixPoolItem, bool){
		"PeekKey": func(l *KeyedList[string, bugfixPoolItem]) (bugfixPoolItem, bool) { return l.PeekKey("a") },
		"PeekAt":  func(l *KeyedList[string, bugfixPoolItem]) (bugfixPoolItem, bool) { return l.PeekAt(0) },
		"GetKey": func(l *KeyedList[string, bugfixPoolItem]) (bugfixPoolItem, bool) {
			return l.GetKey(Untracked(), "a")
		},
		"At": func(l *KeyedList[string, bugfixPoolItem]) (bugfixPoolItem, bool) {
			return l.At(Untracked(), 0)
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			want := bugfixPoolItem{ID: "a", N: 7}
			for attempt := 0; attempt < 50; attempt++ {
				l := NewKeyedList([]bugfixPoolItem{want}, func(it bugfixPoolItem) string { return it.ID })
				row := l.rows[0]

				row.val.mu.Lock() // park readers inside the row's signal lock
				type result struct {
					v  bugfixPoolItem
					ok bool
				}
				started := make(chan struct{})
				got := make(chan result, 1)
				go func() {
					close(started)
					v, ok := read(l)
					got <- result{v, ok}
				}()
				<-started
				for range 2000 {
					runtime.Gosched()
				}
				mutated := make(chan struct{})
				go func() {
					l.RemoveKey("a")
					l.SetAll([]bugfixPoolItem{{ID: "b", N: 99}})
					close(mutated)
				}()
				for range 2000 {
					runtime.Gosched()
				}
				row.val.mu.Unlock()

				r := <-got
				<-mutated
				if !r.ok {
					continue // the mutation won the race before the read began; retry
				}
				if r.v != want {
					t.Fatalf("%s observed %+v, want %+v", name, r.v, want)
				}
				return
			}
			t.Skip("reader never ran before the mutation; scheduling made the case inconclusive")
		})
	}
}
