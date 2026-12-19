package pos

// Digest returns a 64-bit FNV-1a fingerprint of the observable service state.
// Two worlds that played the same service have the same digest.
func (w *World) Digest() uint64 {
	h := uint64(14695981039346656037)
	mix := func(v int64) {
		for i := 0; i < 8; i++ {
			h ^= uint64(byte(v >> (8 * i)))
			h *= 1099511628211
		}
	}
	mix(w.Now)
	mix(int64(len(w.Closed)))
	for _, r := range w.Closed {
		mix(int64(r.ID))
		mix(int64(r.Total))
		mix(int64(r.Tip))
		mix(int64(r.Cash))
		mix(int64(r.Card))
		mix(int64(r.Items))
	}
	for _, t := range w.Tables {
		mix(int64(t.Status))
		mix(int64(t.Covers))
		mix(int64(t.Order))
	}
	mix(int64(w.Next.Order))
	mix(int64(w.Next.Ticket))
	mix(int64(w.Next.Payment))
	mix(int64(len(w.Wait)))
	return h
}
