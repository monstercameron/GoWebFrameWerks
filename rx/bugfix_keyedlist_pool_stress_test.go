//go:build !js || !wasm

package rx_test

import (
	"strconv"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type bugfixPoolStressItem struct {
	ID string
	N  int
}

// TestBugfixKeyedListReadersVsPoolChurn hammers readers against structural churn
// that recycles and reuses pooled rows. Every value observed for a key must carry
// that key's ID; run under -race it also proves the row payload is synchronised.
func TestBugfixKeyedListReadersVsPoolChurn(t *testing.T) {
	const keys = 8
	const iters = 2000
	mk := func(i int) bugfixPoolStressItem {
		return bugfixPoolStressItem{ID: "k" + strconv.Itoa(i), N: i}
	}
	all := func() []bugfixPoolStressItem {
		items := make([]bugfixPoolStressItem, keys)
		for i := range items {
			items[i] = mk(i)
		}
		return items
	}
	l := rx.NewKeyedList(all(), func(it bugfixPoolStressItem) string { return it.ID })

	var wg sync.WaitGroup
	fail := make(chan string, 16)
	report := func(msg string) {
		select {
		case fail <- msg:
		default:
		}
	}
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range iters {
				k := (i + g) % keys
				id := "k" + strconv.Itoa(k)
				if v, ok := l.PeekKey(id); ok && v.ID != id {
					report("PeekKey(" + id + ") returned " + v.ID)
				}
				if v, ok := l.GetKey(rx.Untracked(), id); ok && v.ID != id {
					report("GetKey(" + id + ") returned " + v.ID)
				}
				if v, ok := l.PeekAt(k); ok && v.ID == "" {
					report("PeekAt returned a zeroed row")
				}
				if v, ok := l.At(rx.Untracked(), k); ok && v.ID == "" {
					report("At returned a zeroed row")
				}
				for _, v := range l.PeekAll() {
					if v.ID == "" {
						report("PeekAll returned a zeroed row")
					}
				}
				_ = l.IndexOf(rx.Untracked(), id)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range iters {
			k := i % keys
			switch i % 4 {
			case 0:
				l.RemoveKey("k" + strconv.Itoa(k))
			case 1:
				l.SetAll(all())
			case 2:
				l.Clear()
			default:
				l.Append(mk(k))
			}
		}
	}()
	wg.Wait()
	select {
	case msg := <-fail:
		t.Fatal(msg)
	default:
	}
}
