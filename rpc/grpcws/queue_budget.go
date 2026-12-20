package grpcws

import "sync"

func reserveBudgets(n int, budgets ...*QueueBudget) bool {
	reserved := 0
	for _, budget := range budgets {
		if !budget.reserve(n) {
			for i := 0; i < reserved; i++ {
				budgets[i].release(n)
			}
			return false
		}
		reserved++
	}
	return true
}

func releaseBudgets(n int, budgets ...*QueueBudget) {
	for _, budget := range budgets {
		budget.release(n)
	}
}

// QueueBudget owns an application-wide queued-byte budget shared by servers
// and proxies that receive it through WithQueueBudget. Zero limit is unlimited.
// It counts retained inbound payload bytes, excluding frame and slice overhead.
type QueueBudget struct {
	mu       sync.Mutex
	limit    int
	used     int
	peak     int
	rejected uint64
}

// NewQueueBudget creates an isolated application-owned inbound byte budget.
func NewQueueBudget(limit int) *QueueBudget {
	if limit < 0 {
		limit = 0
	}
	return &QueueBudget{limit: limit}
}

func (b *QueueBudget) reserve(n int) bool {
	if b == nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > 0 && n > b.limit-b.used {
		b.rejected++
		return false
	}
	b.used += n
	if b.used > b.peak {
		b.peak = b.used
	}
	return true
}

func (b *QueueBudget) release(n int) {
	if b == nil || n <= 0 {
		return
	}
	b.mu.Lock()
	b.used -= n
	if b.used < 0 {
		b.used = 0
	}
	b.mu.Unlock()
}

// QueuedBytes reports bytes currently reserved across all attached sockets.
func (b *QueueBudget) QueuedBytes() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// PeakQueuedBytes reports the high-water retained payload bytes for this owner.
func (b *QueueBudget) PeakQueuedBytes() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.peak
}

// Rejections reports queue admissions rejected by the shared budget.
func (b *QueueBudget) Rejections() uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rejected
}

func (b *QueueBudget) optionSocketLimit() int {
	if b == nil {
		return 0
	}
	return b.limit
}
