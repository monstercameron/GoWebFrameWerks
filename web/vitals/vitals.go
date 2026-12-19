// Package vitals implements Real-User Web Vitals collection (LCP, INP, CLS,
// FCP, TTFB) with official Google Core Web Vitals thresholds, pure-Go W3C
// session-window CLS and 98th-percentile INP accumulators, and deterministic
// headless test hooks on native builds.
package vitals

import (
	"context"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MetricName identifies a Web Vital metric.
type MetricName string

const (
	// MetricLCP is Largest Contentful Paint.
	MetricLCP MetricName = "LCP"
	// MetricINP is Interaction to Next Paint.
	MetricINP MetricName = "INP"
	// MetricCLS is Cumulative Layout Shift.
	MetricCLS MetricName = "CLS"
	// MetricFCP is First Contentful Paint.
	MetricFCP MetricName = "FCP"
	// MetricTTFB is Time to First Byte.
	MetricTTFB MetricName = "TTFB"
)

// Rating classifies a Web Vital measurement against Google Core Web Vitals
// thresholds.
type Rating string

const (
	// RatingGood means the metric is within the good threshold.
	RatingGood Rating = "good"
	// RatingNeedsImprovement means the metric is between the good and poor thresholds.
	RatingNeedsImprovement Rating = "needs-improvement"
	// RatingPoor means the metric is beyond the poor threshold.
	RatingPoor Rating = "poor"
)

const (
	clsMaxGapMs    = 1000.0
	clsMaxWindowMs = 5000.0
)

var metricIDSeq atomic.Uint64

// Metric holds a single Web Vital observation or update.
type Metric struct {
	Name           MetricName
	Value          float64
	Delta          float64
	Rating         Rating
	ID             string
	NavigationType string
	Entries        int
	Timestamp      time.Time
}

// Rate classifies value for name using official Google Core Web Vitals
// thresholds:
//   - LCP:  <= 2500 ms (good), <= 4000 ms (needs-improvement), > 4000 ms (poor)
//   - INP:  <= 200 ms  (good), <= 500 ms  (needs-improvement), > 500 ms  (poor)
//   - CLS:  <= 0.1     (good), <= 0.25    (needs-improvement), > 0.25    (poor)
//   - FCP:  <= 1800 ms (good), <= 3000 ms (needs-improvement), > 3000 ms (poor)
//   - TTFB: <= 800 ms  (good), <= 1800 ms (needs-improvement), > 1800 ms (poor)
func Rate(name MetricName, value float64) Rating {
	if math.IsNaN(value) {
		return RatingPoor
	}
	var good, poor float64
	switch name {
	case MetricLCP:
		good, poor = 2500, 4000
	case MetricINP:
		good, poor = 200, 500
	case MetricCLS:
		good, poor = 0.1, 0.25
	case MetricFCP:
		good, poor = 1800, 3000
	case MetricTTFB:
		good, poor = 800, 1800
	default:
		return RatingPoor
	}
	if value <= good {
		return RatingGood
	}
	if value <= poor {
		return RatingNeedsImprovement
	}
	return RatingPoor
}

func newMetricID(now time.Time) string {
	seq := metricIDSeq.Add(1)
	return "v4-" + strconv.FormatInt(now.UnixMilli(), 10) + "-" + strconv.FormatUint(seq, 10)
}

// CLSAccumulator implements the official W3C session-window Cumulative Layout
// Shift (CLS) algorithm: consecutive layout shifts with gaps strictly less than
// 1 second and total session duration strictly less than 5 seconds are summed
// into a session window, shifts with hadRecentInput == true are ignored, and
// Value reports the peak session window score.
//
// The zero value is ready for immediate use.
type CLSAccumulator struct {
	mu             sync.Mutex
	hasSession     bool
	firstStartMs   float64
	lastStartMs    float64
	sessionValue   float64
	sessionEntries int
	maxValue       float64
	maxEntries     int
}

// NewCLSAccumulator creates an empty CLSAccumulator.
func NewCLSAccumulator() *CLSAccumulator {
	return &CLSAccumulator{}
}

// Add ingests a layout-shift entry and returns true if the peak CLS score
// increased. Entries with hadRecentInput == true or invalid (NaN/negative)
// values are ignored.
func (a *CLSAccumulator) Add(value float64, startTimeMs float64, hadRecentInput bool) bool {
	if a == nil || hadRecentInput || math.IsNaN(value) || value < 0 || math.IsNaN(startTimeMs) {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.hasSession &&
		startTimeMs >= a.firstStartMs &&
		startTimeMs-a.lastStartMs < clsMaxGapMs &&
		startTimeMs-a.firstStartMs < clsMaxWindowMs {
		a.sessionValue += value
		if startTimeMs > a.lastStartMs {
			a.lastStartMs = startTimeMs
		}
		a.sessionEntries++
	} else {
		a.hasSession = true
		a.firstStartMs = startTimeMs
		a.lastStartMs = startTimeMs
		a.sessionValue = value
		a.sessionEntries = 1
	}

	if a.sessionValue > a.maxValue {
		a.maxValue = a.sessionValue
		a.maxEntries = a.sessionEntries
		return true
	}
	return false
}

// Value returns the maximum session-window CLS score observed so far.
func (a *CLSAccumulator) Value() float64 {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.maxValue
}

// Entries returns the number of layout-shift entries contributing to the peak
// session window.
func (a *CLSAccumulator) Entries() int {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.maxEntries
}

// SessionValue returns the score of the currently active session window.
func (a *CLSAccumulator) SessionValue() float64 {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionValue
}

// Reset clears all accumulated session and peak CLS state.
func (a *CLSAccumulator) Reset() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.hasSession = false
	a.firstStartMs = 0
	a.lastStartMs = 0
	a.sessionValue = 0
	a.sessionEntries = 0
	a.maxValue = 0
	a.maxEntries = 0
	a.mu.Unlock()
}

// INPAccumulator tracks per-interaction maximum latency grouped by
// interactionId and computes the 98th-percentile Interaction to Next Paint
// (INP) score following the official web-vitals algorithm (ignoring 1 outlier
// per 50 interactions).
//
// The zero value is ready for immediate use.
type INPAccumulator struct {
	mu     sync.Mutex
	byID   map[uint64]float64
	cached float64
}

// NewINPAccumulator creates an empty INPAccumulator.
func NewINPAccumulator() *INPAccumulator {
	return &INPAccumulator{
		byID: make(map[uint64]float64),
	}
}

// Add records an event timing entry for interactionID with durationMs.
// Entries with interactionID == 0 or invalid (NaN/negative) durations are
// ignored. Add returns true if the computed P98 INP value changed or the first
// valid interaction was recorded.
func (a *INPAccumulator) Add(interactionID uint64, durationMs float64) bool {
	if a == nil || interactionID == 0 || math.IsNaN(durationMs) || durationMs < 0 {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.byID == nil {
		a.byID = make(map[uint64]float64)
	}
	prevCount := len(a.byID)
	prevVal := a.cached

	existing, ok := a.byID[interactionID]
	if ok && durationMs <= existing {
		return false
	}
	a.byID[interactionID] = durationMs
	newVal := a.computeP98Locked()
	a.cached = newVal
	return prevCount == 0 || newVal != prevVal
}

func (a *INPAccumulator) computeP98Locked() float64 {
	n := len(a.byID)
	if n == 0 {
		return 0
	}
	vals := make([]float64, 0, n)
	for _, d := range a.byID {
		vals = append(vals, d)
	}
	slices.Sort(vals)
	drop := n / 50
	idx := n - 1 - drop
	if idx < 0 {
		idx = 0
	}
	return vals[idx]
}

// Value returns the current 98th-percentile INP duration in milliseconds.
func (a *INPAccumulator) Value() float64 {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cached
}

// Count returns the number of unique interactions observed.
func (a *INPAccumulator) Count() int {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.byID)
}

// Entries returns the number of unique interactions observed.
func (a *INPAccumulator) Entries() int {
	return a.Count()
}

// Reset clears all recorded interactions.
func (a *INPAccumulator) Reset() {
	if a == nil {
		return
	}
	a.mu.Lock()
	clear(a.byID)
	a.cached = 0
	a.mu.Unlock()
}

// metricTracker manages IDs and deltas for a set of Web Vital metrics within
// one Observe session.
type metricTracker struct {
	mu    sync.Mutex
	state map[MetricName]*metricState
}

type metricState struct {
	id           string
	lastReported float64
	reported     bool
}

func newMetricTracker() *metricTracker {
	return &metricTracker{
		state: make(map[MetricName]*metricState, 5),
	}
}

// prepare updates tracking state for name/value and returns the populated
// Metric and ok == true when the metric should be emitted (first report or
// value changed since last report).
func (t *metricTracker) prepare(name MetricName, value float64, entries int, navType string, forceIfUnreported bool) (Metric, bool) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()

	st, ok := t.state[name]
	if !ok {
		st = &metricState{id: newMetricID(now)}
		t.state[name] = st
	}
	if st.reported && value == st.lastReported {
		return Metric{}, false
	}
	if !st.reported && !forceIfUnreported && entries == 0 {
		return Metric{}, false
	}
	delta := value
	if st.reported {
		delta = value - st.lastReported
	}
	st.lastReported = value
	st.reported = true

	if navType == "" {
		navType = "navigate"
	}
	return Metric{
		Name:           name,
		Value:          value,
		Delta:          delta,
		Rating:         Rate(name, value),
		ID:             st.id,
		NavigationType: navType,
		Entries:        entries,
		Timestamp:      now,
	}, true
}

