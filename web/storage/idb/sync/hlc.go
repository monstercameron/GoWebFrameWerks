package sync

import (
	"strconv"
	"strings"
	gosync "sync"
	"time"
)

// HLC is a Hybrid Logical Clock timestamp combining physical wall time
// (milliseconds since Unix epoch), a monotonic logical counter for events
// within the same millisecond or during backward clock jumps, and a stable
// NodeID tie-breaker to form a strict total order across distributed devices.
type HLC struct {
	WallMs  int64
	Logical uint32
	NodeID  string
}

// Compare imposes a total order on HLC values: WallMs first, then Logical,
// then NodeID. It returns -1 if a < b, 0 if a == b, and +1 if a > b.
func (a HLC) Compare(b HLC) int {
	if a.WallMs < b.WallMs {
		return -1
	}
	if a.WallMs > b.WallMs {
		return 1
	}
	if a.Logical < b.Logical {
		return -1
	}
	if a.Logical > b.Logical {
		return 1
	}
	if a.NodeID < b.NodeID {
		return -1
	}
	if a.NodeID > b.NodeID {
		return 1
	}
	return 0
}

// After reports whether a strictly orders after b.
func (a HLC) After(b HLC) bool {
	return a.Compare(b) > 0
}

// Before reports whether a strictly orders before b.
func (a HLC) Before(b HLC) bool {
	return a.Compare(b) < 0
}

// IsZero reports whether a is the zero HLC value.
func (a HLC) IsZero() bool {
	return a.WallMs == 0 && a.Logical == 0 && a.NodeID == ""
}

// String encodes a into the canonical "<WallMs>:<Logical>:<NodeID>" text form
// without using fmt or regexp. NodeID may contain arbitrary characters,
// including colons and hyphens.
func (a HLC) String() string {
	var b strings.Builder
	b.Grow(24 + len(a.NodeID))
	b.WriteString(strconv.FormatInt(a.WallMs, 10))
	b.WriteByte(':')
	b.WriteString(strconv.FormatUint(uint64(a.Logical), 10))
	b.WriteByte(':')
	b.WriteString(a.NodeID)
	return b.String()
}

// ParseHLC parses an HLC previously encoded by HLC.String.
func ParseHLC(s string) (HLC, bool) {
	sep1 := strings.IndexByte(s, ':')
	if sep1 <= 0 {
		return HLC{}, false
	}
	rest := s[sep1+1:]
	sep2 := strings.IndexByte(rest, ':')
	if sep2 <= 0 {
		return HLC{}, false
	}

	wallMs, err := strconv.ParseInt(s[:sep1], 10, 64)
	if err != nil {
		return HLC{}, false
	}
	logical, err := strconv.ParseUint(rest[:sep2], 10, 32)
	if err != nil {
		return HLC{}, false
	}
	return HLC{
		WallMs:  wallMs,
		Logical: uint32(logical),
		NodeID:  rest[sep2+1:],
	}, true
}

// Clock generates strictly monotonic Hybrid Logical Clock timestamps for a
// local node and merges remote HLC timestamps to preserve causal ordering
// across skewed device clocks.
type Clock struct {
	mu     gosync.Mutex
	nodeID string
	nowFn  func() int64
	last   HLC
}

// NewClock creates a Clock using the system wall clock in Unix milliseconds.
func NewClock(nodeID string) *Clock {
	return NewClockWithNow(nodeID, nil)
}

// NewClockWithNow creates a Clock using a custom millisecond clock function
// for deterministic testing. When now is nil, time.Now().UnixMilli is used.
func NewClockWithNow(nodeID string, now func() int64) *Clock {
	if now == nil {
		now = func() int64 { return time.Now().UnixMilli() }
	}
	return &Clock{
		nodeID: nodeID,
		nowFn:  now,
		last:   HLC{NodeID: nodeID},
	}
}

// NodeID returns the node identifier stamped onto generated timestamps.
func (c *Clock) NodeID() string {
	if c == nil {
		return ""
	}
	return c.nodeID
}

// Last returns the most recently generated or merged HLC value.
func (c *Clock) Last() HLC {
	if c == nil {
		return HLC{}
	}
	c.mu.Lock()
	last := c.last
	c.mu.Unlock()
	return last
}

// Now advances the clock and returns a new HLC strictly greater than any
// previous HLC emitted or received by this Clock.
func (c *Clock) Now() HLC {
	if c == nil {
		return HLC{WallMs: time.Now().UnixMilli()}
	}
	phys := c.nowFn()
	c.mu.Lock()
	if phys > c.last.WallMs {
		c.last.WallMs = phys
		c.last.Logical = 0
	} else {
		c.last.Logical++
		if c.last.Logical == 0 {
			c.last.WallMs++
		}
	}
	c.last.NodeID = c.nodeID
	out := c.last
	c.mu.Unlock()
	return out
}

