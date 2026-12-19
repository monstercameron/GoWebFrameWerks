// Package column provides a zero-dependency, zero-reflection, pointer-free
// columnar (Struct-of-Arrays) reactive table backed by flat contiguous slices
// and string dictionary interning for compact, GC-friendly datasets.
package column

import (
	"math"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// StringPool deduplicates repeated string values into compact uint32 IDs.
// ID 0 is always reserved for the empty string "".
type StringPool struct {
	values []string
	index  map[string]uint32
}

// NewStringPool creates an initialized StringPool with ID 0 mapped to "".
func NewStringPool() *StringPool {
	return &StringPool{
		values: []string{""},
		index:  make(map[string]uint32),
	}
}

func (p *StringPool) ensureInit() {
	if len(p.values) == 0 {
		p.values = []string{""}
	}
	if p.index == nil {
		p.index = make(map[string]uint32)
	}
}

// Intern returns the canonical uint32 ID for s, inserting s into the pool if
// it has not been seen before. The empty string always maps to ID 0.
func (p *StringPool) Intern(s string) uint32 {
	if p == nil || s == "" {
		return 0
	}
	p.ensureInit()
	if id, ok := p.index[s]; ok {
		return id
	}
	if uint64(len(p.values)) > math.MaxUint32 {
		panic(errcode.New(errcode.ColumnCapacity, "column: StringPool exceeded uint32 capacity", nil))
	}
	cloned := strings.Clone(s)
	id := uint32(len(p.values))
	p.values = append(p.values, cloned)
	p.index[cloned] = id
	return id
}

// String resolves an interned ID back to its string value.
// Returns "" for ID 0, out-of-range IDs, or a nil receiver.
func (p *StringPool) String(id uint32) string {
	if p == nil || id == 0 || int(id) >= len(p.values) {
		return ""
	}
	return p.values[id]
}

// Lookup returns the ID for s if already present in the pool.
// Lookup("") always returns (0, true) on a non-nil pool.
func (p *StringPool) Lookup(s string) (uint32, bool) {
	if p == nil {
		return 0, false
	}
	if s == "" {
		return 0, true
	}
	if p.index == nil {
		return 0, false
	}
	id, ok := p.index[s]
	return id, ok
}

// Len returns the number of interned entries in the pool, including the
// reserved empty string at ID 0. Returns 0 for a nil receiver.
func (p *StringPool) Len() int {
	if p == nil {
		return 0
	}
	if len(p.values) == 0 {
		return 1
	}
	return len(p.values)
}

// Clear removes all non-empty interned strings, preserving ID 0 for "".
func (p *StringPool) Clear() {
	if p == nil {
		return
	}
	if len(p.values) > 1 {
		clear(p.values[1:])
		p.values = p.values[:1]
	} else {
		p.values = []string{""}
	}
	if p.index != nil {
		clear(p.index)
	}
}
