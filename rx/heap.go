package rx

// compHeap is a min-heap of *compNode ordered by (ownerDepth ASC, creationID ASC)
// with an O(1) FIFO fast path when pushed in monotonic order.
type compHeap struct {
	items  []*compNode
	head   int
	sorted bool
}

func compLess(a, b *compNode) bool {
	if a.ownerDepth != b.ownerDepth {
		return a.ownerDepth < b.ownerDepth
	}
	return a.creationID < b.creationID
}

func (h *compHeap) len() int { return len(h.items) - h.head }

func (h *compHeap) peek() *compNode { return h.items[h.head] }

func (h *compHeap) push(c *compNode) {
	if h.head == len(h.items) {
		h.items = append(h.items[:0], c)
		h.head = 0
		h.sorted = true
		return
	}
	if h.sorted {
		if !compLess(c, h.items[len(h.items)-1]) {
			h.items = append(h.items, c)
			return
		}
		if h.head > 0 {
			n := copy(h.items, h.items[h.head:])
			for i := n; i < len(h.items); i++ {
				h.items[i] = nil
			}
			h.items = h.items[:n]
			h.head = 0
		}
		// Existing items are already sorted ascending, which is a valid min-heap.
		h.sorted = false
	}
	h.items = append(h.items, c)
	h.up(len(h.items) - 1)
}

func (h *compHeap) pop() *compNode {
	if h.sorted {
		top := h.items[h.head]
		h.items[h.head] = nil
		h.head++
		if h.head == len(h.items) {
			h.items = h.items[:0]
			h.head = 0
		}
		return top
	}
	s := h.items
	n := len(s) - 1
	top := s[0]
	s[0] = s[n]
	s[n] = nil
	h.items = s[:n]
	if n > 0 {
		h.down(0, n)
	} else {
		h.sorted = true
	}
	return top
}

func (h *compHeap) up(j int) {
	s := h.items
	for {
		i := (j - 1) / 2
		if i == j || !compLess(s[j], s[i]) {
			break
		}
		s[i], s[j] = s[j], s[i]
		j = i
	}
}

func (h *compHeap) down(i0, n int) {
	s := h.items
	i := i0
	for {
		j1 := 2*i + 1
		if j1 >= n || j1 < 0 {
			break
		}
		j := j1
		if j2 := j1 + 1; j2 < n && compLess(s[j2], s[j1]) {
			j = j2
		}
		if !compLess(s[j], s[i]) {
			break
		}
		s[i], s[j] = s[j], s[i]
		i = j
	}
}
