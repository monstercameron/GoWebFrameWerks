//go:build !js || !wasm

package testkit

import (
	"runtime"
	"time"
)

// goroutineStacks returns the stack dump of every goroutine, growing the
// buffer until the whole dump fits.
func goroutineStacks() []byte {
	buf := make([]byte, 64<<10)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return buf[:n]
		}
		buf = make([]byte, 2*len(buf))
	}
}

// goroutineIDs returns the IDs found in the "goroutine N [state]:" headers of
// a runtime.Stack dump.
func goroutineIDs(dump []byte) []uint64 {
	const prefix = "goroutine "
	var ids []uint64
	for len(dump) > 0 {
		line := dump
		for i, c := range dump {
			if c == '\n' {
				line, dump = dump[:i], dump[i+1:]
				break
			}
			if i == len(dump)-1 {
				dump = nil
			}
		}
		if len(line) <= len(prefix) || string(line[:len(prefix)]) != prefix {
			continue
		}
		var id uint64
		digits := 0
		for _, c := range line[len(prefix):] {
			if c < '0' || c > '9' {
				break
			}
			id = id*10 + uint64(c-'0')
			digits++
		}
		if digits > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// snapshotGoroutineIDs records the IDs of all live goroutines.
func snapshotGoroutineIDs() map[uint64]struct{} {
	ids := goroutineIDs(goroutineStacks())
	set := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

// awaitNewGoroutinesExit polls until every goroutine that is not in baseline
// has exited or timeout elapses. Comparing IDs instead of counts means a
// goroutine from before the baseline that exits meanwhile cannot hide a new
// goroutine that is blocked forever. It yields with runtime.Gosched between
// checks and never sleeps. It returns the number of new goroutines still alive
// and, when that is positive, a trimmed dump of all goroutine stacks.
func awaitNewGoroutinesExit(baseline map[uint64]struct{}, timeout time.Duration) (int, string) {
	deadline := time.Now().Add(timeout)
	for {
		dump := goroutineStacks()
		extra := 0
		for _, id := range goroutineIDs(dump) {
			if _, ok := baseline[id]; !ok {
				extra++
			}
		}
		if extra == 0 {
			return 0, ""
		}
		if !time.Now().Before(deadline) {
			if len(dump) > maxLeakStackBytes {
				dump = dump[:maxLeakStackBytes]
			}
			return extra, string(dump)
		}
		runtime.Gosched()
	}
}