// Receive merges a remote HLC into the local clock and returns a new local HLC
// that strictly orders after both the previous local clock and remote,
// preserving causal order even when device clocks are skewed.
func (c *Clock) Receive(remote HLC) HLC {
	if c == nil {
		return remote
	}
	phys := c.nowFn()
	c.mu.Lock()
	prevWall := c.last.WallMs
	prevLog := c.last.Logical

	nextWall := phys
	if prevWall > nextWall {
		nextWall = prevWall
	}
	if remote.WallMs > nextWall {
		nextWall = remote.WallMs
	}

	var nextLog uint32
	switch {
	case nextWall == prevWall && nextWall == remote.WallMs:
		if prevLog >= remote.Logical {
			nextLog = prevLog + 1
		} else {
			nextLog = remote.Logical + 1
		}
		if nextLog == 0 {
			nextWall++
		}
	case nextWall == prevWall:
		nextLog = prevLog + 1
		if nextLog == 0 {
			nextWall++
		}
	case nextWall == remote.WallMs:
		nextLog = remote.Logical + 1
		if nextLog == 0 {
			nextWall++
		}
	default:
		nextLog = 0
	}

	c.last = HLC{
		WallMs:  nextWall,
		Logical: nextLog,
		NodeID:  c.nodeID,
	}
	out := c.last
	c.mu.Unlock()
	return out
}

// LastWriteWinsHLC returns a ConflictResolver that selects whichever record
// carries the greater HLC timestamp according to HLC.Compare, breaking exact
// ties in favor of remote.
func LastWriteWinsHLC[T any](clockOf func(T) HLC) ConflictResolver[T] {
	return func(local, remote T) T {
		if clockOf == nil {
			return remote
		}
		if clockOf(local).Compare(clockOf(remote)) > 0 {
			return local
		}
		return remote
	}
}

// FieldMergeRule describes how a single field of type T is merged when two
// concurrent versions of the same record conflict.
type FieldMergeRule[T any] struct {
	updatedAt func(T) HLC
	apply     func(merged *T, local, remote T, preferLocal bool)
}

// MergeField creates a FieldMergeRule for a comparable field of T. When local
// and remote differ on this field, the version with the newer field HLC wins;
// if both sides have identical field HLCs (or updatedAt is nil), FieldMerge
// falls back to the overall record order.
func MergeField[T any, F comparable](get func(T) F, set func(*T, F), updatedAt func(T) HLC) FieldMergeRule[T] {
	return FieldMergeRule[T]{
		updatedAt: updatedAt,
		apply: func(merged *T, local, remote T, preferLocal bool) {
			if get == nil || set == nil {
				return
			}
			lv := get(local)
			rv := get(remote)
			if lv == rv {
				set(merged, lv)
				return
			}
			if updatedAt != nil {
				cmp := updatedAt(local).Compare(updatedAt(remote))
				if cmp > 0 {
					set(merged, lv)
					return
				}
				if cmp < 0 {
					set(merged, rv)
					return
				}
			}
			if preferLocal {
				set(merged, lv)
			} else {
				set(merged, rv)
			}
		},
	}
}

// MergeFieldWithClock creates a FieldMergeRule that merges both a field value
// and its associated per-field HLC timestamp onto the winning merged record.
func MergeFieldWithClock[T any, F comparable](
	get func(T) F,
	set func(*T, F),
	getClock func(T) HLC,
	setClock func(*T, HLC),
) FieldMergeRule[T] {
	return FieldMergeRule[T]{
		updatedAt: getClock,
		apply: func(merged *T, local, remote T, preferLocal bool) {
			if get == nil || set == nil {
				return
			}
			var lc, rc HLC
			if getClock != nil {
				lc = getClock(local)
				rc = getClock(remote)
			}
			cmp := lc.Compare(rc)
			pickLocal := cmp > 0 || (cmp == 0 && preferLocal)
			if pickLocal {
				set(merged, get(local))
				if setClock != nil {
					setClock(merged, lc)
				}
				return
			}
			set(merged, get(remote))
			if setClock != nil {
				setClock(merged, rc)
			}
		},
	}
}

// FieldMerge returns a ConflictResolver that merges two concurrent edits to
// the same record field-by-field using the supplied rules. For each declared
// field, whichever side carries the newer field HLC wins; ties fall back to
// overall record order (the side with the highest field HLC, breaking exact
// ties in favor of remote). Distinct field edits from offline devices merge
// deterministically and commutatively without losing either edit.
func FieldMerge[T any](rules ...FieldMergeRule[T]) ConflictResolver[T] {
	copied := make([]FieldMergeRule[T], len(rules))
	copy(copied, rules)
	return func(local, remote T) T {
		if len(copied) == 0 {
			return remote
		}

		var maxLocal, maxRemote HLC
		hasClock := false
		for _, r := range copied {
			if r.updatedAt == nil {
				continue
			}
			lc := r.updatedAt(local)
			rc := r.updatedAt(remote)
			if !hasClock {
				maxLocal = lc
				maxRemote = rc
				hasClock = true
				continue
			}
			if lc.After(maxLocal) {
				maxLocal = lc
			}
			if rc.After(maxRemote) {
				maxRemote = rc
			}
		}

		preferLocal := hasClock && maxLocal.Compare(maxRemote) > 0
		merged := remote
		if preferLocal {
			merged = local
		}

		for _, r := range copied {
			if r.apply != nil {
				r.apply(&merged, local, remote, preferLocal)
			}
		}
		return merged
	}
}
