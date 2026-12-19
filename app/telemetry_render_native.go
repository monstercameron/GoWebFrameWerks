//go:build !js || !wasm

package app

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (tr *telemetryRuntime) renderPrometheus(w http.ResponseWriter) {
	var b strings.Builder
	b.Grow(2048)

	writeCounterFamily(&b,
		"fw_http_requests_total",
		"Total number of HTTP requests handled.",
		tr.httpReqs.snapshot(),
	)
	writeHistFamily(&b,
		"fw_http_request_duration_seconds",
		"HTTP request duration in seconds.",
		tr.httpDur.snapshot(),
	)
	writeCounterFamily(&b,
		"fw_rpc_calls_total",
		"Total number of RPC calls handled.",
		tr.rpcCalls.snapshot(),
	)
	writeHistFamily(&b,
		"fw_rpc_duration_seconds",
		"RPC call duration in seconds.",
		tr.rpcDur.snapshot(),
	)
	writeCounterFamily(&b,
		"fw_client_crashes_total",
		"Total number of client Wasm crash beacons ingested.",
		tr.crashes.snapshot(),
	)
	writeCounterFamily(&b,
		"fw_web_vitals_total",
		"Total number of client Web Vital observations ingested.",
		tr.vitalsN.snapshot(),
	)
	writeFloatCounterFamily(&b,
		"fw_web_vitals_sum",
		"Sum of client Web Vital values ingested.",
		tr.vitalsS.snapshot(),
	)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, b.String())
}

func writeCounterFamily(b *strings.Builder, name, help string, samples []counterSample) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" counter\n")
	for _, s := range samples {
		b.WriteString(name)
		b.WriteByte('{')
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatUint(s.val, 10))
		b.WriteByte('\n')
	}
}

func writeFloatCounterFamily(b *strings.Builder, name, help string, samples []floatSample) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" counter\n")
	for _, s := range samples {
		b.WriteString(name)
		b.WriteByte('{')
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatFloat(s.val, 'g', -1, 64))
		b.WriteByte('\n')
	}
}

func writeHistFamily(b *strings.Builder, name, help string, samples []histSnapshot) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" histogram\n")
	for _, s := range samples {
		for i, upper := range defaultLatencyBuckets {
			b.WriteString(name)
			b.WriteString("_bucket{")
			if s.key != "" {
				b.WriteString(s.key)
				b.WriteByte(',')
			}
			b.WriteString(`le="`)
			b.WriteString(strconv.FormatFloat(upper, 'g', -1, 64))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatUint(s.buckets[i], 10))
			b.WriteByte('\n')
		}
		b.WriteString(name)
		b.WriteString("_bucket{")
		if s.key != "" {
			b.WriteString(s.key)
			b.WriteByte(',')
		}
		b.WriteString(`le="+Inf"} `)
		b.WriteString(strconv.FormatUint(s.count, 10))
		b.WriteByte('\n')

		b.WriteString(name)
		b.WriteString("_sum{")
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatFloat(s.sum, 'g', -1, 64))
		b.WriteByte('\n')

		b.WriteString(name)
		b.WriteString("_count{")
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatUint(s.count, 10))
		b.WriteByte('\n')
	}
}

// --- Client telemetry beacon ingest (POST /_fw/telemetry) ---

type telemetryLogEntry struct {
	Level     string         `json:"level"`
	Message   string         `json:"message"`
	Attrs     map[string]any `json:"attrs"`
	RequestID string         `json:"requestId"`
	SessionID string         `json:"sessionId"`
	Route     string         `json:"route"`
	BuildHash string         `json:"buildHash"`
}

type telemetryBeaconPayload struct {
	Type          string              `json:"type"`
	Code          int                 `json:"code"`
	Error         string              `json:"error"`
	Stack         string              `json:"stack"`
	RequestID     string              `json:"requestId"`
	SessionID     string              `json:"sessionId"`
	Route         string              `json:"route"`
	RecentActions []json.RawMessage   `json:"recentActions"`
	Name          string              `json:"name"`
	Value         float64             `json:"value"`
	Rating        string              `json:"rating"`
	BuildHash     string              `json:"buildHash"`
	URL           string              `json:"url"`
	Level         string              `json:"level"`
	Message       string              `json:"message"`
	Attrs         map[string]any      `json:"attrs"`
	Entries       []telemetryLogEntry `json:"entries"`
	Records       []map[string]any    `json:"records"`
}

func normalizeRecentActions(raw []json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		var s string
		if err := json.Unmarshal(item, &s); err == nil {
			if s != "" {
				out = append(out, s)
			}
			continue
		}
		var obj struct {
			Kind   string `json:"kind"`
			Target string `json:"target"`
		}
		if err := json.Unmarshal(item, &obj); err == nil {
			switch {
			case obj.Kind != "" && obj.Target != "":
				out = append(out, obj.Kind+" "+obj.Target)
			case obj.Kind != "":
				out = append(out, obj.Kind)
			case obj.Target != "":
				out = append(out, obj.Target)
			}
		}
	}
	return out
}

func recordMapToLogEntry(rec map[string]any) telemetryLogEntry {
	var e telemetryLogEntry
	if len(rec) == 0 {
		return e
	}
	attrs := make(map[string]any, len(rec))
	for k, v := range rec {
		s, isStr := v.(string)
		switch k {
		case "level":
			if isStr {
				e.Level = s
			}
		case "msg", "message":
			if isStr && e.Message == "" {
				e.Message = s
			}
		case "requestId":
			if isStr {
				e.RequestID = s
			}
		case "sessionId":
			if isStr {
				e.SessionID = s
			}
		case "route":
			if isStr {
				e.Route = s
			}
		case "buildHash":
			if isStr {
				e.BuildHash = s
			}
		case "time":
			// Preserve client timestamp under a non-colliding attribute key if non-empty.
			if isStr && s != "" {
				attrs["client_time"] = s
			}
		default:
			attrs[k] = v
		}
	}
	if len(attrs) > 0 {
		e.Attrs = attrs
	}
	return e
}
