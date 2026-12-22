//go:build fwdev

package devtools

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/fwlog"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// maxBreakPoints bounds the label table so labels built from user data cannot grow it
// without limit; a Break at a label past the bound is ignored.
const maxBreakPoints = 512

// maxProbePatterns bounds the number of enabled probe patterns.
const maxProbePatterns = 64

// breakPoint is the run-time state of one labelled Break call site.
type breakPoint struct {
	mode     BreakMode
	explicit bool // mode was set by ConfigureBreak; an unconfigured break follows the page
	condText string
	cond     *breakCond
	hitLimit int
	hits     uint64
	recorded uint64
	window   uint64 // snapshots stored since the last configuration, checked against hitLimit
}

var (
	breakMu     sync.Mutex
	breakTable  = map[string]*breakPoint{}
	breakRing   [MaxBreakSnapshots]BreakSnapshot
	breakHead   int
	breakLen    int
	breakSeq    uint64
	breakPaused func(label string, fields []FieldValue, stack []StackFrame)
	// breakInPersonTab reports whether the page is one a person uses, so an unconfigured
	// break should also run the debugger statement. Outside the browser there is no
	// page, so it is false and nothing pauses.
	breakInPersonTab = func() bool { return false }

	probesOn       atomic.Bool
	probePatternsP atomic.Pointer[[]string]
	probeMu        sync.Mutex
	probeRing      [MaxProbeRecords]ProbeRecord
	probeHead      int
	probeLen       int
	probeSeq       uint64
)

// setBreakPauseHook registers the platform call that stops the page for BreakPause; the
// js/wasm build points it at the dev script's debugger statement.
func setBreakPauseHook(fn func(label string, fields []FieldValue, stack []StackFrame)) {
	breakMu.Lock()
	breakPaused = fn
	breakMu.Unlock()
}

// Break marks a point in Go code that an agent or a developer can inspect without a
// rebuild. Every hit records a pause snapshot (the label, kv, the Go stack of the
// calling goroutine, the owner ancestry, dev-keyed signals and the last causal events);
// read the snapshots with Breaks or the fw_breaks tool. A break point nobody has
// configured also runs the dev script's debugger statement when the page is a person's
// tab, so Chrome stops there with DevTools open and carries on without it. In a
// managed agent session it only records, so the page is never frozen.
// ConfigureBreak, fw_break_config or __FW_DEVTOOLS__.configureBreak set one label to
// off, record or pause; an explicit mode is kept as set, so record never pauses and
// pause always runs the debugger statement. Outside -tags fwdev it compiles to nothing.
func Break(label string, kv ...Field) {
	if label == "" {
		return
	}
	breakMu.Lock()
	bp := breakTable[label]
	if bp == nil {
		if len(breakTable) >= maxBreakPoints {
			breakMu.Unlock()
			return
		}
		bp = &breakPoint{mode: BreakRecord}
		breakTable[label] = bp
	}
	bp.hits++
	hit := bp.hits
	mode, explicit, cond, limit, window := bp.mode, bp.explicit, bp.cond, bp.hitLimit, bp.window
	pauseFn := breakPaused
	breakMu.Unlock()

	if mode == BreakOff || (limit > 0 && window >= uint64(limit)) {
		return
	}
	pausing := pauseFn != nil && (mode == BreakPause || (mode == BreakRecord && !explicit && breakInPersonTab()))
	// The condition reads only the caller's own fields, and formatting an Any field may
	// run a user String method, so neither happens while breakMu is held.
	if cond != nil && !cond.matches(kv) {
		return
	}
	snap := BreakSnapshot{
		Label:      label,
		AtMs:       devhook.NowMs(),
		Mode:       mode,
		Hit:        hit,
		Paused:     pausing,
		Fields:     formatFields(kv),
		Stack:      captureStack(MaxSnapshotFrames),
		OwnerChain: ownerChain(),
		Signals:    signalFields(),
		Causal:     recentCausal(),
	}

	breakMu.Lock()
	if limit > 0 && bp.window >= uint64(limit) {
		breakMu.Unlock()
		return
	}
	bp.recorded++
	bp.window++
	breakSeq++
	snap.Seq = breakSeq
	breakRing[breakHead] = snap
	breakHead = (breakHead + 1) % MaxBreakSnapshots
	if breakLen < MaxBreakSnapshots {
		breakLen++
	}
	breakMu.Unlock()

	if pausing {
		pauseFn(label, snap.Fields, snap.Stack)
	}
}

