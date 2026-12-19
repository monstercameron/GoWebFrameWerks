//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func parseClientLogLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// scrubTelemetryAttrs recursively redacts secrets from client log attributes
// before they reach server logs. Map keys are scrubbed as well so callers
// cannot smuggle secrets into attribute names.
func scrubTelemetryAttrs(attrs map[string]any) map[string]any {
	if len(attrs) == 0 {
		return attrs
	}
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		out[scrubTelemetryText(k)] = scrubTelemetryValue(v)
	}
	return out
}

func scrubTelemetryValue(v any) any {
	switch x := v.(type) {
	case string:
		return scrubTelemetryText(x)
	case map[string]any:
		return scrubTelemetryAttrs(x)
	case []any:
		if len(x) == 0 {
			return x
		}
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = scrubTelemetryValue(elem)
		}
		return out
	default:
		return v
	}
}

func (tr *telemetryRuntime) logClientEntry(ctx context.Context, entry telemetryLogEntry) {
	entry.Message = scrubTelemetryText(entry.Message)
	entry.RequestID = scrubTelemetryText(entry.RequestID)
	entry.SessionID = scrubTelemetryText(entry.SessionID)
	entry.Route = scrubTelemetryText(entry.Route)
	entry.BuildHash = scrubTelemetryText(entry.BuildHash)
	entry.Attrs = scrubTelemetryAttrs(entry.Attrs)
	args := make([]any, 0, 10+len(entry.Attrs)*2)
	args = append(args,
		"source", "client",
		"request_id", entry.RequestID,
		"session_id", entry.SessionID,
		"route", entry.Route,
		"build_hash", entry.BuildHash,
	)
	for k, v := range entry.Attrs {
		switch k {
		case "source", "request_id", "session_id", "route", "build_hash":
			continue
		default:
			args = append(args, k, v)
		}
	}
	msg := entry.Message
	if msg == "" {
		msg = "client log"
	}
	tr.log().Log(ctx, parseClientLogLevel(entry.Level), msg, args...)
}

func (tr *telemetryRuntime) handleIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if r.Body == nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTelemetryBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	var p telemetryBeaconPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	if p.RequestID == "" {
		if id := sanitizeRequestIDIfValid(r.Header.Get(HeaderFWRequestID)); id != "" {
			p.RequestID = id
		} else if id := sanitizeRequestIDIfValid(r.Header.Get("X-FW-Correlation-ID")); id != "" {
			p.RequestID = id
		}
	}

	// Scrub all inbound beacon strings at ingest before metrics, logging,
	// symbolication, or callbacks so client-side secrets/PII cannot leak.
	p.Error = scrubTelemetryText(p.Error)
	p.Stack = scrubTelemetryText(p.Stack)
	p.RequestID = scrubTelemetryText(p.RequestID)
	p.SessionID = scrubTelemetryText(p.SessionID)
	p.Route = scrubTelemetryText(p.Route)
	p.Name = scrubTelemetryText(p.Name)
	p.Rating = scrubTelemetryText(p.Rating)
	p.BuildHash = scrubTelemetryText(p.BuildHash)
	p.URL = scrubTelemetryText(p.URL)
	p.Message = scrubTelemetryText(p.Message)
	userAgent := scrubTelemetryText(r.UserAgent())

	now := time.Now().UTC()
	buildLabel := p.BuildHash
	if buildLabel == "" {
		buildLabel = "unknown"
	}

	switch p.Type {
	case "crash":
		codeStr := strconv.Itoa(p.Code)
		tr.crashes.inc(encodeLabels("build_hash", buildLabel, "code", codeStr))
		symStack := symbolicateStack(p.Stack, tr.symMap)
		recentActions := normalizeRecentActions(p.RecentActions)
		for i := range recentActions {
			recentActions[i] = scrubTelemetryText(recentActions[i])
		}
		tr.log().Error("client wasm crash beacon",
			"request_id", p.RequestID,
			"build_hash", p.BuildHash,
			"route", p.Route,
			"code", p.Code,
			"error", p.Error,
			"symbolicated_stack", symStack,
			"url", p.URL,
			"user_agent", userAgent,
		)
		if tr.cfg.onClientCrash != nil {
			tr.cfg.onClientCrash(ClientCrashReport{
				BuildHash:         p.BuildHash,
				Code:              p.Code,
				Error:             p.Error,
				Stack:             p.Stack,
				SymbolicatedStack: symStack,
				RequestID:         p.RequestID,
				Route:             p.Route,
				RecentActions:     recentActions,
				URL:               p.URL,
				UserAgent:         userAgent,
				ReceivedAt:        now,
			})
		}
		w.WriteHeader(http.StatusNoContent)

	case "vital":
		if p.Name == "" || math.IsNaN(p.Value) || math.IsInf(p.Value, 0) || p.Value < 0 {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		rating := p.Rating
		if rating == "" {
			rating = "unknown"
		}
		labels := encodeLabels("name", p.Name, "rating", rating, "build_hash", buildLabel)
		tr.vitalsN.inc(labels)
		tr.vitalsS.add(labels, p.Value)
		tr.log().Info("client web vital beacon",
			"request_id", p.RequestID,
			"name", p.Name,
			"value", p.Value,
			"rating", p.Rating,
			"build_hash", p.BuildHash,
			"url", p.URL,
		)
		if tr.cfg.onWebVital != nil {
			tr.cfg.onWebVital(WebVitalReport{
				Name:       p.Name,
				Value:      p.Value,
				Rating:     p.Rating,
				BuildHash:  p.BuildHash,
				RequestID:  p.RequestID,
				URL:        p.URL,
				ReceivedAt: now,
			})
		}
		w.WriteHeader(http.StatusNoContent)

	case "log":
		tr.logClientEntry(r.Context(), telemetryLogEntry{
			Level:     p.Level,
			Message:   p.Message,
			Attrs:     p.Attrs,
			RequestID: p.RequestID,
			SessionID: p.SessionID,
			Route:     p.Route,
			BuildHash: p.BuildHash,
		})
		w.WriteHeader(http.StatusNoContent)

	case "log_batch", "logs":
		for _, entry := range p.Entries {
			if entry.RequestID == "" {
				entry.RequestID = p.RequestID
			}
			if entry.SessionID == "" {
				entry.SessionID = p.SessionID
			}
			if entry.Route == "" {
				entry.Route = p.Route
			}
			if entry.BuildHash == "" {
				entry.BuildHash = p.BuildHash
			}
			tr.logClientEntry(r.Context(), entry)
		}
		for _, rec := range p.Records {
			entry := recordMapToLogEntry(rec)
			if entry.RequestID == "" {
				entry.RequestID = p.RequestID
			}
			if entry.SessionID == "" {
				entry.SessionID = p.SessionID
			}
			if entry.Route == "" {
				entry.Route = p.Route
			}
			if entry.BuildHash == "" {
				entry.BuildHash = p.BuildHash
			}
			tr.logClientEntry(r.Context(), entry)
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	}
}
