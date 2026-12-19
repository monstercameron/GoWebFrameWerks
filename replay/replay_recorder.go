package replay

import (
	"hash/fnv"
	"strconv"
)

// Record appends a custom event step with optional metadata.
func (r *Recorder) Record(kind EventKind, selector, target, value string, meta map[string]string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	offset := r.nowMs() - r.startMs
	if offset < 0 {
		offset = 0
	}
	var clonedMeta map[string]string
	if len(meta) > 0 {
		clonedMeta = make(map[string]string, len(meta))
		for k, v := range meta {
			clonedMeta[k] = v
		}
	}
	r.steps = append(r.steps, Step{
		Seq:      len(r.steps) + 1,
		OffsetMs: offset,
		Kind:     kind,
		Selector: selector,
		Value:    value,
		Target:   target,
		Meta:     clonedMeta,
	})
}

// RecordClick records a click interaction targeting selector.
func (r *Recorder) RecordClick(selector string) {
	r.Record(EventClick, selector, "", "", nil)
}

// RecordInput records a text input interaction targeting selector with value.
func (r *Recorder) RecordInput(selector, value string) {
	r.Record(EventInput, selector, "", value, nil)
}

// RecordSubmit records a form submit interaction targeting selector.
func (r *Recorder) RecordSubmit(selector string) {
	r.Record(EventSubmit, selector, "", "", nil)
}

// RecordNavigate records a client/SSR navigation to target URL path.
func (r *Recorder) RecordNavigate(target string) {
	if target == "" {
		target = "/"
	}
	r.Record(EventNavigate, "", target, "", nil)
}

// RecordTimerAdvance records advancing the deterministic clock by ms milliseconds.
func (r *Recorder) RecordTimerAdvance(ms int64) {
	if ms < 0 {
		ms = 0
	}
	r.Record(EventTimerAdvance, "", "", strconv.FormatInt(ms, 10), nil)
}

// RecordSignalSet records a reactive signal update for target key and value.
func (r *Recorder) RecordSignalSet(target, value string) {
	r.Record(EventSignalSet, "", target, value, nil)
}

// RecordRPCResponse records a deterministic RPC response payload for target procedure.
func (r *Recorder) RecordRPCResponse(target, payload string) {
	r.Record(EventRPCResponse, "", target, payload, nil)
}

// RecordOnline records a network connectivity change (true=online, false=offline).
func (r *Recorder) RecordOnline(online bool) {
	r.Record(EventOnline, "", "", strconv.FormatBool(online), nil)
}

// RecordReducedMotion records a prefers-reduced-motion preference flip.
func (r *Recorder) RecordReducedMotion(reduced bool) {
	r.Record(EventReducedMotion, "", "", strconv.FormatBool(reduced), nil)
}

// SetExpectedError records an expected failure or panic message for bug-report verification.
func (r *Recorder) SetExpectedError(msg string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.expectedError = msg
	r.mu.Unlock()
}

// SetExpectedDOMHash records an expected FNV-1a final DOM snapshot hash.
func (r *Recorder) SetExpectedDOMHash(hash string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.expectedDOMHash = hash
	r.mu.Unlock()
}

// Snapshot returns a detached, immutable copy of the recorded Session.
func (r *Recorder) Snapshot() Session {
	if r == nil {
		return Session{FormatVersion: Version, InitialURL: "/"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	steps := make([]Step, len(r.steps))
	for i, st := range r.steps {
		cp := st
		if len(st.Meta) > 0 {
			cp.Meta = make(map[string]string, len(st.Meta))
			for k, v := range st.Meta {
				cp.Meta[k] = v
			}
		}
		steps[i] = cp
	}
	return Session{
		FormatVersion:   Version,
		AppVersion:      r.appVersion,
		InitialURL:      r.initialURL,
		InitialLocale:   r.initialLocale,
		Seed:            r.seed,
		Steps:           steps,
		ExpectedError:   r.expectedError,
		ExpectedDOMHash: r.expectedDOMHash,
	}
}

const hexDigits = "0123456789abcdef"

// HashDOM computes a deterministic 64-bit FNV-1a hash of serialized DOM HTML,
// formatted as "fnv1a64:<16-lowercase-hex>".
func HashDOM(html string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(html))
	sum := h.Sum64()
	var out [24]byte
	copy(out[:8], "fnv1a64:")
	for i := range 16 {
		shift := uint(60 - i*4)
		out[8+i] = hexDigits[(sum>>shift)&0xf]
	}
	return string(out[:])
}
