//go:build !js || !wasm

package rx_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func FuzzKeyedListReconcileSequence(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{})
	f.Add([]byte{255, 0, 128, 64, 1, 1, 2, 3})
	f.Add([]byte{10, 2, 11, 2, 12, 2, 13, 0, 14, 1})

	keyPool := []string{
		"",
		"a",
		"b",
		"c",
		"d",
		"javascript:alert(1)",
		"onclick=1",
		"</script>",
		"</style>",
		"\u2028\u2029",
		"\xff\xfe",
		"\xc0\xaf",
		"nul\x00x",
		strings.Repeat("z", 1024),
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		list := rx.NewKeyedList(nil, rxListRowKey)
		model := make([]rxListRow, 0)
		assertModel := func(step int) {
			t.Helper()
			wantKeys := make([]string, len(model))
			for i, r := range model {
				wantKeys[i] = r.Key
			}
			assertKeyedListInvariants(t, list, rxListRowKey, wantKeys)
			for i, r := range model {
				got, ok := list.PeekAt(i)
				if !ok || got != r {
					t.Fatalf("step %d: PeekAt(%d) got (%+v, %v), want %+v", step, i, got, ok, r)
				}
			}
		}

		// Verify executing op either succeeds matching model or panics strictly with FW-RX-DUP-KEY leaving state unchanged.
		tryDup := func(fn func()) (dup bool) {
			defer func() {
				r := recover()
				if r == nil {
					return
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("unexpected non-error panic: %T (%v)", r, r)
				}
				code, ok := errcode.CodeOf(err)
				if !ok || code != errcode.RXDupKey {
					t.Fatalf("got panic code %q (ok=%v), want %q (err=%v)", code, ok, errcode.RXDupKey, err)
				}
				dup = true
			}()
			fn()
			return false
		}

		indexInModel := func(k string) int {
			for i, r := range model {
				if r.Key == k {
					return i
				}
			}
			return -1
		}

		for i := 0; i+1 < len(data); i += 2 {
			op := data[i] % 8
			arg := data[i+1]
			key := keyPool[int(arg)%len(keyPool)]
			val := int(arg)

			switch op {
			case 0: // Append
				item := rxListRow{Key: key, Val: val}
				exists := indexInModel(key) >= 0
				dup := tryDup(func() { list.Append(item) })
				if !isProductionBuild && exists != dup {
					t.Fatalf("step %d Append(%q): exists=%v dup=%v", i, key, exists, dup)
				}
				if !exists {
					model = append(model, item)
				}
			case 1: // Prepend
				item := rxListRow{Key: key, Val: val}
				exists := indexInModel(key) >= 0
				dup := tryDup(func() { list.Prepend(item) })
				if !isProductionBuild && exists != dup {
					t.Fatalf("step %d Prepend(%q): exists=%v dup=%v", i, key, exists, dup)
				}
				if !exists {
					model = append([]rxListRow{item}, model...)
				}
			case 2: // InsertAt
				idx := int(int8(arg))
				item := rxListRow{Key: key, Val: val}
				exists := indexInModel(key) >= 0
				dup := tryDup(func() { list.InsertAt(idx, item) })
				if !isProductionBuild && exists != dup {
					t.Fatalf("step %d InsertAt(%d, %q): exists=%v dup=%v", i, idx, key, exists, dup)
				}
				if !exists {
					if idx < 0 {
						idx = 0
					}
					if idx > len(model) {
						idx = len(model)
					}
					model = slices.Insert(model, idx, item)
				}
			case 3: // RemoveKey
				idx := indexInModel(key)
				got, ok := list.RemoveKey(key)
				if ok != (idx >= 0) {
					t.Fatalf("step %d RemoveKey(%q) ok got %v, want %v", i, key, ok, idx >= 0)
				}
				if ok {
					if got != model[idx] {
						t.Fatalf("step %d RemoveKey(%q) got %+v, want %+v", i, key, got, model[idx])
					}
					model = slices.Delete(model, idx, idx+1)
				}
			case 4: // MoveKey
				idx := indexInModel(key)
				to := int(int8(arg))
				ok := list.MoveKey(key, to)
				if ok != (idx >= 0) {
					t.Fatalf("step %d MoveKey(%q, %d) ok got %v, want %v", i, key, to, ok, idx >= 0)
				}
				if ok {
					if to < 0 {
						to = 0
					}
					if to >= len(model) {
						to = len(model) - 1
					}
					item := model[idx]
					model = slices.Delete(model, idx, idx+1)
					model = slices.Insert(model, to, item)
				}
			case 5: // UpdateKey
				idx := indexInModel(key)
				ok := list.UpdateKey(key, func(r *rxListRow) { r.Val = val })
				if ok != (idx >= 0) {
					t.Fatalf("step %d UpdateKey(%q) ok got %v, want %v", i, key, ok, idx >= 0)
				}
				if ok {
					model[idx].Val = val
				}
			case 6: // Reconcile permutation / subset
				n := int(arg) % (len(keyPool) + 1)
				fresh := make([]rxListRow, 0, n)
				seen := make(map[string]bool, n)
				for j := range n {
					k := keyPool[(int(arg)+j*3)%len(keyPool)]
					if seen[k] {
						continue
					}
					seen[k] = true
					fresh = append(fresh, rxListRow{Key: k, Val: int(data[i]) + j})
				}
				rx.Reconcile(ctx, list, fresh)
				model = fresh
			case 7: // Clear
				list.Clear()
				model = model[:0]
			}
			assertModel(i)
		}
	})
}
