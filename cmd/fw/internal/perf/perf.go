// Package perf turns what a managed browser records over the DevTools protocol
// into the answers fw_trace, fw_cpu_profile and fw_metrics return: a trace
// summary, a pprof CPU profile and page metrics. It performs no protocol calls
// itself, so every part can be tested on recorded data.
package perf

import (
	"math"
	"strconv"
)

// CodeRecord marks a trace, CPU profile or metrics read that could not be completed.
const CodeRecord = "FW-PERF-RECORD"

// Error is a coded error from a performance recording.
type Error struct {
	Code    string
	Message string
	Cause   error
}

// Error returns "[FW-CODE] message".
func (e *Error) Error() string {
	msg := "[" + e.Code + "] " + e.Message
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

// Unwrap returns the underlying cause.
func (e *Error) Unwrap() error { return e.Cause }

// FWCode returns the canonical error code.
func (e *Error) FWCode() string { return e.Code }

// NetworkConditions is the parameter set of Network.emulateNetworkConditions.
type NetworkConditions struct {
	LatencyMs     float64
	DownloadBytes float64
	UploadBytes   float64
}

// networkPresets mirrors the throttling presets of Chrome's Network panel.
var networkPresets = map[string]NetworkConditions{
	"slow3g": {LatencyMs: 2000, DownloadBytes: 50_000, UploadBytes: 50_000},
	"fast3g": {LatencyMs: 560, DownloadBytes: 180_000, UploadBytes: 84_000},
	"slow4g": {LatencyMs: 170, DownloadBytes: 562_000, UploadBytes: 225_000},
}

// Network returns the conditions of a preset name. The empty name means no
// network throttling and reports false with a nil error.
func Network(name string) (NetworkConditions, bool, error) {
	if name == "" {
		return NetworkConditions{}, false, nil
	}
	c, ok := networkPresets[name]
	if !ok {
		return NetworkConditions{}, false, &Error{Code: CodeRecord, Message: "network must be slow3g, fast3g or slow4g, not " + strconv.Quote(name)}
	}
	return c, true, nil
}

// MaxCPUThrottle is the largest CPU slowdown factor a recording accepts.
const MaxCPUThrottle = 20

// ValidateThrottle checks the CPU slowdown factor and the network preset. A
// factor of 0 or 1 means no CPU throttling.
func ValidateThrottle(cpu float64, network string) error {
	if cpu != 0 && (cpu < 1 || cpu > MaxCPUThrottle || math.IsNaN(cpu)) {
		return &Error{Code: CodeRecord, Message: "cpuThrottle must be between 1 and " + strconv.Itoa(MaxCPUThrottle)}
	}
	_, _, err := Network(network)
	return err
}

// round3 keeps three decimals, which is microsecond precision for milliseconds.
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