// normalizeExternal fills defaults (ID, Delta, Rating, Timestamp,
// NavigationType) on externally emitted test metrics while tracking deltas per
// metric name.
func (t *metricTracker) normalizeExternal(m Metric) Metric {
	now := m.Timestamp
	if now.IsZero() {
		now = time.Now()
		m.Timestamp = now
	}

	t.mu.Lock()
	st, ok := t.state[m.Name]
	if !ok {
		id := m.ID
		if id == "" {
			id = newMetricID(now)
		}
		st = &metricState{id: id}
		t.state[m.Name] = st
	}
	if m.ID == "" {
		m.ID = st.id
	}
	if m.Delta == 0 {
		if st.reported {
			m.Delta = m.Value - st.lastReported
		} else {
			m.Delta = m.Value
		}
	}
	st.lastReported = m.Value
	st.reported = true
	t.mu.Unlock()

	if m.Rating == "" {
		m.Rating = Rate(m.Name, m.Value)
	}
	if m.NavigationType == "" {
		m.NavigationType = "navigate"
	}
	return m
}

type reporterCtxKey struct{}

type reporterSub struct {
	id       uint64
	tracker  *metricTracker
	onReport func(Metric)
}

// Reporter provides a context-injectable deterministic metric emitter for
// headless/native tests of Observe consumers.
type Reporter struct {
	mu     sync.Mutex
	nextID uint64
	subs   []reporterSub
}

