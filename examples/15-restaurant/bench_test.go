//go:build !js || !wasm

package restaurant

import (
	"strconv"
	"testing"
	"time"
)

// BenchmarkTick measures one tick of the service loop as the browser runs it
// at x50 in a rush: simulate the restaurant, sync the reactive lists and save.
// The save runs every tick, which is more often than the app's 400 ms throttle
// allows, so it is the worst case for the saver. Each floor is played for four
// restaurant hours first, so the archive of closed bills is not empty. The
// custom metrics split the time and report what each tick wrote.
func BenchmarkTick(b *testing.B) {
	for _, n := range []int{26, 260, 2600} {
		b.Run("tables="+strconv.Itoa(n), func(b *testing.B) {
			st, hub := newTabs(b)
			s := testStore(b, st, hub)
			scaleFloor(s, n, 1)
			s.Sim.Rush = true
			s.persist.all, s.persist.meta = true, true
			for range 4 * 3600 / 50 {
				step(s, 50)
			}
			s.saveNow()
			var simT, syncT, saveT time.Duration
			var rows, ticks int
			bytesOf := func() int64 {
				var total int64
				for _, v := range snapshotKeys(st, n) {
					total += int64(len(v))
				}
				return total
			}
			size := bytesOf()
			wroteBefore := s.persist.wrote
			b.ReportAllocs()
			for b.Loop() {
				t0 := time.Now()
				s.Sim.Step(s.W, 50)
				t1 := time.Now()
				rows += s.sync()
				t2 := time.Now()
				s.persist.meta = true
				s.saveNow()
				t3 := time.Now()
				simT += t1.Sub(t0)
				syncT += t2.Sub(t1)
				saveT += t3.Sub(t2)
				ticks++
			}
			b.StopTimer()
			bytes := bytesOf()
			wrote := s.persist.wrote - wroteBefore
			b.ReportMetric(float64(simT.Microseconds())/float64(ticks), "sim_us/tick")
			b.ReportMetric(float64(syncT.Microseconds())/float64(ticks), "sync_us/tick")
			b.ReportMetric(float64(saveT.Microseconds())/float64(ticks), "save_us/tick")
			b.ReportMetric(float64(rows)/float64(ticks), "rows/tick")
			b.ReportMetric(float64(wrote)/float64(ticks), "wrote_B/tick")
			b.ReportMetric(float64(bytes), "stored_B")
			b.ReportMetric(float64(bytes-size)/float64(ticks), "growth_B/tick")
			b.ReportMetric(float64(len(s.W.Closed)), "closed")
		})
	}
}
