package cdp

import (
	"context"
	"encoding/json"
)

// PerformanceEnable turns on the Performance domain, which fw_metrics reads.
func (s *Session) PerformanceEnable(ctx context.Context) error {
	return s.Call(ctx, "Performance.enable", nil, nil)
}

// ProfilerEnable turns on the sampling CPU profiler's domain.
func (s *Session) ProfilerEnable(ctx context.Context) error {
	return s.Call(ctx, "Profiler.enable", nil, nil)
}

// ProfilerSetSamplingInterval sets the sampling interval in microseconds.
func (s *Session) ProfilerSetSamplingInterval(ctx context.Context, micros int) error {
	return s.Call(ctx, "Profiler.setSamplingInterval", map[string]any{"interval": micros}, nil)
}

// ProfilerStart starts sampling.
func (s *Session) ProfilerStart(ctx context.Context) error {
	return s.Call(ctx, "Profiler.start", nil, nil)
}

// ProfilerStop stops sampling and returns the profile as the protocol sent it.
func (s *Session) ProfilerStop(ctx context.Context) (json.RawMessage, error) {
	var out struct {
		Profile json.RawMessage `json:"profile"`
	}
	if err := s.Call(ctx, "Profiler.stop", nil, &out); err != nil {
		return nil, err
	}
	return out.Profile, nil
}

// ProfilerDisable turns the profiler's domain off.
func (s *Session) ProfilerDisable(ctx context.Context) error {
	return s.Call(ctx, "Profiler.disable", nil, nil)
}

// TracingStart records categories and streams the trace back on Tracing.tracingComplete.
func (s *Session) TracingStart(ctx context.Context, categories []string) error {
	return s.Call(ctx, "Tracing.start", map[string]any{
		"transferMode": "ReturnAsStream",
		"streamFormat": "json",
		"traceConfig":  map[string]any{"includedCategories": categories, "excludedCategories": []string{"*"}},
	}, nil)
}

// TracingEnd stops a recording started by TracingStart.
func (s *Session) TracingEnd(ctx context.Context) error {
	return s.Call(ctx, "Tracing.end", nil, nil)
}
