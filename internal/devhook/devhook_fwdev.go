//go:build fwdev

package devhook

import (
	"sync"
	"sync/atomic"
	"time"
)

// Enabled reports that devhook instrumentation is compiled in under the fwdev tag.
const Enabled = true

const (
	causalRingSize        = 16
	perfRingSize          = 128
	maxScaleListCopyKeys  = 128
	maxScaleRecomputeKeys = 256
	maxTrackedOwners      = 4096
	maxOwnerCleanupLabels = 32
	leakCleanupThreshold  = 16
	siblingLeakMinCount   = 4
	siblingLeakMultiplier = 3.0
	siblingLeakMinDelta   = 4
)

var (
	bootTime = time.Now()

	mu                 sync.RWMutex
	signals            = make(map[string]SignalEntry)
	ring               [causalRingSize]CausalEvent
	ringHead           int
	ringLen            int
	eventDispatchDepth atomic.Int32

	perfRing        [perfRingSize]PerfSpan
	perfHead        int
	perfLen         int
	nowMsHook       func() float64
	perfHook        func(PerfSpan)
	domFlashHook    func(el any, label string)
	ownerRegHook    func(el any, meta OwnerMeta)
	ownerUnregHook  func(el any)
	ownerLookupHook func(el any) (OwnerMeta, bool)
	ownerDOM        = make(map[any]OwnerMeta)

	scaleMu         sync.Mutex
	scaleListCopies = make(map[string]*ListCopyStat)
	scaleRecomputes = make(map[string]*RecomputeStat)

	ownerLifeMu sync.Mutex
	ownerLives  = make(map[uint64]*ownerLifetimeEntry)
)