// Breaks returns the stored pause snapshots, oldest first. At most MaxBreakSnapshots
// are kept.
func Breaks() []BreakSnapshot {
	breakMu.Lock()
	defer breakMu.Unlock()
	if breakLen == 0 {
		return nil
	}
	out := make([]BreakSnapshot, 0, breakLen)
	start := (breakHead - breakLen + MaxBreakSnapshots) % MaxBreakSnapshots
	for i := 0; i < breakLen; i++ {
		out = append(out, breakRing[(start+i)%MaxBreakSnapshots])
	}
	return out
}

// BreakPoints lists every break point that has fired or been configured, sorted by label.
func BreakPoints() []BreakPoint {
	breakMu.Lock()
	defer breakMu.Unlock()
	if len(breakTable) == 0 {
		return nil
	}
	out := make([]BreakPoint, 0, len(breakTable))
	for label, bp := range breakTable {
		out = append(out, bp.info(label))
	}
	slices.SortFunc(out, func(a, b BreakPoint) int { return strings.Compare(a.Label, b.Label) })
	return out
}

func (bp *breakPoint) info(label string) BreakPoint {
	return BreakPoint{
		Label:     label,
		Mode:      bp.mode,
		Condition: bp.condText,
		HitLimit:  bp.hitLimit,
		Hits:      bp.hits,
		Recorded:  bp.recorded,
	}
}

// ConfigureBreak changes the break point named cfg.Label, creating its entry when the
// call site has not run yet so a configuration can be sent before the code path is hit.
// It rejects an empty label, an unknown mode, a negative limit and a condition that is
// not "field op literal". The snapshot count against HitLimit restarts at zero.
func ConfigureBreak(cfg BreakConfig) (BreakPoint, error) {
	if cfg.Label == "" {
		return BreakPoint{}, errcode.New(errcode.DevtoolsBreakConfig, "break config needs a label", nil)
	}
	switch cfg.Mode {
	case "", BreakOff, BreakRecord, BreakPause:
	default:
		return BreakPoint{}, errcode.New(errcode.DevtoolsBreakConfig, "break mode must be off, record or pause", nil)
	}
	if cfg.HitLimit < 0 {
		return BreakPoint{}, errcode.New(errcode.DevtoolsBreakConfig, "break hitLimit must not be negative", nil)
	}
	cond, err := parseCondition(cfg.Condition)
	if err != nil {
		return BreakPoint{}, err
	}
	breakMu.Lock()
	defer breakMu.Unlock()
	bp := breakTable[cfg.Label]
	if bp == nil {
		if len(breakTable) >= maxBreakPoints {
			return BreakPoint{}, errcode.New(errcode.DevtoolsBreakConfig, "too many break points; call ResetBreaks first", nil)
		}
		bp = &breakPoint{mode: BreakRecord}
		breakTable[cfg.Label] = bp
	}
	if cfg.Mode != "" {
		bp.mode = cfg.Mode
		bp.explicit = true
	}
	bp.cond = cond
	bp.condText = strings.TrimSpace(cfg.Condition)
	bp.hitLimit = cfg.HitLimit
	bp.window = 0
	return bp.info(cfg.Label), nil
}

// ResetBreaks forgets every break point configuration and every stored snapshot.
func ResetBreaks() {
	breakMu.Lock()
	clear(breakTable)
	breakRing = [MaxBreakSnapshots]BreakSnapshot{}
	breakHead, breakLen = 0, 0
	breakMu.Unlock()
}

// Probe is a logpoint: it never blocks and never pauses. While no pattern from
// EnableProbes matches label it costs one atomic load. A matching probe appends a
// record to a ring of MaxProbeRecords entries that Probes and fw_probes read. Outside
// -tags fwdev it compiles to nothing.
func Probe(label string, kv ...Field) {
	if !probesOn.Load() {
		return
	}
	patterns := probePatternsP.Load()
	if patterns == nil || !matchAny(*patterns, label) {
		return
	}
	rec := ProbeRecord{Label: label, AtMs: devhook.NowMs(), Fields: formatFields(kv)}
	probeMu.Lock()
	probeSeq++
	rec.Seq = probeSeq
	probeRing[probeHead] = rec
	probeHead = (probeHead + 1) % MaxProbeRecords
	if probeLen < MaxProbeRecords {
		probeLen++
	}
	probeMu.Unlock()
}

func matchAny(patterns []string, label string) bool {
	for _, p := range patterns {
		if globMatch(p, label) {
			return true
		}
	}
	return false
}

