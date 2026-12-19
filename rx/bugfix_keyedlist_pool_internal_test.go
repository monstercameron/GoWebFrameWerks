//go:build !js || !wasm

package rx

import (
	"runtime"
	"testing"
	"time"
)

type bugfixPoolItem struct {
	ID string
	N  int
}

// TestBugfixKeyedListPeekSurvivesRowRecycle parks a reader on the row's signal
// mutex, then removes the row and reuses it for another key. The reader must
// still observe the value of the key it asked for, never a zeroed or reused row.
//
// The interleaving is forced, not hoped for: a reader that holds l.mu while it
// waits on the row mutex makes l.mu.TryLock fail, which is the signal that the
// reader is parked. Only then does the mutator start. With the fix the mutator
// blocks on l.mu until the reader finishes. With the old code the reader had
// already released l.mu, the mutator recycles the row at once, and the reader
// then observes the recycled value, which fails the test.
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
				got := make(chan result, 1)
				go func() {
					v, ok := read(l)
					got <- result{v, ok}
				}()

				// Wait until the reader holds l.mu (TryLock fails) or finished.
				// Bounded so the old code, where the reader has already released
				// l.mu, falls through to the mutation instead of hanging.
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					if !l.mu.TryLock() {
						break
					}
					l.mu.Unlock()
					runtime.Gosched()
				}

				mutated := make(chan struct{})
				go func() {
					l.RemoveKey("a")
					l.SetAll([]bugfixPoolItem{{ID: "b", N: 99}})
					close(mutated)
				}()
				// Fixed code: the mutator stays blocked on l.mu, so this never
				// fires. Old code: it completes and the row is recycled.
				select {
				case <-mutated:
				case <-time.After(50 * time.Millisecond):
				}
				row.val.mu.Unlock()

				r := <-got
				<-mutated
				if !r.ok {
					continue // the mutation won before the reader began; retry
				}
				if r.v != want {
					t.Fatalf("%s observed %+v, want %+v", name, r.v, want)
				}
				return
			}
			t.Fatalf("%s: the reader never reached the list in 50 attempts", name)
		})
	}
}
