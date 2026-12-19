package rxmodel

// --- Deterministic Min-Heap ordered by (ownerDepth ASC, creationID ASC) ---

func compLess(a, b *compNode) bool {
	if a.ownerDepth != b.ownerDepth {
		return a.ownerDepth < b.ownerDepth
	}
	return a.creationID < b.creationID
}

func (m *Model) heapPush(c *compNode) {
	m.queue = append(m.queue, c)
	j := len(m.queue) - 1
	for {
		i := (j - 1) / 2
		if i == j || !compLess(m.queue[j], m.queue[i]) {
			break
		}
		m.queue[i], m.queue[j] = m.queue[j], m.queue[i]
		j = i
	}
}

func (m *Model) heapPop() *compNode {
	s := m.queue
	n := len(s) - 1
	top := s[0]
	s[0] = s[n]
	s[n] = nil
	m.queue = s[:n]
	if n > 0 {
		i := 0
		for {
			j1 := 2*i + 1
			if j1 >= n || j1 < 0 {
				break
			}
			j := j1
			if j2 := j1 + 1; j2 < n && compLess(m.queue[j2], m.queue[j1]) {
				j = j2
			}
			if !compLess(m.queue[j], m.queue[i]) {
				break
			}
			m.queue[i], m.queue[j] = m.queue[j], m.queue[i]
			i = j
		}
	}
	return top
}

// --- Observability & Formal Invariant Checker ---

func (m *Model) record(ev StepEvent) {
	m.trace = append(m.trace, ev)
}

func (m *Model) setInvariantErr(err error) {
	if m.invariantErr == nil {
		m.invariantErr = err
	}
}