// EnableProbes turns on every probe whose label matches the glob pattern: * matches any
// run of characters and ? one character, so "cart.*" enables cart.add and cart.remove.
// At most 64 patterns can be enabled at once; further ones are ignored.
func EnableProbes(pattern string) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return
	}
	probeMu.Lock()
	defer probeMu.Unlock()
	var cur []string
	if p := probePatternsP.Load(); p != nil {
		cur = *p
	}
	if slices.Contains(cur, pattern) || len(cur) >= maxProbePatterns {
		return
	}
	next := append(slices.Clone(cur), pattern)
	probePatternsP.Store(&next)
	probesOn.Store(true)
}

// DisableProbes turns off a pattern given to EnableProbes. An empty pattern turns off
// every probe.
func DisableProbes(pattern string) {
	pattern = strings.TrimSpace(pattern)
	probeMu.Lock()
	defer probeMu.Unlock()
	if pattern == "" {
		probePatternsP.Store(nil)
		probesOn.Store(false)
		return
	}
	p := probePatternsP.Load()
	if p == nil {
		return
	}
	next := slices.DeleteFunc(slices.Clone(*p), func(s string) bool { return s == pattern })
	probePatternsP.Store(&next)
	probesOn.Store(len(next) > 0)
}

// ProbePatterns returns the enabled probe patterns in the order they were enabled.
func ProbePatterns() []string {
	p := probePatternsP.Load()
	if p == nil || len(*p) == 0 {
		return nil
	}
	return slices.Clone(*p)
}

// Probes returns stored probe records, oldest first, whose Seq is greater than since.
// A non-empty label is a glob pattern the record label must match.
func Probes(label string, since uint64) []ProbeRecord {
	probeMu.Lock()
	defer probeMu.Unlock()
	if probeLen == 0 {
		return nil
	}
	var out []ProbeRecord
	start := (probeHead - probeLen + MaxProbeRecords) % MaxProbeRecords
	for i := 0; i < probeLen; i++ {
		rec := probeRing[(start+i)%MaxProbeRecords]
		if rec.Seq <= since || (label != "" && !globMatch(label, rec.Label)) {
			continue
		}
		out = append(out, rec)
	}
	return out
}

// ResetProbes drops every stored probe record; enabled patterns stay on.
func ResetProbes() {
	probeMu.Lock()
	probeRing = [MaxProbeRecords]ProbeRecord{}
	probeHead, probeLen = 0, 0
	probeMu.Unlock()
}

// ownerChain returns the ancestry of the newest live owner, root last.
func ownerChain() []OwnerRef {
	lives := devhook.OwnerLifetimes()
	if len(lives) == 0 {
		return nil
	}
	byID := make(map[uint64]devhook.OwnerLifetimeInfo, len(lives))
	var newest uint64
	for _, o := range lives {
		byID[o.OwnerID] = o
		if !o.Disposed && o.OwnerID > newest {
			newest = o.OwnerID
		}
	}
	var out []OwnerRef
	for id := newest; id != 0 && len(out) < MaxOwnerChain; {
		o, ok := byID[id]
		if !ok {
			break
		}
		out = append(out, OwnerRef{ID: o.OwnerID, Label: o.Label})
		id = o.ParentID
	}
	return out
}

// signalFields returns the dev-keyed signals with their current formatted values.
func signalFields() []FieldValue {
	entries := devhook.Signals()
	if len(entries) == 0 {
		return nil
	}
	slices.SortFunc(entries, func(a, b devhook.SignalEntry) int { return strings.Compare(a.Key, b.Key) })
	if len(entries) > MaxSnapshotSignals {
		entries = entries[:MaxSnapshotSignals]
	}
	out := make([]FieldValue, 0, len(entries))
	for _, e := range entries {
		var val any
		if e.Get != nil {
			val = e.Get()
		}
		out = append(out, formatField(Field{key: e.Key, kind: kindAny, a: val}))
		out[len(out)-1].Kind = e.TypeTag
	}
	return out
}

// recentCausal returns the newest MaxSnapshotCausal causal events, oldest first.
func recentCausal() []CausalEvent {
	evs := CausalTrace()
	if len(evs) > MaxSnapshotCausal {
		evs = evs[len(evs)-MaxSnapshotCausal:]
	}
	for i := range evs {
		evs[i].Detail = boundValue(fwlog.RedactValue("", evs[i].Detail))
	}
	return evs
}
