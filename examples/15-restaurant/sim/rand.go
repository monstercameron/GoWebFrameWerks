// Package sim plays a restaurant service deterministically: guests arrive, are
// seated, order in rounds, the kitchen works, bills are split, paid and tipped.
// The same seed always produces the same evening. It also generates the
// ten-thousand-bill history used by the reports.
package sim

// Rand is a small deterministic generator (SplitMix64). Its state is exported
// so a running simulation survives a reload.
type Rand struct{ S uint64 }

// Next returns the next 64 random bits.
func (r *Rand) Next() uint64 {
	r.S += 0x9E3779B97F4A7C15
	z := r.S
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

// Intn returns a number in [0, n).
func (r *Rand) Intn(n int) int {
	if n <= 1 {
		return 0
	}
	return int(r.Next() % uint64(n))
}

// Range returns a number in [lo, hi].
func (r *Rand) Range(lo, hi int) int { return lo + r.Intn(hi-lo+1) }

// Chance reports true with probability pct percent.
func (r *Rand) Chance(pct int) bool { return r.Intn(100) < pct }

// Weighted picks an index with the given integer weights.
func (r *Rand) Weighted(weights ...int) int {
	sum := 0
	for _, w := range weights {
		sum += w
	}
	n := r.Intn(sum)
	for i, w := range weights {
		if n < w {
			return i
		}
		n -= w
	}
	return len(weights) - 1
}
