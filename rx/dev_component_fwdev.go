//go:build fwdev

package rx

import (
	"context"
	"strconv"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

func init() { rxinternal.SetComponentRecorder(recordComponent) }

// recordComponent registers the Owner in ctx as a component and returns its ID.
// The Reads and Effects of meta are filled in here, because only rx can walk an
// Owner's computations.
func recordComponent(ctx context.Context, meta devhook.ComponentMeta) uint64 {
	o, ok := OwnerFromContext(ctx)
	if !ok {
		return 0
	}
	id := ownerDevID(o)
	meta.Reads = func() []devhook.ComponentRead { return ownerReads(o) }
	meta.Effects = func() []devhook.ComponentEffect { return ownerEffects(o) }
	devhook.RecordComponent(id, nearestComponentAncestor(o), meta)
	return id
}

// devNameAt implements DevName: skip frames above devNameAt locate the caller.
func devNameAt(ctx context.Context, name string, skip int) {
	o, ok := OwnerFromContext(ctx)
	if !ok {
		return
	}
	file, line := devhook.CallerLocation(skip + 1)
	id := ownerDevID(o)
	if devhook.RenameComponent(id, name, file, line) {
		return
	}
	recordComponent(ctx, devhook.ComponentMeta{Name: name, Kind: "named", File: file, Line: line})
}

// nearestComponentAncestor returns the ID of the closest ancestor Owner of o
// that is a registered component, or 0.
func nearestComponentAncestor(o *Owner) uint64 {
	for p := o.parent; p != nil; p = p.parent {
		if id := ownerDevID(p); devhook.HasComponent(id) {
			return id
		}
	}
	return 0
}

// devSource is implemented by the sources the inspector can describe.
type devSource interface {
	devRead() devhook.ComponentRead
}

func hexRef(kind string, p unsafe.Pointer) string {
	return kind + "@0x" + strconv.FormatUint(uint64(uintptr(p)), 16)
}

func (s *Signal[T]) devRead() devhook.ComponentRead {
	r := devhook.ComponentRead{
		Key:      s.devKey,
		Ref:      hexRef("signal", unsafe.Pointer(s)),
		Kind:     "signal",
		Value:    s.Peek(),
		HasValue: true,
	}
	return r
}

func (m *memoCore) devRead() devhook.ComponentRead {
	r := devhook.ComponentRead{Ref: hexRef("derived", unsafe.Pointer(m)), Kind: "derived"}
	if peek := memoDevPeek(m); peek != nil {
		r.Value = peek()
		r.HasValue = true
	}
	return r
}

// ownerReads lists the sources the computations owned directly by o depend on,
// each once. Values are read after o's lock is released and without tracking.
func ownerReads(o *Owner) []devhook.ComponentRead {
	var srcs []source
	seen := make(map[source]struct{})
	o.lock()
	for c := o.compsHead; c != nil; c = c.nextOwnerComp {
		for e := c.depsHead; e != nil; e = e.nextDep {
			if e.src == nil {
				continue
			}
			if _, dup := seen[e.src]; dup {
				continue
			}
			seen[e.src] = struct{}{}
			srcs = append(srcs, e.src)
		}
	}
	o.unlock()
	out := make([]devhook.ComponentRead, 0, len(srcs))
	for _, s := range srcs {
		if d, ok := s.(devSource); ok {
			out = append(out, d.devRead())
			continue
		}
		out = append(out, devhook.ComponentRead{Ref: "source", Kind: "source"})
	}
	return out
}

// ownerEffects lists the computations owned directly by o with their run counts.
func ownerEffects(o *Owner) []devhook.ComponentEffect {
	var out []devhook.ComponentEffect
	o.lock()
	for c := o.compsHead; c != nil; c = c.nextOwnerComp {
		name := compDevKey(c)
		if name == "" {
			name = "comp#" + strconv.FormatUint(c.creationID, 10)
		}
		kind := "effect"
		if c.isMemo {
			kind = "derived"
		}
		out = append(out, devhook.ComponentEffect{
			Name:           name,
			Kind:           kind,
			Runs:           c.devMeta.runs,
			LastRunMs:      c.devMeta.lastRunMs,
			LastDurationMs: c.devMeta.lastDurationMs,
		})
	}
	o.unlock()
	return out
}
