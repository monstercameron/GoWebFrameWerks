//go:build fwdev

package devhook

// TraceSpan records a performance span ending at NowMs() into the 128-entry ring buffer
// and invokes the registered perf hook outside the mutex.
func TraceSpan(track, label, color string, startMs float64, detail string) {
	endMs := NowMs()
	if endMs < startMs {
		endMs = startMs
	}
	span := PerfSpan{
		Track:   track,
		Label:   label,
		Color:   color,
		Detail:  detail,
		StartMs: startMs,
		EndMs:   endMs,
	}
	recordPerfSpan(span)
}

// TraceMarker records an instantaneous performance marker at NowMs() into the 128-entry
// ring buffer and invokes the registered perf hook outside the mutex.
func TraceMarker(track, label, color, detail string) {
	now := NowMs()
	span := PerfSpan{
		Track:   track,
		Label:   label,
		Color:   color,
		Detail:  detail,
		StartMs: now,
		EndMs:   now,
		Marker:  true,
	}
	recordPerfSpan(span)
}

func recordPerfSpan(span PerfSpan) {
	mu.Lock()
	perfRing[perfHead] = span
	perfHead = (perfHead + 1) % perfRingSize
	if perfLen < perfRingSize {
		perfLen++
	}
	hook := perfHook
	mu.Unlock()

	if hook != nil {
		hook(span)
	}
}

// PerfTraceSnapshot returns a chronological copy of recorded performance spans.
func PerfTraceSnapshot() []PerfSpan {
	mu.RLock()
	defer mu.RUnlock()
	if perfLen == 0 {
		return nil
	}
	out := make([]PerfSpan, 0, perfLen)
	start := (perfHead - perfLen + perfRingSize) % perfRingSize
	for i := 0; i < perfLen; i++ {
		out = append(out, perfRing[(start+i)%perfRingSize])
	}
	return out
}

// ResetPerfTrace clears all recorded performance spans.
func ResetPerfTrace() {
	mu.Lock()
	perfRing = [perfRingSize]PerfSpan{}
	perfHead = 0
	perfLen = 0
	mu.Unlock()
}

// SetPerfHook registers a callback invoked for every recorded PerfSpan.
func SetPerfHook(fn func(PerfSpan)) {
	mu.Lock()
	perfHook = fn
	mu.Unlock()
}

// NotifyDOMUpdate notifies the registered DOM flash hook that el was updated.
func NotifyDOMUpdate(el any, label string) {
	mu.RLock()
	fn := domFlashHook
	mu.RUnlock()
	if fn != nil {
		fn(el, label)
	}
}

// SetDOMFlashHook registers a callback invoked by NotifyDOMUpdate.
func SetDOMFlashHook(fn func(el any, label string)) {
	mu.Lock()
	domFlashHook = fn
	mu.Unlock()
}
