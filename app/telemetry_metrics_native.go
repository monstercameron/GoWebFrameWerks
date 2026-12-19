//go:build !js || !wasm

package app

import (
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// --- Lock-minimal counters and fixed-bucket histograms ---

type counterVec struct {
	mu      sync.RWMutex
	maxSize int
	series  map[string]*atomic.Uint64
}

func newCounterVec(maxSize int) *counterVec {
	return &counterVec{
		maxSize: maxSize,
		series:  make(map[string]*atomic.Uint64),
	}
}

func (cv *counterVec) inc(key string) {
	c := cv.getOrCreate(key)
	c.Add(1)
}

func (cv *counterVec) getOrCreate(key string) *atomic.Uint64 {
	cv.mu.RLock()
	if c, ok := cv.series[key]; ok {
		cv.mu.RUnlock()
		return c
	}
	cv.mu.RUnlock()

	cv.mu.Lock()
	defer cv.mu.Unlock()
	if c, ok := cv.series[key]; ok {
		return c
	}
	if len(cv.series) >= cv.maxSize {
		key = otherSeriesKey(key)
		if c, ok := cv.series[key]; ok {
			return c
		}
	}
	c := &atomic.Uint64{}
	cv.series[key] = c
	return c
}

type counterSample struct {
	key string
	val uint64
}

func (cv *counterVec) snapshot() []counterSample {
	cv.mu.RLock()
	out := make([]counterSample, 0, len(cv.series))
	for k, c := range cv.series {
		out = append(out, counterSample{key: k, val: c.Load()})
	}
	cv.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

type floatSumVec struct {
	mu      sync.RWMutex
	maxSize int
	series  map[string]*atomicFloat64
}

func newFloatSumVec(maxSize int) *floatSumVec {
	return &floatSumVec{
		maxSize: maxSize,
		series:  make(map[string]*atomicFloat64),
	}
}

func (fv *floatSumVec) add(key string, delta float64) {
	if math.IsNaN(delta) || math.IsInf(delta, 0) || delta < 0 {
		return
	}
	fv.getOrCreate(key).add(delta)
}

func (fv *floatSumVec) getOrCreate(key string) *atomicFloat64 {
	fv.mu.RLock()
	if v, ok := fv.series[key]; ok {
		fv.mu.RUnlock()
		return v
	}
	fv.mu.RUnlock()

	fv.mu.Lock()
	defer fv.mu.Unlock()
	if v, ok := fv.series[key]; ok {
		return v
	}
	if len(fv.series) >= fv.maxSize {
		key = otherSeriesKey(key)
		if v, ok := fv.series[key]; ok {
			return v
		}
	}
	v := &atomicFloat64{}
	fv.series[key] = v
	return v
}

type floatSample struct {
	key string
	val float64
}

func (fv *floatSumVec) snapshot() []floatSample {
	fv.mu.RLock()
	out := make([]floatSample, 0, len(fv.series))
	for k, v := range fv.series {
		out = append(out, floatSample{key: k, val: v.load()})
	}
	fv.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

type atomicFloat64 struct {
	bits atomic.Uint64
}

func (f *atomicFloat64) add(delta float64) {
	for {
		old := f.bits.Load()
		next := math.Float64bits(math.Float64frombits(old) + delta)
		if f.bits.CompareAndSwap(old, next) {
			return
		}
	}
}

func (f *atomicFloat64) load() float64 {
	return math.Float64frombits(f.bits.Load())
}

type latencyHistogram struct {
	buckets  [len(defaultLatencyBuckets)]atomic.Uint64
	overflow atomic.Uint64
	sum      atomicFloat64
}

func (h *latencyHistogram) observe(seconds float64) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return
	}
	h.sum.add(seconds)
	for i, upper := range defaultLatencyBuckets {
		if seconds <= upper {
			h.buckets[i].Add(1)
			return
		}
	}
	h.overflow.Add(1)
}

type histSnapshot struct {
	key     string
	buckets [len(defaultLatencyBuckets)]uint64
	count   uint64
	sum     float64
}

type histVec struct {
	mu      sync.RWMutex
	maxSize int
	series  map[string]*latencyHistogram
}

func newHistVec(maxSize int) *histVec {
	return &histVec{
		maxSize: maxSize,
		series:  make(map[string]*latencyHistogram),
	}
}

func (hv *histVec) observe(key string, seconds float64) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return
	}
	hv.getOrCreate(key).observe(seconds)
}

func (hv *histVec) getOrCreate(key string) *latencyHistogram {
	hv.mu.RLock()
	if h, ok := hv.series[key]; ok {
		hv.mu.RUnlock()
		return h
	}
	hv.mu.RUnlock()

	hv.mu.Lock()
	defer hv.mu.Unlock()
	if h, ok := hv.series[key]; ok {
		return h
	}
	if len(hv.series) >= hv.maxSize {
		key = otherSeriesKey(key)
		if h, ok := hv.series[key]; ok {
			return h
		}
	}
	h := &latencyHistogram{}
	hv.series[key] = h
	return h
}

func (hv *histVec) snapshot() []histSnapshot {
	hv.mu.RLock()
	out := make([]histSnapshot, 0, len(hv.series))
	for k, h := range hv.series {
		var s histSnapshot
		s.key = k
		var cum uint64
		for i := range defaultLatencyBuckets {
			cum += h.buckets[i].Load()
			s.buckets[i] = cum
		}
		s.count = cum + h.overflow.Load()
		s.sum = h.sum.load()
		out = append(out, s)
	}
	hv.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// --- Label encoding helpers (unit separator \x1f never appears in clean labels) ---

func encodeLabels(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(pairs[i])
		b.WriteString(`="`)
		writePromEscaped(&b, pairs[i+1])
		b.WriteByte('"')
	}
	return b.String()
}

func otherSeriesKey(key string) string {
	// Preserve label names with "__other__" placeholder when cardinality cap is reached.
	_ = key
	return `overflow="__other__"`
}

func writePromEscaped(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(s[i])
		}
	}
}
