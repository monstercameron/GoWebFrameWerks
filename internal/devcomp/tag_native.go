//go:build !js || !wasm

package devcomp

import (
	"os"
	"sync/atomic"
)

// TagEnv is the environment variable that makes a -tags fwdev server renderer
// record components and put data-fw-owner in its HTML. fw dev sets it to "1" on
// the SSR server it runs. It is off otherwise, so tests of a fwdev build see the
// same markup, node identities and allocations as any other build.
const TagEnv = "FW_DEV_COMPONENTS"

// tagInPlace is false on a server: see tagRoots.
const tagInPlace = false

const (
	tagUnread int32 = iota
	tagOn
	tagOff
)

// tagState caches TagEnv: reading the environment allocates on some platforms,
// and tagging is asked about for every component built.
var tagState atomic.Int32

// tagging reports whether components are identified in this process.
func tagging() bool {
	switch tagState.Load() {
	case tagOn:
		return true
	case tagOff:
		return false
	}
	state := tagOff
	if os.Getenv(TagEnv) == "1" {
		state = tagOn
	}
	tagState.CompareAndSwap(tagUnread, state)
	return tagState.Load() == tagOn
}

// SetTagging overrides what TagEnv says and returns a function that restores
// the previous state. It exists for tests.
func SetTagging(on bool) (restore func()) {
	state := tagOff
	if on {
		state = tagOn
	}
	previous := tagState.Swap(state)
	return func() { tagState.Store(previous) }
}
