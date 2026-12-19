package replay

import (
	"context"
	"sync"
	"time"
)

const (
	defaultFlightMaxSteps = 200
	redactedPlaceholder   = "[REDACTED]"
)

// FlightOptions configures a bounded production FlightRecorder.
type FlightOptions struct {
	// MaxSteps is the fixed ring-buffer capacity (defaults to 200 when <= 0).
	MaxSteps int
	// URL is the initial route or URL recorded in crash snapshots (defaults to "/").
	URL string
	// Policy defines PII and secret redaction rules. If completely zero-valued,
	// DefaultRedactPolicy() is applied.
	Policy RedactPolicy
	// OnCrash is an optional callback invoked by ExportCrashReport with the
	// encoded .fwreplay.json bytes.
	OnCrash func(crashJSON []byte)
}

// FlightRecorder is a bounded, thread-safe, privacy-redacted ring buffer of
// recent replay steps designed for opt-in production crash reporting.
type FlightRecorder struct {
	ctx     context.Context
	mu      sync.Mutex
	url     string
	policy  RedactPolicy
	onCrash func([]byte)
	nowMs   func() int64
	startMs int64

	buf     []Step
	head    int
	count   int
	nextSeq int
}

// NewFlightRecorder creates a bounded production FlightRecorder.
func NewFlightRecorder(ctx context.Context, opts FlightOptions) *FlightRecorder {
	maxSteps := opts.MaxSteps
	if maxSteps <= 0 {
		maxSteps = defaultFlightMaxSteps
	}
	policy := opts.Policy
	if isZeroPolicy(policy) {
		policy = DefaultRedactPolicy()
	}
	if len(policy.RedactSelectors) > 0 {
		policy.RedactSelectors = append([]string(nil), policy.RedactSelectors...)
	}
	initialURL := opts.URL
	if initialURL == "" {
		initialURL = "/"
	}
	initialURL = redactField("url", initialURL, policy)
	nowFn := func() int64 {
		return time.Now().UnixMilli()
	}
	return &FlightRecorder{
		ctx:     ctx,
		url:     initialURL,
		policy:  policy,
		onCrash: opts.OnCrash,
		nowMs:   nowFn,
		startMs: nowFn(),
		buf:     make([]Step, maxSteps),
	}
}

// Len returns the number of steps currently retained in the ring buffer.
func (fr *FlightRecorder) Len() int {
	if fr == nil {
		return 0
	}
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return fr.count
}

// Cap returns the fixed ring-buffer step capacity.
func (fr *FlightRecorder) Cap() int {
	if fr == nil {
		return 0
	}
	return len(fr.buf)
}

// Record scrubs sensitive values from step and stores it in the ring buffer,
// overwriting the oldest entry once capacity is reached.
func (fr *FlightRecorder) Record(step Step) {
	if fr == nil {
		return
	}
	if fr.ctx != nil && fr.ctx.Err() != nil {
		return
	}

	fr.mu.Lock()
	defer fr.mu.Unlock()

	fr.nextSeq++
	if step.Seq <= 0 {
		step.Seq = fr.nextSeq
	}
	if step.OffsetMs == 0 && fr.nowMs != nil {
		off := fr.nowMs() - fr.startMs
		if off < 0 {
			off = 0
		}
		step.OffsetMs = off
	}

	scrubbed := fr.scrubStep(step)
	fr.buf[fr.head] = scrubbed
	fr.head = (fr.head + 1) % len(fr.buf)
	if fr.count < len(fr.buf) {
		fr.count++
	}
}

func (fr *FlightRecorder) scrubStep(step Step) Step {
	cp := step
	fieldName := cp.Selector
	if fieldName == "" {
		fieldName = cp.Target
	}

	sensitiveField := matchesRedactSelector(cp.Selector, fr.policy.RedactSelectors) ||
		matchesRedactSelector(cp.Target, fr.policy.RedactSelectors)

	if cp.Selector != "" {
		cp.Selector = redactField("selector", cp.Selector, fr.policy)
	}
	if cp.Value != "" {
		if sensitiveField {
			cp.Value = redactedPlaceholder
		} else {
			cp.Value = redactField(fieldName, cp.Value, fr.policy)
		}
	}
	if cp.Target != "" {
		cp.Target = redactField("target", cp.Target, fr.policy)
	}
	if len(step.Meta) > 0 {
		cp.Meta = make(map[string]string, len(step.Meta))
		for k, v := range step.Meta {
			scrubbedKey := redactField("meta_key", k, fr.policy)
			if v != "" && (sensitiveField || matchesRedactSelector(k, fr.policy.RedactSelectors)) {
				cp.Meta[scrubbedKey] = redactedPlaceholder
			} else {
				cp.Meta[scrubbedKey] = redactField(k, v, fr.policy)
			}
		}
	} else {
		cp.Meta = nil
	}
	return cp
}

// Snapshot returns a detached, chronologically ordered replay Session suitable
// for deterministic bug-report reproduction, with crashErr scrubbed if non-nil.
func (fr *FlightRecorder) Snapshot(crashErr error) *Session {
	if fr == nil {
		sess := &Session{
			FormatVersion: Version,
			InitialURL:    "/",
			Steps:         []Step{},
		}
		if crashErr != nil {
			sess.ExpectedError = RedactString(crashErr.Error(), DefaultRedactPolicy())
		}
		return sess
	}

	fr.mu.Lock()
	capN := len(fr.buf)
	count := fr.count
	start := 0
	if capN > 0 {
		start = (fr.head - count + capN) % capN
	}
	steps := make([]Step, count)
	for i := 0; i < count; i++ {
		st := fr.buf[(start+i)%capN]
		if len(st.Meta) > 0 {
			m := make(map[string]string, len(st.Meta))
			for k, v := range st.Meta {
				m[k] = v
			}
			st.Meta = m
		}
		steps[i] = st
	}
	initialURL := fr.url
	policy := fr.policy
	fr.mu.Unlock()

	if initialURL == "" {
		initialURL = "/"
	}
	sess := &Session{
		FormatVersion: Version,
		InitialURL:    initialURL,
		Steps:         steps,
	}
	if crashErr != nil {
		sess.ExpectedError = redactField("error", crashErr.Error(), policy)
	}
	return sess
}

// ExportCrashReport encodes Snapshot(crashErr) into canonical .fwreplay.json
// bytes via EncodeJSON and invokes opts.OnCrash if configured.
func (fr *FlightRecorder) ExportCrashReport(crashErr error) ([]byte, error) {
	sess := fr.Snapshot(crashErr)
	raw, err := EncodeJSON(*sess)
	if err != nil {
		return nil, err
	}
	if fr != nil && fr.onCrash != nil {
		fr.onCrash(append([]byte(nil), raw...))
	}
	return raw, nil
}
