//go:build fwdev

package devcomp

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

func record(ctx context.Context, meta devhook.ComponentMeta) uint64 {
	return rxinternal.RecordComponent(ctx, meta)
}

type siteKey struct {
	pc    uintptr
	kind  string
	route string
}

// sites holds one Fn per function, kind and route, so only the first component
// built by a function pays for the symbol lookup and the allocation.
var (
	siteMu sync.Mutex
	sites  = map[siteKey]*Fn{}
)

func intern(kind, route string, fn any) *Fn {
	key := siteKey{pc: devhook.FuncPC(fn), kind: kind, route: route}
	siteMu.Lock()
	defer siteMu.Unlock()
	f, ok := sites[key]
	if !ok {
		f = &Fn{kind: kind, route: route, loc: devhook.FuncLocation(fn)}
		sites[key] = f
	}
	return f
}