// NewReporter creates an isolated Reporter for deterministic Web Vitals tests.
func NewReporter() *Reporter {
	return &Reporter{}
}

// WithReporter attaches r to ctx so Observe receives metrics emitted via r.Emit.
func WithReporter(ctx context.Context, r *Reporter) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, reporterCtxKey{}, r)
}

func reporterFromContext(ctx context.Context) (*Reporter, bool) {
	if ctx == nil {
		return nil, false
	}
	r, ok := ctx.Value(reporterCtxKey{}).(*Reporter)
	return r, ok && r != nil
}

func (r *Reporter) subscribe(onReport func(Metric)) func() {
	if r == nil || onReport == nil {
		return func() {}
	}
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.subs = append(r.subs, reporterSub{
		id:       id,
		tracker:  newMetricTracker(),
		onReport: onReport,
	})
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			for i, s := range r.subs {
				if s.id == id {
					r.subs = append(r.subs[:i], r.subs[i+1:]...)
					break
				}
			}
			r.mu.Unlock()
		})
	}
}

// Emit delivers m synchronously to all active Observe subscribers registered
// with this Reporter, filling unset Rating, Delta, ID, NavigationType, and
// Timestamp fields automatically.
func (r *Reporter) Emit(m Metric) {
	if r == nil {
		return
	}
	r.mu.Lock()
	subs := make([]reporterSub, len(r.subs))
	copy(subs, r.subs)
	r.mu.Unlock()

	for _, s := range subs {
		enriched := s.tracker.normalizeExternal(m)
		s.onReport(enriched)
	}
}

// Observe starts collecting Real-User Web Vitals (LCP, INP, CLS, FCP, TTFB)
// and invokes onReport with each metric update.
//
// On js/wasm, Observe attaches browser PerformanceObservers and flushes final
// LCP, CLS, and INP readings on visibilitychange (hidden) and pagehide.
// On native builds, Observe binds to any Reporter attached via WithReporter.
//
// All observers, event listeners, and js.Func handles are released when stop is
// called, when ctx is cancelled, or when the ctx's rx.Owner is disposed.
func Observe(ctx context.Context, onReport func(Metric)) (stop func()) {
	if onReport == nil || scopeClosed(ctx) {
		return func() {}
	}
	return observePlatform(ctx, onReport)
}

func scopeClosed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o.Disposed() {
		return true
	}
	return false
}

func bindCleanup(ctx context.Context, fn func()) func() {
	var once sync.Once
	var stopAfter func() bool
	stop := func() {
		once.Do(func() {
			if stopAfter != nil {
				stopAfter()
			}
			if fn != nil {
				fn()
			}
		})
	}
	if ctx != nil {
		if ctx.Done() != nil {
			stopAfter = context.AfterFunc(ctx, stop)
		}
		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(stop)
		}
	}
	return stop
}
