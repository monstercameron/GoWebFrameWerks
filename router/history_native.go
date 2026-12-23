//go:build !js || !wasm

package router

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

const maxHistoryEntries = 256

type scrollPos struct {
	x float64
	y float64
}

type historyController struct {
	mu       sync.Mutex
	mux      *Mux
	rc       *Context
	ctx      context.Context
	onCommit func(res *MatchResult, node h.Node)

	entries           []string
	idx               int
	prevIdx           int
	hasPrevIdx        bool
	scrolls           map[int]scrollPos
	externalRedirects []string
	disposed          bool
}

func newHistoryController(mux *Mux, rc *Context, ctx context.Context, onCommit func(res *MatchResult, node h.Node)) *historyController {
	loc := rc.locSig.Peek()
	initial := formatURL(loc.Path, loc.RawQuery, loc.Hash)
	return &historyController{
		mux:      mux,
		rc:       rc,
		ctx:      ctx,
		onCommit: onCommit,
		entries:  []string{initial},
		idx:      0,
		scrolls:  make(map[int]scrollPos),
	}
}

func (hc *historyController) dispose() {
	hc.mu.Lock()
	hc.disposed = true
	hc.onCommit = nil
	hc.mu.Unlock()
}

func (hc *historyController) back() {
	hc.mu.Lock()
	if hc.disposed || hc.idx <= 0 {
		hc.mu.Unlock()
		return
	}
	hc.prevIdx = hc.idx
	hc.hasPrevIdx = true
	hc.idx--
	target := hc.entries[hc.idx]
	targetIdx := hc.idx
	hc.mu.Unlock()

	hc.rc.navigateWithConfig(target, navConfig{
		fromHistory: true,
		historyIdx:  targetIdx,
		scroll:      true,
	})
}

func (hc *historyController) forward() {
	hc.mu.Lock()
	if hc.disposed || hc.idx+1 >= len(hc.entries) {
		hc.mu.Unlock()
		return
	}
	hc.prevIdx = hc.idx
	hc.hasPrevIdx = true
	hc.idx++
	target := hc.entries[hc.idx]
	targetIdx := hc.idx
	hc.mu.Unlock()

	hc.rc.navigateWithConfig(target, navConfig{
		fromHistory: true,
		historyIdx:  targetIdx,
		scroll:      true,
	})
}

func (hc *historyController) appendEntryLocked(urlStr string) {
	hc.entries = append(hc.entries[:hc.idx+1], urlStr)
	if len(hc.entries) > maxHistoryEntries {
		drop := len(hc.entries) - maxHistoryEntries
		copy(hc.entries, hc.entries[drop:])
		for i := len(hc.entries) - drop; i < len(hc.entries); i++ {
			hc.entries[i] = ""
		}
		hc.entries = hc.entries[:maxHistoryEntries]
	}
	hc.idx = len(hc.entries) - 1
}

func (hc *historyController) recordQueryOnly(loc Location, cfg navConfig) {
	urlStr := formatURL(loc.Path, loc.RawQuery, loc.Hash)
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if hc.disposed {
		return
	}
	hc.hasPrevIdx = false
	if cfg.fromHistory {
		return
	}
	if cfg.replace {
		hc.entries[hc.idx] = urlStr
		return
	}
	hc.appendEntryLocked(urlStr)
}

func (hc *historyController) saveScrollBeforeSwap() {}

func (hc *historyController) commit(loc Location, res *MatchResult, node h.Node, cfg navConfig) {
	urlStr := formatURL(loc.Path, loc.RawQuery, loc.Hash)
	hc.mu.Lock()
	if hc.disposed {
		hc.mu.Unlock()
		return
	}
	hc.hasPrevIdx = false
	if !cfg.fromHistory {
		if cfg.replace {
			hc.entries[hc.idx] = urlStr
		} else {
			hc.appendEntryLocked(urlStr)
		}
	}
	cb := hc.onCommit
	hc.mu.Unlock()

	if cb != nil && res != nil && node != nil {
		cb(res, node)
	} else if node == nil && res != nil && res.KeepAlive {
		if hc.rc != nil {
			hc.rc.runReuseFocus()
		}
	}
}

func (hc *historyController) revertTo(_ Location) {
	hc.mu.Lock()
	if hc.hasPrevIdx {
		if hc.prevIdx >= 0 && hc.prevIdx < len(hc.entries) {
			hc.idx = hc.prevIdx
		}
		hc.hasPrevIdx = false
	}
	hc.mu.Unlock()
}

func (hc *historyController) replaceExternal(target string) {
	hc.mu.Lock()
	hc.externalRedirects = append(hc.externalRedirects, target)
	hc.mu.Unlock()
}

func dispatchNav(fn func()) {
	fn()
}
