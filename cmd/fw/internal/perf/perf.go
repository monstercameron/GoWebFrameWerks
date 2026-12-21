// Package perf turns what a managed browser records over the DevTools protocol
// into the answers fw_trace, fw_cpu_profile and fw_metrics return: a trace
// summary, a pprof CPU profile and page metrics. It performs no protocol calls
// itself, so every part can be tested on recorded data.
package perf

import (
	"math"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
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

// MaxCPUThrottle is the largest CPU slowdown factor, the same as fw_emulate's.
const MaxCPUThrottle = 100

// ValidateThrottle checks the CPU slowdown factor and the network preset, which
// takes the names fw_emulate takes. A factor of 0 and an empty name leave the
// emulated environment as it is.
func ValidateThrottle(cpu float64, network string) error {
	if cpu != 0 && (cpu < 1 || cpu > MaxCPUThrottle || math.IsNaN(cpu)) {
		return &Error{Code: CodeRecord, Message: "cpuThrottle must be between 1 and " + strconv.Itoa(MaxCPUThrottle)}
	}
	if !cdp.NetworkKnown(network) {
		return &Error{Code: CodeRecord, Message: "network " + strconv.Quote(network) + " is not a fw_emulate network preset"}
	}
	return nil
}

// round3 keeps three decimals, which is microsecond precision for milliseconds.
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
