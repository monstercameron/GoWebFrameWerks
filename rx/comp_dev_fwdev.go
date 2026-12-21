//go:build fwdev

package rx

import "sync"

// compDevMeta is the per-computation bookkeeping fwdev builds keep for the
// component inspector: the dev key, a run count and the latest run's timing.
type compDevMeta struct {
	devKey         string
	lastRunMs      float64
	lastDurationMs float64
	runs           uint32
}

func compDevKey(c *compNode) string { return c.devMeta.devKey }
func resetCompDev(c *compNode)      { c.devMeta = compDevMeta{} }

// recordCompRun notes one execution of c that started at startMs and took durMs.
func recordCompRun(c *compNode, startMs, durMs float64) {
	c.devMeta.runs++
	c.devMeta.lastRunMs = startMs
	c.devMeta.lastDurationMs = durMs
}

// memoPeeks lets the component inspector read a derived value without its type.
// It is keyed by memo core rather than held in a memoCore field, so production
// builds keep memoCore exactly as it was. Entries leave when the memo is released.
var memoPeeks sync.Map // *memoCore -> func() any

func setMemoDevPeek(m *memoCore, peek func() any) { memoPeeks.Store(m, peek) }

func memoDevPeek(m *memoCore) func() any {
	if v, ok := memoPeeks.Load(m); ok {
		return v.(func() any)
	}
	return nil
}

func forgetMemoDev(m *memoCore) {
	if m != nil {
		memoPeeks.Delete(m)
	}
}
